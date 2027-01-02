package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	// a second one, carried when every title has it.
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
}

// mixTitle is a title whose file is on the server and known.
type mixTitle struct {
	pos int
	c   *playoutCopy
	a1  int // the track that plays
	a2  int // the second language's, -1: it has none
}

// mixed is what was decided for a server's list.
type mixed struct {
	format  string
	second  bool
	missing int
}

func loadPlayoutMix(ctx context.Context, pool *pgxpool.Pool) (playoutMix, error) {
	m := playoutMix{states: map[copyID]copyState{}, can: map[int]bool{}}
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
	rows, err = pool.Query(ctx, `SELECT id FROM engine_servers WHERE protocol >= $1`, PlayoutCopyProtocol)
	if err != nil {
		return m, err
	}
	var srv int
	_, err = pgx.ForEachRow(rows, []any{&srv}, func() error {
		m.can[srv] = true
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

// decide sets every title's file up for the server's list: what plays, as
// what, and why not.
func (m playoutMix) decide(titles []*mixTitle, server int) mixed {
	o := m.opts
	can := m.can[server]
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
		if i, ok := track(t.c.tracks, o.Lang2); ok && o.Lang2 != "" && o.Lang2 != o.Lang {
			t.a2 = i
		}
	}
	out := mixed{format: o.Format}
	if out.format == FormatAuto {
		out.format = common(titles)
	}
	if o.Format == "" || !can { // as before: the first title's codecs, the others are left out
		return m.first(titles, o, out, can)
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
	// the second language: only when every title that plays has it, and its track can get the channel's codec
	if o.Lang2 != "" && o.Lang2 != o.Lang && audio != "" {
		for _, t := range play {
			if t.a2 < 0 || !prepared.Can(t.c.video, trackCodecs(t, true), video, audio) {
				out.missing++
			}
		}
		out.second = out.missing == 0 && len(play) > 0
	}
	for _, t := range play {
		tracks := []int{t.a1}
		if out.second {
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
		default:
			t.c.Reason, t.c.Percent = "preparing", st.percent
		}
	}
	return out
}

// first is the rule without a format: every title is compared with the first.
func (m playoutMix) first(titles []*mixTitle, o PlayoutOptions, out mixed, can bool) mixed {
	var play []*mixTitle
	ref := ""
	if m.opts.Format != "" { // an older agent and a channel with a format: what most have, not what comes first
		ref = out.format
	}
	for _, t := range titles {
		if ref == "" {
			ref = t.formatOf()
		}
		if t.formatOf() != ref {
			t.c.Reason = "codec"
			if m.opts.Format != "" {
				t.c.Reason = "old_server" // its server's agent makes no copies
			}
			continue
		}
		play = append(play, t)
	}
	if m.opts.Format == "" {
		out.format = ""
	}
	if o.Lang2 != "" && o.Lang2 != o.Lang && can && len(play) > 0 {
		// the second track is copied as it is: every title's must have the first title's codec
		want := codecAt(play[0].c.tracks, play[0].a2)
		for _, t := range play {
			if t.a2 < 0 || t.c.tracks[t.a2].codec != want {
				out.missing++
			}
		}
		out.second = out.missing == 0
	}
	for _, t := range play {
		if len(t.c.tracks) == 0 {
			continue
		}
		tracks := []int{t.a1}
		if out.second {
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

// Wants are the prepared copies the channel needs: on the server that should
// play it, and on the one that plays it now.
func (p *PlayoutPlan) Wants() []PlayoutCopyWant {
	var out []PlayoutCopyWant
	seen := map[copyID]bool{}
	add := func(q *PlayoutPlan) {
		for _, f := range q.Files {
			if w := f.Want; w != nil && !seen[copyID{w.Row, w.Key}] {
				seen[copyID{w.Row, w.Key}] = true
				out = append(out, *w)
			}
		}
	}
	if p.Home != 0 {
		add(p.On(p.Home))
	}
	if p.Source != 0 && p.Source != p.Home {
		add(p)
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
	// Copies of the format in force: how many titles play as a copy, how
	// many of them wait for it or failed, and about how many bytes they take.
	Copies    int   `json:"copies"`
	Preparing int   `json:"preparing"`
	Failed    int   `json:"failed"`
	CopyBytes int64 `json:"copy_bytes"`
	// Second: the second language is carried; SecondMissing: titles without it.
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
	info := PlayoutMixInfo{Format: home.Format, Choices: []PlayoutFormatChoice{}, Languages: []PlayoutLang{}, Second: home.Second,
		SecondMissing: home.SecondMissing, Server: home.Source, CanCopy: p.mix.can[home.Source]}
	seen := map[copyID]bool{} // a title that is in the list twice has one copy
	for _, f := range home.Files {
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
		}
	}
	// the formats the titles have, each as if it were chosen
	as := p.mix
	as.opts.Format = FormatAuto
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
		as.opts.Format = f
		files, _ := playoutFiles(p.copies, p.Order, home.Source, true, as)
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
// in an order of its own, so that no title comes again before the others had
// their turn, and none twice in a row where two rounds meet. The orders
// follow from the seed and the titles alone: the same after a restart, on
// every server and in the guide, and a title that joins or leaves moves the
// others as little as can be. Titles with a fixed time are not shuffled.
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
		if r > 0 { // not the title the round before ended with
			if prev := all[r-1]; keys[free[prev[len(prev)-1]]] == keys[free[idx[0]]] {
				idx[0], idx[1] = idx[1], idx[0]
			}
		}
		all = append(all, idx)
	}
	if last := all[rounds-1]; keys[free[last[len(last)-1]]] == keys[free[all[0][0]]] { // where the last round meets the first
		n := len(last)
		last[n-1], last[n-2] = last[n-2], last[n-1]
	}
	for _, idx := range all {
		for _, i := range idx {
			out = append(out, free[i])
		}
	}
	return out
}

// ---- the guide stays where it is ----------------------------------------------------------

// PlayingTitle is one title of the list that plays, in its order.
type PlayingTitle struct {
	Key string `json:"k"`
	MS  int64  `json:"d"`
}

// Playing is the list as the plan's server plays it.
func (p *PlayoutPlan) Playing() []PlayingTitle {
	out := make([]PlayingTitle, 0, len(p.Order))
	for _, pos := range p.Order {
		if f := p.Files[pos]; f.Reason == "" && f.Row != 0 && len(out) < source.MaxPlayoutFiles {
			out = append(out, PlayingTitle{p.Keys[pos], f.DurationMS})
		}
	}
	return out
}

func playingSig(list []PlayingTitle) string {
	h := sha256.New()
	for _, t := range list {
		h.Write([]byte(t.Key))
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], uint64(t.MS))
		h.Write(b[:])
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Moved tells that the list that plays is another one than the guide was
// last anchored on.
func (p *PlayoutPlan) Moved() bool { return p.sig != playingSig(p.Playing()) }

// anchored is the epoch with which the list now goes on where the list
// before is at the time now: the title that plays stays where it is, and the
// ones after it follow from there. When that title is gone, the next one of
// the list before that is still there begins now. ok false: there is nothing
// to keep (one of the lists is empty, a length is not known, before the start).
func anchored(was, now []PlayingTitle, epoch, at time.Time) (time.Time, bool) {
	var cycle int64
	for _, t := range was {
		if t.MS <= 0 {
			return epoch, false
		}
		cycle += t.MS
	}
	for _, t := range now {
		if t.MS <= 0 {
			return epoch, false
		}
	}
	el := at.Sub(epoch).Milliseconds()
	if len(was) == 0 || len(now) == 0 || el < 0 {
		return epoch, false
	}
	off, i := el%cycle, 0
	for ; off >= was[i].MS; i++ {
		off -= was[i].MS
	}
	// a list names a title as often as it plays in a round (a shuffled one
	// once in each of its orders): the same one of these goes on
	find := func(at int) int {
		nth := 0
		for _, t := range was[:at] {
			if t.Key == was[at].Key {
				nth++
			}
		}
		k := -1
		for j, t := range now {
			if t.Key != was[at].Key {
				continue
			}
			if k = j; nth == 0 {
				break
			}
			nth--
		}
		return k
	}
	k := find(i)
	if k < 0 {
		off = 0
		for d := 1; d < len(was) && k < 0; d++ {
			k = find((i + d) % len(was))
		}
		if k < 0 {
			k = 0
		}
	}
	if off >= now[k].MS { // the title is shorter now (another file): the next one begins
		off, k = 0, (k+1)%len(now)
	}
	var before int64
	for _, t := range now[:k] {
		before += t.MS
	}
	return at.Add(-time.Duration(before+off) * time.Millisecond), true
}

// AnchorPlayout notes the list that plays now and, when it is another one
// than before, moves the loop's start so that the title on air goes on where
// it is and the guide after it is exact again: a title that joins, leaves or
// becomes ready never cuts the running one. A list with fixed times keeps its
// start (its table follows the clock). The plan gets the new start.
func AnchorPlayout(ctx context.Context, pool *pgxpool.Pool, streamID int64, p *PlayoutPlan, at time.Time) error {
	now := p.Playing()
	sig := playingSig(now)
	if sig == p.sig {
		return nil
	}
	epoch := p.Epoch
	if p.sig != "" && len(p.Times) == 0 {
		var raw []byte
		if err := pool.QueryRow(ctx, `SELECT playing FROM playout_channels WHERE stream_id = $1`, streamID).Scan(&raw); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		var was []PlayingTitle
		if len(raw) > 0 && json.Unmarshal(raw, &was) == nil {
			epoch, _ = anchored(was, now, p.Epoch, at)
		}
	}
	b, err := json.Marshal(now)
	if err != nil {
		return err
	}
	// only from the list it was computed from: a save in between starts over
	tag, err := pool.Exec(ctx, `UPDATE playout_channels SET epoch = $2, playing = $3, playing_sig = $4
		WHERE stream_id = $1 AND COALESCE(playing_sig, '') = $5 AND epoch = $6`, streamID, epoch, b, sig, p.sig, p.Epoch)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		p.Epoch, p.sig = epoch, sig
	}
	return nil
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

// SetPlayoutCopy notes what a server says about a copy. It tells whether the
// row changed in a way the lists follow (ready, or no longer).
func SetPlayoutCopy(ctx context.Context, pool *pgxpool.Pool, row int64, key, state string, percent int, size, ms int64, why string) (bool, error) {
	if len(why) > 500 {
		why = why[:500]
	}
	var was string
	err := pool.QueryRow(ctx, `WITH old AS (SELECT state FROM playout_copies WHERE file_id = $1 AND key = $2)
		UPDATE playout_copies c SET state = $3, percent = $4, size = $5, duration_ms = $6, error = $7, updated_at = now()
		FROM old WHERE c.file_id = $1 AND c.key = $2
			AND (c.state, c.percent, c.size, c.duration_ms, c.error) IS DISTINCT FROM ($3, $4, $5::bigint, $6::bigint, $7)
		RETURNING old.state`, row, key, state, percent, size, ms, why).Scan(&was)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && (was == "ready") != (state == "ready") || err == nil && (was == "failed") != (state == "failed"), err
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

// Auto tells that the channel's format is still the one most titles have.
func (p *PlayoutPlan) Auto() bool { return p.mix.opts.Format == FormatAuto }
