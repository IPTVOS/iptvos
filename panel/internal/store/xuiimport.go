package store

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

// XUI importer (beta): writes the catalog of an XUI.one panel (categories,
// providers, EPG sources, live channels, bouquets) in one transaction. The
// mapping from XUI to IPTV OS is internal/xuiimport's; this only writes.
//
// Every record is remembered in xui_import_map under its XUI id: a second run
// skips what is there already. A channel keeps its XUI id when that id is free
// here, so lists saved on devices (/live/<user>/<pass>/<id>.ts) keep working.

// The remote libraries an import fills (xui_import_map kind library).
const (
	XUILibraryMovies = 1
	XUILibrarySeries = 2
)

// How channels get their ids (XUICatalog.IDs).
const (
	XUIIDsKeepFree = "keep_free" // the XUI id where it is free here, else a new one
	XUIIDsKeepAll  = "keep_all"  // every XUI id, or nothing is imported (XUIIDsTaken)
	XUIIDsNew      = "new"       // new ids for all
)

// XUIIDsTaken: with XUIIDsKeepAll, N channels' XUI ids are used here already.
type XUIIDsTaken struct{ N int }

func (e *XUIIDsTaken) Error() string {
	return strconv.Itoa(e.N) + " channels cannot keep their XUI id: it is used by another channel here"
}

type XUICategory struct {
	XUIID int
	Name  string
	Type  string // live | vod | series
	Order int
	Adult bool
}

type XUIProvider struct {
	XUIID   int
	Name    string
	URLEnc  string // sealed playlist URL
	Host    string // scheme://host[:port], shown in the panel
	Enabled bool
	Notes   string
}

type XUIEPGSource struct {
	XUIID  int
	Name   string
	URL    string
	Offset int // minutes
}

type XUIChannel struct {
	XUIID       int64
	Name        string
	Sources     []string // the first is the main source
	ProviderIDs []int    // XUI provider of each source (0 = none)
	Categories  []int    // XUI category ids, the first is the main one
	Order       int
	Logo        string
	EPGID       string
	EPGOffset   int
	ArchiveDays int
	UserAgent   string
	Referer     string
	Headers     map[string]string // more request headers (streams.source_headers), checked by CleanSourceHeaders
	Restart     RestartSchedule   // XUI's auto-restart (Mode "": none)
	Notes       string
	// Tree: the channel's XUI server tree (nil: no servers). Its servers
	// mapped to stream servers become the channel's 2.0 server list
	// (engine_channels, engine_channel_servers).
	Tree *XUIServerTree
	// TimeshiftServer: the stream server of XUI's catch-up server (0: none).
	TimeshiftServer int
	// Options: the channel's settings of plan §8 from XUI (llod,
	// fps_restart / fps_threshold, custom_sid; #102); nil: the defaults.
	Options *ChannelOptions
}

// XUIServerTree is the server tree of one XUI stream: the servers in
// priority order (the ones pulling from the source first, the main server
// first), each with the server it pulls from and what it is mapped to here.
type XUIServerTree struct {
	XUIID      int64           `json:"xui_id"`
	SourceMode string          `json:"source_mode"` // single: one server pulls from the source; multi: several do
	Servers    []XUITreeServer `json:"servers"`
}

// XUITreeServer is one server of an XUIServerTree.
type XUITreeServer struct {
	XUIServer int    `json:"xui_server"`
	Name      string `json:"name"`
	Engine    int    `json:"engine_server,omitempty"`     // the stream server it is mapped to (0: none)
	Parent    int    `json:"parent_xui_server,omitempty"` // the XUI server it pulls from (0: the source)
	Level     int    `json:"level"`                       // 1: pulls from the source; 0: its parent is not in the tree (or a loop)
}

type XUIBouquet struct {
	XUIID    int
	Name     string
	Order    int
	Channels []int64 // XUI stream ids
	Movies   []int64 // XUI stream ids: their categories join the bouquet
	Series   []int64 // XUI series ids: their categories join the bouquet
}

// XUITitle is a movie or a series of the XUI panel, for a remote library.
type XUITitle struct {
	XUIID      int64 // a movie's stream id, a series' id
	Categories []int // XUI category ids; the first becomes the title's category here
	Title      RemoteTitle
	// EpisodeIDs: the XUI stream id of each of Title.Episodes.
	EpisodeIDs []int64
}

type XUICatalog struct {
	Source   string
	FileName string
	AdminID  int64
	Sections []string
	DryRun   bool   // write everything, then roll back: the result says what an import would do
	IDs      string // XUIIDsKeepFree ("" too), XUIIDsKeepAll or XUIIDsNew
	// MaxChannelID is the highest XUI id of all live channels of the backup,
	// also those a filtered run leaves for later: new ids go past it, so they
	// never take an id a later run keeps.
	MaxChannelID int64
	Categories   []XUICategory
	Providers    []XUIProvider
	EPGSources   []XUIEPGSource
	Channels     []XUIChannel
	Movies       []XUITitle
	Series       []XUITitle
	// VODMode is how the remote libraries play (direct or relay); new libraries only.
	VODMode  string
	Bouquets []XUIBouquet
	Packages []XUIPackage
	// Lines are created as the admin form creates them: with the panel's
	// default adult mode and language; HashPassword hashes the password of
	// each line created (not in a dry run).
	LineAdultMode string
	LineLang      string
	HashPassword  func(string) (string, error) `json:"-"`
	// OpenPassword opens a sealed line password (XUILine.PasswordEnc, a
	// line's password_enc): a later run compares passwords with it.
	OpenPassword func(string) (string, error) `json:"-"`
	// Resellers come before the lines, which go to them, and their groups
	// before them. PanelURL is the panel's public address: no reseller takes
	// its domain.
	ResellerGroups []XUIResellerGroup
	Resellers      []XUIReseller
	PanelURL       string
	Lines          []XUILine
	// LineIDs: every line of the backup, also those that do not move (a line
	// an earlier run imported is gone only when XUI no longer has it).
	LineIDs []int64
	// Skipped: records the mapping leaves out, for the report.
	Skipped []XUIReportItem
	// Unmapped: values of records that move but have no counterpart here
	// (Minute Delay, LLOD, a proxy …), one item each, for the report. Live
	// items are reported only for the channels this run creates.
	Unmapped []XUIReportItem
}

// XUICatalogResult counts what was done, per section key.
type XUICatalogResult struct {
	ImportID int                       `json:"import_id,omitempty"`
	DryRun   bool                      `json:"dry_run"`
	Counts   map[string]map[string]int `json:"counts"`
	// Items name the records behind the counts worth a look (skipped, renamed,
	// updated, new ids …), at most xuiMaxItems; ItemsCut when there were more.
	Items    []XUIReportItem `json:"items"`
	ItemsCut bool            `json:"items_cut,omitempty"`
	// For the steps after an import: the new EPG sources to fetch.
	EPGSources []int `json:"-"`
	// NewTitles: movies or series were written (their metadata is fetched next).
	NewTitles bool `json:"-"`
}

// XUIReportItem is one record of the report: what happened to it.
type XUIReportItem struct {
	Section string `json:"section"`
	What    string `json:"what"` // a count key (username_taken, updated …)
	XUIID   int64  `json:"xui_id"`
	Name    string `json:"name"`
	Detail  string `json:"detail,omitempty"`
}

// xuiMaxItems bounds the report's items (a 50 000-line panel stays a few MB).
const xuiMaxItems = 100_000

func (r *XUICatalogResult) item(section, what string, xid int64, name, detail string) {
	if len(r.Items) >= xuiMaxItems {
		r.ItemsCut = true
		return
	}
	r.Items = append(r.Items, XUIReportItem{Section: section, What: what, XUIID: xid, Name: name, Detail: detail})
}

func (r *XUICatalogResult) add(section, what string, n int) {
	if n == 0 {
		return
	}
	if r.Counts[section] == nil {
		r.Counts[section] = map[string]int{}
	}
	r.Counts[section][what] += n
}

// ImportXUICatalog writes c.
func (s *Store) ImportXUICatalog(ctx context.Context, c XUICatalog) (*XUICatalogResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	res := &XUICatalogResult{DryRun: c.DryRun, Counts: map[string]map[string]int{}, Items: []XUIReportItem{}}
	w := &xuiWriter{tx: tx, c: &c, res: res, mapped: map[string]map[int64]int64{}, titleCat: map[string]map[int64]int64{}, state: map[string]map[int64][]byte{}, fresh: map[int64]bool{}}
	if err := w.run(ctx); err != nil {
		return nil, err
	}
	if c.DryRun {
		return res, nil // rolled back by the deferred Rollback
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapErr(err)
	}
	s.lists.invalidate()
	return res, nil
}

type xuiWriter struct {
	tx     pgx.Tx
	c      *XUICatalog
	res    *XUICatalogResult
	id     int                        // xui_imports row (0 in a dry run)
	mapped map[string]map[int64]int64 // kind → XUI id → local id, of rows that still exist
	fresh  map[int64]bool             // XUI ids of the channels this run mapped
	// titleCat: kind (movie, series) → XUI id → the local category of the title
	titleCat map[string]map[int64]int64
	grants   []Booking        // resellers' credits, booked last
	toggles  []resellerToggle // resellers XUI enabled or disabled, written last
	// state: kind (line, reseller, bouquet) → XUI id → the XUI values the last run saw
	// (xui_import_map.state): a later run changes only what XUI changed since.
	state map[string]map[int64][]byte
}

func (w *xuiWriter) run(ctx context.Context) error {
	// one XUI import at a time: a second one waits, then sees what the first wrote
	if _, err := w.tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('iptvos.xui-import'))`); err != nil {
		return err
	}
	if !w.c.DryRun {
		if err := w.tx.QueryRow(ctx, `
			INSERT INTO xui_imports (source, file_name, sections, created_by)
			VALUES ($1, $2, COALESCE($3::text[], '{}'), NULLIF($4, 0)) RETURNING id`,
			w.c.Source, w.c.FileName, w.c.Sections, w.c.AdminID).Scan(&w.id); err != nil {
			return mapErr(err)
		}
		w.res.ImportID = w.id
	}
	if err := w.loadMap(ctx); err != nil {
		return err
	}
	for _, it := range w.c.Skipped {
		w.res.item(it.Section, it.What, it.XUIID, it.Name, it.Detail)
	}
	for _, it := range w.c.Unmapped {
		if it.Section == "live" { // with the channel, when it is created (w.channels)
			continue
		}
		w.res.add(it.Section, "not_carried", 1)
		w.res.item(it.Section, it.What, it.XUIID, it.Name, it.Detail)
	}
	for _, step := range []func(context.Context) error{w.categories, w.providers, w.epg, w.channels, w.movies, w.series, w.bouquets, w.packages, w.resellers, w.lines, w.linesGone, w.credits} {
		if err := step(ctx); err != nil {
			return err
		}
	}
	if w.id > 0 {
		report, _ := json.Marshal(xuiReport{Counts: w.res.Counts, Items: w.res.Items, ItemsCut: w.res.ItemsCut})
		if _, err := w.tx.Exec(ctx, `UPDATE xui_imports SET report = $2 WHERE id = $1`, w.id, report); err != nil {
			return err
		}
	}
	return nil
}

// loadMap reads what earlier runs imported from this source and still exists.
func (w *xuiWriter) loadMap(ctx context.Context) error {
	rows, err := w.tx.Query(ctx, `
		SELECT m.kind, m.xui_id, m.local_id, CASE WHEN m.kind IN ('line', 'reseller', 'bouquet') THEN m.state END FROM xui_import_map m
		 WHERE m.source = $1 AND CASE m.kind
			WHEN 'category' THEN EXISTS (SELECT 1 FROM categories WHERE id = m.local_id)
			WHEN 'provider' THEN EXISTS (SELECT 1 FROM providers WHERE id = m.local_id)
			WHEN 'epg'      THEN EXISTS (SELECT 1 FROM epg_sources WHERE id = m.local_id)
			WHEN 'stream'   THEN EXISTS (SELECT 1 FROM streams WHERE id = m.local_id)
			WHEN 'bouquet'  THEN EXISTS (SELECT 1 FROM bouquets WHERE id = m.local_id)
			WHEN 'library'  THEN EXISTS (SELECT 1 FROM vod_libraries WHERE id = m.local_id AND source = 'remote')
			WHEN 'movie'    THEN EXISTS (SELECT 1 FROM vod_items WHERE id = m.local_id)
			WHEN 'series'   THEN EXISTS (SELECT 1 FROM vod_items WHERE id = m.local_id)
			WHEN 'episode'  THEN EXISTS (SELECT 1 FROM vod_episodes WHERE id = m.local_id)
			WHEN 'package'  THEN EXISTS (SELECT 1 FROM packages WHERE id = m.local_id)
			WHEN 'package_trial' THEN EXISTS (SELECT 1 FROM packages WHERE id = m.local_id)
			WHEN 'line'     THEN EXISTS (SELECT 1 FROM users WHERE id = m.local_id)
			WHEN 'reseller' THEN EXISTS (SELECT 1 FROM admins WHERE id = m.local_id)
			WHEN 'reseller_group' THEN EXISTS (SELECT 1 FROM reseller_groups WHERE id = m.local_id)
			ELSE true END`, w.c.Source)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var xid, lid int64
		var state []byte
		if err := rows.Scan(&kind, &xid, &lid, &state); err != nil {
			return err
		}
		w.remember(kind, xid, lid)
		if state != nil {
			if w.state[kind] == nil {
				w.state[kind] = map[int64][]byte{}
			}
			w.state[kind][xid] = state
		}
	}
	return rows.Err()
}

func (w *xuiWriter) remember(kind string, xid, lid int64) {
	if w.mapped[kind] == nil {
		w.mapped[kind] = map[int64]int64{}
	}
	w.mapped[kind][xid] = lid
}

func (w *xuiWriter) local(kind string, xid int64) (int64, bool) {
	id, ok := w.mapped[kind][xid]
	return id, ok
}

// keep records new rows in xui_import_map (replacing a row whose target is gone).
func (w *xuiWriter) keep(ctx context.Context, kind string, xids, lids []int64) error {
	for i := range xids {
		w.remember(kind, xids[i], lids[i])
		if kind == XUIKindStream {
			w.fresh[xids[i]] = true
		}
	}
	if len(xids) == 0 {
		return nil
	}
	_, err := w.tx.Exec(ctx, `
		INSERT INTO xui_import_map (source, kind, xui_id, local_id, import_id)
		SELECT $1, $2, x, l, NULLIF($5, 0) FROM unnest($3::bigint[], $4::bigint[]) AS u(x, l)
		ON CONFLICT (source, kind, xui_id) DO UPDATE SET local_id = EXCLUDED.local_id, import_id = EXCLUDED.import_id`,
		w.c.Source, kind, xids, lids, w.id)
	return err
}

func (w *xuiWriter) categories(ctx context.Context) error {
	const sec = "categories"
	existing := map[CategoryRef]int64{}
	rows, err := w.tx.Query(ctx, `SELECT id, name, category_type FROM categories`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var ref CategoryRef
		if err := rows.Scan(&id, &ref.Name, &ref.Type); err != nil {
			rows.Close()
			return err
		}
		existing[CategoryRef{Name: strings.ToLower(ref.Name), Type: ref.Type}] = id
	}
	rows.Close()
	cats := append([]XUICategory(nil), w.c.Categories...)
	sort.SliceStable(cats, func(i, j int) bool { return cats[i].Order < cats[j].Order })
	var xids, lids []int64
	for _, c := range cats {
		if _, ok := w.local(XUIKindCategory, int64(c.XUIID)); ok {
			w.res.add(sec, "already", 1)
			continue
		}
		key := CategoryRef{Name: strings.ToLower(c.Name), Type: c.Type}
		if id, ok := existing[key]; ok {
			xids, lids = append(xids, int64(c.XUIID)), append(lids, id)
			w.res.add(sec, "merged", 1)
			continue
		}
		var id int64
		if err := w.tx.QueryRow(ctx, `
			INSERT INTO categories (name, category_type, sort_order, is_adult, content_language)
			VALUES ($1, $2, (SELECT COALESCE(max(sort_order), 0) + 1 FROM categories WHERE category_type = $2), $3, $4)
			RETURNING id`, c.Name, c.Type, c.Adult, nameLanguage(c.Name, c.Type)).Scan(&id); err != nil {
			return mapErr(err)
		}
		existing[key] = id
		xids, lids = append(xids, int64(c.XUIID)), append(lids, id)
		w.res.add(sec, "created", 1)
	}
	return w.keep(ctx, XUIKindCategory, xids, lids)
}

// freeName returns name, or name with " (XUI)" / " (XUI n)" when taken.
func freeName(taken map[string]bool, name string) (string, bool) {
	if !taken[strings.ToLower(name)] {
		taken[strings.ToLower(name)] = true
		return name, false
	}
	for n := 1; ; n++ {
		cand := name + " (XUI)"
		if n > 1 {
			cand = name + " (XUI " + strconv.Itoa(n) + ")"
		}
		if !taken[strings.ToLower(cand)] {
			taken[strings.ToLower(cand)] = true
			return cand, true
		}
	}
}

func (w *xuiWriter) names(ctx context.Context, q string) (map[string]bool, error) {
	rows, err := w.tx.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	taken := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		taken[strings.ToLower(n)] = true
	}
	return taken, rows.Err()
}

func (w *xuiWriter) providers(ctx context.Context) error {
	const sec = "providers"
	taken, err := w.names(ctx, `SELECT name FROM providers`)
	if err != nil {
		return err
	}
	var xids, lids []int64
	for _, p := range w.c.Providers {
		if _, ok := w.local(XUIKindProvider, int64(p.XUIID)); ok {
			w.res.add(sec, "already", 1)
			continue
		}
		name, renamed := freeName(taken, p.Name)
		if renamed {
			w.res.add(sec, "renamed", 1)
			w.res.item(sec, "renamed", int64(p.XUIID), p.Name, name)
		}
		// the limit of an XUI provider is not in the backup: unlimited, the operator sets it
		var id int64
		if err := w.tx.QueryRow(ctx, `
			INSERT INTO providers (name, url_enc, host, max_connections, enforce_limit, enabled, notes)
			VALUES ($1, $2, $3, 0, false, $4, $5) RETURNING id`,
			name, p.URLEnc, p.Host, p.Enabled, p.Notes).Scan(&id); err != nil {
			return mapErr(err)
		}
		xids, lids = append(xids, int64(p.XUIID)), append(lids, id)
		w.res.add(sec, "created", 1)
	}
	return w.keep(ctx, XUIKindProvider, xids, lids)
}

func (w *xuiWriter) epg(ctx context.Context) error {
	const sec = "epg"
	taken, err := w.names(ctx, `SELECT name FROM epg_sources`)
	if err != nil {
		return err
	}
	byURL := map[string]int64{}
	rows, err := w.tx.Query(ctx, `SELECT id, url FROM epg_sources`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var u string
		if err := rows.Scan(&id, &u); err != nil {
			rows.Close()
			return err
		}
		byURL[u] = id
	}
	rows.Close()
	var xids, lids []int64
	for _, e := range w.c.EPGSources {
		if _, ok := w.local(XUIKindEPG, int64(e.XUIID)); ok {
			w.res.add(sec, "already", 1)
			continue
		}
		if id, ok := byURL[e.URL]; ok {
			xids, lids = append(xids, int64(e.XUIID)), append(lids, id)
			w.res.add(sec, "merged", 1)
			continue
		}
		name, renamed := freeName(taken, e.Name)
		if renamed {
			w.res.add(sec, "renamed", 1)
			w.res.item(sec, "renamed", int64(e.XUIID), e.Name, name)
		}
		var id int64
		if err := w.tx.QueryRow(ctx, `
			INSERT INTO epg_sources (name, url, time_offset) VALUES ($1, $2, $3) RETURNING id`,
			name, e.URL, max(-1440, min(1440, e.Offset))).Scan(&id); err != nil {
			return mapErr(err)
		}
		byURL[e.URL] = id
		xids, lids = append(xids, int64(e.XUIID)), append(lids, id)
		w.res.EPGSources = append(w.res.EPGSources, int(id))
		w.res.add(sec, "created", 1)
	}
	return w.keep(ctx, XUIKindEPG, xids, lids)
}

func (w *xuiWriter) channels(ctx context.Context) error {
	const sec = "live"
	slugs := newSlugSet()
	used := map[int64]bool{}
	byURL := map[string]int64{}
	rows, err := w.tx.Query(ctx, `SELECT id, stream_slug, source_url FROM streams`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var slug, u string
		if err := rows.Scan(&id, &slug, &u); err != nil {
			rows.Close()
			return err
		}
		used[id], slugs.taken[slug] = true, true
		if _, ok := byURL[u]; !ok {
			byURL[u] = id
		}
	}
	rows.Close()

	var todo []XUIChannel
	maxKept := int64(0)
	if w.c.IDs != XUIIDsNew {
		maxKept = w.c.MaxChannelID
	}
	var exX, exL []int64 // channels that are here already (same source): mapped, not created
	mismatched := 0      // of them, at another id than their XUI id
	for _, ch := range w.c.Channels {
		if _, ok := w.local(XUIKindStream, ch.XUIID); ok {
			w.res.add(sec, "already", 1)
			continue
		}
		if id, ok := byURL[ch.Sources[0]]; ok {
			exX, exL = append(exX, ch.XUIID), append(exL, id)
			w.res.add(sec, "existing", 1)
			if id != ch.XUIID {
				mismatched++
			}
			continue
		}
		todo = append(todo, ch)
		if w.c.IDs != XUIIDsNew && !used[ch.XUIID] && ch.XUIID > maxKept {
			maxKept = ch.XUIID
		}
	}
	if err := w.keep(ctx, XUIKindStream, exX, exL); err != nil {
		return err
	}
	if w.c.IDs == XUIIDsKeepAll {
		taken := mismatched // here already at another id: device lists would not find them either
		for _, ch := range todo {
			if used[ch.XUIID] {
				taken++
			}
		}
		if taken > 0 {
			return &XUIIDsTaken{N: taken}
		}
	}
	if len(todo) == 0 {
		return nil
	}
	// a category takes its channels in the order they come (trigger stream_categories_position)
	sort.SliceStable(todo, func(i, j int) bool { return todo[i].Order < todo[j].Order })
	// The sequence goes past every XUI id first: a channel that gets a new id
	// must not take the id another channel of this import keeps.
	if _, err := w.tx.Exec(ctx, `
		SELECT setval(pg_get_serial_sequence('streams', 'id'), GREATEST(
			COALESCE(pg_sequence_last_value(pg_get_serial_sequence('streams', 'id')::regclass), 1),
			COALESCE((SELECT max(id) FROM streams), 1), $1::bigint))`, maxKept); err != nil {
		return err
	}

	var (
		ids                                                     []int64
		names, slugCol, srcs, logos, epgs, uas, refs, notes, dl []string
		hdrs, restarts, eopts                                   []string
		sorts, cats, archDays, shifts                           []int32
	)
	bySlug := map[string]int{} // slug → index in todo
	asked := map[int64]bool{}  // channels created at their XUI id
	for i, ch := range todo {
		id := int64(0)
		if w.c.IDs != XUIIDsNew && !used[ch.XUIID] {
			id = ch.XUIID
			used[id] = true
			asked[id] = true
		}
		slug := slugs.take(ch.Name)
		bySlug[slug] = i
		cat := int32(0)
		if len(ch.Categories) > 0 {
			if lid, ok := w.local(XUIKindCategory, int64(ch.Categories[0])); ok {
				cat = int32(lid)
			}
		}
		ids = append(ids, id)
		names = append(names, ch.Name)
		slugCol = append(slugCol, slug)
		srcs = append(srcs, ch.Sources[0])
		logos = append(logos, ch.Logo)
		epgs = append(epgs, ch.EPGID)
		uas = append(uas, ch.UserAgent)
		refs = append(refs, ch.Referer)
		notes = append(notes, ch.Notes)
		dl = append(dl, `{}`)
		h, _ := json.Marshal(ch.Headers)
		if len(ch.Headers) == 0 {
			h = []byte(`{}`)
		}
		hdrs = append(hdrs, string(h))
		rs := []byte(`{}`)
		if ch.Restart.Mode != "" {
			rs, _ = json.Marshal(ch.Restart)
		}
		restarts = append(restarts, string(rs))
		eo := []byte(`{}`)
		if ch.Options != nil {
			eo, _ = json.Marshal(ch.Options)
		}
		eopts = append(eopts, string(eo))
		sorts = append(sorts, int32(ch.Order))
		cats = append(cats, cat)
		archDays = append(archDays, int32(max(0, min(30, ch.ArchiveDays))))
		shifts = append(shifts, int32(max(-1440, min(1440, ch.EPGOffset))))
	}
	provOf := func(ch XUIChannel, i int) *int64 {
		if i < len(ch.ProviderIDs) && ch.ProviderIDs[i] > 0 {
			if lid, ok := w.local(XUIKindProvider, int64(ch.ProviderIDs[i])); ok {
				return &lid
			}
		}
		return nil
	}
	var provs []*int64
	for _, ch := range todo {
		provs = append(provs, provOf(ch, 0))
	}
	rows, err = w.tx.Query(ctx, `
		INSERT INTO streams (id, name, stream_slug, source_url, stream_type, logo_url, epg_channel_id, sort_order, category_id,
		                     provider_id, archive_days, delivery, source_user_agent, source_referer, epg_offset, notes,
		                     source_headers, restart_schedule, engine_options)
		SELECT CASE WHEN x.id > 0 THEN x.id ELSE nextval(pg_get_serial_sequence('streams', 'id')) END,
		       n, sl, u, 'live', l, e, so, NULLIF(c, 0), p, ad, dl::jsonb, ua, rf, sh, nt, hd::jsonb, rs::jsonb, eo::jsonb
		  FROM unnest($1::bigint[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::int[], $8::int[],
		              $9::bigint[], $10::int[], $11::text[], $12::text[], $13::text[], $14::int[], $15::text[],
		              $16::text[], $17::text[], $18::text[])
		       AS x(id, n, sl, u, l, e, so, c, p, ad, dl, ua, rf, sh, nt, hd, rs, eo)
		RETURNING id, stream_slug`,
		ids, names, slugCol, srcs, logos, epgs, sorts, cats, provs, archDays, dl, uas, refs, shifts, notes, hdrs, restarts, eopts)
	if err != nil {
		return mapErr(err)
	}
	unmapped := map[int64][]XUIReportItem{} // live items of each channel
	for _, it := range w.c.Unmapped {
		if it.Section == sec {
			unmapped[it.XUIID] = append(unmapped[it.XUIID], it)
		}
	}
	var trees []createdTree
	var xids, lids []int64
	var scStream, srcStream []int64
	var scCat, srcOrder []int32
	var srcURL []string
	var srcProv []*int64
	for rows.Next() {
		var id int64
		var slug string
		if err := rows.Scan(&id, &slug); err != nil {
			rows.Close()
			return err
		}
		i := bySlug[slug]
		ch := todo[i]
		xids, lids = append(xids, ch.XUIID), append(lids, id)
		if ch.Restart.Mode != "" {
			w.res.add(sec, "restart_scheduled", 1)
		}
		if len(ch.Headers) > 0 {
			w.res.add(sec, "headers", 1)
		}
		if ch.Options != nil {
			o := *ch.Options
			if o.KeepRunning {
				w.res.add(sec, "run_live", 1)
			}
			if o.KeepRunning = false; !o.Equal(DefaultChannelOptions()) {
				w.res.add(sec, "channel_settings", 1)
			}
		}
		for _, it := range unmapped[ch.XUIID] {
			w.res.add(sec, "not_carried", 1)
			w.res.item(sec, it.What, it.XUIID, it.Name, it.Detail)
		}
		if ch.Tree != nil {
			trees = append(trees, createdTree{id: id, ch: ch})
		}
		if id == ch.XUIID && asked[id] {
			w.res.add(sec, "kept_id", 1)
		} else {
			w.res.add(sec, "new_id", 1)
			w.res.item(sec, "new_id", ch.XUIID, ch.Name, strconv.FormatInt(id, 10))
		}
		seen := map[int64]bool{}
		for _, c := range ch.Categories {
			if lid, ok := w.local(XUIKindCategory, int64(c)); ok && !seen[lid] {
				seen[lid] = true
				scStream, scCat = append(scStream, id), append(scCat, int32(lid))
			}
		}
		for k := 1; k < len(ch.Sources); k++ {
			srcStream, srcOrder, srcURL = append(srcStream, id), append(srcOrder, int32(k)), append(srcURL, ch.Sources[k])
			srcProv = append(srcProv, provOf(ch, k))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapErr(err)
	}
	w.res.add(sec, "created", len(lids))
	w.res.add(sec, "backup_sources", len(srcURL))
	if len(scStream) > 0 {
		if _, err := w.tx.Exec(ctx, `
			INSERT INTO stream_categories (stream_id, category_id)
			SELECT * FROM unnest($1::bigint[], $2::int[]) ON CONFLICT DO NOTHING`, scStream, scCat); err != nil {
			return err
		}
	}
	if len(srcStream) > 0 {
		if _, err := w.tx.Exec(ctx, `
			INSERT INTO stream_sources (stream_id, sort_order, source_url, provider_id)
			SELECT * FROM unnest($1::bigint[], $2::int[], $3::text[], $4::bigint[])`, srcStream, srcOrder, srcURL, srcProv); err != nil {
			return mapErr(err)
		}
	}
	if err := w.serverLists(ctx, trees); err != nil {
		return err
	}
	return w.keep(ctx, XUIKindStream, xids, lids)
}

func (w *xuiWriter) bouquets(ctx context.Context) error {
	const sec = "bouquets"
	byName := map[string]int64{}
	rows, err := w.tx.Query(ctx, `SELECT id, name FROM bouquets`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var n string
		if err := rows.Scan(&id, &n); err != nil {
			rows.Close()
			return err
		}
		byName[strings.ToLower(n)] = id
	}
	rows.Close()
	bqs := append([]XUIBouquet(nil), w.c.Bouquets...)
	sort.SliceStable(bqs, func(i, j int) bool { return bqs[i].Order < bqs[j].Order })
	var xids, lids, seen []int64
	var states []string
	for _, b := range bqs {
		id, already := w.local(XUIKindBouquet, int64(b.XUIID))
		switch {
		case already:
			w.res.add(sec, "already", 1)
		case byName[strings.ToLower(b.Name)] > 0:
			id = byName[strings.ToLower(b.Name)]
			w.res.add(sec, "merged", 1)
		default:
			if err := w.tx.QueryRow(ctx, `
				INSERT INTO bouquets (name, sort_order)
				VALUES ($1, (SELECT COALESCE(max(sort_order), 0) + 1 FROM bouquets)) RETURNING id`, b.Name).Scan(&id); err != nil {
				return mapErr(err)
			}
			byName[strings.ToLower(b.Name)] = id
			w.res.add(sec, "created", 1)
		}
		if !already {
			xids, lids = append(xids, int64(b.XUIID)), append(lids, id)
		}
		// what an earlier run put into it and the operator took out stays out
		st := xuiBouquetState{Channels: []int64{}, Categories: []int64{}}
		if raw := w.state[XUIKindBouquet][int64(b.XUIID)]; raw != nil {
			_ = json.Unmarshal(raw, &st)
		}
		had, hadCat := int64Set(st.Channels), int64Set(st.Categories)
		// channels of this import (and of earlier runs) that are not in it yet
		var streams []int64
		for _, x := range b.Channels {
			lid, ok := w.local(XUIKindStream, x)
			if !ok || had[x] && !w.fresh[x] {
				continue
			}
			streams = append(streams, lid)
			if !had[x] {
				had[x] = true
				st.Channels = append(st.Channels, x)
			}
		}
		if len(streams) > 0 {
			tag, err := w.tx.Exec(ctx, `
				INSERT INTO bouquet_streams (bouquet_id, stream_id)
				SELECT $1, unnest($2::bigint[]) ON CONFLICT DO NOTHING`, id, streams)
			if err != nil {
				return err
			}
			w.res.add(sec, "channels", int(tag.RowsAffected()))
		}
		// movies and series join by their category (a line sees a title through it)
		var cats []int64
		for _, set := range []struct {
			kind string
			ids  []int64
		}{{XUIKindMovie, b.Movies}, {XUIKindSeries, b.Series}} {
			for _, x := range set.ids {
				if _, ok := w.local(set.kind, x); !ok {
					continue
				}
				if c, ok := w.titleCat[set.kind][x]; ok && !hadCat[c] {
					hadCat[c] = true
					cats, st.Categories = append(cats, c), append(st.Categories, c)
				}
			}
		}
		state, _ := json.Marshal(st)
		seen, states = append(seen, int64(b.XUIID)), append(states, string(state))
		if len(cats) > 0 {
			tag, err := w.tx.Exec(ctx, `
				INSERT INTO bouquet_categories (bouquet_id, category_id)
				SELECT DISTINCT $1::int, unnest($2::bigint[])::int ON CONFLICT DO NOTHING`, id, cats)
			if err != nil {
				return err
			}
			w.res.add(sec, "title_categories", int(tag.RowsAffected()))
		}
	}
	if err := w.keep(ctx, XUIKindBouquet, xids, lids); err != nil {
		return err
	}
	return w.keepState(ctx, XUIKindBouquet, seen, states)
}

// xuiBouquetState: what the imports have put into a bouquet so far. A later
// run adds what is new; without a state (kept since 2.0.5) it adds everything.
type xuiBouquetState struct {
	Channels   []int64 `json:"channels"`   // XUI ids
	Categories []int64 `json:"categories"` // ids here, of the titles
}

func int64Set(ids []int64) map[int64]bool {
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// String is the tree as one line: "B <- source; C <- B" in priority order.
func (t XUIServerTree) String() string {
	names := map[int]string{}
	for _, s := range t.Servers {
		names[s.XUIServer] = s.Name
	}
	parts := make([]string, 0, len(t.Servers))
	for _, s := range t.Servers {
		from := "source"
		switch {
		case s.Level == 0:
			from = "? (server " + strconv.Itoa(s.Parent) + ")"
		case s.Parent > 0:
			from = names[s.Parent]
		}
		parts = append(parts, s.Name+" <- "+from)
	}
	return t.SourceMode + ": " + strings.Join(parts, "; ")
}
