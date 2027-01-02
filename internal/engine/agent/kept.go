package agent

// The answers an update leaves in the old process. A viewer's TLS connection
// cannot go to another process, and a film or a recording is read by the
// process that began to send it. So the old process stays until these
// answers end by themselves, at most UpgradeKeep:
//
//   - A live channel's viewers, and the servers that read it over TLS, go on
//     reading the old channel's buffer. The new process sends its channel's
//     output to that buffer over a local socket, once per channel however
//     many read it (channel/feed.go).
//   - Films, catch-up and the Minute Delay are read from the disk. The Minute
//     Delay ends with what was recorded before the update.
//
// The new process alone talks to Main. For every kept answer it holds a
// stand-in, which counts like the viewer itself: the session, the channel's
// viewers, the provider connection of a film. When the stand-in ends (a kick,
// a revocation, an expired line, the same session on a new connection) the
// answer in the old process ends. Both sides tell each other over one more
// local socket (keptLink). When that socket closes the other process is gone:
// the old one then ends its answers at once and exits.
//
// With another update the process between them closes the socket to the
// oldest one: there are never more than two that stay.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

const (
	// UpgradeKeep is the longest an old process stays for its viewers.
	UpgradeKeep = time.Hour
	// UpgradeLinger is how long it lets any other request finish.
	UpgradeLinger = 60 * time.Second
	// keptSpread is the time over which the last viewers are ended, so that
	// their players do not all come back at once; when memory is short it is
	// keptSpreadShort.
	keptSpread      = 30 * time.Second
	keptSpreadShort = 5 * time.Second
	// keptHard is how long after its time the old process waits for an answer
	// that does not end when it is told to.
	keptHard = 10 * time.Second
	// keptTell is how often the old process tells what it sent.
	keptTell = time.Second
)

// CapViewers is the capability to stand in for the viewers that stay.
const CapViewers = "viewers"

// The kinds of a kept answer.
const (
	keptLive    = "live"
	keptRelay   = "relay"   // another server reads the channel
	keptArchive = "archive" // catch-up and the Minute Delay
	keptFilm    = "film"
	keptForward = "forward" // a proxy server passes another server's answer on
	keptFeed    = "feed"    // what feeds the process before; no other process hears of it
)

// keptView is a kept answer as the new process gets it.
type keptView struct {
	ID      uint64 `json:"id"`
	Kind    string `json:"kind"`
	Channel string `json:"channel,omitempty"`
	SID     string `json:"sid,omitempty"`
	Num     uint64 `json:"num,omitempty"`
	IP      string `json:"ip,omitempty"`
	Holder  string `json:"holder,omitempty"` // a film's provider connection
	Mark    string `json:"mark,omitempty"`   // the invisible mark in force (markState)
}

func (v keptView) pass() playPass {
	ip, _ := netip.ParseAddr(v.IP)
	return playPass{sid: v.SID, num: v.Num, ip: ip}
}

// keptAnswer is an answer that ends in this process.
type keptAnswer struct {
	keptView
	a     *Agent
	ch    *channel.Channel // whose buffer it reads; nil: none
	end   func()
	late  bool     // it began after the update: nobody stands in for it
	more  []func() // more to release with it (goBack)
	out   atomic.Int64
	skips atomic.Int64
}

// sent counts bytes that went out (k may be nil).
func (k *keptAnswer) sent(n int) {
	if k != nil {
		k.out.Add(int64(n))
	}
}

func (k *keptAnswer) skipped(n int) {
	if k != nil {
		k.skips.Store(int64(n))
	}
}

// answers are the kept answers: of this process, and the stand-ins for those
// of the process before.
type answers struct {
	mu   sync.Mutex
	next uint64
	all  map[uint64]*keptAnswer
	// reads counts per channel what reads its buffer beyond the channel's end;
	// feeds are the sockets the next process feeds the halted ones with
	reads map[*channel.Channel]int
	feeds map[*channel.Channel]*keptFeeder
	backs int // failed updates in a row that left a halted channel with viewers

	away  bool             // the update took the list: gone and last count
	gone  []uint64         // ended since, the next process does not know yet
	last  map[uint64]int64 // what those sent after the last message
	wake  chan struct{}    // a kept answer ended (Stay)
	tell  chan struct{}    // the same, for the link
	until time.Time
	link  *keptLink   // to the next process; nil: nobody stayed
	older *standIns   // for the process before; nil: none
	short func() bool // tests: memShort
}

// keptFeeder is the old process's end of a halted channel's feed.
type keptFeeder struct {
	conn net.Conn
	on   bool // it is read (startFeeds)
}

// maxBacks is how many failed updates in a row a viewer stays through: each
// one leaves a halted channel's buffer in memory between it and the channel
// that runs.
const maxBacks = 3

// keepAnswer notes an answer that an update leaves here; end ends it. ch is
// the channel whose buffer it reads (nil: none). The caller calls drop.
func (a *Agent) keepAnswer(v keptView, ch *channel.Channel, end func()) *keptAnswer {
	s := &a.kept
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.all == nil {
		s.all, s.reads, s.wake = map[uint64]*keptAnswer{}, map[*channel.Channel]int{}, make(chan struct{}, 1)
		s.last, s.tell = map[uint64]int64{}, make(chan struct{}, 1)
	}
	s.next++
	v.ID = s.next
	k := &keptAnswer{keptView: v, a: a, ch: ch, end: end, late: s.away}
	s.all[v.ID] = k
	if ch != nil {
		s.reads[ch]++
	}
	return k
}

// drop: the answer is over (k may be nil).
func (k *keptAnswer) drop() {
	if k == nil {
		return
	}
	s := &k.a.kept
	s.mu.Lock()
	delete(s.all, k.ID)
	if s.away && !k.late && k.Kind != keptFeed {
		s.gone = append(s.gone, k.ID)
		s.last[k.ID] = k.out.Load()
	}
	for _, c := range []chan struct{}{s.wake, s.tell} {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	more := k.more
	s.mu.Unlock()
	for _, f := range more {
		f()
	}
	s.unread(k.ch)
}

// unread: one reader less; a halted channel's buffer goes with its last one.
func (s *answers) unread(ch *channel.Channel) {
	if ch == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads[ch]--; s.reads[ch] > 0 {
		return
	}
	delete(s.reads, ch)
	if f := s.feeds[ch]; f != nil {
		delete(s.feeds, ch)
		f.conn.Close() // its reader closes the buffer
	}
}

// markState names the invisible mark in force on channel id ("": none).
func (a *Agent) markState(id string) string {
	st, on := a.markOn(id)
	if !on {
		return ""
	}
	sum := sha256.Sum256(st.key)
	return hex.EncodeToString(sum[:8])
}

// memEvery is how often the old process looks at the machine's memory
// (tests: shorter).
var memEvery = 10 * time.Second

// memShort: new channels would be refused because of the machine's memory
// (package admission). The old process's viewers must not be the reason.
func (a *Agent) memShort() bool {
	if a.kept.short != nil {
		return a.kept.short()
	}
	return a.adm.MemoryShort()
}

// keptStay is what the next process needs to know of the ones that stay.
type keptStay struct {
	PID     int        `json:"pid"`
	Until   time.Time  `json:"until"`
	Answers []keptView `json:"answers"`
}

// leave takes the list of the kept answers for the next process.
func (a *Agent) leave(keep time.Duration) *keptStay {
	s := &a.kept
	s.mu.Lock()
	defer s.mu.Unlock()
	s.away, s.gone, s.until = true, nil, time.Now().Add(keep)
	clear(s.last)
	st := &keptStay{PID: os.Getpid(), Until: s.until}
	for _, k := range s.all {
		if k.Kind == keptFeed {
			continue
		}
		v := k.keptView
		k.out.Store(0) // the session's count so far goes with the session
		v.Mark = a.markState(v.Channel)
		if v.Kind == keptFilm {
			v.Holder = a.remoteHolder(v.SID)
		}
		st.Answers = append(st.Answers, v)
	}
	if len(st.Answers) == 0 {
		return nil
	}
	return st
}

// stayConns makes the local sockets to the next process: the link, when st
// names answers that stay, and one for each halted channel somebody still
// reads. Without a reader a buffer closes.
func (a *Agent) stayConns(st *keptStay, chs []*channel.Channel) (theirs []upgrade.HandedConn) {
	s := &a.kept
	if st != nil {
		mine, other, err := localPair()
		if err != nil {
			a.log.Warn("upgrade: viewers over TLS not kept", "err", err)
			s.endAll(0, nil)
		} else {
			theirs = append(theirs, upgrade.HandedConn{Meta: connMeta{Link: true}.json(), File: other})
			s.mu.Lock()
			s.link = &keptLink{conn: mine, gone: make(chan struct{})}
			s.mu.Unlock()
		}
	}
	for _, ch := range chs {
		s.mu.Lock()
		read := s.reads[ch] > 0
		s.mu.Unlock()
		if !read {
			ch.CloseBuffer()
			continue
		}
		mine, other, err := localPair()
		if err != nil {
			ch.CloseBuffer() // its viewers reconnect
			a.log.Warn("upgrade: viewers over TLS not kept", "channel", ch.Config().ID, "err", err)
			continue
		}
		theirs = append(theirs, upgrade.HandedConn{Meta: connMeta{Feed: ch.Config().ID}.json(), File: other})
		s.mu.Lock()
		if s.feeds == nil {
			s.feeds = map[*channel.Channel]*keptFeeder{}
		}
		if s.reads[ch] > 0 {
			s.feeds[ch] = &keptFeeder{conn: mine}
			mine = nil
		}
		s.mu.Unlock()
		if mine != nil { // the last one left just now
			mine.Close()
			ch.CloseBuffer()
		}
	}
	return theirs
}

// goBack makes the channels that run again after a failed update feed the
// halted ones, whose viewers never noticed.
func (a *Agent) goBack() {
	s := &a.kept
	s.mu.Lock()
	if s.link != nil {
		s.link.conn.Close()
	}
	s.away, s.gone, s.link = false, nil, nil
	clear(s.last)
	for _, k := range s.all {
		k.late = false // the next update takes it along like the others
	}
	var halted []*channel.Channel // by this update; an earlier one's go on being fed
	for ch, f := range s.feeds {
		if !f.on {
			f.conn.Close()
			delete(s.feeds, ch)
			halted = append(halted, ch)
		}
	}
	if s.backs++; len(halted) == 0 {
		s.backs = 0
	}
	tooOften := s.backs > maxBacks
	older := s.older
	s.mu.Unlock()
	for _, old := range halted {
		id := old.Config().ID
		ch, err := a.channel(id)
		if err != nil || tooOften {
			old.CloseBuffer()
			continue
		}
		mine, other, err := localPair()
		if err != nil {
			old.CloseBuffer()
			continue
		}
		from, err := net.FileConn(other)
		other.Close()
		if err != nil {
			mine.Close()
			old.CloseBuffer()
			continue
		}
		s.mu.Lock()
		if s.reads[old] > 0 {
			s.feeds[old], mine = &keptFeeder{conn: mine}, nil
		}
		for _, k := range s.all { // they count on the channel that runs
			if (k.Kind == keptLive || k.Kind == keptRelay) && k.Channel == id {
				k.more = append(k.more, ch.AddViewer())
			}
		}
		s.mu.Unlock()
		if mine != nil { // the last one left just now
			mine.Close()
			old.CloseBuffer()
		}
		older.recount(id, ch)
		go a.feedFrom(ch, from)
	}
	a.startFeeds()
}

// recount counts the stand-ins on channel id's new run.
func (o *standIns) recount(id string, ch *channel.Channel) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, in := range o.all {
		if (in.Kind == keptLive || in.Kind == keptRelay) && in.Channel == id {
			in.more = append(in.more, ch.AddViewer())
		}
	}
}

// localPair is a local socket: this process's end, and the other as a file.
func localPair() (net.Conn, *os.File, error) {
	a, b, err := upgrade.Pair()
	if err != nil {
		return nil, nil, err
	}
	c, err := net.FileConn(a)
	a.Close()
	if err != nil {
		b.Close()
		return nil, nil, err
	}
	return c, b, nil
}

// startFeeds reads what the next process sends for the halted channels.
func (a *Agent) startFeeds() {
	s := &a.kept
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch, f := range s.feeds {
		if f.on {
			continue
		}
		f.on = true
		go func() {
			_ = ch.Feed(f.conn)
			f.conn.Close()
			ch.CloseBuffer() // nobody feeds it any more: its viewers come back
		}()
	}
}

// HandedOver is called when the next process serves: this one only finishes
// what stays (Stay).
func (a *Agent) HandedOver() {
	s := &a.kept
	s.mu.Lock()
	older, link := s.older, s.link
	s.older = nil
	s.mu.Unlock()
	older.close() // the process before this one ends its viewers now
	a.past.finish()
	a.ingest.Close()
	a.startFeeds()
	if link != nil {
		go link.run(a)
	}
}

// Stay serves the kept answers until they have ended by themselves, the time
// is over, the machine is short of memory, the next process is gone or stop
// is closed. now: nothing else may finish either.
func (a *Agent) Stay(stop <-chan struct{}) (now bool) {
	s := &a.kept
	s.mu.Lock()
	link, until, wake, away := s.link, s.until, s.wake, s.away
	s.mu.Unlock()
	if !away { // the next process cannot stand in for them
		return false
	}
	var gone <-chan struct{}
	if link != nil {
		gone = link.gone
	}
	over := time.NewTimer(time.Until(until) - min(keptSpread, time.Until(until)/2))
	defer over.Stop()
	look := time.NewTicker(memEvery)
	defer look.Stop()
	late := time.NewTimer(UpgradeLinger)
	defer late.Stop()
	hard := time.NewTimer(time.Until(until) + keptHard) // whatever happens
	defer hard.Stop()
	if n := s.count(); n > 0 {
		a.log.Info("upgrade: viewers stay with this process until they leave", "answers", n, "until", until)
	}
	for s.count() > 0 {
		select {
		case <-wake:
		case <-late.C:
			s.endAll(0, func(k *keptAnswer) bool { return k.late })
		case <-stop:
			s.endAll(0, nil)
			return true
		case <-gone:
			a.log.Info("upgrade: the new process is gone or was replaced: the viewers left here come back", "answers", s.count())
			s.endAll(0, nil)
			return true
		case <-over.C:
			a.log.Info("upgrade: the time is over: the viewers left here come back", "answers", s.count())
			s.endAll(min(keptSpread, time.Until(until)), nil)
		case <-hard.C:
			a.log.Warn("upgrade: answers that do not end are cut off", "answers", s.count())
			return true
		case <-look.C:
			if a.memShort() {
				a.log.Warn("upgrade: little memory: the viewers left here come back", "answers", s.count())
				s.endAll(keptSpreadShort, nil)
				look.Stop()
			}
		}
	}
	return false
}

func (s *answers) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.all)
}

// endAll ends the kept answers that is names (nil: all), spread over d.
func (s *answers) endAll(d time.Duration, is func(*keptAnswer) bool) {
	s.mu.Lock()
	var list []*keptAnswer
	for _, k := range s.all {
		if is == nil || is(k) {
			list = append(list, k)
		}
	}
	s.mu.Unlock()
	for i, k := range list {
		if at := d * time.Duration(i) / time.Duration(len(list)); at > 0 {
			time.AfterFunc(at, k.end)
		} else {
			k.end()
		}
	}
}

// --- the link ---

// keptSays is a message on the link, in both directions.
type keptSays struct {
	Gone  []uint64          `json:"gone,omitempty"`  // old to new: answers that ended
	Out   map[uint64]int64  `json:"out,omitempty"`   // bytes sent since the last message
	Skips map[uint64]int64  `json:"skips,omitempty"` // how often an answer lost a piece so far
	Parts map[string]uint64 `json:"parts,omitempty"` // a session's parts of its film's file so far
	// how well each channel viewer keeps up now (viewquality.go)
	Quality map[uint64]keptQuality `json:"quality,omitempty"`
	End     []uint64               `json:"end,omitempty"` // new to old: end these
}

// keptLink is the old process's end.
type keptLink struct {
	conn net.Conn
	gone chan struct{} // closed when the other end is
}

func (l *keptLink) run(a *Agent) {
	s := &a.kept
	go func() {
		defer close(l.gone)
		for dec := json.NewDecoder(l.conn); ; {
			var m keptSays
			if dec.Decode(&m) != nil {
				return
			}
			for _, id := range m.End {
				s.mu.Lock()
				k := s.all[id]
				s.mu.Unlock()
				if k != nil {
					k.end()
				}
			}
		}
	}()
	t := time.NewTicker(keptTell)
	defer t.Stop()
	enc := json.NewEncoder(l.conn)
	skips := map[uint64]int64{}
	for {
		m := keptSays{Out: map[uint64]int64{}, Skips: map[uint64]int64{}, Parts: map[string]uint64{}, Quality: map[uint64]keptQuality{}}
		s.mu.Lock()
		m.Gone, s.gone = s.gone, nil
		for id, n := range s.last {
			if n > 0 {
				m.Out[id] = n
			}
			delete(s.last, id)
			delete(skips, id)
		}
		tell := s.tell
		for id, k := range s.all {
			if k.late {
				continue
			}
			if n := k.out.Swap(0); n > 0 {
				m.Out[id] = n
			}
			if n := k.skips.Load(); n != skips[id] {
				m.Skips[id], skips[id] = n, n
			}
			if k.Kind == keptLive && a.lb != nil {
				rs := uplink.ReportSession{Session: k.SID}
				a.lb.qualityReport(&rs)
				m.Quality[id] = keptQuality{rs.LagMS, rs.StartMS, rs.NeedBytes}
			}
			if k.Kind == keptFilm && a.lb != nil {
				if p, ok := a.lb.parts.Load(k.SID); ok {
					m.Parts[k.SID] = p.(*atomic.Uint64).Load()
				}
			}
		}
		s.mu.Unlock()
		if len(m.Gone)+len(m.Out)+len(m.Skips)+len(m.Parts)+len(m.Quality) > 0 {
			_ = l.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if enc.Encode(m) != nil {
				l.conn.Close()
				return
			}
		}
		select {
		case <-l.gone:
			return
		case <-tell:
		case <-t.C:
		}
	}
}

// --- the new process's side ---

// standIns are the stand-ins for the answers the process before still sends.
type standIns struct {
	a     *Agent
	pid   int
	since time.Time
	until time.Time
	conn  net.Conn
	done  chan struct{} // closed when the old process is gone

	mu  sync.Mutex
	all map[uint64]*standIn
	wmu sync.Mutex // one message at a time
}

type standIn struct {
	keptView
	end  func()   // as if the viewer's connection ended
	more []func() // more to release with it (recount)
}

func (in *standIn) leave() {
	in.end()
	for _, f := range in.more {
		f()
	}
}

// count is how many answers stay (st may be nil).
func (st *keptStay) count() int {
	if st == nil {
		return 0
	}
	return len(st.Answers)
}

// takeKept stands in for the answers the old process keeps and feeds its
// halted channels.
func (a *Agent) takeKept(st *keptStay, link *os.File, feeds []upgrade.HandedConn) {
	if link != nil {
		conn, err := net.FileConn(link)
		link.Close()
		switch {
		case err != nil:
		case st == nil:
			conn.Close()
		default:
			a.standFor(st, conn)
		}
	}
	for _, f := range feeds {
		var m connMeta
		_ = json.Unmarshal(f.Meta, &m)
		conn, err := net.FileConn(f.File)
		f.File.Close()
		if err == nil {
			go a.feedOlder(m.Feed, conn)
		}
	}
}

// standFor makes the stand-ins for st's answers.
func (a *Agent) standFor(st *keptStay, conn net.Conn) {
	o := &standIns{a: a, pid: st.PID, since: time.Now(), until: st.Until, conn: conn, done: make(chan struct{}), all: map[uint64]*standIn{}}
	o.mu.Lock()
	for _, v := range st.Answers {
		ctx, leave, ok := a.standIn(v)
		if !ok {
			go o.says(v.ID)
			continue
		}
		in := &standIn{keptView: v, end: leave}
		o.all[v.ID] = in
		context.AfterFunc(ctx, func() { o.drop(v.ID, true) })
	}
	o.mu.Unlock()
	a.kept.mu.Lock()
	a.kept.older = o
	a.kept.mu.Unlock()
	go o.run()
	go o.watchMarks()
}

// standIn counts answer v here as if this process sent it; ctx ends when the
// viewer has to go. leave ends the counting, and ctx.
func (a *Agent) standIn(v keptView) (ctx context.Context, leave func(), ok bool) {
	ctx, cancel := context.WithCancel(a.ctx)
	undo := []func(){cancel}
	leave = func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	if a.lb != nil && v.SID != "" {
		p := v.pass()
		if _, live := a.lb.sess.Touch(p.sid, p.num, p.ip); !live {
			cancel()
			return nil, nil, false
		}
		var end func()
		if v.Kind == keptFilm {
			ctx, end = a.filmHold(ctx, p.sid, p.num, p.ip, false, func() {})
		} else {
			ctx, end = a.lb.hold(ctx, p)
			undo = append(undo, func() { a.lb.keptq.Delete(p.sid) })
		}
		undo = append(undo, end)
	}
	switch v.Kind {
	case keptLive, keptRelay:
		ch, err := a.channel(v.Channel)
		if err != nil {
			leave()
			return nil, nil, false
		}
		undo = append(undo, ch.AddViewer())
		if v.Kind == keptRelay {
			a.relay.served(v.Channel, 1)
			undo = append(undo, func() { a.relay.served(v.Channel, -1) })
		} else {
			a.viewers.Add(1)
			undo = append(undo, func() { a.viewers.Add(-1) })
		}
	case keptArchive:
		a.viewers.Add(1)
		a.recViewers.Add(1)
		undo = append(undo, func() { a.viewers.Add(-1); a.recViewers.Add(-1) })
	case keptFilm:
		if v.Holder != "" {
			if free, held := a.titleSlot(v.Holder, true); held {
				undo = append(undo, func() { free(false) })
			}
		}
	case keptForward:
		if a.lb != nil {
			a.lb.fwd.active.Add(1)
			undo = append(undo, func() { a.lb.fwd.active.Add(-1) })
		}
	}
	return ctx, leave, true
}

// drop ends stand-in id; say: the old process is told to end its answer.
func (o *standIns) drop(id uint64, say bool) {
	o.mu.Lock()
	in := o.all[id]
	delete(o.all, id)
	o.mu.Unlock()
	if in == nil {
		return
	}
	in.leave()
	if say {
		o.says(id)
	}
}

func (o *standIns) says(ids ...uint64) {
	o.wmu.Lock()
	defer o.wmu.Unlock()
	_ = o.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if json.NewEncoder(o.conn).Encode(keptSays{End: ids}) != nil {
		o.conn.Close() // it ends them all
	}
}

// run takes what the old process tells until it is gone.
func (o *standIns) run() {
	defer close(o.done)
	for dec := json.NewDecoder(o.conn); ; {
		var m keptSays
		if dec.Decode(&m) != nil {
			break
		}
		o.count(m)
		for _, id := range m.Gone {
			o.drop(id, false)
		}
	}
	o.conn.Close()
	o.mu.Lock()
	left := o.all
	o.all = map[uint64]*standIn{}
	o.mu.Unlock()
	for _, in := range left {
		in.leave()
	}
	o.a.kept.mu.Lock()
	if o.a.kept.older == o {
		o.a.kept.older = nil
	}
	o.a.kept.mu.Unlock()
	o.a.log.Info("the process before the update has ended", "pid", o.pid, "viewers_coming_back", len(left))
}

// count adds what the old process sent to the numbers here.
func (o *standIns) count(m keptSays) {
	a := o.a
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, n := range m.Out {
		in := o.all[id]
		if in == nil || n <= 0 {
			continue
		}
		switch in.Kind {
		case keptRelay:
			a.relay.out.Add(uint64(n))
		case keptForward:
			a.lb.fwd.bytes.Add(n)
		case keptLive, keptArchive:
			if out := a.tab().bytesOut[in.Channel]; out != nil {
				out.Add(uint64(n))
			}
		}
		if a.lb != nil {
			a.lb.addSent(in.SID, n)
		}
	}
	for id, n := range m.Skips {
		if in := o.all[id]; in != nil {
			a.lb.noteSkips(in.SID, int(n))
		}
	}
	if a.lb != nil {
		for id, q := range m.Quality {
			if in := o.all[id]; in != nil && in.SID != "" {
				a.lb.keptq.Store(in.SID, q)
			}
		}
		for sid, bits := range m.Parts {
			if bits != 0 {
				v, _ := a.lb.parts.LoadOrStore(sid, new(atomic.Uint64))
				v.(*atomic.Uint64).Or(bits)
			}
		}
	}
}

// watchMarks ends the old process's viewers of a channel whose invisible mark
// was turned on or off or got another key: that process does not learn it.
func (o *standIns) watchMarks() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-o.done:
			return
		case <-t.C:
		}
		if o.a.fingerprint() == nil { // Main has not said yet
			continue
		}
		var old []uint64
		o.mu.Lock()
		for id, in := range o.all {
			if (in.Kind == keptLive || in.Kind == keptArchive) && in.Mark != o.a.markState(in.Channel) {
				old = append(old, id)
			}
		}
		o.mu.Unlock()
		for _, id := range old {
			o.drop(id, true)
		}
	}
}

// close ends the stand-ins and the answers in the old process: it exits.
func (o *standIns) close() {
	if o == nil {
		return
	}
	o.conn.Close()
}

// stopOlder ends the process before this one, when it still runs, and waits
// for it a moment: nothing stays behind when the agent stops.
func (a *Agent) stopOlder() {
	a.kept.mu.Lock()
	o := a.kept.older
	a.kept.mu.Unlock()
	if o == nil {
		return
	}
	if c, ok := o.conn.(*net.UnixConn); ok {
		_ = c.CloseWrite() // it exits, and its end of the socket closes with it
	}
	select {
	case <-o.done:
	case <-time.After(5 * time.Second):
		a.log.Warn("the process before the update has not ended yet", "pid", o.pid)
	}
}

// KeptView is the old process after an update, on the status page.
type KeptView struct {
	PID     int       `json:"pid"`
	Viewers int       `json:"viewers"` // it still serves
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"` // it ends them then at the latest
}

// Older is the old process that still serves viewers; nil: none.
func (a *Agent) Older() *KeptView {
	a.kept.mu.Lock()
	o := a.kept.older
	a.kept.mu.Unlock()
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return &KeptView{PID: o.pid, Viewers: len(o.all), Since: o.since, Until: o.until}
}

// feedOlder sends the channel's output to the old process (conn), which gives
// it to its halted channel.
func (a *Agent) feedOlder(id string, conn net.Conn) {
	ch, err := a.channel(id)
	if err != nil {
		conn.Close()
		return
	}
	a.feedFrom(ch, conn)
}

// feedFrom feeds another channel's buffer from ch through conn until either
// ends. ch's own buffer stays for it beyond an update.
func (a *Agent) feedFrom(ch *channel.Channel, conn net.Conn) {
	k := a.keepAnswer(keptView{Kind: keptFeed}, ch, func() { conn.Close() })
	defer k.drop()
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	context.AfterFunc(ctx, func() { conn.Close() })
	go func() { // the other side reads on or closes; it sends nothing
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	_ = ch.FeedTo(ctx, conn)
}
