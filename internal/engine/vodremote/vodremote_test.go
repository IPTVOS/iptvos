package vodremote

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func film(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251)
	}
	return b
}

// serveRelay is a viewer's server that passes src on.
func serveRelay(t *testing.T, src func(*http.Request) Source) (*httptest.Server, *atomic.Value) {
	t.Helper()
	rl := New([]byte("a key"))
	rl.ResumeWait = time.Millisecond
	var last atomic.Value
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := rl.Serve(w, r, Request{Source: src(r), ID: r.URL.Path[:2], Sealed: r.URL.Query().Get("u"),
			Link: func(s, ext string) string { return "x" + ext + "?u=" + url.QueryEscape(s) }})
		if err != nil {
			last.Store(err)
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
	}))
	t.Cleanup(s.Close)
	return s, &last
}

func fixed(u string) func(*http.Request) Source {
	return func(*http.Request) Source { return Source{URL: u, Private: true} }
}

func get(t *testing.T, u, rng string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestRangeAndHeaders(t *testing.T) {
	data := film(1 << 20)
	var ua, ref, cookie atomic.Value
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua.Store(r.UserAgent())
		ref.Store(r.Referer())
		cookie.Store(r.Header.Get("Cookie"))
		w.Header().Set("Content-Type", "application/force-download")
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(data))
	}))
	defer src.Close()
	s, _ := serveRelay(t, func(*http.Request) Source {
		return Source{URL: src.URL + "/f.mkv", UserAgent: "Box/1", Cookie: "a=b", Headers: map[string]string{"Referer": "http://ref.test/"}, Private: true}
	})
	resp, b := get(t, s.URL+"/1", "bytes=1000-1999")
	if resp.StatusCode != 206 || !bytes.Equal(b, data[1000:2000]) || resp.Header.Get("Content-Range") != "bytes 1000-1999/1048576" {
		t.Fatalf("%d %v %d", resp.StatusCode, resp.Header, len(b))
	}
	if resp.Header.Get("Content-Type") != "video/x-matroska" {
		t.Fatalf("type %q", resp.Header.Get("Content-Type"))
	}
	if ua.Load() != "Box/1" || ref.Load() != "http://ref.test/" || cookie.Load() != "a=b" {
		t.Fatalf("the source saw %v %v %v", ua.Load(), ref.Load(), cookie.Load())
	}
	if resp, _ := get(t, s.URL+"/1", "bytes=9999999-"); resp.StatusCode != 416 {
		t.Fatalf("past the end: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodHead, s.URL+"/1", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.ContentLength != 1<<20 {
		t.Fatalf("HEAD %v %v", resp, err)
	}
}

// A source that cuts the connection again and again: the viewer gets every
// byte in one answer.
func TestSourceBreaksOff(t *testing.T) {
	data := film(3 << 20)
	var asked atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		var from, to int64 = 0, int64(len(data)) - 1
		if v := r.Header.Get("Range"); v != "" {
			a, z, _ := strings.Cut(strings.TrimPrefix(v, "bytes="), "-")
			from, _ = strconv.ParseInt(a, 10, 64)
			if z != "" {
				to, _ = strconv.ParseInt(z, 10, 64)
			}
			w.Header().Set("Content-Range", "bytes "+strconv.FormatInt(from, 10)+"-"+strconv.FormatInt(to, 10)+"/"+strconv.Itoa(len(data)))
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
		if from > 0 {
			w.WriteHeader(206)
		}
		part := data[from : to+1]
		if len(part) > 700_000 {
			_, _ = w.Write(part[:700_000])
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write(part)
	}))
	defer src.Close()
	s, _ := serveRelay(t, fixed(src.URL+"/f.mp4"))
	if resp, b := get(t, s.URL+"/1", ""); resp.StatusCode != 200 || !bytes.Equal(b, data) {
		t.Fatalf("whole: %d, %d of %d bytes", resp.StatusCode, len(b), len(data))
	}
	if asked.Load() < 4 {
		t.Fatalf("asked %d times", asked.Load())
	}
	if resp, b := get(t, s.URL+"/1", "bytes=100-"); resp.StatusCode != 206 || !bytes.Equal(b, data[100:]) {
		t.Fatalf("from 100: %d, %d bytes", resp.StatusCode, len(b))
	}
}

// Another file under the same address: never mixed into the first one.
func TestChangedFileIsNotMixed(t *testing.T) {
	data := film(1 << 20)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", "bytes 500000-600000/700000")
			w.WriteHeader(206)
			_, _ = w.Write(make([]byte, 100001))
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data[:500_000])
		panic(http.ErrAbortHandler)
	}))
	defer src.Close()
	s, _ := serveRelay(t, fixed(src.URL+"/f.mp4"))
	if _, b := get(t, s.URL+"/1", ""); len(b) > 500_000 || !bytes.Equal(b, data[:len(b)]) {
		t.Fatalf("%d bytes", len(b))
	}
}

func TestHLSTitle(t *testing.T) {
	seg := film(40_000)
	mux := http.NewServeMux()
	src := httptest.NewServer(mux)
	defer src.Close()
	mux.HandleFunc("/user/pass/f.m3u8", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/cdn/master.m3u8?k=1", 302)
	})
	mux.HandleFunc("/cdn/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "#EXTM3U\r\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"x\",URI=\"audio.m3u8\"\r\n#EXT-X-STREAM-INF:BANDWIDTH=1\r\nv/media.m3u8\r\n")
	})
	mux.HandleFunc("/cdn/v/media.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-mpegURL")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"../k.key\"\n#EXTINF:4,\ns1.ts?tok=2\n#EXTINF:4,\n"+src.URL+"/cdn/v/s2\n#EXT-X-ENDLIST\n")
	})
	mux.HandleFunc("/cdn/v/s1.ts", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(seg) })
	s, last := serveRelay(t, fixed(src.URL+"/user/pass/f.m3u8"))

	resp, b := get(t, s.URL+"/1", "bytes=0-")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "mpegurl") {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
	if strings.Contains(string(b), "cdn") || strings.Contains(string(b), "audio.m3u8") {
		t.Fatalf("the source shows: %s", b)
	}
	var next string
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && l[0] != '#' {
			next = l
		}
	}
	_, b = get(t, s.URL+"/1/"+next, "")
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 7 || !strings.HasPrefix(lines[3], "x.ts?u=") || !strings.HasPrefix(lines[5], "x.ts?u=") || !strings.Contains(lines[1], `URI="x.key?u=`) {
		t.Fatalf("media playlist: %s", b)
	}
	if _, b := get(t, s.URL+"/1/"+lines[3], ""); !bytes.Equal(b, seg) {
		t.Fatalf("segment: %d bytes", len(b))
	}
	// a link of one title does not open for another
	if resp, _ := get(t, s.URL+"/2/"+lines[3], ""); resp.StatusCode != 502 || last.Load() == nil {
		t.Fatalf("another title's link: %d", resp.StatusCode)
	}
}

func TestRefused(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gone.mp4":
			http.Error(w, "x", 403)
		case "/user.mp4":
			http.Redirect(w, r, "http://u:p@"+r.Host+"/f.mp4", 302)
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<script>")
		}
	}))
	defer src.Close()
	for _, p := range []string{"/gone.mp4", "/page.mp4", "/user.mp4"} {
		s, last := serveRelay(t, fixed(src.URL+p))
		if resp, b := get(t, s.URL+"/1", ""); resp.StatusCode != 502 || strings.Contains(string(b), src.URL) {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, b)
		}
		if err := last.Load().(error); Refused(err) != (p == "/gone.mp4") {
			t.Fatalf("%s: %v", p, err)
		}
	}
	// the server's own network
	s, last := serveRelay(t, func(*http.Request) Source { return Source{URL: src.URL + "/f.mp4"} })
	if resp, _ := get(t, s.URL+"/1", ""); resp.StatusCode != 502 || last.Load().(error) != errPrivate {
		t.Fatalf("private: %d %v", resp.StatusCode, last.Load())
	}
	for a, want := range map[string]bool{"8.8.8.8": true, "::ffff:10.0.0.1": false, "100.64.1.1": false, "169.254.169.254": false, "fd00::1": false, "2001:4860:4860::8888": true} {
		if Public(netip.MustParseAddr(a)) != want {
			t.Errorf("Public(%s) = %v", a, !want)
		}
	}
}

func TestProviderProxy(t *testing.T) {
	var through atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "provider.test" || r.Header.Get("Proxy-Authorization") == "" {
			http.Error(w, "no", 407)
			return
		}
		through.Add(1)
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(film(1000))
	}))
	defer proxy.Close()
	p := strings.Replace(proxy.URL, "http://", "http://u:p@", 1)
	s, _ := serveRelay(t, func(*http.Request) Source { return Source{URL: "http://provider.test/f.mp4", Proxy: p, Private: true} })
	if resp, b := get(t, s.URL+"/1", ""); resp.StatusCode != 200 || len(b) != 1000 || through.Load() != 1 {
		t.Fatalf("%d %d %d", resp.StatusCode, len(b), through.Load())
	}
}

// A source that hangs is asked for the rest, and one that has another file
// by now is not joined to the first.
func TestSourceHangs(t *testing.T) {
	old := stallAfter
	stallAfter = 200 * time.Millisecond
	defer func() { stallAfter = old }()
	data := film(1 << 20)
	var asks atomic.Int32
	var other atomic.Bool
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("ETag", `"one"`)
		if asks.Add(1) == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		if other.Load() {
			w.Header().Set("ETag", `"two"`)
			r.Header.Del("If-Range")
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	}))
	defer src.Close()
	rl, _ := serveRelay(t, fixed(src.URL+"/f.mp4"))
	if _, body := get(t, rl.URL+"/ab", ""); !bytes.Equal(body, data) {
		t.Fatalf("%d of %d bytes", len(body), len(data))
	}
	asks.Store(0)
	other.Store(true)
	resp, err := http.Get(rl.URL + "/ab")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); len(body) != len(data)/2 {
		t.Fatalf("two files joined: %d bytes", len(body))
	}
}

func TestLoginOfTheAccount(t *testing.T) {
	a, b := Source{User: "line", Pass: "p w"}, Source{User: "acc", Pass: "o&her"}
	for link, want := range map[string]string{
		"http://p.example/movie/line/p%20w/7_1.ts":                   "http://p.example/movie/acc/o&her/7_1.ts",
		"http://p.example/s.ts?username=line&password=p+w&n=1":       "http://p.example/s.ts?username=acc&password=o%26her&n=1",
		"http://p.example/s.ts?password=p+w&username=line":           "http://p.example/s.ts?password=o%26her&username=acc",
		"http://p.example/s.ts?username=line&output=ts&password=p+w": "http://p.example/s.ts?username=acc&output=ts&password=o%26her",
		"http://p.example/s.ts?username=line&password=p+w2":          "", // another one
		"http://cdn.example/x/1.ts":                                  "",
		"http://p.example/films/alpha/seg1.ts":                       "",
	} {
		s := withoutLogin(link, a)
		if want == "" {
			want = link
		} else if strings.Contains(s, "line") {
			t.Fatal(s)
		}
		if got, _ := withLogin(s, b); got != want {
			t.Errorf("%s: %s", link, got)
		}
		if got, _ := withLogin(s, a); got != link {
			t.Errorf("back: %s", got)
		}
	}
	if got, err := withLogin(withoutLogin("http://p.example/movie/line/p%20w/7_1.ts", a), Source{}); err == nil {
		t.Fatalf("an address without its login: %q", got)
	}
	if l := "http://p.example/films/alpha/seg1.ts"; withoutLogin(l, Source{URL: "http://p.example/films/alpha/7.m3u8"}) != l {
		t.Fatal("folders taken for a login")
	}
}

func TestNamesBehindAProxy(t *testing.T) {
	for host, want := range map[string]bool{"p.example": true, "192.0.2.1": true, "127.0.0.1": false, "10.0.0.1": false, "::1": false,
		"localhost": false, "a.localhost": false, "db": false, "2130706433": false, "0x7f.1": false, "127.1": false, "127.0.0.0x1": false, "127.0.0.01": false, "box.local": false, "p.example.": true} {
		if publicName(host) != want {
			t.Error(host)
		}
	}
}
