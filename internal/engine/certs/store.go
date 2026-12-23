package certs

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Store is an LB's play-domain certificate and its pending ACME challenge
// answers.
type Store struct {
	dir string
	// Names, when set, are the play domain names a certificate must cover.
	Names []string
	cur   atomic.Pointer[tls.Certificate]
	// named: certificates for single play addresses (#190), by the
	// lowercase DNS name they are served for (TLS SNI)
	named atomic.Pointer[map[string]*tls.Certificate]

	setMu sync.Mutex // one Set at a time
	mu    sync.Mutex
	chals map[string]challenge
	now   func() time.Time
}

type challenge struct {
	keyAuth string
	until   time.Time
}

// ChallengeTTL bounds how long an answer is served without a removal.
const ChallengeTTL = 10 * time.Minute

// pemFile holds key and chain together, so one rename replaces both.
const pemFile = "play.pem"

// NewStore opens the store in dir (play.pem, 0600) and loads a certificate
// already there. A broken file does not stop the LB: it starts without a
// certificate and Main sends a new one.
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, chals: map[string]challenge{}, now: time.Now}
	_ = s.Reload()
	s.loadNamed()
	return s, nil
}

// Reload reads the certificate from disk again (SIGHUP). On an error the
// certificate in use stays.
func (s *Store) Reload() error {
	b, err := os.ReadFile(filepath.Join(s.dir, pemFile))
	if err != nil {
		return err
	}
	c, err := tls.X509KeyPair(b, b)
	if err != nil {
		return err
	}
	s.cur.Store(&c)
	return nil
}

// Set installs a new chain and key from Main: checked as a pair, valid now
// and naming the play domain, written 0600 into one file (a temporary file,
// then renamed), then served at once without a restart.
func (s *Store) Set(certPEM, keyPEM []byte) error {
	s.setMu.Lock()
	defer s.setMu.Unlock()
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return err
	}
	now := s.now()
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore.Add(-time.Hour)) {
		return errors.New("certs: certificate not valid now")
	}
	for _, n := range s.Names {
		if leaf.VerifyHostname(n) != nil {
			return errors.New("certs: certificate does not name " + n)
		}
	}
	tmp := filepath.Join(s.dir, pemFile+".new")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(append([]byte(nil), keyPEM...), certPEM...))
	if werr == nil {
		werr = f.Chmod(0o600)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := os.Rename(tmp, filepath.Join(s.dir, pemFile)); err != nil {
		return err
	}
	if d, err := os.Open(s.dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	s.cur.Store(&c)
	return nil
}

// NotAfter is the expiry of the served certificate (zero when none).
func (s *Store) NotAfter() time.Time {
	if leaf := s.Leaf(); leaf != nil {
		return leaf.NotAfter
	}
	return time.Time{}
}

// Leaf is the served certificate (nil when none).
func (s *Store) Leaf() *x509.Certificate {
	c := s.cur.Load()
	if c == nil {
		return nil
	}
	if c.Leaf != nil {
		return c.Leaf
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return nil
	}
	return leaf
}

// TLSConfig serves the play domain: TLS 1.2 and up, HTTP/1.1 only (no h2
// for segments and streams). A viewer that names a play address with a
// certificate of its own (SetNamed) gets that one.
func (s *Store) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if m := s.named.Load(); m != nil && hello.ServerName != "" {
				if c := (*m)[strings.ToLower(hello.ServerName)]; c != nil {
					return c, nil
				}
			}
			c := s.cur.Load()
			if c == nil {
				return nil, errors.New("certs: no certificate yet")
			}
			return c, nil
		},
	}
}

// AddChallenge serves an ACME answer (pushed by Main).
func (s *Store) AddChallenge(token, keyAuth string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for t, c := range s.chals {
		if now.After(c.until) {
			delete(s.chals, t)
		}
	}
	s.chals[token] = challenge{keyAuth: keyAuth, until: now.Add(ChallengeTTL)}
}

// RemoveChallenge stops serving an answer.
func (s *Store) RemoveChallenge(token string) {
	s.mu.Lock()
	delete(s.chals, token)
	s.mu.Unlock()
}

const challengePath = "/.well-known/acme-challenge/"

// ChallengeHandler answers ACME HTTP-01 requests (on port 80) and passes
// everything else to next.
func (s *Store) ChallengeHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.URL.Path, challengePath)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		c, found := s.chals[token]
		s.mu.Unlock()
		if !found || s.now().After(c.until) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(c.keyAuth))
	})
}

// ---- certificates for single play addresses (#190) ----------------------------

// namedDir holds them, one file per name (<name>.pem: key and chain).
const namedDir = "names"

// validName is a DNS name a named certificate may be stored under (it
// becomes a file name).
func validName(name string) bool {
	if name == "" || len(name) > 253 || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// SetNamed installs the certificate for one play address (a DNS name):
// checked as a pair, valid now and naming it, written 0600 (a temporary file,
// then renamed) and served at once to viewers that ask for that name.
// Empty certPEM removes the name's certificate.
func (s *Store) SetNamed(name string, certPEM, keyPEM []byte) error {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if !validName(name) {
		return errors.New("certs: not a DNS name: " + name)
	}
	s.setMu.Lock()
	defer s.setMu.Unlock()
	dir := filepath.Join(s.dir, namedDir)
	path := filepath.Join(dir, name+".pem")
	if len(certPEM) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		s.putNamed(name, nil)
		return nil
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return err
	}
	now := s.now()
	if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore.Add(-time.Hour)) {
		return errors.New("certs: certificate not valid now")
	}
	if leaf.VerifyHostname(name) != nil {
		return errors.New("certs: certificate does not name " + name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeAtomic(path, append(append([]byte(nil), keyPEM...), certPEM...)); err != nil {
		return err
	}
	c.Leaf = leaf
	s.putNamed(name, &c)
	return nil
}

func (s *Store) putNamed(name string, c *tls.Certificate) {
	next := map[string]*tls.Certificate{}
	if m := s.named.Load(); m != nil {
		for k, v := range *m {
			next[k] = v
		}
	}
	if c == nil {
		delete(next, name)
	} else {
		next[name] = c
	}
	s.named.Store(&next)
}

// Named lists the certificates for single play addresses, by name.
func (s *Store) Named() map[string]*x509.Certificate {
	out := map[string]*x509.Certificate{}
	if m := s.named.Load(); m != nil {
		for k, c := range *m {
			out[k] = c.Leaf
		}
	}
	return out
}

// loadNamed reads the stored named certificates (a broken file is left out).
func (s *Store) loadNamed() {
	ents, err := os.ReadDir(filepath.Join(s.dir, namedDir))
	if err != nil {
		return
	}
	next := map[string]*tls.Certificate{}
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".pem")
		if !ok || !validName(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.dir, namedDir, e.Name()))
		if err != nil {
			continue
		}
		c, err := tls.X509KeyPair(b, b)
		if err != nil {
			continue
		}
		if c.Leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
			continue
		}
		next[name] = &c
	}
	s.named.Store(&next)
}

// writeAtomic writes b 0600 into path through a temporary file, synced,
// then renamed (no half-written key and chain).
func writeAtomic(path string, b []byte) error {
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(b)
	if werr == nil {
		werr = f.Chmod(0o600)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}
