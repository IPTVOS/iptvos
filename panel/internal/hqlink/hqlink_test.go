package hqlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// fakeHQ answers like the vendor app's panellink.go and logs every request.
type fakeHQ struct {
	mu       sync.Mutex
	log      []string
	polls    int
	approve  int // the poll that gets the token (0: never)
	deny     bool
	revoked  bool
	reports  []map[string]any
	badSig   bool
	startPub string
	origin   string // the HQ origin the start must be signed for
	// the module entitlement (entitlement_test.go): the document it answers with (nil: 503 no_key), or down
	entDoc func() string
	down   bool
	// the package with modules (package_test.go): answers /api/panel/v1/package and …/file
	pkg http.Handler
}

func (f *fakeHQ) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.log = append(f.log, r.Method+" "+r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		fail := func(status int, code string) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"x"}}`))
		}
		switch r.URL.Path {
		case "/api/panel/v1/link/start":
			var in struct {
				PanelID   string `json:"panel_id"`
				PublicKey string `json:"public_key"`
				Sig       string `json:"sig"`
				TS        int64  `json:"ts"`
			}
			_ = json.Unmarshal(body, &in)
			pub, _ := base64.StdEncoding.DecodeString(in.PublicKey)
			sig, _ := base64.StdEncoding.DecodeString(in.Sig)
			if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, signedMessage(f.origin, in.PanelID, in.PublicKey, in.TS), sig) {
				f.badSig = true
				fail(400, "bad_signature")
				return
			}
			if in.PanelID != PanelIDOf(ed25519.PublicKey(pub)) { // IPTV OS checks the ID is the key's
				f.badSig = true
				fail(400, "bad_panel_id")
				return
			}
			f.startPub = in.PublicKey
			_, _ = w.Write([]byte(`{"device_code":"dev1","user_code":"BCDF-GHJK","verification_uri":"http://evil.example/marketplace/link","verification_uri_complete":"http://evil.example/x","expires_in":600,"interval":2}`))
		case "/api/panel/v1/link/poll":
			f.polls++
			switch {
			case f.deny:
				fail(400, "access_denied")
			case f.approve != 0 && f.polls >= f.approve:
				_, _ = w.Write([]byte(`{"token":"ipl_secret_token_value","link_id":7,"account":"owner@example.com"}`))
			default:
				fail(400, "authorization_pending")
			}
		case "/api/panel/v1/report":
			if f.revoked || r.Header.Get("Authorization") != "Bearer ipl_secret_token_value" {
				fail(401, "unlinked")
				return
			}
			var m map[string]any
			_ = json.Unmarshal(body, &m)
			f.reports = append(f.reports, m)
			_, _ = w.Write([]byte(`{"ok":true,"account":"owner@example.com"}`))
		case "/api/panel/v1/entitlement":
			switch {
			case f.down:
				fail(502, "")
			case f.revoked || r.Header.Get("Authorization") != "Bearer ipl_secret_token_value":
				fail(401, "unlinked")
			case f.entDoc == nil:
				fail(503, "no_key")
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"document": f.entDoc()})
			}
		case "/api/panel/v1/package", "/api/panel/v1/package/file":
			if f.pkg == nil {
				fail(404, "not_found")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			f.pkg.ServeHTTP(w, r)
		case "/api/panel/v1/unlink":
			if r.Header.Get("Authorization") != "Bearer ipl_secret_token_value" {
				fail(401, "unlinked")
				return
			}
			f.revoked = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
}

func (f *fakeHQ) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func newBox(t *testing.T) *secure.Box {
	b, err := secure.NewBox("a-test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func usage(context.Context) (Usage, error) {
	return Usage{Lines: 12, LinesActive: 10, Resellers: 2, StreamServers: 1, Viewers: 3}, nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 480 {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestConfig(t *testing.T) {
	box := newBox(t)
	for hq, ok := range map[string]bool{"": true, "https://iptv-os.com": true, "https://iptv-os.com/": true, "http://iptv-os.com": false,
		"https://user:pw@iptv-os.com": false, "https://iptv-os.com/x": false, "ftp://iptv-os.com": false} {
		if s := New(hq, false, t.TempDir(), box, "2.0.0", nil); (s.ConfigError() == nil) != ok {
			t.Errorf("%q: config error %v", hq, s.ConfigError())
		}
	}
	if s := New("http://localhost:9", true, t.TempDir(), box, "2.0.0", nil); s.ConfigError() != nil {
		t.Errorf("HQ_ALLOW_HTTP: %v", s.ConfigError())
	}
	if _, err := New("http://iptv-os.com", false, t.TempDir(), box, "2.0.0", nil).Start(context.Background()); err == nil {
		t.Error("Start over plain http")
	}
}

// TestUnlinkedSendsNothing (K-03, K-117): a panel that is not linked makes no
// request – not at its start, not from the daily loop, not from "Report now",
// not from Unlink.
func TestUnlinkedSendsNothing(t *testing.T) {
	f := &fakeHQ{}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	ctx, cancel := context.WithCancel(context.Background())
	go s.Run(ctx)
	s.Wake()
	time.Sleep(100 * time.Millisecond)
	if err := s.ReportNow(ctx); !errors.Is(err, ErrNotLinked) {
		t.Error(err)
	}
	if err := s.Unlink(ctx); err != nil {
		t.Error(err)
	}
	_ = s.Status()
	cancel()
	if got := f.requests(); len(got) != 0 {
		t.Errorf("an unlinked panel sent %v", got)
	}
}

func TestLinkReportUnlink(t *testing.T) {
	f := &fakeHQ{approve: 2}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	dir := t.TempDir()
	box := newBox(t)
	s := New(hq.URL, true, dir, box, "2.0.0-beta.3", usage)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	p, err := s.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.UserCode != "BCDF-GHJK" || !strings.HasPrefix(p.VerificationURIComplete, hq.URL+"/marketplace/link?code=") {
		t.Errorf("pending: %+v (a link off HQ must be replaced by HQ's own)", p)
	}
	if st := s.Status(); st.Pending == nil || st.Linked || len(st.PanelID) != 32 {
		t.Errorf("status while pending: %+v", st)
	}
	waitFor(t, "the link", s.Linked)
	waitFor(t, "the first report", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.reports) == 1 })
	st := s.Status()
	if !st.Linked || st.Account != "owner@example.com" || st.Pending != nil {
		t.Errorf("status when linked: %+v", st)
	}
	// the report holds exactly the listed fields
	f.mu.Lock()
	rep := f.reports[0]
	f.mu.Unlock()
	var keys []string
	for k := range rep {
		keys = append(keys, k)
	}
	for k := range rep["usage"].(map[string]any) {
		keys = append(keys, "usage."+k)
	}
	sort.Strings(keys)
	want := "modules,usage,usage.lines,usage.lines_active,usage.resellers,usage.stream_servers,usage.viewers,version"
	if strings.Join(keys, ",") != want {
		t.Errorf("report fields %v, want %s", keys, want)
	}
	// on disk: sealed, never the token itself
	for _, name := range []string{"identity.json", "link.json"} {
		b, err := os.ReadFile(filepath.Join(dir, Dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "ipl_secret_token_value") {
			t.Errorf("%s holds the token in clear", name)
		}
		if fi, _ := os.Stat(filepath.Join(dir, Dir, name)); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", name, fi.Mode().Perm())
		}
	}
	// a restart keeps the link and the ID; another SECRET_KEY (a backup restored elsewhere) has none
	again := New(hq.URL, true, dir, box, "2.0.0-beta.3", usage)
	if !again.Linked() || again.Status().PanelID != st.PanelID {
		t.Error("the link did not survive a restart")
	}
	other, _ := secure.NewBox("another-secret-key-987654321")
	if o := New(hq.URL, true, dir, other, "2.0.0", usage); o.Linked() || o.Status().LastError != "key_changed" {
		t.Errorf("under another SECRET_KEY: linked %v, %+v", o.Linked(), o.Status())
	}
	// unlink: HQ is told, the link is forgotten; nothing more is sent
	if err := s.Unlink(ctx); err != nil {
		t.Fatal(err)
	}
	if s.Linked() || !f.revoked {
		t.Error("unlink")
	}
	n := len(f.requests())
	_ = s.ReportNow(ctx)
	s.Wake()
	time.Sleep(100 * time.Millisecond)
	if got := f.requests(); len(got) != n {
		t.Errorf("requests after unlinking: %v", got[n:])
	}
	if _, err := os.Stat(filepath.Join(dir, Dir, "link.json")); !os.IsNotExist(err) {
		t.Error("link.json kept after unlinking")
	}
}

// TestRevokedOnTheSite: a 401 at the report – unlinked by the account or the
// staff – and the panel shows itself as not linked.
func TestRevokedOnTheSite(t *testing.T) {
	f := &fakeHQ{approve: 1}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the link", s.Linked)
	f.mu.Lock()
	f.revoked = true
	f.mu.Unlock()
	if err := s.ReportNow(context.Background()); err == nil {
		t.Error("a revoked report passed")
	}
	if st := s.Status(); st.Linked || st.LastError != "unlinked_remote" {
		t.Errorf("after the site unlinked: %+v", st)
	}
}

func TestDeclinedAndCancelled(t *testing.T) {
	f := &fakeHQ{deny: true}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the refusal", func() bool { return s.Status().LastError == "denied" })
	if s.Linked() || s.Status().Pending != nil {
		t.Error("linked after a refusal")
	}
	f2 := &fakeHQ{}
	hq2 := httptest.NewServer(f2.handler(t))
	f2.origin = hq2.URL
	defer hq2.Close()
	s2 := New(hq2.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	if _, err := s2.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	s2.Cancel()
	n := len(f2.requests())
	time.Sleep(2500 * time.Millisecond)
	if got := f2.requests(); len(got) != n {
		t.Errorf("polled after cancelling: %v", got[n:])
	}
}

// TestStartRaces: a second Start replaces the first (its poll stops); a Cancel
// while a token is on its way hands the token back to HQ.
func TestStartRaces(t *testing.T) {
	f := &fakeHQ{}
	hq := httptest.NewServer(f.handler(t))
	f.origin = hq.URL
	defer hq.Close()
	s := New(hq.URL, true, t.TempDir(), newBox(t), "2.0.0", usage)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = s.Start(context.Background()) }()
	}
	wg.Wait()
	ok := 0
	for _, e := range errs {
		if e == nil {
			ok++
		} else if !errors.Is(e, ErrSuperseded) {
			t.Errorf("start: %v", e)
		}
	}
	if ok < 1 {
		t.Fatal("no start succeeded")
	}
	s.Cancel()
	n := len(f.requests())
	time.Sleep(2500 * time.Millisecond)
	if got := f.requests(); len(got) != n {
		t.Errorf("polled after cancelling the newest: %v", got[n:])
	}
	// approved at the moment the owner cancels: the token goes back to HQ
	f.mu.Lock()
	f.approve = 1
	f.mu.Unlock()
	if _, err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	p := s.pending
	s.pending = &Pending{} // as if the owner cancelled while the poll's answer was on its way
	s.mu.Unlock()
	_ = p
	waitFor(t, "the token handed back", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.revoked })
	if s.Linked() {
		t.Error("linked although cancelled")
	}
}
