package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// ImportEntry is one channel parsed from an M3U playlist.
type ImportEntry struct {
	Name  string
	Group string // becomes the category name
	Type  string // live | vod
	Kind  string // the playlist's tvg-type: movie | series ("" = not given)
	Logo  string
	TvgID string
	// TvgIDTyped: a person typed the EPG id in the import (streams.epg_by_hand).
	TvgIDTyped bool
	URL        string
	// Request headers the source needs (#EXTVLCOPT, "|User-Agent=…"; "" = none).
	UserAgent string
	Referer   string
	// From the playlist's catch-up / guide attributes (0 = none).
	CatchupDays int // days of the provider's archive (catchup-days, timeshift, tvg-rec)
	EPGShift    int // guide offset in minutes (tvg-shift, given in hours)
	ChNo        int // channel number (tvg-chno): order inside the category
	// Radio: the playlist marks it as a radio station (radio="true", tvg-type="radio").
	Radio bool
	// Delivery of the created channel (reviewed import; nil = the options' defaults).
	Delivery *ImportDelivery
}

// ImportDelivery is which stream servers carry an imported live channel and
// its catch-up, or how a VOD stream plays.
type ImportDelivery struct {
	Direct bool // VOD streams only: moved into the library, the title plays from its source
	// ServerIDs: live channels: the 2.0 stream servers of its list
	// (engine_channel_servers), in order; ids that name no enrolled stream
	// server are dropped (empty: the channel keeps its list, a new one has
	// none: every server carries it). Films and episodes: the servers they
	// play through (empty: a title keeps its own, a new one has the main server).
	ServerIDs   []int
	ArchiveDays int // catch-up days (0 = off)
	// ArchiveServerID: the stream server that records the catch-up (the
	// channel's timeshift server); one of ServerIDs, else dropped.
	ArchiveServerID int
	// NameSync: this live channel follows the provider's names, whatever ImportOptions.NameSync says.
	NameSync bool
	// RunMode: a new live channel's mode ("" = on demand; runmode.go). An existing one keeps its own.
	RunMode string
}

// ImportUpdate refreshes an existing channel from the playlist: the source
// URL always, name, logo, EPG id and request headers when not empty.
// Category, bouquets and delivery settings stay.
type ImportUpdate struct {
	ID        int64
	Name      string
	URL       string
	Logo      string
	TvgID     string
	UserAgent string
	Referer   string
	// SetTvgID: TvgID replaces the channel's EPG id; without it, it only
	// fills an empty one. An id a person chose for the channel stays, unless
	// one was typed in the import (TvgIDTyped).
	SetTvgID   bool
	TvgIDTyped bool
	// Delivery: the import's direct playback for an existing VOD stream; a
	// live channel takes its stream servers only with SetServers and its
	// catch-up only with SetArchive (#523; nil = keep all).
	Delivery   *ImportDelivery
	SetServers bool
	SetArchive bool
}

// ImportBackup adds a playlist entry to an existing live channel as its next
// backup source.
type ImportBackup struct {
	ID  int64
	URL string
}

// MaxBackupSources is how many backup sources a channel has at most.
const MaxBackupSources = 10

// SourceSchemes are the stream source protocols (same rule as hand-edited
// channels in admin).
var SourceSchemes = map[string]bool{"http": true, "https": true, "rtsp": true, "rtsps": true, "rtmp": true, "rtmps": true, "srt": true, "udp": true, "rtp": true}

// ValidSourceURL reports whether raw may be a stream source (no file:,
// pipe: or other ffmpeg protocols from a playlist).
func ValidSourceURL(raw string) bool { return SourceURLError(raw) == nil }

// SourceURLError says why raw cannot be a stream source: the 2.0 stream
// engine's own rule (source.Spec.Validate), so the editor and the importers
// accept exactly the sources the engine reads: http(s) (MPEG-TS, HLS
// playlists, or MP4, MOV and FLV files), rtsp(s), rtmp(s), srt (host and port), udp and rtp (an IP
// address and a port; ?iface= for a multicast group).
func SourceURLError(raw string) error {
	if source.IsIngest(raw) {
		return fmt.Errorf("an own encoder (ingest:srt or ingest:rtmp) can only be a live channel's main source")
	}
	u, err := url.Parse(raw)
	if err != nil || !SourceSchemes[strings.ToLower(u.Scheme)] {
		return fmt.Errorf("source url must be an absolute http(s), rtsp(s), rtmp(s), srt, udp or rtp URL")
	}
	if err := (source.Spec{URL: raw}).Validate(); err != nil {
		return fmt.Errorf("source url: %w", err)
	}
	return nil
}

// ChannelSourceError is SourceURLError for a live channel's main source in
// the editor, which may also be the operator's own encoder ("ingest:srt",
// "ingest:rtmp").
func ChannelSourceError(raw string) error {
	if raw == source.IngestSRT || raw == source.IngestRTMP {
		return nil
	}
	return SourceURLError(raw)
}

type ImportOptions struct {
	ProviderID   *int64 // link created streams to this provider
	Direct       bool   // VOD streams: moved into the library, the titles play from their sources
	SkipExisting bool   // skip entries whose source URL already exists
	// Bouquets maps a bouquet name to the category names (with their type) it
	// should contain. Bouquets are created when missing; categories are added.
	Bouquets map[string][]CategoryRef
	// AdultGroups marks categories (by name and type) as adult content.
	AdultGroups map[CategoryRef]bool
	// ServerIDs: the stream servers of the imported live channels (as
	// ImportDelivery.ServerIDs).
	ServerIDs []int
	// Updates: existing channels to refresh (duplicates of playlist entries).
	Updates []ImportUpdate
	// Backups: sources for existing channels, of the provider ProviderID.
	Backups []ImportBackup
	// NameSync: new channels follow the provider's names (title sync); only
	// with ProviderID.
	NameSync bool
	// Content language of the new movie / series categories (#516): Language
	// for all ("" = the language tag in the group name, else DefaultLanguage;
	// "" there too = the library's language).
	Language        string
	DefaultLanguage string
}

// CategoryLanguage is the content language a new category of an import gets.
func (o ImportOptions) CategoryLanguage(ref CategoryRef) string {
	switch {
	case ref.Type == "live":
		return ""
	case o.Language != "":
		return o.Language
	}
	if l := vodparse.GroupLanguage(ref.Name); l != "" {
		return l
	}
	return o.DefaultLanguage
}

type CategoryRef struct {
	Name string
	Type string
}

type ImportResult struct {
	Created           int      `json:"created"`
	Skipped           int      `json:"skipped"`
	Updated           int      `json:"updated"`           // existing channels refreshed
	Backups           int      `json:"backups,omitempty"` // backup sources added to existing channels
	Rejected          int      `json:"rejected"`          // source URL with a protocol that is not allowed
	CategoriesCreated int      `json:"categories_created"`
	Bouquets          []string `json:"bouquets"`
	Series            int      `json:"series"`                  // series added to or refreshed in a series library (reviewed import)
	Episodes          int      `json:"episodes"`                // their episode files
	SeriesFailed      bool     `json:"series_failed,omitempty"` // the channels are in, the series could not be stored
	Moved             int      `json:"moved,omitempty"`         // flat VOD streams of earlier imports replaced by their episode
	Movies            int      `json:"movies,omitempty"`        // films put into the library (#516, movies_to_library)
	MoviesFailed      bool     `json:"movies_failed,omitempty"` // the films are in as VOD streams; moving them failed
	SeriesIDs         []int64  `json:"-"`                       // those series
	SeriesCreated     int      `json:"-"`                       // those of them new to the library
	CreatedIDs        []int64  `json:"-"`                       // the new channels, in playlist order
	UpdatedIDs        []int64  `json:"-"`                       // existing channels that got the import's delivery
}

var deaccent = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Slugify turns a channel name into a URL-safe stream_slug base.
func Slugify(name string) string {
	out := FullSlug(name)
	if len(out) > 56 {
		out = strings.Trim(out[:56], "-")
	}
	if out == "" {
		out = "channel"
	}
	return out
}

// FullSlug is a name as a slug in its whole length, "" when nothing of it is
// left: what names are compared by.
func FullSlug(name string) string {
	s, _, _ := transform.String(deaccent, name)
	s = strings.NewReplacer("ß", "ss", "ı", "i", "İ", "i", "ø", "o", "æ", "ae", "&", " and ", "+", " plus ").Replace(s)
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// slugSet gives new channels slugs that are free. It remembers the last
// number of each name: thousands of channels may share one (every name
// without Latin letters does).
type slugSet struct {
	taken map[string]bool
	last  map[string]int
}

func newSlugSet() *slugSet { return &slugSet{taken: map[string]bool{}, last: map[string]int{}} }

func (s *slugSet) take(name string) string {
	base := Slugify(name)
	slug, n := base, max(s.last[base], 1)
	for s.taken[slug] {
		n++
		slug = base + "-" + strconv.Itoa(n)
	}
	s.taken[slug], s.last[base] = true, n
	return slug
}

// Import creates categories, streams, stream_categories, the channels'
// stream server lists and bouquets and refreshes duplicates (opt.Updates) in one transaction. Entry
// order is preserved as sort order inside each category.
func (s *Store) Import(ctx context.Context, entries []ImportEntry, opt ImportOptions) (*ImportResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	res := &ImportResult{Bouquets: []string{}}

	// the stream servers a server list may name (others are dropped)
	enrolled, err := enrolledStreamServers(ctx, tx)
	if err != nil {
		return nil, err
	}

	// Existing categories, slugs and (optionally) source URLs.
	catID := map[CategoryRef]int{}
	rows, err := tx.Query(ctx, `SELECT id, name, category_type FROM categories`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int
		var ref CategoryRef
		if err := rows.Scan(&id, &ref.Name, &ref.Type); err != nil {
			rows.Close()
			return nil, err
		}
		catID[ref] = id
	}
	rows.Close()

	slugs := newSlugSet()
	urls := map[string]bool{}
	rows, err = tx.Query(ctx, `SELECT stream_slug, source_url FROM streams`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var slug, u string
		if err := rows.Scan(&slug, &u); err != nil {
			rows.Close()
			return nil, err
		}
		slugs.taken[slug] = true
		urls[u] = true
	}
	rows.Close()
	// films and episodes already in the library (moved VOD streams, #516): a
	// playlist imported again must not add them a second time
	library, err := libraryLinks(ctx, tx)
	if err != nil {
		return nil, err
	}
	titleServers := map[string][]int{} // their URL → the servers the import gives it

	ensureCategory := func(ref CategoryRef) (int, error) {
		if id, ok := catID[ref]; ok {
			return id, nil
		}
		var id int
		err := tx.QueryRow(ctx, `
			INSERT INTO categories (name, category_type, sort_order, is_adult, content_language)
			VALUES ($1, $2, (SELECT COALESCE(max(sort_order), 0) + 1 FROM categories WHERE category_type = $2), $3, $4)
			RETURNING id`, ref.Name, ref.Type, opt.AdultGroups[ref], opt.CategoryLanguage(ref)).Scan(&id)
		if err != nil {
			return 0, err
		}
		catID[ref] = id
		res.CategoriesCreated++
		return id, nil
	}

	// Build column arrays for a single INSERT ... SELECT unnest(...).
	var (
		names, slugCol, srcs, types, logos, epgs []string
		uas, referers                            []string
		sorts, cats, archDays, shifts            []int32
		radios                                   []bool
		modes                                    []string
		typed, syncs                             []bool
		delivs                                   []string                   // delivery JSON per channel
		lists                                    = map[string]channelList{} // slug → stream servers of a live channel
	)
	posInCat := map[int]int32{}
	for _, e := range entries {
		if e.URL == "" || e.Name == "" {
			continue
		}
		if !ValidSourceURL(e.URL) {
			res.Rejected++
			continue
		}
		inLibrary := e.Type == "vod" && library.Has(&e)
		if opt.SkipExisting && urls[e.URL] || inLibrary {
			res.Skipped++
			if inLibrary {
				if ids := importedServers(e, opt, enrolled); len(ids) > 0 {
					titleServers[e.URL] = ids
				}
			}
			continue
		}
		urls[e.URL] = true
		cid, err := ensureCategory(CategoryRef{Name: e.Group, Type: e.Type})
		if err != nil {
			return nil, err
		}
		slug := slugs.take(e.Name)
		posInCat[cid]++
		d := ImportDelivery{Direct: opt.Direct, ServerIDs: opt.ServerIDs}
		if e.Delivery != nil {
			d = *e.Delivery
		}
		if e.Type != "live" {
			d.ArchiveDays = 0 // no catch-up
		} else {
			d.Direct = false
			if l := newChannelList(d, enrolled); len(l.servers) > 0 {
				lists[slug] = l
			}
		}
		sd := StreamDelivery{Direct: d.Direct}
		if e.Type != "live" { // its title in the library plays through them
			sd.ServerIDs = importedServers(e, opt, enrolled)
		}
		dl, err := json.Marshal(sd)
		if err != nil {
			return nil, err
		}
		delivs = append(delivs, string(dl))
		archDays = append(archDays, int32(max(d.ArchiveDays, 0)))
		shifts = append(shifts, int32(e.EPGShift))
		radios = append(radios, e.Radio && e.Type == "live")
		mode := ""
		if e.Type == "live" {
			mode = d.RunMode
		}
		modes = append(modes, mode)
		names = append(names, e.Name)
		slugCol = append(slugCol, slug)
		srcs = append(srcs, e.URL)
		types = append(types, e.Type)
		logos = append(logos, e.Logo)
		epgs = append(epgs, e.TvgID)
		typed = append(typed, e.TvgIDTyped && e.TvgID != "")
		syncs = append(syncs, opt.NameSync || d.NameSync)
		uas = append(uas, e.UserAgent)
		referers = append(referers, e.Referer)
		sorts = append(sorts, posInCat[cid])
		cats = append(cats, int32(cid))
	}

	if len(names) > 0 {
		catOfSlug := make(map[string]int32, len(slugCol))
		for i, sl := range slugCol {
			catOfSlug[sl] = cats[i]
		}
		var ids []int64
		var idCats []int32
		listOf := map[int64]channelList{}
		rows, err := tx.Query(ctx, `
			INSERT INTO streams (name, stream_slug, source_url, stream_type, logo_url, epg_channel_id, sort_order, category_id, provider_id, archive_days, delivery, source_user_agent, source_referer, epg_offset, epg_by_hand, name_sync, radio, engine_options, stopped_at)
			SELECT n, sl, u, t, l, e, so, c, $9, ad, dl::jsonb, ua, rf, sh, h, ns AND $9::bigint IS NOT NULL, rd,
			       CASE WHEN md = 'live' THEN '{"keep_running": true}'::jsonb ELSE '{}' END, CASE WHEN md = 'stopped' THEN now() END
			  FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::int[], $8::int[], $10::int[], $11::text[], $12::text[], $13::text[], $14::int[], $16::bool[], $15::bool[], $17::bool[], $18::text[])
			       AS x(n, sl, u, t, l, e, so, c, ad, dl, ua, rf, sh, h, ns, rd, md)
			RETURNING id, stream_slug`,
			names, slugCol, srcs, types, logos, epgs, sorts, cats, opt.ProviderID, archDays, delivs, uas, referers, shifts, syncs, typed, radios, modes)
		if err != nil {
			return nil, mapErr(err)
		}
		for rows.Next() {
			var id int64
			var sl string
			if err := rows.Scan(&id, &sl); err != nil {
				rows.Close()
				return nil, err
			}
			ids = append(ids, id)
			idCats = append(idCats, catOfSlug[sl]) // slugs are unique, so this is exact
			if l, ok := lists[sl]; ok {
				listOf[id] = l
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, mapErr(err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO stream_categories (stream_id, category_id)
			SELECT * FROM unnest($1::bigint[], $2::int[]) ON CONFLICT DO NOTHING`, ids, idCats); err != nil {
			return nil, err
		}
		// the live channels' stream server lists (none: every server carries it)
		for _, id := range ids {
			if l, ok := listOf[id]; ok {
				if err := setChannelList(ctx, tx, id, l); err != nil {
					return nil, err
				}
			}
		}
		res.Created = len(ids)
		res.CreatedIDs = ids
	}

	if err := setURLServers(ctx, tx, titleServers); err != nil {
		return nil, err
	}

	// Duplicates to refresh: new source (and name, logo, EPG id when given).
	var upIDs []int64
	var upTyped []bool
	var upNames, upURLs, upLogos, upEPGs, upUAs, upRefs []string
	var upSetEPG, upSameHost []bool
	old, err := sourceURLs(ctx, tx, opt.Updates)
	if err != nil {
		return nil, err
	}
	for _, u := range opt.Updates {
		if !ValidSourceURL(u.URL) {
			res.Rejected++
			continue
		}
		upIDs = append(upIDs, u.ID)
		upNames = append(upNames, u.Name)
		upURLs = append(upURLs, u.URL)
		upLogos = append(upLogos, u.Logo)
		upEPGs = append(upEPGs, u.TvgID)
		upTyped = append(upTyped, u.TvgIDTyped)
		upUAs = append(upUAs, u.UserAgent)
		upRefs = append(upRefs, u.Referer)
		upSetEPG = append(upSetEPG, u.SetTvgID)
		upSameHost = append(upSameHost, SameHost(old[u.ID], u.URL)) // the old host's request headers do not go to another
	}
	if len(upIDs) > 0 {
		tag, err := tx.Exec(ctx, `
			UPDATE streams s SET
				source_url     = x.u,
				name           = CASE WHEN x.n <> '' THEN x.n ELSE s.name END,
				logo_url       = CASE WHEN x.l <> '' THEN x.l ELSE s.logo_url END,
				epg_channel_id = CASE WHEN x.h THEN x.e WHEN s.epg_by_hand THEN s.epg_channel_id
					WHEN x.se OR s.epg_channel_id = '' THEN x.e ELSE s.epg_channel_id END,
				epg_by_hand    = CASE WHEN x.h THEN x.e <> '' ELSE s.epg_by_hand END,
				source_user_agent = CASE WHEN x.ua <> '' OR NOT x.sh THEN x.ua ELSE s.source_user_agent END,
				source_referer    = CASE WHEN x.rf <> '' OR NOT x.sh THEN x.rf ELSE s.source_referer END,
				source_headers    = CASE WHEN x.sh THEN s.source_headers ELSE '{}'::jsonb END,
				provider_id    = COALESCE($6, CASE WHEN x.sh THEN s.provider_id END),
				name_sync      = s.name_sync AND ($6::bigint IS NOT NULL OR x.sh),
				updated_at     = now()
			  FROM unnest($1::bigint[], $2::text[], $3::text[], $4::text[], $5::text[], $7::text[], $8::text[], $9::bool[], $10::bool[], $11::bool[]) AS x(id, n, u, l, e, ua, rf, se, sh, h)
			 WHERE s.id = x.id AND s.source_url NOT LIKE 'playout:%' AND s.source_url NOT LIKE 'ingest:%'`,
			upIDs, upNames, upURLs, upLogos, upEPGs, opt.ProviderID, upUAs, upRefs, upSetEPG, upSameHost, upTyped)
		if err != nil {
			return nil, mapErr(err)
		}
		res.Updated = int(tag.RowsAffected())
		if err := dropMainBackups(ctx, tx, upIDs); err != nil {
			return nil, err
		}
		// the import's delivery for the refreshed channels too (#523), as far as it says so
		for _, u := range opt.Updates {
			if u.Delivery == nil || !ValidSourceURL(u.URL) {
				continue
			}
			if err := applyImportDelivery(ctx, tx, u, enrolled); err != nil {
				return nil, err
			}
			res.UpdatedIDs = append(res.UpdatedIDs, u.ID)
		}
	}

	if len(opt.Backups) > 0 {
		n, err := addBackups(ctx, tx, opt.Backups, opt.ProviderID)
		if err != nil {
			return nil, err
		}
		res.Backups = n
		res.Skipped += len(opt.Backups) - n // one it has already, or its list is full
	}

	bouquetNames := make([]string, 0, len(opt.Bouquets))
	for n := range opt.Bouquets {
		bouquetNames = append(bouquetNames, n)
	}
	sort.Strings(bouquetNames) // deterministic sort_order for new bouquets
	for _, bname := range bouquetNames {
		refs := opt.Bouquets[bname]
		var bid int
		err := tx.QueryRow(ctx, `SELECT id FROM bouquets WHERE name = $1`, bname).Scan(&bid)
		if err != nil {
			if err := tx.QueryRow(ctx, `
				INSERT INTO bouquets (name, sort_order)
				VALUES ($1, (SELECT COALESCE(max(sort_order), 0) + 1 FROM bouquets)) RETURNING id`, bname).Scan(&bid); err != nil {
				return nil, mapErr(err)
			}
		}
		var cids []int32
		for _, ref := range refs {
			id, err := ensureCategory(ref)
			if err != nil {
				return nil, err
			}
			cids = append(cids, int32(id))
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO bouquet_categories (bouquet_id, category_id)
			SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, bid, cids); err != nil {
			return nil, err
		}
		res.Bouquets = append(res.Bouquets, bname)
	}

	// Existing categories of adult groups get the flag too – only the one of
	// the group's type (a live and a VOD category may share a name).
	for ref, adult := range opt.AdultGroups {
		if adult {
			if _, err := tx.Exec(ctx, `UPDATE categories SET is_adult = true WHERE name = $1 AND category_type = $2`, ref.Name, ref.Type); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.lists.invalidate()
	return res, nil
}

// sourceURLs are the present main sources of the channels to refresh.
func sourceURLs(ctx context.Context, tx pgx.Tx, ups []ImportUpdate) (map[int64]string, error) {
	out := make(map[int64]string, len(ups))
	if len(ups) == 0 {
		return out, nil
	}
	ids := make([]int64, len(ups))
	for i, u := range ups {
		ids[i] = u.ID
	}
	rows, err := tx.Query(ctx, `SELECT id, source_url FROM streams WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	var id int64
	var src string
	_, err = pgx.ForEachRow(rows, []any{&id, &src}, func() error { out[id] = src; return nil })
	return out, err
}

// addBackups appends sources to the backups of live channels, in the order
// given: not one the channel has already, and MaxBackupSources at most. It
// returns how many were added.
func addBackups(ctx context.Context, tx pgx.Tx, list []ImportBackup, providerID *int64) (int, error) {
	ids, urls := make([]int64, len(list)), make([]string, len(list))
	for i, b := range list {
		if ValidSourceURL(b.URL) {
			ids[i], urls[i] = b.ID, b.URL
		}
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO stream_sources (stream_id, sort_order, source_url, provider_id)
		SELECT id, last + n, u, $3::bigint FROM (
			SELECT x.id, x.u, b.last, b.have, row_number() OVER (PARTITION BY x.id ORDER BY x.o) AS n
			  FROM (SELECT id, u, min(o) AS o FROM unnest($1::bigint[], $2::text[]) WITH ORDINALITY AS l(id, u, o) GROUP BY id, u) x
			  JOIN streams s ON s.id = x.id AND s.stream_type = 'live' AND s.source_url <> x.u AND s.source_url NOT LIKE 'playout:%'
			 CROSS JOIN LATERAL (SELECT COALESCE(max(sort_order), -1) AS last, count(*) AS have FROM stream_sources WHERE stream_id = x.id) b
			 WHERE NOT EXISTS (SELECT 1 FROM stream_sources e WHERE e.stream_id = x.id AND e.source_url = x.u)) y
		 WHERE have + n <= $4`, ids, urls, providerID, MaxBackupSources)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

// applyImportDelivery gives an existing channel an import's delivery (#523):
// a live channel its catch-up with SetArchive (none when its settings do not
// allow recording) and its stream server list with SetServers (when the
// import names enrolled stream servers), a VOD stream direct playback. A
// 24/7 source keeps its own.
func applyImportDelivery(ctx context.Context, tx pgx.Tx, u ImportUpdate, enrolled map[int]bool) error {
	id, d := u.ID, *u.Delivery
	var typ, src string
	var opts ChannelOptions
	if err := tx.QueryRow(ctx, `SELECT stream_type, source_url, engine_options FROM streams WHERE id = $1`, id).Scan(&typ, &src, &opts); err != nil {
		return mapErr(err)
	}
	if strings.HasPrefix(src, "playout:") || source.IsIngest(src) { // its server is where the encoder sends to
		return nil
	}
	if typ != "live" {
		_, err := tx.Exec(ctx, `UPDATE streams SET delivery = CASE WHEN $2 THEN COALESCE(delivery, '{}'::jsonb) || '{"direct":true}' ELSE COALESCE(delivery, '{}'::jsonb) - 'direct' END
				|| CASE WHEN cardinality($3::int[]) > 0 THEN jsonb_build_object('server_ids', $3::int[]) ELSE '{}' END,
			updated_at = now() WHERE id = $1`, id, d.Direct, enrolledIDs(d.ServerIDs, enrolled))
		return mapErr(err)
	}
	if !u.SetArchive || !opts.Recorded() { // Allow Recording off, or a direct source / stream: no catch-up (#114)
		d.ArchiveDays = 0 // its timeshift server only with catch-up it gets here and may have
	}
	if u.SetArchive {
		if _, err := tx.Exec(ctx, `UPDATE streams SET archive_days = $2, updated_at = now() WHERE id = $1`, id, max(d.ArchiveDays, 0)); err != nil {
			return mapErr(err)
		}
	}
	if !u.SetServers {
		return nil
	}
	if l := newChannelList(d, enrolled); len(l.servers) > 0 {
		return setChannelList(ctx, tx, id, l)
	}
	return nil
}
