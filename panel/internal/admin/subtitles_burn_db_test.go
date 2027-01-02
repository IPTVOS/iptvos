package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles/ostest"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// subsRig is the subtitle service on a stand-in for OpenSubtitles, with a
// series of remote episodes to want subtitles for.
type subsRig struct {
	t      *testing.T
	h      *Handler
	pool   *pgxpool.Pool
	fake   *ostest.Fake
	svc    *subtitles.Service
	box    *secure.Box
	tmdb   int
	showID int64
	eps    []int64
}

const burnSRT = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

func newSubsRig(t *testing.T, episodes int) *subsRig {
	h := newsHandler(t)
	ctx := context.Background()
	box, err := secure.NewBox(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	r := &subsRig{t: t, h: h, pool: h.st.Pool(), box: box}
	r.fake, _ = ostest.New(t)
	r.svc = r.service()
	for _, k := range []string{"opensubtitles", "opensubtitles_state", "opensubtitles_seen", "last_use_opensubtitles"} {
		_ = h.st.SetSetting(ctx, k, "")
	}
	for _, tbl := range []string{"subtitle_wants", "subtitle_downloads", "subtitle_links"} {
		if _, err := r.pool.Exec(ctx, `DELETE FROM `+tbl); err != nil {
			t.Fatal(err)
		}
	}
	sfx := words.Digits(8)
	r.tmdb, _ = strconv.Atoi("7" + sfx[:6])
	name, kind, remote := "Burn "+sfx, "series", "remote"
	l, err := h.st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.DeleteLibrary(ctx, l.ID) })
	show := store.RemoteTitle{Key: "burn:show:" + sfx, Title: "A Show " + sfx, TMDB: r.tmdb}
	for e := 1; e <= episodes; e++ {
		show.Episodes = append(show.Episodes, store.RemoteEpisode{Season: 1, Episode: e, URL: "http://files.test/" + sfx + "-" + strconv.Itoa(e) + ".mkv"})
		r.fake.Subs = append(r.fake.Subs, ostest.Sub{FileID: int64(200 + e), ParentTMDB: r.tmdb, Season: 1, Episode: e, Language: "en", Body: burnSRT})
	}
	res, err := h.st.UpsertRemoteTitles(ctx, l.ID, []store.RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	r.showID = res.ItemIDs[show.Ref()]
	eps, _ := h.st.ItemEpisodes(ctx, r.showID)
	for _, e := range eps {
		r.eps = append(r.eps, e.ID)
	}
	if len(r.eps) != episodes {
		t.Fatalf("%d episodes", len(r.eps))
	}
	if err := r.svc.Save(ctx, subtitles.Settings{APIKey: r.fake.Key, Username: r.fake.User, Password: r.fake.Pass, Languages: []string{"en"}}); err != nil {
		t.Fatal(err)
	}
	return r
}

// service is another panel process on the same database.
func (r *subsRig) service() *subtitles.Service {
	svc := subtitles.New(r.h.st, r.box, r.h.log, lastuse.New(r.h.st), "2.1.0")
	svc.SetClient(r.fake.Client)
	return svc
}

// asked: download requests, what the service counted, files read from links,
// searches, sign-ins.
func (r *subsRig) asked() (downloads, used, fetches, searches, logins int) {
	r.fake.Lock()
	defer r.fake.Unlock()
	return len(r.fake.Downloads), r.fake.Used, len(r.fake.Fetches), len(r.fake.Searches), r.fake.Logins
}

func (r *subsRig) round() {
	r.t.Helper()
	if err := r.svc.Round(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// due makes every want due now.
func (r *subsRig) due() {
	r.t.Helper()
	if _, err := r.pool.Exec(context.Background(), `UPDATE subtitle_wants SET next_at = now() - interval '1 second'`); err != nil {
		r.t.Fatal(err)
	}
}

func (r *subsRig) want(episode int64) (tries int, wait time.Duration, lastError string, bad []int64, pending int64) {
	r.t.Helper()
	var next time.Time
	if err := r.pool.QueryRow(context.Background(), `SELECT tries, next_at, last_error, bad_files, pending FROM subtitle_wants WHERE item_id = $1 AND episode_id = $2`,
		r.showID, episode).Scan(&tries, &next, &lastError, &bad, &pending); err != nil {
		r.t.Fatalf("no want: %v", err)
	}
	return tries, time.Until(next), lastError, bad, pending
}

// calm: as if nothing had failed before (a single title's trouble is looked
// at, not the stop after several).
func (r *subsRig) calm() {
	r.state(func(st map[string]any) { delete(st, "fails"); delete(st, "auto_paused_until") })
}

// state changes the stored answers of the service (as time passing would).
func (r *subsRig) state(f func(st map[string]any)) {
	r.t.Helper()
	ctx := context.Background()
	raw, _ := r.h.st.Setting(ctx, "opensubtitles_state", "")
	st := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &st)
	f(st)
	b, _ := json.Marshal(st)
	if err := r.h.st.SetSetting(ctx, "opensubtitles_state", string(b)); err != nil {
		r.t.Fatal(err)
	}
}

// TestSubtitleLinkNotBurnt: a download that was asked for and whose file
// does not come is never asked for again by the panel itself. The link is
// read again while it is good; after that the file is left alone, and only
// a take by hand asks for it anew.
func TestSubtitleLinkNotBurnt(t *testing.T) {
	r := newSubsRig(t, 1)
	ctx := context.Background()
	r.fake.Lock()
	r.fake.FailFetch = 1000
	r.fake.Unlock()
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	for range 30 {
		r.round()
	}
	if d, used, fetches, _, _ := r.asked(); d != 1 || used != 1 || fetches != 1 {
		t.Fatalf("30 rounds: %d download requests, %d counted, %d reads of the link", d, used, fetches)
	}
	tries, wait, why, bad, pending := r.want(r.eps[0])
	if tries != 1 || wait < 9*time.Minute || wait > 11*time.Minute || why != "file_link" || len(bad) != 0 || pending != 201 {
		t.Fatalf("tries %d, next in %s, %q, bad %v, pending %d", tries, wait, why, bad, pending)
	}
	// its time comes: the same link again, with a longer wait each time, and nothing is asked of the service
	for i := range 2 {
		r.calm()
		r.due()
		r.round()
		if d, used, fetches, searches, _ := r.asked(); d != 1 || used != 1 || fetches != 2+i || searches != 1 {
			t.Fatalf("a retry: %d download requests, %d counted, %d reads, %d searches", d, used, fetches, searches)
		}
	}
	if _, err := r.pool.Exec(ctx, `UPDATE subtitle_links SET asked_at = now() - interval '50 minutes'`); err != nil {
		t.Fatal(err)
	}
	r.calm()
	r.due()
	r.round()
	if _, wait, _, _, _ = r.want(r.eps[0]); wait < 49*time.Minute || wait > 51*time.Minute {
		t.Fatalf("next in %s", wait)
	}
	// the file comes at last: taken from the link that was paid for
	r.fake.Lock()
	r.fake.FailFetch = 0
	r.fake.Unlock()
	r.calm()
	r.due()
	r.round()
	if list, _ := r.svc.List(ctx, r.showID); len(list) != 1 || list[0].Lang != "en" {
		t.Fatalf("%+v", list)
	}
	if d, used, _, _, _ := r.asked(); d != 1 || used != 1 {
		t.Fatalf("%d download requests, %d counted", d, used)
	}
	var links int
	if r.pool.QueryRow(ctx, `SELECT count(*) FROM subtitle_links`).Scan(&links); links != 0 {
		t.Fatalf("%d links kept", links)
	}

	// a link that never gave the file: after its three hours the panel does not ask for this file again
	if _, err := r.pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1`, r.showID); err != nil {
		t.Fatal(err)
	}
	r.calm()
	r.fake.Lock()
	r.fake.FailFetch = 1000
	r.fake.Unlock()
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r.round()
	if d, _, _, _, _ := r.asked(); d != 2 {
		t.Fatalf("%d download requests", d)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE subtitle_links SET asked_at = now() - interval '4 hours'`); err != nil {
		t.Fatal(err)
	}
	fetchesBefore := 0
	_, _, fetchesBefore, _, _ = r.asked()
	for range 3 {
		r.calm()
		r.due()
		r.round()
	}
	_, wait, why, bad, pending = r.want(r.eps[0])
	if d, used, fetches, _, _ := r.asked(); d != 2 || used != 2 || fetches != fetchesBefore || len(bad) != 1 || bad[0] != 201 || pending != 0 || wait < 23*time.Hour {
		t.Fatalf("%d download requests, %d counted, %d reads; bad %v, pending %d, %q, next in %s", d, used, fetches-fetchesBefore, bad, pending, why, wait)
	}
	// by hand the file is asked for anew
	r.fake.Lock()
	r.fake.FailFetch = 0
	r.fake.Unlock()
	if _, err := r.svc.Search(ctx, r.showID, r.eps[0], "en", false); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 { // four clicks at once: one request
		wg.Go(func() {
			if _, err := r.svc.Take(ctx, r.showID, r.eps[0], 201, "someone"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if d, used, _, _, _ := r.asked(); d != 3 || used != 3 {
		t.Fatalf("by hand: %d download requests, %d counted", d, used)
	}
}

// TestSubtitlesStopAfterFailures: three failures in a row of any kind stop
// what the panel takes by itself for hours, and the panel says so; nothing
// is asked of the service meanwhile. Requests that failed do not count
// against the panel's budget and are kept apart.
func TestSubtitlesStopAfterFailures(t *testing.T) {
	r := newSubsRig(t, 6)
	ctx := context.Background()
	r.fake.Lock()
	r.fake.FailFetch = 1000
	r.fake.Unlock()
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 6 {
		t.Fatal(n, err)
	}
	r.round()
	d, used, _, searches, _ := r.asked()
	if d != 3 || used != 3 || searches != 3 {
		t.Fatalf("one round: %d download requests, %d counted, %d searches", d, used, searches)
	}
	v, err := r.svc.View(ctx)
	if err != nil || v.AutoPausedUntil == nil || v.AutoPauseWhy != "link" || time.Until(*v.AutoPausedUntil) < 5*time.Hour || time.Until(*v.AutoPausedUntil) > 7*time.Hour {
		t.Fatalf("%+v %v", v, err)
	}
	var audits int
	if r.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'integrations.opensubtitles_paused' AND at > now() - interval '1 minute'`).Scan(&audits); audits < 1 {
		t.Fatal("the stop is not in the audit log")
	}
	for range 20 {
		r.due()
		r.round()
	}
	if d2, used2, fetches, searches2, _ := r.asked(); d2 != 3 || used2 != 3 || searches2 != 3 || fetches != 3 {
		t.Fatalf("while stopped: %d download requests, %d counted, %d searches, %d reads", d2, used2, searches2, fetches)
	}
	// the stop is over and the fault is still there: one more failure (a link read again, which costs
	// nothing) stops it again
	r.state(func(st map[string]any) {
		st["auto_paused_until"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	})
	r.due()
	r.round()
	if d2, _, fetches, _, _ := r.asked(); d2 != 3 || fetches != 4 {
		t.Fatalf("after the stop: %d download requests, %d reads", d2, fetches)
	}
	if v, _ = r.svc.View(ctx); v.AutoPausedUntil == nil {
		t.Fatal("not stopped again")
	}
	// Test by hand ends the stop; with the service well again the queue is worked off, each file from its link
	r.fake.Lock()
	r.fake.FailFetch = 0
	r.fake.Unlock()
	if v, err = r.svc.Test(ctx); err != nil || v.AutoPausedUntil != nil {
		t.Fatalf("%+v %v", v, err)
	}
	r.due()
	r.round()
	if list, _ := r.svc.List(ctx, r.showID); len(list) != 6 {
		t.Fatalf("%d subtitles", len(list))
	}
	if d2, used2, _, _, _ := r.asked(); d2 != 6 || used2 != 6 {
		t.Fatalf("six files: %d download requests, %d counted", d2, used2)
	}

	// a download request the service answers with an error: not counted against the budget, kept apart,
	// and the file is not asked for by itself again (whether the service counted it is not known)
	if _, err := r.pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1 AND episode_id = $2`, r.showID, r.eps[0]); err != nil {
		t.Fatal(err)
	}
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r.fake.Lock()
	r.fake.FailDownload = 1
	r.fake.Unlock()
	r.round()
	tries, wait, why, bad, _ := r.want(r.eps[0])
	if tries != 1 || why != "service" || wait < 50*time.Minute || len(bad) != 1 || bad[0] != 201 {
		t.Fatalf("tries %d, %q, next in %s, bad %v", tries, why, wait, bad)
	}
	var counted, failed int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE counted), count(*) FILTER (WHERE NOT counted) FROM subtitle_downloads`).Scan(&counted, &failed); err != nil || counted != 6 || failed != 1 {
		t.Fatalf("%d counted, %d failed %v", counted, failed, err)
	}
	if v, _ = r.svc.View(ctx); v.Failed != 1 || v.AutoUsed != 0 || v.Remaining != 14 { // by hand for a season: not the panel's own budget
		t.Fatalf("%+v", v)
	}
	r.due()
	r.round()
	if d2, _, _, _, _ := r.asked(); d2 != 7 {
		t.Fatalf("the file was asked for again: %d download requests", d2)
	}
}

// TestSubtitleTokenRefused: a service that takes the sign-in and refuses its
// token is left alone for an hour, and the panel never signs in more often
// than it may.
func TestSubtitleTokenRefused(t *testing.T) {
	r := newSubsRig(t, 1)
	ctx := context.Background()
	_, _, _, _, before := r.asked()
	r.fake.Lock()
	r.fake.BadTokens = true
	r.fake.Unlock()
	var te *subtitles.TokenError
	for i := range 20 {
		_, err := r.svc.Search(ctx, r.showID, r.eps[0], "en", false)
		if !errors.As(err, &te) || time.Until(te.Until) < 55*time.Minute {
			t.Fatalf("search %d: %v", i, err)
		}
		r.round()
	}
	if _, _, _, _, logins := r.asked(); logins != before+1 {
		t.Fatalf("%d sign-ins for a token refused twice", logins-before)
	}
	if v, _ := r.svc.View(ctx); v.PausedUntil == nil || v.PauseWhy != "token" {
		t.Fatalf("%+v", v)
	}
	// the hour is over, the service still refuses: one sign-in, and the next hour
	r.state(func(st map[string]any) { st["paused_until"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339) })
	for range 5 {
		if _, err := r.svc.Search(ctx, r.showID, r.eps[0], "en", false); !errors.As(err, &te) {
			t.Fatal(err)
		}
	}
	if _, _, _, _, logins := r.asked(); logins != before+2 {
		t.Fatalf("%d sign-ins in the second hour", logins-before-1)
	}
	// by hand (Test) as often as one likes: the panel stops at its own limit, far below the service's 30 an hour
	var re *opensubtitles.RateError
	for range 40 {
		if _, err := r.svc.Test(ctx); !errors.As(err, &te) && !errors.As(err, &re) {
			t.Fatal(err)
		}
	}
	if _, _, _, _, logins := r.asked(); logins > 10 {
		t.Fatalf("%d sign-ins within the hour", logins)
	}
	if _, err := r.svc.Test(ctx); !errors.As(err, &re) || re.Wait < 50*time.Minute {
		t.Fatalf("%v", err)
	}
}

// TestSubtitlesTwoPanels: two panel processes on one database do a round's
// work once.
func TestSubtitlesTwoPanels(t *testing.T) {
	r := newSubsRig(t, 4)
	ctx := context.Background()
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	other := r.service()
	var wg sync.WaitGroup
	for _, svc := range []*subtitles.Service{r.svc, other, r.svc, other} {
		wg.Go(func() {
			if err := svc.Round(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	r.round() // whatever the one that held the lock left
	if d, used, fetches, searches, _ := r.asked(); d != 4 || used != 4 || fetches != 4 || searches != 4 {
		t.Fatalf("%d download requests, %d counted, %d reads, %d searches for 4 episodes", d, used, fetches, searches)
	}
	// while another process holds the round, this one does nothing
	if _, err := r.pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1`, r.showID); err != nil {
		t.Fatal(err)
	}
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	conn, err := r.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('iptvos.subtitles.round'))`); err != nil {
		t.Fatal(err)
	}
	r.round()
	if d, _, _, _, _ := r.asked(); d != 4 {
		t.Fatalf("worked while another held the round: %d download requests", d)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtext('iptvos.subtitles.round'))`); err != nil {
		t.Fatal(err)
	}
	r.round()
	if d, _, _, _, _ := r.asked(); d != 8 {
		t.Fatalf("%d download requests", d)
	}
}

// TestSubtitlesWholeAndForced: what the panel takes by itself is a
// language's whole text. A forced track (in the file or added) is not the
// language being there, and a forced file of the service is not taken for
// it; by hand both are offered, marked.
func TestSubtitlesWholeAndForced(t *testing.T) {
	r := newSubsRig(t, 1)
	ctx := context.Background()
	ep := r.eps[0]
	r.fake.Lock()
	r.fake.Subs = append(r.fake.Subs, ostest.Sub{FileID: 301, ParentTMDB: r.tmdb, Season: 1, Episode: 1, Language: "en", Forced: true, Downloads: 90000, Body: burnSRT})
	r.fake.Unlock()
	// by hand: both, the forced one marked
	hits, err := r.svc.Search(ctx, r.showID, ep, "en", false)
	if err != nil || len(hits) != 2 || hits[0].FileID != 301 || !hits[0].Forced || hits[1].Forced {
		t.Fatalf("%+v %v", hits, err)
	}
	if x, err := r.svc.Take(ctx, r.showID, ep, 301, "someone"); err != nil || !x.Forced {
		t.Fatalf("%+v %v", x, err)
	}
	// the forced one is there; English is still missing for the season
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r.round()
	r.fake.Lock()
	last := r.fake.Raw[len(r.fake.Raw)-1]
	r.fake.Unlock()
	if !strings.Contains(last, "foreign_parts_only=exclude") {
		t.Fatalf("the panel's own search: %s", last)
	}
	list, _ := r.svc.List(ctx, r.showID)
	if len(list) != 2 || list[0].Forced || !list[1].Forced || list[0].Lang != "en" || list[1].Lang != "en" {
		t.Fatalf("%+v", list)
	}
	// the stream servers get both, under different names
	var keys []string
	rows, _ := r.pool.Query(ctx, `SELECT key FROM title_subtitles WHERE item_id = $1`, r.showID)
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	rows.Close()
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("the same text, whole and forced, under one name: %v", keys)
	}
	// a forced upload does not end the search for the whole one, and a whole one does
	if _, err := r.pool.Exec(ctx, `DELETE FROM title_subtitles WHERE item_id = $1`, r.showID); err != nil {
		t.Fatal(err)
	}
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, []string{"de"}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if _, err := r.svc.Upload(ctx, r.showID, ep, "de", true, false, "f.srt", []byte(burnSRT), "someone"); err != nil {
		t.Fatal(err)
	}
	if w, _ := r.svc.Wants(ctx, r.showID); len(w) != 1 {
		t.Fatalf("%+v", w)
	}
	if _, err := r.svc.Upload(ctx, r.showID, ep, "de", false, false, "w.srt", []byte(burnSRT), "someone"); err != nil {
		t.Fatal(err)
	}
	if w, _ := r.svc.Wants(ctx, r.showID); len(w) != 0 {
		t.Fatalf("%+v", w)
	}
}

// TestSubtitlesPerTitle: a title takes as many subtitles as its file on a
// stream server can be given, with a message beyond that; one of them can
// still be replaced. A subtitle is stored compressed and comes back as it
// was.
func TestSubtitlesPerTitle(t *testing.T) {
	r := newSubsRig(t, 1)
	ctx := context.Background()
	ep := r.eps[0]
	if subtitles.MaxPerTitle != ingest.MaxAdded {
		t.Fatal("the panel and the stream servers count differently")
	}
	n := 0
	var body strings.Builder
	for i := range 700 {
		body.WriteString(strconv.Itoa(i+1) + "\n00:" + twoDigits(i/60) + ":" + twoDigits(i%60) + ",000 --> 00:" + twoDigits(i/60) + ":" + twoDigits(i%60) + ",900\nA line of the film, number " + strconv.Itoa(i) + ".\n\n")
	}
	for _, l := range subtitles.Languages {
		for _, forced := range []bool{false, true} {
			if n == subtitles.MaxPerTitle {
				break
			}
			if _, err := r.svc.Upload(ctx, r.showID, ep, l[0], forced, false, "x.srt", []byte(body.String()), "someone"); err != nil {
				t.Fatalf("subtitle %d: %v", n+1, err)
			}
			n++
		}
	}
	if n != subtitles.MaxPerTitle {
		t.Fatalf("only %d languages to try with", n)
	}
	if _, err := r.svc.Upload(ctx, r.showID, ep, subtitles.Languages[20][0], false, false, "x.srt", []byte(burnSRT), "someone"); !errors.Is(err, subtitles.ErrTooMany) {
		t.Fatalf("one more than a title takes: %v", err)
	}
	first := subtitles.Languages[0][0]
	x, err := r.svc.Upload(ctx, r.showID, ep, first, false, false, "new.srt", []byte(burnSRT), "someone") // replacing is no addition
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, key, vtt, err := r.svc.VTT(ctx, x.ID)
	if err != nil || string(vtt) != "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nHello\n" || len(key) != 16 || x.Size != len(vtt) {
		t.Fatalf("%q %q %v", key, vtt, err)
	}
	var stored, size int
	if err := r.pool.QueryRow(ctx, `SELECT sum(octet_length(vtt_gz)), sum(size) FROM title_subtitles WHERE item_id = $1 AND name = 'x.srt'`, r.showID).Scan(&stored, &size); err != nil || stored*3 > size {
		t.Fatalf("%d bytes stored for %d bytes of text %v", stored, size, err)
	}
	// a file above the limit is refused as too large, whatever it holds
	if _, err := r.svc.Upload(ctx, r.showID, ep, first, false, false, "big.srt", []byte(strings.Repeat(body.String(), 40)), "someone"); err == nil {
		t.Fatal("a file above the limit was taken")
	} else if bad := (*subtitles.BadFileError)(nil); !errors.As(err, &bad) || bad.Reason != "large" {
		t.Fatalf("%v", err)
	}
}

func twoDigits(n int) string { return string([]byte{byte('0' + n/10%10), byte('0' + n%10)}) }

// TestSubtitlesServiceClock: the panel goes by what the service says is left
// and by the service's own time for when it is full again, also when this
// machine's clock is hours off; and it asks (free of charge) before it takes
// anything while it does not know.
func TestSubtitlesServiceClock(t *testing.T) {
	r := newSubsRig(t, 2)
	ctx := context.Background()
	r.fake.Lock()
	r.fake.Skew = 3 * time.Hour
	r.fake.Unlock()
	if _, err := r.svc.Search(ctx, r.showID, r.eps[0], "en", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Take(ctx, r.showID, r.eps[0], 201, "someone"); err != nil {
		t.Fatal(err)
	}
	v, _ := r.svc.View(ctx)
	if v.Remaining != 19 || v.ResetAt == nil || time.Until(*v.ResetAt) < 6*time.Hour-time.Minute || time.Until(*v.ResetAt) > 6*time.Hour+time.Minute {
		t.Fatalf("%+v", v)
	}
	// the service says nothing is left although the panel counted otherwise: the service is right
	r.fake.Lock()
	r.fake.Used = r.fake.Allowed
	r.fake.Unlock()
	r.state(func(st map[string]any) { st["remaining"] = -1 }) // not known (a restart, a new day)
	if n, err := r.svc.WantSeason(ctx, r.showID, 1, nil); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	r.round()
	if d, _, _, searches, _ := r.asked(); d != 1 || searches != 1 {
		t.Fatalf("asked for a download with nothing left: %d requests, %d searches", d, searches)
	}
	if v, _ = r.svc.View(ctx); v.Remaining != 0 {
		t.Fatalf("%+v", v)
	}
}
