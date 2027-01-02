package streamlink

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// fakeSSH is an in-process SSH server for the install tests: root logs in
// with one password; each exec request goes to run, which answers with
// stdout, stderr and an exit code. It records the commands and their stdin,
// and everything a client does to log in: the test's "nothing was sent".
// It listens on 127.0.0.1 only and its keys are made for the test.
type fakeSSH struct {
	addr     string
	password string
	run      func(cmd, stdin string) (stdout, stderr string, exit int)

	mu       sync.Mutex
	kbdOnly  bool         // passwords only as keyboard-interactive answers
	hostKey  ssh.Signer   // its first host key (fingerprint, line)
	moreKeys []ssh.Signer // host keys of other kinds beside it
	onLogin  func()       // runs when a password arrives, before the answer
	cmds     []string
	stdins   []string
	conns    int      // TCP connections taken
	auths    []string // every login request, by method ("none" too)
	attempts []string // every password tried (password method)
	kbd      []string // every keyboard-interactive answer
}

// sent is what reached the server so far.
type sent struct{ conns, auths, passwords, kbd, cmds int }

func (f *fakeSSH) sent() sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return sent{f.conns, len(f.auths), len(f.attempts), len(f.kbd), len(f.cmds)}
}

// credentials is how many passwords or answers reached the server.
func (s sent) credentials() int { return s.passwords + s.kbd }

// newHostKey gives the server another host key (a reinstalled server, or
// someone else answering on its address) and returns it.
func (f *fakeSSH) newHostKey(t *testing.T) ssh.Signer {
	t.Helper()
	k := testHostKey(t)
	f.mu.Lock()
	f.hostKey = k
	f.mu.Unlock()
	return k
}

func (f *fakeSSH) askOnly(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kbdOnly = on
}

func (f *fakeSSH) key() ssh.PublicKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hostKey.PublicKey()
}

// fingerprint is the server's SHA256 host key fingerprint, as its console shows it.
func (f *fakeSSH) fingerprint() string { return ssh.FingerprintSHA256(f.key()) }

// line is the server's host key as the panel saves it.
func (f *fakeSSH) line() string { return keyLine(f.key()) }

func keyLine(k ssh.PublicKey) string { return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) }

// testECDSAKey is a host key of another kind than the usual one.
func testECDSAKey(t *testing.T) ssh.Signer {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func testHostKey(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func newFakeSSH(t *testing.T, password string, run func(cmd, stdin string) (string, string, int)) *fakeSSH {
	t.Helper()
	signer := testHostKey(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeSSH{addr: ln.Addr().String(), hostKey: signer, password: password, run: run}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return f
}

func (f *fakeSSH) port() int {
	_, p, _ := net.SplitHostPort(f.addr)
	n, _ := strconv.Atoi(p)
	return n
}

func (f *fakeSSH) commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.cmds...)
}

func (f *fakeSSH) serve(c net.Conn) {
	defer c.Close()
	f.mu.Lock()
	f.conns++
	hostKeys := append([]ssh.Signer{f.hostKey}, f.moreKeys...)
	onLogin, kbdOnly := f.onLogin, f.kbdOnly
	f.mu.Unlock()
	cfg := &ssh.ServerConfig{AuthLogCallback: func(_ ssh.ConnMetadata, method string, _ error) {
		f.mu.Lock()
		f.auths = append(f.auths, method)
		f.mu.Unlock()
	}}
	if kbdOnly {
		cfg.KeyboardInteractiveCallback = func(m ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			ans, err := ask("", "", []string{"Password: "}, []bool{false})
			if err != nil || len(ans) != 1 {
				return nil, io.EOF
			}
			f.mu.Lock()
			f.kbd = append(f.kbd, ans[0])
			f.mu.Unlock()
			if m.User() == "root" && ans[0] == f.password {
				return nil, nil
			}
			return nil, io.EOF
		}
	} else {
		cfg.PasswordCallback = func(m ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			f.mu.Lock()
			f.attempts = append(f.attempts, string(pw))
			f.mu.Unlock()
			if onLogin != nil {
				onLogin()
			}
			if m.User() == "root" && string(pw) == f.password {
				return nil, nil
			}
			return nil, io.EOF
		}
	}
	for _, k := range hostKeys {
		cfg.AddHostKey(k)
	}
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for req := range creqs {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				n := binary.BigEndian.Uint32(req.Payload[:4])
				cmd := string(req.Payload[4 : 4+n])
				_ = req.Reply(true, nil)
				stdin := ""
				if strings.Contains(cmd, "cat >") {
					b, _ := io.ReadAll(ch)
					stdin = string(b)
				}
				f.mu.Lock()
				f.cmds, f.stdins = append(f.cmds, cmd), append(f.stdins, stdin)
				f.mu.Unlock()
				out, errOut, code := f.run(cmd, stdin)
				_, _ = io.WriteString(ch, out)
				_, _ = io.WriteString(ch.Stderr(), errOut)
				st := make([]byte, 4)
				binary.BigEndian.PutUint32(st, uint32(code))
				_, _ = ch.SendRequest("exit-status", false, st)
				return
			}
		}()
	}
}

// phase is the lbinstall.sh phase of a recorded command and its arguments.
func phase(cmd string) (string, []string) {
	const p = "bash /root/iptvos-lb/lbinstall.sh "
	i := strings.Index(cmd, p)
	if i < 0 {
		return "", nil
	}
	rest := strings.TrimSuffix(cmd[i+len(p):], " </dev/null")
	var args []string
	for _, w := range strings.Split(rest, "' '") {
		args = append(args, strings.Trim(w, "'"))
	}
	return args[0], args[1:]
}
