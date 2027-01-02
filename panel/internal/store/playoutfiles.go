package store

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PlayoutFile is the file that plays one title of a custom channel.
type PlayoutFile struct {
	Row        int64  // engine_vod_files.id, 0 = no copy on a stream server
	FileID     string // its id on its server
	DurationMS int64
	Server     int
	Reason     string // why it is left out: no_file, other_server, codec, no_video, checking, preparing, copy_failed, no_room, no_copy, old_server ("" = it plays)
	// Copy: its prepared copy of this name plays, not the file. Audio: the
	// audio tracks that play, in this order (nil: the first). Percent: how
	// far a copy it waits for is. Notes: what to know about one that plays
	// (lang: no track in the channel's language, the first one plays; lang2:
	// none in the second one, the first track plays there too).
	Copy    string
	Audio   []int
	Percent int
	Notes   []string
	// Want is the prepared copy it needs on its server, ready or not;
	// CopyBytes about what that takes.
	Want      *PlayoutCopyWant
	CopyBytes int64
}

// PlayoutTime is a title's fixed time of day and days of the week (PlayoutEntry).
type PlayoutTime struct {
	At   string
	Days int
}

// PlayoutPlan is what a custom channel plays. The servers' lists and the
// guide are both made of it, so they cannot differ.
type PlayoutPlan struct {
	Epoch  time.Time
	Zone   string              // the time zone of Times; "" without one
	Times  map[int]PlayoutTime // the fixed times by position
	Source int                 // the server that plays the files, 0 = none has one
	Files  map[int]PlayoutFile // by position; every title of the list is in it
	Order  []int               // the positions in order, as they play
	Home   int                 // the server that should play them while it is there
	// Servers: how many titles have a file on each server (of the channel's
	// servers, when it has a list), whether that can play or not.
	Servers map[int]int
	// Format is the format the titles play in on Source ("": the first
	// title's, as before). Second: a second track is carried; SecondMissing:
	// how many titles carry their first one twice.
	Format        string
	Second        bool
	SecondMissing int
	// Waiting: they do not play as the channel's settings say yet, as too few
	// copies for that are ready: it goes on as before, or as the files are.
	// Preparing is how many titles wait for a copy for these settings.
	Waiting   bool
	Preparing int
	Keys      map[int]string // each position's title, whatever its place ("m12", "e34")
	// Line is the list and when it plays (playoutline.go).
	Line PlayoutLine

	copies  map[int][]playoutCopy
	listed  []int // the positions as they are listed
	compare bool  // codecs are compared though not every file is known
	mix     playoutMix
	at      time.Time // the time the plan is for

	target map[int]PlayoutFile // the files as the settings say
	chosen mixed
	as     playedAs     // how Files play
	state  playoutState // what was noted
	noted  string       // playout_channels.playing_sig
	now    playoutState
	sig    string
}

// playoutCandidates finds every ready copy of the titles of i (stream_id,
// position, item_id, episode_id), the newest first.
const playoutCandidates = `SELECT i.stream_id, i.position, f.id, f.file_id, f.duration, f.home_lb,
		f.media->'video'->>'codec', f.media->'audio', f.media IS NOT NULL, f.size, (f.media->'video'->>'height')::int,
		i.item_id, i.episode_id
	FROM i LEFT JOIN LATERAL (
		SELECT * FROM engine_vod_files ef WHERE i.episode_id IS NOT NULL AND ef.episode_id = i.episode_id
			AND ef.state = 'ready' AND ef.file_id IS NOT NULL AND ef.home_lb IS NOT NULL
		UNION ALL
		SELECT * FROM engine_vod_files ef WHERE i.episode_id IS NULL AND ef.item_id = i.item_id AND ef.kind = 'movie'
			AND ef.state = 'ready' AND ef.file_id IS NOT NULL AND ef.home_lb IS NOT NULL
	) f ON true
	ORDER BY i.stream_id, i.position, f.ready_at DESC NULLS LAST, f.id DESC`

type playoutCopy struct {
	PlayoutFile
	video  string
	tracks []playoutTrack // its audio tracks
	known  bool           // what is in it was reported
	size   int64
	height int
}

// playoutTrack is an audio track of a file: its codec and its language (two
// letters, "": not known).
type playoutTrack struct{ codec, lang string }

// PlayoutPlans returns what the custom channels play (streamID 0 = all).
//
// The files play on the server that holds them (a mirror is no library), so
// a channel plays the titles its source server has. That should be the one the
// operator chose, else (or when that has none) the one of its servers that has
// the most of them (Home); while another plays, because that one is away or
// still makes its copies, the plan is what the other has
// (playout_channels.playing_on; On gives any server's). A title whose only
// copies are elsewhere is left out, and so is one with other codecs than the
// first title: the servers copy the files into one stream. A channel with a
// format plays such a title as its prepared copy instead, once that is ready
// (playoutmix.go).
//
// Which codecs a file has is reported after it is ready, file by file. A new
// list without a format waits for that and changes once, when all the server's
// files of it are known or playout_channels.codecs_from has come (until then
// the server passes over such a file by itself); from then on the known files
// are compared, whatever is added. With a format a file joins once it is known.
//
// What plays and since when was noted the last time (AnchorPlayout); the plan
// goes on from that (playoutline.go).
func PlayoutPlans(ctx context.Context, pool *pgxpool.Pool, streamID int64) (map[int64]*PlayoutPlan, error) {
	return PlayoutPlansAt(ctx, pool, streamID, time.Now())
}

// PlayoutPlansAt is PlayoutPlans at another time than now.
func PlayoutPlansAt(ctx context.Context, pool *pgxpool.Pool, streamID int64, now time.Time) (map[int64]*PlayoutPlan, error) {
	now = now.Truncate(time.Millisecond) // the database keeps microseconds
	out := map[int64]*PlayoutPlan{}
	zones, times := map[int64]string{}, map[int64]map[int]PlayoutTime{}
	epochs, playing, compare := map[int64]time.Time{}, map[int64]int{}, map[int64]bool{}
	opts, sigs, states := map[int64]PlayoutOptions{}, map[int64]string{}, map[int64]playoutState{}
	rows, err := pool.Query(ctx, `SELECT stream_id, epoch, zone, COALESCE(playing_on, 0), codecs_from <= now(),
		format, audio_lang, audio_lang2, shuffle, seed, COALESCE(playing_sig, ''), playing FROM playout_channels WHERE $1 = 0 OR stream_id = $1`, streamID)
	if err != nil {
		return nil, err
	}
	var id int64
	var epoch time.Time
	var zone, sig string
	var on int
	var decided bool
	var o PlayoutOptions
	var raw []byte
	if _, err := pgx.ForEachRow(rows, []any{&id, &epoch, &zone, &on, &decided, &o.Format, &o.Lang, &o.Lang2, &o.Shuffle, &o.Seed, &sig, &raw}, func() error {
		epochs[id], zones[id], playing[id], compare[id], opts[id] = epoch, zone, on, decided, o
		var st playoutState
		if len(raw) == 0 || json.Unmarshal(raw, &st) != nil {
			st, sig = playoutState{}, ""
		}
		st.Epoch = epoch
		sigs[id], states[id] = sig, st
		return nil
	}); err != nil {
		return nil, err
	}
	if len(epochs) == 0 {
		return out, nil
	}
	rows, err = pool.Query(ctx, `SELECT stream_id, position, at_time, days FROM playout_items WHERE at_time <> '' AND ($1 = 0 OR stream_id = $1)`, streamID)
	if err != nil {
		return nil, err
	}
	var at PlayoutTime
	var place int
	if _, err := pgx.ForEachRow(rows, []any{&id, &place, &at.At, &at.Days}, func() error {
		if times[id] == nil {
			times[id] = map[int]PlayoutTime{}
		}
		times[id][place] = at
		return nil
	}); err != nil {
		return nil, err
	}
	servers, chosen := map[int64][]int{}, map[int64]int{}
	rows, err = pool.Query(ctx, `SELECT s.stream_id, s.server_id, s.is_source FROM engine_channel_servers s JOIN playout_channels p USING (stream_id)
		WHERE $1 = 0 OR s.stream_id = $1 ORDER BY s.stream_id, s.position, s.server_id`, streamID)
	if err != nil {
		return nil, err
	}
	var srv int
	var isSource bool
	if _, err := pgx.ForEachRow(rows, []any{&id, &srv, &isSource}, func() error {
		servers[id] = append(servers[id], srv)
		if isSource {
			chosen[id] = srv
		}
		return nil
	}); err != nil {
		return nil, err
	}
	copies, order, keys, err := playoutCopies(ctx, pool, `WITH i AS (SELECT stream_id, position, item_id, episode_id FROM playout_items
		WHERE $1 = 0 OR stream_id = $1) `+playoutCandidates, streamID)
	if err != nil {
		return nil, err
	}
	mix, err := loadPlayoutMix(ctx, pool)
	if err != nil {
		return nil, err
	}
	for id := range epochs {
		mix.opts = opts[id]
		p := planPlayout(copies[id], order[id], servers[id], chosen[id], compare[id], mix)
		p.Keys, p.noted, p.state, p.at = keys[id], sigs[id], states[id], now
		if p.Times = times[id]; len(p.Times) > 0 {
			p.Zone = zones[id]
		}
		if opts[id].Shuffle {
			p.Order = shuffled(p.Order, p.Keys, p.Times, opts[id].Seed)
		}
		q := p.On(playing[id])
		if len(q.Line.List) == 0 && playing[id] != p.Home {
			q = p.On(p.Home)
		}
		out[id] = q
	}
	return out, nil
}

// CheckPlayout tells what a list that is not saved yet would play on these
// servers; source is the operator's source server (0 = not chosen). The
// entries have what the check needs, not the titles' names.
func (s *Store) CheckPlayout(ctx context.Context, items []PlayoutItem, servers []int, source int, opts PlayoutOptions) ([]PlayoutEntry, *PlayoutPlan, error) {
	pos, ids, eps := make([]int32, len(items)), make([]*int64, len(items)), make([]*int64, len(items))
	for i, it := range items {
		pos[i] = int32(i)
		if it.ItemID != 0 {
			ids[i], eps[i] = &it.ItemID, it.EpisodeID
		}
	}
	copies, order, keys, err := playoutCopies(ctx, s.pool, `WITH i AS (SELECT 0::bigint AS stream_id, * FROM unnest($1::int[], $2::bigint[], $3::bigint[])
		AS t(position, item_id, episode_id)) `+playoutCandidates, pos, ids, eps)
	if err != nil {
		return nil, nil, err
	}
	mix, err := loadPlayoutMix(ctx, s.pool)
	if err != nil {
		return nil, nil, err
	}
	mix.opts = opts
	plan := planPlayout(copies[0], order[0], servers, source, true, mix) // what is known by now
	plan.Keys, plan.at = keys[0], time.Now()
	plan = plan.On(plan.Home)
	files, err := s.playoutFileInfo(ctx, plan.rows())
	if err != nil {
		return nil, nil, err
	}
	out := make([]PlayoutEntry, len(items))
	for i := range out {
		out[i].Pos = i
		out[i].setFile(plan.Files[i], files)
	}
	return out, plan, nil
}

// PlayoutServers returns a channel's stream servers in their order and the
// source server the operator chose (0 = none).
func (s *Store) PlayoutServers(ctx context.Context, streamID int64) (servers []int, source int, err error) {
	rows, err := s.pool.Query(ctx, `SELECT server_id, is_source FROM engine_channel_servers WHERE stream_id = $1 ORDER BY position, server_id`, streamID)
	if err != nil {
		return nil, 0, err
	}
	var id int
	var src bool
	_, err = pgx.ForEachRow(rows, []any{&id, &src}, func() error {
		servers = append(servers, id)
		if src {
			source = id
		}
		return nil
	})
	return servers, source, err
}

// OldPlayoutServers names the servers with an agent before protocol proto
// among servers (none: every active one). One that never connected is not
// known to be old.
func OldPlayoutServers(ctx context.Context, pool *pgxpool.Pool, servers []int, proto int) ([]string, error) {
	rows, err := pool.Query(ctx, `SELECT name FROM engine_servers WHERE status = 'active' AND protocol > 0 AND protocol < $2
		AND (cardinality($1::int[]) = 0 OR id = ANY($1)) ORDER BY name`, servers, proto)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// rows are the files a plan names.
func (p *PlayoutPlan) rows() []int64 {
	var ids []int64
	for _, f := range p.Files {
		if f.Row != 0 {
			ids = append(ids, f.Row)
		}
	}
	return ids
}

// setFile puts the plan's file into the entry.
func (e *PlayoutEntry) setFile(f PlayoutFile, files map[int64]playoutFileInfo) {
	e.Skip, e.Percent, e.Notes, e.Copy, e.Audio = f.Reason, f.Percent, f.Notes, f.Copy != "", f.Audio
	if f.Row == 0 {
		return
	}
	in := files[f.Row]
	e.FileID, e.DurationMS, e.Media, e.Size, e.NodeName, e.Container = &f.Row, f.DurationMS, in.media, in.size, in.server, "mp4"
	if in.media != nil && in.media.Video != nil {
		e.Codec, e.Resolution = in.media.Video.Codec, in.media.Video.Height
	}
}

func playoutCopies(ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) (map[int64]map[int][]playoutCopy, map[int64][]int, map[int64]map[int]string, error) {
	rows, err := pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, nil, err
	}
	copies, order, keys := map[int64]map[int][]playoutCopy{}, map[int64][]int{}, map[int64]map[int]string{}
	var id int64
	var pos int
	var row, size, item, episode *int64
	var file, video *string
	var audio []byte
	var dur *float64
	var home, height *int
	var known *bool
	_, err = pgx.ForEachRow(rows, []any{&id, &pos, &row, &file, &dur, &home, &video, &audio, &known, &size, &height, &item, &episode}, func() error {
		if copies[id] == nil {
			copies[id], keys[id] = map[int][]playoutCopy{}, map[int]string{}
		}
		if _, ok := copies[id][pos]; !ok {
			copies[id][pos] = nil
			order[id] = append(order[id], pos)
			keys[id][pos] = titleKey(item, episode, pos)
		}
		if row == nil {
			return nil
		}
		c := playoutCopy{PlayoutFile: PlayoutFile{Row: *row, FileID: *file, DurationMS: int64(*dur * 1000), Server: *home}, known: *known, size: *size}
		if video != nil {
			c.video = *video
		}
		if height != nil {
			c.height = *height
		}
		var tracks []struct{ Codec, Lang string }
		if len(audio) > 0 && json.Unmarshal(audio, &tracks) == nil {
			for _, t := range tracks {
				c.tracks = append(c.tracks, playoutTrack{t.Codec, vodparse.ShortLanguage(t.Lang)})
			}
		}
		copies[id][pos] = append(copies[id][pos], c)
		return nil
	})
	return copies, order, keys, err
}

// titleKey names the title at a position whatever its place in the list.
func titleKey(item, episode *int64, pos int) string {
	switch {
	case episode != nil:
		return "e" + strconv.FormatInt(*episode, 10)
	case item != nil:
		return "m" + strconv.FormatInt(*item, 10)
	}
	return "p" + strconv.Itoa(pos) // a folder or a file of a 1.x library: nothing plays it
}

// planPlayout is the plan without what a server plays (On).
func planPlayout(copies map[int][]playoutCopy, order, servers []int, chosen int, compare bool, mix playoutMix) *PlayoutPlan {
	p := &PlayoutPlan{Home: chosen, Order: order, listed: order, Servers: map[int]int{}, copies: copies, compare: compare, mix: mix}
	for _, list := range copies {
		has := map[int]bool{}
		for _, c := range list {
			if !has[c.Server] && (len(servers) == 0 || slices.Contains(servers, c.Server)) {
				has[c.Server] = true
				p.Servers[c.Server]++
			}
		}
	}
	if p.Servers[p.Home] == 0 {
		if len(servers) == 0 { // no list: every server that has files, the first by id
			servers = slices.Sorted(maps.Keys(p.Servers))
		}
		for _, id := range servers {
			if p.Servers[id] > p.Servers[p.Home] {
				p.Home = id
			}
		}
	}
	return p
}

// On is the plan while server plays the files.
//
// The titles play as the channel's settings say. When these were changed and
// too few titles can yet, as their copies are still made, the channel goes on
// as it played until there are as many; and one that played never stands
// without a title because of its format: it then plays the files as they are.
func (p *PlayoutPlan) On(server int) *PlayoutPlan {
	q := *p
	q.Source, q.Waiting, q.Preparing = server, false, 0
	q.target, q.chosen = playoutFiles(p.copies, p.listed, server, p.compare, p.mix, p.mix.opts)
	want := playedAs{q.chosen.format, p.mix.opts.Lang, p.mix.opts.Lang2}
	q.Files, q.as = q.target, want
	m := q.chosen
	can := plays(q.target)
	for _, f := range q.target {
		if f.Reason == "preparing" {
			q.Preparing++
		}
	}
	// keep lets the titles play as as says, when more than can play so
	keep := func(as playedAs) bool {
		files, x := playoutFiles(p.copies, p.listed, server, p.compare, p.mix, as.options())
		if n := plays(files); n <= can {
			return false
		}
		q.Files, m, q.as, q.Waiting = files, x, as, true
		return true
	}
	if asIs := (playedAs{"", want.Lang, want.Lang2}); p.state.Played && p.mix.opts.Format != "" && (can == 0 || q.Preparing > 0) {
		switch {
		case server != p.state.Server:
			keep(asIs)
		case p.state.As != want:
			_ = keep(p.state.As) || can == 0 && keep(asIs)
		case can == 0:
			keep(asIs)
		}
	}
	q.Format, q.Second, q.SecondMissing = m.format, m.second, m.missing
	q.follow()
	return &q
}

// plays is how many of the titles play.
func plays(files map[int]PlayoutFile) (n int) {
	for _, f := range files {
		if f.Reason == "" && f.Row != 0 {
			n++
		}
	}
	return n
}

// Undecided: the list still waits for what is in its files.
func (p *PlayoutPlan) Undecided() bool { return !p.compare }

// Reported tells that the source server's files are all known, and there are some.
func (p *PlayoutPlan) Reported() bool {
	some := false
	for _, list := range p.copies {
		if i := slices.IndexFunc(list, func(c playoutCopy) bool { return c.Server == p.Source }); i >= 0 {
			if !list[i].known {
				return false
			}
			some = true
		}
	}
	return some
}

// playoutFiles finds the file of every title on a server. compare: codecs are
// compared though not all of its files are known. order may name a position
// more than once (a shuffled list).
//
// The channel carries one video codec, one audio codec and a fixed number of
// audio tracks. Without a format (playoutMix) these are the first title's,
// and a title with others is left out, as before. With one, a title that
// differs plays as its prepared copy once its server has made it.
func playoutFiles(copies map[int][]playoutCopy, order []int, server int, compare bool, mix playoutMix, o PlayoutOptions) (map[int]PlayoutFile, mixed) {
	out := make(map[int]PlayoutFile, len(order))
	on := make(map[int]*playoutCopy, len(order))
	known, some := true, false
	for _, pos := range order {
		if _, seen := on[pos]; seen {
			continue
		}
		on[pos] = nil
		if i := slices.IndexFunc(copies[pos], func(c playoutCopy) bool { return c.Server == server }); i >= 0 {
			c := copies[pos][i]
			c.Notes = nil
			on[pos] = &c
			known, some = known && c.known, some || c.known && c.video != ""
		}
	}
	// with a format a file plays once it is known to have it: one that is not
	// could become what the server compares the others with
	strict := mix.can[server] && o.Format != "" && (o.Format != FormatAuto || some && (known || compare))
	if o.Format == FormatAuto && !strict && mix.can[server] {
		o.Format = "" // not decided yet: as without one
	}
	var titles []*mixTitle // the ones whose codecs decide, in the list's order
	done := make(map[int]bool, len(order))
	for _, pos := range order {
		if done[pos] {
			continue
		}
		done[pos] = true
		c := on[pos]
		switch {
		case len(copies[pos]) == 0:
			out[pos] = PlayoutFile{Reason: "no_file"}
		case c == nil:
			f := copies[pos][0].PlayoutFile
			f.Reason = "other_server"
			out[pos] = f
		case strict && !c.known:
			c.Reason = "checking"
			out[pos] = c.PlayoutFile
		case !c.known || !known && !compare && !strict:
			out[pos] = c.PlayoutFile
		case c.video == "":
			c.Reason = "no_video"
			out[pos] = c.PlayoutFile
		default:
			titles = append(titles, &mixTitle{pos: pos, c: c})
		}
	}
	m := mix.decide(titles, server, o)
	for _, t := range titles {
		out[t.pos] = t.c.PlayoutFile
	}
	return out, m
}

type playoutFileInfo struct {
	media  *mediainfo.Info // nil: its server has not reported it
	size   int64
	server string
}

// playoutFileInfo reads what is known about files of the stream servers.
func (s *Store) playoutFileInfo(ctx context.Context, ids []int64) (map[int64]playoutFileInfo, error) {
	rows, err := s.pool.Query(ctx, `SELECT f.id, f.size, COALESCE(e.name, ''), f.media FROM engine_vod_files f LEFT JOIN engine_servers e ON e.id = f.home_lb
		WHERE f.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[int64]playoutFileInfo{}
	var id int64
	var raw []byte
	var f playoutFileInfo
	_, err = pgx.ForEachRow(rows, []any{&id, &f.size, &f.server, &raw}, func() error {
		f.media = nil
		var m mediainfo.Info
		if len(raw) > 0 && json.Unmarshal(raw, &m) == nil {
			f.media = &m
		}
		out[id] = f
		return nil
	})
	return out, err
}

// SetPlayingOn notes the server that plays custom channels' files now.
func SetPlayingOn(ctx context.Context, pool *pgxpool.Pool, streamID int64, server uint32) error {
	_, err := pool.Exec(ctx, `UPDATE playout_channels SET playing_on = $2 WHERE stream_id = $1 AND playing_on IS DISTINCT FROM $2`, streamID, int64(server))
	return err
}

// PlayoutRevision changes whenever something changes that PlayoutPlans reads,
// but for the progress of copies being made. It costs a fraction of a plan.
func PlayoutRevision(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	var rev string
	err := pool.QueryRow(ctx, `SELECT concat_ws('/',
		(SELECT count(*) || ':' || COALESCE(sum(hashint8(xmin::text::bigint)::bigint * (stream_id % 1009 + 1)), 0) FROM playout_channels),
		(SELECT count(*) || ':' || COALESCE(sum(hashint8(xmin::text::bigint)::bigint), 0) FROM playout_items),
		(SELECT count(*) || ':' || COALESCE(sum(hashint8(s.xmin::text::bigint)::bigint * (s.stream_id % 1009 + 1)), 0) FROM engine_channel_servers s JOIN playout_channels USING (stream_id)),
		(SELECT count(*) || ':' || COALESCE(sum(hashint8(f.xmin::text::bigint)::bigint * (f.id % 1009 + 1)), 0) FROM engine_vod_files f WHERE f.state = 'ready'),
		(SELECT count(*) || ':' || COALESCE(sum(hashtext(state || ':' || size || ':' || duration_ms)::bigint * (file_id % 1009 + 1)), 0) FROM playout_copies),
		(SELECT string_agg(id || ':' || protocol || ':' || copies_room, ',' ORDER BY id) FROM engine_servers))`).Scan(&rev)
	return rev, err
}

// PlayoutCodecsKnown notes that all files of these custom channels' lists were
// known: from now on they are compared (PlayoutPlans).
func PlayoutCodecsKnown(ctx context.Context, pool *pgxpool.Pool, streamIDs []int64) error {
	_, err := pool.Exec(ctx, `UPDATE playout_channels SET codecs_from = now() WHERE stream_id = ANY($1) AND codecs_from > now()`, streamIDs)
	return err
}
