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
	"image"
	"image/png"
	"io"
	"log/slog"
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
	cardVariants  = 2                      // variants at once, unless Main says another number
	cardMost      = 16                     // and never more than this
	cardBusyCPU   = 80                     // percent of the server's processor: from here on no variant starts
	cardReadyWait = 8 * time.Second        // a variant without a picture by then has failed
	cardBeginWait = 15 * time.Second       // and one that has not caught up with the channel by then
	cardEnterWait = 420 * time.Millisecond // nobody waits longer for a keyframe of the variant
	cardGone      = 3 * time.Second        // a channel without a picture for this long has no card
	cardLeaveWait = 12 * time.Second       // a variant takes this long for a keyframe of the channel at most
	cardMinWatch  = 10 * time.Second       // a younger connection is left alone: a channel start, a zap
	cardSight     = 3 * time.Second        // who saw this much of a card, or half of it, has seen it
	cardSkip      = 300 * time.Millisecond // a viewer who lost the variant goes on at the channel's next keyframe when no more than this is missing before it
	cardWatch     = 50 * time.Millisecond  // the variant is looked at this often
	cardKeep      = time.Minute            // a result stays in the reports this long
	cardLines     = 200000                 // lines of one show
)

type cardMgr struct {
	a         *Agent
	active    atomic.Int32 // variants a viewer may enter now
	lingering atomic.Int32 // shows that run or whose files HLS viewers may still ask for

	// tests: shorter; set before the agent runs
	leaveWait, minWatch, readyWait, filesLinger time.Duration
	cores                                       int
	busyCPU                                     int64

	mu      sync.Mutex
	max     int
	jobs    map[string]*cardJob // by channel id; one variant per channel
	taken   map[uint64]time.Time
	results []cardDone
	clips   map[clipKey]*clipEntry // card_clips.go
	making  bool                   // one of them is being made
	wg      sync.WaitGroup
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

	merger  atomic.Pointer[card.Merger] // set once the variant has a start point
	out     *buffer.Buffer
	vpid    uint16
	encodes atomic.Bool   // its FFmpeg runs: it takes one of the places
	inside  atomic.Int32  // viewers that read the variant now
	late    atomic.Int32  // viewers that waited for its keyframe in vain
	sight   time.Duration // who saw this much saw the card

	mu  sync.Mutex
	saw map[uint64]struct{}
	hls *cardHLS // hls_cards.go
}

func newCardMgr(a *Agent) *cardMgr {
	return &cardMgr{a: a, max: cardVariants, jobs: map[string]*cardJob{}, clips: map[clipKey]*clipEntry{}, taken: map[uint64]time.Time{},
		leaveWait: cardLeaveWait, minWatch: cardMinWatch, readyWait: cardReadyWait, filesLinger: cardFilesLinger, cores: runtime.NumCPU(), busyCPU: cardBusyCPU}
}

// take starts the shows Main asks for, each once.
func (m *cardMgr) take(c *uplink.Cards) {
	if c == nil || m.a.ctx.Err() != nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.Max > 0 {
		m.max = min(c.Max, cardMost)
	}
	m.wantClips(c, now)
	for id, at := range m.taken {
		if now.Sub(at) > 10*time.Minute {
			delete(m.taken, id)
		}
	}
	for _, j := range m.jobs {
		if slices.Contains(c.Stop, j.show.ID) {
			j.cancel()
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
	case err != nil || !fitsPicture(pic, cfg):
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
	if cfg := a.tab().configs[id]; cfg.DirectStream || cfg.DirectSource { // the source's own packets, as they come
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
		if j.encodes.Load() {
			running++
		}
		if j.id == id {
			return uplink.CardBusy, "channel"
		}
	}
	switch {
	case running >= m.max:
		return uplink.CardBusy, "limit"
	case a.pics.cpu.Load() >= m.busyCPU:
		return uplink.CardBusy, "cpu"
	case a.ho.frozen():
		return uplink.CardBusy, "upgrade"
	}
	j := &cardJob{m: m, show: s, id: id, png: pic, lines: lines, done: make(chan struct{}), saw: map[uint64]struct{}{}, out: a.timing.NewBuffer(32 << 20)}
	j.out.Prebuffer(j.behind())
	j.sight = min(cardSight, time.Duration(s.Seconds)*time.Second/2)
	j.encodes.Store(true)
	j.ctx, j.cancel = context.WithCancel(a.ctx)
	m.jobs[id] = j
	go j.run(cfg.Width, cfg.Height)
	return "", ""
}

// fitsPicture checks the limits of a card's picture.
func fitsPicture(pic []byte, cfg image.Config) bool {
	return len(pic) <= card.MaxPNG && cfg.Width <= card.MaxSide && cfg.Height <= card.MaxSide && cfg.Width >= 16 && cfg.Height >= 16
}

// finish notes a show's result and gives its place back.
func (m *cardMgr) finish(j *cardJob, r uplink.CardResult) {
	r.ID = j.show.ID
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
	rep := &uplink.CardReport{Can: m.a.pics.tool.Load()}
	for _, j := range m.jobs {
		if j.encodes.Load() {
			rep.Running++
		}
	}
	rep.Clips = m.clipList()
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
	m.wg.Wait()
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
	if j == nil || j.merger.Load() == nil || m.a.ho.frozen() {
		return nil
	}
	if _, ok := j.lines[line]; !ok {
		return nil
	}
	return j
}

// behind is how far behind its newest packets the channel's viewers may
// read it: where a player began (the start buffer) plus a keyframe.
func (j *cardJob) behind() time.Duration {
	return max(2*j.m.a.tab().configs[j.id].StartKeep(), 5*time.Second)
}

// errCardSource: the channel's source changed while the card showed.
var errCardSource = errors.New("the channel's source changed")

// run is the show: the channel into FFmpeg and FFmpeg's output through the
// merger into the carded stream until the card's seconds are made; then the
// carded stream stays until the viewers that are some seconds behind have
// seen it too. A variant that is late, stands still or ends gives its viewers
// back to the channel at once (cardView).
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
	seq0 := feed.Seq()
	first, video, why := j.look(feed)
	if why != "" {
		res.State, res.Reason = uplink.CardUnfit, why
		return
	}
	if video == nil {
		res.State = uplink.CardNobody
		return
	}
	file, err := m.file(j.png)
	if err != nil {
		res.Reason = "picture file"
		return
	}
	shape := card.ShapeOf(first, j.vpid, video)
	args, err := card.Args(*video, file, pw, ph, j.show.Position, shape.Whole)
	if err != nil {
		res.Reason = err.Error()
		return
	}
	rd, unhold, ok := ch.ReaderAt(seq0)
	if !ok {
		res.State, res.Reason = uplink.CardBusy, "late"
		return
	}
	defer unhold()
	mg := card.NewMerger(j.vpid, j.out)
	mg.Seconds, mg.Delay = j.show.Seconds, shape.Delay
	defer j.hlsTee(mg, ch, seq0)()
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
		j.cancel()
		f.Stop()
		wg.Wait()
		res.CPUMs = f.CPU().Milliseconds()
	}()
	failed := make(chan error, 3) // each of the three ends once
	joint := make(chan struct{})  // the source changed
	wg.Add(3)
	go func() { // everything but the picture, and the channel's pace
		defer wg.Done()
		if err := mg.Pass(j.ctx, rd); err != nil {
			failed <- err
			return
		}
		close(joint)
	}()
	go func() { // the channel into FFmpeg; a stalled one blocks here and nowhere else
		defer wg.Done()
		defer f.In().Close()
		if _, err := f.In().Write(first); err != nil {
			return
		}
		b := make([]byte, 348*ts.PacketSize)
		for {
			n, mark, err := feed.ReadMarked(j.ctx, b, a.GapClose)
			if err != nil || mark.Joint { // what comes after a joint may be another format: FFmpeg gives back what it has and ends
				return
			}
			if _, err := f.In().Write(b[:n]); err != nil {
				return
			}
		}
	}()
	go func() { // FFmpeg's output through the merger
		defer wg.Done()
		o := make([]byte, 64*ts.PacketSize)
		have := 0
		for {
			n, err := f.Out().Read(o[have:])
			have += n
			if whole := have / ts.PacketSize * ts.PacketSize; whole > 0 {
				if err := mg.Variant(j.ctx, o[:whole]); err != nil {
					failed <- err
					return
				}
				have = copy(o, o[whole:have])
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
	j.merger.Store(mg)
	m.active.Add(1)
	defer m.active.Add(-1)
	ended := j.watch(mg, ch, failed, joint, log)
	if ended != nil {
		mg.Stop() // its viewers go back to the channel now
	}
	f.Stop()
	j.encodes.Store(false)
	j.hlsEnd()
	// those whose player is behind, and the HLS viewers, are not there yet
	rest := j.behind() + 2*time.Second
	if j.hls != nil && ended == nil {
		rest = m.filesLinger
	}
	stay := time.NewTimer(rest)
	defer stay.Stop()
	tick := time.NewTicker(cardWatch)
	defer tick.Stop()
	for waits := true; waits; {
		select {
		case <-tick.C:
			waits = j.inside.Load() > 0 || ended == nil && !j.allSaw()
		case <-stay.C:
			waits = false
		case <-ch.Done():
			waits = false
		case <-a.ctx.Done():
			waits = false
		}
	}
	j.mu.Lock()
	for l := range j.saw {
		res.Lines = append(res.Lines, l)
	}
	j.mu.Unlock()
	slices.Sort(res.Lines)
	res.LateMs = mg.Behind().Milliseconds()
	switch {
	case ended == nil || errors.Is(ended, errCardSource) || errors.Is(ended, context.Canceled):
		res.State = uplink.CardNobody
	case errors.Is(ended, card.ErrRare):
		res.State, res.Reason = uplink.CardUnfit, card.UnfitKeys
	case errors.Is(ended, card.ErrSlow):
		res.Reason = card.Slow
	default:
		if res.Reason = f.Err(); res.Reason == "" {
			res.Reason = ended.Error()
		}
	}
	if n := int(j.late.Load()); ended == nil && n > 0 && n >= len(res.Lines) { // made to its end, but too late for most
		res.State, res.Reason = uplink.CardFailed, card.Slow
	}
	if len(res.Lines) > 0 {
		res.State = uplink.CardShown
	}
}

// look reads the channel until it knows what its picture is: the packets
// from the feed's start point on, or why there can be no variant. Neither: the
// channel is gone.
func (j *cardJob) look(feed *buffer.Reader) (first []byte, video *probe.Video, why string) {
	var pmt ts.Section
	b := make([]byte, 348*ts.PacketSize)
	pictures, until := 0, time.Now().Add(3*time.Second)
	for {
		n, mark, err := feed.ReadMarked(j.ctx, b, time.Second)
		if err != nil && !errors.Is(err, buffer.ErrIdle) || mark.Joint && first != nil {
			return nil, nil, ""
		}
		for p := b[:n]; len(p) > 0; p = p[ts.PacketSize:] {
			if q := p[:ts.PacketSize]; j.vpid != 0 && ts.PID(q) == j.vpid && ts.PUSI(q) {
				pictures++
			} else if j.vpid == 0 && ts.PID(q) == norm.OutPMTPID {
				if sec, ok := pmt.Write(q); ok {
					if t, ok := ts.ParsePMT(sec); ok {
						i := slices.IndexFunc(t.Streams, func(s ts.Stream) bool { return ts.IsVideo(s.Type) })
						if i < 0 {
							return nil, nil, card.UnfitRadio
						}
						j.vpid = t.Streams[i].PID
					}
				}
			}
		}
		first = append(first, b[:n]...)
		late := len(first) > 6<<20 || time.Now().After(until)
		if r := probe.Probe(first); r.Video != nil && r.Video.Width > 0 && (pictures > 5 || late) { // some pictures more tell how they lie in their packets
			return first, r.Video, card.Unfit(r.Video, j.m.cores)
		}
		if late {
			return nil, nil, card.UnfitSize
		}
	}
}

// watch waits until the card's seconds are made (nil) or something ends it.
// From the moment viewers may see the variant it may not fall behind the
// channel (card.PaceLeave).
func (j *cardJob) watch(mg *card.Merger, ch *channel.Channel, failed <-chan error, joint <-chan struct{}, log *slog.Logger) error {
	m, begun := j.m, false
	tick := time.NewTicker(cardWatch)
	defer tick.Stop()
	start := time.Now()
	source := time.Time{} // when the source changed
	for {
		select {
		case <-mg.Done():
			return nil
		case err := <-failed:
			if !source.IsZero() {
				return errCardSource
			}
			select {
			case <-joint:
				return errCardSource
			default:
				return err
			}
		case <-joint:
			joint, source = nil, time.Now()
		case <-ch.Done():
			return errors.New("the channel stopped")
		case <-j.ctx.Done():
			return j.ctx.Err()
		case now := <-tick.C:
			if !begun {
				at, ok := mg.Begun()
				if ok {
					begun, start = true, now
					j.hlsFrom(at)
					log.Info("card shows", "lines", len(j.lines), "seconds", j.show.Seconds)
				} else if now.Sub(start) > m.readyWait && !mg.Any() {
					return errors.New("no picture in time")
				} else if now.Sub(start) > cardBeginWait {
					return card.ErrSlow
				}
			}
			if begun && mg.Late(now) {
				return card.ErrSlow
			}
			if mg.Gone(now, cardGone) {
				return errCardSource
			}
			if !source.IsZero() && now.Sub(source) > card.PaceLeave { // FFmpeg does not end
				return errCardSource
			}
			if begun && now.Sub(start) > time.Duration(j.show.Seconds)*time.Second+m.leaveWait { // a channel whose keyframes stay away
				return errors.New("no keyframe of the channel")
			}
		}
	}
}

// sawBy notes a line that saw the card.
func (j *cardJob) sawBy(line uint64) {
	j.mu.Lock()
	j.saw[line] = struct{}{}
	j.mu.Unlock()
}

// allSaw tells whether every line of the show saw the card.
func (j *cardJob) allSaw() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.saw) >= len(j.lines)
}
