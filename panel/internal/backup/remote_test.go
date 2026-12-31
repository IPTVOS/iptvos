package backup

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpServer serves dir over SFTP to "backup" with the password or the key.
func sftpServer(t *testing.T, dir, password string, key ssh.PublicKey) (port int, hostKey string) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
			if c.User() == "backup" && string(p) == password {
				return nil, nil
			}
			return nil, errors.New("refused")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if key != nil && bytes.Equal(k.Marshal(), key.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("refused")
		},
	}
	cfg.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, creqs, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range creqs {
							_ = r.Reply(r.Type == "subsystem", nil)
						}
					}()
					go func() {
						srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(dir))
						if err == nil {
							_ = srv.Serve()
						}
						ch.Close()
					}()
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

func addBackup(t *testing.T, s *Service, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// there is a backup's name at the second place.
func there(s *Service, name string) string {
	return remoteName(s.RemoteState(context.Background()).ID, name)
}

func names(t *testing.T, dir string) string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

const day1, day2, day3 = "iptvos-20260101-030000-auto" + ext, "iptvos-20260102-030000-auto" + ext, "iptvos-20260103-030000-auto" + ext

func TestRemoteSFTP(t *testing.T) {
	s, st := newTestService(t)
	ctx := context.Background()
	dir := t.TempDir()
	port, hostKey := sftpServer(t, dir, "the password", nil)
	in := Remote{Kind: "sftp", Keep: 2, Host: "127.0.0.1", Port: port, User: "backup", Path: "panel/copies", Secret: "the password"}

	// the server's key is shown before the password is sent, and has to be accepted
	var hk *HostKeyError
	if _, err := s.SetRemote(ctx, in); !errors.As(err, &hk) || hk.Key != hostKey || hk.Was != "" {
		t.Fatalf("unknown host key: %v", err)
	}
	in.HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	if _, err := s.SetRemote(ctx, in); !errors.As(err, &hk) || hk.Was == "" {
		t.Fatalf("another host key: %v", err)
	}
	in.HostKey = hostKey
	bad := in
	bad.Secret = "wrong"
	if _, err := s.SetRemote(ctx, bad); err == nil {
		t.Fatal("a wrong password was taken")
	}
	if v, _ := s.Remote(ctx); v.Kind != "off" {
		t.Fatal("a place that did not work was stored")
	}
	if _, err := s.SetRemote(ctx, in); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(st[remoteKey], `"the password"`) {
		t.Fatal("the password is stored in plain text")
	}

	copies := filepath.Join(dir, "panel/copies")
	if got := names(t, copies); got != "" {
		t.Fatalf("left by the check: %s", got)
	}
	// somebody else's files there stay
	other := "iptvos-20250101-030000-auto" + ext
	if err := os.WriteFile(filepath.Join(copies, other), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, 3<<20+17)
	_, _ = rand.Read(big)
	addBackup(t, s, "iptvos-20251231-030000-auto"+ext, []byte("old")) // from before: only the newest is copied
	addBackup(t, s, day1, big)
	s.copyNew(ctx)
	if got, err := os.ReadFile(filepath.Join(copies, there(s, day1))); err != nil || !bytes.Equal(got, big) {
		t.Fatalf("copied: %v, problem %q", err, s.RemoteProblem(ctx))
	}
	manual := "iptvos-20260102-120000-manual" + ext
	addBackup(t, s, day2, []byte("two"))
	addBackup(t, s, manual, []byte("by hand"))
	addBackup(t, s, day3, []byte("three"))
	s.copyNew(ctx)
	if got, want := names(t, copies), strings.Join([]string{other, there(s, day2), there(s, manual), there(s, day3)}, " "); got != want {
		t.Fatalf("there: %s\nwant   %s", got, want)
	}

	// the secret is kept for the same account only
	in.Secret, in.Keep = "", 3
	if _, err := s.SetRemote(ctx, in); err != nil {
		t.Fatal(err)
	}
	moved := in
	moved.Host = "localhost"
	if _, err := s.SetRemote(ctx, moved); !errors.Is(err, ErrSecretNeeded) {
		t.Fatalf("the stored password for another server: %v", err)
	}
	// off and on again
	if v, err := s.SetRemote(ctx, Remote{Kind: "off"}); err != nil || v.Host == "" {
		t.Fatalf("off: %+v %v", v, err)
	}
	if _, err := s.SetRemote(ctx, in); err != nil {
		t.Fatalf("on again: %v", err)
	}
	if n := len(s.RemoteState(ctx).Files); n != 3 {
		t.Fatalf("known copies after off and on: %d", n)
	}
}

func TestRemoteSFTPKey(t *testing.T) {
	s, _ := newTestService(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := ssh.NewPublicKey(pub)
	dir := t.TempDir()
	port, hostKey := sftpServer(t, dir, "none", sp)
	// a pasted key often lost its last line break
	in := Remote{Kind: "sftp", Keep: 1, Host: "127.0.0.1", Port: port, User: "backup", HostKey: hostKey, Secret: strings.TrimSpace(string(pem.EncodeToMemory(block)))}
	if v, err := s.SetRemote(context.Background(), in); err != nil || !v.WithKey {
		t.Fatalf("%v, with key %v", err, v.WithKey)
	}
}

// failing is a place that can be switched off.
type failing struct {
	down  bool
	files map[string]int64
}

func (f *failing) put(_ context.Context, name string, _ io.ReaderAt, size int64) error {
	if f.down {
		return errors.New("disk quota exceeded")
	}
	f.files[name] = size
	return nil
}
func (f *failing) remove(_ context.Context, name string) error { delete(f.files, name); return nil }
func (f *failing) close()                                      {}

func TestRemoteFailure(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	f := &failing{files: map[string]int64{}}
	s.dial = func(context.Context, Remote) (remoteTarget, error) { return f, nil }
	if _, err := s.SetRemote(ctx, Remote{Kind: "sftp", Keep: 5, Host: "backup.example", User: "u", Secret: "p"}); err != nil {
		t.Fatal(err)
	}
	addBackup(t, s, day1, []byte("1"))
	s.copyNew(ctx)
	f.down = true
	addBackup(t, s, day2, []byte("22"))
	s.copyNew(ctx)
	if p := s.RemoteProblem(ctx); !strings.Contains(p, "quota") {
		t.Fatalf("problem: %q", p)
	}
	since := s.RemoteState(ctx).Since
	addBackup(t, s, day3, []byte("333"))
	s.copyNew(ctx)
	if got := s.RemoteState(ctx).Since; !got.Equal(since) {
		t.Fatal("a second failure started the count again")
	}
	f.down = false // what is missing is made up for
	s.copyNew(ctx)
	if p := s.RemoteProblem(ctx); p != "" || len(f.files) != 3 {
		t.Fatalf("after it works again: %q %v", p, f.files)
	}
	// a restored panel has the settings, not the list of copies: it deletes nothing
	r, _ := newTestService(t)
	r.st, r.dial = s.st, s.dial
	if _, err := r.SetRemote(ctx, Remote{Kind: "sftp", Keep: 1, Host: "backup.example", User: "u"}); err != nil {
		t.Fatal(err)
	}
	addBackup(t, r, "iptvos-20260201-030000-auto"+ext, []byte("new"))
	r.copyNew(ctx)
	if len(f.files) != 4 {
		t.Fatalf("a restored panel deleted copies: %v", f.files)
	}
}

func TestRemoteRun(t *testing.T) {
	s, _ := newTestService(t)
	f := &failing{files: map[string]int64{}}
	s.dial = func(context.Context, Remote) (remoteTarget, error) { return f, nil }
	addBackup(t, s, day1, []byte("1"))
	if _, err := s.SetRemote(context.Background(), Remote{Kind: "sftp", Keep: 5, Host: "backup.example", User: "u", Secret: "p"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.runRemote(ctx); close(done) }()
	for range 100 {
		if len(s.RemoteState(ctx).Files) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if len(f.files) != 1 {
		t.Fatalf("saving the place copied nothing: %v", f.files)
	}
}

// s3Server is a bucket in memory with the calls a copy needs.
type s3Server struct {
	mu    sync.Mutex
	files map[string][]byte
	parts map[string][]byte
	fail  int // so many parts are refused
	seen  []string
}

func (b *s3Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	q := r.URL.Query()
	b.seen = append(b.seen, r.Method+" "+r.URL.EscapedPath())
	key := strings.TrimPrefix(r.URL.Path, "/copies/")
	switch {
	case !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/"):
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<?xml version="1.0"?><Error><Code>AccessDenied</Code><Message>no</Message></Error>`)
	case r.Method == "POST" && q.Has("uploads"):
		fmt.Fprint(w, `<InitiateMultipartUploadResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><UploadId>u/1+2</UploadId></InitiateMultipartUploadResult>`)
	case r.Method == "PUT" && q.Has("partNumber"):
		if b.fail > 0 {
			b.fail--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		b.parts[q.Get("partNumber")] = body
		w.Header().Set("ETag", `"`+q.Get("partNumber")+`"`)
	case r.Method == "POST" && q.Get("uploadId") == "u/1+2":
		var all []byte
		for i := 1; i <= len(b.parts); i++ {
			all = append(all, b.parts[fmt.Sprint(i)]...)
		}
		b.files[key] = all
	case r.Method == "PUT":
		b.files[key] = body
	case r.Method == "HEAD":
		w.Header().Set("Content-Length", fmt.Sprint(len(b.files[key])))
	case r.Method == "DELETE":
		delete(b.files, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestRemoteS3(t *testing.T) {
	b := &s3Server{files: map[string][]byte{}, parts: map[string][]byte{}}
	srv := httptest.NewServer(b)
	defer srv.Close()
	s, _ := newTestService(t)
	ctx := context.Background()
	in := Remote{Kind: "s3", Keep: 3, Endpoint: srv.URL + "/", Bucket: "copies", Path: "/my panel/", AccessKey: "AK", Secret: "sk"}
	bad := in
	bad.AccessKey = "other"
	if _, err := s.SetRemote(ctx, bad); err == nil || !strings.Contains(err.Error(), "AccessDenied: no") {
		t.Fatalf("refused: %v", err)
	}
	v, err := s.SetRemote(ctx, in)
	if err != nil || v.Path != "my panel" || v.Region != "us-east-1" || len(b.files) != 0 {
		t.Fatalf("%+v %v, left %v", v, err, b.files)
	}
	s.dial = func(_ context.Context, r Remote) (remoteTarget, error) {
		x, err := newS3(r)
		x.part = 1000 // so the file goes in parts
		return x, err
	}
	data := make([]byte, 3333)
	_, _ = rand.Read(data)
	b.fail = 2
	addBackup(t, s, day1, data)
	s.copyNew(ctx)
	if !bytes.Equal(b.files["my panel/"+there(s, day1)], data) {
		t.Fatalf("copied: %d bytes, problem %q", len(b.files["my panel/"+there(s, day1)]), s.RemoteProblem(ctx))
	}
	b.fail = 100
	addBackup(t, s, day2, data)
	s.copyNew(ctx)
	if p := s.RemoteProblem(ctx); !strings.Contains(p, "503") || !strings.HasPrefix(b.seen[len(b.seen)-1], "DELETE /copies/my%20panel/") {
		t.Fatalf("a failed upload is not cancelled: %q, last call %s", p, b.seen[len(b.seen)-1])
	}
	for _, e := range []string{"", "ftp://x", "https://s3.example.com/bucket", "https://u:p@s3.example.com"} {
		in.Endpoint = e
		if _, err := s.SetRemote(ctx, in); err == nil {
			t.Fatalf("taken: %q", e)
		}
	}
}

// TestRemoteS3Live copies to a real storage: IPTVOS_TEST_S3=endpoint,bucket,key,secret.
func TestRemoteS3Live(t *testing.T) {
	p := strings.Split(os.Getenv("IPTVOS_TEST_S3"), ",")
	if len(p) != 4 {
		t.Skip("IPTVOS_TEST_S3 is not set")
	}
	x, err := newS3(Remote{Endpoint: p[0], Region: "us-east-1", Bucket: p[1], AccessKey: p[2], Secret: p[3], Path: "a b/ü+c"})
	if err != nil {
		t.Fatal(err)
	}
	x.part = 5 << 20
	data := make([]byte, 12<<20+5)
	_, _ = rand.Read(data)
	ctx := context.Background()
	for _, n := range []int{0, 7, len(data)} {
		if err := x.put(ctx, day1, bytes.NewReader(data[:n]), int64(n)); err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
	}
	if err := x.remove(ctx, day1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x.do(ctx, "HEAD", x.key(day1), nil, nil); err == nil {
		t.Fatal("still there after deleting")
	}
}

// A backup dated in the future (the clock was wrong once) does not keep the later ones from being copied.
func TestRemoteFutureName(t *testing.T) {
	s, _ := newTestService(t)
	ctx := context.Background()
	f := &failing{files: map[string]int64{}}
	s.dial = func(context.Context, Remote) (remoteTarget, error) { return f, nil }
	if _, err := s.SetRemote(ctx, Remote{Kind: "sftp", Keep: 5, Host: "backup.example", User: "u", Secret: "p"}); err != nil {
		t.Fatal(err)
	}
	future := "iptvos-20900101-030000-auto" + ext
	addBackup(t, s, future, []byte("f"))
	s.now = func() time.Time { return time.Date(2090, 1, 1, 3, 0, 1, 0, time.UTC) }
	s.copyNew(ctx)
	s.now = time.Now
	for _, day := range []string{day1, day2} {
		addBackup(t, s, day, []byte("1"))
		s.copyNew(ctx)
	}
	for _, name := range []string{future, day1, day2} {
		if _, ok := f.files[there(s, name)]; !ok {
			t.Errorf("%s is not copied: %v", name, f.files)
		}
	}
}

func TestRemoteTwoPanels(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	port, key := sftpServer(t, dir, "p", nil)
	for _, panel := range []string{"panel A", "panel B"} {
		s, _ := newTestService(t)
		if _, err := s.SetRemote(ctx, Remote{Kind: "sftp", Keep: 5, Host: "127.0.0.1", Port: port, User: "backup", HostKey: key, Secret: "p"}); err != nil {
			t.Fatal(err)
		}
		addBackup(t, s, day1, []byte(panel))
		s.copyNew(ctx)
		defer func() {
			if b, _ := os.ReadFile(filepath.Join(dir, there(s, day1))); string(b) != panel {
				t.Errorf("%s: its copy holds %q", panel, b)
			}
		}()
	}
}

// The server has no key of the accepted kind any more: the owner is asked about the new one.
func TestRemoteOtherKindOfHostKey(t *testing.T) {
	s, _ := newTestService(t)
	port, key := sftpServer(t, t.TempDir(), "p", nil)
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	_, err = s.SetRemote(context.Background(), Remote{Kind: "sftp", Keep: 5, Host: "127.0.0.1", Port: port, User: "backup", HostKey: old, Secret: "p"})
	var h *HostKeyError
	if !errors.As(err, &h) || h.Key != key || h.Was != old {
		t.Errorf("got %v", err)
	}
}

func TestRemotePlace(t *testing.T) {
	a := Remote{Kind: "s3", Endpoint: "https://s3.example.com", Bucket: "b", AccessKey: "1"}
	b := a
	b.AccessKey = "2"
	if a.place() != b.place() || a.account() == b.account() {
		t.Error("a renewed access key: the same place, but another secret")
	}
}
