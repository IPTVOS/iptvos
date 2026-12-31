package updates

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The release source of the installer and the host command (rel_get in
// deploy/install-panel.sh and deploy/panel/iptvos): with the release token a
// private repository's release files come through GitHub's API. These tests
// run the host command's rel_get (sourced with IPTVOS_LIB_ONLY=1) against a
// stand-in of GitHub's API and storage.

// TestReleaseSourceSame: both scripts carry the same lines.
func TestReleaseSourceSame(t *testing.T) {
	block := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i := strings.Index(s, "# ---- the release source")
		j := strings.Index(s, "# ---- end of the release source ----")
		if i < 0 || j < i {
			t.Fatalf("%s: no release source block", path)
		}
		return s[i:j]
	}
	if a, b := block("../../deploy/install-panel.sh"), block("../../deploy/panel/iptvos"); a != b {
		t.Fatal("the release source differs between install-panel.sh and panel/iptvos")
	}
}

type fakeGitHub struct {
	t        *testing.T
	token    string
	api, st  *httptest.Server
	mu       sync.Mutex
	apiAuth  []string // Authorization headers the API saw
	stAuth   []string // ... and the storage
	direct   bool     // answer the asset itself instead of a redirect
	notFound bool     // the storage loses the file
}

func newFakeGitHub(t *testing.T, token string, assets map[string]map[string]string) *fakeGitHub {
	f := &fakeGitHub{t: t, token: token}
	ids := map[string]string{} // id -> content
	n := 100
	tags := map[string][]map[string]any{}
	for tag, files := range assets {
		for name, body := range files {
			n++
			id := fmt.Sprint(n)
			ids[id] = body
			tags[tag] = append(tags[tag], map[string]any{"id": n, "name": name, "url": "unused"})
		}
	}
	f.st = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.stAuth = append(f.stAuth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if f.notFound {
			http.NotFound(w, r)
			return
		}
		body, ok := ids[strings.TrimPrefix(r.URL.Path, "/blob/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.st.Close)
	f.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		const pre = "/repos/IPTVOS/iptvos/releases/"
		switch {
		case strings.HasPrefix(r.URL.Path, pre+"tags/"):
			a, ok := tags[strings.TrimPrefix(r.URL.Path, pre+"tags/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "x", "assets": a})
		case strings.HasPrefix(r.URL.Path, pre+"assets/"):
			id := strings.TrimPrefix(r.URL.Path, pre+"assets/")
			if _, ok := ids[id]; !ok || r.Header.Get("Accept") != "application/octet-stream" {
				http.NotFound(w, r)
				return
			}
			if f.direct {
				_, _ = w.Write([]byte(ids[id]))
				return
			}
			http.Redirect(w, r, f.st.URL+"/blob/"+id+"?sig=x", http.StatusFound)
		case r.URL.Path == "/repos/IPTVOS/iptvos":
			_, _ = w.Write([]byte(`{"full_name":"IPTVOS/iptvos"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.api.Close)
	return f
}

// relGet runs rel_get BASE PATH OUT with the token file tok ("" none); the
// stand-ins serve plain HTTP, which the test switch allows.
func relGet(t *testing.T, f *fakeGitHub, tok, base, path string) (rc int, out, body string) {
	t.Helper()
	return relGetEnv(t, f, tok, base, path, "IPTVOS_TEST_ALLOW_HTTP=1")
}

func relGetEnv(t *testing.T, f *fakeGitHub, tok, base, path string, env ...string) (rc int, out, body string) {
	t.Helper()
	for _, c := range []string{"bash", "curl", "jq"} {
		if _, err := exec.LookPath(c); err != nil {
			t.Skip(c + " is not installed")
		}
	}
	lib, _ := filepath.Abs("../../deploy/panel/iptvos")
	dir := t.TempDir()
	dst := filepath.Join(dir, "out")
	cmd := exec.Command("bash", "-c", `. "$LIB"; rc=0; rel_get "$BASE" "$P" "$DST" || rc=$?; echo "rc=$rc"`)
	cmd.Env = append(os.Environ(), "IPTVOS_LIB_ONLY=1", "LIB="+lib, "BASE="+base, "P="+path, "DST="+dst,
		"IPTVOS_RELEASE_TOKEN="+tok, "IPTVOS_GITHUB_API="+f.api.URL, "IPTVOS_TEST_ALLOW_HTTP=")
	cmd.Env = append(cmd.Env, env...)
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	s := strings.TrimSpace(string(b))
	i := strings.LastIndex(s, "rc=")
	fmt.Sscan(s[i+3:], &rc)
	got, _ := os.ReadFile(dst)
	return rc, s[:i], string(got)
}

func TestReleaseSourceGitHubAPI(t *testing.T) {
	const token = "github_pat_0123456789abcdefghijKLMNOP_test"
	f := newFakeGitHub(t, token, map[string]map[string]string{
		"channels": {"beta": "2.1.0-beta.3\n", "beta.sig": "sig"},
		"v2.1.0":   {"SHA256SUMS": "sums\n"},
	})
	dir := t.TempDir()
	tok := filepath.Join(dir, "release-token")
	if err := os.WriteFile(tok, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const gh = "https://github.com/IPTVOS/iptvos/releases"

	// the asset by its tag and name, the redirect to the storage without the token
	rc, out, body := relGet(t, f, tok, gh, "channels/beta")
	if rc != 0 || body != "2.1.0-beta.3\n" {
		t.Fatalf("channel: rc %d, %q, %q", rc, out, body)
	}
	if rc, _, body := relGet(t, f, tok, gh, "v2.1.0/SHA256SUMS"); rc != 0 || body != "sums\n" {
		t.Fatalf("release file: rc %d, %q", rc, body)
	}
	f.mu.Lock()
	for _, a := range f.apiAuth {
		if a != "Bearer "+token {
			t.Fatalf("the API got %q", a)
		}
	}
	if len(f.stAuth) != 2 {
		t.Fatalf("storage requests: %d", len(f.stAuth))
	}
	for _, a := range f.stAuth {
		if a != "" {
			t.Fatal("the token went to the storage")
		}
	}
	f.mu.Unlock()

	// GitHub may answer the asset itself
	f.direct = true
	if rc, _, body := relGet(t, f, tok, gh, "channels/beta.sig"); rc != 0 || body != "sig" {
		t.Fatalf("direct answer: rc %d, %q", rc, body)
	}
	f.direct = false

	// not published: no release with the tag, no asset of the name
	if rc, _, _ := relGet(t, f, tok, gh, "v9.9.9/SHA256SUMS"); rc != 4 {
		t.Fatalf("no such release: rc %d", rc)
	}
	if rc, _, _ := relGet(t, f, tok, gh, "channels/stable"); rc != 4 {
		t.Fatalf("no such asset: rc %d", rc)
	}
	// the storage fails: an error, not "not published"
	f.notFound = true
	if rc, out, _ := relGet(t, f, tok, gh, "channels/beta"); rc != 1 || !strings.Contains(out, "storage answered HTTP 404") {
		t.Fatalf("storage 404: rc %d, %q", rc, out)
	}
	f.notFound = false

	// a refused token: a clear reason, the token never in the output
	if err := os.WriteFile(tok, []byte("github_pat_revoked_0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rc, out, _ = relGet(t, f, tok, gh, "channels/beta")
	if rc != 1 || !strings.Contains(out, "GitHub refused the release token") {
		t.Fatalf("refused token: rc %d, %q", rc, out)
	}
	if strings.Contains(out, "github_pat_") {
		t.Fatal("the token is in the output")
	}
}

// TestReleaseSourcePublic: without the token (or for a mirror) the public
// address, as before; the token never goes to a mirror.
func TestReleaseSourcePublic(t *testing.T) {
	f := newFakeGitHub(t, "github_pat_unused_0123456789abcdef", nil)
	var seen []string
	var mu sync.Mutex
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path == "/download/channels/stable" {
			_, _ = w.Write([]byte("2.0.0\n"))
			return
		}
		http.NotFound(w, r)
	}))
	defer mirror.Close()
	tok := filepath.Join(t.TempDir(), "release-token")
	if err := os.WriteFile(tok, []byte("github_pat_unused_0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tf := range []string{"", tok} {
		if rc, _, body := relGet(t, f, tf, mirror.URL, "channels/stable"); rc != 0 || body != "2.0.0\n" {
			t.Fatalf("mirror (token %q): rc %d %q", tf, rc, body)
		}
		if rc, _, _ := relGet(t, f, tf, mirror.URL, "channels/beta"); rc != 4 {
			t.Fatalf("mirror, not published: rc %d", rc)
		}
	}
	if len(f.apiAuth) != 0 {
		t.Fatal("a mirror went through GitHub's API")
	}
	if strings.Join(seen, "") != "" {
		t.Fatalf("the mirror got an Authorization header: %q", seen)
	}
}

// TestReleaseSourceHTTPSOnly: without the test switch plain HTTP is refused,
// for a mirror and for GitHub's API (the token never goes out unencrypted).
func TestReleaseSourceHTTPSOnly(t *testing.T) {
	const token = "github_pat_0123456789abcdefghijKLMNOP_test"
	f := newFakeGitHub(t, token, map[string]map[string]string{"channels": {"beta": "2.1.0\n"}})
	var hits int
	var mu sync.Mutex
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		_, _ = w.Write([]byte("2.0.0\n"))
	}))
	defer mirror.Close()
	if rc, _, body := relGetEnv(t, f, "", mirror.URL, "channels/stable"); rc == 0 || body != "" {
		t.Fatalf("plain HTTP mirror taken: rc %d %q", rc, body)
	}
	tok := filepath.Join(t.TempDir(), "release-token")
	if err := os.WriteFile(tok, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	if rc, _, body := relGetEnv(t, f, tok, "https://github.com/IPTVOS/iptvos/releases", "channels/beta"); rc == 0 || body != "" {
		t.Fatalf("plain HTTP API taken: rc %d %q", rc, body)
	}
	f.mu.Lock()
	n := len(f.apiAuth)
	f.mu.Unlock()
	if hits != 0 || n != 0 {
		t.Fatalf("plain HTTP requests made: mirror %d, API %d", hits, n)
	}
}

// TestUpdateKeepsReleaseBeforeRestart: `iptvos update` keeps the release
// files for the load balancers before it restarts the panel, whose rollout
// asks them to download that version from Main soon after it starts.
func TestUpdateKeepsReleaseBeforeRestart(t *testing.T) {
	b, err := os.ReadFile("../../deploy/panel/iptvos")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := strings.Index(s, "\ncmd_update() {")
	j := strings.Index(s[i+1:], "\n}\n")
	if i < 0 || j < 0 {
		t.Fatal("no cmd_update")
	}
	body := s[i : i+1+j]
	keep := strings.Index(body, "release_keep \"$new\"")
	// update_start restarts the panel; the last call is the install's (the
	// other one finishes an interrupted update, whose files were kept before)
	restart := strings.LastIndex(body, "\n  update_start\n")
	if !strings.Contains(s, "\nupdate_start() {") || strings.Contains(body, "systemctl restart iptvos-core") {
		t.Fatal("the panel's restart is not in update_start")
	}
	if keep < 0 || restart < 0 || keep > restart {
		t.Fatalf("release_keep at %d, the panel's restart at %d: the files must be kept first", keep, restart)
	}
}
