package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A channel, a variant and viewers without FFmpeg: the channel runs at its
// real speed, the variant has its pictures (pictures of nothing) a while
// later, and every viewer's bytes are compared with those of one without a
// card.

// cvFrame is a variant's picture of 3 packets.
func cvFrame(pts int64, key bool, cc *uint8) []byte {
	var out []byte
	for i := range 3 {
		p := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
		p[0], p[1], p[2], p[3] = ts.SyncByte, 0x02, 0x00, 0x10|*cc&0x0F
		*cc++
		if i == 0 {
			p[1] |= 0x40
			p[3] |= 0x20
			p[4], p[5] = 7, 0x10
			if key {
				p[5] |= 0x40
			}
			copy(p[6:12], []byte{0, 0, 0, 0, 0x7E, 0})
			h := []byte{0, 0, 1, 0xE0, 0, 0, 0x80, 0x80, 5, 0x21 | byte(pts>>29)&0x0E, byte(pts >> 22), byte(pts>>14) | 1, byte(pts >> 7), byte(pts<<1) | 1}
			copy(p[12:], h)
		}
		out = append(out, p...)
	}
	return out
}

func cvTables() []byte {
	b := make([]byte, 2*ts.PacketSize)
	ts.BuildPAT(b[:ts.PacketSize], 1, 0x1000, 0, 0)
	ts.BuildPMT(b[ts.PacketSize:], 0x1000, ts.PMT{Program: 1, PCRPID: 0x200, Streams: []ts.Stream{{Type: 0x1B, PID: 0x200}}}, 0, 0)
	return b
}

type cvPic struct {
	pts int64
	key bool
	at  time.Time
}

type cvChan struct {
	buf  *buffer.Buffer
	mu   sync.Mutex
	all  []byte // since the first start
	pics []cvPic
	vpid uint16
	stop chan struct{}
	done chan struct{}
	nz   *norm.Normalizer
	gate sync.Mutex
	edit atomic.Pointer[cvEdit]
}

// cvEdit is another source, from when on is set.
type cvEdit struct {
	next  func() []byte
	on    *atomic.Bool
	began bool
}

// cvChannel runs a channel at its real speed.
func cvChannel(g *tstest.Gen, swap func() (*tstest.Gen, bool)) *cvChan {
	c := &cvChan{buf: buffer.New(time.Second, 32<<20), vpid: norm.OutFirstPID, stop: make(chan struct{}), done: make(chan struct{})}
	c.buf.Lag(12*time.Second, nil)
	c.buf.Prebuffer(3 * time.Second)
	key := false
	joints := uint64(0)
	var nz *norm.Normalizer
	nz = norm.New(norm.Options{AllStreams: true}, func(p []byte, start bool) {
		if start {
			key = true
			if j := nz.Stats().Joints; j != joints {
				joints = j
				c.buf.MarkJoint()
			}
		}
		c.mu.Lock()
		if start || len(c.all) > 0 {
			c.all = append(c.all, p...)
		}
		if ts.PID(p) == c.vpid && ts.PUSI(p) {
			if pts, _, ok := ts.PESTimes(p); ok {
				c.pics = append(c.pics, cvPic{pts, key, time.Now()})
				key = false
			}
		}
		c.mu.Unlock()
		c.buf.Append(p, start)
	})
	c.nz = nz
	go func() {
		defer close(c.done)
		t0 := time.Now()
		for n := 0; ; n++ {
			if swap != nil {
				if g2, ok := swap(); ok {
					g = g2
					nz.NewSession()
				}
			}
			c.gate.Lock()
			if e := c.edit.Load(); e != nil && e.on.Load() {
				if !e.began {
					e.began = true
					nz.NewSession()
				}
				nz.Write(e.next())
			} else {
				nz.Write(g.Next())
			}
			c.buf.Flush()
			c.gate.Unlock()
			select {
			case <-c.stop:
				return
			case <-time.After(time.Until(t0.Add(time.Duration(n+1) * 40 * time.Millisecond))):
			}
		}
	}()
	return c
}

type cvRec struct {
	at time.Time
	b  []byte
}

type cvOut struct {
	ccErr, dtsBack, pcrBack, twice, pressed, missing int
	sameRest                                         bool
	restLen                                          int
	pause                                            time.Duration
	msg                                              string
	bytes                                            int
}

func cvCheck(rec []cvRec, plain []cvRec, vpid uint16, from time.Time) (o cvOut) {
	lat := map[int64]bool{}
	var rest [2][]byte
	var ptsOf [2][]int64
	for k, rr := range [][]cvRec{rec, plain} {
		cc := map[uint16]uint8{}
		dts, pcr := int64(-1), int64(-1)
		seen := map[int64]bool{}
		var last time.Time
		for _, r := range rr {
			for p := r.b; len(p) > 0; p = p[ts.PacketSize:] {
				q := p[:ts.PacketSize]
				id := ts.PID(q)
				l, ok := cc[id]
				if ok && k == 0 {
					if ts.HasPayload(q) && ts.CC(q) != (l+1)&15 || !ts.HasPayload(q) && ts.CC(q) != l {
						o.ccErr++
					}
				}
				cc[id] = ts.CC(q)
				if x, ok := ts.PCR(q); ok {
					if k == 0 && pcr >= 0 && ts.Diff(x, pcr) <= 0 {
						o.pcrBack++
					}
					pcr = x
				}
				if id != vpid {
					rest[k] = append(rest[k], q...)
					continue
				}
				if ts.PUSI(q) {
					pts, d, _ := ts.PESTimes(q)
					if k == 0 {
						if dts >= 0 && ts.Diff(d, dts) <= 0 {
							o.dtsBack++
						}
						if seen[pts] {
							o.twice++
						}
						ptsOf[0] = append(ptsOf[0], pts)
						dts = d
					} else {
						lat[pts] = true
						ptsOf[1] = append(ptsOf[1], pts)
					}
					seen[pts] = true
				}
			}
			_ = last
		}
	}
	var last time.Time
	have := map[int64]bool{}
	for _, r := range rec {
		for p := r.b; len(p) > 0; p = p[ts.PacketSize:] {
			if q := p[:ts.PacketSize]; ts.PID(q) == vpid && ts.PUSI(q) {
				pts, _, _ := ts.PESTimes(q)
				if !lat[pts] {
					o.pressed++
					continue
				}
				have[pts] = true
				if !last.IsZero() && r.at.After(from) {
					o.pause = max(o.pause, r.at.Sub(last))
				}
				last = r.at
			}
		}
	}
	first := 0 // the plain viewer may have begun a keyframe earlier
	if len(ptsOf[0]) > 0 {
		first = max(0, slices.Index(ptsOf[1], ptsOf[0][0]))
	}
	for i, p := range ptsOf[1] {
		if i >= first && i < len(ptsOf[1])-5 && !have[p] {
			o.missing++
		}
	}
	for k := range rest { // they may have begun at different keyframes
		if x := rest[1-k]; len(x) > 10*ts.PacketSize {
			if i := bytes.Index(rest[k], x[:10*ts.PacketSize]); i > 0 {
				rest[k] = rest[k][i:]
				break
			}
		}
	}
	n := min(len(rest[0]), len(rest[1]))
	o.sameRest, o.restLen = bytes.Equal(rest[0][:n], rest[1][:n]), len(rest[0])-len(rest[1])
	for _, r := range rec {
		o.bytes += len(r.b)
	}
	return o
}

type cvShow struct {
	j   *cardJob
	mg  *card.Merger
	m   *cardMgr
	end chan error // what Pass ended with
}

var cvShows atomic.Uint64

func cvStart(c *cvChan, m *cardMgr, seconds int, vpid uint16, delay int64) *cvShow {
	j := &cardJob{m: m, show: uplink.CardShow{ID: cvShows.Add(1), Seconds: seconds}, id: "x", lines: map[uint64]struct{}{1: {}}, done: make(chan struct{}), saw: map[uint64]struct{}{}, vpid: vpid, sight: time.Second}
	j.out = buffer.New(time.Second, 32<<20)
	j.out.Lag(12*time.Second, nil)
	j.out.Prebuffer(5 * time.Second)
	mg := card.NewMerger(vpid, j.out)
	mg.Seconds, mg.Delay = seconds, delay
	j.merger.Store(mg)
	m.mu.Lock()
	m.jobs["x"] = j
	m.mu.Unlock()
	m.active.Store(1)
	return &cvShow{j, mg, m, make(chan error, 1)}
}

// readers are two viewers' that begin behind the newest packets, at the same
// keyframe: the channel stands still meanwhile.
func (c *cvChan) readers(behind time.Duration) (a, b *buffer.Reader) {
	c.gate.Lock()
	defer c.gate.Unlock()
	a, ok := c.buf.NewReaderBehind(behind)
	b, ok2 := c.buf.NewReaderBehind(behind)
	if !ok || !ok2 {
		panic("no reader")
	}
	return a, b
}

// cvView reads the viewer's stream from rd; nap is called between reads.
func cvView(ctx context.Context, rd *buffer.Reader, m *cardMgr, line uint64, size int, nap func()) []cvRec {
	defer rd.Hold()()
	v := m.view("x", "", line, rd)
	v.since = time.Now().Add(-time.Hour)
	defer v.home()
	var out []cvRec
	b := make([]byte, size*ts.PacketSize)
	for {
		n, err := v.read(ctx, b, 5*time.Second)
		if err != nil {
			if ctx.Err() == nil {
				out = append(out, cvRec{b: nil})
			}
			return out
		}
		out = append(out, cvRec{time.Now(), bytes.Clone(b[:n])})
		if nap != nil {
			nap()
		}
	}
}

// TestCardViewRandom: cards whose variant is late by any time, makes no
// keyframe somewhere, and is stopped at any moment; viewers at the newest
// packets and behind, fast and with pauses.
func TestCardViewRandom(t *testing.T) {
	n, ran, entered := 8, atomic.Int32{}, atomic.Int32{}
	t.Cleanup(func() { // after the parallel ones
		if e, n := entered.Load(), ran.Load(); 2*e < n {
			t.Errorf("a viewer entered only %d of %d cards", e, n)
		}
	})
	if os.Getenv("IPTV_CARD_LONG") != "" {
		n = 48
	}
	for i := range n {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewSource(int64(i) + 100))
			g := &tstest.Gen{PTSDelay: 1 + r.Intn(3), GOP: []int{12, 25, 40, 50}[r.Intn(4)], AudioSkew: int64(r.Intn(3)) * -9000, ADTS: true}
			if r.Intn(3) == 0 {
				g.PCRPID = 0x1FFE
			}
			if r.Intn(2) == 0 {
				g.Audio2PID = 0x0109
			}
			if r.Intn(2) == 0 {
				g.Base = 1<<33 - int64(5+r.Intn(8))*ts.ClockHz
			}
			c := cvChannel(g, nil)
			defer func() { close(c.stop); <-c.done }()
			time.Sleep(4 * time.Second)
			m := newCardMgr(&Agent{})
			ctx, end := context.WithCancel(context.Background())
			behind := []time.Duration{0, 0, 2 * time.Second}[r.Intn(3)]
			size := []int{7, 64, 348}[r.Intn(3)]
			var slow func()
			if r.Intn(3) == 0 {
				next := time.Now().Add(time.Second)
				slow = func() {
					if time.Now().After(next) {
						time.Sleep(time.Duration(200+r.Intn(1500)) * time.Millisecond)
						next = time.Now().Add(time.Duration(r.Intn(2000)) * time.Millisecond)
					}
				}
			}
			var got, plain []cvRec
			var wg sync.WaitGroup
			wg.Add(2)
			rd1, rd2 := c.readers(behind)
			go func() { defer wg.Done(); got = cvView(ctx, rd1, m, 1, size, slow) }()
			go func() { defer wg.Done(); plain = cvView(ctx, rd2, m, 2, 348, nil) }()
			time.Sleep(300 * time.Millisecond)
			r2 := rand.New(rand.NewSource(int64(i)))
			sh := cvStart(c, m, 6, c.vpid, int64(g.PTSDelay)*3600)
			jctx, jend := context.WithCancel(ctx)
			rd, _ := c.buf.NewReader()
			at := rd.Seq()
			unhold := rd.Hold()
			t0 := time.Now()
			wg.Add(1)
			go func() { defer wg.Done(); defer unhold(); _ = sh.mg.Pass(jctx, rd) }()
			lag := time.Duration(40+r2.Intn(220)) * time.Millisecond
			fault := r2.Intn(4) // 0 none, 1 stop at any time, 2 stall, 3 no keyframe at some
			when := t0.Add(time.Duration(900+r2.Intn(6000)) * time.Millisecond)
			_ = at
			wg.Add(1)
			go func() {
				defer wg.Done()
				cc := uint8(0)
				if err := sh.mg.Variant(jctx, cvTables()); err != nil {
					t.Error(err)
				}
				c.mu.Lock()
				k := len(c.pics) - 1
				for k > 0 && !c.pics[k].key {
					k--
				}
				c.mu.Unlock()
				late, slowed := false, false
				for jctx.Err() == nil {
					now := time.Now()
					if fault == 1 && now.After(when) && !late {
						late = true
						sh.mg.Stop()
						return
					}
					if fault == 2 && now.After(when) && !slowed {
						slowed = true
						time.Sleep(time.Duration(300+r2.Intn(500)) * time.Millisecond)
					}
					c.mu.Lock()
					var p cvPic
					ok := k < len(c.pics)
					if ok {
						p = c.pics[k]
					}
					c.mu.Unlock()
					if !ok {
						time.Sleep(2 * time.Millisecond)
						continue
					}
					if d := time.Until(p.at.Add(lag)); d > 0 {
						time.Sleep(d)
					}
					k++
					key := p.key && !(fault == 3 && r2.Intn(2) == 0)
					if err := sh.mg.Variant(jctx, cvFrame(p.pts, key, &cc)); err != nil && !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
				}
			}()
			inside := false
			tick := time.NewTicker(10 * time.Millisecond)
			ended := false
			for time.Since(t0) < 13*time.Second {
				<-tick.C
				inside = inside || sh.j.inside.Load() > 0
				if _, b := sh.mg.Begun(); b && !ended && sh.mg.Late(time.Now()) {
					select {
					case <-sh.mg.Done():
					default:
						sh.mg.Stop()
					}
					ended = true
				}
			}
			ran.Add(1)
			if inside {
				entered.Add(1)
			}
			jend()
			sh.j.out.Close()
			time.Sleep(400 * time.Millisecond)
			left := sh.j.inside.Load()
			time.Sleep(3 * time.Second)
			end()
			wg.Wait()
			o := cvCheck(got, plain, c.vpid, t0)
			desc := fmt.Sprintf("gop %d delay %d skew %d pcrpid %#x base %d behind %v size %d slow %v lag %v fault %d inside %v left %d: %+v", g.GOP, g.PTSDelay, g.AudioSkew, g.PCRPID, g.Base, behind, size, slow != nil, lag, fault, inside, left, o)
			t.Log(desc)
			bad := o.ccErr > 0 || o.dtsBack > 0 || o.pcrBack > 0 || o.twice > 0 || !o.sameRest || o.missing > 13 || slow == nil && o.pause > 700*time.Millisecond
			if bad || slow == nil && left > 0 {
				t.Error("BAD " + desc)
			}
		})
	}
}

// cvRun runs a show over the channel with a variant lag behind; the returned
// func ends it.
func cvRun(t *testing.T, c *cvChan, sh *cvShow, lag time.Duration) (end func()) {
	ctx, stop := context.WithCancel(context.Background())
	rd, _ := c.buf.NewReader()
	unhold := rd.Hold()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); defer unhold(); sh.end <- sh.mg.Pass(ctx, rd) }()
	go func() {
		defer wg.Done()
		cc := uint8(0)
		_ = sh.mg.Variant(ctx, cvTables())
		c.mu.Lock()
		k := len(c.pics) - 1
		for k > 0 && !c.pics[k].key {
			k--
		}
		c.mu.Unlock()
		for ctx.Err() == nil {
			c.mu.Lock()
			ok := k < len(c.pics)
			var p cvPic
			if ok {
				p = c.pics[k]
			}
			c.mu.Unlock()
			if !ok {
				time.Sleep(2 * time.Millisecond)
				continue
			}
			time.Sleep(time.Until(p.at.Add(lag)))
			k++
			if sh.mg.Variant(ctx, cvFrame(p.pts, p.key, &cc)) != nil {
				return
			}
		}
	}()
	return func() { stop(); wg.Wait(); sh.j.out.Close(); sh.m.active.Store(0) }
}

// cvAudioFirst names the sound before the picture in the PMT.
func cvAudioFirst(g *tstest.Gen, b []byte) []byte {
	for p := b; len(p) > 0; p = p[ts.PacketSize:] {
		q := p[:ts.PacketSize]
		if ts.PID(q) == 0x0100 && ts.PUSI(q) {
			var s ts.Section
			sec, ok := s.Write(q)
			if !ok {
				panic("pmt")
			}
			m, _ := ts.ParsePMT(sec)
			m.Streams[0], m.Streams[1] = m.Streams[1], m.Streams[0]
			ts.BuildPMT(q, 0x0100, m, 3, ts.CC(q))
		}
	}
	return b
}

// TestCardViewSecondCardOtherPID: after a card the channel goes to a source
// that names its sound first (the picture has another PID then); the same
// connection gets a second card.
func TestCardViewSecondCardOtherPID(t *testing.T) {
	t.Parallel()
	c := &cvChan{}
	var swapped atomic.Bool
	c = cvChannel(&tstest.Gen{PTSDelay: 2, ADTS: true}, nil)
	defer func() { close(c.stop); <-c.done }()
	g2 := &tstest.Gen{PTSDelay: 2, ADTS: true, Base: 900000, AudioSkew: -9000}
	c.edit.Store(&cvEdit{next: func() []byte { return cvAudioFirst(g2, g2.Next()) }, on: &swapped})
	time.Sleep(4 * time.Second)
	m := newCardMgr(&Agent{})
	ctx, end := context.WithCancel(context.Background())
	var got, plain []cvRec
	var wg sync.WaitGroup
	wg.Add(2)
	rd1, rd2 := c.readers(0)
	go func() { defer wg.Done(); got = cvView(ctx, rd1, m, 1, 348, nil) }()
	go func() { defer wg.Done(); plain = cvView(ctx, rd2, m, 2, 348, nil) }()
	time.Sleep(200 * time.Millisecond)
	sh := cvStart(c, m, 5, norm.OutFirstPID, 7200)
	stop := cvRun(t, c, sh, 90*time.Millisecond)
	time.Sleep(8500 * time.Millisecond)
	stop()
	if len(sh.j.saw) != 1 {
		t.Error("the first card was not seen")
	}
	c.mu.Lock()
	c.vpid = norm.OutFirstPID + 1
	c.mu.Unlock()
	swapped.Store(true)
	time.Sleep(3 * time.Second)
	from := time.Now()
	sh = cvStart(c, m, 5, norm.OutFirstPID+1, 7200)
	stop = cvRun(t, c, sh, 90*time.Millisecond)
	time.Sleep(9 * time.Second)
	stop()
	if len(sh.j.saw) != 1 {
		t.Error("the second card was not seen")
	}
	time.Sleep(2 * time.Second)
	end()
	wg.Wait()
	cut := func(r []cvRec) (out []cvRec) {
		for _, x := range r {
			if x.at.After(from) {
				for p := x.b; len(p) > 0; p = p[ts.PacketSize:] {
					if ts.PID(p) != norm.OutFirstPID+1 {
						p[3] &= 0xF0 // the counters are looked at below
					}
				}
				out = append(out, x)
			}
		}
		return out
	}
	count := func(r []cvRec) (video, audio, cc int) {
		last := map[uint16]uint8{}
		for _, x := range r {
			for p := x.b; len(p) > 0; p = p[ts.PacketSize:] {
				id := ts.PID(p)
				if l, ok := last[id]; ok && ts.HasPayload(p[:ts.PacketSize]) && ts.CC(p) != (l+1)&15 {
					cc++
				}
				last[id] = ts.CC(p)
				if ts.PUSI(p) && id == norm.OutFirstPID+1 {
					video++
				} else if ts.PUSI(p) && id == norm.OutFirstPID {
					audio++
				}
			}
		}
		return
	}
	gv, ga, gc := count(got)
	pv, pa, pc := count(plain)
	t.Logf("in all: with the cards %d pictures, %d of sound, %d continuity errors; without %d, %d, %d", gv, ga, gc, pv, pa, pc)
	o := cvCheck(cut(got), cut(plain), norm.OutFirstPID+1, from)
	t.Logf("%+v", o)
	if gc != 0 || pc != 0 || gv != pv || ga != pa || o.dtsBack > 0 || o.twice > 0 {
		t.Error("the second card breaks the stream")
	}
}

// TestCardViewSlowLine: the variant ends just before a keyframe of a channel
// with one every two seconds, the longest there is a card for; the viewer's
// line carries little more than the channel's bytes. He gets the pictures
// since the last keyframe again and must not wait long for the new ones.
func TestCardViewSlowLine(t *testing.T) {
	for _, factor := range []float64{1.3, 2, 4} {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			g := &tstest.Gen{PTSDelay: 2, GOP: 50, ADTS: true, KeySize: 60000, FrameSize: 12000}
			c := cvChannel(g, nil)
			defer func() { close(c.stop); <-c.done }()
			time.Sleep(6 * time.Second)
			m := newCardMgr(&Agent{})
			ctx, end := context.WithCancel(context.Background())
			rate := factor * (12000*25 + 48000/2 + 250*25) * 1.06 // bytes a second
			var got, plain []cvRec
			var wg sync.WaitGroup
			wg.Add(2)
			view := func(line uint64, out *[]cvRec) {
				defer wg.Done()
				rd, _ := c.buf.NewReader()
				defer rd.Hold()()
				v := m.view("x", "", line, rd)
				v.since = time.Now().Add(-time.Hour)
				defer v.home()
				b := make([]byte, 348*ts.PacketSize)
				free := time.Now()
				for {
					n, err := v.read(ctx, b, 5*time.Second)
					if err != nil {
						return
					}
					if now := time.Now(); free.Before(now) {
						free = now
					}
					free = free.Add(time.Duration(float64(n) / rate * float64(time.Second)))
					time.Sleep(time.Until(free)) // the line
					*out = append(*out, cvRec{time.Now(), append([]byte(nil), b[:n]...)})
				}
			}
			go view(1, &got)
			go view(2, &plain)
			sh := cvStart(c, m, 20, norm.OutFirstPID, 7200)
			stop := cvRun(t, c, sh, 90*time.Millisecond)
			waitUntil(t, "a viewer is in the card", 15*time.Second, func() bool { return sh.j.inside.Load() > 0 })
			time.Sleep(time.Second)
			for near := false; !near; time.Sleep(2 * time.Millisecond) { // 50 ms before the next keyframe
				c.mu.Lock()
				for i := len(c.pics) - 1; i >= 0 && !near; i-- {
					if c.pics[i].key {
						near = time.Since(c.pics[i].at) > 1950*time.Millisecond
						break
					}
				}
				c.mu.Unlock()
			}
			from := time.Now()
			sh.mg.Stop()
			time.Sleep(7 * time.Second)
			end()
			wg.Wait()
			stop()
			pause := func(r []cvRec, pid uint16) (d time.Duration) {
				lat := map[int64]bool{}
				c.mu.Lock()
				for _, p := range c.pics {
					lat[p.pts] = true
				}
				c.mu.Unlock()
				last := from
				for _, x := range r {
					for p := x.b; len(p) > 0; p = p[ts.PacketSize:] {
						if q := p[:ts.PacketSize]; ts.PID(q) == pid && ts.PUSI(q) {
							if pts, _, _ := ts.PESTimes(q); pid == c.vpid && !lat[pts] || x.at.Before(from) {
								continue
							}
							d, last = max(d, x.at.Sub(last)), x.at
						}
					}
				}
				return d
			}
			if d, most := pause(got, c.vpid), map[float64]time.Duration{1.3: 1500, 2: 1100, 4: 700}[factor]*time.Millisecond; d > most {
				t.Errorf("no new picture for %v, want at most %v", d, most)
			}
			t.Logf("line %.1f times the channel: new pictures stop for %v, sound for %v (without the card %v, %v)", factor,
				pause(got, c.vpid).Round(time.Millisecond), pause(got, c.vpid+1).Round(time.Millisecond), pause(plain, c.vpid).Round(time.Millisecond), pause(plain, c.vpid+1).Round(time.Millisecond))
		})
	}
}

// TestCardViewRareKeyframes: a channel whose keyframes are further apart gets
// no card: nobody enters it.
func TestCardViewRareKeyframes(t *testing.T) {
	t.Parallel()
	c := cvChannel(&tstest.Gen{PTSDelay: 2, GOP: 60, ADTS: true}, nil)
	defer func() { close(c.stop); <-c.done }()
	time.Sleep(2 * time.Second)
	m := newCardMgr(&Agent{})
	ctx, end := context.WithCancel(context.Background())
	over := make(chan struct{})
	rd1, _ := c.readers(0)
	go func() { defer close(over); cvView(ctx, rd1, m, 1, 348, nil) }()
	sh := cvStart(c, m, 5, c.vpid, 7200)
	stop := cvRun(t, c, sh, 90*time.Millisecond)
	select {
	case err := <-sh.end:
		if !errors.Is(err, card.ErrRare) {
			t.Errorf("the card ended with %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Error("the card goes on")
	}
	if sh.j.inside.Load() != 0 {
		t.Error("a viewer is in the card")
	}
	stop()
	end()
	<-over
}

// TestCardViewOffsets: after a card another reader (the agent's successor)
// goes on with the channel where the viewer's ended; with the offsets he is
// handed over with, his continuity counters go on.
func TestCardViewOffsets(t *testing.T) {
	t.Parallel()
	c := cvChannel(&tstest.Gen{PTSDelay: 2, GOP: 25, ADTS: true}, nil)
	defer func() { close(c.stop); <-c.done }()
	time.Sleep(3 * time.Second)
	m := newCardMgr(&Agent{})
	rd, _ := c.buf.NewReader()
	defer rd.Hold()()
	v := m.view("x", "", 1, rd)
	v.since = time.Now().Add(-time.Hour)
	sh := cvStart(c, m, 20, c.vpid, 7200)
	stop := cvRun(t, c, sh, 90*time.Millisecond)
	ctx := context.Background()
	b, all := make([]byte, 348*ts.PacketSize), []byte(nil)
	read := func(until func() bool) {
		t.Helper()
		for t0 := time.Now(); !until(); {
			n, err := v.read(ctx, b, time.Second)
			if err != nil || time.Since(t0) > 15*time.Second {
				t.Fatal("no end", err)
			}
			all = append(all, b[:n]...)
		}
	}
	read(func() bool { return v.any }) // he is in the card
	in := time.Now()
	read(func() bool { return time.Since(in) > 700*time.Millisecond })
	v.home()
	stop()
	out := time.Now()
	read(func() bool { return time.Since(out) > 300*time.Millisecond })
	off := v.offsets()
	for len(all) < 8<<20 && time.Since(out) < 2*time.Second {
		n, err := rd.Read(ctx, b, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		for p := b[:n]; len(p) > 0; p = p[ts.PacketSize:] {
			off.add(p[:ts.PacketSize])
		}
		all = append(all, b[:n]...)
	}
	last, bad := map[uint16]uint8{}, 0
	for p := all; len(p) > 0; p = p[ts.PacketSize:] {
		q := p[:ts.PacketSize]
		if l, ok := last[ts.PID(q)]; ok && ts.HasPayload(q) && ts.CC(q) != (l+1)&15 {
			bad++
		}
		last[ts.PID(q)] = ts.CC(q)
	}
	if bad > 0 {
		t.Errorf("%d continuity errors, offsets %v", bad, off)
	}
}

// TestHandedViewerCounters: the new process adds what the old one says.
func TestHandedViewerCounters(t *testing.T) {
	r := newLBRig(t, newTestMain(t), 9, uplink.Policy{})
	pictures := func(cc ccOff) map[string]uint8 {
		conn, client := net.Pipe()
		go r.a.serveHanded(conn, viewerMeta{Channel: "demo", CC: cc})
		defer client.Close()
		got, p := map[string]uint8{}, make([]byte, ts.PacketSize)
		for range 3000 {
			if _, err := io.ReadFull(client, p); err != nil {
				t.Fatal(err)
			}
			if ts.PID(p) == norm.OutFirstPID && ts.PUSI(p) { // its timestamp is there once
				got[string(p[4:])] = ts.CC(p)
			}
		}
		return got
	}
	plain, moved, same := pictures(nil), pictures(ccOff{norm.OutFirstPID: 5}), 0
	for k, cc := range moved {
		if was, ok := plain[k]; ok {
			if same++; cc != (was+5)&15 {
				t.Fatalf("counter %d, the channel has %d", cc, was)
			}
		}
	}
	if same < 5 {
		t.Errorf("only %d packets to compare", same)
	}
}

// BenchmarkCardViewPackets: what a viewer's read costs after a card (the
// counters are renumbered for good).
func BenchmarkCardViewPackets(b *testing.B) {
	buf := buffer.New(time.Hour, 64<<20)
	g := &tstest.Gen{ADTS: true, FrameSize: 20000}
	nz := norm.New(norm.Options{}, func(p []byte, s bool) { buf.Append(p, s) })
	nz.Write(g.Frames(25))
	rd, _ := buf.NewReader()
	d := make([]byte, 348*ts.PacketSize)
	n, _ := rd.Read(context.Background(), d, time.Second)
	v := &cardView{vpid: norm.OutFirstPID, track: true, have: true, off: 3}
	b.SetBytes(int64(n))
	for range b.N {
		v.packets(d[:n])
	}
}

// TestCardViewKeepsNothing: what a viewer's connection keeps of a card that is over.
func TestCardViewKeepsNothing(t *testing.T) {
	t.Parallel()
	c := cvChannel(&tstest.Gen{PTSDelay: 2, ADTS: true}, nil)
	defer func() { close(c.stop); <-c.done }()
	time.Sleep(3 * time.Second)
	m := newCardMgr(&Agent{})
	ctx, end := context.WithCancel(context.Background())
	over := make(chan struct{})
	rd1, _ := c.readers(0)
	go func() { defer close(over); cvView(ctx, rd1, m, 1, 348, nil) }()
	freed := make(chan struct{})
	func() {
		sh := cvStart(c, m, 5, norm.OutFirstPID, 7200)
		sh.j.png = make([]byte, 200<<10)
		runtime.SetFinalizer(&sh.j.png[0], func(*byte) { close(freed) })
		stop := cvRun(t, c, sh, 90*time.Millisecond)
		time.Sleep(9 * time.Second)
		stop()
		m.mu.Lock()
		delete(m.jobs, "x")
		m.mu.Unlock()
	}()
	look := func() bool {
		for range 20 {
			runtime.GC()
			select {
			case <-freed:
				return true
			case <-time.After(50 * time.Millisecond):
			}
		}
		return false
	}
	if !look() {
		t.Error("a card that is over stays in memory while its viewer watches on")
	}
	end()
	<-over
}
