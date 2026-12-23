package streamlink

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The host identity of a load balancer's SSH login (install_ssh.go), without
// a database: only the in-process SSH server on 127.0.0.1 with keys made here.

func TestParseHostFingerprint(t *testing.T) {
	good := ssh.FingerprintSHA256(testHostKey(t).PublicKey())
	if got, ok := parseHostFingerprint(good); !ok || got != good {
		t.Fatalf("a complete fingerprint was refused: %q", good)
	}
	digest := strings.TrimPrefix(good, "SHA256:")
	// the same digest with loose trailing bits: decodes to the same bytes in
	// a lenient decoder, so it must not pass as a second spelling
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	last := strings.IndexByte(alphabet, digest[42])
	loose := digest[:42] + string(alphabet[last|1])
	if b, err := base64.RawStdEncoding.DecodeString(loose); err != nil || len(b) != 32 {
		t.Fatalf("the test's loose spelling does not decode: %v", err)
	}
	bad := map[string]string{
		"empty":                "",
		"blank":                " ",
		"prefix only":          "SHA256:",
		"no prefix":            digest,
		"lower-case prefix":    "sha256:" + digest,
		"MD5 form":             "MD5:1b:5c:7e:6e:1c:9a:58:0a:3f:7e:92:11:2f:0e:5d:aa",
		"MD5 prefix":           "MD5:" + digest,
		"one character short":  good[:len(good)-1],
		"half of it":           good[:30],
		"one character long":   good + "A",
		"padded":               good + "=",
		"leading space":        " " + good,
		"trailing space":       good + " ",
		"trailing newline":     good + "\n",
		"URL alphabet":         "SHA256:" + strings.NewReplacer("+", "-", "/", "_").Replace(digest[:41]) + "-_",
		"loose trailing bits":  "SHA256:" + loose,
		"a character outside":  "SHA256:" + digest[:20] + "*" + digest[21:],
		"ssh-keygen -l line":   "256 " + good + " root@lb (ED25519)",
		"authorized_keys line": keyLine(testHostKey(t).PublicKey()),
		"a NUL inside":         "SHA256:" + digest[:20] + "\x00" + digest[21:],
		"SHA512 digest length": "SHA256:" + base64.RawStdEncoding.EncodeToString(make([]byte, 64)),
		"wildcard":             "SHA256:*",
	}
	for name, in := range bad {
		if got, ok := parseHostFingerprint(in); ok || got != "" {
			t.Errorf("%s: %q passed as a fingerprint", name, in)
		}
	}
}

func TestHostIdentityFor(t *testing.T) {
	k := testHostKey(t).PublicKey()
	saved, fp := keyLine(k), ssh.FingerprintSHA256(k)
	other := ssh.FingerprintSHA256(testHostKey(t).PublicKey())

	// no record: a complete fingerprint, or none at all (first use)
	if want, err := hostIdentityFor("", fp); err != nil || want != (hostIdentity{fingerprint: fp}) {
		t.Fatalf("first connect: %+v %v", want, err)
	}
	if want, err := hostIdentityFor("", ""); err != nil || want != (hostIdentity{firstUse: true}) {
		t.Fatalf("no fingerprint: %+v %v", want, err)
	}
	for _, in := range []string{" ", fp[:20], "sha256:" + fp[7:], fp + " ", saved} {
		if _, err := hostIdentityFor("", in); !errors.Is(err, errBadFingerprint) {
			t.Fatalf("%q: %v", in, err)
		}
	}
	// a record: it decides; a fingerprint may name it and never replaces it
	for _, in := range []string{"", fp} {
		if want, err := hostIdentityFor(saved, in); err != nil || want != (hostIdentity{pinned: saved}) {
			t.Fatalf("saved, %q: %+v %v", in, want, err)
		}
	}
	if want, err := hostIdentityFor(saved, other); !errors.Is(err, errHostPinned) || want != (hostIdentity{}) {
		t.Fatalf("saved, another key's fingerprint: %+v %v", want, err)
	}
	for _, in := range []string{"x", fp + " ", "SHA256:", saved} {
		if want, err := hostIdentityFor(saved, in); !errors.Is(err, errBadFingerprint) || want != (hostIdentity{}) {
			t.Fatalf("saved, %q: %+v %v", in, want, err)
		}
	}
}

// TestHostKeyKinds: a server whose key is not ed25519, and one with keys of
// two kinds. The refusal names the kind that was offered and nothing else; a
// saved key is asked for by its own kind, so one more host key on the server
// does not look like another server.
func TestHostKeyKinds(t *testing.T) {
	ctx := context.Background()
	const pw = "synthetic-test-password"
	f := newFakeSSH(t, pw, func(string, string) (string, string, int) { return "hi", "", 0 })
	ec := testECDSAKey(t)
	f.mu.Lock()
	f.hostKey = ec // an ECDSA key only
	f.mu.Unlock()
	dial := func(want hostIdentity) (string, error) {
		c, seen, err := sshDial(ctx, "127.0.0.1", f.port(), pw, want, 5*time.Second)
		if c != nil {
			c.Close()
		}
		return seen, err
	}
	var hr *hostKeyRefused
	if _, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(testHostKey(t).PublicKey())}); !errors.As(err, &hr) || hr.keyType != "ECDSA" || !errors.Is(err, errHostKeyMismatch) {
		t.Fatalf("wrong fingerprint for an ECDSA server: %v", err)
	}
	if got := f.sent(); got != (sent{conns: 1}) {
		t.Fatalf("something was sent: %+v", got)
	}
	saved, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(ec.PublicKey())})
	if err != nil || saved != keyLine(ec.PublicKey()) {
		t.Fatalf("the ECDSA key's fingerprint: %v", err)
	}
	// the server gets an ed25519 key beside it (sshd offers that one first)
	ed := testHostKey(t)
	f.mu.Lock()
	f.hostKey, f.moreKeys = ed, []ssh.Signer{ec}
	f.mu.Unlock()
	if seen, err := dial(hostIdentity{pinned: saved}); err != nil || seen != saved {
		t.Fatalf("the saved ECDSA key after the server got an ed25519 key: %v", err)
	}
	// without a saved key the panel asks for ed25519 first: its fingerprint
	// passes, the ECDSA one is refused with the kind to read instead
	if _, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(ed.PublicKey())}); err != nil {
		t.Fatalf("the ed25519 fingerprint: %v", err)
	}
	before := f.sent()
	if _, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(ec.PublicKey())}); !errors.As(err, &hr) || hr.keyType != "ED25519" {
		t.Fatalf("the ECDSA fingerprint where ed25519 is offered: %v", err)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() {
		t.Fatalf("something was sent: %+v", got)
	}
	// a saved key of a kind the server no longer has: refused, nothing sent
	f.mu.Lock()
	f.moreKeys = nil
	f.mu.Unlock()
	if seen, err := dial(hostIdentity{pinned: saved}); !errors.Is(err, errHostKeyChanged) || seen != "" {
		t.Fatalf("the saved ECDSA key on a server without it: %v", err)
	}
	if code, _ := classify(ctx, func() error { _, err := dial(hostIdentity{pinned: saved}); return err }()); code != "host_key_changed" {
		t.Fatalf("the saved ECDSA key on a server without it: %s", code)
	}
	if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() {
		t.Fatalf("something was sent: %+v", got)
	}
	// an RSA-only server: by fingerprint, by its saved key, and still by its
	// saved key once it has an ed25519 key too
	rk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rs, err := ssh.NewSignerFromKey(rk)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.hostKey = rs
	f.mu.Unlock()
	if _, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(ed.PublicKey())}); !errors.As(err, &hr) || hr.keyType != "RSA" {
		t.Fatalf("wrong fingerprint for an RSA server: %v", err)
	}
	rsaSaved, err := dial(hostIdentity{fingerprint: ssh.FingerprintSHA256(rs.PublicKey())})
	if err != nil || rsaSaved != keyLine(rs.PublicKey()) {
		t.Fatalf("the RSA key's fingerprint: %v", err)
	}
	f.mu.Lock()
	f.hostKey, f.moreKeys = ed, []ssh.Signer{rs}
	f.mu.Unlock()
	if seen, err := dial(hostIdentity{pinned: rsaSaved}); err != nil || seen != rsaSaved {
		t.Fatalf("the saved RSA key after the server got an ed25519 key: %v", err)
	}
	// only the library's own "no host key algorithm in common" counts, not
	// those words in a text the other side can write
	if noHostKeyOfKind(errors.New("ssh: handshake failed: ssh: no common algorithm for key exchange; peer offered: [\"no common algorithm for host key\"]")) ||
		noHostKeyOfKind(&ssh.AlgorithmNegotiationError{}) {
		t.Error("a text passes as a missing host key kind")
	}
	for kt, want := range map[string]int{ssh.KeyAlgoED25519: 1, ssh.KeyAlgoECDSA384: 1, ssh.KeyAlgoRSA: 2, "x": 0} {
		if got := algorithmsOf(kt); len(got) != want {
			t.Errorf("algorithmsOf(%s) = %v", kt, got)
		}
	}
	if h, ok := cleanHost("::ffff:203.0.113.5"); !ok || h != "203.0.113.5" {
		t.Errorf("an IPv4 address written as IPv6: %q", h)
	}
}

// TestHostIdentityBeforeCredentials: whatever is wrong with the identity, the
// server sees no login request at all, not even the "none" method, and no
// password by either method; the refused key is not handed back.
func TestHostIdentityBeforeCredentials(t *testing.T) {
	ctx := context.Background()
	const pw = "synthetic-test-password"
	for _, kbdOnly := range []bool{false, true} {
		name := "password"
		if kbdOnly {
			name = "keyboard-interactive"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeSSH(t, pw, func(string, string) (string, string, int) { return "hi", "", 0 })
			f.kbdOnly = kbdOnly
			otherKey := testHostKey(t).PublicKey()
			dial := func(want hostIdentity) (*sshClient, string, error) {
				return sshDial(ctx, "127.0.0.1", f.port(), pw, want, 5*time.Second)
			}

			// nothing to check against: not even a connection
			for what, want := range map[string]hostIdentity{
				"nothing":               {},
				"half a fingerprint":    {fingerprint: f.fingerprint()[:30]},
				"a blank fingerprint":   {fingerprint: " "},
				"an unreadable record":  {pinned: "not a key"},
				"an unreadable record,": {pinned: "not a key", fingerprint: f.fingerprint()},
			} {
				c, seen, err := dial(want)
				if !errors.Is(err, errNoHostIdentity) || c != nil || seen != "" {
					t.Fatalf("%s: %v %q", what, err, seen)
				}
			}
			if got := f.sent(); got != (sent{}) {
				t.Fatalf("a login without an identity reached the server: %+v", got)
			}

			// another key than the fingerprint, another key than the record,
			// and a record that a matching fingerprint must not override
			refusals := []struct {
				what string
				want hostIdentity
				err  error
			}{
				{"wrong fingerprint", hostIdentity{fingerprint: ssh.FingerprintSHA256(otherKey)}, errHostKeyMismatch},
				{"changed key", hostIdentity{pinned: keyLine(otherKey)}, errHostKeyChanged},
				{"record against the request", hostIdentity{pinned: keyLine(otherKey), fingerprint: f.fingerprint()}, errHostKeyChanged},
			}
			for i, x := range refusals {
				c, seen, err := dial(x.want)
				if !errors.Is(err, x.err) || c != nil {
					t.Fatalf("%s: %v", x.what, err)
				}
				if seen != "" {
					t.Fatalf("%s: the refused key was handed back", x.what)
				}
				var hr *hostKeyRefused
				if !errors.As(err, &hr) || hr.keyType != "ED25519" {
					t.Fatalf("%s: key type %+v", x.what, hr)
				}
				if s := err.Error(); strings.Contains(s, f.fingerprint()) || strings.Contains(s, strings.Fields(f.line())[1]) {
					t.Fatalf("%s: the refused key is in the error: %s", x.what, s)
				}
				if got := f.sent(); got != (sent{conns: i + 1}) {
					t.Fatalf("%s: something was sent before the identity matched: %+v", x.what, got)
				}
			}
			before := f.sent()

			// the right fingerprint, then the saved key: one credential each
			c, seen, err := dial(hostIdentity{fingerprint: f.fingerprint()})
			if err != nil || seen != f.line() {
				t.Fatalf("right fingerprint: %v %q", err, seen)
			}
			if out, err := c.run(ctx, "echo hi", nil); err != nil || out != "hi" {
				t.Fatalf("run: %q %v", out, err)
			}
			c.Close()
			if got := f.sent().credentials() - before.credentials(); got != 1 {
				t.Fatalf("right fingerprint: %d credentials sent", got)
			}
			c, seen, err = dial(hostIdentity{pinned: f.line()})
			if err != nil || seen != f.line() {
				t.Fatalf("saved key: %v %q", err, seen)
			}
			c.Close()
			if got := f.sent().credentials() - before.credentials(); got != 2 {
				t.Fatalf("saved key: %d credentials sent", got)
			}
			if kbdOnly && f.sent().passwords != 0 {
				t.Fatal("this server takes no password method")
			}

			// the server gets another key: the saved one refuses it
			before = f.sent()
			f.newHostKey(t)
			if _, seen, err := dial(hostIdentity{pinned: seen}); !errors.Is(err, errHostKeyChanged) || seen != "" {
				t.Fatalf("new host key: %v %q", err, seen)
			}
			if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
				t.Fatalf("new host key: %+v after %+v", got, before)
			}
		})
	}
}

func TestClassifyHostIdentity(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		err          error
		code, detail string
	}{
		{&hostKeyRefused{err: errHostKeyMismatch, keyType: "ECDSA"}, "host_key_mismatch", "ECDSA"},
		{errHostKeyMismatch, "host_key_mismatch", ""},
		{&hostKeyRefused{err: errHostKeyChanged, keyType: "RSA"}, "host_key_changed", ""},
		{errHostPinned, "record_changed", ""},
		{errRecordChanged, "record_changed", ""},
		{errNoHostIdentity, "failed", ""},
	} {
		if code, detail := classify(ctx, c.err); code != c.code || detail != c.detail {
			t.Errorf("%v: %s %q", c.err, code, detail)
		}
	}
	for in, want := range map[string]string{ssh.KeyAlgoED25519: "ED25519", ssh.KeyAlgoECDSA256: "ECDSA", ssh.KeyAlgoECDSA521: "ECDSA", ssh.KeyAlgoRSA: "RSA", "x": "other"} {
		if got := keyTypeName(in); got != want {
			t.Errorf("keyTypeName(%s) = %s", in, got)
		}
	}
}

// TestHostIdentityFirstUse: without a record and without a fingerprint the
// key the server shows is taken (the owner's decision of 19 Dec 2026) and
// handed back to be saved; the password goes once, after the key exchange.
// From then on that key is the record: the server with another key gets no
// login request, and a fingerprint given for a first install still refuses
// another key before anything is sent.
func TestHostIdentityFirstUse(t *testing.T) {
	ctx := context.Background()
	const pw = "synthetic-test-password"
	for _, kbdOnly := range []bool{false, true} {
		name := "password"
		if kbdOnly {
			name = "keyboard-interactive"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeSSH(t, pw, func(string, string) (string, string, int) { return "hi", "", 0 })
			f.kbdOnly = kbdOnly
			dial := func(want hostIdentity) (*sshClient, string, error) {
				return sshDial(ctx, "127.0.0.1", f.port(), pw, want, 5*time.Second)
			}

			// first use: the key is taken, the login goes through once
			c, seen, err := dial(hostIdentity{firstUse: true})
			if err != nil || seen != f.line() {
				t.Fatalf("first use: %v %q", err, seen)
			}
			if out, err := c.run(ctx, "echo hi", nil); err != nil || out != "hi" {
				t.Fatalf("run: %q %v", out, err)
			}
			c.Close()
			if got := f.sent(); got.conns != 1 || got.credentials() != 1 {
				t.Fatalf("first use: %+v", got)
			}

			// a wrong password on first use: the key is still handed back
			// (it matched itself), the login is refused
			if c, seen, err := sshDial(ctx, "127.0.0.1", f.port(), pw+"nope", hostIdentity{firstUse: true}, 5*time.Second); !errors.Is(err, errWrongPassword) || c != nil || seen != f.line() {
				t.Fatalf("first use, wrong password: %v %q", err, seen)
			}

			// the saved key from now on: the same server passes ...
			c, again, err := dial(hostIdentity{pinned: seen})
			if err != nil || again != seen {
				t.Fatalf("saved key: %v %q", err, again)
			}
			c.Close()

			// ... a server with another key gets nothing
			f.newHostKey(t)
			before := f.sent()
			if c, refused, err := dial(hostIdentity{pinned: seen}); !errors.Is(err, errHostKeyChanged) || c != nil || refused != "" {
				t.Fatalf("pinned, changed key: %v %q", err, refused)
			}
			if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
				t.Fatalf("pinned, changed key: something was sent: %+v after %+v", got, before)
			}

			// a fingerprint given for a first install is still checked
			// before anything is sent, and firstUse beside it does not loosen it
			before = f.sent()
			for _, want := range []hostIdentity{
				{fingerprint: ssh.FingerprintSHA256(testHostKey(t).PublicKey())},
				{fingerprint: ssh.FingerprintSHA256(testHostKey(t).PublicKey()), firstUse: true},
			} {
				if c, refused, err := dial(want); !errors.Is(err, errHostKeyMismatch) || c != nil || refused != "" {
					t.Fatalf("given fingerprint, mismatch: %v %q", err, refused)
				}
			}
			if got := f.sent(); got.auths != before.auths || got.credentials() != before.credentials() || got.cmds != before.cmds {
				t.Fatalf("given fingerprint, mismatch: something was sent: %+v after %+v", got, before)
			}
		})
	}
}
