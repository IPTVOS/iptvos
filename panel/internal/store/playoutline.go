package store

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/jackc/pgx/v5/pgxpool"
)

// What a 24/7 channel plays when. The list a server plays, from which start,
// is a PlayoutLine; servers and guide get the same one. When the list changes
// (a title joins, leaves, gets its copy, gets a fixed time; another server
// takes over), the new line goes on from the title on air (PlayoutLine.then),
// and the panel notes it (AnchorPlayout), so that the next change can too.

// PlayingTitle is one title of the list that plays, in its order.
type PlayingTitle struct {
	Key string `json:"k"`
	MS  int64  `json:"d"`
	// The file that plays it: its row and id, the prepared copy, the tracks.
	Row  int64  `json:"r,omitempty"`
	File string `json:"f,omitempty"`
	Copy string `json:"c,omitempty"`
	Sel  []int  `json:"s,omitempty"`
	// Its fixed time, and whether it is its turn among those that share it.
	At   string `json:"a,omitempty"`
	Days int    `json:"w,omitempty"`
	Next bool   `json:"n,omitempty"`

	Pos int `json:"-"` // its position in the saved list
	idx int // its place in the plan's order
}

func (t PlayingTitle) dur() time.Duration { return time.Duration(t.MS) * time.Millisecond }

// sameFile: the two play the same bytes.
func (t PlayingTitle) sameFile(o PlayingTitle) bool {
	return t.Key == o.Key && t.Row == o.Row && t.Copy == o.Copy && t.MS == o.MS && slices.Equal(t.Sel, o.Sel)
}

// PlayoutLead is what was on air when the list changed: it plays to its end
// (or to a fixed time), and the list begins after it.
type PlayoutLead struct {
	PlayingTitle
	Start time.Time `json:"start"`
	Until time.Time `json:"until"`
}

// PlayoutPast is an airing from before the list changed.
type PlayoutPast struct {
	Key   string `json:"k"`
	Start int64  `json:"s"` // Unix milliseconds
	Stop  int64  `json:"e"`
}

// PlayoutLine is a list and when it plays.
type PlayoutLine struct {
	Epoch time.Time      `json:"-"` // playout_channels.epoch: the loop's, or the timetable's, start
	Zone  string         `json:"zone,omitempty"`
	List  []PlayingTitle `json:"list"`
	From  int            `json:"from,omitempty"` // with fixed times: the title the others begin with
	Lead  *PlayoutLead   `json:"lead,omitempty"`
	// Since is when the list became this one (zero: it always was): what
	// aired before is in Past.
	Since time.Time     `json:"since,omitzero"`
	Past  []PlayoutPast `json:"past,omitempty"`

	table *timetable.Table
	cycle int64
	read  bool
}

// Airing is one airing of a line.
type Airing struct {
	Pos         int    // the title's position in the saved list; -1: it is the lead, or aired before the list changed
	Key         string // the title
	Start, Stop time.Time
}

func (l *PlayoutLine) prepare() {
	if l.read {
		return
	}
	l.read = true
	timed := false
	for _, t := range l.List {
		if t.MS <= 0 {
			l.cycle = 0
			return
		}
		l.cycle += t.MS
		timed = timed || t.At != ""
	}
	if zone, err := time.LoadLocation(l.Zone); timed && l.Zone != "" && err == nil {
		l.table = timetable.NewFrom(l.Epoch, zone, l.titles(), l.From)
	}
}

func (l *PlayoutLine) titles() []timetable.Title {
	out := make([]timetable.Title, len(l.List))
	for i, t := range l.List {
		out[i] = timetable.Title{Dur: t.dur(), At: t.At, Days: uint8(t.Days), Next: t.Next}
	}
	return out
}

// Known: every title's length is known, so the line can be followed.
func (l *PlayoutLine) Known() bool {
	l.prepare()
	return l.cycle > 0
}

// at is the title on air at t: its number in the list, -1 for the lead, with
// its start and end. false: nothing is, or a length is not known.
func (l *PlayoutLine) at(t time.Time) (i int, start, end time.Time, ok bool) {
	if l.Lead != nil && t.Before(l.Lead.Until) {
		return -1, l.Lead.Start, l.Lead.Until, !t.Before(l.Lead.Start)
	}
	if !l.Known() || t.Before(l.Epoch) {
		return 0, t, t, false
	}
	if l.table != nil {
		s, ok := l.table.At(t)
		return s.Title, s.Start, s.End, ok
	}
	off := t.Sub(l.Epoch).Milliseconds() % l.cycle
	start = t.Add(-t.Sub(l.Epoch) % (time.Duration(l.cycle) * time.Millisecond))
	for i, x := range l.List {
		if off < x.MS {
			return i, start, start.Add(x.dur()), true
		}
		off -= x.MS
		start = start.Add(x.dur())
	}
	return 0, t, t, false
}

// each goes through the airings from t on, until yield says stop.
func (l *PlayoutLine) each(t time.Time, yield func(i int, start, end time.Time) bool) {
	for {
		i, start, end, ok := l.at(t)
		if !ok || !end.After(t) || !yield(i, start, end) {
			return
		}
		t = end
		if i < 0 || l.table != nil {
			continue
		}
		for ; ; t = end { // a loop: no need to look for each one's place
			i = (i + 1) % len(l.List)
			end = t.Add(l.List[i].dur())
			if !yield(i, t, end) {
				return
			}
		}
	}
}

// Airings are the airings that overlap [from, to), at most max of them. It
// works on a copy of the line: several requests may ask the same one.
func (l PlayoutLine) Airings(from, to time.Time, max int) []Airing {
	l.read, l.table, l.cycle = false, nil, 0
	var out []Airing
	for _, p := range l.Past {
		start, stop := time.UnixMilli(p.Start), time.UnixMilli(p.Stop)
		if len(out) < max && start.Before(to) && stop.After(from) {
			out = append(out, Airing{-1, p.Key, start, stop})
		}
	}
	t := from
	for _, begin := range []time.Time{l.Since, l.begins()} {
		if t.Before(begin) {
			t = begin
		}
	}
	if !t.Before(to) {
		return out
	}
	l.each(t, func(i int, start, end time.Time) bool {
		if !start.Before(to) || len(out) >= max {
			return false
		}
		a := Airing{-1, "", start, end}
		if i < 0 {
			a.Key = l.Lead.Key
		} else {
			a.Pos, a.Key = l.List[i].Pos, l.List[i].Key
		}
		out = append(out, a)
		return true
	})
	return out
}

func (l *PlayoutLine) begins() time.Time {
	if l.Lead != nil {
		return l.Lead.Start
	}
	return l.Epoch
}

// Keys are the titles that the line names and the list may not have: the
// lead and the past.
func (l *PlayoutLine) Keys() []string {
	var out []string
	if l.Lead != nil {
		out = append(out, l.Lead.Key)
	}
	for _, p := range l.Past {
		if !slices.Contains(out, p.Key) {
			out = append(out, p.Key)
		}
	}
	return out
}

// pastKept is how far back the guide keeps what aired before a change.
const pastKept = 7 * 24 * time.Hour

// then is the line of another list that takes the place of l at the time at:
// what is on air stays where it is, and what follows it follows on.
//
// here: the same server plays it on (else another one begins with its own
// file of the title, at the same place). leads: that server plays what is on
// air to its end, also when that is no longer in the list, and cuts it at a
// fixed time; an older one starts again with the new list.
func (l *PlayoutLine) then(list []PlayingTitle, zone string, here, leads bool, at time.Time) PlayoutLine {
	n := PlayoutLine{Epoch: l.Epoch, Zone: zone, List: list, Since: l.Since, Past: l.Past}
	i, start, _, ok := l.at(at)
	if !ok || !n.Known() {
		return n // nothing is on air, or nothing is known of the new list
	}
	var cur PlayingTitle
	if i < 0 {
		cur = l.Lead.PlayingTitle
	} else {
		cur = l.List[i]
	}
	timed := n.table != nil
	n.read, n.table, n.cycle = false, nil, 0 // the start is another one below
	places := map[string][]int{}
	for j, t := range list {
		places[t.Key] = append(places[t.Key], j)
	}
	// a list names a title as often as it plays in a round (a shuffled one
	// once in each of its orders): the same one of these goes on
	find := func(i int, key string) int {
		where := places[key]
		if len(where) == 0 {
			return -1
		}
		nth := 0
		for _, t := range l.List[:max(i, 0)] {
			if t.Key == key {
				nth++
			}
		}
		return where[min(nth, len(where)-1)]
	}
	k := find(i, cur.Key)
	// what the list before would have played next, and whose turn it would be
	follows, turn := -1, map[string]string{}
	days := at.Add(8 * 24 * time.Hour)
	steps := 0
	l.each(at, func(j int, s, _ time.Time) bool {
		if steps++; steps > 1 && j >= 0 {
			t := l.List[j]
			if t.At != "" {
				if g := t.At + "/" + strconv.Itoa(t.Days); turn[g] == "" && len(places[t.Key]) > 0 {
					turn[g] = t.Key
				}
			}
			if follows < 0 {
				if x := find(j, t.Key); x >= 0 && (!timed || list[x].At == "") {
					follows = x
				}
			}
		}
		if l.table == nil { // one round
			return follows < 0 && steps <= len(l.List)+1
		}
		return s.Before(days) && steps < 20000
	})
	if k >= 0 && !(timed && list[k].At != "") && (l.Lead == nil || i >= 0) && l.table == nil {
		follows = (k + 1) % len(list) // right after it, also when that one is new
	}
	if follows < 0 {
		follows = max(k, 0)
		if k >= 0 {
			follows = (k + 1) % len(list)
		}
	}
	before := func(j int) time.Duration {
		var ms int64
		for _, t := range list[:j] {
			ms += t.MS
		}
		return time.Duration(ms) * time.Millisecond
	}
	full := start.Add(cur.dur())
	n.Since = start
	lead := func(until time.Time) {
		n.Lead = &PlayoutLead{PlayingTitle: cur, Start: start, Until: until}
		n.Lead.At, n.Lead.Days, n.Lead.Next = "", 0, false
	}
	switch {
	case timed:
		for j := range list {
			if t := &list[j]; t.At != "" {
				t.Next = turn[t.At+"/"+strconv.Itoa(t.Days)] == t.Key
			}
		}
		switch {
		case leads && (here || k >= 0):
			if !here { // the same title, the file there
				cur = list[k]
				full = start.Add(cur.dur())
			}
			until := full
			zone, _ := time.LoadLocation(n.Zone)
			if f, ok := timetable.Fixed(at, zone, n.titles()); ok && f.Before(until) {
				until = f
			}
			if until.After(at) {
				lead(until)
				n.Epoch = until
			} else {
				n.Epoch, n.Since = at, at
			}
			if n.From = follows; k >= 0 && list[k].At == "" && until.Before(full) {
				n.From = k // cut off: it plays from its start later, like any other
			}
		case here && k < 0:
			n.Epoch, n.Since, n.From = at, at, follows
		default:
			n.Epoch, n.From = start, follows
			if k >= 0 && list[k].At == "" {
				n.From = k
			} else if k >= 0 { // it is on air at its fixed time: so it is its turn
				for j := range list {
					if t := &list[j]; t.At == list[k].At && t.Days == list[k].Days {
						t.Next = t.Key == cur.Key
					}
				}
			}
		}
	case k >= 0 && (!here || !leads || list[k].sameFile(cur)):
		n.Epoch = start.Add(-before(k))
	case !here:
		n.Epoch = start.Add(-before(follows))
	case leads && full.After(at):
		lead(full)
		n.Epoch = full.Add(-before(follows))
	default:
		n.Epoch, n.Since = at.Add(-before(follows)), at
	}
	// what aired until now stays in the guide
	oldest := at.Add(-pastKept)
	n.Past = slices.DeleteFunc(slices.Clone(l.Past), func(p PlayoutPast) bool { return p.Stop <= oldest.UnixMilli() })
	from := oldest
	for _, t := range []time.Time{l.Since, l.begins()} {
		if from.Before(t) {
			from = t
		}
	}
	if from.Before(n.Since) {
		l.each(from, func(j int, s, e time.Time) bool {
			if !s.Before(n.Since) || len(n.Past) >= 5000 {
				return false
			}
			key := cur.Key
			if j >= 0 {
				key = l.List[j].Key
			} else {
				key = l.Lead.Key
			}
			if e.After(n.Since) {
				e = n.Since
			}
			n.Past = append(n.Past, PlayoutPast{key, s.UnixMilli(), e.UnixMilli()})
			return true
		})
	}
	return n
}

// ---- what the panel notes -------------------------------------------------------------------

// playedAs is how a channel's titles play: the format and the languages.
type playedAs struct {
	Format string `json:"format"`
	Lang   string `json:"lang"`
	Lang2  string `json:"lang2"`
}

func (a playedAs) options() PlayoutOptions {
	return PlayoutOptions{Format: a.Format, Lang: a.Lang, Lang2: a.Lang2}
}

// playoutState is what the channel played when it was last looked at
// (playout_channels.playing).
type playoutState struct {
	Server int      `json:"server"`
	As     playedAs `json:"as"`
	Played bool     `json:"played"` // it has had a title on air
	PlayoutLine
}

// sig names what a server plays, whatever its start.
func (s *playoutState) sig() string {
	h := sha256.New()
	num := func(v int64) {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], uint64(v))
		h.Write(b[:])
	}
	str := func(v string) { num(int64(len(v))); h.Write([]byte(v)) }
	num(int64(s.Server))
	str(s.As.Format)
	str(s.As.Lang)
	str(s.As.Lang2)
	str(s.Zone)
	for _, t := range s.List {
		str(t.Key)
		num(t.MS)
		num(t.Row)
		str(t.Copy)
		for _, x := range t.Sel {
			num(int64(x) + 1)
		}
		str(t.At)
		num(int64(t.Days))
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// playing is the list as the plan's server plays it.
func (p *PlayoutPlan) playing() []PlayingTitle {
	out := make([]PlayingTitle, 0, len(p.Order))
	for idx, pos := range p.Order {
		if f := p.Files[pos]; f.Reason == "" && f.Row != 0 && len(out) < source.MaxPlayoutFiles {
			out = append(out, PlayingTitle{Key: p.Keys[pos], MS: f.DurationMS, Row: f.Row, File: f.FileID, Copy: f.Copy, Sel: f.Audio,
				At: p.Times[pos].At, Days: p.Times[pos].Days, Pos: pos, idx: idx})
		}
	}
	return out
}

// follow works out the plan's line: the one that was noted, while the list is
// the same, else the one that goes on from it.
func (p *PlayoutPlan) follow() {
	now := playoutState{Server: p.Source, As: p.as, Played: p.state.Played}
	now.List, now.Zone = p.playing(), p.Zone
	now.Played = now.Played || len(now.List) > 0
	p.now, p.sig = now, now.sig()
	if p.sig == p.noted {
		for i := range now.List {
			now.List[i].Next = p.state.List[i].Next
		}
		p.Line = PlayoutLine{Epoch: p.state.Epoch, Zone: p.Zone, List: now.List, From: p.state.From, Lead: p.state.Lead, Since: p.state.Since, Past: p.state.Past}
	} else {
		p.Line = p.state.then(now.List, p.Zone, p.state.Server == p.Source, p.mix.can[p.Source], p.at)
	}
	p.Epoch = p.Line.Epoch
}

// Moved tells that what plays is something else than was last noted.
func (p *PlayoutPlan) Moved() bool { return p.sig != p.noted }

// AnchorPlayout notes what the channel plays now, and since when, when that
// is something else than before.
func AnchorPlayout(ctx context.Context, pool *pgxpool.Pool, streamID int64, p *PlayoutPlan) error {
	if !p.Moved() {
		return nil
	}
	st := p.now
	st.PlayoutLine = p.Line
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	// only from what it was worked out from: a save in between is looked at next time
	tag, err := pool.Exec(ctx, `UPDATE playout_channels SET epoch = $2, playing = $3, playing_sig = $4
		WHERE stream_id = $1 AND COALESCE(playing_sig, '') = $5 AND epoch = $6`, streamID, p.Line.Epoch, b, p.sig, p.noted, p.state.Epoch)
	if err == nil && tag.RowsAffected() > 0 {
		p.noted, p.state = p.sig, st
	}
	return err
}

// Until is when the line has to be looked at again though nothing was
// changed: the end of what is on air (zero: nothing is).
func (p *PlayoutPlan) Until() time.Time {
	if _, _, end, ok := p.Line.at(p.at); ok {
		return end
	}
	return time.Time{}
}

// leadWant is the prepared copy the title before the list plays as.
func (p *PlayoutPlan) leadWant() *PlayoutCopyWant {
	l := p.Line.Lead
	if l == nil || l.Copy == "" || !p.at.Before(l.Until) {
		return nil
	}
	part := strings.Split(l.Copy, "-")
	if len(part) != 3 {
		return nil
	}
	w := &PlayoutCopyWant{Row: l.Row, FileID: l.File, Server: p.Source, Key: l.Copy, Video: part[0], Audio: part[1], Ready: true}
	for _, t := range strings.Split(part[2], "+") {
		if n, err := strconv.Atoi(t); err == nil {
			w.Tracks = append(w.Tracks, n)
		}
	}
	return w
}
