package streamlink

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mainmove"
)

// Moving Main to another server (#147; package mainmove keeps the record).
//
// On the old Main the link port takes the new Main's claim (POST
// /lb/v1/move/claim): a client certificate of the link CA named
// uplink.MoverName (only a holder of the CA's key – a Main restored from this
// one's backup – can make one), the move's id and its one-time code, and the
// new Main's link and panel addresses. The old Main checks the code, then
// that the new link address answers with its own link CA, switches to
// "moved" and tells every connected load balancer where Main went (a
// main_moved signed with the token key). From then on its link port answers
// a load balancer's control stream with that message only and refuses
// everything else, and the panel issues no viewer tokens: a server that was
// away at the move learns the new address when it comes back, and none
// counts the old Main as present (main_moved is no contact).

// moveClaimPath is the old Main's claim endpoint on the link port.
const moveClaimPath = "/lb/v1/move/claim"

// MovedProtocol is the first protocol whose agents follow main_moved
// (uplink.MsgMainMoved). An older agent ignores the message but would count
// any line on its control stream as contact with Main: the old Main answers
// it 410 instead, so its contact goes stale and the K-251 bridge ends as for
// a Main that is gone (its operator re-points it with iptvos main-address).
const MovedProtocol = 24

// movedAnswer is the old Main's 409 to a claim once it moved: where it went,
// so a new Main whose first claim answer was lost sees the move is its own.
type movedAnswer struct {
	Error   string `json:"error"`
	ID      string `json:"id"`
	NewURL  string `json:"new_url"`
	Told    int    `json:"told"`
	Servers int    `json:"servers"`
}

type moveClaim struct {
	Grants   bool   `json:"grants,omitempty"`
	ID       string `json:"id"`
	Code     string `json:"code"`
	NewURL   string `json:"new_url"`   // the new Main's link address
	NewPanel string `json:"new_panel"` // the new panel's address (scheme://host)
}

// MoveResult is the old Main's answer to a claim.
type moveReply struct {
	MoveResult
	Grants string `json:"grants,omitempty"`
}
type MoveResult struct {
	Told    int `json:"told"`    // load balancers that got main_moved now
	Servers int `json:"servers"` // load balancers it has
}

// moved: this panel moved away (the routes check it).
func (e *Engine) moved() bool {
	ok, _ := e.o.Move.Moved()
	return ok
}

func (e *Engine) caPool() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(e.keys.CA.Cert)
	return p
}

// moverCert: a client certificate for a move, valid a few minutes.
func (e *Engine) moverCert() (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return tls.Certificate{}, err
	}
	c, err := e.keys.CA.IssueMover(pub, 10*time.Minute)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{c.Raw}, PrivateKey: priv, Leaf: c}, nil
}

// panelBase: this panel's address for the old Main's banner (scheme://host).
func (e *Engine) panelBase() string {
	if u, err := url.Parse(e.o.PublicURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	host, _, err := net.SplitHostPort(strings.TrimPrefix(e.mainURL, "https://"))
	if err != nil {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "http://" + host
}

// cleanPanelURL: an http(s) address without path, user or query.
func cleanPanelURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("not a panel address: %q", s)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// moveClaimHandler takes the new Main's claim (the old Main's side).
func (e *Engine) moveClaimHandler(w http.ResponseWriter, r *http.Request) {
	if e.o.Move == nil {
		http.NotFound(w, r)
		return
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName != uplink.MoverName {
		http.Error(w, "a move is claimed with a certificate of this panel's link CA", http.StatusForbidden)
		return
	}
	var in moveClaim
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&in); err != nil {
		http.Error(w, "bad claim", http.StatusBadRequest)
		return
	}
	newURL, err := uplink.NormalizeMainURL(in.NewURL)
	if err != nil {
		http.Error(w, "the new Main's link address: "+err.Error(), http.StatusBadRequest)
		return
	}
	newPanel, err := cleanPanelURL(in.NewPanel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rec, err := e.o.Move.CheckClaim(r.Context(), in.ID, in.Code)
	if errors.Is(err, mainmove.ErrMoved) {
		// the move is done: say where to (the caller holds the link CA's key)
		if done, _, gerr := e.o.Move.Get(r.Context()); gerr == nil && done != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(movedAnswer{Error: err.Error(), ID: done.ID, NewURL: done.NewURL, Told: done.Told, Servers: e.lbCount()})
			return
		}
	}
	if err != nil {
		code := http.StatusForbidden
		switch {
		case errors.Is(err, mainmove.ErrMoved):
			code = http.StatusConflict
		case errors.Is(err, mainmove.ErrExpired), errors.Is(err, mainmove.ErrVoided):
			code = http.StatusGone
		case errors.Is(err, mainmove.ErrNoMove), errors.Is(err, mainmove.ErrNotSource), errors.Is(err, mainmove.ErrNotPrepared):
			code = http.StatusNotFound
		case !errors.Is(err, mainmove.ErrBadCode):
			code = http.StatusInternalServerError
		}
		e.log.Warn("move of Main: claim refused", "from", r.RemoteAddr, "err", err)
		http.Error(w, err.Error(), code)
		return
	}
	if strings.EqualFold(newURL, e.mainURL) {
		http.Error(w, "the new Main has this Main's link address ("+newURL+"): install it with --ip <its own address> (or: sudo iptvos engine on <its address> there)", http.StatusBadRequest)
		return
	}
	// only the server the owner named at Prepare
	if err := checkMoveTarget(r.Context(), rec.NewAddress, newURL); err != nil {
		e.log.Warn("move of Main: claim refused", "from", r.RemoteAddr, "to", newURL, "err", err)
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	// the servers as the move's backup holds them
	if err := e.sameServers(r.Context(), rec); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// the new address must hold this panel's link CA, as the load balancers will check
	cert, err := e.moverCert()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := uplink.ProbeMain(r.Context(), newURL, e.caPool(), cert); err != nil {
		http.Error(w, "the old Main cannot reach the new one: "+err.Error(), http.StatusBadGateway)
		return
	}
	n := e.lbCount()
	if _, err := e.o.Move.MarkMoved(r.Context(), rec.ID, newURL, newPanel, 0, false); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	// Only a successful authenticated move receives a sealed checkpoint.
	var grants string
	if in.Grants {
		grants = e.sealGrants()
	}
	told := e.announceMove(newURL)
	_ = e.o.Move.SetTold(context.WithoutCancel(r.Context()), told)
	e.log.Info("move of Main: moved", "to", newURL, "panel", newPanel, "told", told, "servers", n)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(moveReply{MoveResult: MoveResult{Told: told, Servers: n}, Grants: grants})
}

// lbCount: the load balancers (not Main's own server) that are not cancelled.
func (e *Engine) lbCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, s := range e.servers {
		if s.Role != RoleMain && s.Status == StatusActive {
			n++
		}
	}
	return n
}

// announceMove tells every connected load balancer (not Main's own server:
// it stays and is removed with this panel) the new address; their streams
// end soon after, and a reconnect gets the same message (movedLink).
func (e *Engine) announceMove(newURL string) int {
	now := time.Now()
	told := 0
	for _, lb := range e.hub.Connected() {
		e.mu.Lock()
		s, ok := e.servers[lb]
		e.mu.Unlock()
		if !ok || s.Role == RoleMain {
			continue
		}
		m := uplink.SignMoved(e.keys.Token, lb, newURL, now)
		if e.hub.Send(lb, uplink.Message{Type: uplink.MsgMainMoved, Moved: &m}) {
			told++
		}
	}
	go func() { // the message goes out first; an agent before 24 ignores it and is cut here
		time.Sleep(3 * time.Second)
		for _, lb := range e.hub.Connected() {
			e.hub.Drop(lb)
		}
	}()
	return told
}

// movedLink wraps the link port while this panel moved away: a load
// balancer's control stream gets only the signed new address, Main's own
// server and everything else are refused (410), the claim answers itself.
func (e *Engine) movedLink(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e.o.Move == nil || !e.moved() || r.URL.Path == moveClaimPath {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/lb/v1/control" {
			http.Error(w, "this panel moved to another server", http.StatusGone)
			return
		}
		lb, ok := e.linkPeer(r)
		if !ok {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		rec, _, err := e.o.Move.Get(r.Context())
		e.mu.Lock()
		s := e.servers[lb]
		e.mu.Unlock()
		if err != nil || rec == nil || rec.NewURL == "" || s.Role == RoleMain || e.protocolOf(lb) < MovedProtocol {
			// an agent before MovedProtocol would take any answer as contact
			// with Main and keep its viewers (and admit none): it gets none
			http.Error(w, "this panel moved to another server", http.StatusGone)
			return
		}
		m := uplink.SignMoved(e.keys.Token, lb, rec.NewURL, time.Now())
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(uplink.Message{Type: uplink.MsgMainMoved, At: time.Now(), Moved: &m})
	})
}

// linkPeer: the load balancer a link request comes from (its certificate,
// still allowed), as the hub checks it.
func (e *Engine) linkPeer(r *http.Request) (uint32, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.VerifiedChains) == 0 {
		return 0, false
	}
	c := r.TLS.PeerCertificates[0]
	id, ok := uplink.LBFromCert(c)
	if !ok || !(registry{e}).Allowed(id, c) {
		return 0, false
	}
	return id, true
}

// ErrMovedAway: this panel moved to another server and takes no viewers.
var ErrMovedAway = errors.New("streamlink: this panel moved to another server")

// ClaimMove claims the move this panel was restored for (the new Main's
// side, `iptvos move finish`): the old Main checks the code and the new
// address, tells its load balancers and stops; then this panel notes that
// it arrived.
func (e *Engine) ClaimMove(ctx context.Context, code string) (*MoveResult, error) {
	if e.o.Move == nil {
		return nil, errors.New("streamlink: no move service")
	}
	rec, err := e.o.Move.ForClaim(ctx)
	if err != nil {
		return nil, err
	}
	cert, err := e.moverCert()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.claiming {
		e.mu.Unlock()
		return nil, errors.New("move already in progress")
	}
	e.claiming = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.claiming = false; e.mu.Unlock() }()
	body, _ := json.Marshal(moveClaim{Grants: true, ID: rec.ID, Code: mainmove.NormalizeCode(code), NewURL: e.mainURL, NewPanel: e.panelBase()})
	hc := &http.Client{Timeout: 90 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: e.caPool(), Certificates: []tls.Certificate{cert}}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rec.SourceURL+moveClaimPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the old Main (%s) cannot be reached: %w", rec.SourceURL, err)
	}
	defer resp.Body.Close()
	limit := int64(64 << 10)
	if resp.StatusCode == http.StatusOK {
		limit = 32 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, err
	}
	var res MoveResult
	switch {
	case resp.StatusCode == http.StatusConflict && e.movedHere(rec.ID, raw, &res):
		// the old Main moved here already: our first claim's answer was lost
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("the old Main refused the move (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	default:
		var reply moveReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, err
		}
		res = reply.MoveResult
		if reply.Grants != "" {
			e.openGrants(reply.Grants)
		}
	}
	if _, err := e.o.Move.MarkArrived(ctx, rec.ID, e.mainURL); err != nil {
		return nil, err
	}
	e.log.Info("move of Main: arrived", "from", rec.SourceURL, "told", res.Told, "servers", res.Servers)
	return &res, nil
}

// movedHere: the old Main's 409 says the move of id went to this Main's
// link address; res gets its numbers.
func (e *Engine) movedHere(id string, raw []byte, res *MoveResult) bool {
	var a movedAnswer
	if json.Unmarshal(raw, &a) != nil || a.ID != id || a.NewURL == "" {
		return false
	}
	u, err := uplink.NormalizeMainURL(a.NewURL)
	if err != nil || !strings.EqualFold(u, e.mainURL) {
		return false
	}
	res.Told, res.Servers = a.Told, a.Servers
	return true
}

// protocolOf: the protocol load balancer lb last reported (its report now,
// else the one on record).
func (e *Engine) protocolOf(lb uint32) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.servers[lb].Protocol
	if l, ok := e.live[lb]; ok && l.rep.Protocol > p {
		p = l.rep.Protocol
	}
	return p
}

// ServersFingerprint sums up the stream servers as a backup holds them:
// each one's id, role, state and certificate. The move of Main keeps it at
// Prepare (mainmove.Record.ServersFP).
func (e *Engine) ServersFingerprint(ctx context.Context) (string, error) {
	list, err := e.d.servers(ctx)
	if err != nil {
		return "", err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	h := sha256.New()
	for _, s := range list {
		fmt.Fprintf(h, "%d\x00%s\x00%s\x00%s\n", s.ID, s.Role, s.Status, s.CertFP)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ErrServersChanged: the stream servers are not those of the move's backup.
var ErrServersChanged = errors.New("the stream servers changed after the move's backup (a server was added, enrolled, cancelled or removed): cancel the move and prepare it again, so the new Main has them")

// sameServers: the servers are still those the move's backup holds.
func (e *Engine) sameServers(ctx context.Context, rec *mainmove.Record) error {
	if rec.ServersFP == "" {
		return nil // prepared while the engine was off: no servers to compare
	}
	fp, err := e.ServersFingerprint(ctx)
	if err != nil {
		return err
	}
	if fp != rec.ServersFP {
		return ErrServersChanged
	}
	return nil
}

// lookupHost resolves a claim's host (tests replace it).
var lookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// checkMoveTarget: tests on one machine move Main to 127.0.0.1.
var checkMoveTarget = moveTarget

// ErrMoveTarget: a claim for another server than the owner named.
var ErrMoveTarget = errors.New("the new Main's address is not the one entered when the move was prepared")

// internalAddr: an address a claim may not name unless the owner entered
// it (exactly) at Prepare: this machine, "any", link-local, multicast,
// private and shared (CGNAT) ranges.
func internalAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsLoopback() || a.IsUnspecified() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() ||
		a.IsPrivate() || cgnat.Contains(a)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// moveTarget checks a claim's new link address against the address the
// owner entered at Prepare (prepared, mainmove.CleanAddress): the same host,
// or a name and an address of which one resolves to the other. An internal
// address (internalAddr) counts only when the owner entered exactly that
// address; otherwise a claim's host may neither be nor resolve to one.
func moveTarget(ctx context.Context, prepared, newURL string) error {
	u, err := url.Parse(newURL)
	if err != nil || u.Hostname() == "" {
		return ErrMoveTarget
	}
	host := strings.ToLower(u.Hostname())
	prepared = strings.ToLower(prepared)
	pIP, pErr := netip.ParseAddr(prepared)
	hIP, hErr := netip.ParseAddr(host)
	if pErr == nil && internalAddr(pIP) {
		// a private address on purpose (a LAN move): exactly that one
		if hErr == nil && hIP.Unmap() == pIP.Unmap() {
			return nil
		}
		return fmt.Errorf("%w (%s, entered: %s)", ErrMoveTarget, host, prepared)
	}
	if hErr == nil && internalAddr(hIP) {
		return fmt.Errorf("%w: %s is an internal address", ErrMoveTarget, host)
	}
	if host == prepared || (hErr == nil && pErr == nil && hIP.Unmap() == pIP.Unmap()) {
		return nil // exactly what the owner entered
	}
	// a name and an address: one must resolve to the other
	resolve := func(name string) ([]netip.Addr, error) {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return lookupHost(lctx, name)
	}
	var hostAddrs, wantAddrs []netip.Addr
	if hErr == nil {
		hostAddrs = []netip.Addr{hIP}
	} else if hostAddrs, err = resolve(host); err != nil {
		return fmt.Errorf("%w: %s does not resolve: %v", ErrMoveTarget, host, err)
	}
	if pErr == nil {
		wantAddrs = []netip.Addr{pIP}
	} else if wantAddrs, err = resolve(prepared); err != nil {
		return fmt.Errorf("%w: %s (entered) does not resolve: %v", ErrMoveTarget, prepared, err)
	}
	for _, a := range hostAddrs {
		if internalAddr(a) {
			return fmt.Errorf("%w: %s resolves to an internal address", ErrMoveTarget, host)
		}
	}
	for _, a := range hostAddrs {
		for _, b := range wantAddrs {
			if a.Unmap() == b.Unmap() {
				return nil
			}
		}
	}
	return fmt.Errorf("%w (%s, entered: %s)", ErrMoveTarget, host, prepared)
}

// unlessMoving refuses a change to the stream servers (a new server, an
// enrollment code, a cancel, a removal, an install) while this server
// prepared a move of Main that is not claimed or cancelled yet: the move's
// backup holds them as they are, and the new Main takes over only those.
func (a api) unlessMoving(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.e.o.Move.Pending() {
			httpx.Error(w, r, a.b, http.StatusConflict, "error.move_servers_locked")
			return
		}
		h(w, r)
	}
}

// MoveFinishByHand switches this (old) Main to "moved" without a claim:
// the new one is installed and cannot reach this one, or the engine is
// off. The load balancers are told the new link address all the same;
// each checks it answers with the link CA before it goes there.
func (e *Engine) MoveFinishByHand(ctx context.Context, newPanel string) (*MoveResult, error) {
	rec, src, err := e.o.Move.Get(ctx)
	if err != nil {
		return nil, err
	}
	if rec == nil || !src || rec.State != mainmove.StatePrepared {
		return nil, mainmove.ErrNoMove
	}
	p, err := cleanPanelURL(newPanel)
	if err != nil {
		return nil, err
	}
	if err := e.sameServers(ctx, rec); err != nil {
		return nil, err
	}
	newURL := mainmove.LinkURL(rec.NewAddress)
	n := e.lbCount()
	if _, err := e.o.Move.MarkMoved(ctx, rec.ID, newURL, p, 0, true); err != nil {
		return nil, err
	}
	told := e.announceMove(newURL)
	_ = e.o.Move.SetTold(ctx, told)
	e.log.Info("move of Main: marked moved by hand", "to", newURL, "panel", p, "told", told)
	return &MoveResult{Told: told, Servers: n}, nil
}

// MoveServer is a load balancer as the move's check page shows it.
type MoveServer struct {
	ID         uint32     `json:"id"`
	Name       string     `json:"name"`
	Connected  bool       `json:"connected"`
	LastReport *time.Time `json:"last_report_at"`
	// Reached: it reported to this panel since the move arrived here
	Reached  bool `json:"reached"`
	Protocol int  `json:"protocol"`
}

// MoveServers lists the load balancers (not Main's own server) with
// whether each has reached this panel since since (zero: connected now).
func (e *Engine) MoveServers(ctx context.Context, since time.Time) ([]MoveServer, error) {
	list, err := e.Servers(ctx)
	if err != nil {
		return nil, err
	}
	out := []MoveServer{}
	for _, s := range list {
		if s.Role == RoleMain || s.Status == "cancelled" {
			continue
		}
		reached := s.Connected && s.LastReportAt != nil && (since.IsZero() || !s.LastReportAt.Before(since))
		out = append(out, MoveServer{ID: s.ID, Name: s.Name, Connected: s.Connected, LastReport: s.LastReportAt, Reached: reached, Protocol: s.Protocol})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
