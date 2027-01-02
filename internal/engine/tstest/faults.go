package tstest

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Faults serves sources that do what damaged or protected sources do, for
// the engine's tests and cmd/iptv-testsrc. Every route plays the synthetic
// pattern of channel <n> in real time:
//
//	/torn/<n>.ts     every Every frames one packet is cut short, in the middle of a write
//	/flip/<n>.ts     every Every frames one packet has no sync byte
//	/lose/<n>.ts     every Every frames one packet is missing, whole
//	/wide192/<n>.ts  192-byte packets (four bytes before each packet)
//	/wide204/<n>.ts  204-byte packets (sixteen bytes after each packet)
//	/cookie/<n>.ts   sets a cookie and redirects to /cookied/<n>.ts, which is 403 without it
//	/empty/<n>.ts    answers 200 and not one byte
//
// and as HLS, with addresses that carry a token which is good for TokenTTL
// (or until Revoke); a request with a token that ran out is answered 403:
//
//	/token/<n>/master.m3u8  the master playlist issues the token of the media playlists, whose segments carry the same one
//	/token/<n>/master.m3u8?audio=1  the same with the sound as a rendition of its own
//	/token/<n>/index.m3u8   a media playlist without a master: every answer issues a new token for its segments
type Faults struct {
	Gen      func(n int) *Gen // the pattern of channel n (nil: the default pattern)
	Every    int              // frames between two faults (default 50: every two seconds)
	TokenTTL time.Duration    // default 20 s
	Frames   int              // frames per HLS segment (default 50: two seconds)
	Pace     time.Duration    // time per frame (default 40 ms; tests play faster)

	epoch atomic.Int64 // tokens issued before the last Revoke have a lower one
	mu    sync.Mutex
	live  map[string]*liveHLS
}

// Revoke makes every token issued so far run out now.
func (f *Faults) Revoke() { f.epoch.Add(1) }

func (f *Faults) gen(n int) *Gen {
	if f.Gen != nil {
		return f.Gen(n)
	}
	return &Gen{Base: int64(n) * 1_000_000}
}

func (f *Faults) every() int {
	if f.Every > 0 {
		return f.Every
	}
	return 50
}

func (f *Faults) pace() time.Duration {
	if f.Pace > 0 {
		return f.Pace
	}
	return 40 * time.Millisecond
}

func channelOf(r *http.Request) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("n"), ".ts"))
	return n, err == nil && n >= 0
}

// Register adds the routes to mux.
func (f *Faults) Register(mux *http.ServeMux) {
	for _, mode := range []string{"torn", "flip", "lose", "wide192", "wide204", "cookied"} {
		mux.HandleFunc("GET /"+mode+"/{n}", func(w http.ResponseWriter, r *http.Request) {
			n, ok := channelOf(r)
			if !ok {
				http.NotFound(w, r)
				return
			}
			if c, err := r.Cookie("pass"); mode == "cookied" && (err != nil || c.Value != strconv.Itoa(n)) {
				http.Error(w, "no cookie", http.StatusForbidden)
				return
			}
			f.play(w, r, n, mode)
		})
	}
	mux.HandleFunc("GET /cookie/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, ok := channelOf(r)
		if !ok {
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "pass", Value: strconv.Itoa(n), Path: "/cookied/"})
		http.Redirect(w, r, "/cookied/"+r.PathValue("n"), http.StatusFound)
	})
	mux.HandleFunc("GET /empty/{n}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /token/{n}/{file...}", f.token)
}

// Damage does to the packets of one frame what route mode does to every
// Every-th frame; the result is what one write sends.
func Damage(mode string, frame []byte) []byte {
	mid := len(frame) / ts.PacketSize / 2 * ts.PacketSize
	switch mode {
	case "torn":
		out := append([]byte(nil), frame[:mid+88]...)
		return append(out, frame[mid+ts.PacketSize:]...)
	case "flip":
		out := append([]byte(nil), frame...)
		out[mid] = 0
		return out
	case "lose": // a packet is missing, whole (what a lost datagram does)
		out := append([]byte(nil), frame[:mid]...)
		return append(out, frame[mid+ts.PacketSize:]...)
	}
	return frame
}

// Widen writes packets the way route mode sends all of them (wide192,
// wide204; any other: as they are).
func Widen(mode string, pkts []byte) []byte {
	lead, trail := 0, 0
	switch mode {
	case "wide192":
		lead = 4
	case "wide204":
		trail = 16
	default:
		return pkts
	}
	out := make([]byte, 0, len(pkts)/ts.PacketSize*(ts.PacketSize+lead+trail))
	for i := 0; i+ts.PacketSize <= len(pkts); i += ts.PacketSize {
		out = append(out, make([]byte, lead)...)
		out = append(out, pkts[i:i+ts.PacketSize]...)
		out = append(out, make([]byte, trail)...)
	}
	return out
}

func (f *Faults) play(w http.ResponseWriter, r *http.Request, n int, mode string) {
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	g := f.gen(n)
	start := time.Now()
	for i := 1; ; i++ {
		frame := g.Next()
		if i%f.every() == 0 {
			frame = Damage(mode, frame)
		}
		if _, err := w.Write(Widen(mode, frame)); err != nil {
			return
		}
		_ = rc.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Until(start.Add(time.Duration(i) * f.pace()))):
		}
	}
}

// liveHLS is one channel of the token routes: a live window of segments
// made as the time passes.
type liveHLS struct {
	mu    sync.Mutex
	start time.Time
	video *Gen
	audio *Gen
	first int // the media sequence number of segs[0]
	segs  [][2][]byte
}

const (
	liveWindow = 5 // segments in a playlist
	liveKeep   = 8 // segments kept for those who ask late
)

// upTo makes the segments up to the live edge and returns the window.
func (l *liveHLS) upTo(frames int, per time.Duration) (first, n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	edge := liveWindow + int(time.Since(l.start)/(time.Duration(frames)*per))
	for l.first+len(l.segs) < edge {
		l.segs = append(l.segs, [2][]byte{l.video.Frames(frames), l.audio.Frames(frames)})
		if len(l.segs) > liveKeep {
			l.segs, l.first = l.segs[1:], l.first+1
		}
	}
	return edge - liveWindow, liveWindow
}

func (l *liveHLS) seg(i, track int) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < l.first || i >= l.first+len(l.segs) {
		return nil
	}
	return l.segs[i-l.first][track]
}

func (f *Faults) ttl() time.Duration {
	if f.TokenTTL > 0 {
		return f.TokenTTL
	}
	return 20 * time.Second
}

func (f *Faults) issue() string {
	return fmt.Sprintf("%d.%d", f.epoch.Load(), time.Now().UnixMilli())
}

func (f *Faults) good(tok string) bool {
	e, at, ok := strings.Cut(tok, ".")
	epoch, err1 := strconv.ParseInt(e, 10, 64)
	ms, err2 := strconv.ParseInt(at, 10, 64)
	return ok && err1 == nil && err2 == nil && epoch == f.epoch.Load() && time.Since(time.UnixMilli(ms)) < f.ttl()
}

func (f *Faults) token(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 0 {
		http.NotFound(w, r)
		return
	}
	frames := f.Frames
	if frames <= 0 {
		frames = 50
	}
	split := r.URL.Query().Get("audio") == "1"
	key := r.PathValue("n")
	f.mu.Lock()
	if f.live == nil {
		f.live = map[string]*liveHLS{}
	}
	l := f.live[key]
	if l == nil {
		a := f.gen(n)
		a.NoVideo = true
		l = &liveHLS{start: time.Now(), video: f.gen(n), audio: a}
		f.live[key] = l
	}
	f.mu.Unlock()
	file, tok := r.PathValue("file"), r.URL.Query().Get("tok")
	playlist := func(track string, tok string) {
		first, count := l.upTo(frames, f.pace())
		dur := (time.Duration(frames) * f.pace()).Seconds()
		var sb strings.Builder
		fmt.Fprintf(&sb, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:%d\n", int(dur+0.999), first)
		for i := first; i < first+count; i++ {
			fmt.Fprintf(&sb, "#EXTINF:%.3f,\n%s/%d.ts?tok=%s\n", dur, track, i, tok)
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = w.Write([]byte(sb.String()))
	}
	switch {
	case file == "master.m3u8":
		tok := f.issue()
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		if split {
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"main\",DEFAULT=YES,URI=\"audio.m3u8?tok=%s\"\n#EXT-X-STREAM-INF:BANDWIDTH=4000000,AUDIO=\"a\"\nvideo.m3u8?tok=%s\n", tok, tok)
		} else {
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=4000000\nvideo.m3u8?tok=%s\n", tok)
		}
	case file == "index.m3u8":
		playlist("v", f.issue())
	case !f.good(tok):
		http.Error(w, "the token ran out", http.StatusForbidden)
	case file == "video.m3u8":
		playlist("v", tok)
	case file == "audio.m3u8":
		playlist("a", tok)
	case strings.HasPrefix(file, "v/"), strings.HasPrefix(file, "a/"):
		i, err := strconv.Atoi(strings.TrimSuffix(file[2:], ".ts"))
		track := 0
		if file[0] == 'a' {
			track = 1
		}
		data := l.seg(i, track)
		if err != nil || data == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}
