package agent

// VOD (internal/engine/vod): files, not channels.
//
//	/vod/<n>.mp4?t=<token>        Main's token (once) → 302 to /vod/<n>.mp4?s=<session>
//	/vod/<n>.mp4?s=<session>      the file; Range requests (seek, resume) on the session
//	/vod/<n>/hls/master.m3u8?t=…  HLS VOD; the links in its playlists carry ?s=<session>
//	/vod/remote/<n>.<ext>?t=…     a title of a playlist, passed on (vodremote.go)
//	/vod/<n>/<derivative>?s=…     HLS playlists and segments, trickplay, poster, subtitles
//	/vod-origin/v1/<id>[/<name>]  another LB filling its cache (mutual TLS, like /relay/v1/)
//	/vod/queue.json               the import queue (admin listener only)
//
// In LB mode <n> is the file's num from Main and the token names
// uplink.VODChannel(n); the session is the same kind as a live one, so it
// counts against the line's connections. Without Main (standalone) <n> is
// the file id of this server's own library and nothing is checked.

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/pace"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/place"
	"github.com/IPTVOS/iptvos/internal/engine/vod/variant"
)

// kindVOD: a session that plays a VOD file (several Range connections at
// once are one viewer).
const kindVOD byte = 3

const vodOriginPrefix = "/vod-origin/v1/"

// maxReady bounds the imported files one report lists.
const maxReady = 500

// maxMedia bounds the files one report describes (Main asks again for the rest).
const maxMedia = 200

type vodState struct {
	node *vod.Node
	imp  *vodImporter // Main's import requests (nil without a library)

	mu      sync.Mutex
	clients map[uint32]vodClientEntry // origin LB → client with mutual TLS
}

// vodConns are the open VOD responses, own files and remote titles.
type vodConns struct {
	mu    sync.Mutex
	conns map[string]map[*vodConn]struct{} // session → its open responses
	last  map[string]vodLast               // session → the end of its last response
}

type vodLast struct {
	at  time.Time
	hls bool // a playlist or a segment: the player comes back for the next one
}

// segmentGap is how long an HLS player may ask for nothing while it plays.
const segmentGap = 30 * time.Second

// rangeGap is the same for a player that reads a file in ranges.
const rangeGap = 3 * time.Second

// idle tells whether nobody reads the title of a session that was opened at
// started.
func (v *vodConns) idle(sid string, started, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.conns[sid]) > 0 {
		return false
	}
	l, ok := v.last[sid]
	if !ok { // its first request is on the way
		return now.Sub(started) > 5*time.Second
	}
	if l.hls {
		return now.Sub(l.at) > segmentGap
	}
	return now.Sub(l.at) > rangeGap
}

// forget drops what is kept of the sessions that are gone.
func (v *vodConns) forget(live map[string]bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for sid := range v.last {
		if !live[sid] {
			delete(v.last, sid)
		}
	}
}

type vodClientEntry struct {
	cert *tls.Certificate // the link certificate it was made with
	c    *http.Client
}

type vodConn struct{ cancel func() }

// EnableVOD turns VOD on (the "vod" config block): the import when there
// is a library, the cache when there is a cache config. Call it before
// serving and after StartRecording: with a recording store the import and
// the variants pause while it says the disk is full (record.Store.Writable).
//
// A failure leaves VOD off and the rest of the agent running; the report
// says why (VODStatus.Error), so Main can show it.
func (a *Agent) EnableVOD(cfg vod.Config) error {
	if a.recr() != nil && a.recr().store != nil && cfg.Writable == nil {
		st := a.recr().store
		cfg.Writable = st.Writable
		cfg.CatchupFirst = func() bool { return st.CatchupFirst() && sameDisk(st.Disk().Dir, cfg.Library) }
	}
	if a.recr() != nil && a.recr().store != nil {
		cfg.Own = append(cfg.Own, a.recr().store.Disk().Dir) // no Watch Folder in the recordings
	}
	a.vodErr = ""
	n, err := vod.New(cfg, nil, a.log)
	if err != nil {
		a.vodErr = err.Error()
		return err
	}
	if w := n.Watch(); w != nil {
		w.Changed = func() { // Main waits for a scan's result or a listing
			if a.lb != nil {
				a.lb.client.ReportSoon()
			}
		}
	}
	if c := n.Copies(); c != nil {
		c.Changed = func() { // a channel waits for its title
			if a.lb != nil {
				a.lb.client.ReportSoon()
			}
		}
		// room for twice the file (H.264 made of HEVC is larger) and the headroom
		c.Room = func(size int64) error {
			u, err := diskUsage(cfg.Library)
			if err != nil {
				return nil // not known here: the write says it
			}
			if need := int64(float64(u.Total)*place.Headroom) + size; int64(u.Free) < need {
				return fmt.Errorf("%s: %d bytes free, %d needed", uplink.VODErrNoSpace, u.Free, need)
			}
			return nil
		}
		c.Limit = func() int64 {
			u, err := diskUsage(cfg.Library)
			if err != nil {
				return 0
			}
			return int64(float64(u.Total) * place.CopiesShare)
		}
	}
	a.vod = &vodState{node: n, clients: map[uint32]vodClientEntry{}}
	if p := n.Pipeline(); p != nil {
		if a.vod.imp, err = newVODImporter(a, p, cfg.StateDir); err != nil {
			n.Close()
			a.vod = nil
			a.vodErr = err.Error()
			return err
		}
	}
	n.SetClientFor(func(o cache.Origin) *http.Client {
		if o.ID == 0 {
			return nil
		}
		if c := a.vodClient(o.ID); c != nil {
			return c
		}
		return noIdentity
	})
	n.SetSubsFetch(a.vodSubsFetch)
	n.Start()
	return nil
}

// vodSubsFetch reads a file's added subtitles from Main's link port
// (uplink.VODFile.SubsURL); an address elsewhere is not asked.
func (a *Agent) vodSubsFetch(ctx context.Context, src string) ([]byte, error) {
	l := a.lb
	if l == nil || l.id == nil || l.client.MainURL() == "" || !strings.HasPrefix(src, strings.TrimRight(l.client.MainURL(), "/")+"/") {
		return nil, errors.New("not an address of Main, or no link identity yet")
	}
	c := &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13,
		Certificates: []tls.Certificate{l.id.TLS}, RootCAs: l.id.CAs}, TLSHandshakeTimeout: 15 * time.Second, DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, vod.MaxSubsBody+1))
	if err == nil && len(b) > vod.MaxSubsBody {
		err = errors.New("the answer is too large")
	}
	return b, err
}

// sameDisk: both directories take their room from one file system.
func sameDisk(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	if err1 != nil || err2 != nil {
		return false
	}
	p, ok1 := x.Sys().(*syscall.Stat_t)
	q, ok2 := y.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && p.Dev == q.Dev
}

// VOD is the agent's VOD node (nil when VOD is off).
func (a *Agent) VOD() *vod.Node {
	if a.vod == nil {
		return nil
	}
	return a.vod.node
}

func (a *Agent) closeVOD() {
	if a.vod != nil {
		if a.vod.imp != nil {
			a.vod.imp.close()
		}
		a.vod.node.Close()
	}
}

// serveVODFile: GET /vod/<n>.mp4.
func (a *Agent) serveVODFile(w http.ResponseWriter, r *http.Request) {
	idStr, ok := strings.CutSuffix(r.PathValue("file"), ".mp4")
	if a.vod == nil || !ok {
		http.NotFound(w, r)
		return
	}
	f, ok := a.vodLookup(idStr)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var line uint64
	sid := ""
	out := w
	if a.lb != nil {
		ch := uplink.VODChannel(f.Num)
		p, ok := a.lb.admit(w, r, ch, kindVOD)
		if !ok {
			return
		}
		if p.fresh { // the token is spent: seeks and resumes use the session
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, idStr+".mp4?s="+p.sid, http.StatusFound)
			return
		}
		ss, ok := a.lb.sess.Touch(p.sid, ch, p.ip)
		if !ok {
			refuse(w, http.StatusForbidden, "session ended")
			return
		}
		line, sid = ss.Line, p.sid
		ctx, end := a.vodHold(r.Context(), w, p.sid, ch, p.ip, false)
		defer end()
		ctx, kept := a.keepFilm(ctx, w, p.sid, ch, p.ip)
		defer kept.drop()
		r = r.WithContext(ctx)
		// the variant for older players is another file than the one Main knows the size and length of
		t, own := pace.Title{}, !variant.UseVariant(a.vod.node.Mode(line), f.NeedsVariant)
		if own {
			t = pace.Title{Size: f.Size, DurationMS: f.DurationMS}
		}
		paced := a.vodPaced(ctx, a.vodWriter(ctx, w, sid, kept), sid, line, ch, p.ip, t, own)
		defer paced.End()
		out = paced
	} else {
		ctx, kept := a.keepFilm(r.Context(), w, "", 0, netip.Addr{})
		defer kept.drop()
		r = r.WithContext(ctx)
		out = a.vodWriter(ctx, w, sid, kept)
	}
	a.vod.node.Serve(out, r, f, "", line, "")
}

// serveVODPart: GET /vod/<n>/<derivative>.
func (a *Agent) serveVODPart(w http.ResponseWriter, r *http.Request) {
	if a.vod == nil {
		http.NotFound(w, r)
		return
	}
	idStr, name := r.PathValue("id"), r.PathValue("name")
	if !vod.ValidName(name) {
		http.NotFound(w, r)
		return
	}
	f, ok := a.vodLookup(idStr)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var line uint64
	query, sid := "", ""
	var out http.ResponseWriter
	if a.lb != nil {
		ch := uplink.VODChannel(f.Num)
		var p playPass
		if name == "hls/master.m3u8" || name == "trick.vtt" { // entry points: a token opens the session
			if p, ok = a.lb.admit(w, r, ch, kindVOD); !ok {
				return
			}
		} else if p, ok = a.lb.continueVOD(w, r, ch); !ok {
			return
		}
		ss, ok := a.lb.sess.Touch(p.sid, ch, p.ip)
		if !ok {
			refuse(w, http.StatusForbidden, "session ended")
			return
		}
		line, query, sid = ss.Line, "s="+p.sid, p.sid
		ctx, end := a.vodHold(r.Context(), w, p.sid, ch, p.ip, true)
		defer end()
		r = r.WithContext(ctx)
		out = a.vodWriter(ctx, w, sid, nil)
		// the film itself in pieces, when they are the file's own picture and sound; playlists, pictures
		// and subtitles are never held back
		if vod.Segment(name) && !f.NeedsVariant {
			paced := a.vodPaced(ctx, out, sid, line, ch, p.ip, pace.Title{Size: f.Size, DurationMS: f.DurationMS}, false)
			defer paced.End()
			out = paced
		}
	} else {
		out = a.vodWriter(r.Context(), w, sid, nil)
	}
	a.vod.node.Serve(out, r, f, name, line, query)
}

// vodLookup finds a file: in LB mode only by Main's number.
func (a *Agent) vodLookup(idStr string) (vod.File, bool) {
	f, ok := a.vod.node.Lookup(idStr)
	if !ok {
		return vod.File{}, false
	}
	if a.lb != nil && (f.Num == 0 || strconv.FormatUint(f.Num, 10) != idStr) {
		return vod.File{}, false
	}
	return f, true
}

// continueVOD lets a request in with a live VOD session only.
func (l *LB) continueVOD(w http.ResponseWriter, r *http.Request, ch uint64) (playPass, bool) {
	if l.blocked(w, l.decide()) {
		return playPass{}, false
	}
	sid, ip := r.URL.Query().Get("s"), peerIP(r)
	if _, ok := l.sess.Touch(sid, ch, ip); !ok {
		refuse(w, http.StatusForbidden, "session required")
		return playPass{}, false
	}
	if !l.claim(sid, kindVOD) {
		refuse(w, http.StatusForbidden, "session is in use for another format")
		return playPass{}, false
	}
	return playPass{sid: sid, num: ch, ip: ip}, true
}

// vodHold keeps the session alive while a response is sent (a long
// download is one request) and ends the response when the session is
// closed (revoked, closed by Main, cancel). Several responses of one
// session may run at once (Range requests).
func (a *Agent) vodHold(parent context.Context, w http.ResponseWriter, sid string, ch uint64, ip netip.Addr, hls bool) (context.Context, func()) {
	stop, over := stopWrites(w)
	ctx, end := a.filmHold(parent, sid, ch, ip, hls, stop)
	return ctx, func() { over(); end() }
}

// stopWrites returns what ends a write to w that is blocked on a slow viewer,
// and what has to be called when the response is complete: stop does nothing
// from then on.
func stopWrites(w http.ResponseWriter) (stop, over func()) {
	rc := http.NewResponseController(w)
	var mu sync.Mutex
	ended := false
	return func() {
			mu.Lock()
			defer mu.Unlock()
			if !ended { // never on a keep-alive connection's next request
				_ = rc.SetWriteDeadline(time.Now())
			}
		}, func() {
			mu.Lock()
			defer mu.Unlock()
			ended = true
			_ = rc.SetWriteDeadline(time.Time{})
		}
}

// filmHold is vodHold for an answer wherever it is sent (kept.go): stop is
// called when the session ends.
func (a *Agent) filmHold(parent context.Context, sid string, ch uint64, ip netip.Addr, hls bool, stop func()) (context.Context, func()) {
	ctx, cancelCtx := context.WithCancel(parent)
	cancel := func() {
		cancelCtx()
		stop()
	}
	c := &vodConn{cancel: cancel}
	v := &a.vodConns
	v.mu.Lock()
	if v.conns == nil {
		v.conns = map[string]map[*vodConn]struct{}{}
	}
	if v.conns[sid] == nil {
		v.conns[sid] = map[*vodConn]struct{}{}
	}
	v.conns[sid][c] = struct{}{}
	v.mu.Unlock()
	a.lb.mu.Lock()
	stopped := a.lb.stopped
	a.lb.mu.Unlock()
	if stopped {
		cancel()
	}
	go func() {
		t := time.NewTicker(access.SessionIdle / 4)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if _, ok := a.lb.sess.Touch(sid, ch, ip); !ok {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		cancelCtx()
		v.mu.Lock()
		delete(v.conns[sid], c)
		if len(v.conns[sid]) == 0 {
			delete(v.conns, sid)
			if v.last == nil {
				v.last = map[string]vodLast{}
			}
			v.last[sid] = vodLast{time.Now(), hls}
		}
		v.mu.Unlock()
	}
}

// vodWriter ends a response when the viewer takes nothing for the
// agent's WriteTimeout, and at once when ctx ends (the session was
// revoked or closed: a download served from disk stops too).
// What goes out counts as sent to the session's viewer.
func (a *Agent) vodWriter(ctx context.Context, w http.ResponseWriter, sid string, kept *keptAnswer) http.ResponseWriter {
	d := &deadlineWriter{ResponseWriter: w, ctx: ctx, rc: http.NewResponseController(w), d: a.WriteTimeout}
	if a.lb != nil {
		d.sent = func(n int) {
			a.lb.addSent(sid, int64(n))
			kept.sent(n)
		}
	}
	return d
}

// keepFilm notes a film's answer as one that ends in this process (kept.go).
func (a *Agent) keepFilm(ctx context.Context, w http.ResponseWriter, sid string, num uint64, ip netip.Addr) (context.Context, *keptAnswer) {
	ctx, cancel := context.WithCancel(ctx)
	stop, over := stopWrites(w)
	k := a.keepAnswer(keptView{Kind: keptFilm, SID: sid, Num: num, IP: ipString(ip)}, nil, func() { cancel(); stop() })
	a.kept.mu.Lock()
	k.more = append(k.more, over)
	a.kept.mu.Unlock()
	return ctx, k
}

type deadlineWriter struct {
	http.ResponseWriter
	ctx  context.Context
	rc   *http.ResponseController
	d    time.Duration
	sent func(n int)
}

func (d *deadlineWriter) Write(b []byte) (int, error) {
	if err := d.ctx.Err(); err != nil {
		return 0, err
	}
	_ = d.rc.SetWriteDeadline(time.Now().Add(d.d))
	n, err := d.ResponseWriter.Write(b)
	if d.sent != nil {
		d.sent(n)
	}
	return n, err
}

// Flush: a remote title is passed on as it comes.
func (d *deadlineWriter) Flush() { _ = d.rc.Flush() }

func (d *deadlineWriter) Unwrap() http.ResponseWriter { return d.ResponseWriter }

// vodDrop ends the VOD responses of a session.
func (a *Agent) vodDrop(sid string) {
	a.vodConns.mu.Lock()
	cs := a.vodConns.conns[sid]
	delete(a.vodConns.conns, sid)
	a.vodConns.mu.Unlock()
	for c := range cs {
		c.cancel()
	}
}

// vodDropAll ends every VOD response.
func (a *Agent) vodDropAll() {
	a.vodConns.mu.Lock()
	all := a.vodConns.conns
	a.vodConns.conns = map[string]map[*vodConn]struct{}{}
	a.vodConns.mu.Unlock()
	for _, cs := range all {
		for c := range cs {
			c.cancel()
		}
	}
}

// serveVODOrigin: GET /vod-origin/v1/<key> for another LB, with its link
// certificate.
func (a *Agent) serveVODOrigin(w http.ResponseWriter, req *http.Request) {
	if a.vod == nil {
		http.NotFound(w, req)
		return
	}
	r := &a.relay
	r.mu.Lock()
	cas := r.cas
	r.mu.Unlock()
	if req.TLS == nil {
		http.Error(w, "origin needs TLS", http.StatusForbidden)
		return
	}
	if _, err := verifyLB(req.TLS.PeerCertificates, cas); err != nil {
		http.Error(w, "not an LB of this Main", http.StatusForbidden)
		return
	}
	a.vod.node.ServeOrigin(w, req, req.PathValue("key"))
}

// vodClient is the client for origin LB lb: the agent's link certificate,
// and only that LB's certificate accepted.
func (a *Agent) vodClient(lb uint32) *http.Client {
	r := &a.relay
	r.mu.Lock()
	cert, cas := r.cert, r.cas
	r.mu.Unlock()
	v := a.vod
	v.mu.Lock()
	defer v.mu.Unlock()
	if e := v.clients[lb]; e.c != nil && e.cert == cert { // a renewed link certificate makes a new client
		return e.c
	}
	if old := v.clients[lb].c; old != nil {
		old.CloseIdleConnections()
	}
	if cert == nil || cas == nil {
		return nil // no link identity yet: the request fails and the next origin is tried
	}
	c := &http.Client{
		Transport: a.peers.secure(&http.Transport{TLSClientConfig: relayClientTLS(*cert, cas, lb), TLSHandshakeTimeout: 5 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, MaxIdleConnsPerHost: 4, IdleConnTimeout: 90 * time.Second, DisableCompression: true}),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	v.clients[lb] = vodClientEntry{cert: cert, c: c}
	return c
}

// noIdentity fails origin requests made before the link identity is set.
var noIdentity = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
	return nil, errors.New("vod: no link identity for origin requests")
})}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// vodMessage applies Main's VOD message.
func (l *LB) vodMessage(m uplink.Message) {
	a := l.a
	if a.vod == nil || m.VOD == nil {
		return
	}
	v := m.VOD
	files := make([]vod.File, 0, len(v.Files))
	for _, f := range v.Files {
		vf := vod.File{ID: f.ID, Num: f.Num, Size: f.Size, ETag: f.ETag, NeedsVariant: f.NeedsVariant, Pinned: f.Pinned, HLS: f.HLS, WantMedia: f.WantMedia,
			SubsRev: f.SubsRev, SubsURL: f.SubsURL, SubsAsk: f.SubsAsk,
			DurationMS: f.DurationMS}
		for _, o := range f.Origins {
			if o.LB == l.id.LB {
				continue // this LB itself
			}
			// the client is picked per request (SetClientFor): the current link certificate
			vf.Origins = append(vf.Origins, cache.Origin{Name: "lb-" + strconv.FormatUint(uint64(o.LB), 10),
				URL: "https://" + o.Addr + vodOriginPrefix, ID: o.LB})
		}
		files = append(files, vf)
	}
	n := a.vod.node
	if len(files) > 0 || len(v.Removed) > 0 || v.Full {
		n.SetCatalog(files, v.Removed, v.Full)
	}
	if len(v.Lines) > 0 || v.LinesFull {
		modes := make(map[uint64]variant.Mode, len(v.Lines))
		for line, mode := range v.Lines {
			modes[line] = variant.Mode(mode)
		}
		n.SetLines(modes, v.LinesFull)
	}
	if len(v.Popular) > 0 {
		n.SetPopular(v.Popular)
	}
}

// vodReport adds the VOD part of a report: alarms since the last one and
// imported files Main has not listed yet.
func (a *Agent) vodReport(rep *uplink.Report) {
	if a.vod == nil {
		if a.vodErr != "" {
			rep.VOD = &uplink.VODStatus{Error: a.vodErr}
		}
		return
	}
	n := a.vod.node
	rep.VOD = a.vodStatus()
	for _, al := range n.TakeAlarms() {
		rep.VODAlarms = append(rep.VODAlarms, uplink.VODAlarm{Key: al.Key, At: al.At, Error: al.Error, Origins: al.Origins})
	}
	for _, x := range n.SubsTaken(maxMedia) {
		rep.VODSubs = append(rep.VODSubs, uplink.VODSubsState{ID: x.ID, Rev: x.Rev})
	}
	for _, m := range n.WantedMedia(maxMedia) {
		rep.VODMedia = append(rep.VODMedia, uplink.VODMedia{ID: m.ID, Probe: m.Probe})
	}
	for _, r := range n.Unlisted(maxReady) {
		rep.VODReady = append(rep.VODReady, uplink.VODReady{ID: r.ID, Kind: r.Kind, Name: r.Name, Size: r.Size, ETag: r.ETag,
			Duration: r.Duration, NeedsVariant: r.NeedsVariant, HLS: r.HLS, Folder: r.Folder, FolderKey: r.FolderKey, FolderDir: r.FolderDir})
	}
}

// serveVODQueue: GET /vod/queue.json, the import's visible queue and the
// cache (admin listener).
func (a *Agent) serveVODQueue(w http.ResponseWriter, r *http.Request) {
	if a.vod == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(a.vod.node.View())
}

func (a *Agent) vodMetrics(w io.Writer) {
	if a.vod != nil {
		a.vod.node.Metrics(w)
	}
}
