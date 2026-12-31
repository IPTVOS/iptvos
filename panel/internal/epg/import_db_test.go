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

// TestBadGuideKeepsTheGood: a file that is broken, empty, without programmes
// from now on or in an encoding it does not name does not replace a guide that
// still has programmes; the source says why and how old the guide is that it
// uses.
// Runs against IPTVOS_TEST_DATABASE_URL.
func TestBadGuideKeepsTheGood(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Bad guide test'`) }
	clean()
	defer clean()
	guide := func(from time.Time, titles string) string {
		var x strings.Builder
		x.WriteString(`<?xml version="1.0" encoding="UTF-8"?><tv><channel id="bad.one"><display-name>One</display-name></channel>`)
		for i := range 100 {
			at := from.Add(time.Duration(i) * time.Hour).Format("20060102150405 +0000")
			fmt.Fprintf(&x, `<programme channel="bad.one" start="%s"><title>%s %d</title></programme>`, at, titles, i)
		}
		x.WriteString(`</tv>`)
		return x.String()
	}
	now := time.Now().UTC().Truncate(time.Hour)
	good, answer := guide(now, "Show"), ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	name := "Bad guide test"
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	answer = good
	if _, n, err := s.Import(ctx, src); err != nil || n != 100 {
		t.Fatalf("the good guide: %d programmes, %v", n, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE epg_sources SET last_ok_at = now() - interval '5 hours' WHERE id = $1`, src.ID); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ body, reason string }{
		"cut off":           {good[:len(good)/2], "error.epg_not_xmltv"},
		"damaged":           {strings.Replace(good, `<title>Show 50</title>`, `<title`, 1), "error.epg_not_xmltv"},
		"empty":             {"", "error.epg_no_channels"},
		"a page":            {"<html><body>Not here</body></html>", "error.epg_no_channels"},
		"channels only":     {good[:strings.Index(good, "<programme")] + "</tv>", "error.epg_no_programmes"},
		"run out":           {guide(now.Add(-6*24*time.Hour), "Old"), "error.epg_no_programmes"},
		"run out hours ago": {guide(now.Add(-102*time.Hour), "Old"), "error.epg_no_programmes"},
		"not what it says":  {guide(now, "Gr\xf6\xdfe"), "error.epg_charset"},
	} {
		answer = c.body
		if _, _, err := s.Import(ctx, src); err == nil {
			t.Errorf("%s: no error", name)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM epg_programmes WHERE source_id = $1 AND title LIKE 'Show %'`, src.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		got, err := st.EPGSourceByID(ctx, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		if key, _ := Reason(got.LastError); n != 100 || got.ProgrammeCount != 100 || key != c.reason {
			t.Errorf("%s: %d programmes of the guide before, the source says %q (%s), want 100 and %s", name, n, got.LastError, key, c.reason)
		}
		if got.LastOKAt == nil || time.Since(*got.LastOKAt).Round(time.Hour) != 5*time.Hour {
			t.Errorf("%s: the guide in use is from %v, want 5 hours ago", name, got.LastOKAt)
		}
	}
	answer = good
	if _, _, err := s.Import(ctx, src); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.EPGSourceByID(ctx, src.ID); got.LastError != "" || got.LastOKAt == nil || time.Since(*got.LastOKAt) > time.Minute {
		t.Errorf("after a good import again: %+v", got)
	}
	// what is still ahead is counted with the source's offset
	src.TimeOffset = 180
	answer = guide(now.Add(-101*time.Hour), "Moved")
	if _, n, err := s.Import(ctx, src); err != nil || n != 100 {
		t.Errorf("a guide that ended an hour and a half ago, 3 hours later by its offset: %d programmes, %v", n, err)
	}
}

// TestImperfectGuidesAreUsed: a guide with a flaw the panel took before gives
// a guide: at once when there is none or the one before has run out, and in
// place of one with programmes ahead when it reaches as far. Runs against
// IPTVOS_TEST_DATABASE_URL.
func TestImperfectGuidesAreUsed(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Imperfect guide test'`) }
	clean()
	defer clean()
	now := time.Now().UTC().Truncate(time.Hour)
	const hours = 60
	guide := func(from time.Time, titles, zone string) string {
		var x strings.Builder
		x.WriteString(`<?xml version="1.0" encoding="UTF-8"?><tv>`)
		for ch := range 10 {
			fmt.Fprintf(&x, `<channel id="imp.%d"><display-name>Imp %d</display-name></channel>`, ch, ch)
		}
		for ch := range 10 {
			for i := range hours {
				at := from.Add(time.Duration(i) * time.Hour).Format("20060102150405")
				fmt.Fprintf(&x, `<programme channel="imp.%d" start="%s%s"><title>%s %d</title></programme>`, ch, at, zone, titles, i)
			}
		}
		return x.String() + `</tv>`
	}
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	stored := func(id int, titles string) (n int) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM epg_programmes WHERE source_id = $1 AND title LIKE $2 || ' %'`, id, titles).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const all = 10 * hours
	fresh := guide(now, "New", " +0000")
	for name, c := range map[string]struct {
		body  string
		n     int  // programmes read
		ahead bool // it replaces a guide with programmes ahead
	}{
		"no end":             {strings.TrimSuffix(fresh, "</tv>"), all, true},
		"cut off at the end": {fresh[:len(fresh)-30], all - 1, true},
		"cut off half way":   {fresh[:strings.Index(fresh, `<programme channel="imp.5"`)], all / 2, false},
		"damaged half way":   {strings.Replace(fresh, `<programme channel="imp.5"`, `<<`, 1), all / 2, false},
		"utf8mb4":            {strings.Replace(fresh, "UTF-8", "utf8mb4", 1), all, true},
		"ANSI":               {strings.Replace(fresh, "UTF-8", "ANSI", 1), all, true},
		"utf-8-sig":          {strings.Replace(fresh, "UTF-8", "utf-8-sig", 1), all, true},
		"fractions":          {guide(now, "New", ".000 +0000"), all, true},
		"two zones":          {guide(now, "New", " +0000 UTC"), all, true},
		"an unknown zone":    {guide(now, "New", " XYZT"), all, true},
		"one bad time":       {strings.Replace(fresh, `start="2`, `start="x2`, 1), all - 1, true},
		"an illegal ref":     {strings.Replace(fresh, "New 7", "New &#x1F;7", 1), all, true},
		"stray bytes, large": {strings.Replace(fresh, "<tv>", "<tv><!--"+strings.Repeat("\xff"+strings.Repeat(" ", 2000), 40)+"-->", 1), all, true},
		"another encoding":   {strings.Replace(fresh, "<tv>", "<tv><!--"+strings.Repeat("\xff", 400)+"-->", 1), all, false},
	} {
		for _, before := range []string{"nothing", "run out", "ahead"} {
			clean()
			sn := "Imperfect guide test"
			src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &sn, URL: &srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			switch before {
			case "run out":
				answer = guide(now.Add(-70*time.Hour), "Old", " +0000")
			case "ahead":
				answer = guide(now.Add(-2*time.Hour), "Old", " +0000")
			}
			if before != "nothing" {
				if _, n, err := s.Import(ctx, src); err != nil || n != all {
					t.Fatalf("the guide before: %d, %v", n, err)
				}
			}
			answer = c.body
			_, _, err = s.Import(ctx, src)
			n := stored(src.ID, "New")
			if before == "ahead" && !c.ahead {
				if err == nil || n != 0 || stored(src.ID, "Old") != all {
					t.Errorf("%s: replaced a guide that reaches further (%d programmes, %v)", name, n, err)
				}
			} else if err != nil || n != c.n {
				t.Errorf("%s after %s: %d programmes, want %d, %v", name, before, n, c.n, err)
			}
		}
	}
	// a guide that has run out is used when there is no better one, and the source says so
	clean()
	sn := "Imperfect guide test"
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &sn, URL: &srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	answer = guide(now.Add(-70*time.Hour), "Old", " +0000")
	if _, n, err := s.Import(ctx, src); err != nil || n != all {
		t.Fatalf("a guide that has run out: %d, %v", n, err)
	}
	if got, _ := st.EPGSourceByID(ctx, src.ID); got.LastError != ErrNoProgrammes.Error() || got.ChannelCount != 10 {
		t.Errorf("the source after a guide that has run out: %+v", got)
	}
}

// TestImportKeepsThePast: most guides start now or today. What a channel had
// before the first programme of the new file stays for 7 days, without holes
// filled or programmes listed twice. Runs against IPTVOS_TEST_DATABASE_URL.
func TestImportKeepsThePast(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Past test'`) }
	clean()
	defer clean()
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(answer)) }))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	name := "Past test"
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Hour)
	progs := func(ch, title string, from, to int) string { // hours from now, one each
		var x strings.Builder
		fmt.Fprintf(&x, `<channel id="%s"><display-name>%s</display-name></channel>`, ch, ch)
		for h := from; h < to; h++ {
			fmt.Fprintf(&x, `<programme channel="%s" start="%s" stop="%s"><title>%s</title></programme>`, ch,
				now.Add(time.Duration(h)*time.Hour).Format("20060102150405"), now.Add(time.Duration(h+1)*time.Hour).Format("20060102150405"), title)
		}
		return x.String()
	}
	read := func(parts ...string) {
		t.Helper()
		answer = "<tv>" + strings.Join(parts, "") + "</tv>"
		if _, _, err := s.Import(ctx, src); err != nil {
			t.Fatal(err)
		}
	}
	read(progs("past.now", "old", -30, 30), progs("past.gone", "old", -30, 30), progs("past.whole", "old", -30, 30), progs("past.empty", "old", -30, 30))
	if _, err := pool.Exec(ctx, `UPDATE epg_programmes SET start = start - interval '8 days', stop = stop - interval '8 days'
		WHERE source_id = $1 AND channel_id = 'past.now' AND start < $2`, src.ID, now.Add(-20*time.Hour)); err != nil { // 10 that are too old
		t.Fatal(err)
	}
	read(progs("past.now", "new", 0, 40), progs("past.whole", "new", -30, 40), progs("past.empty", "", 0, 0))
	for ch, want := range map[string]string{"past.now": "old 20, new 40", "past.whole": "new 70", "past.empty": "old 31", "past.gone": ""} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT COALESCE(string_agg(title || ' ' || n, ', ' ORDER BY title DESC), '') FROM
			(SELECT title, count(*) AS n FROM epg_programmes WHERE source_id = $1 AND channel_id = $2 GROUP BY title) x`, src.ID, ch).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", ch, got, want)
		}
	}
	if got, _ := st.EPGSourceByID(ctx, src.ID); got.ProgrammeCount != 161 {
		t.Errorf("%d programmes on the source, want 161", got.ProgrammeCount)
	}
	var until time.Time // for the status page
	if err := pool.QueryRow(ctx, `SELECT guide_until FROM epg_sources WHERE id = $1`, src.ID).Scan(&until); err != nil || !until.Equal(now.Add(40*time.Hour)) {
		t.Errorf("the guide lasts until %v, want 40 hours from now (%v)", until, err)
	}
	// a filler without a real end does not keep the guide alive for good
	read(progs("past.now", "new", 0, 40), `<programme channel="past.now" start="`+now.Add(40*time.Hour).Format("20060102150405")+`" stop="20991231000000"><title>filler</title></programme>`)
	if err := pool.QueryRow(ctx, `SELECT guide_until FROM epg_sources WHERE id = $1`, src.ID).Scan(&until); err != nil || until.After(time.Now().Add(keepFuture)) || until.Before(now.Add(keepFuture)) {
		t.Errorf("with a filler until 2099 the guide lasts until %v, want 8 days from now (%v)", until, err)
	}
}

// TestZoneNotice: a source with a time offset from before the panel read zone
// names says so once its guide has one, until the operator saves the offset;
// one whose zone nobody knows says that while it has no offset. Runs against
// IPTVOS_TEST_DATABASE_URL.
func TestZoneNotice(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM epg_sources WHERE name = 'Zone test'`) }
	clean()
	defer clean()
	zone := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<tv><programme channel="z.one" start="%s%s"><title>A</title></programme></tv>`, time.Now().Add(24*time.Hour).Format("20060102150405"), zone)
	}))
	defer srv.Close()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.Default()))
	s.client = srv.Client()
	name, offset, zero, prio := "Zone test", -60, 0, 5
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &srv.URL, TimeOffset: &offset})
	if err != nil {
		t.Fatal(err)
	}
	after := func(when, z, notice string) {
		t.Helper()
		zone = z
		if _, _, err := s.Import(ctx, src); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.EPGSourceByID(ctx, src.ID); got.ZoneNotice != notice {
			t.Errorf("%s: notice %q about zone %q, want %q", when, got.ZoneNotice, got.Zone, notice)
		}
	}
	after("an offset set now", " Europe/Berlin", "")
	if _, err := pool.Exec(ctx, `UPDATE epg_sources SET offset_check = true, zone_name = '' WHERE id = $1`, src.ID); err != nil { // as the update leaves it
		t.Fatal(err)
	}
	save := func(in store.EPGSourceInput) {
		t.Helper()
		if _, err := st.UpdateEPGSource(ctx, src.ID, in); err != nil {
			t.Fatal(err)
		}
	}
	save(store.EPGSourceInput{TimeOffset: &offset}) // before the first import: nobody was told
	after("numbers", " +0100", "")
	after("a name", " Europe/Berlin", "offset")
	after("a short name", " CET", "offset")
	save(store.EPGSourceInput{Priority: &prio})
	after("another setting changed", " CET", "offset")
	// a correction made on a channel, not on the source
	str, err := st.CreateStream(ctx, store.NewStream{Name: "Zone test", Slug: "zone-test", SourceURL: "http://src.example/z", StreamType: "live", EPGChannelID: "z.one"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, str.ID) }()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE streams SET epg_offset = -60 WHERE id = $1`, str.ID)
	after("a channel's offset set now", " CET", "offset")
	sql, err := os.ReadFile("../db/migrations/0258_epg_zones_and_window.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, mark, _ := strings.Cut(string(sql), "UPDATE epg_sources s SET channels_check")
	mark, _, _ = strings.Cut(mark, ";")
	exec("UPDATE epg_sources s SET channels_check" + mark) // the update
	after("a channel's offset from before", " CET", "channels")
	after("a channel's offset, numbers", " +0100", "")
	exec(`UPDATE streams SET epg_offset = 0 WHERE id = $1`, str.ID)
	after("the channel's offset is gone", " CET", "offset")
	exec(`UPDATE streams SET epg_offset = -60 WHERE id = $1`, str.ID)
	save(store.EPGSourceInput{TimeOffset: &offset})
	after("the offset was looked at", " CET", "")
	after("an unknown zone with an offset", " XYZT", "")
	save(store.EPGSourceInput{TimeOffset: &zero})
	after("an unknown zone", " XYZT", "unknown")
	after("numbers again", " +0100", "")
	more := `<programme channel="z.one" start="20991231200000 CET"/>`
	after("an unknown zone beside a known one", ` XYZT"><title>A</title></programme>`+strings.TrimSuffix(more, `"/>`), "unknown")
}
