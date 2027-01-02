package streamlink

// The provider account pool (#119, plan 21 §3.1 and §13). A provider with
// a connection limit the panel enforces (enforce_limit, max_connections >
// 0) has a pool: its own line (the login in its playlist URL, its
// max_connections less the connections its account check saw open
// elsewhere, as on 1.x) and its extra accounts (provider_accounts), each
// with its own limit. Every source of such a provider goes to the servers
// with Source.Pool (uplink protocol 14): before a server reads the
// provider it asks Main for a slot (POST /lb/v1/slot). Main picks an
// account with a free connection (the one the channel had last first, then
// in order: the line, then the accounts by id), rewrites the login in the
// source URL for it and counts the slot until the server gives it back,
// stops reporting it or is gone. With every account full the request is
// refused, but for a Live channel, which starts over the limit (keeprun.go).
// So is a viewer of a channel that runs nowhere when none of its sources can
// get a slot (PlayURL: 503 with
// error.provider_connections_full). A running channel's viewers need no
// slot: one connection serves them all, on every server of its seed tree
// (relays read the source node, not the provider). Decisions are taken
// under e.mu, so two starts never get the same last connection.

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// poolProtocol is the first agent protocol that asks for slots.
const poolProtocol = 14

const (
	// slotGrace: a slot granted this recently counts although the
	// server's report does not list it yet.
	slotGrace = 15 * time.Second
	// slotGone: the slots of a server without a report for this long are
	// free (it is down or cut off; its connections are closed or will be
	// reported again when it is back).
	slotGone = 2 * time.Minute
	// checkFresh: a provider account check seen later than this after it
	// was made does not set the connections open elsewhere.
	checkFresh = 20 * time.Second
	// releasedFor: a slot given back is not taken from a report built
	// before the release for this long.
	releasedFor = 20 * time.Second
)

// poolAccount is one login of a provider's pool.
type poolAccount struct {
	id         int64 // 0: the provider's own line
	user, pass string
	max        int
}

// provPool is a provider's accounts, its own line first.
type provPool struct {
	accounts []poolAccount
	// the line's login (from its playlist URL): another account's login
	// goes in its place in a source URL ("": unknown, the line only)
	lineUser, linePass string
	// the provider's account check (Xtream Codes user_info) as of the
	// last build: connections open on the line in all, when it was read
	acctActive int
	acctAt     time.Time
	acctOK     bool
}

// poolSlot is a provider connection a server holds.
type poolSlot struct {
	ch         string
	prov, acct int64
	at         time.Time
	title      *titleUse // a movie or an episode (pooltitles.go); nil: a channel
}

type slotKey struct {
	lb     uint32
	holder string
}

// errPoolNotReady: Main does not know yet what every server holds (a
// server has not reported since Main started).
var errPoolNotReady = errors.New("streamlink: the provider pool is not known yet")

// providerPools reads the pools of the limited providers (e.mu not held).
func (d db) providerPools(ctx context.Context, open func(string) (string, error)) (map[int64]*provPool, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, max_connections, acct_supported AND acct_auth AND acct_error = '', acct_active_cons,
		COALESCE(acct_checked_at, 'epoch'), url_enc FROM providers WHERE max_connections > 0 AND enforce_limit`)
	if err != nil {
		return nil, err
	}
	out := map[int64]*provPool{}
	for rows.Next() {
		var id int64
		p := &provPool{}
		var maxConn int
		var urlEnc string
		if err := rows.Scan(&id, &maxConn, &p.acctOK, &p.acctActive, &p.acctAt, &urlEnc); err != nil {
			rows.Close()
			return nil, err
		}
		if urlEnc != "" {
			if raw, err := open(urlEnc); err == nil {
				p.lineUser, p.linePass, _ = xtreamLogin(raw)
			}
		}
		p.accounts = []poolAccount{{max: maxConn}}
		out[id] = p
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = d.pool.Query(ctx, `SELECT id, provider_id, username, password_enc, max_connections FROM provider_accounts
		WHERE enabled ORDER BY provider_id, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a poolAccount
		var prov int64
		var enc string
		if err := rows.Scan(&a.id, &prov, &a.user, &enc, &a.max); err != nil {
			return nil, err
		}
		p := out[prov]
		if p == nil {
			continue
		}
		if a.pass, err = open(enc); err != nil {
			continue // sealed with another key: not usable
		}
		p.accounts = append(p.accounts, a)
	}
	return out, rows.Err()
}

// applyPools takes the pools of a build: the connections the line had open
// elsewhere when its account was last checked (the check's count less what
// the servers held on it then), and each provider's total for the shares
// of providers.go (e.mu held).
func (e *Engine) applyPools(pools map[int64]*provPool, provMax map[int64]int) {
	for id, p := range pools {
		switch old := e.pools[id]; {
		case old != nil && old.acctAt.Equal(p.acctAt): // the same check: what it said holds
		case p.acctOK && p.acctAt.After(e.poolSince) && time.Since(p.acctAt) < checkFresh:
			// a check made just now, while this Main counts the slots: what
			// it saw beyond them is open elsewhere (one from before Main's
			// start, or seen late, would count our own connections of
			// another moment)
			e.elsewhere[id] = max(p.acctActive-e.slotsOn(id, 0), 0)
		default:
			delete(e.elsewhere, id)
		}
		total := 0
		for _, a := range p.accounts {
			total += e.capOf(id, p, a)
		}
		provMax[id] = total
	}
	for id := range e.elsewhere {
		if pools[id] == nil {
			delete(e.elsewhere, id)
		}
	}
	e.pools = pools
}

// capOf is how many connections the panel may hold on account a of
// provider id (e.mu held).
func (e *Engine) capOf(id int64, p *provPool, a poolAccount) int {
	if a.id == 0 {
		return max(a.max-e.elsewhere[id], 0)
	}
	return a.max
}

// slotsOn counts the slots on account acct of provider prov, and on the
// line (acct 0) also what servers before protocol 14 report open: they
// read the provider with the URL as sent (e.mu held).
func (e *Engine) slotsOn(prov, acct int64) int {
	n := 0
	for _, s := range e.slots {
		if s.prov == prov && s.acct == acct {
			n++
		}
	}
	if acct == 0 {
		now := time.Now()
		for _, l := range e.live {
			if l.connected && now.Sub(l.repAt) <= reportFresh && l.rep.Protocol >= providersProtocol && l.rep.Protocol < poolProtocol {
				for _, u := range l.rep.Providers {
					if u.ID == prov {
						n += u.Conns
					}
				}
			}
		}
	}
	return n
}

// pickAccount chooses the account a new slot of provider prov for channel
// ch and source URL raw takes: the channel's last one when it has room,
// else the first with room whose login can be put in raw. It returns the
// URL to open (e.mu held).
func (e *Engine) pickAccount(prov int64, ch, raw string) (int64, string, bool) {
	p := e.pools[prov]
	if p == nil {
		return 0, raw, true
	}
	try := func(a poolAccount) (string, bool) {
		if e.slotsOn(prov, a.id) >= e.capOf(prov, p, a) {
			return "", false
		}
		return p.accountURL(raw, a)
	}
	if last, ok := e.slotAcct[stickyKey(ch, prov)]; ok {
		for _, a := range p.accounts {
			if a.id == last {
				if u, ok := try(a); ok {
					return a.id, u, true
				}
			}
		}
	}
	for _, a := range p.accounts {
		if u, ok := try(a); ok {
			return a.id, u, true
		}
	}
	return 0, "", false
}

func stickyKey(ch string, prov int64) string { return ch + "/" + strconv.FormatInt(prov, 10) }

// returnHolder: holder is the second one of a channel (prefix: its first,
// "<channel>/<provider>"): the primary source tried beside a playing backup
// takes a connection of its own (the agent's slots.go).
func returnHolder(holder, prefix string) bool { return holder == prefix+"/return" }

// accountURL is raw opened with account a: the line's own URL as it is,
// another account's login in place of the line's (false: raw does not
// hold the line's login, so no other account can open it).
func (p *provPool) accountURL(raw string, a poolAccount) (string, bool) {
	if a.id == 0 {
		return raw, true
	}
	return rewriteLogin(raw, p.lineUser, p.linePass, a.user, a.pass)
}

// xtreamLogin reads the Xtream Codes login of a playlist or stream URL:
// ?username=&password=, /playlist|live|movie|series|timeshift/<user>/<pass>/…
// or /<user>/<pass>/<id>.
func xtreamLogin(raw string) (user, pass string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	if q := u.Query(); q.Get("username") != "" && q.Get("password") != "" {
		return q.Get("username"), q.Get("password"), true
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(parts) >= 3 && (parts[0] == "playlist" || parts[0] == "live" || parts[0] == "movie" || parts[0] == "series" || parts[0] == "timeshift"):
		return parts[1], parts[2], parts[1] != "" && parts[2] != ""
	case len(parts) == 3 && !strings.Contains(parts[0], "."):
		return parts[0], parts[1], parts[0] != "" && parts[1] != ""
	}
	return "", "", false
}

// rewriteLogin puts user and pass in place of the line's login (fromUser,
// fromPass) in a stream URL: the query's username and password, or two
// path segments in a row; false when raw does not hold that login.
func rewriteLogin(raw, fromUser, fromPass, user, pass string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || fromUser == "" || fromPass == "" {
		return "", false
	}
	if q := u.Query(); q.Get("username") == fromUser && q.Get("password") == fromPass {
		q.Set("username", user)
		q.Set("password", pass)
		u.RawQuery = q.Encode()
		return u.String(), true
	}
	parts := strings.Split(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	at := -1
	for i := 0; i+1 < len(parts); i++ {
		a, err1 := url.PathUnescape(parts[i])
		b, err2 := url.PathUnescape(parts[i+1])
		if err1 == nil && err2 == nil && a == fromUser && b == fromPass {
			at = i
			break
		}
	}
	if at < 0 {
		return "", false
	}
	parts[at], parts[at+1] = url.PathEscape(user), url.PathEscape(pass)
	p := "/" + strings.Join(parts, "/")
	dec, err := url.PathUnescape(p)
	if err != nil {
		return "", false
	}
	u.Path, u.RawPath = dec, p
	return u.String(), true
}

// poolReady: every connected server has reported since Main started, so
// the slots they hold are known (e.mu held).
func (e *Engine) poolReady() bool {
	for _, l := range e.live {
		if l.connected && l.repAt.Before(e.poolSince) {
			return false
		}
	}
	return true
}

// sourceOf tells whether raw is a source of channel ch of provider prov
// as the servers got it (e.mu held).
func (e *Engine) sourceOf(ch string, prov int64, raw string) bool {
	is := func(s uplink.Source) bool { return s.URL == raw && s.Provider == prov }
	return slices.ContainsFunc(e.chanSrc[ch], is) || slices.ContainsFunc(e.chanFirst[ch].list, is)
}

// onSlot answers a server's slot request (the hub, protocol 14).
func (e *Engine) onSlot(lb uint32, req uplink.SlotRequest) (uplink.SlotGrant, error) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(req.Holder) > 256 || len(req.Channel) > 128 || len(req.URL) > 16384 {
		return uplink.SlotGrant{}, errors.New("streamlink: invalid slot")
	}
	k := slotKey{lb, req.Holder}
	if req.Release {
		if e.slots[k] != nil {
			delete(e.slots, k)
			e.released[k] = now
		}
		return uplink.SlotGrant{}, nil
	}
	l := e.live[lb]
	prefix := stickyKey(req.Channel, req.Provider)
	if l == nil || !l.connected || e.servers[lb].Status != StatusActive || !l.carry[req.Channel] ||
		(req.Holder != prefix && !strings.HasPrefix(req.Holder, prefix+"/")) ||
		!e.sourceOf(req.Channel, req.Provider, req.URL) {
		return uplink.SlotGrant{}, errors.New("streamlink: not a source of the channel")
	}
	if rt := l.routes[req.Channel]; rt.Role == uplink.RoleRelay && !rt.Fallback {
		return uplink.SlotGrant{}, errors.New("streamlink: relay only")
	}
	sid := strings.TrimPrefix(req.Holder, prefix+"/")
	if e.chanInfo[req.Channel].Opts.DirectStream {
		if sid == "" || sid == req.Holder || strings.Contains(sid, "/") || !e.directGrant(lb, l, req, sid, now) {
			return uplink.SlotGrant{}, errors.New("streamlink: no viewer grant")
		}
	} else if req.Holder != prefix && !returnHolder(req.Holder, prefix) {
		return uplink.SlotGrant{}, errors.New("streamlink: unexpected viewer")
	}
	p := e.pools[req.Provider]
	if p == nil { // no limit (any more): the URL as it is
		return uplink.SlotGrant{URL: req.URL}, nil
	}
	if back := (slotKey{lb, prefix + "/return"}); req.Holder == prefix && e.slots[k] == nil && e.slots[back] != nil {
		// a new agent process asks for the connection the channel came back
		// to its main source with: the previous one held it as the second
		e.slots[k] = e.slots[back]
		delete(e.slots, back)
		delete(e.released, k)
		e.released[back] = now
	}
	if s := e.slots[k]; s != nil { // held already: the same account
		if s.prov != req.Provider || s.ch != req.Channel {
			return uplink.SlotGrant{}, errors.New("streamlink: slot mismatch")
		}
		for _, a := range p.accounts {
			if a.id == s.acct {
				if u, ok := p.accountURL(req.URL, a); ok {
					s.at = now
					return uplink.SlotGrant{Account: a.id, URL: u}, nil
				}
			}
		}
		delete(e.slots, k) // its account is gone or cannot open this URL: a new pick
	}
	// a Live channel waits for nothing (keeprun.go). Only its return to the
	// main source beside a backup of the same provider needs a free
	// connection: a second one over the limit may end the one that plays
	live := req.Holder == prefix && e.isLive(req.Channel, now)
	if !live && !e.poolReady() {
		return uplink.SlotGrant{}, errPoolNotReady
	}
	acct, u, ok := e.pickAccount(req.Provider, req.Channel, req.URL)
	if !ok && live {
		acct, u = e.overAccount(req.Provider, req.Channel, req.URL)
		ok = true
	}
	if !ok && returnHolder(req.Holder, prefix) { // the channel plays on its backup and asks again
		return uplink.SlotGrant{}, uplink.ErrSlotFull
	}
	if !ok {
		e.log.Warn("provider connection refused: every account of the provider is full", "provider", req.Provider,
			"channel", req.Channel, "lb", lb)
		return uplink.SlotGrant{}, uplink.ErrSlotFull
	}
	e.slots[k] = &poolSlot{ch: req.Channel, prov: req.Provider, acct: acct, at: now}
	delete(e.released, k)
	e.slotAcct[stickyKey(req.Channel, req.Provider)] = acct
	return uplink.SlotGrant{Account: acct, URL: u}, nil
}

// reportLag: a report may have been written before Main's last answer for a
// title.
const reportLag = 2 * time.Second

// slotReport takes a server's slots from its report (e.mu held): a slot
// Main counts that the report leaves out is free once its grace is over;
// only grants Main issued can be renewed.
func (e *Engine) slotReport(lb uint32, rep uplink.Report, now time.Time) {
	if rep.Protocol < poolProtocol {
		return
	}
	l := e.live[lb]
	if l == nil {
		return
	}
	var controls []uplink.ChannelControl
	unverified := map[string]bool{}
	seen := make(map[string]bool, len(rep.Slots))
	for _, s := range rep.Slots {
		k := slotKey{lb, s.Holder}
		if held := e.slots[k]; held != nil && held.prov == s.Provider && held.acct == s.Account && (held.title != nil || e.live[lb].carry[held.ch]) {
			seen[s.Holder] = true
			if held.title != nil {
				held.title.idle = s.Idle && now.Sub(held.at) > reportLag
			}
		} else if held == nil && strings.HasPrefix(s.Holder, titleChannel+"/") {
			if e.adoptTitle(l, k, s, now) {
				seen[s.Holder] = true
			}
		} else if held == nil && e.hub != nil {
			// On the first upgrade no checkpoint exists. Ask assigned shared
			// channels to reopen through Main instead of adopting an unknown slot.
			ch, _, _ := strings.Cut(s.Holder, "/")
			if e.live[lb].carry[ch] && !e.chanInfo[ch].Opts.DirectStream && (s.Holder == stickyKey(ch, s.Provider) || returnHolder(s.Holder, stickyKey(ch, s.Provider))) && now.Sub(e.released[k]) > releasedFor {
				if e.adoptLive(k, ch, s, now) {
					seen[s.Holder] = true
					continue
				}
				unverified[ch] = true
				if l.awaitingRelease == nil {
					l.awaitingRelease = map[string]time.Time{}
				}
				at, waiting := l.awaitingRelease[ch]
				if len(controls) < 32 && (!waiting && len(l.awaitingRelease) < 32 || waiting && now.Sub(at) > slotGrace) {
					controls = append(controls, uplink.ChannelControl{Channel: ch, Action: uplink.ControlStop})
					l.awaitingRelease[ch] = now
				}
			}
		}
	}
	// A restart retains the cached account. Wait for a later report to
	// acknowledge release before starting the channel with a fresh grant.
	var started []string
	for ch := range l.awaitingRelease {
		if !l.carry[ch] {
			delete(l.awaitingRelease, ch)
			continue
		}
		if !unverified[ch] && len(controls) < 32 {
			controls = append(controls, uplink.ChannelControl{Channel: ch, Action: uplink.ControlStart})
			started = append(started, ch)
		}
	}
	if len(controls) > 0 && e.hub != nil && e.hub.Send(lb, uplink.Message{Type: uplink.MsgControl, Controls: controls}) {
		for _, ch := range started {
			delete(l.awaitingRelease, ch)
		}
	}
	for k, s := range e.slots {
		if k.lb == lb && !seen[k.holder] && now.Sub(s.at) > slotGrace {
			delete(e.slots, k)
		}
	}
}

// slotTick frees the slots of servers without a report for slotGone
// (e.mu held).
func (e *Engine) slotTick(now time.Time) {
	for k, at := range e.released {
		if now.Sub(at) >= releasedFor {
			delete(e.released, k)
		}
	}
	for k, s := range e.slots {
		if k.lb == 0 { // a title the panel passes on
			if s.title.n == 0 && now.Sub(s.at) > titleLinger {
				delete(e.slots, k)
			}
			continue
		}
		l := e.live[k.lb]
		if l == nil || (l.repAt.IsZero() && now.Sub(e.poolSince) > slotGone) || (!l.repAt.IsZero() && now.Sub(l.repAt) > slotGone) {
			delete(e.slots, k)
		}
	}
}

// poolFull: a viewer of channel ch, which runs nowhere, would start it,
// and none of its sources can get a provider connection (e.mu held).
// Direct Stream channels are providerFull's.
func (e *Engine) poolFull(ch int64, now time.Time) bool {
	id := chanID(ch)
	srcs := e.chanSrc[id]
	if len(srcs) == 0 || e.chanInfo[id].Opts.DirectStream || e.isLive(id, now) {
		return false
	}
	for k := range e.slots {
		if strings.HasPrefix(k.holder, id+"/") {
			return false // it runs or starts somewhere
		}
	}
	for _, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, cs := range l.rep.ChannelStates {
			if cs.ID == id {
				return false
			}
		}
	}
	for _, s := range srcs {
		p := e.pools[s.Provider]
		if !s.Pool || p == nil {
			return false
		}
		for _, a := range p.accounts {
			if _, ok := p.accountURL(s.URL, a); ok && e.slotsOn(s.Provider, a.id) < e.capOf(s.Provider, p, a) {
				return false
			}
		}
	}
	return true
}

// PoolUse is what the provider page shows of a provider's pool: per
// account (0: the provider's own line) the connections in use and allowed.
type PoolUse struct {
	Account int64 `json:"account"`
	InUse   int   `json:"in_use"`
	Max     int   `json:"max"`
}

// ProviderPool returns provider id's accounts with their connections in
// use now (nil: the provider has no pool: no enforced limit).
func (e *Engine) ProviderPool(id int64) []PoolUse {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pools[id]
	if p == nil {
		return nil
	}
	out := make([]PoolUse, 0, len(p.accounts))
	for _, a := range p.accounts {
		out = append(out, PoolUse{Account: a.id, InUse: e.slotsOn(id, a.id), Max: e.capOf(id, p, a)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Account < out[j].Account })
	return out
}
