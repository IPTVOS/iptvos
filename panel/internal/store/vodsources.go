package store

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
)

// A provider that changes its host or the line's credentials changes every
// URL of its playlist. The library's films and episodes stay the titles they
// are: their files get the new URL (SyncProviderFiles).

// MovieIDBase is what the player ids of library films start above: the id is
// this plus the title's. It holds for stream_moved too, where a film merged
// into another title keeps its player id (mergeItems).
const MovieIDBase = 100_000_000

// EpisodeIDBase is the same for the player ids of library episodes.
const EpisodeIDBase = 200_000_000

// XtreamKey is the stream of an Xtream Codes style URL – its kind and
// number, without host, credentials and extension
// (http://h/live/u/p/123.ts and http://h2/u2/p2/123 → "live:123"; "" = not such a URL).
func XtreamKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.RawQuery != "" {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(parts) == 3: // /user/pass/id (live)
	case len(parts) == 4 && (parts[0] == "live" || parts[0] == "movie" || parts[0] == "series"):
	default:
		return ""
	}
	id := parts[len(parts)-1]
	if i := strings.IndexByte(id, '.'); i >= 0 {
		id = id[:i]
	}
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return ""
	}
	kind := "live"
	if len(parts) == 4 && parts[0] != "live" {
		kind = parts[0]
	}
	return kind + ":" + id
}

// sourceKey is what stays of a VOD URL when its provider changes host or
// credentials: the Xtream stream, else the path and query ("" = neither).
func sourceKey(raw string) string {
	if k := XtreamKey(raw); k != "" {
		return k
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return ""
	}
	return "path:" + u.EscapedPath() + "?" + u.RawQuery
}

func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// SourceSync is what SyncProviderFiles did.
type SourceSync struct {
	Relinked int       // files that got their new URL
	Merged   int       // second copies of a title that an address change had left behind
	Back     int       // missing files listed again
	Missing  int       // files newly missing
	Titles   []ItemRef // titles of the newly missing files (at most 5, none of an adult library)
	List     ShortList // how much of the library the playlist still has
}

// ItemRef names a library title.
type ItemRef struct {
	ID    int64
	Title string
}

// providerFile is a library file that comes from a playlist.
type providerFile struct {
	id, item, episode int64
	url, name         string // name: the entry's when last seen ("" = not recorded)
	missing           bool
	byHand            bool // edited: url is the link the playlist has, the file plays another one
	adopt             bool // no provider recorded yet
	library, tmdb     int
	title, original   string
	year, season, num int
	reused            bool   // its URL is another title's by now
	block             bool   // and surely so: it must not play
	wasReused         bool   // that is recorded (source_reused)
	same              bool   // the operator said the link is this title's (source_same)
	folder            string // the title's key: what a playlist called it, or an id
}

// likeness compares a playlist entry with the file's title and the name its
// own entry had ("" = not known).
func (f *providerFile) likeness(e *ImportEntry, name string) likeness {
	if onceGarbled(name, e.Name) || f.garbledTitle(e) != "" {
		return sameTitle
	}
	id := identityOf(e.Name, f.episode > 0)
	best := compareTitles(libraryIdentity(f.title, f.year, f.season, f.num), id)
	if best < sameTitle && f.original != "" { // the title is TMDB's by now
		best = max(best, compareTitles(libraryIdentity(f.original, f.year, f.season, f.num), id))
	}
	if best < sameTitle && name != "" {
		best = max(best, compareTitles(identityOf(name, f.episode > 0), id))
	}
	return best
}

// garbledTitle is the title an entry gives the file's own one that was stored
// with unreadable letters ("" = it was not, or the entry is another title).
func (f *providerFile) garbledTitle(e *ImportEntry) string {
	if !strings.ContainsRune(f.title, unicode.ReplacementChar) {
		return ""
	}
	if t, _ := entryTitle(e.Name, f.episode > 0); onceGarbled(f.title, t) {
		return t
	}
	return ""
}

// readTitle gives a title stored with unreadable letters its name, a series
// also the key it is found by; TMDB is asked again when it did not know it.
func readTitle(b *pgx.Batch, f *providerFile, title string) {
	b.Queue(`UPDATE vod_items i SET title = $2, updated_at = now(), metadata_error = CASE WHEN tmdb_id IS NULL THEN '' ELSE metadata_error END,
			metadata_at = CASE WHEN tmdb_id IS NULL AND metadata_error <> '' THEN NULL ELSE metadata_at END,
			folder = CASE WHEN left(folder, length($3)) = $3 AND NOT EXISTS (SELECT 1 FROM vod_items o WHERE o.library_id = i.library_id AND o.folder = $4 || substr(i.folder, length($3) + 1))
				THEN $4 || substr(folder, length($3) + 1) ELSE folder END
		WHERE id = $1 AND title = $5`, f.item, title, RemoteKey(f.title, f.year), RemoteKey(title, f.year), f.title)
}

// SyncProviderFiles compares a provider's films and episodes in the library
// with its playlist (entries), after every download:
//
//   - a file whose URL left the playlist while the same stream is listed under
//     another one gets that URL: title, category, servers and old player ids
//     stay. The same stream is the same Xtream number (or path) with the same
//     name: a provider gives a number it no longer needs to another film.
//     Without a recorded name the number counts on the same host, on another
//     host only with the other titles' names (relinkable). A URL without such
//     a key is followed by its exact name when that is unambiguous.
//   - a file whose URL the playlist now gives to another film or episode is
//     missing, too, and keeps the name it had: the new one is imported as a
//     title of its own (reusedURLs). The old one no longer plays that link
//     (source_reused), else it would show the other film – unless the names
//     look more like a playlist that was renamed (blockReused). Without a
//     recorded name only a title that is beyond doubt another one counts
//     (unnamedReused).
//   - a film that such a change had put into the library a second time is
//     merged into the older title – only the same film, and only when the copy
//     has no other source.
//   - a file still not listed is missing (source_missing_at), one listed again
//     no longer. Around a playlist that is Short only those that two
//     downloads in a row did not have (before: ShortList.Missing of the last one).
//
// Files without a provider (imported before it was recorded) are taken over
// when the playlist lists their URL. One whose stream is listed under another
// URL of its host is the playlist's only when it was seen in a playlist
// (source_name) or has a login this provider is known to have had: a title
// added by hand with a login of its own stays as it is. prevName gives the
// name an URL had in the playlist before ("" = not known). providerID 0: a
// playlist imported without a provider – its earlier titles on the same host
// are followed, none is missing.
//
// A link edited by hand is not touched: only the playlist's link it can go
// back to (playlist_url) follows the playlist.
func (s *Store) SyncProviderFiles(ctx context.Context, providerID int64, entries []ImportEntry, prevName func(url string) string, before map[int64]bool) (*SourceSync, error) {
	out := &SourceSync{}
	cur := map[string]*ImportEntry{}
	byKey, byName := map[string][]*ImportEntry{}, map[string][]*ImportEntry{}
	hosts := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		if cur[e.URL] != nil || !ValidSourceURL(e.URL) {
			continue
		}
		// any entry: a group may be imported as films whatever its links look like
		cur[e.URL] = e
		if !mayBeTitle(e) {
			continue // no film takes the link of a channel
		}
		if k := sourceKey(e.URL); k != "" {
			byKey[k] = append(byKey[k], e)
		}
		byName[e.Name] = append(byName[e.Name], e)
		hosts[urlHost(e.URL)] = true
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	files, err := providerFiles(ctx, tx, providerID)
	if err != nil {
		return nil, err
	}
	shared, err := sharedHosts(ctx, tx, providerID)
	if err != nil {
		return nil, err
	}

	logins, err := knownLogins(ctx, tx, providerID, cur, files)
	if err != nil {
		return nil, err
	}

	held := map[string][]*providerFile{} // the playlist's files by their URL
	for i := range files {
		if f := &files[i]; !f.byHand {
			held[f.url] = append(held[f.url], f)
		}
	}
	if providerID == 0 {
		prevName = func(string) string { return "" }
	}
	unnamedReused(files, cur, held, prevName, providerID)
	reusedURLs(files, cur, byName, held, prevName)
	blockReused(files, cur, byName)

	var adopt, adoptHand, back, gone, reused, marked, unmarked []int64
	var namedIDs []int64
	var names []string
	var lost []*providerFile // not listed under their URL
	b := &pgx.Batch{}
	read := map[int64]bool{} // titles that got their letters back
	for i := range files {
		f := &files[i]
		if !f.adopt && !f.byHand && !f.missing {
			out.List.Known++
			if cur[f.url] != nil || len(byKey[sourceKey(f.url)]) > 0 {
				out.List.Listed++
			}
		}
		if e := cur[f.url]; e != nil {
			switch {
			case !f.adopt || providerID == 0:
			case f.byHand:
				adoptHand = append(adoptHand, f.id)
			default:
				adopt = append(adopt, f.id)
			}
			switch {
			case f.block && !f.wasReused:
				marked = append(marked, f.id)
			case !f.reused && f.wasReused:
				unmarked = append(unmarked, f.id)
			}
			if f.reused {
				if f.name != "" { // reusedURLs may have learned it just now
					namedIDs, names = append(namedIDs, f.id), append(names, f.name)
				}
				if !f.missing && !f.byHand {
					reused = append(reused, f.id)
				}
				continue
			}
			if f.missing {
				back = append(back, f.id)
			}
			if f.name != e.Name {
				namedIDs, names = append(namedIDs, f.id), append(names, e.Name)
			}
			if t := f.garbledTitle(e); t != "" && !read[f.item] {
				read[f.item] = true
				readTitle(b, f, t)
			}
			continue
		}
		if f.adopt && (!hosts[urlHost(f.url)] || shared[urlHost(f.url)] || sourceKey(f.url) == "" || len(byKey[sourceKey(f.url)]) == 0) {
			continue // another provider's, or added by hand
		}
		if f.name == "" {
			if f.name = prevName(f.url); f.name != "" && !f.adopt { // the next snapshot does not know it any more
				namedIDs, names = append(namedIDs, f.id), append(names, f.name)
			}
		}
		if f.adopt && f.name == "" && !logins[urlLogin(f.url)] {
			continue // added by hand with another line of the same service
		}
		lost = append(lost, f)
	}

	target := relinkable(lost, byKey, byName, held)
	for _, f := range lost {
		if e := target[f.id].ImportEntry; e == nil && !f.adopt && !f.missing && !f.byHand {
			gone = append(gone, f.id)
		} else if e != nil && !read[f.item] {
			if t := f.garbledTitle(e); t != "" {
				read[f.item] = true
				readTitle(b, f, t)
			}
		}
	}
	gone = append(out.List.confirm(gone, before), reused...) // the entry is there: no matter of a short playlist
	out.Missing = len(gone)
	if len(target) > 0 {
		if err := relinkFiles(ctx, tx, providerID, lost, target, out); err != nil {
			return nil, err
		}
	}
	out.Back = len(back)
	if len(adopt) > 0 {
		b.Queue(`UPDATE vod_files SET provider_id = $1 WHERE id = ANY($2)`, providerID, adopt)
	}
	if len(adoptHand) > 0 {
		b.Queue(`UPDATE vod_files SET playlist_provider_id = $1 WHERE id = ANY($2)`, providerID, adoptHand)
	}
	if len(back) > 0 {
		b.Queue(`UPDATE vod_files SET source_missing_at = NULL, source_at = now() WHERE id = ANY($1)`, back)
	}
	if len(namedIDs) > 0 {
		b.Queue(`UPDATE vod_files f SET source_name = x.n FROM unnest($1::bigint[], $2::text[]) AS x(id, n) WHERE f.id = x.id`, namedIDs, names)
	}
	if len(marked) > 0 {
		b.Queue(`UPDATE vod_files SET source_reused = true WHERE id = ANY($1)`, marked)
	}
	if len(unmarked) > 0 {
		b.Queue(`UPDATE vod_files SET source_reused = false WHERE id = ANY($1)`, unmarked)
	}
	if len(gone) > 0 {
		b.Queue(`UPDATE vod_files SET source_missing_at = now() WHERE id = ANY($1)`, gone)
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return nil, mapErr(err)
	}
	if len(gone) > 0 {
		rows, err := tx.Query(ctx, `SELECT DISTINCT i.id, i.title FROM vod_files f JOIN vod_items i ON i.id = f.item_id JOIN vod_libraries l ON l.id = i.library_id
			WHERE f.id = ANY($1) AND NOT l.adult ORDER BY i.title LIMIT 5`, gone)
		if err != nil {
			return nil, err
		}
		if out.Titles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ItemRef]); err != nil {
			return nil, err
		}
	}
	return out, mapErr(tx.Commit(ctx))
}

// providerFiles are the library's URL files of a provider and those without
// one. Films and episodes are read separately and without functions around
// the columns: PostgreSQL then plans for the number of rows there are, also
// on tables it has no statistics of yet, and no join sees the empty episodes
// of all the films.
func providerFiles(ctx context.Context, tx pgx.Tx, providerID int64) ([]providerFile, error) {
	const cols = `SELECT f.id, f.item_id, %s, COALESCE(NULLIF(f.playlist_url, ''), f.source_url), f.source_name, f.source_missing_at IS NOT NULL,
			f.playlist_provider_id IS NULL AND f.provider_id IS NULL, f.playlist_url <> '', f.source_reused, f.source_same,
			i.folder, i.library_id, COALESCE(i.tmdb_id, 0), i.title, i.original_title, COALESCE(i.year, 0), %s
		FROM vod_files f JOIN vod_items i ON i.id = f.item_id %s
		WHERE f.root_id IS NULL AND f.source_url NOT LIKE 'engine://%%' AND f.episode_id %s
			AND (f.playlist_provider_id = $1 OR (f.playlist_provider_id IS NULL AND (f.provider_id = $1 OR f.provider_id IS NULL)))`
	var out []providerFile
	for _, q := range []string{
		fmt.Sprintf(cols, "0::bigint", "0, 0", "", "IS NULL"),
		fmt.Sprintf(cols, "e.id", "e.season, e.episode", "JOIN vod_episodes e ON e.id = f.episode_id", "IS NOT NULL"),
	} {
		rows, err := tx.Query(ctx, q, providerID)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var f providerFile
			if err := rows.Scan(&f.id, &f.item, &f.episode, &f.url, &f.name, &f.missing, &f.adopt, &f.byHand, &f.wasReused, &f.same, &f.folder, &f.library, &f.tmdb,
				&f.title, &f.original, &f.year, &f.season, &f.num); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b providerFile) int { return cmp.Compare(a.id, b.id) })
	return out, nil
}

// singleSource says which of the titles have one source only.
func singleSource(ctx context.Context, tx pgx.Tx, items []int64) (map[int64]bool, error) {
	rows, err := tx.Query(ctx, `SELECT item_id FROM vod_files WHERE item_id = ANY($1) GROUP BY item_id HAVING count(*) = 1`, items)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// sharedHosts are the hosts other providers' library files play from.
func sharedHosts(ctx context.Context, tx pgx.Tx, providerID int64) (map[string]bool, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT lower(substring(host FROM '^[a-z]+://([^/]+)')) FROM providers WHERE id <> $1 AND host <> ''
		UNION SELECT DISTINCT lower(substring(source_url FROM '^[a-z]+://([^/]+)')) FROM vod_files WHERE provider_id <> $1`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var h *string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		if h != nil {
			out[*h] = true
		}
	}
	return out, rows.Err()
}

// urlLogin is the line a URL is asked for with: its host and credentials.
func urlLogin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	login := u.User.String()
	if XtreamKey(raw) != "" {
		login = path.Dir(u.Path)
		for _, kind := range []string{"/live/", "/movie/", "/series/"} {
			login = strings.Replace(login, kind, "/", 1)
		}
	}
	return strings.ToLower(u.Host) + " " + login
}

// knownLogins are the lines the playlist (cur) and its earlier versions are
// known by: those of the library files and channels that came from it.
func knownLogins(ctx context.Context, tx pgx.Tx, providerID int64, cur map[string]*ImportEntry, files []providerFile) (map[string]bool, error) {
	out := map[string]bool{}
	for u := range cur {
		out[urlLogin(u)] = true
	}
	open := false // a file whose origin is not known
	for i := range files {
		if f := &files[i]; !f.adopt || f.name != "" {
			out[urlLogin(f.url)] = true
		} else {
			open = open || cur[f.url] == nil
		}
	}
	if !open || providerID == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT source_url FROM streams WHERE provider_id = $1`, providerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out[urlLogin(u)] = true
	}
	return out, rows.Err()
}

// unnamedReused finds the files whose URL the playlist gives to another title
// although nobody knows what it called theirs: added before the names were
// recorded, and in no snapshot. Only what is beyond doubt counts – switching
// off a good title is worse than missing one: another name, and a year that
// contradicts or the old title under a URL no title has yet. The name of a
// title that TMDB may have renamed is no proof by itself: then it takes both.
// A provider's playlist says nothing about a title added without it.
func unnamedReused(files []providerFile, cur map[string]*ImportEntry, held map[string][]*providerFile, prevName func(string) string, providerID int64) {
	list := titleList{cur: cur, held: held}
	for i := range files {
		f := &files[i]
		e := cur[f.url]
		if e == nil || f.name != "" || f.same || f.byHand || f.adopt && providerID != 0 || prevName(f.url) != "" || !f.otherName(e) {
			continue
		}
		if slices.ContainsFunc(held[f.url], func(h *providerFile) bool {
			return h.item != f.item && h.tmdb > 0 && h.tmdb == f.tmdb && h.name == e.Name
		}) {
			continue // the same film by TMDB
		}
		title, year, own := f.sourceTitle()
		apart, known := yearsApart(e, f.episode > 0, year, f.year)
		if known && !apart {
			continue // the same year: rather a translated name
		}
		if own && apart || (own || apart) && list.elsewhere(f, title, year) {
			if f.name = title; year > 0 {
				f.name += " (" + strconv.Itoa(year) + ")"
			}
			if f.episode > 0 {
				f.name += fmt.Sprintf(" S%02dE%02d", f.season, f.num)
			}
			f.reused, f.block = true, true
		}
	}
}

// sourceTitle is the title and year the file's title was imported with; own:
// that is known, not TMDB's name of it. A series' key keeps the name.
func (f *providerFile) sourceTitle() (title string, year int, own bool) {
	if id := identityOf(f.keyName(), false)[0]; id.year > 0 {
		return id.title, id.year, true
	}
	return f.title, f.year, f.tmdb == 0
}

// keyName is the title's key without its language ("" = a film's, by number).
func (f *providerFile) keyName() string {
	if strings.HasPrefix(f.folder, "stream:") {
		return ""
	}
	if n := len(f.folder); n > 5 && f.folder[n-1] == '}' && f.folder[n-5:n-3] == " {" {
		return f.folder[:n-5]
	}
	return f.folder
}

// otherName: the entry's name has nothing to do with any name of the file's
// title. Another episode of the same series is no other name.
func (f *providerFile) otherName(e *ImportEntry) bool {
	if f.garbledTitle(e) != "" {
		return false
	}
	entry := identityOf(e.Name, f.episode > 0)
	for i := range entry {
		entry[i].year, entry[i].season, entry[i].episode = 0, 0, 0
	}
	for _, n := range []string{f.title, f.original, identityOf(f.keyName(), false)[0].title} {
		if n != "" && compareTitles(libraryIdentity(n, 0, 0, 0), entry) != otherTitle {
			return false
		}
	}
	return true
}

// yearsApart: the entry's year is none of these, by more than one; known:
// there are years to compare.
func yearsApart(e *ImportEntry, episode bool, years ...int) (apart, known bool) {
	_, y := entryTitle(e.Name, episode)
	apart = true
	for _, x := range years {
		if x > 0 && y > 0 {
			known = true
			apart = apart && (x-y > 1 || y-x > 1)
		}
	}
	return known && apart, known
}

// surelyOther: by the name and year it was imported with, the file's title is
// not the entry's.
func (f *providerFile) surelyOther(e *ImportEntry) bool {
	_, year, own := f.sourceTitle()
	apart, _ := yearsApart(e, f.episode > 0, year, f.year)
	return own && apart && f.otherName(e)
}

// titleList finds titles in a playlist by their names; it is read at the
// first question, films and episodes apart.
type titleList struct {
	cur     map[string]*ImportEntry
	held    map[string][]*providerFile
	byTitle [2]map[string][]*ImportEntry
}

// elsewhere: the playlist has the file's title under a URL that no title of
// the library has yet.
func (l *titleList) elsewhere(f *providerFile, title string, year int) bool {
	kind := 0
	if f.episode > 0 {
		kind = 1
	}
	if l.byTitle[kind] == nil {
		l.byTitle[kind] = map[string][]*ImportEntry{}
		for _, e := range l.cur {
			if mayBeTitle(e) {
				for _, id := range identityOf(e.Name, kind == 1) {
					l.byTitle[kind][id.title] = append(l.byTitle[kind][id.title], e)
				}
			}
		}
	}
	id := libraryIdentity(title, year, f.season, f.num)
	for _, e := range l.byTitle[kind][id[0].title] {
		if e.URL != f.url && len(l.held[e.URL]) == 0 && compareTitles(id, identityOf(e.Name, kind == 1)) == sameTitle {
			return true
		}
	}
	return false
}

// reusedURLs finds the files whose URL the playlist gives to another film or
// episode by now: by the names of both entries, unless the new one is the
// title's own name or TMDB says it is the same film. A name that only got
// longer is the same title when the others' names mostly stayed, and a
// playlist that renamed (nearly) everything has not changed its films.
func reusedURLs(files []providerFile, cur map[string]*ImportEntry, byName map[string][]*ImportEntry, held map[string][]*providerFile, prevName func(string) string) {
	const all = 10 // fewer renamed ones say nothing about the playlist
	var unsure, other []*providerFile
	agree, differ := 0, 0
	for i := range files {
		f := &files[i]
		e := cur[f.url]
		if e == nil {
			continue
		}
		if f.reused {
			continue // unnamedReused
		}
		name := f.name
		if name == "" {
			name = prevName(f.url)
		}
		if name == e.Name {
			agree++
			continue
		}
		if name == "" {
			continue // seen for the first time
		}
		like := f.likeness(e, name)
		for _, h := range held[f.url] {
			if f.episode == 0 && h.item != f.item && h.tmdb > 0 && h.tmdb == f.tmdb && h.name == e.Name {
				like = sameTitle
			}
		}
		switch like {
		case sameTitle:
			agree++
		case unsureTitle:
			unsure = append(unsure, f)
		default:
			if other = append(other, f); !f.missing && len(byName[name]) == 0 {
				differ++
			}
		}
		if like != sameTitle {
			f.name, f.reused = name, true
		}
	}
	if agree > differ {
		for _, f := range unsure {
			f.reused = false
		}
	}
	if differ >= all && differ > 4*agree {
		for _, f := range other {
			if !f.missing && len(byName[f.name]) == 0 { // its old name listed elsewhere: the film is there, not here
				f.reused = false
			}
		}
	}
}

// blockReused says which of the reused URLs must not play under the old title.
// Names alone do not tell another film from the same one renamed: a provider
// that translates its list would switch off half of the library. It is
// another film when the years contradict or the old name is listed under
// another URL; the others are taken for that only while they are few.
func blockReused(files []providerFile, cur map[string]*ImportEntry, byName map[string][]*ImportEntry) {
	var unclear []*providerFile
	listed := 0
	for i := range files {
		f := &files[i]
		e := cur[f.url]
		if e == nil {
			continue
		}
		listed++
		if !f.reused || f.block {
			continue
		}
		before := identityOf(f.name, f.episode > 0)
		if before[0].year == 0 {
			before = libraryIdentity(f.title, f.year, f.season, f.num)[:1]
		}
		if f.wasReused || len(byName[f.name]) > 0 || !yearsMeet(before, identityOf(e.Name, f.episode > 0)[:1]) {
			f.block = true
		} else {
			unclear = append(unclear, f)
		}
	}
	if len(unclear) <= min(max(3, listed/50), 20) {
		for _, f := range unclear {
			f.block = true
		}
	}
}

// mayBeTitle: a playlist entry that can be a film or an episode.
func mayBeTitle(e *ImportEntry) bool {
	if e.Type == "vod" {
		return true
	}
	c := ContainerOf(e.URL)
	return c != "" && c != "ts" && c != "m3u8"
}

// RecordSourceNames records the playlist's names of the files that have none
// yet: those an import just made.
func (s *Store) RecordSourceNames(ctx context.Context, entries []ImportEntry) error {
	seen := make(map[string]bool, len(entries))
	var urls, names []string
	for i := range entries {
		if e := &entries[i]; e.Name != "" && !seen[e.URL] {
			seen[e.URL] = true
			urls, names = append(urls, e.URL), append(names, e.Name)
		}
	}
	_, err := s.pool.Exec(ctx, `UPDATE vod_files f SET source_name = x.n FROM unnest($1::text[], $2::text[]) AS x(u, n)
		WHERE f.source_url = x.u AND f.source_name = '' AND f.playlist_url = '' AND f.root_id IS NULL`, urls, names)
	return mapErr(err)
}

// relink is the new entry of a file.
type relink struct {
	*ImportEntry
	same bool // the title is this film or episode by its name (or TMDB), not only by its number
}

// relinkable finds the new entry of files whose URL left the playlist.
func relinkable(lost []*providerFile, byKey, byName map[string][]*ImportEntry, held map[string][]*providerFile) map[int64]relink {
	target := map[int64]relink{}
	type pair struct {
		f *providerFile
		e *ImportEntry
	}
	type votes struct {
		agree, differ int
		open          []pair // by their names neither the same nor another one
	}
	var there, moved votes // on the same host, on another one
	for _, f := range lost {
		es := byKey[sourceKey(f.url)]
		if len(es) != 1 {
			continue
		}
		e := es[0]
		like := f.likeness(e, f.name)
		// who has the new URL already: the title itself, the same film – or this entry is another title
		others := 0
		for _, h := range held[e.URL] {
			if h.reused {
				continue
			}
			others++
			if (h.item == f.item && h.episode == f.episode) || (f.episode == 0 && h.episode == 0 && h.tmdb > 0 && h.tmdb == f.tmdb) {
				like = sameTitle
			}
		}
		v := &there
		if urlHost(f.url) != urlHost(e.URL) {
			v = &moved
		}
		switch {
		case like == sameTitle:
			target[f.id] = relink{e, true}
			v.agree++
		case others > 0, like == otherTitle && (f.name != "" || !f.same && f.surelyOther(e)):
			v.differ++
		case f.name == "" && v == &there:
			target[f.id] = relink{e, false} // new credentials
		default:
			v.open = append(v.open, pair{f, e})
		}
	}
	// a longer name, or one that was never recorded while TMDB renamed the
	// title: the other titles say whether the service kept its numbers
	for _, v := range []votes{there, moved} {
		if v.agree > v.differ && v.agree*4 >= len(v.open) {
			for _, p := range v.open {
				target[p.f.id] = relink{p.e, false}
			}
		}
	}
	// no number: the exact name, when it left one URL and came under one other
	unlisted := map[string]int{}
	for _, f := range lost {
		if target[f.id].ImportEntry == nil && f.name != "" {
			unlisted[f.name]++
		}
	}
	for _, f := range lost {
		if target[f.id].ImportEntry != nil || f.name == "" || unlisted[f.name] != 1 || XtreamKey(f.url) != "" {
			continue
		}
		if es := byName[f.name]; len(es) == 1 && len(held[es[0].URL]) == 0 && XtreamKey(es[0].URL) == "" {
			target[f.id] = relink{es[0], true}
		}
	}
	return target
}

// yearsMeet: the names may be the same title's as far as their years go.
func yearsMeet(a, b []entryIdentity) bool {
	for _, x := range a {
		for _, y := range b {
			if d := x.year - y.year; x.year == 0 || y.year == 0 || d >= -1 && d <= 1 {
				return true
			}
		}
	}
	return false
}

// relinkFiles gives files their new entries: one file per title (episode)
// and entry stays, second copies of a film are merged into one title.
func relinkFiles(ctx context.Context, tx pgx.Tx, providerID int64, lost []*providerFile, target map[int64]relink, out *SourceSync) error {
	urls := make([]string, 0, len(target))
	for _, e := range target {
		urls = append(urls, e.URL)
	}
	// the files that have the new URLs already, with what their title is
	type holder struct {
		item, episode int64
		library, tmdb int
		movie         bool // a film whose link nobody edited: it may be a copy
		names         []string
	}
	holders := map[string][]holder{}
	rows, err := tx.Query(ctx, `SELECT f.source_url, f.item_id, COALESCE(f.episode_id, 0), i.library_id, COALESCE(i.tmdb_id, 0), i.kind = 'movie' AND f.playlist_url = '', ARRAY[i.title, i.original_title, f.source_name]
		FROM vod_files f JOIN vod_items i ON i.id = f.item_id WHERE f.source_url = ANY($1) ORDER BY f.item_id`, urls)
	if err != nil {
		return err
	}
	for rows.Next() {
		var u string
		var h holder
		if err := rows.Scan(&u, &h.item, &h.episode, &h.library, &h.tmdb, &h.movie, &h.names); err != nil {
			rows.Close()
			return err
		}
		holders[u] = append(holders[u], h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	var items []int64 // the films that may be copies
	for _, hs := range holders {
		for _, h := range hs {
			items = append(items, h.item)
		}
	}
	for _, f := range lost {
		if f.episode == 0 && target[f.id].ImportEntry != nil {
			items = append(items, f.item)
		}
	}
	only, err := singleSource(ctx, tx, items)
	if err != nil {
		return err
	}

	type place struct {
		url           string
		item, episode int64
	}
	taken := map[place]bool{}
	for u, hs := range holders {
		for _, h := range hs {
			taken[place{u, h.item, h.episode}] = true
		}
	}
	first := map[string]*providerFile{} // the film an entry goes to
	var ids, drop, handIDs []int64
	var handURL, handName []string
	var newURL, newName, newUA, newRef, newCont []string
	var films []*providerFile         // the titles that have copies
	copies := map[int64][]mergeFilm{} // by the title's file
	add := func(f *providerFile, c mergeFilm) {
		if copies[f.id] == nil {
			films = append(films, f)
		}
		copies[f.id] = append(copies[f.id], c)
	}
	for _, f := range lost {
		e := target[f.id]
		if e.ImportEntry == nil {
			continue
		}
		if f.byHand {
			handIDs, handURL, handName = append(handIDs, f.id), append(handURL, e.URL), append(handName, e.Name)
			continue
		}
		out.Relinked++
		if p := (place{e.URL, f.item, f.episode}); taken[p] {
			drop = append(drop, f.id) // a later import added the new URL beside it
			continue
		} else {
			taken[p] = true
		}
		if f.episode == 0 && e.same {
			if o := first[e.URL]; o == nil {
				first[e.URL] = f
			} else if only[f.item] && f.library == o.library && sameTMDB(f.tmdb, o.tmdb) {
				add(o, mergeFilm{f.item, f.tmdb}) // an earlier change had left this copy
				continue
			}
		}
		ids = append(ids, f.id)
		newURL, newName = append(newURL, e.URL), append(newName, e.Name)
		newUA, newRef, newCont = append(newUA, e.UserAgent), append(newRef, e.Referer), append(newCont, ContainerOf(e.URL))
	}
	for u, f := range first {
		for _, h := range holders[u] {
			if !h.movie || h.library != f.library || !sameTMDB(h.tmdb, f.tmdb) || h.item == f.item {
				continue
			}
			if only[h.item] && sameFilm(target[f.id].Name, h.names) { // the copy a later import made
				add(f, mergeFilm{h.item, h.tmdb})
			}
		}
	}
	if len(drop) > 0 {
		if err := keepProgrammes(ctx, tx, drop); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM vod_files WHERE id = ANY($1)`, drop); err != nil {
			return mapErr(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_files f SET source_url = x.u, source_name = x.n, provider_id = NULLIF($1::bigint, 0), source_missing_at = NULL, source_reused = false, source_at = now(),
			container = CASE WHEN x.c <> '' THEN x.c ELSE f.container END,
			source_user_agent = CASE WHEN x.ua <> '' THEN x.ua ELSE f.source_user_agent END,
			source_referer = CASE WHEN x.rf <> '' THEN x.rf ELSE f.source_referer END
		FROM unnest($2::bigint[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[]) AS x(id, u, n, ua, rf, c) WHERE f.id = x.id`,
		providerID, ids, newURL, newName, newUA, newRef, newCont); err != nil {
		return mapErr(err)
	}
	if len(handIDs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE vod_files f SET playlist_url = x.u, source_name = x.n, source_reused = false FROM unnest($1::bigint[], $2::text[], $3::text[]) AS x(id, u, n) WHERE f.id = x.id`,
			handIDs, handURL, handName); err != nil {
			return mapErr(err)
		}
	}
	var merge []titleMerge
	for _, f := range films {
		all := append([]mergeFilm{{f.item, f.tmdb}}, copies[f.id]...)
		keep := all[0]
		for _, c := range all[1:] {
			// the title with TMDB's details, else the older one; a title with other sources stays
			if a, b := c.tmdb > 0, keep.tmdb > 0; only[f.item] && (a && !b || a == b && c.item < keep.item) {
				keep = c
			}
		}
		for _, c := range all {
			if c.item != keep.item {
				merge = append(merge, titleMerge{from: c.item, to: keep.item, file: f.id})
			}
		}
	}
	return mergeItems(ctx, tx, merge, out)
}

// mergeFilm is one of several titles of the same film.
type mergeFilm struct {
	item int64
	tmdb int
}

// titleMerge folds a title into another one; file is the source that stays.
type titleMerge struct{ from, to, file int64 }

// sameFilm: one of a title's names is the playlist name's film.
func sameFilm(entry string, names []string) bool {
	id := identityOf(entry, false)
	for _, n := range names {
		if n != "" && compareTitles(identityOf(n, false), id) == sameTitle {
			return true
		}
	}
	return false
}

// sameTMDB: two titles do not contradict each other on TMDB (0 = not matched).
func sameTMDB(a, b int) bool { return a == 0 || b == 0 || a == b }

// keepProgrammes points the programmes of Created channels that show one of
// these files to another source of the same film or episode, before the files
// are deleted (the programme would go with its file).
func keepProgrammes(ctx context.Context, tx pgx.Tx, files []int64) error {
	_, err := tx.Exec(ctx, `UPDATE playout_items p SET file_id = o.id FROM vod_files f JOIN LATERAL (
			SELECT n.id FROM vod_files n WHERE n.item_id = f.item_id AND COALESCE(n.episode_id, 0) = COALESCE(f.episode_id, 0) AND n.id <> ALL($1)
			ORDER BY n.source_missing_at IS NOT NULL, n.id LIMIT 1) o ON true
		WHERE p.file_id = f.id AND f.id = ANY($1)`, files)
	return mapErr(err)
}

// mergeItems folds copies of films into the title that stays: old player ids
// of moved streams and the copy's own (MovieIDBase), an XUI import's
// record, programmes of Created channels, statistics and the lines' watch
// positions go along, and the copy leaves the library. The category is the
// oldest title's that has one: the operator's, not a later import's.
func mergeItems(ctx context.Context, tx pgx.Tx, merge []titleMerge, out *SourceSync) error {
	if len(merge) == 0 {
		return nil
	}
	var from, to, file []int64
	for _, m := range merge {
		from, to, file = append(from, m.from), append(to, m.to), append(file, m.file)
	}
	// what the operator typed for a copy stays with the film (titleedit.go)
	if err := foldItems(ctx, tx, from, to); err != nil {
		return err
	}
	const pairs = ` FROM unnest($1::bigint[], $2::bigint[]) AS x(f, t)`
	const oldest = `(SELECT DISTINCT ON (m.t) m.t, m.f FROM (SELECT x.f, x.t` + pairs + ` UNION SELECT x.t, x.t` + pairs + `) m
			WHERE EXISTS (SELECT 1 FROM vod_item_categories h WHERE h.item_id = m.f) ORDER BY m.t, m.f) o`
	for _, q := range []string{
		`UPDATE stream_moved m SET item_id = x.t` + pairs + ` WHERE m.item_id = x.f`,
		fmt.Sprintf(`INSERT INTO stream_moved (stream_id, item_id) SELECT %d + x.f, x.t`, MovieIDBase) + pairs + `
			ON CONFLICT (stream_id) DO UPDATE SET item_id = EXCLUDED.item_id, moved_at = now()`,
		`INSERT INTO stat_vod (day, item_id, plays, minutes, peak) SELECT m.day, x.t, sum(m.plays), sum(m.minutes), max(m.peak)` + pairs + `
			JOIN stat_vod m ON m.item_id = x.f GROUP BY m.day, x.t
			ON CONFLICT (day, item_id) DO UPDATE SET plays = stat_vod.plays + EXCLUDED.plays, minutes = stat_vod.minutes + EXCLUDED.minutes,
				peak = GREATEST(stat_vod.peak, EXCLUDED.peak)`,
		`UPDATE xui_import_map m SET local_id = x.t` + pairs + ` WHERE m.kind = 'movie' AND m.local_id = x.f`,
		// a copy joined to a film by hand takes the title that stays along, and a work keeps its primary version (titleworks.go)
		`UPDATE vod_items t SET work_id = c.work_id, work_hand = 'joined', work_batch = NULL` + pairs + ` JOIN vod_items c ON c.id = x.f
			WHERE t.id = x.t AND t.work_hand = '' AND c.work_hand = 'joined' AND c.work_id IS NOT NULL`,
		`UPDATE vod_works w SET primary_item_id = x.t` + pairs + ` JOIN vod_items t ON t.id = x.t WHERE w.primary_item_id = x.f AND t.work_id = w.id`,
		`INSERT INTO vod_seasons (item_id, season, name, overview, poster) SELECT x.t, s.season, s.name, s.overview, s.poster` + pairs + `
			JOIN vod_seasons s ON s.item_id = x.f ON CONFLICT DO NOTHING`,
		`UPDATE playout_items p SET item_id = x.t` + pairs + ` WHERE p.item_id = x.f`,
		// the title that stays is in the categories of the oldest copy that has any: those somebody set, not the ones of the last import
		`DELETE FROM vod_item_categories c USING ` + oldest + ` WHERE c.item_id = o.t AND o.f <> o.t`,
		`INSERT INTO vod_item_categories (item_id, category_id, main) SELECT o.t, c.category_id, c.main FROM ` + oldest + ` JOIN vod_item_categories c ON c.item_id = o.f
			ON CONFLICT DO NOTHING`,
		// the apps' key is the player id (xtream: "movie:<id>"); the newest position counts
		fmt.Sprintf(`INSERT INTO line_progress (user_id, key, pos, dur, at) SELECT DISTINCT ON (p.user_id, x.t) p.user_id, 'movie:' || (%d + x.t), p.pos, p.dur, p.at`, MovieIDBase) + pairs + fmt.Sprintf(`
			JOIN line_progress p ON p.key = 'movie:' || (%d + x.f) ORDER BY p.user_id, x.t, p.at DESC
			ON CONFLICT (user_id, key) DO UPDATE SET pos = EXCLUDED.pos, dur = EXCLUDED.dur, at = EXCLUDED.at WHERE line_progress.at < EXCLUDED.at`, MovieIDBase),
		fmt.Sprintf(`DELETE FROM line_progress p USING (SELECT 'movie:' || (%d + x.f) AS key`, MovieIDBase) + pairs + ` WHERE x.t > 0) m WHERE p.key = m.key`,
	} {
		if _, err := tx.Exec(ctx, q, from, to); err != nil {
			return mapErr(err)
		}
	}
	// one source stays, the file that got the new entry: a Created channel shows that one
	if _, err := tx.Exec(ctx, `UPDATE playout_items p SET file_id = x.file FROM unnest($1::bigint[], $2::bigint[], $3::bigint[]) AS x(f, t, file)
		JOIN vod_files k ON k.id = x.file JOIN vod_files f ON f.item_id = x.f OR (f.item_id = x.t AND f.source_url = k.source_url)
		WHERE p.file_id = f.id AND f.id <> x.file`, from, to, file); err != nil {
		return mapErr(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vod_files WHERE id <> ALL($3) AND (item_id = ANY($1) OR
			(item_id = ANY($2) AND source_url IN (SELECT source_url FROM vod_files WHERE id = ANY($3))))`, from, to, file); err != nil {
		return mapErr(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_files f SET item_id = x.t FROM unnest($1::bigint[], $2::bigint[], $3::bigint[]) AS x(f, t, file) WHERE f.id = x.file AND f.item_id = x.f`,
		from, to, file); err != nil {
		return mapErr(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM vod_items WHERE id = ANY($1)`, from); err != nil {
		return mapErr(err)
	}
	out.Merged += len(from)
	return nil
}
