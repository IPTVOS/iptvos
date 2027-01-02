package store

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/vod/prepared"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// What the titles of a 24/7 channel play as: the channel's format and the
// prepared copies of titles in another one, the sound language, the shuffle,
// and the guide that stays where it is when the list changes.

// PlayoutCopyProtocol is the first agent protocol that makes prepared copies
// and plays a chosen audio track.
const PlayoutCopyProtocol = 28

// PlayoutOptions are a channel's settings for what its titles play as.
type PlayoutOptions struct {
	// Format: "" a title with other codecs than the first one is left out;
	// "h264/aac" the channel's video and audio codec, a title that differs
	// gets a prepared copy; "auto" the format most of the titles have, which
	// becomes the channel's once its files are known (PinPlayoutFormat).
	Format string `json:"format"`
	// Lang is the sound language (two letters; "": the first track), Lang2
	// a second one: every title then carries two tracks, one without it its
	// first track twice, so that no title changes what the others carry.
	Lang  string `json:"audio_lang"`
	Lang2 string `json:"audio_lang2"`
	// Shuffle: every round plays the titles in another order. Seed decides
	// the orders; it is the channel's and never changes.
	Shuffle bool  `json:"shuffle"`
	Seed    int64 `json:"-"`
}

// FormatAuto is the format most titles have.
const FormatAuto = "auto"

// ValidPlayoutFormat tells whether f can be a channel's format.
func ValidPlayoutFormat(f string) bool {
	if f == FormatAuto {
		return true
	}
	v, a, ok := strings.Cut(f, "/")
	word := func(s string) bool {
		return len(s) <= 12 && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789") == ""
	}
	return ok && v != "" && word(v) && word(a)
}

// PlayoutCopyWant is a prepared copy a channel needs on a server.
type PlayoutCopyWant struct {
	Row    int64  // engine_vod_files.id
	FileID string // its id on its server
	Server int
	Key    string
	Video  string
	Audio  string
	Tracks []int
	Ready  bool // the panel has it as ready
	Rank   int  // how soon the channel plays it: 0 is what is on air
}

type copyID struct {
	row int64
	key string
}

type copyState struct {
	state   string
	percent int
	size    int64
	ms      int64
}

// playoutMix is what deciding needs beside the files: the channel's
// settings, the copies there are, and which servers make copies.
type playoutMix struct {
	opts   PlayoutOptions
	states map[copyID]copyState
	can    map[int]bool
	room   map[int]copyRoom
}

// copyRoom is what a server gives prepared copies, and what they take.
type copyRoom struct{ room, used int64 }

// mixTitle is a title whose file is on the server and known.
type mixTitle struct {
	pos int
	c   *playoutCopy
	a1  int // the track that plays
	a2  int // the second language's, -1: it has none
}

// mixed is what was decided for a server's list. missing: titles that carry
// their first track a second time.
type mixed struct {
	format  string
	second  bool
	missing int
}

func loadPlayoutMix(ctx context.Context, pool *pgxpool.Pool) (playoutMix, error) {
	m := playoutMix{states: map[copyID]copyState{}, can: map[int]bool{}, room: map[int]copyRoom{}}
	rows, err := pool.Query(ctx, `SELECT file_id, key, state, percent, size, duration_ms FROM playout_copies`)
	if err != nil {
		return m, err
	}
	var id copyID
	var st copyState
	if _, err := pgx.ForEachRow(rows, []any{&id.row, &id.key, &st.state, &st.percent, &st.size, &st.ms}, func() error {
		m.states[id] = st
		return nil
	}); err != nil {
		return m, err
	}
	rows, err = pool.Query(ctx, `SELECT id, copies_room, copies_used FROM engine_servers WHERE protocol >= $1`, PlayoutCopyProtocol)
	if err != nil {
		return m, err
	}
	var srv int
	var r copyRoom
	_, err = pgx.ForEachRow(rows, []any{&srv, &r.room, &r.used}, func() error {
		m.can[srv], m.room[srv] = true, r
		return nil
	})
	return m, err
}

// track finds the audio track in a language: the first one in it, else the
// file's first (found false). "" asks for the first.
func track(tracks []playoutTrack, lang string) (at int, found bool) {
	if lang == "" {
		return 0, len(tracks) > 0
	}
	for i, t := range tracks {
		if t.lang == lang {
			return i, true
		}
	}
	return 0, false
}

func codecAt(tracks []playoutTrack, i int) string {
	if i < 0 || i >= len(tracks) {
		return ""
	}
	return tracks[i].codec
}

// formatOf is a title's own format with the track that plays.
func (t *mixTitle) formatOf() string { return t.c.video + "/" + codecAt(t.c.tracks, t.a1) }

// common is the format most titles have; of two with as many, the one that
// comes first in the list.
func common(titles []*mixTitle) string {
	count := map[string]int{}
	best := ""
	for _, t := range titles {
		count[t.formatOf()]++
	}
	for _, t := range titles {
		if f := t.formatOf(); best == "" || count[f] > count[best] {
			best = f
		}
	}
	return best
}

// CopyKey names the prepared copy with these codecs and tracks.
func CopyKey(video, audio string, tracks []int) string {
	n := make([]string, len(tracks))
	for i, t := range tracks {
		n[i] = strconv.Itoa(t)
	}
	return video + "-" + audio + "-" + strings.Join(n, "+")
}

// decide sets every title's file up for the server's list with the settings
// o: what plays, as what, and why not.
func (m playoutMix) decide(titles []*mixTitle, server int, o PlayoutOptions) mixed {
	can, asked := m.can[server], o.Format
	if o.Lang2 == o.Lang {
		o.Lang2 = ""
	}
	if !can { // an older agent plays the first track and makes no copy
		o.Lang, o.Lang2 = "", ""
		if o.Format != "" {
			o.Format = FormatAuto // what most have plays, the others are left out
		}
	}
	for _, t := range titles {
		found := false
		t.a1, found = track(t.c.tracks, o.Lang)
		if o.Lang != "" && !found && len(t.c.tracks) > 0 {
			t.c.Notes = append(t.c.Notes, "lang")
		}
		t.a2 = -1
		if i, ok := track(t.c.tracks, o.Lang2); ok && o.Lang2 != "" {
			t.a2 = i
		}
	}
	out := mixed{format: o.Format, second: o.Lang2 != ""}
	if out.format == FormatAuto {
		out.format = common(titles)
	}
	if o.Format == "" || !can { // as before: the first title's codecs, the others are left out
		return m.first(titles, asked, out)
	}
	video, audio, _ := strings.Cut(out.format, "/")
	var play []*mixTitle
	for _, t := range titles {
		if prepared.Can(t.c.video, trackCodecs(t, false), video, audio) {
			play = append(play, t)
		} else {
			t.c.Reason = "no_copy" // nothing makes its codecs the channel's
		}
	}
	out.second = out.second && audio != ""
	for _, t := range play {
		tracks := []int{t.a1}
		if out.second {
			if t.a2 < 0 || !prepared.Can(t.c.video, trackCodecs(t, true), video, audio) {
				t.twice(&out)
			}
			tracks = append(tracks, t.a2)
		}
		if audio == "" || len(t.c.tracks) == 0 {
			tracks = nil
		}
		same := t.c.video == video && (audio != "" || len(t.c.tracks) == 0)
		for _, i := range tracks {
			same = same && t.c.tracks[i].codec == audio
		}
		if same {
			t.c.Audio = wire(tracks)
			continue
		}
		key := CopyKey(video, audio, tracks)
		st := m.states[copyID{t.c.Row, key}]
		t.c.Want = &PlayoutCopyWant{Row: t.c.Row, FileID: t.c.FileID, Server: server, Key: key, Video: video, Audio: audio, Tracks: tracks, Ready: st.state == "ready"}
		t.c.CopyBytes = copyBytes(t.c, video, len(tracks))
		switch st.state {
		case "ready":
			t.c.Copy = key
			if st.ms > 0 {
				t.c.DurationMS = st.ms
			}
			if st.size > 0 {
				t.c.CopyBytes = st.size
			}
			if len(tracks) > 1 { // the copy has them in this order
				t.c.Audio = []int{0, 1}
			}
		case "failed":
			t.c.Reason = "copy_failed"
		case "no_room":
			t.c.Reason = "no_room"
		default:
			t.c.Reason, t.c.Percent = "preparing", st.percent
		}
	}
	return out
}

// twice lets a title without the second language carry its first track as the
// second one too.
func (t *mixTitle) twice(out *mixed) {
	t.a2 = t.a1
	t.c.Notes = append(t.c.Notes, "lang2")
	out.missing++
}

// first is the rule without a format: every title is compared with the
// first. asked is the format the channel has, when its server cannot prepare
// copies.
func (m playoutMix) first(titles []*mixTitle, asked string, out mixed) mixed {
	ref := ""
	if asked != "" { // what most have, not what comes first
		ref = out.format
	} else {
		out.format = ""
	}
	second := "" // the second track's codec: it is copied as it is too
	begun := false
	for _, t := range titles {
		if ref == "" {
			ref = t.formatOf()
		}
		if t.formatOf() != ref {
			t.c.Reason = "codec"
			if asked != "" {
				t.c.Reason = "old_server" // its server's agent makes no copies
			}
			continue
		}
		if len(t.c.tracks) == 0 {
			out.second = false // and so has none of the others
			continue
		}
		tracks := []int{t.a1}
		if out.second {
			if !begun {
				begun = true
				if t.a2 < 0 {
					t.twice(&out)
				}
				second = codecAt(t.c.tracks, t.a2)
			} else if codecAt(t.c.tracks, t.a2) != second {
				if codecAt(t.c.tracks, t.a1) != second {
					t.c.Reason = "codec"
					continue
				}
				t.twice(&out)
			}
			tracks = append(tracks, t.a2)
		}
		t.c.Audio = wire(tracks)
	}
	return out
}

// wire is how a file's tracks go to its server: nothing for the first track
// alone, which is what every server plays without being told.
func wire(tracks []int) []int {
	if len(tracks) == 0 || len(tracks) == 1 && tracks[0] == 0 {
		return nil
	}
	return tracks
}

func trackCodecs(t *mixTitle, second bool) []string {
	if len(t.c.tracks) == 0 {
		return nil
	}
	out := []string{t.c.tracks[t.a1].codec}
	if second && t.a2 >= 0 {
		out = append(out, t.c.tracks[t.a2].codec)
	}
	return out
}

// copyBytes is about what a prepared copy takes: the file's size when its
// picture is copied, else what H.264 of its size usually needs for its
// length, with the sound.
func copyBytes(c *playoutCopy, video string, tracks int) int64 {
	if c.video == video {
		return c.size
	}
	kbit := int64(1500)
	for _, x := range []struct{ h, kbit int64 }{{1800, 16000}, {1200, 9000}, {900, 5000}, {600, 2800}} {
		if int64(c.height) >= x.h {
			kbit = x.kbit
			break
		}
	}
	return c.DurationMS / 1000 * (kbit + int64(tracks)*192) * 1000 / 8
}

// ---- what the plan tells ---------------------------------------------------------------

// Wants are the prepared copies the channel needs, and how soon: on the
// server that should play it, and on the one that plays it now; there also
// the ones that play until a change of the format is through.
func (p *PlayoutPlan) Wants() []PlayoutCopyWant {
	var out []PlayoutCopyWant
	seen := map[copyID]bool{}
	add := func(w *PlayoutCopyWant, rank int) {
		if w != nil && !seen[copyID{w.Row, w.Key}] {
			seen[copyID{w.Row, w.Key}] = true
			x := *w
			x.Rank = rank
			out = append(out, x)
		}
	}
	// the list's order from what is on air
	from := 0
	p.Line.each(p.at, func(i int, _, _ time.Time) bool {
		if i >= 0 {
			from = p.Line.List[i].idx
		}
		return i < 0
	})
	each := func(files map[int]PlayoutFile) {
		for k := range p.Order {
			add(files[p.Order[(from+k)%len(p.Order)]].Want, k)
		}
	}
	add(p.leadWant(), 0)
	if p.Home != 0 {
		each(p.On(p.Home).target)
	}
	if p.Source != 0 {
		each(p.Files)
		each(p.target)
	}
	return out
}

// PlayoutFormatChoice is a format the channel could have, and what choosing
// it means on the server that should play the channel.
type PlayoutFormatChoice struct {
	Format    string `json:"format"`
	Titles    int    `json:"titles"`     // titles that have it already
	Copies    int    `json:"copies"`     // titles that get a prepared copy
	CopyBytes int64  `json:"copy_bytes"` // about what the copies take
	LeftOut   int    `json:"left_out"`   // titles no copy can be made of
}

// PlayoutMixInfo is what the editor shows about formats and languages.
type PlayoutMixInfo struct {
	Format  string                `json:"format"`  // the format in force ("": the first title's)
	Common  string                `json:"common"`  // the one most titles have
	Choices []PlayoutFormatChoice `json:"choices"` // the formats the titles have, the common one first
	// Copies of the chosen format: how many titles play as a copy, how many
	// of them wait for it, failed or find no room on the server, and about
	// how many bytes they take.
	Copies    int   `json:"copies"`
	Preparing int   `json:"preparing"`
	Failed    int   `json:"failed"`
	NoRoom    int   `json:"no_room"`
	CopyBytes int64 `json:"copy_bytes"`
	// Room is what the server gives the prepared copies of all channels, and
	// Used what they take there now (0: not reported).
	Room int64 `json:"room"`
	Used int64 `json:"used"`
	// Now is the format the channel plays in while it waits for the copies of
	// the chosen one ("first": the first title's); "": it plays as chosen.
	Now string `json:"now,omitempty"`
	// Second: a second track is carried; SecondMissing: titles that carry the
	// first one twice, as they have none in the second language.
	Second        bool          `json:"second"`
	SecondMissing int           `json:"second_missing"`
	Languages     []PlayoutLang `json:"languages"` // the sound languages of the titles
	Server        int           `json:"server"`    // the server that makes the copies
	CanCopy       bool          `json:"can_copy"`  // its agent makes copies
}

// PlayoutLang is a sound language and how many titles have a track in it.
type PlayoutLang struct {
	Lang   string `json:"lang"`
	Titles int    `json:"titles"`
}

// Mix tells what the plan's formats and languages are, on the server that
// should play the channel.
func (p *PlayoutPlan) Mix() PlayoutMixInfo {
	home := p
	if p.Home != 0 && p.Home != p.Source {
		home = p.On(p.Home)
	}
	info := PlayoutMixInfo{Format: home.chosen.format, Choices: []PlayoutFormatChoice{}, Languages: []PlayoutLang{}, Second: home.chosen.second,
		SecondMissing: home.chosen.missing, Server: home.Source, CanCopy: p.mix.can[home.Source]}
	if r, ok := p.mix.room[home.Source]; ok {
		info.Room, info.Used = r.room, r.used
	}
	if p.Waiting {
		if info.Now = p.Format; info.Now == "" {
			info.Now = "first"
		}
	}
	seen := map[copyID]bool{} // a title that is in the list twice has one copy
	for _, f := range home.target {
		if f.Want == nil || seen[copyID{f.Want.Row, f.Want.Key}] {
			continue
		}
		seen[copyID{f.Want.Row, f.Want.Key}] = true
		info.Copies++
		info.CopyBytes += f.CopyBytes
		switch f.Reason {
		case "preparing":
			info.Preparing++
		case "copy_failed":
			info.Failed++
		case "no_room":
			info.NoRoom++
		}
	}
	// the formats the titles have, each as if it were chosen
	as := p.mix.opts
	var titles []*mixTitle
	langs := map[string]int{}
	for pos, list := range p.copies {
		i := slices.IndexFunc(list, func(c playoutCopy) bool { return c.Server == home.Source })
		if i < 0 || !list[i].known || list[i].video == "" {
			continue
		}
		c := list[i]
		t := &mixTitle{pos: pos, c: &c}
		t.a1, _ = track(c.tracks, p.mix.opts.Lang)
		titles = append(titles, t)
		seen := map[string]bool{}
		for _, tr := range c.tracks {
			if tr.lang != "" && !seen[tr.lang] {
				seen[tr.lang] = true
				langs[tr.lang]++
			}
		}
	}
	sort.Slice(titles, func(i, j int) bool { return titles[i].pos < titles[j].pos })
	info.Common = common(titles)
	have := map[string]int{}
	for _, t := range titles {
		have[t.formatOf()]++
	}
	for f, n := range have {
		ch := PlayoutFormatChoice{Format: f, Titles: n}
		as.Format = f
		files, _ := playoutFiles(p.copies, p.listed, home.Source, true, p.mix, as)
		seen := map[copyID]bool{}
		for _, x := range files {
			switch {
			case x.Want != nil && seen[copyID{x.Want.Row, x.Want.Key}]:
			case x.Want != nil:
				seen[copyID{x.Want.Row, x.Want.Key}] = true
				ch.Copies++
				ch.CopyBytes += x.CopyBytes
			case x.Reason == "no_copy" || x.Reason == "old_server":
				ch.LeftOut++
			}
		}
		info.Choices = append(info.Choices, ch)
	}
	sort.Slice(info.Choices, func(i, j int) bool {
		a, b := info.Choices[i], info.Choices[j]
		if (a.Format == info.Common) != (b.Format == info.Common) {
			return a.Format == info.Common
		}
		if a.Titles != b.Titles {
			return a.Titles > b.Titles
		}
		return a.Format < b.Format
	})
	for l, n := range langs {
		info.Languages = append(info.Languages, PlayoutLang{l, n})
	}
	sort.Slice(info.Languages, func(i, j int) bool {
		a, b := info.Languages[i], info.Languages[j]
		if a.Titles != b.Titles {
			return a.Titles > b.Titles
		}
		return a.Lang < b.Lang
	})
	return info
}

// ---- shuffle ---------------------------------------------------------------------------

// shuffleRounds is how many rounds of a shuffled list are laid out before
// the orders repeat.
const shuffleRounds = 10

// shuffled lays the list out as several rounds, each with every title once
// in an order of its own. Where two rounds meet, also the last and the first,
// a title of the last third of one is not in the first third of the next: so
// at least a third of the titles play between two showings of the same one.
// The orders follow from the seed and the titles alone: the same after a
// restart, on every server and in the guide, and a title that joins or leaves
// moves the others as little as can be. Titles with a fixed time are not
// shuffled.
func shuffled(order []int, keys map[int]string, times map[int]PlayoutTime, seed int64) []int {
	var fixed, free []int
	for _, pos := range order {
		if times[pos].At != "" {
			fixed = append(fixed, pos)
		} else {
			free = append(free, pos)
		}
	}
	if len(free) < 3 {
		return order
	}
	rounds := min(shuffleRounds, max(1, (source.MaxPlayoutFiles-len(fixed))/len(free)))
	nth := map[string]int{} // the same title twice in the list: each its own place
	names := make([]string, len(free))
	for i, pos := range free {
		k := keys[pos]
		nth[k]++
		names[i] = k + "#" + strconv.Itoa(nth[k])
	}
	out := append(make([]int, 0, len(fixed)+rounds*len(free)), fixed...)
	var all [][]int
	for r := 0; r < rounds; r++ {
		idx := make([]int, len(free))
		rank := make([]uint64, len(free))
		for i := range free {
			idx[i] = i
			h := fnv.New64a()
			var b [16]byte
			binary.LittleEndian.PutUint64(b[:8], uint64(seed))
			binary.LittleEndian.PutUint64(b[8:], uint64(r))
			h.Write(b[:])
			h.Write([]byte(names[i]))
			rank[i] = h.Sum64()
		}
		sort.Slice(idx, func(a, b int) bool {
			if rank[idx[a]] != rank[idx[b]] {
				return rank[idx[a]] < rank[idx[b]]
			}
			return idx[a] < idx[b]
		})
		third := len(free) / 3
		if r > 0 { // not soon again
			prev := all[r-1]
			idx = front(idx, third, titlesAt(free, keys, prev[len(prev)-third:]), free, keys)
		}
		if r > 0 && r == rounds-1 { // the first round comes after it
			slices.Reverse(idx[third:])
			rest := front(idx[third:], third, titlesAt(free, keys, all[0][:third]), free, keys)
			slices.Reverse(rest)
			idx = append(idx[:third:third], rest...)
		}
		all = append(all, idx)
	}
	for _, idx := range all {
		for _, i := range idx {
			out = append(out, free[i])
		}
	}
	return out
}

// front puts the first n of idx whose title is not in avoid to the front; the
// order is kept otherwise.
func front(idx []int, n int, avoid map[string]bool, free []int, keys map[int]string) []int {
	head, rest := make([]int, 0, len(idx)), make([]int, 0, len(idx))
	for _, i := range idx {
		if len(head) < n && !avoid[keys[free[i]]] {
			head = append(head, i)
		} else {
			rest = append(rest, i)
		}
	}
	return append(head, rest...)
}

// titlesAt are the titles at these places.
func titlesAt(free []int, keys map[int]string, idx []int) map[string]bool {
	out := make(map[string]bool, len(idx))
	for _, i := range idx {
		out[keys[free[i]]] = true
	}
	return out
}

// ---- the copies the servers keep ------------------------------------------------------------

// SyncPlayoutCopies makes the table the copies the channels need: new ones
// wait, the ones no channel needs any more go.
func SyncPlayoutCopies(ctx context.Context, pool *pgxpool.Pool, wants []PlayoutCopyWant) error {
	rows, keys := make([]int64, len(wants)), make([]string, len(wants))
	for i, w := range wants {
		rows[i], keys[i] = w.Row, w.Key
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `DELETE FROM playout_copies c WHERE NOT EXISTS (
		SELECT 1 FROM unnest($1::bigint[], $2::text[]) AS w(file_id, key) WHERE w.file_id = c.file_id AND w.key = c.key)`, rows, keys); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO playout_copies (file_id, key)
		SELECT w.file_id, w.key FROM unnest($1::bigint[], $2::text[]) AS w(file_id, key)
		WHERE EXISTS (SELECT 1 FROM engine_vod_files f WHERE f.id = w.file_id)
		ON CONFLICT DO NOTHING`, rows, keys); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SetPlayoutCopy notes what a server says about a copy. noted false: it has
// no row, as no channel needs it (yet).
func SetPlayoutCopy(ctx context.Context, pool *pgxpool.Pool, row int64, key, state string, percent int, size, ms int64, why string) (noted bool, err error) {
	if r := []rune(why); len(r) > 500 {
		why = string(r[:500])
	}
	tag, err := pool.Exec(ctx, `UPDATE playout_copies c SET state = $3, percent = $4, size = $5, duration_ms = $6, error = $7, updated_at = now()
		WHERE c.file_id = $1 AND c.key = $2`, row, key, state, percent, size, ms, strings.ToValidUTF8(strings.ReplaceAll(why, "\x00", ""), ""))
	return err == nil && tag.RowsAffected() > 0, err
}

// PinPlayoutFormat makes the format most titles have the channel's own, for
// a channel that asked for it ("auto"): titles added later never change what
// the others play as, and no copy is made anew because of them.
func PinPlayoutFormat(ctx context.Context, pool *pgxpool.Pool, streamID int64, format string) error {
	if format == "" || format == FormatAuto || !ValidPlayoutFormat(format) {
		return nil
	}
	_, err := pool.Exec(ctx, `UPDATE playout_channels SET format = $2 WHERE stream_id = $1 AND format = $3`, streamID, format, FormatAuto)
	return err
}

// Chosen is the format the channel's settings mean on this server.
func (p *PlayoutPlan) Chosen() string { return p.chosen.format }

// Ready is how many titles can play as the channel's settings say.
func (p *PlayoutPlan) Ready() int { return plays(p.target) }

// Auto tells that the channel's format is still the one most titles have.
func (p *PlayoutPlan) Auto() bool { return p.mix.opts.Format == FormatAuto }
