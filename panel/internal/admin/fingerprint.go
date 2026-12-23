package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// Fingerprint on 2.0 (#108, owner decision K-224; team only). Two parts,
// both on the stream servers (package fpmark, streamlink/fingerprint.go):
//
//   - the invisible mark, a channel's option: every viewer's output carries
//     its line's signed mark; a recording or the address of a restream
//     names the line (the detector)
//
//   - the visible fingerprint, on demand for a suspicious line on one
//     channel until a time: the line's viewers of that channel see a text
//     in the picture (one encode on the server where it watches, only while
//     it watches)
//
//     GET    /api/admin/streams/{id}/fingerprint          the channel's mark, its viewers now, the visible fingerprints and what the servers report
//     PUT    /api/admin/streams/{id}/fingerprint/mark     {on}: the invisible mark on or off
//     POST   /api/admin/streams/{id}/fingerprint          {lines, mode: username|id|custom, text, size, position, opacity, visible, period, minutes}
//     DELETE /api/admin/streams/{id}/fingerprint[?line=]  end the visible fingerprints on this channel (of one line)
//     POST   /api/admin/fingerprint/detect                a recording (multipart "file") or {url}: the marks in it
func (h *Handler) registerFingerprint(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/streams/{id}/fingerprint", h.guard.Protect("admin", h.getFingerprint))
	mux.HandleFunc("PUT /api/admin/streams/{id}/fingerprint/mark", h.guard.Protect("admin", h.setFingerprintMark))
	mux.HandleFunc("POST /api/admin/streams/{id}/fingerprint", h.guard.Protect("admin", h.startFingerprint))
	mux.HandleFunc("DELETE /api/admin/streams/{id}/fingerprint", h.guard.Protect("admin", h.stopFingerprint))
	mux.HandleFunc("POST /api/admin/fingerprint/detect", h.guard.Protect("admin", h.detectFingerprint))
}

// fingerprintEngine is what the fingerprint needs of the 2.0 engine
// (streamlink.Engine).
type fingerprintEngine interface {
	MarkKey() []byte
	Marked(ctx context.Context, id int64) (bool, error)
	SetMarked(ctx context.Context, id int64, on bool, by string) error
	Overlays(ctx context.Context, streamID int64) ([]streamlink.Overlay, error)
	SetOverlay(ctx context.Context, o streamlink.Overlay) error
	RemoveOverlays(ctx context.Context, streamID, line int64) (int, error)
	OverlayRuns() map[[2]int64][]streamlink.OverlayRun
	OldServers() int
}

// fpEngine returns the engine, or answers that the fingerprint needs it.
func (h *Handler) fpEngine(w http.ResponseWriter, r *http.Request) (fingerprintEngine, bool) {
	if e, ok := h.engine2.(fingerprintEngine); ok && h.engine2 != nil {
		return e, true
	}
	httpx.Error(w, r, h.b, http.StatusConflict, "error.fp_needs_engine")
	return nil, false
}

type fpViewer struct {
	LineID      int64    `json:"line_id"`
	Username    string   `json:"username"`
	Connections int      `json:"connections"`
	IPs         []string `json:"ips"`
	Countries   []string `json:"countries"`
	Marked      bool     `json:"marked"` // a visible fingerprint is in force for it on this channel
}

type fpOverlayView struct {
	streamlink.Overlay
	Username string                  `json:"username"`
	Watching bool                    `json:"watching"`
	Runs     []streamlink.OverlayRun `json:"runs"`
}

// channelViewers returns the stream and the lines watching it now.
func (h *Handler) channelViewers(r *http.Request) (*store.Stream, []fpViewer, error) {
	id, ok := pathID(r)
	if !ok {
		return nil, nil, store.ErrNotFound
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		return nil, nil, err
	}
	conns, err := h.connections(r.Context())
	if err != nil {
		return nil, nil, err
	}
	by := map[int64]*fpViewer{}
	for _, c := range conns {
		if c.Stream != s.Slug || c.UserID == 0 {
			continue
		}
		v := by[c.UserID]
		if v == nil {
			v = &fpViewer{LineID: c.UserID, Username: c.Username, IPs: []string{}, Countries: []string{}}
			by[c.UserID] = v
		}
		v.Connections++
		if !contains(v.IPs, c.IP) {
			v.IPs = append(v.IPs, c.IP)
		}
		if c.Country != "" && !contains(v.Countries, c.Country) {
			v.Countries = append(v.Countries, c.Country)
		}
	}
	out := make([]fpViewer, 0, len(by))
	for _, v := range by {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Username) < strings.ToLower(out[j].Username) })
	return s, out, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func (h *Handler) getFingerprint(w http.ResponseWriter, r *http.Request) {
	e, ok := h.fpEngine(w, r)
	if !ok {
		return
	}
	s, viewers, err := h.channelViewers(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	marked, err := e.Marked(r.Context(), s.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ovs, err := e.Overlays(r.Context(), s.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	all, err := e.Overlays(r.Context(), 0)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	runs := e.OverlayRuns()
	watching := map[int64]bool{}
	for i := range viewers {
		watching[viewers[i].LineID] = true
	}
	views := make([]fpOverlayView, 0, len(ovs))
	for _, o := range ovs {
		v := fpOverlayView{Overlay: o, Watching: watching[o.LineID], Runs: runs[[2]int64{o.LineID, o.StreamID}]}
		if v.Runs == nil {
			v.Runs = []streamlink.OverlayRun{}
		}
		if u, err := h.st.UserByID(r.Context(), o.LineID); err == nil {
			v.Username = u.Username
		}
		views = append(views, v)
		for i := range viewers {
			if viewers[i].LineID == o.LineID {
				viewers[i].Marked = true
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"stream":      map[string]any{"id": s.ID, "name": s.Name, "slug": s.Slug},
		"mark":        marked,
		"viewers":     viewers,
		"overlays":    views,
		"in_force":    len(all),
		"max":         streamlink.MaxOverlays,
		"old_servers": e.OldServers(),
		"servers":     h.fpServerNames(r.Context()),
	})
}

func (h *Handler) setFingerprintMark(w http.ResponseWriter, r *http.Request) {
	e, ok := h.fpEngine(w, r)
	if !ok {
		return
	}
	var in struct {
		On bool `json:"on"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if s.StreamType != "live" {
		h.badRequest(w, r, "only live channels carry the mark")
		return
	}
	if err := e.SetMarked(r.Context(), s.ID, in.On, adminName(r)); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]bool{"mark": in.On})
}

func adminName(r *http.Request) string {
	if p := principal(r); p != nil && p.Admin != nil {
		return p.Admin.Username
	}
	return ""
}

type fpRequest struct {
	Lines    []int64 `json:"lines"`
	Mode     string  `json:"mode"` // username | id | custom
	Text     string  `json:"text"`
	Size     string  `json:"size"`
	Position string  `json:"position"`
	Opacity  int     `json:"opacity"`
	Visible  int     `json:"visible"`
	Period   int     `json:"period"`
	Minutes  int     `json:"minutes"` // how long it stays in force (default 30, at most 24 h)
}

func (h *Handler) startFingerprint(w http.ResponseWriter, r *http.Request) {
	e, ok := h.fpEngine(w, r)
	if !ok {
		return
	}
	var in fpRequest
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch in.Mode {
	case "", "username", "id", "custom":
	default:
		h.badRequest(w, r, "mode is username, id or custom")
		return
	}
	if in.Mode == "custom" {
		if _, err := (fpmark.Overlay{Text: in.Text}).Clean(); err != nil {
			h.badRequest(w, r, "text is required (max 60 characters)")
			return
		}
	}
	if len(in.Lines) == 0 || len(in.Lines) > streamlink.MaxOverlays {
		h.badRequest(w, r, fmt.Sprintf("choose 1 to %d lines", streamlink.MaxOverlays))
		return
	}
	if in.Minutes == 0 {
		in.Minutes = 30
	}
	if in.Minutes < 5 || in.Minutes > streamlink.MaxOverlayHours*60 {
		h.badRequest(w, r, "minutes is 5 to 1440")
		return
	}
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if s.StreamType != "live" {
		h.badRequest(w, r, "only live channels")
		return
	}
	started := []string{}
	for _, lineID := range in.Lines {
		u, err := h.st.UserByID(r.Context(), lineID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		text := u.Username
		switch in.Mode {
		case "id":
			text = "#" + strconv.FormatInt(u.ID, 10)
		case "custom":
			text = in.Text
		}
		o, err := fpmark.Overlay{Text: text, Size: in.Size, Pos: in.Position, Opacity: in.Opacity, Period: in.Period, Visible: in.Visible}.Clean()
		if err != nil {
			h.badRequest(w, r, "the text has no printable character")
			return
		}
		err = e.SetOverlay(r.Context(), streamlink.Overlay{LineID: u.ID, StreamID: s.ID, Text: o.Text, Size: o.Size, Position: o.Pos,
			Opacity: o.Opacity, Period: o.Period, Visible: o.Visible, Until: time.Now().Add(time.Duration(in.Minutes) * time.Minute), By: adminName(r)})
		if errors.Is(err, streamlink.ErrTooManyOverlays) {
			httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.fp_too_many", "max", strconv.Itoa(streamlink.MaxOverlays))
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		started = append(started, u.Username)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"marked": started})
}

func (h *Handler) stopFingerprint(w http.ResponseWriter, r *http.Request) {
	e, ok := h.fpEngine(w, r)
	if !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	only, _ := strconv.ParseInt(r.URL.Query().Get("line"), 10, 64)
	n, err := e.RemoveOverlays(r.Context(), id, only)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"stopped": n})
}

// fpServerNames maps the stream servers' ids to their names ("" when the
// engine cannot list them).
func (h *Handler) fpServerNames(ctx context.Context) map[string]string {
	out := map[string]string{}
	if e, ok := h.engine2.(interface {
		Servers(context.Context) ([]streamlink.ServerView, error)
	}); ok {
		if list, err := e.Servers(ctx); err == nil {
			for _, s := range list {
				out[strconv.FormatUint(uint64(s.ID), 10)] = s.Name
			}
		}
	}
	return out
}

// ---- detector ---------------------------------------------------------------------------

// Detector limits: what an upload or a URL may bring, how long a URL is
// read, and how many detections run at once.
const (
	fpMaxUpload = 512 << 20
	fpMaxFetch  = 256 << 20
	fpFetchTime = 20 * time.Second
)

var fpDetecting = make(chan struct{}, 2)

// fpDialer reaches public addresses only: a URL never makes the panel
// fetch from its own server's services or its LAN. Tests replace it.
var fpDialer = &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !publicAddr(ip.Unmap()) {
		return fmt.Errorf("address not allowed: %s", host)
	}
	return nil
}}

// notPublic are ranges that are neither private nor public on the
// Internet: shared address space (CGNAT, overlay networks), "this network",
// IETF protocol assignments, benchmarking, NAT64.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

// publicAddr: a global unicast address outside the private and special ranges.
func publicAddr(ip netip.Addr) bool {
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func fpClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{DialContext: fpDialer.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second, Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return errors.New("redirect not followed")
			}
			return nil
		},
	}
}

type fpFound struct {
	Line       int64     `json:"line_id"`
	Username   string    `json:"username"` // "" when the line no longer exists
	StreamID   int64     `json:"stream_id"`
	StreamName string    `json:"stream_name"`
	Server     uint32    `json:"server"`
	ServerName string    `json:"server_name"`
	Count      int       `json:"count"`
	First      time.Time `json:"first"`
	Last       time.Time `json:"last"`
}

func (h *Handler) detectFingerprint(w http.ResponseWriter, r *http.Request) {
	e, ok := h.fpEngine(w, r)
	if !ok {
		return
	}
	select {
	case fpDetecting <- struct{}{}:
		defer func() { <-fpDetecting }()
	default:
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.fp_detect_busy")
		return
	}
	sc := &fpmark.Scanner{Key: e.MarkKey()}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	source := ""
	switch ct {
	case "multipart/form-data":
		r.Body = http.MaxBytesReader(w, r.Body, fpMaxUpload)
		mr, err := r.MultipartReader()
		if err != nil {
			h.badRequest(w, r, "a file is needed")
			return
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				h.badRequest(w, r, "a file is needed")
				return
			}
			if part.FormName() != "file" {
				part.Close()
				continue
			}
			source = part.FileName()
			if _, err := io.Copy(sc, part); err != nil {
				var tooBig *http.MaxBytesError
				if errors.As(err, &tooBig) {
					h.badRequest(w, r, "the file is larger than 512 MB: cut a few minutes of it")
				} else {
					h.badRequest(w, r, "the upload broke off")
				}
				return
			}
			break
		}
	default:
		var in struct {
			URL string `json:"url"`
		}
		if err := decode(w, r, &in); err != nil || strings.TrimSpace(in.URL) == "" {
			h.badRequest(w, r, "a file or a url is needed")
			return
		}
		source = strings.TrimSpace(in.URL)
		ctx, cancel := context.WithTimeout(r.Context(), fpFetchTime)
		cw := &countingWriter{w: sc}
		err := fpmark.Fetch(ctx, fpClient(), source, fpMaxFetch, cw)
		cancel()
		if err != nil && cw.n == 0 {
			httpx.Error(w, r, h.b, http.StatusBadGateway, "error.fp_fetch_failed", "detail", fetchReason(err))
			return
		}
	}
	res := sc.Close()
	found := make([]fpFound, 0, len(res.Groups))
	names := map[int64]string{}
	servers := h.fpServerNames(r.Context())
	for _, g := range res.Groups {
		f := fpFound{Line: int64(g.Line), StreamID: int64(g.Channel), Server: g.LB, ServerName: servers[strconv.FormatUint(uint64(g.LB), 10)],
			Count: g.Count, First: g.First, Last: g.Last}
		if u, err := h.st.UserByID(r.Context(), f.Line); err == nil {
			f.Username = u.Username
		}
		if n, ok := names[f.StreamID]; ok {
			f.StreamName = n
		} else if s, err := h.st.StreamByID(r.Context(), f.StreamID); err == nil {
			f.StreamName, names[f.StreamID] = s.Name, s.Name
		}
		found = append(found, f)
	}
	h.log.Info("log.fingerprint_detect", "admin", adminName(r), "bytes", strconv.FormatInt(res.Bytes, 10), "found", strconv.Itoa(len(found)), "invalid", strconv.Itoa(res.Invalid))
	httpx.JSON(w, http.StatusOK, map[string]any{"source": source, "bytes": res.Bytes, "mpegts": res.MPEGTS, "found": found, "invalid": res.Invalid})
}

// fetchReason is a short reason without the panel's internals.
func fetchReason(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "address not allowed"):
		return "the address is not public"
	case strings.Contains(s, "encrypted"):
		return "the playlist is encrypted"
	case strings.Contains(s, "answered"):
		if i := strings.Index(s, "answered"); i >= 0 {
			return s[i:]
		}
	}
	return "the address could not be read"
}

// countingWriter counts what a fetch brought.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return c.w.Write(p)
}
