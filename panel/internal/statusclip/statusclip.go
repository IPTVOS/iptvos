// Package statusclip plays a short video instead of an error when a line may
// not watch: the subscription expired, the line is blocked, too many devices,
// not allowed from here, the channel is offline, or maintenance runs. Players show an error
// text badly or not at all; a clip tells the viewer what is going on.
//
// Each situation has a standard clip (clips/*.ts, made with
// scripts/make-status-clips.sh); the operator can upload an own MPEG-TS clip
// (DATA_DIR/status-clips/<kind>.ts) or switch a situation off (the player then
// gets the error as before).
package statusclip

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

//go:embed clips/*.ts
var defaults embed.FS

// Kind is a situation with its own clip.
type Kind string

const (
	Expired Kind = "expired" // subscription ran out
	Banned  Kind = "banned"  // line banned, disabled, or its provider suspended
	Limit   Kind = "limit"   // too many devices at once
	Blocked Kind = "blocked" // not from this IP, country, network, ISP or app
	Offline Kind = "offline" // the channel's sources are dead

	Maintenance Kind = "maintenance" // as Offline, during announced maintenance
)

// Kinds in the order the settings show them.
var Kinds = []Kind{Expired, Banned, Limit, Blocked, Offline, Maintenance}

func valid(k Kind) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// ForError is the situation of a playback refusal (false: no clip, e.g. wrong password).
func ForError(err error) (Kind, bool) {
	switch {
	case errors.Is(err, auth.ErrExpired):
		return Expired, true
	case errors.Is(err, auth.ErrBanned), errors.Is(err, auth.ErrDisabled), errors.Is(err, auth.ErrSuspended):
		return Banned, true
	case errors.Is(err, auth.ErrMaxConnections), errors.Is(err, auth.ErrOtherHome), errors.Is(err, auth.ErrTakenOver):
		return Limit, true
	case errors.Is(err, auth.ErrIPNotAllowed), errors.Is(err, auth.ErrCountryNotAllowed), errors.Is(err, auth.ErrClientNotAllowed),
		errors.Is(err, auth.ErrISPNotAllowed), errors.Is(err, auth.ErrVPNNotAllowed), errors.Is(err, auth.ErrMagOnly):
		return Blocked, true
	}
	return "", false
}

const (
	settingOff = "status_clips_off" // JSON list of the kinds switched off
	maxUpload  = 30 << 20
	maxLoop    = 10 * time.Minute // a looped .ts answer ends here; the player reconnects
)

// Service holds the clips.
type Service struct {
	dir string
	st  *store.Store

	mu    sync.Mutex
	clips map[Kind]*clip
	off   map[Kind]bool
	offAt time.Time
}

type clip struct {
	data   []byte
	dur    time.Duration
	custom bool
	at     time.Time
}

func New(dataDir string, st *store.Store) *Service {
	return &Service{dir: filepath.Join(dataDir, "status-clips"), st: st, clips: map[Kind]*clip{}}
}

func (s *Service) path(k Kind) string { return filepath.Join(s.dir, string(k)+".ts") }

func (s *Service) get(k Kind) (*clip, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.clips[k]; c != nil {
		return c, nil
	}
	c := &clip{}
	if b, err := os.ReadFile(s.path(k)); err == nil {
		c.data, c.custom = b, true
		if fi, err := os.Stat(s.path(k)); err == nil {
			c.at = fi.ModTime()
		}
	} else {
		b, err := defaults.ReadFile("clips/" + string(k) + ".ts")
		if err != nil {
			return nil, err
		}
		c.data = b
	}
	c.dur = Duration(c.data)
	s.clips[k] = c
	return c, nil
}

// Enabled tells whether a situation plays its clip (all are on unless switched off).
func (s *Service) Enabled(ctx context.Context, k Kind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.off == nil || time.Since(s.offAt) > 30*time.Second {
		off := map[Kind]bool{}
		if raw, err := s.st.Setting(ctx, settingOff, "[]"); err == nil {
			var list []Kind
			_ = json.Unmarshal([]byte(raw), &list)
			for _, x := range list {
				off[x] = true
			}
		}
		s.off, s.offAt = off, time.Now()
	}
	return !s.off[k]
}

// ---- playing --------------------------------------------------------------

// Serve answers a stream request with the clip: an HLS playlist that repeats
// it when the player asked for .m3u8, else the MPEG-TS clip in a loop while
// more says so (nil: up to maxLoop). The player connects again after it.
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, k Kind, hls bool, more func() bool) bool {
	c, err := s.get(k)
	if err != nil || len(c.data) == 0 {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Status-Clip", string(k))
	if hls {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte(playlist(k, c.dur, time.Now())))
		return true
	}
	w.Header().Set("Content-Type", "video/mp2t")
	if r.Method == http.MethodHead {
		return true
	}
	flush, _ := w.(http.Flusher)
	end := time.Now().Add(maxLoop)
	for time.Now().Before(end) {
		if _, err := w.Write(c.data); err != nil {
			return true
		}
		if flush != nil {
			flush.Flush()
		}
		// the next round shortly before this one has played (players buffer a few seconds)
		wait := c.dur - 2*time.Second
		if wait < time.Second {
			wait = time.Second
		}
		select {
		case <-r.Context().Done():
			return true
		case <-time.After(wait):
		}
		if more != nil && !more() {
			return true
		}
	}
	return true
}

// playlist is a live HLS playlist that keeps repeating the clip: the media
// sequence follows the clock, every segment is the clip again.
func playlist(k Kind, dur time.Duration, now time.Time) string {
	sec := int64(dur / time.Second)
	if sec < 1 {
		sec = 1
	}
	seq := now.Unix() / sec
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-DISCONTINUITY-SEQUENCE:%d\n", sec+1, seq, seq)
	for i := int64(0); i < 3; i++ {
		if i > 0 {
			b.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n/status-clip/%s.ts?n=%d\n", dur.Seconds(), k, seq+i)
	}
	return b.String()
}

// ServeSegment is GET /status-clip/{kind}.ts: the clip once (HLS segments).
func (s *Service) ServeSegment(w http.ResponseWriter, r *http.Request) {
	k := Kind(strings.TrimSuffix(r.PathValue("file"), ".ts"))
	if !valid(k) {
		http.NotFound(w, r)
		return
	}
	c, err := s.get(k)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(c.data)
}

// ---- settings -------------------------------------------------------------

// Info is a situation for the settings.
type Info struct {
	Kind      Kind       `json:"kind"`
	Enabled   bool       `json:"enabled"`
	Custom    bool       `json:"custom"`
	Seconds   float64    `json:"seconds"`
	Size      int        `json:"size"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

func (s *Service) List(ctx context.Context) ([]Info, error) {
	out := make([]Info, 0, len(Kinds))
	for _, k := range Kinds {
		c, err := s.get(k)
		if err != nil {
			return nil, err
		}
		i := Info{Kind: k, Enabled: s.Enabled(ctx, k), Custom: c.custom, Seconds: c.dur.Seconds(), Size: len(c.data)}
		if c.custom {
			at := c.at
			i.UpdatedAt = &at
		}
		out = append(out, i)
	}
	return out, nil
}

// SetEnabled switches a situation on or off.
func (s *Service) SetEnabled(ctx context.Context, k Kind, on bool) error {
	if !valid(k) {
		return ErrKind
	}
	off := []Kind{}
	for _, x := range Kinds {
		if x == k && !on || x != k && !s.Enabled(ctx, x) {
			off = append(off, x)
		}
	}
	raw, _ := json.Marshal(off)
	if err := s.st.SetSetting(ctx, settingOff, string(raw)); err != nil {
		return err
	}
	s.mu.Lock()
	s.off = nil
	s.mu.Unlock()
	return nil
}

var (
	ErrKind     = errors.New("unknown situation")
	ErrNotTS    = errors.New("not an MPEG-TS file")
	ErrTooLarge = errors.New("file too large")
)

// Upload replaces a situation's clip with an own MPEG-TS file.
func (s *Service) Upload(k Kind, data []byte) error {
	if !valid(k) {
		return ErrKind
	}
	if len(data) > maxUpload {
		return ErrTooLarge
	}
	if !IsTS(data) {
		return ErrNotTS
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	tmp := s.path(k) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path(k)); err != nil {
		return err
	}
	s.forget(k)
	return nil
}

// Reset goes back to the standard clip.
func (s *Service) Reset(k Kind) error {
	if !valid(k) {
		return ErrKind
	}
	if err := os.Remove(s.path(k)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.forget(k)
	return nil
}

func (s *Service) forget(k Kind) {
	s.mu.Lock()
	delete(s.clips, k)
	s.mu.Unlock()
}

// Clip returns the clip of a situation (preview in the panel).
func (s *Service) Clip(k Kind) ([]byte, error) {
	if !valid(k) {
		return nil, ErrKind
	}
	c, err := s.get(k)
	if err != nil {
		return nil, err
	}
	return c.data, nil
}

// ---- MPEG-TS ----------------------------------------------------------------

const pkt = 188

// IsTS checks the sync bytes of the first packets.
func IsTS(b []byte) bool {
	if len(b) < pkt*4 {
		return false
	}
	for i := 0; i < 4; i++ {
		if b[i*pkt] != 0x47 {
			return false
		}
	}
	return true
}

// Duration is the play time of an MPEG-TS clip from the first and last PTS
// of its PES packets (10 s when it cannot be read).
func Duration(b []byte) time.Duration {
	var first, last int64 = -1, -1
	for off := 0; off+pkt <= len(b); off += pkt {
		p := b[off : off+pkt]
		if p[0] != 0x47 || p[1]&0x40 == 0 { // no payload start
			continue
		}
		i := 4
		if afc := p[3] >> 4 & 3; afc == 2 || afc == 0 {
			continue // no payload
		} else if afc == 3 {
			i += 1 + int(p[4])
		}
		if i+14 > pkt || p[i] != 0 || p[i+1] != 0 || p[i+2] != 1 {
			continue
		}
		if p[i+7]&0x80 == 0 { // no PTS
			continue
		}
		q := p[i+9:]
		pts := int64(q[0]>>1&7)<<30 | int64(q[1])<<22 | int64(q[2]>>1)<<15 | int64(q[3])<<7 | int64(q[4]>>1)
		if first < 0 || pts < first {
			first = pts
		}
		if pts > last {
			last = pts
		}
	}
	if first < 0 || last <= first {
		return 10 * time.Second
	}
	d := time.Duration(last-first) * time.Second / 90000
	if d < time.Second {
		d = time.Second
	}
	return d
}
