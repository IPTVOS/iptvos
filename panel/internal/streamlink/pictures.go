package streamlink

import (
	"crypto/sha256"
	"encoding/json"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Live pictures: a small still picture of every running live channel for the
// panel's channel list and editor. The stream servers make them from the
// channels' own output (internal/engine/agent/pictures.go); nothing is
// started or kept running for them.
//
// The panel picks one server per channel: the channel's thumbnail server
// while it runs the channel, else one of those that run it. It keeps only the
// newest picture of a channel, in memory, and drops it once the channel has
// not run for a while. Adult channels have none, and neither have Direct
// Stream channels (the servers only pass their bytes on).

// Timing and limits of the live pictures.
const (
	picEvery    = 45 * time.Second // between two pictures of a channel
	picAssign   = 3 * time.Second  // how often the servers' lists are made anew
	picAfterRun = 5 * time.Minute  // a picture stays this long after its channel last ran
	picMaxAge   = time.Hour        // and is dropped when no new one came for this long (a small server with very many channels takes half an hour for a round)
	picMemory   = 64 << 20         // bytes of all pictures; the oldest go first
)

// picMain is the panel's side of the live pictures (Engine.mu).
type picMain struct {
	off      bool // settingPics
	at       time.Time
	assigned map[string]uint32 // channel id → the server that makes its picture
	shots    map[string]*shot
	size     int // bytes of shots
	max      int // picMemory; another limit in tests
}

// shot is a channel's newest picture. jpeg is never changed.
type shot struct {
	jpeg []byte
	at   time.Time // when it came
	ran  time.Time // when its channel was last seen running
}

// pictureOf tells whether a channel may have a picture (e.mu held): a live
// channel that is on, not for adults and not a Direct Stream.
func (e *Engine) pictureOf(id string) bool {
	c, ok := e.chanInfo[id]
	return !e.pics.off && ok && !c.Adult && !c.Opts.DirectStream
}

// pictureTick gives every server its list and drops old pictures (the main
// loop, every tick).
func (e *Engine) pictureTick(now time.Time) {
	type send struct {
		id   uint32
		list []string
		h    [32]byte
	}
	var sends []send
	e.mu.Lock()
	if now.Sub(e.pics.at) < picAssign && !now.Before(e.pics.at) {
		e.mu.Unlock()
		return
	}
	e.pics.at = now
	lists := e.assignPictures(now)
	for id, l := range e.live {
		if !l.connected || !l.rep.Pictures {
			continue
		}
		var h [32]byte // as after a reconnect: the server has no list
		if len(lists[id]) > 0 {
			b, _ := json.Marshal(lists[id])
			h = sha256.Sum256(b)
		}
		if l.picHash != h {
			l.picHash = h // before sending: a reconnect meanwhile clears it again
			sends = append(sends, send{id, lists[id], h})
		}
	}
	e.mu.Unlock()
	for _, s := range sends {
		if e.hub.Send(s.id, uplink.Message{Type: uplink.MsgPictures, Pictures: &uplink.Pictures{
			EverySeconds: int(picEvery / time.Second), Channels: s.list}}) {
			continue
		}
		e.mu.Lock()
		if l := e.live[s.id]; l != nil && l.picHash == s.h {
			l.picHash = sha256.Sum256(nil) // not sent: again at the next round
		}
		e.mu.Unlock()
	}
}

// assignPictures picks the server of each running channel, notes which
// channels run and drops what is old (e.mu held). It returns the channels per
// server, sorted.
func (e *Engine) assignPictures(now time.Time) map[uint32][]string {
	on := map[string][]uint32{} // channel → the servers that run it and can make pictures
	for id, l := range e.live {
		if s, ok := e.servers[id]; !ok || s.Status != StatusActive || !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, cs := range l.rep.ChannelStates {
			if cs.State != uplink.ChannelRunning || !e.pictureOf(cs.ID) {
				continue
			}
			if s := e.pics.shots[cs.ID]; s != nil {
				s.ran = now
			}
			if l.rep.Pictures {
				on[cs.ID] = append(on[cs.ID], id)
			}
		}
	}
	lists := map[uint32][]string{}
	assigned := make(map[string]uint32, len(on))
	give := func(ch string, id uint32) {
		assigned[ch] = id
		lists[id] = append(lists[id], ch)
	}
	var open []string
	for ch, ids := range on {
		if own := e.confs[e.chanInfo[ch].ID].Thumbnail; own != 0 && slices.Contains(ids, own) {
			give(ch, own)
		} else if cur := e.pics.assigned[ch]; cur != 0 && slices.Contains(ids, cur) {
			give(ch, cur)
		} else {
			open = append(open, ch)
		}
	}
	slices.Sort(open)
	for _, ch := range open { // the server with the fewest
		give(ch, slices.MinFunc(on[ch], func(a, b uint32) int {
			if d := len(lists[a]) - len(lists[b]); d != 0 {
				return d
			}
			return int(int64(a) - int64(b))
		}))
	}
	for _, l := range lists {
		slices.Sort(l)
	}
	e.pics.assigned = assigned
	for ch, s := range e.pics.shots {
		if !e.pictureOf(ch) || now.Sub(s.ran) > picAfterRun || now.Sub(s.at) > picMaxAge {
			e.dropPicture(ch)
		}
	}
	return lists
}

func (e *Engine) dropPicture(ch string) {
	if s := e.pics.shots[ch]; s != nil {
		e.pics.size -= len(s.jpeg)
		delete(e.pics.shots, ch)
	}
}

// onPicture takes a picture from a server (the hub checked that it is a small
// JPEG). Only the server that was asked for the channel gets one in.
func (e *Engine) onPicture(lb uint32, ch string, jpeg []byte) bool {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pics.assigned[ch] != lb || !e.pictureOf(ch) {
		return false
	}
	if s, ok := e.servers[lb]; !ok || s.Status != StatusActive {
		return false
	}
	e.dropPicture(ch)
	limit := e.pics.max
	if limit == 0 {
		limit = picMemory
	}
	for e.pics.size+len(jpeg) > limit && len(e.pics.shots) > 0 {
		oldest := ""
		for id, s := range e.pics.shots {
			if oldest == "" || s.at.Before(e.pics.shots[oldest].at) {
				oldest = id
			}
		}
		e.dropPicture(oldest)
	}
	if e.pics.shots == nil {
		e.pics.shots = map[string]*shot{}
	}
	e.pics.shots[ch] = &shot{jpeg: jpeg, at: now, ran: now}
	e.pics.size += len(jpeg)
	return true
}

// LivePictures tells whether live pictures are on, and when the newest
// picture of each channel came.
func (e *Engine) LivePictures() (on bool, at map[int64]time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	at = make(map[int64]time.Time, len(e.pics.shots))
	for ch, s := range e.pics.shots {
		if e.pictureOf(ch) {
			at[e.chanInfo[ch].ID] = s.at
		}
	}
	return !e.pics.off, at
}

// LivePicture is the newest picture of a channel (a JPEG the caller must not
// change) and when it came.
func (e *Engine) LivePicture(id int64) (jpeg []byte, at time.Time, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := chanID(id)
	s := e.pics.shots[ch]
	if s == nil || !e.pictureOf(ch) {
		return nil, time.Time{}, false
	}
	return s.jpeg, s.at, true
}
