package streamlink

import (
	"context"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
)

// Cards over the picture for viewers whose app cannot draw them: the panel
// looks every few seconds at who watches what (the servers' reports), asks
// package cards what to show, and tells each server which viewers of which
// channel get which picture for how long. The server makes one copy of the
// channel with the picture in it for all of them
// (internal/engine/agent/cards.go) and answers in its next reports who saw
// it; only then is it counted. A server that has no room, a channel that
// cannot be copied, a viewer who left: nothing is shown and nothing counted,
// and the line comes again later.

const (
	cardEvery    = 5 * time.Second
	cardAnswerIn = 150 * time.Second // a show nobody answered is forgotten (the viewers come again)
)

// cardMain is the panel's side of the cards (Engine.mu).
type cardMain struct {
	svc     *cards.Service
	seq     uint64
	pending map[uint64]cardSent
}

type cardSent struct {
	show    cards.Show
	at      time.Time
	stopped bool // the server was told to end it
}

// RunCards shows the cards of svc until ctx ends.
func (e *Engine) RunCards(ctx context.Context, svc *cards.Service) {
	e.mu.Lock()
	// ids that do not meet those of an earlier run of the panel, which a
	// server may still report
	e.cardsM = cardMain{svc: svc, seq: uint64(time.Now().UnixMilli()) << 12, pending: map[uint64]cardSent{}}
	e.mu.Unlock()
	t := time.NewTicker(cardEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			e.cardTick(ctx, svc, now)
		}
	}
}

// cardTick plans and sends the shows of one round.
func (e *Engine) cardTick(ctx context.Context, svc *cards.Service, now time.Time) {
	for lb, m := range e.planCards(ctx, svc, now) {
		if e.hub.Send(lb, uplink.Message{Type: uplink.MsgCards, Cards: m}) {
			e.cardsStopped(m.Stop)
			continue
		}
		for _, s := range m.Shows { // not sent: as if the server had no room
			e.cardAnswer(ctx, lb, uplink.CardResult{ID: s.ID, State: uplink.CardBusy}, now)
		}
	}
}

// planCards is what each server is to do in this round.
func (e *Engine) planCards(ctx context.Context, svc *cards.Service, now time.Time) map[uint32]*uplink.Cards {
	active := svc.Active(ctx, now)
	byServer := e.stopCards(svc, now)
	if !active {
		return byServer
	}
	limit := svc.MaxVariants()
	var viewers []cards.Viewer
	free := map[uint32]int{}
	type seenAt struct {
		lb uint32
		ip string
	}
	var ips []seenAt
	e.mu.Lock()
	for id, sent := range e.cardsM.pending {
		if now.Sub(sent.at) > cardAnswerIn {
			delete(e.cardsM.pending, id)
		}
	}
	waiting := map[uint32]int{}
	for _, sent := range e.cardsM.pending {
		waiting[sent.show.Server]++
	}
	for id, l := range e.live {
		if s, ok := e.servers[id]; !ok || s.Status != StatusActive || !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		if l.rep.Cards == nil || !l.rep.Cards.Can {
			continue // an older server, or one without FFmpeg
		}
		free[id] = limit - max(l.rep.Cards.Running, waiting[id])
		for _, s := range l.rep.Sessions {
			if s.Archive || isTitle(s.Channel) || s.Line == 0 || s.Idle || s.Quality != "" { // a lower quality has no copy with the card
				continue
			}
			viewers = append(viewers, cards.Viewer{Server: id, Line: int64(s.Line), Channel: int64(s.Channel), Started: s.Started})
			ips = append(ips, seenAt{id, s.IP})
		}
	}
	e.mu.Unlock()
	if len(viewers) == 0 {
		return byServer
	}
	if e.o.Country != nil && svc.NeedsCountry(now) { // only when an announcement asks for countries
		for i := range viewers {
			viewers[i].Country = e.o.Country(ips[i].ip)
		}
	}
	shows, clips := svc.Plan(ctx, now, viewers, free)
	to := func(lb uint32) *uplink.Cards {
		if byServer[lb] == nil {
			byServer[lb] = &uplink.Cards{Pictures: map[string][]byte{}}
		}
		byServer[lb].Max = limit
		return byServer[lb]
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, sh := range shows {
		e.cardsM.seq++
		id := e.cardsM.seq
		e.cardsM.pending[id] = cardSent{show: sh, at: now}
		m := to(sh.Server)
		lines := make([]uint64, len(sh.Lines))
		for i, l := range sh.Lines {
			lines[i] = uint64(l)
		}
		m.Pictures[sh.Picture] = sh.PNG
		m.Shows = append(m.Shows, uplink.CardShow{ID: id, Channel: uint64(sh.Channel), Lines: lines, Picture: sh.Picture, Position: sh.Position, Seconds: sh.Seconds})
	}
	for _, c := range clips { // films the server does not have yet
		if slices.Contains(e.cardClips(c.Server, c.Channel, now), c.Picture) {
			continue
		}
		m := to(c.Server)
		m.Pictures[c.Picture] = c.PNG
		m.Clips = append(m.Clips, uplink.CardClip{Channel: uint64(c.Channel), Picture: c.Picture})
	}
	return byServer
}

// stopCards are the shows that run and are not wanted any more (their
// announcement was deleted or switched off): each server is told until
// the message went out (cardsStopped).
func (e *Engine) stopCards(svc *cards.Service, now time.Time) map[uint32]*uplink.Cards {
	out := map[uint32]*uplink.Cards{}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, sent := range e.cardsM.pending {
		if sent.stopped || now.Sub(sent.at) > cardAnswerIn || !svc.Withdrawn(sent.show, now) {
			continue
		}
		lb := sent.show.Server
		if out[lb] == nil {
			out[lb] = &uplink.Cards{Pictures: map[string][]byte{}}
		}
		out[lb].Stop = append(out[lb].Stop, id)
	}
	return out
}

// cardsStopped notes that a server was told to end these shows.
func (e *Engine) cardsStopped(ids []uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range ids {
		if sent, ok := e.cardsM.pending[id]; ok {
			sent.stopped = true
			e.cardsM.pending[id] = sent
		}
	}
}

// cardReport takes the answers in a server's report (each once: the server
// repeats them for a while). e.mu held.
func (e *Engine) cardReport(rep uplink.Report, now time.Time) {
	if rep.Cards == nil || len(rep.Cards.Results) == 0 || len(rep.Cards.Results) > 256 {
		return
	}
	if len(e.cardsM.pending) == 0 {
		return
	}
	results := rep.Cards.Results
	go func() { // it writes to the database
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		for _, r := range results {
			e.cardAnswer(ctx, rep.LB, r, now)
		}
	}()
}

// cardAnswer hands one answer to the cards, when the show was sent to that
// server and is not answered yet.
func (e *Engine) cardAnswer(ctx context.Context, lb uint32, r uplink.CardResult, now time.Time) {
	e.mu.Lock()
	sent, ok := e.cardsM.pending[r.ID]
	svc := e.cardsM.svc
	if ok && sent.show.Server == lb {
		delete(e.cardsM.pending, r.ID)
	}
	e.mu.Unlock()
	if !ok || sent.show.Server != lb || svc == nil {
		return
	}
	lines := make([]int64, 0, len(r.Lines))
	for _, l := range r.Lines {
		lines = append(lines, int64(l))
	}
	// a picture in another format than the copies are made in, or one too heavy for the server
	clip := r.State == uplink.CardUnfit && (r.Reason == card.UnfitCodec || r.Reason == card.UnfitWeak)
	svc.Result(ctx, sent.show, r.State, r.Reason, clip, lines, now)
}

// cardClips are the clips of cards server lb has for a channel (e.mu held).
func (e *Engine) cardClips(lb uint32, channel int64, now time.Time) (pictures []string) {
	l := e.live[lb]
	if l == nil || !l.connected || now.Sub(l.repAt) > reportFresh || l.rep.Cards == nil {
		return nil
	}
	for _, c := range l.rep.Cards.Clips {
		if c.Channel == uint64(channel) {
			pictures = append(pictures, c.Picture)
		}
	}
	return pictures
}

// cardBefore is what the address of a viewer that starts a channel on server
// lb gets when a card is to be shown before it: "" nearly always, and at once
// unless the server has such a clip for the channel.
func (e *Engine) cardBefore(ctx context.Context, lb uint32, line int64, ip string, channel int64) string {
	now := time.Now()
	e.mu.Lock()
	svc := e.cardsM.svc
	have := e.cardClips(lb, channel, now)
	e.mu.Unlock()
	if svc == nil || len(have) == 0 {
		return ""
	}
	w := cards.Where{Server: lb, Channel: channel}
	if e.o.Country != nil && svc.NeedsCountry(now) {
		w.Country = e.o.Country(ip)
	}
	if p := svc.ClipFor(ctx, line, w, func(p string) bool { return slices.Contains(have, p) }, now); p != "" {
		return "&card=" + p
	}
	return ""
}

// CardServers tells how many connected stream servers can show cards and
// how many cannot (an older version, or no FFmpeg).
func (e *Engine) CardServers() (can, cannot int) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, l := range e.live {
		if s, ok := e.servers[id]; !ok || s.Status != StatusActive || !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		if l.rep.Cards != nil && l.rep.Cards.Can {
			can++
		} else {
			cannot++
		}
	}
	return can, cannot
}

// CardWatching tells whether the line watches a live channel on a server of
// ours now (watching), and whether that server can show cards (can).
func (e *Engine) CardWatching(line int64) (watching, can bool) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if int64(s.Line) == line && !s.Archive && !isTitle(s.Channel) {
				watching, can = true, can || l.rep.Cards != nil && l.rep.Cards.Can
			}
		}
	}
	return watching, can
}
