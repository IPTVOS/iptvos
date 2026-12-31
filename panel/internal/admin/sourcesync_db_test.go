package admin

import (
	"strings"
	"testing"
)

// TestReusedNumber: with the line's new credentials the provider gives a
// film's number to another film. The old title is missing, the new film a
// title of its own: neither plays or replaces the other.
func TestReusedNumber(t *testing.T) {
	r := newVODRig(t)
	films, series := "DE | Films $T", "DE | Series $T"
	r.list(films+" ; DE | Quiet Valley ; http://one.example/movie/u/p/$T1.mkv",
		films+" ; DE | Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv",
		series+" ; DE | North Pier S01 E01 ; http://one.example/series/u/p/$T3.mkv",
		films+" ; Тихая долина ; http://one.example/movie/u/p/$T4.mkv", films+" ; Огни гавани ; http://one.example/movie/u/p/$T5.mkv")
	r.reload()
	r.importAll(nil, films)
	r.importAll(map[string]any{"as_series": true}, series)

	r.list(films+" ; DE | Paper Moonrise ; http://one.example/movie/u2/p2/$T1.mkv",
		films+" ; DE | Harbour Lights (2020) ; http://one.example/movie/u2/p2/$T2.mkv",
		series+" ; DE | Glass Orchard S01 E01 ; http://one.example/series/u2/p2/$T3.mkv",
		films+" ; ТИХАЯ ДОЛИНА ; http://one.example/movie/u2/p2/$T4.mkv", films+" ; Другой фильм ; http://one.example/movie/u2/p2/$T5.mkv")
	const want = `Harbour Lights http://one.example/movie/u2/p2/$T2.mkv
		North Pier 1x1 http://one.example/series/u/p/$T3.mkv missing
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing
		Огни гавани http://one.example/movie/u/p/$T5.mkv missing
		Тихая долина http://one.example/movie/u2/p2/$T4.mkv`
	r.reload()
	r.want("numbers given to others", r.q(rigFiles), want)
	r.importAll(nil, films)
	r.reload()
	r.want("the new films beside them", r.q(rigFiles), strings.NewReplacer("\n\t\tQuiet", "\n\t\tPaper Moonrise http://one.example/movie/u2/p2/$T1.mkv\n\t\tQuiet",
		"\n\t\tОгни", "\n\t\tДругой фильм http://one.example/movie/u2/p2/$T5.mkv\n\t\tОгни").Replace(want))
}

// TestReusedNumberUnknownName: a title whose playlist name was never recorded
// (added before 2.0.4) does not take the film another title already is.
func TestReusedNumberUnknownName(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	r.list(films+" ; Paper Moonrise (2021) ; http://one.example/movie/u2/p2/$T1.mkv", films+" ; Glass Orchard ; http://one.example/movie/u2/p2/$T2.mkv")
	r.reload()
	r.importAll(nil, films)
	lib := r.id(`SELECT i.library_id FROM vod_items i JOIN vod_files f ON f.item_id = i.id WHERE f.source_url LIKE '%' || $1 || '1.mkv'`, r.tag)
	for n, title := range map[string]string{"1": "Quiet Valley", "2": "Harbour Lights"} {
		item := r.id(`INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'movie', $2, $3) RETURNING id`, lib, "old"+r.tag+n, title)
		r.exec(`INSERT INTO vod_files (rel_path, size, mtime, item_id, source_url, provider_id) VALUES ('', 0, 0, $1, $2, $3)`, item, "http://one.example/movie/u/p/"+r.tag+n+".mkv", r.provider.ID)
	}
	r.reload()
	r.want("both stay what they are", r.q(rigFiles), `Glass Orchard http://one.example/movie/u2/p2/$T2.mkv
		Harbour Lights http://one.example/movie/u/p/$T2.mkv missing
		Paper Moonrise http://one.example/movie/u2/p2/$T1.mkv
		Quiet Valley http://one.example/movie/u/p/$T1.mkv missing`)
}
