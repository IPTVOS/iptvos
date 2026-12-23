package epg

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestFailedImportDueAgain: a source whose last import failed is tried again
// after an hour, not after its whole refresh interval; one imported well
// waits for the interval. Runs against IPTVOS_TEST_DATABASE_URL.
func TestFailedImportDueAgain(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name LIKE 'Due again test%'`) }
	clean()
	defer clean()
	add := func(name, ago, lastError string, enabled bool) int {
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url, refresh_hours, enabled, last_error, last_fetched_at)
			VALUES ($1, 'https://guide.example.com/x.xml.gz', 12, $4, $3, now() - $2::interval) RETURNING id`, name, ago, lastError, enabled).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	want := map[int]bool{
		add("Due again test: failed 2 hours ago", "2 hours", "download failed: 503", true):       true,
		add("Due again test: failed 10 minutes ago", "10 minutes", "download failed: 503", true): false,
		add("Due again test: fine 2 hours ago", "2 hours", "", true):                             false,
		add("Due again test: fine 13 hours ago", "13 hours", "", true):                           true,
		add("Due again test: failed, switched off", "2 hours", "download failed: 503", false):    false,
	}
	due, err := st.DueEPGSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[int]bool{}
	for _, s := range due {
		got[s.ID] = true
	}
	for id, w := range want {
		if got[id] != w {
			s, _ := st.EPGSourceByID(ctx, id)
			t.Errorf("%s: due %v, want %v", s.Name, got[id], w)
		}
	}
}

// TestImportInParts: a guide is stored while it is read (#551) – a programme
// listed twice is stored once (the first, in one part or across two), a
// channel whose element follows its programmes keeps its name; a guide past
// the size limit and a download that breaks off fail and the guide before
// stays; the import is noted while it runs, one the process did not live to
// finish is recorded as failed at the next start instead of being due at
// once, and a panel that stops in order leaves no such note. Runs against
// IPTVOS_TEST_DATABASE_URL.
func TestImportInParts(t *testing.T) {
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
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Parts import test'`)
		_, _ = pool.Exec(ctx, `DELETE FROM settings WHERE key = $1`, settingImporting)
	}
	clean()
	defer clean()
	now := time.Now().UTC().Truncate(time.Hour)
	at := func(m int) string { return now.Add(time.Duration(m) * time.Minute).Format("20060102150405 +0000") }
	n := parseBatch + 50 // more than one part
	var x strings.Builder
	x.WriteString(`<?xml version="1.0"?><tv><channel id="parts.one"><display-name>One</display-name></channel>`)
	for i := 0; i < n; i++ {
		ch := "parts.one"
		if i%2 == 1 {
			ch = "parts.late"
		}
		fmt.Fprintf(&x, `<programme channel="%s" start="%s" stop="%s"><title>Show %d</title></programme>`, ch, at(i), at(i+1), i)
	}
	fmt.Fprintf(&x, `<programme channel="parts.one" start="%s" stop="%s"><title>Listed twice</title></programme>`, at(0), at(1))
	fmt.Fprintf(&x, `<programme channel="parts.one" start="%s" stop="%s"><title>Listed twice in one part</title></programme>`, at(n-2), at(n-1))
	x.WriteString(`<channel id="parts.late"><display-name>Late</display-name></channel></tv>`)
	guide := x.String()

	var id int
	var duringImport string
	breaksOff := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		duringImport, _ = st.Setting(ctx, settingImporting, "")
		if breaksOff { // the connection ends before the guide does
			w.Header().Set("Content-Length", fmt.Sprint(len(guide)))
			w.Write([]byte(guide[:len(guide)-200]))
			return
		}
		w.Write([]byte(guide))
	}))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	newService := func() *Service {
		s := New(st, i18n.NewLogger(b, "en", slog.Default()))
		s.client = srv.Client()
		return s
	}
	s := newService()
	if err := pool.QueryRow(ctx, `INSERT INTO epg_sources (name, url) VALUES ('Parts import test', $1) RETURNING id`, srv.URL+"/guide.xml").Scan(&id); err != nil {
		t.Fatal(err)
	}
	src, err := st.EPGSourceByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	count := func() (c, p int) {
		_ = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM epg_channels WHERE source_id = $1), (SELECT count(*) FROM epg_programmes WHERE source_id = $1)`, id).Scan(&c, &p)
		return
	}
	for round := 1; round <= 2; round++ { // the second replaces the first
		nc, np, err := s.Import(ctx, src)
		if err != nil || nc != 2 || np != n {
			t.Fatalf("import %d: %d channels, %d programmes, %v, want 2 and %d", round, nc, np, err, n)
		}
		if c, p := count(); c != 2 || p != n {
			t.Fatalf("import %d: stored %d channels, %d programmes", round, c, p)
		}
	}
	var name, title, title2 string
	_ = pool.QueryRow(ctx, `SELECT name FROM epg_channels WHERE source_id = $1 AND channel_id = 'parts.late'`, id).Scan(&name)
	_ = pool.QueryRow(ctx, `SELECT title FROM epg_programmes WHERE source_id = $1 AND channel_id = 'parts.one' ORDER BY start LIMIT 1`, id).Scan(&title)
	_ = pool.QueryRow(ctx, `SELECT title FROM epg_programmes WHERE source_id = $1 AND channel_id = 'parts.one' ORDER BY start DESC LIMIT 1`, id).Scan(&title2)
	if want := fmt.Sprintf("Show %d", n-2); name != "Late" || title != "Show 0" || title2 != want {
		t.Fatalf("channel named %q (want Late), programmes listed twice stored as %q and %q (want the first of each: Show 0, %s)", name, title, title2, want)
	}
	if got, _ := st.EPGSourceByID(ctx, id); got.LastError != "" || got.ChannelCount != 2 || got.ProgrammeCount != n {
		t.Fatalf("source after the import: %+v", got)
	}
	if want := fmt.Sprintf("[%d]", id); duringImport != want {
		t.Fatalf("while the import ran %s = %q, want %q", settingImporting, duringImport, want)
	}
	if after, _ := st.Setting(ctx, settingImporting, ""); after != "[]" {
		t.Fatalf("after the import %s = %q, want []", settingImporting, after)
	}

	// past the download limit, with parts stored already: a failed import, the guide before stays
	old := maxGuide
	maxGuide = int64(len(guide)) - 10
	_, _, err = s.Import(ctx, src)
	maxGuide = old
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("a guide past the limit: %v, want ErrTooLarge", err)
	}
	if c, p := count(); c != 2 || p != n {
		t.Fatalf("after the failed import %d channels, %d programmes stay, want the guide before", c, p)
	}
	if got, _ := st.EPGSourceByID(ctx, id); got.LastError != ErrTooLarge.Error() {
		t.Fatalf("the failure on the source: %q", got.LastError)
	}

	// a download that breaks off, with parts stored already: a failed import too, not half a guide as a whole one
	breaksOff = true
	_, _, err = s.Import(ctx, src)
	breaksOff = false
	if err == nil || !strings.Contains(err.Error(), "the download broke off") {
		t.Fatalf("a download that breaks off: %v, want a failed import", err)
	}
	if c, p := count(); c != 2 || p != n {
		t.Fatalf("after the download that broke off %d channels, %d programmes stay, want the guide before", c, p)
	}
	if got, _ := st.EPGSourceByID(ctx, id); !strings.Contains(got.LastError, "the download broke off") {
		t.Fatalf("the failure on the source: %q", got.LastError)
	}

	// an import the process did not live to finish: recorded at the next start, once, and not due for an hour
	if _, err := pool.Exec(ctx, `UPDATE epg_sources SET last_error = '', last_fetched_at = now() - interval '13 hours' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, settingImporting, fmt.Sprintf("[%d, 2147483000]", id)); err != nil { // and one deleted since
		t.Fatal(err)
	}
	isDue := func() bool {
		due, err := st.DueEPGSources(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range due {
			if d.ID == id {
				return true
			}
		}
		return false
	}
	if !isDue() {
		t.Fatal("the source is not due before the start")
	}
	s = newService() // the panel starts again
	s.interrupted(ctx)
	if got, _ := st.EPGSourceByID(ctx, id); got.LastError != ErrInterrupted.Error() {
		t.Fatalf("after the start the source says %q, want the interrupted import", got.LastError)
	}
	if isDue() {
		t.Fatal("the interrupted import is due at once: the panel would start it with every start")
	}
	if after, _ := st.Setting(ctx, settingImporting, ""); after != "[]" {
		t.Fatalf("after the start %s = %q, want []", settingImporting, after)
	}
	if c, p := count(); c != 2 || p != n {
		t.Fatalf("the guide before went: %d channels, %d programmes", c, p)
	}
	if _, err := pool.Exec(ctx, `UPDATE epg_sources SET last_error = '' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	s.interrupted(ctx) // once per process
	if got, _ := st.EPGSourceByID(ctx, id); got.LastError != "" {
		t.Fatalf("recorded a second time: %q", got.LastError)
	}
	// the panel stops in order while an import runs (an update): its note goes, and nothing is noted after
	if err := st.SetSetting(ctx, settingImporting, fmt.Sprintf("[%d]", id)); err != nil {
		t.Fatal(err)
	}
	s.Stopping(ctx)
	if after, _ := st.Setting(ctx, settingImporting, ""); after != "[]" {
		t.Fatalf("after an orderly stop %s = %q, want []", settingImporting, after)
	}
	if _, _, err := s.Import(ctx, src); err != nil {
		t.Fatal(err)
	}
	if duringImport != "[]" {
		t.Fatalf("an import of a panel that is stopping was noted: %q", duringImport)
	}
}
