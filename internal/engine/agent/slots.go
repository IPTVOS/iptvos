package agent

// The provider account pool (#119, plan 21 §3.1). A source Main marks as
// pooled (uplink Source.Pool, protocol 14) is opened only with a slot from
// Main: the agent asks Main (POST /lb/v1/slot) before it reads the
// provider, Main picks an account of the provider with a free connection
// and answers with the source URL in that account's login, and the agent
// opens that URL. Main refuses when every account is full; the start then
// fails in plain words (a viewer gets a 503 that says so).
//
// A slot is held per channel and provider ("<channel>/<provider>") while
// the channel reads that provider here: a reconnect or a joint uses the
// same slot (and account) without asking again, so a running channel
// keeps going while Main is away. When the channel stops the slot goes
// back at once; when it only stopped reading the provider (a backup of
// another provider plays, its route made it a relay) it goes back after
// slotLinger. While a backup plays, the channel tries its primary source
// beside it: that is a second connection, so it takes a slot of its own (a
// channel has two holders, "<channel>/<provider>" and the same with
// "/return"); refused, the primary is not tried. Of two, the one no longer
// used goes back at once. Each Direct Stream viewer holds a slot of its own
// ("<channel>/<provider>/<session>"). Relays read the source node, never
// the provider: they hold none. The report lists the slots held, so Main
// frees what an LB no longer holds and learns what it holds after a
// restart. The granted URLs carry credentials: they are opened, never
// logged or reported.

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// slotLinger is how long a channel's slot stays after its last session of
// the provider ended while the channel runs on.
const slotLinger = 30 * time.Second

// slotRefusedFor is how long a refusal makes the channel's failed start a
// "provider full" answer for its viewers.
const slotRefusedFor = 15 * time.Second

// errSlotFull is a refused slot: every account of the provider is full.
var errSlotFull error = busyError(errProviderFull)

// errSlotUnavailable: Main did not answer the slot request.
var errSlotUnavailable error = busyError("no provider connection: the panel did not answer")

// busyError is a refused slot: the source itself was not read.
type busyError string

func (e busyError) Error() string      { return string(e) }
func (busyError) Is(target error) bool { return target == channel.ErrBusy }

type heldSlot struct {
	playlist   bool // a title: a link of its playlist was read (titlePlaylist)
	prov, acct int64
	urls       map[string]string // the source URL as Main sent it → as granted
	n          int               // sessions using it now
	ended      bool              // the channel stopped: back with the last release
	linger     *time.Timer
	keep       time.Duration // how long it stays after its last use (0: slotLinger)
	// a title's viewer (kept from another title of the same address)
	line, num uint64
	ip        netip.Addr
	src       uplink.VODSource
	told      bool // a report said that nobody reads it: Main may have given it away
}

type slotState struct {
	mu      sync.Mutex
	held    map[string]*heldSlot
	refused map[string]time.Time // channel → its last refused slot
	// releasing: holders whose release is on its way to Main; a new
	// request for one waits for it, so Main never sees them crossed
	releasing map[string]chan struct{}
	linger    time.Duration // tests shorten it (0: slotLinger)
	// ask is Main's answer to a request (tests replace it); nil: the
	// agent has no link to Main and opens every source as it is.
	ask func(ctx context.Context, req uplink.SlotRequest) (uplink.SlotGrant, error)
}

// slotReturn is the sid of a channel's second holder: the primary source
// tried beside the playing one. Main knows it (streamlink's pool.go).
const slotReturn = "return"

func slotHolder(ch string, prov int64, sid string) string {
	h := ch + "/" + strconv.FormatInt(prov, 10)
	if sid != "" {
		h += "/" + sid
	}
	return h
}

// slotAsk is how this agent asks Main (nil outside LB mode).
func (a *Agent) slotAsk() func(ctx context.Context, req uplink.SlotRequest) (uplink.SlotGrant, error) {
	if a.slots.ask != nil {
		return a.slots.ask
	}
	if a.lb == nil || a.lb.client == nil {
		return nil
	}
	return a.lb.client.Slot
}

// openSlot gives the spec channel ch opens with: when its source is pooled,
// the URL of the account Main granted (asked for only when this holder
// has no grant for the URL yet). sid names a Direct Stream viewer ("": the
// channel itself; channel.Returning(ctx): its primary beside the playing
// source, with a free slot only, else channel.ErrNoConnection). release
// ends the use; stopped: the channel (or the viewer) ended, the slot goes
// back at once.
func (a *Agent) openSlot(ctx context.Context, ch string, spec source.Spec, sid string) (source.Spec, func(stopped bool), error) {
	cfg := a.tab().configs[ch]
	prov, pooled := cfg.Pooled(spec)
	ask := a.slotAsk()
	if !pooled || ask == nil {
		return spec, func(bool) {}, nil
	}
	s := &a.slots
	holder := slotHolder(ch, prov, sid)
	names := []string{holder}
	if sid == "" {
		names = append(names, slotHolder(ch, prov, slotReturn))
	}
	returning := sid == "" && channel.Returning(ctx)
	s.mu.Lock()
	for wait := s.releasingAny(names); wait != nil; wait = s.releasingAny(names) {
		s.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return spec, nil, errSlotUnavailable
		}
		s.mu.Lock()
	}
	// a backup beside the main source: with both at one provider the main
	// source has its connection first, or the two would share one slot
	if channel.Starting(ctx) && len(cfg.Sources) > 0 && !s.using(names) {
		if p, ok := cfg.Pooled(cfg.Sources[0]); ok && p == prov {
			s.mu.Unlock()
			return spec, nil, channel.ErrNoConnection
		}
	}
	if sid == "" {
		if holder = s.pickHolder(names, returning); holder == "" {
			s.mu.Unlock()
			return spec, nil, channel.ErrNoConnection
		}
	}
	h := s.held[holder]
	if h != nil {
		if u, ok := h.urls[spec.URL]; ok {
			h.use()
			s.mu.Unlock()
			spec.URL = u
			return spec, a.slotRelease(holder, h, sid != ""), nil
		}
	}
	s.mu.Unlock()
	var nonce uint64
	if sid != "" && a.lb != nil {
		nonce = a.lb.sess.SessionNonce(sid)
	}
	g, err := askSlot(ctx, ask, uplink.SlotRequest{Nonce: nonce, Holder: holder, Channel: ch, Provider: prov, URL: spec.URL})
	if err != nil && returning {
		return spec, nil, channel.ErrNoConnection // the playing source stays; no viewer is refused
	}
	if err != nil {
		if errors.Is(err, uplink.ErrSlotFull) {
			s.mu.Lock()
			if s.refused == nil {
				s.refused = map[string]time.Time{}
			}
			s.refused[ch] = time.Now()
			s.mu.Unlock()
			return spec, nil, errSlotFull
		}
		return spec, nil, errSlotUnavailable
	}
	s.mu.Lock()
	if s.held == nil {
		s.held = map[string]*heldSlot{}
	}
	h = s.held[holder]
	if h == nil {
		h = &heldSlot{prov: prov, urls: map[string]string{}}
		s.held[holder] = h
	}
	h.acct = g.Account
	h.urls[spec.URL] = g.URL
	h.use()
	delete(s.refused, ch)
	s.mu.Unlock()
	spec.URL = g.URL
	return spec, a.slotRelease(holder, h, sid != ""), nil
}

// releasingAny is the release on its way of one of names (s.mu held).
func (s *slotState) releasingAny(names []string) chan struct{} {
	for _, name := range names {
		if wait := s.releasing[name]; wait != nil {
			return wait
		}
	}
	return nil
}

// using: a session reads the provider with one of names (s.mu held).
func (s *slotState) using(names []string) bool {
	return slices.ContainsFunc(names, func(n string) bool { h := s.held[n]; return h != nil && h.n > 0 })
}

// pickHolder is which of a channel's two holders a new session uses: one
// held and free; else, for an ordinary session, one in use (by a session
// that is just ending) or the first; for a returning one, one not held yet
// ("": both are in use) (s.mu held).
func (s *slotState) pickHolder(names []string, returning bool) string {
	for _, name := range names {
		if h := s.held[name]; h != nil && h.n == 0 {
			return name
		}
	}
	for _, name := range names {
		if (s.held[name] == nil) == returning {
			return name
		}
	}
	if returning {
		return ""
	}
	return names[0]
}

// slotAskFor is how long a slot request is tried again while Main does
// not answer it (Main just started and waits for every server's report,
// or the link is down for a moment).
const slotAskFor = 6 * time.Second

// askSlot asks Main, again every half second while it gives no answer
// (a refusal is an answer), for at most slotAskFor.
func askSlot(ctx context.Context, ask func(context.Context, uplink.SlotRequest) (uplink.SlotGrant, error), req uplink.SlotRequest) (uplink.SlotGrant, error) {
	deadline := time.Now().Add(slotAskFor)
	for {
		g, err := ask(ctx, req)
		if err == nil || errors.Is(err, uplink.ErrSlotFull) || time.Now().After(deadline) {
			return g, err
		}
		select {
		case <-ctx.Done():
			return g, err
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// use counts a session (s.mu held).
func (h *heldSlot) use() {
	h.n++
	h.ended, h.told = false, false
	if h.linger != nil {
		h.linger.Stop()
		h.linger = nil
	}
}

// slotRelease ends one use of holder's slot; the last one gives it back
// (now when stopped, a viewer's, or the channel reads the provider with its
// other holder, else after the linger).
func (a *Agent) slotRelease(holder string, h *heldSlot, viewer bool) func(stopped bool) {
	var once sync.Once
	return func(stopped bool) {
		once.Do(func() {
			s := &a.slots
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.held[holder] != h {
				return
			}
			if h.n--; h.n > 0 {
				return
			}
			if stopped || viewer || h.ended || s.otherInUse(holder) {
				a.dropSlot(holder, h)
				return
			}
			d := s.linger
			if d <= 0 {
				d = h.keep
			}
			if d <= 0 {
				d = slotLinger
			}
			h.linger = time.AfterFunc(d, func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if s.held[holder] == h && h.n == 0 {
					a.dropSlot(holder, h)
				}
			})
		})
	}
}

// otherInUse tells whether the channel uses its other holder of the
// provider (s.mu held).
func (s *slotState) otherInUse(holder string) bool {
	other, ok := strings.CutSuffix(holder, "/"+slotReturn)
	if !ok {
		other = holder + "/" + slotReturn
	}
	h := s.held[other]
	return h != nil && h.n > 0
}

// dropSlot forgets holder's slot and gives it back to Main (s.mu held).
// While the agent hands over to its new process the slot stays with Main:
// the new process asks for the same holder and gets it again.
func (a *Agent) dropSlot(holder string, h *heldSlot) {
	s := &a.slots
	delete(s.held, holder)
	if h.linger != nil {
		h.linger.Stop()
		h.linger = nil
	}
	ask := a.slotAsk()
	if ask == nil || a.ho.frozen() {
		return
	}
	prov := h.prov
	done := make(chan struct{})
	if s.releasing == nil {
		s.releasing = map[string]chan struct{}{}
	}
	s.releasing[holder] = done
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
		_, _ = ask(ctx, uplink.SlotRequest{Holder: holder, Provider: prov, Release: true}) // a lost one: Main frees it by the reports
		cancel()
		s.mu.Lock()
		if s.releasing[holder] == done {
			delete(s.releasing, holder)
		}
		s.mu.Unlock()
		close(done)
	}()
}

// slotsChannelEnded gives back channel ch's slots (not its Direct Stream
// viewers'): the channel stopped. One still in use (a session ending)
// goes back with its last release.
func (a *Agent) slotsChannelEnded(ch string) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, h := range s.held {
		c, rest, _ := strings.Cut(holder, "/")
		if _, sid, viewer := strings.Cut(rest, "/"); c != ch || (viewer && sid != slotReturn) {
			continue
		}
		if h.n == 0 {
			a.dropSlot(holder, h)
		} else {
			h.ended = true
		}
	}
}

// slotRefused tells whether channel ch's last slot request was refused
// within slotRefusedFor (its viewers get the provider's refusal).
func (a *Agent) slotRefused(ch string) bool {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.refused[ch]
	return ok && time.Since(t) < slotRefusedFor
}

// slotCheck is a viewer's look before it starts channel ch here: when the
// channel is not running and this server reads its provider, some source
// must get a slot (the first that does is held for the start). nil: start
// it; errSlotFull: every source's provider is full.
func (a *Agent) slotCheck(ctx context.Context, ch string) error {
	if a.slotAsk() == nil || a.runningChannel(ch) != nil {
		return nil
	}
	if _, up, _ := a.relay.snapshot(ch); up != nil { // a relay: the source node reads the provider
		return nil
	}
	cfg := a.tab().configs[ch]
	var last error
	for i := range cfg.Sources {
		spec := cfg.SourceSpec(i)
		if _, pooled := cfg.Pooled(spec); !pooled {
			return nil
		}
		_, release, err := a.openSlot(ctx, ch, spec, "")
		if err == nil {
			release(false) // held for the start (the linger)
			return nil
		}
		last = err
		if !errors.Is(err, errSlotFull) {
			break
		}
	}
	return last
}

// titleLinger is how long a title's slot stays between two requests of its
// player (a seek, the next segment).
const titleLinger = 10 * time.Second

// titleViewer is who watches which title.
type titleViewer struct {
	line, num uint64
	ip        netip.Addr
}

// hls: the title is an HLS one, its player pauses between two segments.
func (h *heldSlot) hls() bool {
	if h.playlist {
		return true
	}
	u, err := url.Parse(h.src.URL)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

// titlePlaylist: the viewer reads a link of the title's playlist, whatever
// the name of its address.
func (a *Agent) titlePlaylist(v titleViewer) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.held {
		if h.ip.IsValid() && h.viewer() == v {
			h.playlist = true
		}
	}
}

func (h *heldSlot) viewer() titleViewer { return titleViewer{h.line, h.num, h.ip} }

// titleSlot counts a use of the slot of a title Main granted before; false:
// it went back meanwhile, or may have (away: Main cannot say), Main is asked
// again.
func (a *Agent) titleSlot(holder string, away bool) (func(stopped bool), bool) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.held[holder]; h != nil && (away || h.n > 0 || !h.told) {
		h.use()
		return a.slotRelease(holder, h, false), true
	}
	return nil, false
}

// titleShares is how many requests of a viewer may read a title on one
// connection of a provider that has no free one.
const titleShares = 3

// titleSlotShared uses the connection of the viewer's other session of the
// same title when the provider is full: some players open a title anew for
// every range they read, while the last answer still ends.
func (a *Agent) titleSlotShared(v titleViewer) (uplink.VODSource, func(stopped bool), bool) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, h := range s.held {
		if h.n > 0 && h.n < titleShares && h.ip.IsValid() && h.viewer() == v {
			ended := h.ended
			h.use()
			h.ended = ended
			return h.src, a.slotRelease(holder, h, false), true
		}
	}
	return uplink.VODSource{}, nil, false
}

// titleSlotReleased waits for the release of holder's slot that is on its
// way to Main, so that it never crosses a new request for it.
func (a *Agent) titleSlotReleased(ctx context.Context, holder string) {
	s := &a.slots
	s.mu.Lock()
	wait := s.releasing[holder]
	s.mu.Unlock()
	if wait == nil {
		return
	}
	select {
	case <-wait:
	case <-ctx.Done():
	}
}

// titleGranted notes a title's slot from Main and counts its first use.
func (a *Agent) titleGranted(src uplink.VODSource, v titleViewer) func(stopped bool) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string]*heldSlot{}
	}
	h := s.held[src.Holder]
	if h == nil {
		h = &heldSlot{prov: src.Provider, keep: titleLinger, line: v.line, num: v.num, ip: v.ip}
		s.held[src.Holder] = h
	}
	h.acct, h.src = src.Account, src
	h.use()
	return a.slotRelease(src.Holder, h, false)
}

// titleSlotsIdle gives back the slots a viewer holds for titles it does not
// read now: it starts another one. except is the holder that is asked for.
func (a *Agent) titleSlotsIdle(v titleViewer, except string) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, h := range s.held {
		if h.n == 0 && holder != except && !h.hls() && h.ip.IsValid() && h.line == v.line && h.ip == v.ip {
			a.dropSlot(holder, h)
		}
	}
}

// titleSlotEnded: the viewer's session is over.
func (a *Agent) titleSlotEnded(holder string) {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.held[holder]; h != nil {
		if h.ended = true; h.n == 0 {
			a.dropSlot(holder, h)
		}
	}
}

// slotReport is the report's slots.
func (a *Agent) slotReport() []uplink.SlotHeld {
	s := &a.slots
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.held) == 0 {
		return nil
	}
	out := make([]uplink.SlotHeld, 0, len(s.held))
	for holder, h := range s.held {
		idle := h.ip.IsValid() && h.n == 0 && !h.hls()
		h.told = h.told || idle
		out = append(out, uplink.SlotHeld{Holder: holder, Provider: h.prov, Account: h.acct, Idle: idle})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Holder < out[j].Holder })
	return out
}

// scrubSlot takes the login a slot gave (another account's user name
// and password) out of err: every part of the granted URL that differs
// from the URL Main sent (path segments, query values), raw and escaped,
// becomes the sent one's, wherever it stands (a redirect's or a segment's
// URL too), and the URLs keep only scheme and host. A source's error
// reaches the channel's status, the log and the report.
func scrubSlot(err error, granted, sent string) error {
	if err == nil || granted == sent {
		return err
	}
	text := err.Error()
	for from, to := range loginParts(granted, sent) {
		text = strings.ReplaceAll(text, from, to)
	}
	text = redactURLs(text)
	if text == err.Error() {
		return err
	}
	msg := errors.New(text)
	var se *source.Error
	if errors.As(err, &se) {
		return &source.Error{Kind: se.Kind, Status: se.Status, Err: msg}
	}
	return msg
}

// minLoginPart is the shortest login part scrubSlot replaces.
const minLoginPart = 3

// loginParts maps the parts of granted that differ from sent (raw and
// escaped) to the sent ones.
func loginParts(granted, sent string) map[string]string {
	out := map[string]string{}
	g, err1 := url.Parse(granted)
	s, err2 := url.Parse(sent)
	if err1 != nil || err2 != nil {
		return out
	}
	add := func(from, to string) {
		// never an empty or very short part: replacing it would garble
		// the whole text (the URLs are cut to scheme and host anyway)
		if len(from) < minLoginPart || from == to {
			return
		}
		out[from] = to
		if e := url.PathEscape(from); e != from {
			out[e] = url.PathEscape(to)
		}
		if e := url.QueryEscape(from); e != from {
			out[e] = url.QueryEscape(to)
		}
	}
	gp, sp := strings.Split(g.Path, "/"), strings.Split(s.Path, "/")
	if len(gp) == len(sp) {
		for i := range gp {
			add(gp[i], sp[i])
		}
	}
	gq, sq := g.Query(), s.Query()
	for k := range gq {
		add(gq.Get(k), sq.Get(k))
	}
	return out
}
