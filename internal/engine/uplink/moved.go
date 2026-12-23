package uplink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// Moving Main to another server (#147). The new Main is restored from the
// old one's backup: the same link CA and token key come with it, so every
// load balancer's certificate stays valid and nothing enrolls again. What
// changes is the address an LB dials. It learns the new one in one of two
// ways:
//
//   - the `main_moved` control message (protocol 24) from the old Main,
//     signed with Main's token key (the LB has its public half from its
//     enrollment) for this LB and a short life, and only over the control
//     stream, whose server certificate chains to the link CA;
//   - by hand on the server (`iptv-agent main-address`, the operator's
//     `iptvos main-address`) when the old Main is gone.
//
// Either way the LB first checks the new address itself (ProbeMain): its
// certificate must chain to the link CA the LB already trusts and name the
// address's host. Only then is bundle.json rewritten (RepointIdentity) and
// the control stream opened there. Nobody without the link CA's key can
// take a load balancer over, whatever the message says.

// MsgMainMoved (protocol 24, #147) carries Moved: Main moved to another
// server; the LB checks the signature and the new address, keeps it and
// connects there. An agent before 24 ignores it (its operator re-points it
// with `iptvos main-address`).
const MsgMainMoved = "main_moved"

// MainMoved is the new address, signed by Main's token key.
type MainMoved struct {
	LB      uint32 `json:"lb"`
	URL     string `json:"url"` // the new control endpoint, https://host:port
	Expires int64  `json:"expires"`
	Sig     []byte `json:"sig"`
}

// MovedTTL is how long a signed new address is accepted.
const MovedTTL = 7 * 24 * time.Hour

// MovedSkew: how far ahead of this server's clock Main's may run (a message
// whose life looks longer than MovedTTL by more is refused).
const MovedSkew = 10 * time.Minute

// movedContext keeps a moved signature apart from the viewer tokens and
// the caches signed with the same key.
const movedContext = "iptv-os main moved v1\x00"

func movedPayload(lb uint32, u string, exp int64) []byte {
	var b bytes.Buffer
	b.WriteString(movedContext)
	var n [12]byte
	binary.BigEndian.PutUint32(n[:4], lb)
	binary.BigEndian.PutUint64(n[4:], uint64(exp))
	b.Write(n[:])
	b.WriteString(u)
	return b.Bytes()
}

// SignMoved signs the new address u for LB lb (Main side).
func SignMoved(key ed25519.PrivateKey, lb uint32, u string, now time.Time) MainMoved {
	exp := now.Add(MovedTTL).Unix()
	return MainMoved{LB: lb, URL: u, Expires: exp, Sig: ed25519.Sign(key, movedPayload(lb, u, exp))}
}

// ErrMovedRefused: a main_moved message that is not Main's, not for this
// LB, expired or with an address that is not a plain https host:port.
var ErrMovedRefused = errors.New("uplink: main_moved refused")

// VerifyMoved checks a main_moved message for LB lb with Main's public
// token key and returns the new address.
func VerifyMoved(pub ed25519.PublicKey, lb uint32, m *MainMoved, now time.Time) (string, error) {
	if m == nil || len(pub) != ed25519.PublicKeySize || len(m.Sig) != ed25519.SignatureSize {
		return "", ErrMovedRefused
	}
	if m.LB != lb {
		return "", fmt.Errorf("%w: for another server", ErrMovedRefused)
	}
	if now.Unix() > m.Expires || time.Unix(m.Expires, 0).Sub(now) > MovedTTL+MovedSkew {
		return "", fmt.Errorf("%w: expired", ErrMovedRefused)
	}
	if !ed25519.Verify(pub, movedPayload(m.LB, m.URL, m.Expires), m.Sig) {
		return "", fmt.Errorf("%w: bad signature", ErrMovedRefused)
	}
	u, err := NormalizeMainURL(m.URL)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrMovedRefused, err)
	}
	return u, nil
}

// loopbackMain lets tests on one machine name 127.0.0.1 (AllowLoopbackMain).
var loopbackMain atomic.Bool

// AllowLoopbackMain lets NormalizeMainURL take this machine's loopback
// address: for tests that run every Main on 127.0.0.1 only, never set by a
// program. It returns the earlier value.
func AllowLoopbackMain(ok bool) bool { return loopbackMain.Swap(ok) }

// NormalizeMainURL takes Main's control endpoint as https://host[:port]
// (port 8444 when none) and returns it as https://host:port; anything else
// (a path, a user, a query, another scheme, this machine's loopback or the
// "any" address, "localhost") is refused. A bare host or host:port is taken
// as https.
func NormalizeMainURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("no address")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("not an https://host:port address: %q", s)
	}
	host, port := u.Hostname(), u.Port()
	if host == "" || strings.ContainsAny(host, " /\\") {
		return "", fmt.Errorf("no host in %q", s)
	}
	if !loopbackMain.Load() {
		if a, err := netip.ParseAddr(host); err == nil && (a.Unmap().IsLoopback() || a.IsUnspecified()) {
			return "", fmt.Errorf("not another server: %q", s)
		}
		if h := strings.TrimSuffix(strings.ToLower(host), "."); h == "localhost" || strings.HasSuffix(h, ".localhost") {
			return "", fmt.Errorf("not another server: %q", s)
		}
	}
	if port == "" {
		port = "8444"
	}
	if p, err := net.LookupPort("tcp", port); err != nil || p <= 0 || p > 65535 {
		return "", fmt.Errorf("bad port in %q", s)
	}
	return "https://" + net.JoinHostPort(strings.ToLower(host), port), nil
}

// ProbeMain checks that a Main answers at u (https://host:port) with a
// certificate that chains to the link CA in cas and names u's host: a TLS
// handshake with the LB's client certificate. Nothing else is sent.
func ProbeMain(ctx context.Context, u string, cas *x509.CertPool, cert tls.Certificate) error {
	pu, err := url.Parse(u)
	if err != nil || pu.Scheme != "https" || pu.Host == "" {
		return fmt.Errorf("uplink: not an https address: %q", u)
	}
	d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second}, Config: &tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: cas, ServerName: pu.Hostname(), Certificates: []tls.Certificate{cert},
	}}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", pu.Host)
	if err != nil {
		var ve *tls.CertificateVerificationError
		if errors.As(err, &ve) {
			return fmt.Errorf("uplink: %s does not hold this server's link CA (another panel?): %w", pu.Host, err)
		}
		return fmt.Errorf("uplink: %s cannot be reached: %w", pu.Host, err)
	}
	return c.Close()
}

// RepointIdentity writes a new Main address into the identity in dir
// (bundle.json, 0600, through a temporary file and a rename): key,
// certificate and CA stay as they are.
func RepointIdentity(dir, mainURL string) error {
	u, err := NormalizeMainURL(mainURL)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "bundle.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var b map[string]json.RawMessage
	if err := json.Unmarshal(raw, &b); err != nil {
		return fmt.Errorf("uplink: %s: %w", path, err)
	}
	if _, ok := b["lb"]; !ok {
		return fmt.Errorf("uplink: %s is not an enrolled identity", path)
	}
	b["main_url"], _ = json.Marshal(u)
	out, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := writeFile0600(path+".new", out); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// Repoint is the whole check on an enrolled LB: the new address answers
// with this LB's link CA, then the identity in dir names it.
func Repoint(ctx context.Context, dir, mainURL string) (string, error) {
	u, err := NormalizeMainURL(mainURL)
	if err != nil {
		return "", err
	}
	id, err := LoadIdentity(dir)
	if err != nil {
		return "", err
	}
	if err := ProbeMain(ctx, u, id.CAs, id.TLS); err != nil {
		return "", err
	}
	return u, RepointIdentity(dir, u)
}
