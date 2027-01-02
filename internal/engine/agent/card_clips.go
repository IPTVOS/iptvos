package agent

import (
	"bytes"
	"context"
	"image/png"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Cards as clips (card.Clip), for the channels no variant can be made of: Main
// asks for a clip of a channel and a card's picture while the channel runs,
// the agent makes it once, tells Main that it has it, and plays it in front of
// the channel for a viewer whose address names it (card=<the picture's
// name>). Nothing of it is made while a viewer waits: without a clip that
// fits, the channel begins as always.

const (
	cardParam    = "card"
	clipsKept    = 24
	clipKeep     = 12 * time.Hour
	clipAgain    = 15 * time.Minute // a clip that could not be made is tried again after this
	clipTimeout  = time.Minute
	clipMaxBytes = 8 << 20
	clipLook     = 8 * time.Second
	clipHead     = 4 << 20 // of the channel's output is looked at for its format
	clipAround   = 1 << 20 // on each side of the viewer's start is looked at for the channel's sound
)

type clipKey struct {
	channel uint64
	picture string
}

type clipEntry struct {
	at   time.Time
	clip *card.Clip // nil: it is being made, or could not be
	busy bool
}

// wantClips makes the clips Main asks for that are not there (m.mu held).
func (m *cardMgr) wantClips(c *uplink.Cards, now time.Time) {
	for k, e := range m.clips {
		if !e.busy && (now.Sub(e.at) > clipKeep || e.clip == nil && now.Sub(e.at) > clipAgain) {
			delete(m.clips, k)
		}
	}
	for _, w := range c.Clips {
		k := clipKey{w.Channel, w.Picture}
		if _, there := m.clips[k]; there || !pictureName(w.Picture) || len(m.clips) >= clipsKept || m.making ||
			m.a.pics.cpu.Load() >= m.busyCPU || m.a.ho.frozen() || !m.a.pics.tool.Load() {
			continue // Main asks again
		}
		pic := c.Pictures[w.Picture]
		cfg, err := png.DecodeConfig(bytes.NewReader(pic))
		if err != nil || !fitsPicture(pic, cfg) {
			continue
		}
		e := &clipEntry{at: now, busy: true}
		m.clips[k], m.making = e, true
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			clip, err := m.makeClip(w.Channel, pic, cfg.Width, cfg.Height)
			if err != nil {
				m.a.log.Info("card: no clip for this channel", "channel", w.Channel, "why", err)
			}
			m.mu.Lock()
			e.clip, e.busy, m.making = clip, false, false
			m.mu.Unlock()
		}()
	}
}

// pictureName tells whether s is a name Main gives a picture: letters and
// digits, as it stands in a viewer's address.
func pictureName(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return s != "" && len(s) <= 64
}

func (m *cardMgr) makeClip(num uint64, pic []byte, w, h int) (*card.Clip, error) {
	a := m.a
	ch := a.runningChannel(a.tab().byNum[num])
	if ch == nil {
		return nil, errUnknown
	}
	ctx, cancel := context.WithTimeout(a.ctx, clipTimeout)
	defer cancel()
	head := ch.Peek(clipHead)
	pr := probe.Probe(head)
	for until := time.Now().Add(clipLook); !pr.Complete && time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(clipLook / 16):
		}
		head = ch.Peek(clipHead) // right after a keyframe there is too little of the channel to know its format
		pr = probe.Probe(head)
	}
	var sound *probe.Audio
	if len(pr.Audio) > 0 {
		sound = &pr.Audio[0]
	}
	file, err := m.file(pic)
	if err != nil {
		return nil, err
	}
	args, err := card.ClipArgs(pr.Video, sound, file, w, h)
	if err != nil {
		return nil, err
	}
	raw, err := a.ff.Film(ctx, args, clipMaxBytes) // once, and everything else on the server goes first
	if err != nil {
		return nil, err
	}
	return card.NewClip(raw, head)
}

// clipFor is the clip of a card for channel id (nil: none).
func (m *cardMgr) clipFor(id, picture string) *card.Clip {
	if picture == "" {
		return nil
	}
	num := m.a.tab().configs[id].Num
	m.mu.Lock()
	defer m.mu.Unlock()
	if e := m.clips[clipKey{num, picture}]; e != nil {
		return e.clip
	}
	return nil
}

// clipList are the clips that are ready, for the report (m.mu held).
func (m *cardMgr) clipList() (out []uplink.CardClip) {
	for k, e := range m.clips {
		if e.clip != nil {
			out = append(out, uplink.CardClip{Channel: k.channel, Picture: k.picture})
		}
	}
	return out
}
