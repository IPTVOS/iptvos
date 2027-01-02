package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// worksLibrary is a second library next to editLibrary's.
func worksLibrary(t *testing.T, s *Store, ctx context.Context, name, kind string) int {
	t.Helper()
	remote := "remote"
	name += " " + t.Name()
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteLibrary(ctx, lib.ID) })
	return lib.ID
}

// film adds a film with a source and, with a TMDB id, its details.
func film(t *testing.T, s *Store, ctx context.Context, lib int, key, lang string, tmdb int) int64 {
	t.Helper()
	f := RemoteTitle{Key: key, Title: "Quiet Valley " + key, Year: 2018, URL: "http://files.test/" + key + ".mkv", Language: lang}
	res, err := s.UpsertRemoteTitles(ctx, lib, []RemoteTitle{f})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ItemIDs[f.Ref()]
	if tmdb > 0 {
		if err := s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: tmdb, Title: f.Title}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func workOf(t *testing.T, s *Store, ctx context.Context, id int64) (work int64, hand string) {
	t.Helper()
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(work_id, 0), work_hand FROM vod_items WHERE id = $1`, id).Scan(&work, &hand); err != nil {
		t.Fatal(err)
	}
	return work, hand
}

// cleanWorks removes the works of the TMDB ids a test used (works outlive
// their libraries: another test's film with the same id would join them).
func cleanWorks(t *testing.T, s *Store, ctx context.Context, tmdb ...int) {
	t.Helper()
	drop := func() {
		_, _ = s.pool.Exec(ctx, `DELETE FROM vod_works WHERE tmdb_id = ANY($1) OR NOT EXISTS (SELECT 1 FROM vod_items i WHERE i.work_id = vod_works.id)`, tmdb)
	}
	drop()
	t.Cleanup(drop)
}

// TestGroupWorks: titles with the same kind and TMDB id are versions of one
// work, across libraries; a series with the same id is another work, a title
// without an id stays alone, and what was decided by hand is left alone.
func TestGroupWorks(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910001, 910002)
	other := worksLibrary(t, s, ctx, "Other", "movie")
	shows := worksLibrary(t, s, ctx, "Shows", "series")
	de := film(t, s, ctx, lib, "w:de", "de-DE", 910001)
	en := film(t, s, ctx, other, "w:en", "en-US", 910001)
	alone := film(t, s, ctx, lib, "w:none", "", 0)
	elsewhere := film(t, s, ctx, lib, "w:else", "", 910002)
	show := RemoteTitle{Key: "w:show", Title: "Quiet Valley, the series", Episodes: []RemoteEpisode{{Season: 1, Episode: 1, URL: "http://files.test/ws1.mkv"}}}
	res, err := s.UpsertRemoteTitles(ctx, shows, []RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	series := res.ItemIDs[show.Ref()]
	if err := s.SaveItemMetadata(ctx, series, ItemMetadata{TMDB: 910001, Title: show.Title}); err != nil {
		t.Fatal(err)
	}
	// only the German one is in the batch: the English one comes along
	if err := s.GroupWorks(ctx, []int64{de, alone, series, elsewhere}); err != nil {
		t.Fatal(err)
	}
	w, _ := workOf(t, s, ctx, de)
	if w2, _ := workOf(t, s, ctx, en); w == 0 || w2 != w {
		t.Fatalf("two libraries, one film: works %d and %d", w, w2)
	}
	if w2, _ := workOf(t, s, ctx, alone); w2 != 0 {
		t.Fatal("a title without a TMDB id is in a work")
	}
	if w2, _ := workOf(t, s, ctx, series); w2 == 0 || w2 == w {
		t.Fatalf("a series with the film's id: work %d, the film's %d", w2, w)
	}
	tw, err := s.TitleWork(ctx, en)
	if err != nil {
		t.Fatal(err)
	}
	if len(tw.Versions) != 2 || tw.Versions[0].ID != de || !tw.Versions[0].Primary || tw.Versions[1].Primary || tw.Versions[0].Language != "de-DE" || tw.Versions[1].Language != "en-US" {
		t.Fatalf("versions %+v", tw.Versions)
	}

	// Separate: it stays alone, whatever is grouped afterwards
	if err := s.SeparateTitle(ctx, en); err != nil {
		t.Fatal(err)
	}
	if err := s.GroupWorks(ctx, []int64{de, en}); err != nil {
		t.Fatal(err)
	}
	if w2, hand := workOf(t, s, ctx, en); w2 != 0 || hand != "separate" {
		t.Fatalf("a separated title was grouped again: work %d, %q", w2, hand)
	}
	// Same title as…: a film with another TMDB id joins, and stays
	if err := s.JoinWork(ctx, elsewhere, de); err != nil {
		t.Fatal(err)
	}
	if err := s.GroupWorks(ctx, []int64{elsewhere, de}); err != nil {
		t.Fatal(err)
	}
	if w2, hand := workOf(t, s, ctx, elsewhere); w2 != w || hand != "joined" {
		t.Fatalf("a joined title: work %d (want %d), %q", w2, w, hand)
	}
	// the work it left is gone, not left empty
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_works WHERE tmdb_id = 910002`).Scan(&n); err != nil || n != 0 {
		t.Fatal("the emptied work is still there:", n, err)
	}
	// and back together by hand: also a title without an id, and a separated one
	if err := s.JoinWork(ctx, en, de); err != nil {
		t.Fatal(err)
	}
	if err := s.JoinWork(ctx, alone, en); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{en, alone} {
		if w2, _ := workOf(t, s, ctx, id); w2 != w {
			t.Fatalf("title %d joined by hand is in work %d, want %d", id, w2, w)
		}
	}
	if err := s.JoinWork(ctx, series, de); err != ErrLibraryKind {
		t.Fatal("a series joined a film:", err)
	}
	// two titles nothing is known about make a work of their own
	a, b := film(t, s, ctx, lib, "w:a", "", 0), film(t, s, ctx, other, "w:b", "", 0)
	if err := s.JoinWork(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	wa, _ := workOf(t, s, ctx, a)
	if wb, hand := workOf(t, s, ctx, b); wa == 0 || wa != wb || hand != "joined" {
		t.Fatalf("a work by hand: %d and %d, %q", wa, wb, hand)
	}
}

// TestWorkFixMatch: a title matched with another film leaves the work of
// the film it was taken for and joins the other one's.
func TestWorkFixMatch(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910011, 910012)
	a, b, c := film(t, s, ctx, lib, "fm:a", "de-DE", 910011), film(t, s, ctx, lib, "fm:b", "en-US", 910011), film(t, s, ctx, lib, "fm:c", "en-US", 910012)
	if err := s.GroupWorks(ctx, []int64{a, b, c}); err != nil {
		t.Fatal(err)
	}
	wa, _ := workOf(t, s, ctx, a)
	wc, _ := workOf(t, s, ctx, c)
	if wb, _ := workOf(t, s, ctx, b); wb != wa || wc == wa {
		t.Fatal("before the fix", wa, wb, wc)
	}
	// Fix match: b is film 910012
	if _, err := s.ResetMetadata(ctx, b, 0, 910012); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveItemMetadata(ctx, b, ItemMetadata{TMDB: 910012, Title: "Quiet Valley fm:b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GroupWorks(ctx, []int64{b}); err != nil {
		t.Fatal(err)
	}
	if wb, _ := workOf(t, s, ctx, b); wb != wc {
		t.Fatalf("after the fix the title is in work %d, want %d", wb, wc)
	}
	// a title that lost its match is alone
	if _, err := s.pool.Exec(ctx, `UPDATE vod_items SET tmdb_id = NULL WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	if err := s.GroupWorks(ctx, []int64{b}); err != nil {
		t.Fatal(err)
	}
	if wb, _ := workOf(t, s, ctx, b); wb != 0 {
		t.Fatal("a title without a match is still in work", wb)
	}
}

// TestWorkPrimary: the primary version is the one set by hand while it is
// there; when it is deleted or taken out, the oldest title stands in.
func TestWorkPrimary(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910021)
	a, b, c := film(t, s, ctx, lib, "p:a", "de-DE", 910021), film(t, s, ctx, lib, "p:b", "en-US", 910021), film(t, s, ctx, lib, "p:c", "fr-FR", 910021)
	if err := s.GroupWorks(ctx, []int64{a}); err != nil {
		t.Fatal(err)
	}
	primary := func() int64 {
		t.Helper()
		w, _ := workOf(t, s, ctx, c)
		x, err := s.WorkIndex(ctx)
		if err != nil {
			t.Fatal(err)
		}
		ms, err := s.WorkMembers(ctx, w)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			if m.Primary != (m.ID == x.Primary[w]) {
				t.Fatalf("members %+v, index says %d", ms, x.Primary[w])
			}
		}
		return x.Primary[w]
	}
	if p := primary(); p != a {
		t.Fatalf("primary %d, want the oldest %d", p, a)
	}
	if err := s.SetWorkPrimary(ctx, b); err != nil {
		t.Fatal(err)
	}
	if p := primary(); p != b {
		t.Fatalf("primary %d, want %d", p, b)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM vod_items WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	if p := primary(); p != a {
		t.Fatalf("after its deletion the primary is %d, want %d", p, a)
	}
	if err := s.SetWorkPrimary(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.SeparateTitle(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := s.JoinWork(ctx, c, a); err != nil { // back in: it is the primary again
		t.Fatal(err)
	}
	if p := primary(); p != c {
		t.Fatalf("primary %d, want %d", p, c)
	}
	if err := s.SetWorkPrimary(ctx, film(t, s, ctx, lib, "p:alone", "", 0)); err != ErrInvalid {
		t.Fatal("a title without a work as primary:", err)
	}
}

// TestWorkTool: the preview, a run in steps and its way back. Titles of an
// undone run are not grouped by themselves again; a new run groups them.
func TestWorkTool(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	tm := []int{910031, 910032, 910033}
	cleanWorks(t, s, ctx, tm...)
	var ids []int64
	for i, x := range []struct {
		lang string
		tmdb int
	}{{"de-DE", tm[0]}, {"en-US", tm[0]}, {"de-DE", tm[1]}, {"de-DE", tm[1]}, {"", tm[1]}, {"en-US", tm[2]}, {"", 0}} {
		ids = append(ids, film(t, s, ctx, lib, fmt.Sprint("t:", i), x.lang, x.tmdb))
	}
	// titles in several categories, one of them in a single one: grouping and Undo leave them where they are
	var cats []int
	for i := range 3 {
		var c int
		if err := s.pool.QueryRow(ctx, `INSERT INTO categories (name, category_type) VALUES ($1, 'vod') RETURNING id`, fmt.Sprint(t.Name(), " ", i)).Scan(&c); err != nil {
			t.Fatal(err)
		}
		cats = append(cats, c)
	}
	t.Cleanup(func() { _, _ = s.pool.Exec(ctx, `DELETE FROM categories WHERE id = ANY($1)`, cats) })
	placedIn := map[int64][]int{ids[2]: {cats[1], cats[0], cats[2]}, ids[3]: {cats[2], cats[0]}, ids[4]: {cats[0]}} // the main one first
	for id, in := range placedIn {
		if err := s.SetItemCategories(ctx, id, nil, in, in[0]); err != nil {
			t.Fatal(err)
		}
	}
	samePlaces := func(when string) {
		t.Helper()
		for id, want := range placedIn {
			got, err := s.ItemCategories(ctx, id)
			if err != nil || len(got) != len(want) || got[0] != want[0] || slices.ContainsFunc(want, func(c int) bool { return !slices.Contains(got, c) }) {
				t.Errorf("%s title %d is in %v, want %v (%v)", when, id, got, want, err)
			}
		}
	}
	before, err := s.WorkPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	separate := ids[1]
	if err := s.SeparateTitle(ctx, separate); err != nil {
		t.Fatal(err)
	}
	p, err := s.WorkPreview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// the separated title no longer counts: film 0 has one title left
	if before.Works-p.Works != 1 || before.Titles-p.Titles != 2 || before.Pending-p.Pending != 1 {
		t.Fatalf("preview before %+v, after a title was separated %+v", before, p)
	}
	if p.Works < 1 || p.SameLanguage < 1 || p.NoLanguage < 1 || p.NoTMDB < 1 || p.Pending < 5 {
		t.Fatalf("preview %+v", p)
	}
	batch, err := s.StartWorkBatch(ctx, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartWorkBatch(ctx, "tester"); err != ErrConflict {
		t.Fatal("a second run beside the first:", err)
	}
	placed := 0
	for {
		n, err := s.ApplyWorkBatch(ctx, batch, 2) // small steps
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		placed += n
	}
	if err := s.FinishWorkBatch(ctx, batch, "done", ""); err != nil {
		t.Fatal(err)
	}
	if placed < 5 {
		t.Fatal("titles placed:", placed)
	}
	samePlaces("after the run")
	w2, _ := workOf(t, s, ctx, ids[2])
	for _, id := range ids[3:5] {
		if w, _ := workOf(t, s, ctx, id); w == 0 || w != w2 {
			t.Fatalf("title %d: work %d, want %d", id, w, w2)
		}
	}
	if w, hand := workOf(t, s, ctx, separate); w != 0 || hand != "separate" {
		t.Fatal("the run grouped a separated title")
	}
	if w, _ := workOf(t, s, ctx, ids[6]); w != 0 {
		t.Fatal("the run grouped a title without a TMDB id")
	}
	if p, _ := s.WorkPreview(ctx); p.Pending != 0 {
		t.Fatalf("after the run %d titles are still pending", p.Pending)
	}
	// a decision by hand after the run is not the run's to undo
	if err := s.JoinWork(ctx, ids[6], ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := s.StartWorkUndo(ctx, batch); err != nil {
		t.Fatal(err)
	}
	for {
		n, err := s.UndoWorkBatch(ctx, batch, 2)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	if err := s.FinishWorkBatch(ctx, batch, "undone", ""); err != nil {
		t.Fatal(err)
	}
	for _, id := range ids[2:5] {
		if w, hand := workOf(t, s, ctx, id); w != 0 || hand != "undone" {
			t.Fatalf("after Undo title %d: work %d, %q", id, w, hand)
		}
	}
	if w, hand := workOf(t, s, ctx, ids[6]); w != w2 || hand != "joined" {
		t.Fatalf("Undo took a title joined by hand: work %d, %q", w, hand)
	}
	if err := s.StartWorkUndo(ctx, batch); err != ErrConflict {
		t.Fatal("a run undone twice:", err)
	}
	samePlaces("after Undo")
	// every title exists as before
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_items WHERE id = ANY($1)`, ids).Scan(&n); err != nil || n != len(ids) {
		t.Fatal("titles after Undo:", n, err)
	}
	// the grouping after a metadata fetch leaves the undone ones alone
	if err := s.GroupWorks(ctx, ids); err != nil {
		t.Fatal(err)
	}
	if w, _ := workOf(t, s, ctx, ids[3]); w != 0 {
		t.Fatal("an undone title was grouped by itself")
	}
	// a new run takes them again
	again, err := s.StartWorkBatch(ctx, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyWorkBatch(ctx, again, 100); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishWorkBatch(ctx, again, "done", ""); err != nil {
		t.Fatal(err)
	}
	wa, _ := workOf(t, s, ctx, ids[3])
	if wb, _ := workOf(t, s, ctx, ids[4]); wa == 0 || wa != wb {
		t.Fatal("the second run:", wa, wb)
	}
	bs, err := s.WorkBatches(ctx, 5)
	if err != nil || len(bs) < 2 || bs[0].ID != again || bs[0].State != "done" || bs[1].State != "undone" || bs[1].UndoneAt == nil || bs[1].Titles < 5 {
		t.Fatalf("batches %+v %v", bs, err)
	}
}

// TestWorkSplitAndMerge: a title split by language stays in its work with its
// new title, and a copy folded into another title takes that one along.
func TestWorkSplitAndMerge(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910041, 910042)
	a, b := film(t, s, ctx, lib, "sm:a", "de-DE", 910041), film(t, s, ctx, lib, "sm:b", "en-US", 910041)
	if err := s.GroupWorks(ctx, []int64{a}); err != nil {
		t.Fatal(err)
	}
	w, _ := workOf(t, s, ctx, a)
	// b gets a second source of another language, and is split
	if _, err := s.pool.Exec(ctx, `INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url, source_name, container) VALUES ($1, '', 0, 0, 'http://files.test/sm-fr.mkv', 'FR | Quiet Valley', 'mkv')`, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET source_name = 'EN | Quiet Valley' WHERE item_id = $1 AND source_name = ''`, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_items SET age = 16, age_text = 'FSK 16 (DE)' WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	made, err := s.SplitTitle(ctx, b, func(u string) string { return u })
	if err != nil {
		t.Fatal(err)
	}
	if len(made) != 1 {
		t.Fatal("split made", made)
	}
	var age int
	var ageText string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(age, -1), age_text FROM vod_items WHERE id = $1`, made[0]).Scan(&age, &ageText); err != nil || age != 16 || ageText != "FSK 16 (DE)" {
		t.Fatalf("the split title's age rating: %d %q %v", age, ageText, err)
	}
	if w2, hand := workOf(t, s, ctx, made[0]); w2 != w || hand != "" {
		t.Fatalf("the split title: work %d (want %d), %q", w2, w, hand)
	}
	tw, err := s.TitleWork(ctx, a)
	if err != nil || len(tw.Versions) != 3 {
		t.Fatalf("versions after the split: %+v %v", tw, err)
	}
	// a separated title that is split stays separate, both halves
	if err := s.SeparateTitle(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO vod_files (item_id, rel_path, size, mtime, source_url, source_name, container) VALUES ($1, '', 0, 0, 'http://files.test/sm-tr.mkv', 'TR | Quiet Valley', 'mkv')`, a); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET source_name = 'DE | Quiet Valley' WHERE item_id = $1 AND source_name = ''`, a); err != nil {
		t.Fatal(err)
	}
	made2, err := s.SplitTitle(ctx, a, func(u string) string { return u })
	if err != nil || len(made2) != 1 {
		t.Fatal("second split", made2, err)
	}
	if err := s.GroupWorks(ctx, []int64{a, made2[0]}); err != nil {
		t.Fatal(err)
	}
	if w2, hand := workOf(t, s, ctx, made2[0]); w2 != 0 || hand != "separate" {
		t.Fatalf("the half of a separated title: work %d, %q", w2, hand)
	}

	// merge: the copy was joined to the work by hand and is the primary; the title that stays inherits both
	keep, gone := film(t, s, ctx, lib, "sm:keep", "", 910042), film(t, s, ctx, lib, "sm:gone", "", 0)
	if err := s.JoinWork(ctx, gone, b); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkPrimary(ctx, gone); err != nil {
		t.Fatal(err)
	}
	var file int64
	if err := s.pool.QueryRow(ctx, `SELECT id FROM vod_files WHERE item_id = $1`, gone).Scan(&file); err != nil {
		t.Fatal(err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var out SourceSync
	if err := mergeItems(ctx, tx, []titleMerge{{from: gone, to: keep, file: file}}, &out); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if w2, hand := workOf(t, s, ctx, keep); w2 != w || hand != "joined" {
		t.Fatalf("after the merge the title is in work %d (want %d), %q", w2, w, hand)
	}
	ms, err := s.WorkMembers(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, m := range ms {
		ids = append(ids, m.ID)
		if m.Primary != (m.ID == keep) {
			t.Fatalf("primary after the merge: %+v, want %d", ms, keep)
		}
	}
	if !slices.Contains(ids, keep) || slices.Contains(ids, gone) || len(ids) != 3 {
		t.Fatal("members after the merge:", ids)
	}
}

// TestFillFileLangs: the languages of a file's tracks are read from its media
// info in batches, and again when it is probed anew.
func TestFillFileLangs(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	a, b := film(t, s, ctx, lib, "fl:a", "", 0), film(t, s, ctx, lib, "fl:b", "", 0)
	set := func(item int64, media any) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `UPDATE vod_files SET media = $2 WHERE item_id = $1`, item, media); err != nil {
			t.Fatal(err)
		}
	}
	langs := func(item int64) string {
		t.Helper()
		var out string
		if err := s.pool.QueryRow(ctx, `SELECT array_to_string(audio_langs, ',') || '|' || array_to_string(sub_langs, ',') || '|' || (langs_at IS NOT NULL) FROM vod_files WHERE item_id = $1`, item).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	fill := func() {
		t.Helper()
		for {
			n, err := s.FillFileLangs(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				return
			}
		}
	}
	set(a, `{"audio":[{"codec":"aac","lang":"ger"},{"codec":"ac3","lang":"eng"},{"codec":"aac","lang":"deu"}],"subs":[{"codec":"srt","lang":"eng"},{"codec":"srt","lang":"und"}]}`)
	set(b, `{"audio":[{"codec":"aac","lang":""}]}`)
	fill()
	if got := langs(a); got != "de,en|en|true" {
		t.Fatal("languages of a file with two:", got)
	}
	if got := langs(b); got != "||true" {
		t.Fatal("languages of a file that names none:", got)
	}
	it, err := s.ItemByID(ctx, a)
	if err != nil || !slices.Equal(it.AudioLangs, []string{"de", "en"}) || !slices.Equal(it.SubLangs, []string{"en"}) {
		t.Fatalf("the title's languages: %+v %v", it, err)
	}
	// probed anew: read again; no media any more: none
	set(a, `{"audio":[{"codec":"aac","lang":"tur"}]}`)
	if got := langs(a); got != "de,en|en|false" {
		t.Fatal("after a new probe, before the fill:", got)
	}
	set(b, nil)
	fill()
	if got := langs(a); got != "tr||true" {
		t.Fatal("after a new probe:", got)
	}
	if got := langs(b); got != "||false" {
		t.Fatal("a file without media info:", got)
	}
}

// TestWorkBackToAutomatic: a decision by hand stays through Fix match and
// every grouping; only Group automatically takes it back.
func TestWorkBackToAutomatic(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910041, 910042)
	a, b, c := film(t, s, ctx, lib, "au:a", "de-DE", 910041), film(t, s, ctx, lib, "au:b", "en-US", 910041), film(t, s, ctx, lib, "au:c", "fr-FR", 910042)
	if err := s.GroupWorks(ctx, []int64{a, b, c}); err != nil {
		t.Fatal(err)
	}
	wa, _ := workOf(t, s, ctx, a)
	wc, _ := workOf(t, s, ctx, c)
	// separated, then matched anew to the film it was separated from: still alone
	if err := s.SeparateTitle(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResetMetadata(ctx, b, 0, 910041); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveItemMetadata(ctx, b, ItemMetadata{TMDB: 910041, Title: "Quiet Valley au:b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.GroupWorks(ctx, []int64{a, b}); err != nil {
		t.Fatal(err)
	}
	if w, hand := workOf(t, s, ctx, b); w != 0 || hand != "separate" {
		t.Fatalf("a separated title after Fix match: work %d, %q", w, hand)
	}
	if err := s.AutoWork(ctx, b); err != nil {
		t.Fatal(err)
	}
	if w, hand := workOf(t, s, ctx, b); w != wa || hand != "" {
		t.Fatalf("back to automatic: work %d (%q), want %d", w, hand, wa)
	}
	// joined by hand to another film: back to automatic it returns to its own
	if err := s.JoinWork(ctx, b, c); err != nil {
		t.Fatal(err)
	}
	if w, hand := workOf(t, s, ctx, b); w != wc || hand != "joined" {
		t.Fatalf("joined by hand: work %d (%q), want %d", w, hand, wc)
	}
	if err := s.AutoWork(ctx, b); err != nil {
		t.Fatal(err)
	}
	if w, hand := workOf(t, s, ctx, b); w != wa || hand != "" {
		t.Fatalf("a joined title back to automatic: work %d (%q), want %d", w, hand, wa)
	}
	// a title without a TMDB id that was joined by hand is alone, and the work made for it goes
	x, y := film(t, s, ctx, lib, "au:x", "", 0), film(t, s, ctx, lib, "au:y", "", 0)
	if err := s.JoinWork(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	made, _ := workOf(t, s, ctx, x)
	if err := s.AutoWork(ctx, x); err != nil {
		t.Fatal(err)
	}
	if err := s.AutoWork(ctx, y); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_works WHERE id = $1`, made).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if w, _ := workOf(t, s, ctx, x); w != 0 || left != 0 {
		t.Fatalf("titles without a TMDB id back to automatic: work %d, the work made by hand is left %d times", w, left)
	}
	if err := s.AutoWork(ctx, 1<<40); !errors.Is(err, ErrNotFound) {
		t.Fatal("a title that is not there:", err)
	}
}

// TestDropEmptyWorks: works whose titles were deleted are removed in steps.
func TestDropEmptyWorks(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	cleanWorks(t, s, ctx, 910051, 910052, 910053)
	other := worksLibrary(t, s, ctx, "Gone", "movie")
	var keep int64
	for i, tmdb := range []int{910051, 910052, 910053} {
		a := film(t, s, ctx, lib, "dw:a"+strconv.Itoa(i), "de-DE", tmdb)
		b := film(t, s, ctx, other, "dw:b"+strconv.Itoa(i), "en-US", tmdb)
		if err := s.GroupWorks(ctx, []int64{a, b}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			keep = a
			continue
		}
		if _, err := s.pool.Exec(ctx, `DELETE FROM vod_items WHERE id = $1`, a); err != nil { // with its library gone, the work is empty
			t.Fatal(err)
		}
	}
	if err := s.DeleteLibrary(ctx, other); err != nil {
		t.Fatal(err)
	}
	empty := func() (n int) {
		if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM vod_works w WHERE tmdb_id = ANY($1) AND NOT EXISTS (SELECT 1 FROM vod_items i WHERE i.work_id = w.id)`,
			[]int{910051, 910052, 910053}).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if empty() != 2 {
		t.Fatal("empty works before the clean-up:", empty())
	}
	for {
		n, err := s.DropEmptyWorks(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	if w, _ := workOf(t, s, ctx, keep); empty() != 0 || w == 0 {
		t.Fatalf("after the clean-up: %d empty works, the film that is left is in work %d", empty(), w)
	}
}

// TestWorksAtTheSameTime: the tool, the grouping after imports and decisions
// by hand put the same titles into works at the same time without waiting
// for each other for ever, and two starts of the tool make one run.
func TestWorksAtTheSameTime(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	other := worksLibrary(t, s, ctx, "Beside", "movie")
	const films = 60
	tmdb := make([]int, films)
	var ids []int64
	for i := range tmdb {
		tmdb[i] = 910100 + i
	}
	cleanWorks(t, s, ctx, tmdb...)
	for i, id := range tmdb {
		ids = append(ids, film(t, s, ctx, lib, "at:a"+strconv.Itoa(i), "de-DE", id), film(t, s, ctx, other, "at:b"+strconv.Itoa(i), "en-US", id))
	}
	// several starts at once: one run
	const starts = 8
	started := make(chan error, starts)
	var batch atomic.Int64
	for i := 0; i < starts; i++ {
		go func() {
			id, err := s.StartWorkBatch(ctx, "test")
			if err == nil {
				batch.Store(id)
			}
			started <- err
		}()
	}
	ok := 0
	for i := 0; i < starts; i++ {
		if err := <-started; err == nil {
			ok++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal("a start of the tool:", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d starts of the tool at once made %d runs", starts, ok)
	}
	t.Cleanup(func() { _, _ = s.pool.Exec(ctx, `DELETE FROM vod_work_batches WHERE id = $1`, batch.Load()) })
	// the run in small steps, the grouping of imports in the other direction, and decisions by hand
	done := make(chan error, 3)
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	go func() {
		for {
			n, err := s.ApplyWorkBatch(tctx, batch.Load(), 7)
			if err != nil || n == 0 {
				done <- err
				return
			}
		}
	}()
	go func() {
		for i := len(ids); i > 0; i -= 5 {
			if err := s.GroupWorks(tctx, ids[max(0, i-5):i]); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	go func() {
		for i := 0; i+3 < len(ids); i += 8 {
			if err := s.JoinWork(tctx, ids[i+3], ids[i]); err != nil {
				done <- err
				return
			}
			if err := s.AutoWork(tctx, ids[i+3]); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for i := 0; i < 3; i++ {
		if err := <-done; err != nil {
			t.Fatal("at the same time:", err)
		}
	}
	if err := s.FinishWorkBatch(ctx, batch.Load(), "done", ""); err != nil {
		t.Fatal(err)
	}
	var works, alone int
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT work_id), count(*) FILTER (WHERE work_id IS NULL) FROM vod_items WHERE id = ANY($1)`, ids).Scan(&works, &alone); err != nil {
		t.Fatal(err)
	}
	if works != films || alone != 0 {
		t.Fatalf("%d works for %d films, %d titles alone", works, films, alone)
	}
}
