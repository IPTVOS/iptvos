package agent

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// withTeletext adds a teletext stream to a recording of FFmpeg's: its entry in
// the PMT and a packet of it before every picture.
func withTeletext(t *testing.T, in []byte) []byte {
	t.Helper()
	const pid, video = 0x0222, 256
	var pmt ts.Section
	out := make([]byte, 0, len(in)+len(in)/50)
	pmtPID, n, cc := uint16(0x1000), 0, uint8(0)
	for p := in; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
		q := p[:ts.PacketSize]
		if ts.PID(q) == pmtPID {
			if sec, ok := pmt.Write(q); ok {
				m, ok := ts.ParsePMT(sec)
				if !ok {
					t.Fatal("the recording's PMT")
				}
				m.Streams = append(m.Streams, ts.Stream{Type: 0x06, PID: pid, Info: []byte{0x56, 5, 'd', 'e', 'u', 0x08, 0x88}})
				b := make([]byte, ts.PacketSize)
				if !ts.BuildPMT(b, pmtPID, m, 0, ts.CC(q)) {
					t.Fatal("no room in the PMT")
				}
				out = append(out, b...)
				continue
			}
		}
		if ts.PID(q) == video && ts.PUSI(q) {
			if pts, _, ok := ts.PESTimes(q); ok {
				b := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
				b[0], b[1], b[2], b[3] = ts.SyncByte, 0x40|pid>>8, pid&0xFF, 0x10|cc
				cc = (cc + 1) & 0x0F
				copy(b[4:], []byte{0, 0, 1, 0xBD, 0, 178, 0x84, 0x80, 0x24, 0x21 | byte(pts>>29)&0x0E, byte(pts >> 22), byte(pts>>14) | 1, byte(pts >> 7), byte(pts<<1) | 1})
				b[49], b[50], b[51], b[52], b[53] = 0x10, 0x03, 44, byte(n), byte(n>>8)
				n++
				out = append(out, b...)
			}
		}
		out = append(out, q...)
	}
	if n < 100 {
		t.Fatalf("%d pictures", n)
	}
	return out
}

// TestCardTracks: an interlaced channel and one with 50 pictures a second,
// each with two sound tracks, the first with teletext too. During a card every
// track but the picture is the channel's, byte for byte, nothing missing and
// nothing twice; the picture is there once from the card's first to its last.
func TestCardTracks(t *testing.T) {
	longCards(t)
	for _, name := range []string{"h264 1080i25, mp2 and ac3", "hevc 720p50, ac3 and aac"} {
		t.Run(name, func(t *testing.T) {
			b, tracks := cardSource(t, name), 3
			if name[:4] == "h264" {
				b, tracks = withTeletext(t, b), 4
			}
			s := &switchSource{}
			s.set(b)
			r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{AllStreams: true}, 16, 1)
			end := viewers(t, r, 1001, 1002)
			time.Sleep(3 * time.Second)
			t0 := time.Now()
			showCard(t, r, 6, 1001)
			waitUntil(t, "the card is over", 40*time.Second, func() bool { return len(cardResults(r)) > 0 })
			time.Sleep(2 * time.Second)
			t.Logf("%+v", cardResults(r))
			got := end()
			to := lastPicture(got[1002])
			w, plain := wayOf(got[1001], t0, to), wayOf(got[1002], t0, to)
			w.check(t, plain)
			w.decodes(t)
			if res := cardResults(r)[0]; res.State != uplink.CardShown || res.Reason != "" {
				t.Errorf("result %+v", res)
			}
			for pid := uint16(norm.OutFirstPID); pid < norm.OutFirstPID+uint16(tracks); pid++ {
				a, _, _ := unitsOf(got[1001], pid)
				p, _, _ := unitsOf(got[1002], pid)
				have := map[int64]unit{}
				for _, u := range a[:len(a)-1] {
					if _, twice := have[u.pts]; twice {
						t.Errorf("track %d: PTS %d twice", pid, u.pts)
					}
					have[u.pts] = u
				}
				if len(p) < 20 {
					t.Fatalf("track %d: %d units", pid, len(p))
				}
				lo, hi := ts.Add(a[0].pts, ts.ClockHz), ts.Add(a[len(a)-1].pts, -ts.ClockHz)
				missing, other, n := 0, 0, 0
				for _, u := range p {
					if ts.Diff(u.pts, lo) < 0 || ts.Diff(u.pts, hi) > 0 {
						continue
					}
					n++
					if x, ok := have[u.pts]; !ok {
						missing++
					} else if x.sum != u.sum {
						other++
					}
				}
				t.Logf("track %d: %d units, %d missing, %d not the channel's", pid, n, missing, other)
				if missing > 0 || pid > norm.OutFirstPID && other > 0 || pid == norm.OutFirstPID && other < 100 {
					t.Errorf("track %d is not as it should be", pid)
				}
			}
		})
	}
}

// TestCardSlowViewer: somebody whose connection stands still for some seconds
// in the middle of a card gets all of it afterwards, in order, and the other
// viewers of the same copy notice nothing.
func TestCardSlowViewer(t *testing.T) {
	longCards(t)
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	end := viewers(t, r, 1001, 1002)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var stall sync.Map
	slow := make(chan []timedChunk, 1)
	go func() {
		slow <- watchChannel(ctx, t, r, testNum, 1003, nil, func() {
			if _, ok := stall.LoadAndDelete("now"); ok {
				time.Sleep(4 * time.Second)
			}
		})
	}()
	time.Sleep(3 * time.Second)
	t0 := time.Now()
	showCard(t, r, 8, 1001, 1003)
	insideCard(t, r)
	time.Sleep(2500 * time.Millisecond)
	stall.Store("now", true)
	waitUntil(t, "the card is over", 40*time.Second, func() bool { return len(cardResults(r)) > 0 })
	time.Sleep(3 * time.Second)
	t.Logf("%+v", cardResults(r))
	stop()
	got := end()
	to := lastPicture(got[1002])
	plain := wayOf(got[1002], t0, to)
	wayOf(got[1001], t0, to).check(t, plain)
	w := wayOf(<-slow, t0, to)
	t.Logf("the slow one: %v", w)
	if w.ccErrors > 0 || w.dtsBack > 0 || w.ptsTwice > 0 || w.pcrBack > 0 {
		t.Error("the slow viewer's stream is out of order")
	}
	if w.pictures < plain.pictures-15 {
		t.Errorf("the slow viewer got %d pictures, the others %d", w.pictures, plain.pictures)
	}
	w.decodes(t)
}

// TestCardsAtTheLimit: cards on ten channels at once, two more than a server
// may ever make. Those without room are told so, those the computer is too
// slow for end early, and no viewer of any of the ten notices more than that.
func TestCardsAtTheLimit(t *testing.T) {
	longCards(t)
	const channels = 10
	s := &switchSource{}
	s.set(cardSource(t, "h264 576p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, channels)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	got := make([][2][]timedChunk, channels)
	var wg sync.WaitGroup
	for i := range channels {
		for k := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i][k] = watchChannel(ctx, t, r, testNum+uint64(i), uint64(1000+10*i+k), nil, nil)
			}()
		}
	}
	time.Sleep(4 * time.Second)
	t0 := time.Now()
	c := &uplink.Cards{Max: 8, Pictures: map[string][]byte{"p": cardPNG(t)}}
	for i := range channels {
		c.Shows = append(c.Shows, uplink.CardShow{ID: uint64(i + 1), Channel: testNum + uint64(i), Lines: []uint64{uint64(1000 + 10*i)}, Picture: "p", Position: "bottom", Seconds: 6})
	}
	r.m.hub.Send(r.id, uplink.Message{Type: uplink.MsgCards, Cards: c})
	most := 0
	waitUntil(t, "all ten are answered", 60*time.Second, func() bool {
		most = max(most, r.a.cards.report().Running)
		return len(cardResults(r)) == channels
	})
	time.Sleep(2 * time.Second)
	stop()
	wg.Wait()
	busy, shown, slow := 0, 0, 0
	for _, x := range cardResults(r) {
		t.Logf("%+v", x)
		switch {
		case x.State == uplink.CardBusy:
			busy++
		case x.State == uplink.CardShown && x.Reason == "":
			shown++
		case x.Reason == "slow":
			slow++
		default:
			t.Errorf("result %+v", x)
		}
	}
	t.Logf("at most %d at once: %d shown, %d too slow, %d without room", most, shown, slow, busy)
	if most > 8 || busy < channels-8 {
		t.Errorf("%d copies at once, %d without room", most, busy)
	}
	for i := range got {
		to := lastPicture(got[i][1])
		wayOf(got[i][0], t0, to).check(t, wayOf(got[i][1], t0, to))
	}
}

// TestCardWithoutMain: the connection to Main is gone in the middle of a card.
// It is shown to its end, and its answer is there when Main is back.
func TestCardWithoutMain(t *testing.T) {
	longCards(t)
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	end := viewers(t, r, 1001, 1002)
	time.Sleep(3 * time.Second)
	t0 := time.Now()
	showCard(t, r, 8, 1001)
	job := insideCard(t, r)
	time.Sleep(time.Second)
	r.m.goAway(r.id)
	select {
	case <-job.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the card does not end")
	}
	r.m.down.Store(false)
	waitUntil(t, "Main gets the answer", 30*time.Second, func() bool {
		rep, ok := r.m.lastReport(r.id)
		return ok && rep.Cards != nil && slices.ContainsFunc(rep.Cards.Results, func(x uplink.CardResult) bool {
			return x.State == uplink.CardShown && x.Reason == "" && slices.Equal(x.Lines, []uint64{1001})
		})
	})
	got := end()
	to := lastPicture(got[1002])
	w := wayOf(got[1001], t0, to)
	w.check(t, wayOf(got[1002], t0, to))
	w.decodes(t)
}

// TestCardStop: Main ends a show (its announcement was deleted): the viewers
// are back on the channel at once.
func TestCardStop(t *testing.T) {
	s := &switchSource{}
	s.set(cardSource(t, "h264 720p"))
	r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
	end := viewers(t, r, 1001, 1002)
	time.Sleep(3 * time.Second)
	t0 := time.Now()
	showCard(t, r, 20, 1001)
	job := insideCard(t, r)
	time.Sleep(4 * time.Second)
	r.m.hub.Send(r.id, uplink.Message{Type: uplink.MsgCards, Cards: &uplink.Cards{Stop: []uint64{1}}})
	select {
	case <-job.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the card goes on")
	}
	time.Sleep(3 * time.Second)
	if res := cardResults(r); len(res) != 1 || res[0].State != uplink.CardShown || !slices.Equal(res[0].Lines, []uint64{1001}) {
		t.Errorf("results %+v: the line had seen more than three seconds of it", res)
	}
	got := end()
	to := lastPicture(got[1002])
	w := wayOf(got[1001], t0, to)
	w.check(t, wayOf(got[1002], t0, to))
	w.decodes(t)
}

// TestCardFaultsHLS: whatever happens to a card's FFmpeg, an HLS player gets
// every segment, with the card or without, as fast as it must.
func TestCardFaultsHLS(t *testing.T) {
	longCards(t)
	for name, do := range map[string]func(){
		"FFmpeg dies":         func() { signalVariants(syscall.SIGKILL) },
		"FFmpeg stands still": func() { signalVariants(syscall.SIGSTOP) },
	} {
		t.Run(name, func(t *testing.T) {
			s := &switchSource{}
			s.set(cardSource(t, "h264 720p"))
			r := cardRigOf(t, ffxtest.Runner(t), s, channel.Config{}, 16, 1)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			type got struct {
				segs    map[string][]byte
				order   []string
				slowest time.Duration
			}
			res := [2]got{}
			var wg sync.WaitGroup
			for i := range res {
				wg.Add(1)
				go func() {
					defer wg.Done()
					g := got{}
					g.segs, g.order, g.slowest = watchHLSTimed(ctx, t, r, uint64(1001+i))
					res[i] = g
				}()
			}
			time.Sleep(6 * time.Second)
			showCard(t, r, 15, 1001)
			waitUntil(t, "the card shows", 15*time.Second, func() bool { return r.a.cards.active.Load() > 0 })
			time.Sleep(6 * time.Second)
			do()
			waitUntil(t, "the answer", 20*time.Second, func() bool { return len(cardResults(r)) > 0 })
			time.Sleep(8 * time.Second)
			signalVariants(syscall.SIGCONT)
			stop()
			wg.Wait()
			a, b := res[0], res[1]
			t.Logf("%+v; %d segments, the slowest took %v; without the card %d and %v", cardResults(r), len(a.order), a.slowest.Round(time.Millisecond), len(b.order), b.slowest.Round(time.Millisecond))
			if a.slowest > mostPicture+100*time.Millisecond {
				t.Errorf("a segment took %v", a.slowest)
			}
			if len(a.order) < len(b.order)-1 {
				t.Errorf("%d segments, the other player has %d", len(a.order), len(b.order))
			}
			var all []timedChunk
			for _, n := range a.order {
				all = append(all, timedChunk{time.Now(), a.segs[n]})
			}
			w := wayOf(all, time.Now(), time.Now())
			w.decodes(t)
			if w.dtsBack > 0 || w.ptsTwice > 0 {
				t.Errorf("the segments together are out of order: %v", w)
			}
		})
	}
}
