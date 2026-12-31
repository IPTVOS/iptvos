package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpTarget is a folder on an SFTP server.
type sftpTarget struct {
	conn net.Conn
	c    *ssh.Client
	f    *sftp.Client
	dir  string
	stop func() bool
}

func dialSFTP(ctx context.Context, r Remote) (remoteTarget, error) {
	t, err := dialSFTPKey(ctx, r, true)
	var none *ssh.AlgorithmNegotiationError
	if err != nil && r.HostKey != "" && errors.As(err, &none) {
		// it has no key of the accepted kind any more: see which one it shows
		return dialSFTPKey(ctx, r, false)
	}
	return t, err
}

// dialSFTPKey connects; accepted: it asks the server for the key of the
// accepted kind. Either way only the accepted key gets the password.
func dialSFTPKey(ctx context.Context, r Remote, accepted bool) (remoteTarget, error) {
	auth, err := sftpAuth(r.Secret)
	if err != nil {
		return nil, err
	}
	var wrong *HostKeyError
	cfg := &ssh.ClientConfig{User: r.User, Auth: auth, Timeout: 20 * time.Second}
	cfg.HostKeyCallback = func(_ string, _ net.Addr, key ssh.PublicKey) error {
		seen := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		if r.HostKey == "" || seen != r.HostKey { // before the password is sent
			wrong = &HostKeyError{Key: seen, Fingerprint: ssh.FingerprintSHA256(key), Was: r.HostKey}
			return wrong
		}
		return nil
	}
	if kind, _, ok := strings.Cut(r.HostKey, " "); ok && accepted { // the server may have several keys: ask for the accepted kind
		cfg.HostKeyAlgorithms = []string{kind}
		if kind == ssh.KeyAlgoRSA {
			cfg.HostKeyAlgorithms = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		}
	}
	addr := net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	conn, err := (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 15 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	t := &sftpTarget{conn: conn, dir: r.Path}
	t.stop = context.AfterFunc(ctx, func() { conn.Close() }) // the libraries take no context
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		t.close()
		if wrong != nil {
			return nil, wrong
		}
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	t.c = ssh.NewClient(sc, chans, reqs)
	if t.f, err = sftp.NewClient(t.c); err != nil {
		t.close()
		return nil, fmt.Errorf("SFTP: %w", err)
	}
	return t, nil
}

func isKey(secret string) bool { return strings.Contains(secret, "PRIVATE KEY-----") }

// sftpAuth: a private key in PEM, else a password (also asked for by keyboard-interactive).
func sftpAuth(secret string) ([]ssh.AuthMethod, error) {
	if isKey(secret) {
		k, err := ssh.ParsePrivateKey([]byte(strings.TrimSpace(secret) + "\n"))
		var locked *ssh.PassphraseMissingError
		if errors.As(err, &locked) {
			return nil, errors.New("the private key is protected by a passphrase: use one without")
		}
		if err != nil {
			return nil, errors.New("the private key cannot be read")
		}
		return []ssh.AuthMethod{ssh.PublicKeys(k)}, nil
	}
	return []ssh.AuthMethod{ssh.Password(secret), ssh.KeyboardInteractive(func(_, _ string, qs []string, echo []bool) ([]string, error) {
		out := make([]string, len(qs))
		for i := range qs {
			if echo[i] {
				return nil, errors.New("the server asks for more than the password")
			}
			out[i] = secret
		}
		return out, nil
	})}, nil
}

func (t *sftpTarget) path(name string) string {
	if t.dir == "" {
		return name
	}
	return path.Join(t.dir, name)
}

func (t *sftpTarget) put(ctx context.Context, name string, f io.ReaderAt, size int64) error {
	if t.dir != "" {
		if err := t.f.MkdirAll(t.dir); err != nil {
			return fmt.Errorf("folder %s: %w", t.dir, err)
		}
	}
	dst, part := t.path(name), t.path(name+".part") // a cut-off copy never looks like a backup
	w, err := t.f.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fmt.Errorf("%s: %w", part, err)
	}
	_ = w.Chmod(0o600) // not every server lets us
	_, err = w.ReadFromWithConcurrency(&stalling{r: io.NewSectionReader(f, 0, size), c: t.conn}, 16)
	if e := w.Close(); err == nil {
		err = e
	}
	_ = t.conn.SetDeadline(time.Time{})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		_ = t.f.Remove(part)
		return err
	}
	st, err := t.f.Stat(part)
	if err != nil {
		return err
	}
	if st.Size() != size {
		_ = t.f.Remove(part)
		return fmt.Errorf("%d of %d bytes arrived", st.Size(), size)
	}
	if err := t.f.PosixRename(part, dst); err != nil { // an extension most servers have
		_ = t.f.Remove(dst)
		return t.f.Rename(part, dst)
	}
	return nil
}

// stalling ends a connection on which nothing moves for two minutes.
type stalling struct {
	r io.Reader
	c net.Conn
}

func (s *stalling) Read(p []byte) (int, error) {
	_ = s.c.SetDeadline(time.Now().Add(2 * time.Minute))
	return s.r.Read(p)
}

func (t *sftpTarget) remove(_ context.Context, name string) error {
	if err := t.f.Remove(t.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (t *sftpTarget) close() {
	t.stop()
	if t.f != nil {
		t.f.Close()
	}
	if t.c != nil {
		t.c.Close()
	}
	t.conn.Close()
}
