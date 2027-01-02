package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Details edited by hand (migration 0314). A field the operator typed is
// named in own_fields and is his from then on: the metadata fetch, a fixed
// match and the imports write around it (own) and put what they found for it
// into found, which "Use the found value" gives back.

// own is the SQL for a column that stays as it is while its field is the
// operator's own, and is expr otherwise. col: the column, when it is not
// named like the field (genre_ids go with genres).
func own(tbl, field, expr string, col ...string) string {
	c := field
	if len(col) > 0 {
		c = col[0]
	}
	return `CASE WHEN '` + field + `' = ANY(` + tbl + `.own_fields) THEN ` + tbl + `.` + c + ` ELSE ` + expr + ` END`
}

// foundOf is the SQL for found after a fetch: the new values (a JSON object,
// parameter arg) of the fields that are the operator's own.
func foundOf(arg string) string {
	return `found || COALESCE((SELECT jsonb_object_agg(x.key, x.value) FROM jsonb_each(` + arg + `::jsonb) x
		WHERE x.key = ANY(own_fields) OR (x.key = 'genre_ids' AND 'genres' = ANY(own_fields)) OR (x.key = 'age_text' AND 'age' = ANY(own_fields))), '{}')`
}

// ItemFields and EpisodeFields: what can be edited by hand.
var (
	ItemFields    = []string{"title", "year", "release_date", "overview", "genres", "actors", "director", "runtime", "rating", "country", "age", "trailer", "poster", "backdrop"}
	EpisodeFields = []string{"title", "overview", "air_date", "still"}
)

// ItemEdit: a title's fields to set (nil: as it is) and the fields to give
// back to what was found (Release).
type ItemEdit struct {
	Title       *string   `json:"title"`
	Year        *int      `json:"year"`         // 0: none
	ReleaseDate *string   `json:"release_date"` // 2006-01-02, "": none
	Overview    *string   `json:"overview"`
	Genres      *[]string `json:"genres"`
	Actors      *string   `json:"actors"`
	Director    *string   `json:"director"`
	Runtime     *int      `json:"runtime"`
	Rating      *float32  `json:"rating"`
	Country     *string   `json:"country"`
	Age         *string   `json:"age"` // the age it is released from, "0" to "21"; "": not known
	Trailer     *string   `json:"trailer"`
	Poster      *string   `json:"poster"`
	Backdrop    *string   `json:"backdrop"`
	Release     []string  `json:"release"`
}

// EpisodeEdit: the same for an episode.
type EpisodeEdit struct {
	Title    *string  `json:"title"`
	Overview *string  `json:"overview"`
	AirDate  *string  `json:"air_date"`
	Still    *string  `json:"still"`
	Release  []string `json:"release"`
}

// ItemOwn: the fields of a title that are the operator's own, and what was
// found for them (field → value; none: nothing was).
type ItemOwn struct {
	Fields []string       `json:"fields"`
	Found  map[string]any `json:"found"`
}

func (s *Store) ItemOwn(ctx context.Context, id int64) (ItemOwn, error) {
	o := ItemOwn{Found: map[string]any{}}
	var js []byte
	if err := s.pool.QueryRow(ctx, `SELECT own_fields, found FROM vod_items WHERE id = $1`, id).Scan(&o.Fields, &js); err != nil {
		return o, mapErr(err)
	}
	if o.Fields == nil {
		o.Fields = []string{}
	}
	all := map[string]any{}
	_ = json.Unmarshal(js, &all)
	for _, f := range o.Fields {
		if v, ok := all[f]; ok {
			o.Found[f] = v
		}
	}
	return o, nil
}

// ItemLanguage: the language a title's texts are in – the one its details are
// fetched in (PendingMetadata).
func (s *Store) ItemLanguage(ctx context.Context, id int64) string {
	var l string
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(NULLIF((SELECT c.content_language FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id
			WHERE ic.item_id = i.id AND ic.main AND c.content_language <> ''), ''), NULLIF(i.language, ''), l.language)
		FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id WHERE i.id = $1`, id).Scan(&l)
	return l
}

// edits is one row's fields as JSON values: what the row has (cur), and what
// was found for the operator's own ones.
type edits struct {
	cur, found map[string]any
	own        []string
}

// set makes a field the operator's own with the value v. What the field had
// until then was found: it is kept to be given back.
func (e *edits) set(field string, v any) {
	if sameJSON(e.cur[field], v) {
		return // not changed: a found one stays found, the genres keep their ids
	}
	if !slices.Contains(e.own, field) {
		e.own = append(e.own, field)
		e.keep(field)
		if field == "genres" {
			e.keep("genre_ids")
		}
		if field == "age" {
			e.keep("age_text")
		}
	}
	e.cur[field] = v
	if field == "genres" { // other genres: the ids were the old ones'
		e.cur["genre_ids"] = []int{}
	}
	if field == "age" { // an age typed by hand comes from no country's rating
		e.cur["age_text"] = ""
	}
}

// keep puts what a field has into found (nothing: no entry).
func (e *edits) keep(field string) {
	if old := e.cur[field]; !emptyJSON(old) {
		e.found[field] = old
	} else {
		delete(e.found, field)
	}
}

// fold takes over the own fields of a row that is merged into this one,
// where this one has no own value: the value, and as the found one what this
// row had, else what was found for the other.
func (e *edits) fold(o *edits) {
	for _, f := range o.own {
		if slices.Contains(e.own, f) {
			continue
		}
		e.own = append(e.own, f)
		for _, k := range ownKeys(f) {
			if emptyJSON(e.cur[k]) {
				e.cur[k] = o.found[k]
			}
			e.keep(k)
			e.cur[k] = o.cur[k]
		}
	}
}

// ownKeys: the values that go with an own field.
func ownKeys(field string) []string {
	if field == "genres" {
		return []string{"genres", "genre_ids"}
	}
	if field == "age" {
		return []string{"age", "age_text"}
	}
	return []string{field}
}

// release gives a field back: it has what was found again (nothing, when
// nothing was) and the next fetch writes it.
func (e *edits) release(field string) {
	i := slices.Index(e.own, field)
	if i < 0 {
		return
	}
	e.own = slices.Delete(e.own, i, i+1)
	for _, k := range ownKeys(field) {
		e.cur[k] = e.found[k]
		delete(e.found, k)
	}
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y) || emptyJSON(a) && emptyJSON(b)
}

func emptyJSON(v any) bool {
	b, _ := json.Marshal(v)
	switch string(b) {
	case `null`, `""`, `0`, `[]`:
		return true
	}
	return false
}

// date reads a field's day (nil: none).
func (e *edits) date(field string) *time.Time {
	if s, _ := e.cur[field].(string); s != "" {
		if t, err := time.Parse(time.DateOnly, s); err == nil {
			return &t
		}
	}
	return nil
}

func (e *edits) text(field string) string { s, _ := e.cur[field].(string); return s }

func (e *edits) number(field string) float64 {
	switch n := e.cur[field].(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}

func (e *edits) list(field string) []string {
	out := []string{}
	switch l := e.cur[field].(type) {
	case []string:
		out = append(out, l...)
	case []any:
		for _, v := range l {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func (e *edits) ints(field string) []int {
	out := []int{}
	switch l := e.cur[field].(type) {
	case []int:
		out = append(out, l...)
	case []any:
		for _, v := range l {
			if n, ok := v.(float64); ok {
				out = append(out, int(n))
			}
		}
	}
	return out
}

func dayOf(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.DateOnly)
}

// itemEdits reads a title's fields for an edit and locks the row.
func itemEdits(ctx context.Context, tx pgx.Tx, id int64) (*edits, error) {
	var (
		title, overview, actors, director, country, trailer, poster, backdrop string
		age                                                                   *int
		ageText                                                               string
		year                                                                  *int
		released                                                              *time.Time
		genres                                                                []string
		genreIDs                                                              []int
		runtime                                                               int
		rating                                                                float32
		js                                                                    []byte
	)
	e := &edits{found: map[string]any{}}
	if err := tx.QueryRow(ctx, `SELECT title, year, release_date, overview, genres, genre_ids, actors, director, runtime, rating, country, trailer, poster, backdrop, age, age_text, own_fields, found
		FROM vod_items WHERE id = $1 FOR UPDATE`, id).Scan(&title, &year, &released, &overview, &genres, &genreIDs, &actors, &director, &runtime, &rating,
		&country, &trailer, &poster, &backdrop, &age, &ageText, &e.own, &js); err != nil {
		return nil, mapErr(err)
	}
	_ = json.Unmarshal(js, &e.found)
	y := 0
	if year != nil {
		y = *year
	}
	if genres == nil {
		genres = []string{}
	}
	if genreIDs == nil {
		genreIDs = []int{}
	}
	e.cur = map[string]any{"title": title, "year": y, "release_date": dayOf(released), "overview": overview, "genres": genres, "genre_ids": genreIDs, "actors": actors,
		"director": director, "runtime": runtime, "rating": rating, "country": country, "trailer": trailer, "poster": poster, "backdrop": backdrop, "age": "", "age_text": ageText}
	if age != nil { // as a text: 0 is a rating, none is none
		e.cur["age"] = strconv.Itoa(*age)
	}
	return e, nil
}

// saveItem writes a title's fields back.
func (e *edits) saveItem(ctx context.Context, tx pgx.Tx, id int64) error {
	found, err := json.Marshal(e.found)
	if err != nil {
		return err
	}
	if e.own == nil {
		e.own = []string{}
	}
	_, err = tx.Exec(ctx, `UPDATE vod_items SET title = $2, year = NULLIF($3::int, 0), release_date = $4, overview = $5, genres = $6, genre_ids = $7, actors = $8, director = $9,
		runtime = $10, rating = $11, country = $12, trailer = $13, poster = $14, backdrop = $15, own_fields = $16, found = $17::jsonb,
		age = NULLIF($18, '')::smallint, age_text = $19, updated_at = now() WHERE id = $1`,
		id, e.text("title"), int(e.number("year")), e.date("release_date"), e.text("overview"), e.list("genres"), e.ints("genre_ids"), e.text("actors"), e.text("director"),
		int(e.number("runtime")), float32(e.number("rating")), e.text("country"), e.text("trailer"), e.text("poster"), e.text("backdrop"), e.own, string(found), e.text("age"), e.text("age_text"))
	return mapErr(err)
}

// EditItem sets and gives back fields of a title in one step. The row is
// locked meanwhile: a metadata fetch that ends at the same time writes
// either before it (and is edited over) or after it (and keeps the edit).
// The genres' TMDB ids go with them: the operator's own have none (the
// automatic categories give known names theirs again), found ones theirs.
func (s *Store) EditItem(ctx context.Context, id int64, in ItemEdit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	e, err := itemEdits(ctx, tx, id)
	if err != nil {
		return err
	}
	title := e.text("title")
	for _, f := range in.Release {
		e.release(f)
	}
	for _, f := range []struct {
		name string
		v    any
		set  bool
	}{
		{"title", in.Title, in.Title != nil}, {"year", in.Year, in.Year != nil}, {"release_date", in.ReleaseDate, in.ReleaseDate != nil},
		{"overview", in.Overview, in.Overview != nil}, {"genres", in.Genres, in.Genres != nil}, {"actors", in.Actors, in.Actors != nil},
		{"director", in.Director, in.Director != nil}, {"runtime", in.Runtime, in.Runtime != nil}, {"rating", in.Rating, in.Rating != nil},
		{"country", in.Country, in.Country != nil}, {"age", in.Age, in.Age != nil}, {"trailer", in.Trailer, in.Trailer != nil}, {"poster", in.Poster, in.Poster != nil},
		{"backdrop", in.Backdrop, in.Backdrop != nil},
	} {
		if f.set {
			e.set(f.name, plain(f.v))
		}
	}
	if e.text("title") == "" { // a title has a name: giving back one nothing was found for keeps it
		e.cur["title"] = title
	}
	if err := e.saveItem(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// foldItems gives the titles that stay (to) the own fields of the copies
// merged into them (from), where they have none of their own.
func foldItems(ctx context.Context, tx pgx.Tx, from, to []int64) error {
	for i := range from {
		var n int
		if err := tx.QueryRow(ctx, `SELECT cardinality(own_fields) FROM vod_items WHERE id = $1`, from[i]).Scan(&n); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return mapErr(err)
		}
		if n == 0 {
			continue // nothing typed (or gone already)
		}
		a, b := from[i], to[i]
		first, second := min(a, b), max(a, b) // always locked in the same order
		x, err := itemEdits(ctx, tx, first)
		if err != nil {
			return err
		}
		y, err := itemEdits(ctx, tx, second)
		if err != nil {
			return err
		}
		src, dst := x, y
		if first == b {
			src, dst = y, x
		}
		dst.fold(src)
		if err := dst.saveItem(ctx, tx, b); err != nil {
			return err
		}
	}
	return nil
}

// plain is what a pointer of an edit points to.
func plain(v any) any {
	switch p := v.(type) {
	case *string:
		return *p
	case *int:
		return *p
	case *float32:
		return *p
	case *[]string:
		if *p == nil {
			return []string{}
		}
		return *p
	}
	return v
}

// EditEpisode sets and gives back fields of an episode of the title itemID.
func (s *Store) EditEpisode(ctx context.Context, itemID, episodeID int64, in EpisodeEdit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var title, overview, still string
	var air *time.Time
	var js []byte
	e := edits{found: map[string]any{}}
	if err := tx.QueryRow(ctx, `SELECT title, overview, air_date, still, own_fields, found FROM vod_episodes WHERE id = $1 AND item_id = $2 FOR UPDATE`,
		episodeID, itemID).Scan(&title, &overview, &air, &still, &e.own, &js); err != nil {
		return mapErr(err)
	}
	_ = json.Unmarshal(js, &e.found)
	e.cur = map[string]any{"title": title, "overview": overview, "air_date": dayOf(air), "still": still}
	for _, f := range in.Release {
		e.release(f)
	}
	for name, v := range map[string]*string{"title": in.Title, "overview": in.Overview, "air_date": in.AirDate, "still": in.Still} {
		if v != nil {
			e.set(name, *v)
		}
	}
	found, err := json.Marshal(e.found)
	if err != nil {
		return err
	}
	if e.own == nil {
		e.own = []string{}
	}
	if _, err := tx.Exec(ctx, `UPDATE vod_episodes SET title = $2, overview = $3, air_date = $4, still = $5, own_fields = $6, found = $7::jsonb WHERE id = $1`,
		episodeID, e.text("title"), e.text("overview"), e.date("air_date"), e.text("still"), e.own, string(found)); err != nil {
		return mapErr(err)
	}
	return tx.Commit(ctx)
}

// ---- seasons ---------------------------------------------------------------------------------

// Season: a season's own name, text and picture (” = none: "Season <n>",
// the series' poster).
type Season struct {
	Season   int    `json:"season"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Poster   string `json:"poster"`
}

// ItemSeasonDetails: the seasons of a series that have something of their own, by number.
func (s *Store) ItemSeasonDetails(ctx context.Context, itemID int64) (map[int]Season, error) {
	rows, err := s.pool.Query(ctx, `SELECT season, name, overview, poster FROM vod_seasons WHERE item_id = $1`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]Season{}
	for rows.Next() {
		var x Season
		if err := rows.Scan(&x.Season, &x.Name, &x.Overview, &x.Poster); err != nil {
			return nil, err
		}
		out[x.Season] = x
	}
	return out, rows.Err()
}

// SetSeason stores a season's details; one with nothing of its own has no row.
func (s *Store) SetSeason(ctx context.Context, itemID int64, x Season) error {
	if x.Name == "" && x.Overview == "" && x.Poster == "" {
		_, err := s.pool.Exec(ctx, `DELETE FROM vod_seasons WHERE item_id = $1 AND season = $2`, itemID, x.Season)
		return err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO vod_seasons (item_id, season, name, overview, poster)
		SELECT $1, $2, $3, $4, $5 WHERE EXISTS (SELECT 1 FROM vod_episodes WHERE item_id = $1 AND season = $2)
		ON CONFLICT (item_id, season) DO UPDATE SET name = EXCLUDED.name, overview = EXCLUDED.overview, poster = EXCLUDED.poster`,
		itemID, x.Season, x.Name, x.Overview, x.Poster)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- matching rules ------------------------------------------------------------------------

// MatchRule: a new title called Title is looked up as SearchTitle, or is the
// TMDB title TMDB.
type MatchRule struct {
	ID          int    `json:"id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	SearchTitle string `json:"search_title"`
	TMDB        int    `json:"tmdb_id"`
}

func (s *Store) MatchRules(ctx context.Context) ([]MatchRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, title, search_title, tmdb_id FROM vod_match_rules ORDER BY kind, lower(title), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MatchRule{}
	for rows.Next() {
		var m MatchRule
		if err := rows.Scan(&m.ID, &m.Kind, &m.Title, &m.SearchTitle, &m.TMDB); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ruleKey is a title as a rule knows it: what the import reads from a file
// or playlist name ("DE | Quiet.Valley.2018.1080p.mkv" → quiet valley, 2018;
// a series without its episode), without case, accents and punctuation.
func ruleKey(kind, name string) (string, int) {
	t, year := entryTitle(strings.TrimSpace(name), kind == "series")
	return TitleKey(t), year
}

// SaveMatchRule adds a rule; one title has one rule per kind (ErrConflict).
// A name no title can be read from cannot be matched (ErrInvalid).
func (s *Store) SaveMatchRule(ctx context.Context, m MatchRule) (MatchRule, error) {
	key, year := ruleKey(m.Kind, m.Title)
	if key == "" {
		return m, ErrInvalid
	}
	err := s.pool.QueryRow(ctx, `INSERT INTO vod_match_rules (kind, title, title_key, year, search_title, tmdb_id) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		m.Kind, m.Title, key, year, m.SearchTitle, m.TMDB).Scan(&m.ID)
	return m, mapErr(err)
}

func (s *Store) DeleteMatchRule(ctx context.Context, id int) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM vod_match_rules WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MatchRuleFor: the rule for a new title of a kind (nil: none). A rule with
// a year is for the title of that year, or one whose year is not known; one
// for the year comes before one for any.
func (s *Store) MatchRuleFor(ctx context.Context, kind, title string, year int) *MatchRule {
	key, _ := ruleKey(kind, title)
	var m MatchRule
	err := s.pool.QueryRow(ctx, `SELECT id, kind, title, search_title, tmdb_id FROM vod_match_rules
		WHERE kind = $1 AND title_key = ANY($2) AND (year = 0 OR $3 = 0 OR year = $3) ORDER BY year DESC, id LIMIT 1`,
		kind, []string{key, TitleKey(title)}, year).Scan(&m.ID, &m.Kind, &m.Title, &m.SearchTitle, &m.TMDB)
	if err != nil {
		return nil
	}
	return &m
}
