package agent

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// cardView is an MPEG-TS viewer's way through the cards: it reads the
// channel, a variant while a card shows for its line, and the channel again.
//
// Into the variant it goes at a keyframe K of the channel. The variant has K a
// moment later; until then the viewer gets everything of the channel but the
// picture. The same holds inside the variant (card.Merger), so neither sound
// nor clock ever wait. At the card's end E he has got more of them than the
// channel had before E: the picture goes on from E and the others from where
// he is. They are counted for that (idx, sent): the channel and the variant
// have the same ones in the same order.
//
// When the variant ends early or falls behind (Merger.Stop) the viewer goes on
// with the channel's picture at once. The next keyframe may be seconds away,
// so he gets the channel from the last one on: the pictures he has seen
// already come again, which his decoder needs, their times pressed together so
// that they pass within the blink between two pictures (press). Nothing of
// the channel is missing and no clock goes back.
type cardView struct {
	m     *cardMgr
	id    string
	line  uint64
	sid   string
	since time.Time

	rd     *buffer.Reader // what the viewer reads: own, or a variant's
	own    *buffer.Reader // the channel's; on a variant it holds the viewer's place in the channel
	unhold func()         // of a variant's reader
	base   int            // skips of the variants' readers before
	wait   *cardJob       // he waits for its keyframe at key, since asked
	key    int64
	asked  time.Time
	job    *cardJob  // he reads its variant
	pair   card.Pair // and the last start point of it he came by
	past   *cardJob  // the show he saw, or gave up

	n     int // bytes of the last read, still in the caller's buffer
	vpid  uint16
	track bool // the packets are looked at

	// the picture's continuity counters go on in one row
	have bool  // last is set
	last uint8 // the last counter sent
	off  uint8 // added to the stream's
	turn bool  // the stream changed: off is set anew at its first packet

	// the others (card.IsOther): each once
	idx  int64 // the number of the next one in the stream read
	sent int64 // he has got the ones before this number

	// the picture
	mute  bool  // none of it
	until int64 // muted up to this start point of the channel (0: no such)
	lead  int   // back on the channel: leadKey, leadDrop
	lkey  int64 // the PTS of the keyframe he came back at
	drop  bool  // the running picture is left out
	pts   int64 // the newest picture he saw of the variant
	dts   int64
	any   bool // he saw one
	saw   bool // he is counted

	// pictures that come again (press)
	again        bool
	fromP, fromD int64 // the times of the keyframe they begin with
}

// Back on the channel: pictures that come after the keyframe but are shown
// before it lean on pictures before it, which the viewer does not have; he
// saw them in the variant. They are left out.
const (
	leadKey  = iota + 1 // the next picture is the keyframe
	leadDrop            // pictures shown before it are left out, up to the first one shown after it
)

// view returns the viewer's way through the cards; rd is its reader of the
// channel.
func (m *cardMgr) view(id, sid string, line uint64, rd *buffer.Reader) *cardView {
	return &cardView{m: m, id: id, sid: sid, line: line, rd: rd, own: rd, since: time.Now()}
}

func (v *cardView) skips() int {
	n := v.base + v.own.Skips
	if v.rd != v.own {
		n += v.rd.Skips
	}
	return n
}

// home takes the viewer back to the channel, wherever he is (the connection
// ends, or the agent hands over).
func (v *cardView) home() {
	if v.wait != nil {
		v.noVariant()
	}
	if v.job != nil {
		v.lost()
	}
}

// pressRoom is the time the pictures that come again share: less than lies
// between two pictures of any channel.
const pressRoom = ts.ClockHz / 90

// press moves a time of a picture that comes again (it begins at from; the
// viewer has got the pictures up to last) between last and the next picture's:
// the order stays and no two are the same. Later ones stay as they are.
func press(t, from, last int64) int64 {
	if ts.Diff(t, last) > 0 {
		return t
	}
	return ts.Add(last, 1+ts.Diff(t, from)*pressRoom/(ts.Diff(last, from)+1))
}

// packets makes the changes between the channel and a variant invisible in
// b; it returns how much of b is left.
func (v *cardView) packets(b []byte) int {
	n := 0
	keep := func(p []byte) {
		if &p[0] != &b[n] {
			copy(b[n:], p)
		}
		n += ts.PacketSize
	}
	for r := b; len(r) >= ts.PacketSize; r = r[ts.PacketSize:] {
		p := r[:ts.PacketSize]
		pic, pay := ts.PID(p) == v.vpid, ts.HasPayload(p)
		if card.IsOther(p, v.vpid) {
			v.idx++
			if v.idx <= v.sent { // he has it
				if !pic || !pay {
					continue
				}
				card.DropPCR(p)
			} else {
				v.sent = v.idx
			}
		}
		if !pic {
			keep(p)
			continue
		}
		clockOnly := func() {
			if _, clock := ts.PCR(p); clock {
				card.PCROnly(p)
				ts.SetCC(p, v.last)
				keep(p)
			}
		}
		if v.mute {
			clockOnly()
			continue
		}
		if v.turn && v.have {
			want := v.last
			if pay {
				want = (v.last + 1) & 0x0F
			}
			v.off = (want - ts.CC(p)) & 0x0F
			v.turn = false
		}
		if ts.PUSI(p) {
			if pts, dts, ok := ts.PESTimes(p); ok {
				v.picture(p, pts, dts)
			}
		}
		if v.drop {
			if pay {
				v.off = (v.off - 1) & 0x0F
			}
			clockOnly()
			continue
		}
		if v.off != 0 {
			ts.SetCC(p, ts.CC(p)+v.off)
		}
		v.last, v.have = ts.CC(p), true
		keep(p)
	}
	return n
}

// picture is called for the first packet of a picture that may go out.
func (v *cardView) picture(p []byte, pts, dts int64) {
	if v.job != nil {
		v.pts, v.dts, v.any = pts, dts, true
		if !v.saw && ts.Diff(pts, v.fromP) >= int64(v.job.sight)*ts.ClockHz/int64(time.Second) {
			v.saw = true
			v.job.sawBy(v.line)
		}
		return
	}
	switch {
	case v.lead == leadKey:
		v.lkey, v.lead = pts, leadDrop
		v.fromP, v.fromD = pts, dts
	case v.lead == leadDrop && ts.Diff(pts, v.lkey) < 0:
		v.drop = true
	case v.lead != 0:
		v.lead, v.drop = 0, false
	}
	if v.again {
		if ts.Diff(dts, v.pts) > 0 {
			v.again = false
			return
		}
		ts.StampPES(p, press(pts, v.fromP, v.pts), press(dts, v.fromD, v.dts))
	}
}

// settled tells whether the viewer gets the channel as it is.
func (v *cardView) settled() bool {
	return !v.turn && !v.mute && v.lead == 0 && !v.again && v.idx >= v.sent
}

// learn notes the picture's counter in packets that went out as they are.
func (v *cardView) learn(b []byte) {
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		if p := b[:ts.PacketSize]; ts.PID(p) == v.vpid {
			v.last, v.have = ts.CC(p), true
		}
	}
}

// read is the viewer's next packets.
func (v *cardView) read(ctx context.Context, b []byte, idle time.Duration) (int, error) {
	n, err := v.next(ctx, b, idle)
	v.n = n
	return n, err
}

func (v *cardView) next(ctx context.Context, b []byte, idle time.Duration) (int, error) {
	for {
		if v.wait != nil || v.job != nil {
			read := v.onVariant
			if v.wait != nil {
				read = v.waiting
			}
			if n, done, err := read(ctx, b, idle); done {
				return n, err
			}
			continue
		}
		if v.until > 0 { // up to the start point where the picture goes on
			n, mark, err := v.own.ReadMarked(ctx, b, idle)
			if err != nil {
				return n, err
			}
			if mark.Start && v.own.Seq()-int64(n/ts.PacketSize) >= v.until {
				v.mute, v.until, v.turn, v.lead = false, 0, true, leadKey
			}
			if n = v.packets(b[:n]); n > 0 {
				return n, nil
			}
			continue
		}
		var j *cardJob
		if v.line != 0 {
			if j = v.m.jobFor(v.id, v.line); j == v.past || j != nil && time.Since(v.since) < v.m.minWatch {
				j = nil
			}
		}
		if j == nil {
			n, err := v.own.Read(ctx, b, idle)
			if err != nil || !v.track {
				return n, err
			}
			if n = v.packets(b[:n]); v.settled() && v.off == 0 { // in step with the channel again
				v.track, v.have = false, false
			}
			if n == 0 {
				continue
			}
			return n, nil
		}
		// a card is there for this viewer: up to a keyframe, then the variant from the same keyframe
		if v.track = true; !v.have { // the counters go on from what was sent last
			v.vpid = j.vpid
			v.learn(b[:v.n])
		}
		n, mark, err := v.own.ReadMarked(ctx, b, idle)
		if err != nil {
			return n, err
		}
		if mark.Start && v.have && v.settled() {
			now, seq := time.Now(), v.own.Seq()-int64(n/ts.PacketSize)
			if _, st := j.merger.Load().Ask(seq, false, now); st == card.Have || st == card.Soon {
				v.wait, v.key, v.asked = j, seq, now
				v.idx, v.sent, v.mute = 0, 0, true // counted from here until the variant says how many there were before
			}
		}
		if n = v.packets(b[:n]); n > 0 {
			return n, nil
		}
	}
}

// waiting: the viewer is at a keyframe of the channel the variant will have in
// a moment. done is false when he is in the variant now, or back on the
// channel, and nothing was read.
func (v *cardView) waiting(ctx context.Context, b []byte, idle time.Duration) (n int, done bool, err error) {
	j, now := v.wait, time.Now()
	p, st := j.merger.Load().Ask(v.key, true, now)
	switch {
	case st == card.Have && v.idx >= p.Sent-p.Before: // he has the others the variant had before this keyframe
		crd, ok := j.out.NewReaderAt(p.Carded)
		if !ok {
			v.noVariant()
			return 0, false, nil
		}
		v.rd, v.unhold, v.job, v.wait = crd, crd.Hold(), j, nil
		v.own.MoveTo(p.Channel)
		v.pair, v.fromP, v.any, v.saw = p, p.PTS, false, false
		v.idx, v.sent = p.Sent, v.sent+p.Before
		v.mute, v.turn = false, true
		j.inside.Add(1)
		v.m.a.lb.readsFrom(v.sid, crd)
		return 0, false, nil
	case st != card.Have && st != card.Soon || now.Sub(v.asked) > cardEnterWait:
		v.noVariant()
		return 0, false, nil
	}
	n, err = v.own.Read(ctx, b, min(idle, cardPoll))
	if errors.Is(err, buffer.ErrIdle) && now.Sub(v.asked) < idle {
		return 0, false, nil
	}
	if err != nil {
		return n, true, err
	}
	n = v.packets(b[:n])
	return n, n > 0, nil
}

// cardPoll is how often a viewer that waits for the variant's keyframe looks
// for it while the channel sends nothing.
const cardPoll = 10 * time.Millisecond

// noVariant: the keyframe did not come. The picture goes on from there with
// the channel's own.
func (v *cardView) noVariant() {
	v.past, v.wait = v.wait, nil
	v.mute, v.turn = false, true
	if v.own.MoveTo(v.key) {
		v.idx = 0
		return
	}
	v.idx, v.sent, v.lead = 0, 0, leadKey // he lost his place: the reader goes to the newest keyframe
}

// onVariant reads the variant; done is false when the viewer went back to
// the channel and nothing was read.
func (v *cardView) onVariant(ctx context.Context, b []byte, idle time.Duration) (n int, done bool, err error) {
	n, mark, err := v.rd.ReadMarked(ctx, b, idle)
	if err != nil {
		if ctx.Err() != nil {
			return 0, true, err
		}
		v.lost()
		return 0, false, nil
	}
	if mark.Start {
		mg := v.job.merger.Load()
		if p, ok := mg.Pair(v.rd.Seq() - int64(n/ts.PacketSize)); ok {
			held := v.own.MoveTo(p.Channel)
			if held {
				v.pair = p
			}
			if end, over := mg.End(); over && p.Channel >= end {
				if !held {
					v.lost()
					return 0, false, nil
				}
				v.leave()
				v.idx, v.turn, v.lead = p.Before, true, leadKey
				return 0, false, nil
			}
			v.idx, v.sent = p.Sent, max(v.sent, p.Sent) // the same, unless he fell out of the variant's buffer
		}
	}
	n = v.packets(b[:n])
	return n, n > 0, nil
}

// leave gives the variant's reader back.
func (v *cardView) leave() {
	v.base += v.rd.Skips
	v.unhold()
	v.job.inside.Add(-1)
	v.rd, v.unhold, v.past, v.job = v.own, nil, v.job, nil
	v.drop = false
	v.m.a.lb.readsFrom(v.sid, v.own)
}

// lost: the variant ended before the card did. The viewer has its pictures up
// to pts and goes on with the channel's.
func (v *cardView) lost() {
	p, mg := v.pair, v.job.merger.Load()
	v.leave()
	v.turn = true
	if !v.own.MoveTo(p.Channel) { // he lost his place: the reader goes to the newest keyframe
		v.idx, v.sent, v.lead = 0, 0, leadKey
		return
	}
	v.idx = p.Before
	if !v.any { // not a picture came: the channel's keyframe is his next one
		return
	}
	if at, ok := mg.After(p.Channel, v.pts, int64(cardSkip)*ts.ClockHz/int64(time.Second)); ok {
		v.mute, v.until = true, at
		return
	}
	v.lead, v.again = leadKey, true
}
