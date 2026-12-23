package uplink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Bundle is what an LB gets at enrollment.
type Bundle struct {
	LB       uint32 `json:"lb"`
	CertPEM  []byte `json:"cert"`      // the LB's client certificate
	CAPEM    []byte `json:"ca"`        // Main's link CA
	TokenKey []byte `json:"token_key"` // Main's Ed25519 public key for viewer tokens
	HMACKey  []byte `json:"hmac_key"`  // the LB's key for cached passwords
	MainURL  string `json:"main_url"`  // the control endpoint, https://host:port
}

// CodeTTL is how long an enrollment code is valid.
const CodeTTL = 24 * time.Hour

// Enroller issues enrollment codes and answers enrollments (Main side).
// A code is used once; it carries part of the CA fingerprint so the LB can
// check Main's certificate on first contact. Codes live in memory: a Main
// restart voids the open ones (a new code is one click).
type Enroller struct {
	CA       *CA
	TokenKey ed25519.PublicKey
	MainURL  string
	// Store keeps a new LB: its id, certificate and HMAC key (the panel's
	// database). An error refuses the enrollment.
	Store func(lb uint32, cert *x509.Certificate, hmacKey []byte) error

	mu    sync.Mutex
	codes map[string]pending
	now   func() time.Time
}

type pending struct {
	lb      uint32
	expires time.Time
}

const fpChars = 32 // hex characters of the CA fingerprint in a code (128 bits)

// NewCode returns a one-time code for LB id lb: "<secret>.<fingerprint>".
func (e *Enroller) NewCode(lb uint32) string {
	var b [20]byte
	_, _ = rand.Read(b[:])
	secret := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.codes == nil {
		e.codes = map[string]pending{}
	}
	if e.now == nil {
		e.now = time.Now
	}
	now := e.now()
	for k, p := range e.codes { // forget codes that expired unused
		if now.After(p.expires) {
			delete(e.codes, k)
		}
	}
	e.codes[hashCode(secret)] = pending{lb: lb, expires: now.Add(CodeTTL)}
	return secret + "." + e.CA.Fingerprint()[:fpChars]
}

func hashCode(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return string(h[:])
}

type enrollRequest struct {
	Code   string `json:"code"`
	Public []byte `json:"public"` // the LB's Ed25519 public key
}

// ServeHTTP answers POST /lb/v1/enroll.
func (e *Enroller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var req enrollRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || len(req.Public) != ed25519.PublicKeySize {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	secret, _, _ := strings.Cut(req.Code, ".")
	e.mu.Lock()
	if e.now == nil {
		e.now = time.Now
	}
	p, ok := e.codes[hashCode(secret)]
	if ok {
		delete(e.codes, hashCode(secret)) // used once, also when it fails below
	}
	e.mu.Unlock()
	if !ok || e.now().After(p.expires) {
		http.Error(w, "unknown or expired code", http.StatusForbidden)
		return
	}
	cert, err := e.CA.IssueLB(p.lb, ed25519.PublicKey(req.Public), 10*365*24*time.Hour)
	if err != nil {
		http.Error(w, "issue failed", http.StatusInternalServerError)
		return
	}
	hk := make([]byte, 32)
	_, _ = rand.Read(hk)
	if e.Store != nil {
		if err := e.Store(p.lb, cert, hk); err != nil {
			http.Error(w, "store failed", http.StatusInternalServerError)
			return
		}
	}
	b := Bundle{LB: p.lb, CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}),
		CAPEM:    pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: e.CA.Cert.Raw}),
		TokenKey: e.TokenKey, HMACKey: hk, MainURL: e.MainURL}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(b)
}

// Enroll registers this LB with Main (LB side) and writes its identity to
// dir: key.pem, cert.pem, ca.pem and bundle.json, all 0600. enrollURL is
// Main's enrollment endpoint; Main's certificate must chain to a CA whose
// fingerprint starts with the one in the code.
func Enroll(ctx context.Context, enrollURL, code, dir string) (*Identity, error) {
	_, fp, ok := strings.Cut(code, ".")
	if !ok || len(fp) != fpChars {
		return nil, errors.New("uplink: malformed enrollment code")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(enrollURL)
	if err != nil || u.Scheme != "https" {
		return nil, errors.New("uplink: the enrollment URL must be https")
	}
	host := u.Hostname()
	var pinned *x509.Certificate
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the pinned-CA verification below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("uplink: Main sent no certificate")
			}
			for _, c := range cs.PeerCertificates[1:] {
				if !c.IsCA || subtle.ConstantTimeCompare([]byte(Fingerprint(c.Raw)[:fpChars]), []byte(fp)) != 1 {
					continue
				}
				// a full verification against the pinned CA: a server
				// certificate for this host, not an LB's client certificate
				pool := x509.NewCertPool()
				pool.AddCert(c)
				if _, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: pool, DNSName: host,
					KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err == nil {
					pinned = c
					return nil
				}
			}
			return errors.New("uplink: Main's certificate does not match the enrollment code")
		},
	}
	body, _ := json.Marshal(enrollRequest{Code: code, Public: pub})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, enrollURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsCfg},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("uplink: enrollment refused: %s", strings.TrimSpace(string(msg)))
	}
	var b Bundle
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&b); err != nil {
		return nil, err
	}
	if err := checkBundle(b, pinned, pub); err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	bj, _ := json.Marshal(struct {
		LB       uint32 `json:"lb"`
		TokenKey []byte `json:"token_key"`
		HMACKey  []byte `json:"hmac_key"`
		MainURL  string `json:"main_url"`
	}{b.LB, b.TokenKey, b.HMACKey, b.MainURL})
	// the key and the certificate must stay a pair: write everything to
	// temporary files first, then rename them in place
	files := []struct {
		name string
		data []byte
	}{
		{"key.pem", pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})},
		{"cert.pem", b.CertPEM}, {"ca.pem", b.CAPEM}, {"bundle.json", bj},
	}
	for _, f := range files {
		if err := writeFile0600(filepath.Join(dir, f.name+".new"), f.data); err != nil {
			return nil, err
		}
	}
	for _, f := range files {
		if err := os.Rename(filepath.Join(dir, f.name+".new"), filepath.Join(dir, f.name)); err != nil {
			return nil, err
		}
	}
	return LoadIdentity(dir)
}

func writeFile0600(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// checkBundle: the CA is the pinned one, the certificate is ours (our key,
// signed by that CA, for client use) and names an LB.
func checkBundle(b Bundle, pinned *x509.Certificate, pub ed25519.PublicKey) error {
	if pinned == nil {
		return errors.New("uplink: no pinned CA")
	}
	cb, _ := pem.Decode(b.CAPEM)
	if cb == nil || !bytes.Equal(cb.Bytes, pinned.Raw) {
		return errors.New("uplink: the bundle's CA is not the pinned one")
	}
	lb, _ := pem.Decode(b.CertPEM)
	if lb == nil {
		return errors.New("uplink: bad certificate in the bundle")
	}
	cert, err := x509.ParseCertificate(lb.Bytes)
	if err != nil {
		return err
	}
	if k, ok := cert.PublicKey.(ed25519.PublicKey); !ok || !k.Equal(pub) {
		return errors.New("uplink: the certificate is not for our key")
	}
	pool := x509.NewCertPool()
	pool.AddCert(pinned)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return fmt.Errorf("uplink: certificate: %w", err)
	}
	if id, ok := LBFromCert(cert); !ok || id != b.LB {
		return errors.New("uplink: the certificate names another LB")
	}
	if len(b.HMACKey) < 32 || len(b.TokenKey) != ed25519.PublicKeySize || !strings.HasPrefix(b.MainURL, "https://") {
		return errors.New("uplink: incomplete bundle")
	}
	return nil
}

// Identity is an enrolled LB's state.
type Identity struct {
	LB       uint32
	TLS      tls.Certificate
	CAs      *x509.CertPool
	TokenKey ed25519.PublicKey
	HMACKey  []byte
	MainURL  string
}

// LoadIdentity reads what Enroll wrote.
func LoadIdentity(dir string) (*Identity, error) {
	cert, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		return nil, err
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("uplink: bad ca.pem")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "bundle.json"))
	if err != nil {
		return nil, err
	}
	var b struct {
		LB       uint32 `json:"lb"`
		TokenKey []byte `json:"token_key"`
		HMACKey  []byte `json:"hmac_key"`
		MainURL  string `json:"main_url"`
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, err
	}
	return &Identity{LB: b.LB, TLS: cert, CAs: pool, TokenKey: b.TokenKey, HMACKey: b.HMACKey, MainURL: b.MainURL}, nil
}
