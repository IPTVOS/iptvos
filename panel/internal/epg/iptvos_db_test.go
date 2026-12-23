package epg

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// fakeWorker checks a signature as the Worker at epg.iptv-os.com does
// (IPTVOS/epg, worker/src/index.js): HMAC-SHA256 of "<panel>/<exp>", exp not
// past and at most 31 days ahead. It serves a made-up guide per country.
type fakeWorker struct {
	key   []byte
	hits  atomic.Int32
	files map[string]string
}

func workerSig(key []byte, panel string, exp int64) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(panel + "/" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

func (f *fakeWorker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.hits.Add(1)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 3 || parts[0] != "p" {
		http.NotFound(w, r)
		return
	}
	exp, err := strconv.ParseInt(r.URL.Query().Get("exp"), 10, 64)
	now := time.Now().Unix()
	if err != nil || exp < now || exp > now+31*24*3600 || !hmac.Equal([]byte(workerSig(f.key, parts[1], exp)), []byte(r.URL.Query().Get("sig"))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	body, ok := f.files[parts[2]]
	if !ok {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write([]byte(body))
}

// TestIPTVOSImportFollowsTheModule (K-229 WP5): with the EPG module an
// IPTV OS EPG source imports through the signed address; a forged signature
// gets nothing; when the module ends the source stops updating without any
// request, its guide stays and the reason is stored; when the module comes
// back the source is due at once. Runs against IPTVOS_TEST_DATABASE_URL.
func TestIPTVOSImportFollowsTheModule(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'Module test%'`) }
	clean()
	defer clean()

	now := time.Now().UTC().Truncate(time.Hour)
	at := func(h int) string { return now.Add(time.Duration(h) * time.Hour).Format("20060102150405 +0000") }
	guide := func(cc string, n int) string { // made-up channels: fictional ids, no real channel names
		var x strings.Builder
		x.WriteString(`<?xml version="1.0"?><tv>`)
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&x, `<channel id="test%d.%s"><display-name>Test Channel %d</display-name></channel>`, i, cc, i)
			for h := 0; h < 3; h++ {
				fmt.Fprintf(&x, `<programme channel="test%d.%s" start="%s" stop="%s"><title>Sample show %d</title></programme>`, i, cc, at(h), at(h+1), h)
			}
		}
		x.WriteString(`</tv>`)
		return x.String()
	}
	key := []byte(strings.Repeat("w", 40))
	worker := &fakeWorker{key: key, files: map[string]string{"xa.xml.gz": guide("xa", 3), "xb.xml.gz": guide("xb", 2),
		"index.json": `{"countries":{"xa":{"channels":3},"xb":{"channels":2}}}`}}
	srv := httptest.NewServer(worker)
	defer srv.Close()

	// HQ as the panel sees it: an address for panel l-test while the module runs
	var active atomic.Bool
	forge := false
	b, _ := i18n.Load("en")
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	s.SetIPTVOS(IPTVOS{
		Active: active.Load,
		Resolve: func(context.Context) (*Access, error) {
			exp := time.Now().Add(6 * time.Hour).Unix()
			sig := workerSig(key, "l-test", exp)
			if forge {
				sig = workerSig([]byte("not the key at all, made up........"), "l-test", exp)
			}
			return &Access{Base: srv.URL + "/p/l-test", Exp: exp, Sig: sig, ExpiresAt: time.Unix(exp, 0)}, nil
		},
		AllowHTTP: true,
	})
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: ptr("Module test xa"), URL: ptr(Scheme + "xa")})
	if err != nil {
		t.Fatal(err)
	}
	reload := func() *store.EPGSource {
		t.Helper()
		x, err := st.EPGSourceByID(ctx, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}

	// no module yet (no trial): the import fails at once, nothing asked, nothing fetched
	if _, _, err := s.Import(ctx, src); !errors.Is(err, ErrNotEntitled) {
		t.Fatalf("without the module: %v", err)
	}
	if worker.hits.Load() != 0 {
		t.Fatal("fetched without the module")
	}
	if k, _ := Reason(reload().LastError); k != "error.epg_not_entitled" {
		t.Fatalf("stored reason: %q", reload().LastError)
	}

	// the trial starts: the round makes the source due at once, the guide comes in
	active.Store(true)
	s.resumeIPTVOS(ctx)
	if due, _ := st.DueEPGSources(ctx); !hasSource(due, src.ID) {
		t.Fatal("the source is not due when the module starts")
	}
	nc, np, err := s.Import(ctx, reload())
	if err != nil || nc != 3 || np != 9 {
		t.Fatalf("with the trial: %d channels, %d programmes, %v", nc, np, err)
	}
	// a pack of every country through the same address
	pack, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: ptr("Module test all"), URL: ptr(Scheme + AllCountries)})
	if err != nil {
		t.Fatal(err)
	}
	if nc, np, err := s.Import(ctx, pack); err != nil || nc != 5 || np != 15 {
		t.Fatalf("the pack: %d %d %v", nc, np, err)
	}

	// a forged signature: the Worker says no, the guide before stays
	forge = true
	s.forgetIPTVOSAccess()
	if _, _, err := s.Import(ctx, reload()); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("forged: %v", err)
	}
	if x := reload(); x.ChannelCount != 3 || x.ProgrammeCount != 9 {
		t.Fatalf("the guide went with a refused download: %+v", x)
	}
	forge = false

	// the trial ends: no request, the guide stays, the reason is stored
	active.Store(false)
	hits := worker.hits.Load()
	s.resumeIPTVOS(ctx)
	if _, _, err := s.Import(ctx, reload()); !errors.Is(err, ErrNotEntitled) {
		t.Fatalf("after the trial: %v", err)
	}
	if worker.hits.Load() != hits {
		t.Fatal("fetched after the module ended")
	}
	x := reload()
	if x.ChannelCount != 3 || x.ProgrammeCount != 9 || x.LastError != ErrNotEntitled.Error() {
		t.Fatalf("after the trial: %+v", x)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM epg_programmes WHERE source_id = $1`, src.ID).Scan(&kept); err != nil || kept != 9 {
		t.Fatalf("listings kept: %d %v", kept, err)
	}
	// not due again for an hour (a failed import), so nothing runs each round
	if due, _ := st.DueEPGSources(ctx); hasSource(due, src.ID) {
		t.Fatal("an ended module's source is due at every round")
	}
	// bought: due at once again, and imports
	active.Store(true)
	s.resumeIPTVOS(ctx)
	if due, _ := st.DueEPGSources(ctx); !hasSource(due, src.ID) {
		t.Fatal("not due once bought")
	}
	if _, _, err := s.Import(ctx, reload()); err != nil || reload().LastError != "" {
		t.Fatalf("bought: %v %q", err, reload().LastError)
	}
}

func hasSource(list []store.EPGSource, id int) bool {
	for _, s := range list {
		if s.ID == id {
			return true
		}
	}
	return false
}

func ptr[T any](v T) *T { return &v }
