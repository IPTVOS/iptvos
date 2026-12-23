package streamlink

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// The SSH side of installing a load balancer (install.go): a root login with
// the password the operator typed, which lives only in memory for that one
// login. The server's host key is checked inside that same connection, in the
// key exchange, before any credential is sent: against the key in the
// server's record, or, while there is no record, against the SHA256
// fingerprint the operator read in the provider's console. Without either
// (the owner's decision of 19 Dec 2026: the fingerprint is optional) the key
// the server shows first is taken on first use: install.go saves it as the
// record, and from then on it decides as any saved key does. A key that was
// refused is never handed back as a value to trust.

var (
	errHostKeyChanged  = errors.New("streamlink: the server's SSH host key is not the one in its record")
	errHostKeyMismatch = errors.New("streamlink: the server's SSH host key does not match the fingerprint")
	errNoHostIdentity  = errors.New("streamlink: no SSH host identity to check the server against")
	errWrongPassword   = errors.New("streamlink: SSH login refused")
	errUnreachable     = errors.New("streamlink: SSH port not reachable")
)

const fingerprintPrefix = "SHA256:"

// parseHostFingerprint takes a complete OpenSSH SHA256 host key fingerprint
// in its canonical spelling and nothing else: "SHA256:" and the 43 characters
// of the unpadded base64 of a 32-byte digest. No trimming, no other hash, no
// other alphabet, no padding, no loose trailing bits: one key has exactly one
// spelling, so what is compared is what the operator read.
func parseHostFingerprint(s string) (string, bool) {
	if len(s) != len(fingerprintPrefix)+43 || !strings.HasPrefix(s, fingerprintPrefix) {
		return "", false
	}
	b, err := base64.RawStdEncoding.Strict().DecodeString(s[len(fingerprintPrefix):])
	if err != nil || len(b) != sha256.Size {
		return "", false
	}
	return s, true
}

// hostIdentity is what a server's host key must match before the login.
// pinned is the key in the server's record (an authorized_keys line);
// fingerprint is the operator's, for a server without a record; firstUse,
// for a server with neither, takes the key the server shows (ED25519 first)
// and holds the connection to it. A record always decides: fingerprint and
// firstUse are read only while pinned is empty, and firstUse only without a
// fingerprint. The zero value checks nothing and connects nowhere.
type hostIdentity struct {
	pinned      string
	fingerprint string
	firstUse    bool
}

// hostKeyRefused is a host key that did not match; keyType names the kind of
// key the server offered (never the key or its fingerprint).
type hostKeyRefused struct {
	err     error // errHostKeyChanged or errHostKeyMismatch
	keyType string
}

func (e *hostKeyRefused) Error() string { return e.err.Error() + " (" + e.keyType + ")" }
func (e *hostKeyRefused) Unwrap() error { return e.err }

// keyTypeName is a host key's kind in the words of ssh-keygen -l.
func keyTypeName(t string) string {
	switch {
	case t == ssh.KeyAlgoED25519:
		return "ED25519"
	case strings.HasPrefix(t, "ecdsa-"):
		return "ECDSA"
	case t == ssh.KeyAlgoRSA:
		return "RSA"
	}
	return "other"
}

// algorithmsOf are the host key algorithms of a key type (nil: a kind the
// panel does not ask for; the default list then leads to a refusal).
func algorithmsOf(keyType string) []string {
	switch keyType {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521:
		return []string{keyType}
	case ssh.KeyAlgoRSA:
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return nil
}

// noHostKeyOfKind: the key exchange found no host key algorithm in common.
func noHostKeyOfKind(err error) bool {
	var ne *ssh.AlgorithmNegotiationError
	return errors.As(err, &ne) && ne.What == "host key"
}

// sshClient is one root SSH connection.
type sshClient struct{ c *ssh.Client }

// sshDial logs in as root with password (used for this login only), after
// the server's host key matched want (on first use: the key it showed). It
// returns the key that matched as an authorized_keys line ("" when none did):
// a key that was refused is not returned. Without anything to check against
// it does not connect at all.
func sshDial(ctx context.Context, host string, port int, password string, want hostIdentity, timeout time.Duration) (*sshClient, string, error) {
	var pinned ssh.PublicKey
	var fingerprint string
	// ed25519 first: the key admins read with ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
	algos := []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	switch {
	case want.pinned != "":
		pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(want.pinned))
		if err != nil { // an unreadable record is no record to log in against
			return nil, "", errNoHostIdentity
		}
		pinned = pk
		// ask for the saved key's kind only: a server that got one more
		// host key since (an ed25519 next to its RSA) is still the server
		if a := algorithmsOf(pk.Type()); a != nil {
			algos = a
		}
	case want.fingerprint == "" && want.firstUse:
		// trust on first use: the default list, ED25519 first
	default:
		fp, ok := parseHostFingerprint(want.fingerprint)
		if !ok {
			return nil, "", errNoHostIdentity
		}
		fingerprint = fp
	}
	// the key exchange (and a later one on the same connection) runs the
	// check; the credentials below are given out only after it passed
	var mu sync.Mutex
	var verified string
	var refused error
	var first ssh.PublicKey // on first use: the key this connection showed first
	check := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		mu.Lock()
		defer mu.Unlock()
		ok := false
		switch {
		case pinned != nil:
			ok = subtle.ConstantTimeCompare(key.Marshal(), pinned.Marshal()) == 1
		case fingerprint != "":
			ok = subtle.ConstantTimeCompare([]byte(ssh.FingerprintSHA256(key)), []byte(fingerprint)) == 1
		default:
			// a later key exchange on the same connection must show the same key
			if first == nil {
				first = key
			}
			ok = subtle.ConstantTimeCompare(key.Marshal(), first.Marshal()) == 1
		}
		if !ok {
			err := errHostKeyMismatch
			if pinned != nil || fingerprint == "" {
				err = errHostKeyChanged
			}
			refused = &hostKeyRefused{err: err, keyType: keyTypeName(key.Type())}
			verified = ""
			return refused
		}
		verified = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		return nil
	}
	secret := func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if verified == "" || refused != nil {
			return "", errNoHostIdentity
		}
		return password, nil
	}
	cfg := &ssh.ClientConfig{
		User: "root",
		Auth: []ssh.AuthMethod{
			ssh.PasswordCallback(secret),
			// servers that take passwords only as keyboard-interactive
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				out := make([]string, len(questions))
				for i, q := range questions {
					if !echos[i] && strings.Contains(strings.ToLower(q), "password") {
						pw, err := secret()
						if err != nil {
							return nil, err
						}
						out[i] = pw
					}
				}
				return out, nil
			}),
		},
		Timeout:           timeout,
		HostKeyAlgorithms: algos,
		HostKeyCallback:   check,
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %s", errUnreachable, plainNetErr(err))
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	mu.Lock()
	seen, no := verified, refused
	mu.Unlock()
	if err != nil {
		conn.Close()
		switch {
		case no != nil:
			return nil, "", no
		case pinned != nil && seen == "" && noHostKeyOfKind(err):
			// the server has no key of the saved key's kind at all: it does
			// not show the saved key (the check above never got to run, so
			// nothing was sent). The library's own error decides, not a text
			// the other side could have written.
			return nil, "", &hostKeyRefused{err: errHostKeyChanged, keyType: "other"}
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, seen, errWrongPassword
		case ctx.Err() != nil:
			return nil, seen, ctx.Err()
		}
		return nil, seen, fmt.Errorf("SSH: %s", plainNetErr(err))
	}
	if no != nil || seen == "" { // never: a handshake does not end without the check
		sc.Close()
		return nil, "", errNoHostIdentity
	}
	_ = conn.SetDeadline(time.Time{})
	return &sshClient{c: ssh.NewClient(sc, chans, reqs)}, seen, nil
}

// plainNetErr is a network error without Go's operation prefixes.
func plainNetErr(err error) string {
	var op *net.OpError
	if errors.As(err, &op) && op.Err != nil {
		return op.Err.Error()
	}
	return err.Error()
}

func (c *sshClient) Close() { c.c.Close() }

// remoteError is a failed remote command: its exit code and the last lines
// of its error output.
type remoteError struct {
	code int
	out  string
}

func (e *remoteError) Error() string { return fmt.Sprintf("exit %d: %s", e.code, e.out) }

// run runs a command (its arguments quoted by the caller); stdin optional.
// It returns stdout; a non-zero exit is a *remoteError.
func (c *sshClient) run(ctx context.Context, cmd string, stdin io.Reader) (string, error) {
	s, err := c.c.NewSession()
	if err != nil {
		return "", err
	}
	defer s.Close()
	var out, errOut capBuffer
	s.Stdout, s.Stderr = &out, &errOut
	if stdin != nil {
		s.Stdin = stdin
	}
	done := make(chan error, 1)
	go func() { done <- s.Run(cmd) }()
	select {
	case <-ctx.Done():
		_ = s.Signal(ssh.SIGKILL)
		s.Close()
		// without a terminal the remote shell gets no hang-up and older
		// servers ignore the signal: end the install's phases by name
		if k, err := c.c.NewSession(); err == nil {
			done := make(chan struct{})
			go func() { _ = k.Run("pkill -KILL -f /root/iptvos-lb/lbinstall.sh"); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
			k.Close()
		}
		return "", ctx.Err()
	case err := <-done:
		if err != nil {
			var ee *ssh.ExitError
			if errors.As(err, &ee) {
				return out.String(), &remoteError{code: ee.ExitStatus(), out: lastLines(errOut.String(), 3)}
			}
			return out.String(), err
		}
		return strings.TrimSpace(out.String()), nil
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, " · ")
	if len(out) > 400 {
		out = out[:400] + "…"
	}
	return out
}

// shellQuote quotes a word for the remote shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// capBuffer keeps the first 64 KB written (stdout and stderr are copied in
// goroutines of their own).
type capBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (c *capBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if room := 64<<10 - c.b.Len(); room > 0 {
		if len(p) > room {
			c.b.Write(p[:room])
		} else {
			c.b.Write(p)
		}
	}
	return len(p), nil
}

func (c *capBuffer) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}
