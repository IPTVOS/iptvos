package emailblock

import (
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// memSettings are the settings in memory.
type memSettings map[string]string

func (m memSettings) Setting(_ context.Context, k, def string) (string, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return def, nil
}

func (m memSettings) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

// listServer answers for the lists by address, "not modified" to the ETag
// it gave out.
type listServer map[string]string

func (l listServer) RoundTrip(r *http.Request) (*http.Response, error) {
	list := l[r.URL.String()]
	tag := fmt.Sprintf(`"%x"`, crc32.ChecksumIEEE([]byte(list)))
	res := &http.Response{Request: r, Header: http.Header{"Etag": {tag}}, StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(list))}
	if r.Header.Get("If-None-Match") == tag {
		res.StatusCode, res.Status, res.Body = 304, "304 Not Modified", io.NopCloser(strings.NewReader(""))
	}
	return res, nil
}

func names(prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s%d.example\n", prefix, i)
	}
	return b.String()
}

// TestListsChange: a list that is removed and added again, or gets another
// address, works again at the next sync, and a domain on two lists stays
// blocked until both dropped it.
func TestListsChange(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = pool.Exec(context.Background(), `DELETE FROM disposable_domains`) }
	clean()
	defer clean()
	const urlA, urlB, urlC = "https://lists.example.com/a.txt", "https://lists.example.com/b.txt", "https://lists.example.com/c.txt"
	web := listServer{urlA: names("a", 400) + "both.example\n", urlB: names("b", 400) + "both.example\n", urlC: names("c", 150)}
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = web
	defer func() { http.DefaultClient.Transport = old }()
	g := New(pool, memSettings{}, func(source, err string) { t.Errorf("%s: %s", source, err) })
	step := func(in ...Source) {
		t.Helper()
		if in != nil {
			if err := g.SetSources(ctx, in); err != nil {
				t.Fatal(err)
			}
		}
		g.Sync(ctx, true)
	}
	blocked := func(what string, want bool, domains ...string) {
		t.Helper()
		for _, d := range domains {
			if g.Lookup(d).Blocked != want {
				t.Fatalf("%s: %s blocked %v, want %v (%+v)", what, d, !want, want, g.States(ctx))
			}
		}
	}
	a, b := Source{Name: "a", URL: urlA, Enabled: true}, Source{Name: "b", URL: urlB, Enabled: true}

	step(a, b)
	blocked("both lists", true, "a7.example", "b7.example", "both.example")
	step(b)
	blocked("a removed", false, "a7.example")
	blocked("a removed", true, "b7.example", "both.example")
	if _, ok := g.States(ctx)["a"]; ok {
		t.Fatal("the removed list keeps its state")
	}
	step(a, b)
	blocked("a added again", true, "a7.example", "b7.example", "both.example")
	// one list drops the domain, the other is unchanged
	web[urlA] = names("a", 401)
	step()
	blocked("a dropped it", true, "both.example")
	web[urlB] = names("b", 401)
	step()
	blocked("both dropped it", false, "both.example")
	// the same name at another address: a smaller list is no broken one
	a.URL = urlC
	step(a, b)
	blocked("a moved", true, "c7.example", "b7.example")
	blocked("a moved", false, "a7.example")
}
