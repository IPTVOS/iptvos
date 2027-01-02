package agent

// Cards over the picture of a channel (package card): Main names a card's
// picture, a channel and the lines that are to see it now (the `cards`
// message). While the card shows, one FFmpeg encodes the channel with the
// card drawn in and the merger puts its picture into the channel's own
// stream; the viewers of those lines read that stream from one of the
// channel's keyframes to a later one and are back on the channel then.
// Everybody else gets the channel as always, and a viewer that starts or
// zaps during a card never waits for it: a connection reads the channel
// first, whatever shows.
//
// A variant costs an encode, so they are few: at most cardVariants at once
// (or what Main says), one per channel, none while the server's processor is
// busy, above the limits of conversion (ffsrc.StartVariant) or while the agent
// hands over. A show that finds no room is answered
// "busy" and Main tries it later. A channel whose picture the variant cannot
// match (no picture, a codec other than H.264 and H.265, H.265 on a small
// server) is answered "unfit". The variant is no viewer: it keeps no channel
// running, starts none and opens no connection to a provider.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Timing and limits of the cards.
const (
	cardVariants  = 2                       // variants at once, unless Main says another number
	cardMost      = 16                      // and never more than this
	cardBusyCPU   = 80                      // percent of the server's processor: from here on no variant starts
	cardReadyWait = 8 * time.Second         // a variant without a picture by then has failed
	cardEnterWait = 1500 * time.Millisecond // how long a viewer at a keyframe waits for the variant's
	cardLeaveWait = 12 * time.Second        // the variant goes on this long for viewers between two keyframes
	cardMinWatch  = 10 * time.Second        // a younger connection is left alone: a channel start, a zap
	cardKeep      = time.Minute             // a result stays in the reports this long
	cardTries     = 2                       // keyframes a viewer tries a card at
	cardLines     = 200000                  // lines of one show
)

type cardMgr struct {
	a         *Agent
	active    atomic.Int32 // variants a viewer may enter now
	lingering atomic.Int32 // shows that run or whose files HLS viewers may still ask for

	// tests: shorter; set before the agent runs
	enterWait, leaveWait, minWatch, readyWait, filesLinger time.Duration
	cores                                                  int

	mu      sync.Mutex
	max     int
	jobs    map[string]*cardJob // by channel id; one variant per channel
	taken   map[uint64]time.Time
	results []cardDone
	past    []*cardJob // ended shows whose HLS files still lie there
	dir     string     // the cards' pictures ("" until the first)
}

type cardDone struct {
	at time.Time
	r  uplink.CardResult
}

// cardJob is one show: a variant of a channel and who sees it.
type cardJob struct {
	m     *cardMgr
	show  uplink.CardShow
	id    string // the agent's channel id
	png   []byte
	lines map[uint64]struct{}

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	merger atomic.Pointer[card.Merger] // set once the variant has a start point
	out    *buffer.Buffer
	vpid   uint16
	over   atomic.Bool  // its time is up: viewers leave at their next keyframe
	inside atomic.Int32 // viewers that read the variant now
	late   atomic.Int64 // ms the variant was behind the channel at most

	entered chan struct{} // closed with the first viewer
	first   sync.Once

	mu  sync.Mutex
	saw map[uint64]struct{}
	hls *cardHLS // hls_cards.go
}

func newCardMgr(a *Agent) *cardMgr {
	return &cardMgr{a: a, max: cardVariants, jobs: map[string]*cardJob{}, taken: map[uint64]time.Time{},
		enterWait: cardEnterWait, leaveWait: cardLeaveWait, minWatch: cardMinWatch, readyWait: cardReadyWait, filesLinger: cardFilesLinger, cores: runtime.NumCPU()}
}

// take starts the shows Main asks for, each once.
func (m *cardMgr) take(c *uplink.Cards) {
	if c == nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.Max > 0 {
		m.max = min(c.Max, cardMost)
	}
	for id, at := range m.taken {
		if now.Sub(at) > 10*time.Minute {
			delete(m.taken, id)
		}
	}
	for _, s := range c.Shows {
		if _, again := m.taken[s.ID]; again {
			continue
		}
		m.taken[s.ID] = now
		if state, reason := m.start(s, c.Pictures[s.Picture]); state != "" {
			m.results = append(m.results, cardDone{now, uplink.CardResult{ID: s.ID, State: state, Reason: reason}})
		}
	}
}

// start begins a show (m.mu held); a state: it cannot, and why.
func (m *cardMgr) start(s uplink.CardShow, pic []byte) (state, reason string) {
	a := m.a
	cfg, err := png.DecodeConfig(bytes.NewReader(pic))
	switch {
	case len(pic) == 0 || len(pic) > card.MaxPNG || err != nil || cfg.Width > card.MaxSide || cfg.Height > card.MaxSide || cfg.Width < 16 || cfg.Height < 16:
		return uplink.CardFailed, "picture"
	case s.Seconds < card.MinSeconds || s.Seconds > card.MaxSeconds || !slices.Contains(card.Positions, s.Position) || len(s.Lines) == 0 || len(s.Lines) > cardLines:
		return uplink.CardFailed, "show"
	case a.lb == nil:
		return uplink.CardNobody, ""
	}
	id, ok := a.tab().byNum[s.Channel]
	if !ok {
		return uplink.CardNobody, ""
	}
	if a.tab().configs[id].DirectStream {
		return uplink.CardUnfit, "direct"
	}
	if !a.pics.tool.Load() {
		return uplink.CardUnfit, card.UnfitTool
	}
	lines := make(map[uint64]struct{}, len(s.Lines))
	for _, l := range s.Lines {
		lines[l] = struct{}{}
	}
	watched := false
	for _, ss := range a.lb.sess.Snapshot() {
		if _, ok := lines[ss.Line]; ok && ss.Channel == s.Channel {
			watched = true
			break
		}
	}
	if !watched || a.runningChannel(id) == nil {
		return uplink.CardNobody, ""
	}
	running := 0
	for _, j := range m.jobs {
		running++
		if j.id == id {
			return uplink.CardBusy, "channel"
		}
	}
	switch {
	case running >= m.max:
		return uplink.CardBusy, "limit"
	case a.pics.cpu.Load() >= cardBusyCPU:
		return uplink.CardBusy, "cpu"
	case a.ho.frozen():
		return uplink.CardBusy, "upgrade"
	}
	j := &cardJob{m: m, show: s, id: id, png: pic, lines: lines, done: make(chan struct{}), saw: map[uint64]struct{}{}, entered: make(chan struct{}),
		out: buffer.New(a.timing.Window, 32<<20)}
	j.ctx, j.cancel = context.WithCancel(a.ctx)
	m.jobs[id] = j
	go j.run(cfg.Width, cfg.Height)
	return "", ""
}

// finish notes a show's result and gives its place back.
func (m *cardMgr) finish(j *cardJob, r uplink.CardResult) {
	r.ID = j.show.ID
	r.LateMs = j.late.Load()
	m.mu.Lock()
	if m.jobs[j.id] == j {
		delete(m.jobs, j.id)
	}
	m.results = append(m.results, cardDone{time.Now(), r})
	m.mu.Unlock()
}

// report is the cards' part of the agent's report.
func (m *cardMgr) report() *uplink.CardReport {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = slices.DeleteFunc(m.results, func(d cardDone) bool { return now.Sub(d.at) > cardKeep })
	rep := &uplink.CardReport{Can: m.a.pics.tool.Load(), Running: len(m.jobs)}
	for _, d := range m.results {
		rep.Results = append(rep.Results, d.r)
	}
	return rep
}

// stopAll ends every show and waits (Close).
func (m *cardMgr) stopAll() {
	m.mu.Lock()
	jobs := make([]*cardJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		j.cancel()
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		<-j.done
	}
	m.mu.Lock()
	if m.dir != "" {
		_ = os.RemoveAll(m.dir)
		m.dir = ""
	}
	for _, j := range m.past {
		_ = os.RemoveAll(j.hls.dir)
	}
	m.mu.Unlock()
}

// file writes a card's picture under a name made of its hash and returns the
// path: the only name FFmpeg is given, and none of it comes from Main.
func (m *cardMgr) file(pic []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dir == "" {
		d, err := os.MkdirTemp("", "iptv-card-")
		if err != nil {
			return "", err
		}
		m.dir = d
	}
	sum := sha256.Sum256(pic)
	name := filepath.Join(m.dir, hex.EncodeToString(sum[:12])+".png")
	if _, err := os.Stat(name); err == nil {
		return name, nil
	}
	return name, os.WriteFile(name, pic, 0o600)
}

// jobFor returns the variant a viewer of line on channel id may enter now.
func (m *cardMgr) jobFor(id string, line uint64) *cardJob {
	if m.active.Load() == 0 {
		return nil
	}
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil || j.over.Load() || j.merger.Load() == nil {
		return nil
	}
	if _, ok := j.lines[line]; !ok {
		return nil
	}
	return j
}

// keyPTS is the PTS of the first picture that begins in b (a start point's
// packets: its keyframe).
func keyPTS(b []byte, vpid uint16) (int64, bool) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		if p := b[:ts.PacketSize]; ts.PID(p) == vpid && ts.PUSI(p) {
			pts, _, ok := ts.PESTimes(p)
			return pts, ok
		}
	}
	return 0, false
}

// run is the show: the channel into FFmpeg, FFmpeg's output through the
// merger into the carded stream, for the card's seconds and until the
// viewers are back on the channel.
func (j *cardJob) run(pw, ph int) {
	m, a := j.m, j.m.a
	res := uplink.CardResult{State: uplink.CardFailed}
	defer close(j.done)
	defer func() { m.finish(j, res) }()
	defer j.out.Close()
	defer j.cancel()
	log := a.log.With("channel", j.id, "card", j.show.ID)
	ch := a.runningChannel(j.id)
	if ch == nil {
		res.State = uplink.CardNobody
		return
	}
	feed, err := ch.Tap(j.ctx, 0)
	if err != nil {
		res.State = uplink.CardNobody
		return
	}
	// the first start point: what the picture is, and where it is
	type begin struct{ seq, pts int64 }
	var (
		first  []byte
		begins []begin
		pmt    ts.Section
		video  *probe.Video
		b      = make([]byte, 348*ts.PacketSize)
		seq0   = feed.Seq()
		until  = time.Now().Add(3 * time.Second)
	)
	for video == nil {
		seq := feed.Seq()
		n, mark, err := feed.ReadMarked(j.ctx, b, time.Second)
		if err != nil && !errors.Is(err, buffer.ErrIdle) {
			res.State = uplink.CardNobody
			return
		}
		for p := b[:n]; len(p) > 0 && j.vpid == 0; p = p[ts.PacketSize:] {
			if ts.PID(p) != norm.OutPMTPID {
				continue
			}
			if sec, ok := pmt.Write(p[:ts.PacketSize]); ok {
				if t, ok := ts.ParsePMT(sec); ok {
					for _, s := range t.Streams {
						if ts.IsVideo(s.Type) {
							j.vpid = s.PID
							break
						}
					}
					if j.vpid == 0 {
						res.State, res.Reason = uplink.CardUnfit, card.UnfitRadio
						return
					}
				}
			}
		}
		if mark.Start && j.vpid != 0 {
			if pts, ok := keyPTS(b[:n], j.vpid); ok {
				begins = append(begins, begin{seq, pts})
			}
		}
		first = append(first, b[:n]...)
		if r := probe.Probe(first); r.Video != nil && r.Video.Width > 0 {
			video = r.Video
		} else if len(first) > 6<<20 || time.Now().After(until) {
			res.State, res.Reason = uplink.CardUnfit, card.UnfitSize
			return
		}
	}
	if why := card.Unfit(video, m.cores); why != "" {
		res.State, res.Reason = uplink.CardUnfit, why
		return
	}
	if len(begins) == 0 || begins[0].seq != seq0 {
		res.Reason = "no keyframe"
		return
	}
	file, err := m.file(j.png)
	if err != nil {
		res.Reason = "picture file"
		return
	}
	args, err := card.Args(*video, file, pw, ph, j.show.Position)
	if err != nil {
		res.Reason = err.Error()
		return
	}
	mrd, unhold, ok := ch.ReaderAt(seq0)
	if !ok {
		res.State, res.Reason = uplink.CardBusy, "late"
		return
	}
	defer unhold()
	mg := card.NewMerger(mrd, j.vpid, j.out)
	j.hlsTee(mg)
	defer j.hlsEnd()
	var fedMu sync.Mutex
	fed := map[int64]time.Time{} // when FFmpeg got a start point
	note := func(seq, pts int64) {
		mg.Start(seq, pts)
		fedMu.Lock()
		fed[seq] = time.Now()
		fedMu.Unlock()
	}
	for _, s := range begins {
		note(s.seq, s.pts)
	}
	f, err := a.ff.StartVariant(j.id, video.Codec, video.Height, video.FPS, args)
	if errors.Is(err, ffsrc.ErrVariantLimit) {
		res.State, res.Reason = uplink.CardBusy, "limit"
		return
	}
	if err != nil {
		res.Reason = "ffmpeg: " + err.Error()
		return
	}
	var wg sync.WaitGroup
	defer func() {
		f.Stop()
		wg.Wait()
		res.CPUMs = f.CPU().Milliseconds()
	}()
	wg.Add(2)
	go func() { // the channel into FFmpeg
		defer wg.Done()
		defer f.In().Close()
		if _, err := f.In().Write(first); err != nil {
			return
		}
		skips := feed.Skips
		for {
			n, mark, err := feed.ReadMarked(j.ctx, b, a.GapClose)
			if err != nil {
				return
			}
			if feed.Skips != skips { // fell behind: the merger notices too
				skips = feed.Skips
			}
			if mark.Start {
				if pts, ok := keyPTS(b[:n], j.vpid); ok {
					note(feed.Seq()-int64(n/ts.PacketSize), pts)
				}
			}
			if _, err := f.In().Write(b[:n]); err != nil {
				return
			}
		}
	}()
	ready := make(chan struct{})
	failed := make(chan error, 1)
	go func() { // FFmpeg's output through the merger
		defer wg.Done()
		o := make([]byte, 64*ts.PacketSize)
		have, last := 0, int64(-1)
		for {
			n, err := f.Out().Read(o[have:])
			have += n
			if whole := have / ts.PacketSize * ts.PacketSize; whole > 0 {
				if merr := mg.Variant(j.ctx, o[:whole]); merr != nil {
					failed <- merr
					return
				}
				have = copy(o, o[whole:have])
				if p, ok := mg.Newest(); ok && p.Channel != last {
					begun := last >= 0
					if !begun {
						close(ready)
					}
					last = p.Channel
					fedMu.Lock()
					if at, ok := fed[p.Channel]; ok && begun { // not the first: FFmpeg was starting
						if d := time.Since(at).Milliseconds(); d > j.late.Load() {
							j.late.Store(d)
						}
					}
					for s := range fed {
						if s < p.Channel {
							delete(fed, s)
						}
					}
					fedMu.Unlock()
				}
			}
			if err != nil {
				if errors.Is(err, io.EOF) {
					err = errors.New("ffmpeg ended")
				}
				failed <- err
				return
			}
		}
	}()
	why := func(err error) string {
		if s := f.Err(); s != "" {
			return s
		}
		return err.Error()
	}
	t := time.NewTimer(m.readyWait)
	defer t.Stop()
	select {
	case <-ready:
	case err := <-failed:
		res.Reason = why(err)
		log.Warn("card: the variant failed", "err", res.Reason)
		return
	case <-t.C:
		res.Reason = "no picture in time"
		return
	case <-ch.Done():
		res.State = uplink.CardNobody
		return
	case <-j.ctx.Done():
		return
	}
	if p, ok := mg.Newest(); ok {
		j.hlsFrom(p.Channel)
	}
	j.merger.Store(mg)
	m.active.Add(1)
	log.Info("card shows", "lines", len(j.lines), "seconds", j.show.Seconds)
	// the card's seconds count from its first viewer: they all enter at the
	// channel's next keyframe
	var ended error
	enter := time.NewTimer(m.leaveWait)
	defer enter.Stop()
	var show <-chan time.Time
	entered := j.entered
	for running := true; running; {
		select {
		case <-entered:
			if show == nil {
				t := time.NewTimer(time.Duration(j.show.Seconds) * time.Second)
				defer t.Stop()
				show = t.C
			}
			entered = nil
		case <-enter.C:
			running = show != nil // nobody came to a keyframe
		case <-show:
			running = false
		case ended = <-failed:
			running = false
		case <-ch.Done():
			running = false
		case <-j.ctx.Done():
			running = false
		}
	}
	j.over.Store(true)
	m.active.Add(-1)
	if ended == nil { // the viewers leave at their next keyframe
		leave := time.NewTimer(m.leaveWait)
		defer leave.Stop()
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		grace := time.Now().Add(time.Second) // a viewer that was just entering
	wait:
		for j.inside.Load() > 0 || time.Now().Before(grace) {
			select {
			case <-tick.C:
			case <-leave.C:
				break wait
			case ended = <-failed:
				break wait
			case <-ch.Done():
				break wait
			case <-j.ctx.Done():
				break wait
			}
		}
	}
	j.hlsEnd()
	j.mu.Lock()
	for l := range j.saw {
		res.Lines = append(res.Lines, l)
	}
	j.mu.Unlock()
	slices.Sort(res.Lines)
	switch {
	case len(res.Lines) > 0:
		res.State = uplink.CardShown
	case ended != nil:
		res.Reason = why(ended)
	default:
		res.State = uplink.CardNobody
	}
}

// sawBy notes a line that saw the card.
func (j *cardJob) sawBy(line uint64) {
	j.first.Do(func() { close(j.entered) })
	j.mu.Lock()
	j.saw[line] = struct{}{}
	j.mu.Unlock()
}

// cardView is an MPEG-TS viewer's way through the cards: it reads the
// channel, a variant while a card shows for its line, and the channel again.
type cardView struct {
	m     *cardMgr
	ch    *channel.Channel
	id    string
	line  uint64
	since time.Time

	rd     *buffer.Reader
	unhold func() // of a reader this view made itself
	base   int    // skips of the readers before rd
	job    *cardJob
	past   *cardJob // the show it saw, or gave up
	tries  int

	// the picture's continuity counters: a variant counts on its own
	vpid    uint16
	track   bool  // the counters are followed
	have    bool  // last is one
	last    uint8 // the last counter sent
	off     uint8 // added to the stream's
	realign bool  // the stream changed: off is set anew at its first packet
}

// view returns the viewer's way through the cards; rd is its reader of the
// channel.
func (m *cardMgr) view(ch *channel.Channel, id string, line uint64, rd *buffer.Reader) *cardView {
	return &cardView{m: m, ch: ch, id: id, line: line, rd: rd, since: time.Now()}
}

func (v *cardView) skips() int { return v.base + v.rd.Skips }

// close gives back what the view holds.
func (v *cardView) close() {
	if v.job != nil {
		v.job.inside.Add(-1)
		v.job = nil
	}
	if v.unhold != nil {
		v.unhold()
		v.unhold = nil
	}
}

// swap makes rd the reader from now on.
func (v *cardView) swap(rd *buffer.Reader, unhold func()) {
	v.base += v.rd.Skips
	v.rd.Unhold()
	if v.unhold != nil {
		v.unhold()
	}
	v.rd, v.unhold, v.realign = rd, unhold, true
}

// counters keeps the picture's continuity counters in one row across the
// changes between the channel and a variant.
func (v *cardView) counters(b []byte) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if ts.PID(p) != v.vpid {
			continue
		}
		pay := ts.HasPayload(p)
		if v.realign && v.have {
			want := v.last
			if pay {
				want = (v.last + 1) & 0x0F
			}
			v.off = (want - ts.CC(p)) & 0x0F
			v.realign = false
		}
		if v.off != 0 {
			ts.SetCC(p, ts.CC(p)+v.off)
		}
		v.last, v.have = ts.CC(p), true
	}
}

// read is the viewer's next packets.
func (v *cardView) read(ctx context.Context, b []byte, idle time.Duration) (int, error) {
	for {
		if v.job != nil {
			n, done, err := v.onVariant(ctx, b, idle)
			if !done {
				continue
			}
			return n, err
		}
		var j *cardJob
		if v.line != 0 {
			if j = v.m.jobFor(v.id, v.line); j == v.past || j != nil && time.Since(v.since) < v.m.minWatch {
				j = nil
			}
		}
		if j == nil {
			n, err := v.rd.Read(ctx, b, idle)
			if err == nil && v.track {
				v.counters(b[:n])
				v.track = v.off != 0 || v.realign // in step with the channel again: nothing to follow
			}
			return n, err
		}
		// a card waits for this viewer: up to a keyframe, then the variant from the same keyframe
		v.vpid, v.track = j.vpid, true
		skips := v.rd.Skips
		n, mark, err := v.rd.ReadMarked(ctx, b, idle)
		if err != nil {
			return n, err
		}
		if mark.Start && v.rd.Skips == skips {
			mg := j.merger.Load()
			at := v.rd.Seq() - int64(n/ts.PacketSize)
			if c, st := mg.Wait(ctx, at, v.m.enterWait); st == card.Have && !j.over.Load() {
				if crd, ok := j.out.NewReaderAt(c); ok {
					v.swap(crd, nil)
					v.job = j
					j.inside.Add(1)
					j.sawBy(v.line)
					continue // the keyframe just read is dropped: the variant has the same one
				}
			}
			if v.tries++; v.tries >= cardTries {
				v.past, v.tries = j, 0
			}
		}
		v.counters(b[:n])
		return n, nil
	}
}

// onVariant reads the variant; done is false when the viewer went back to
// the channel and nothing was read.
func (v *cardView) onVariant(ctx context.Context, b []byte, idle time.Duration) (n int, done bool, err error) {
	j := v.job
	skips := v.rd.Skips
	n, mark, err := v.rd.ReadMarked(ctx, b, idle)
	if err == nil && !(mark.Start && j.over.Load() && v.rd.Skips == skips) {
		v.counters(b[:n])
		return n, true, nil
	}
	if err != nil && ctx.Err() != nil {
		return 0, true, err
	}
	// back to the channel: at the keyframe the variant is at, else at the newest
	var rd *buffer.Reader
	var unhold func()
	ok := false
	if err == nil {
		if at, have := j.merger.Load().Channel(v.rd.Seq() - int64(n/ts.PacketSize)); have {
			rd, unhold, ok = v.ch.ReaderAt(at)
		}
	}
	if !ok {
		if rd, unhold, ok = v.ch.ReaderNewest(); !ok {
			return 0, true, buffer.ErrClosed
		}
	}
	v.swap(rd, unhold)
	v.job, v.past = nil, j
	j.inside.Add(-1)
	return 0, false, nil
}
