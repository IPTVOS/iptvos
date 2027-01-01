package tstest

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// HLSSegment is one segment of an HLS test server.
type HLSSegment struct {
	Data []byte
	Dur  float64 // seconds
	Disc bool    // EXT-X-DISCONTINUITY before it
	Init []byte  // its EXT-X-MAP section (fMP4), nil: none
}

// HLS serves a live HLS window over Segs: it starts with Initial segments
// visible and adds one per segment duration (until FreezeAt, or the end).
// Paths: /live/index.m3u8 (also /live/noext, served as a playlist without
// the extension), /redirect.m3u8 (302 to the playlist), /live/key.bin,
// /live/seg/<n>.ts, /live/init/<n>.mp4 (the EXT-X-MAP of segment n and the
// ones after it with the same bytes). Segment n has media sequence n.
type HLS struct {
	Segs    []HLSSegment
	Window  int
	Initial int
	Target  int // EXT-X-TARGETDURATION
	Start   time.Time
	Key     []byte // AES-128 with the sequence number as IV
	// Encrypted: Segs are encrypted already (FFmpeg did it); otherwise the
	// server encrypts them with Key.
	Encrypted bool
	Ended     bool // an ended (VOD) playlist with every segment
	Cookie    bool // the playlist sets a cookie that the segments require

	FreezeAt atomic.Int64 // > 0: never more than this many segments
	Missing  sync.Map     // segment index → served as 404
	KeyGone  atomic.Bool  // the key is a 404

	hits    sync.Map // path → *atomic.Int64
	headers atomic.Value
}

// Hits is how many requests a path got.
func (h *HLS) Hits(path string) int64 {
	v, _ := h.hits.LoadOrStore(path, new(atomic.Int64))
	return v.(*atomic.Int64).Load()
}

// LastHeaders are the headers of the last request.
func (h *HLS) LastHeaders() http.Header {
	v, _ := h.headers.Load().(http.Header)
	return v
}

func (h *HLS) visible() (first, n int) {
	if h.Ended {
		return 0, len(h.Segs)
	}
	el := time.Since(h.Start).Seconds()
	n = min(h.Initial, len(h.Segs))
	acc := 0.0
	for i := n; i < len(h.Segs); i++ {
		acc += h.Segs[i].Dur
		if acc > el {
			break
		}
		n = i + 1
	}
	if f := int(h.FreezeAt.Load()); f > 0 && n > f {
		n = f
	}
	return max(0, n-h.Window), n
}

// Playlist is the media playlist as it is now.
func (h *HLS) Playlist() string {
	first, n := h.visible()
	var sb strings.Builder
	fmt.Fprintf(&sb, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:%d\n", h.Target, first)
	if h.Key != nil {
		sb.WriteString("#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\"\n")
	}
	init := -1
	for i := first; i < n; i++ {
		if h.Segs[i].Disc {
			sb.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		if in := h.initOf(i); in >= 0 && in != init {
			fmt.Fprintf(&sb, "#EXT-X-MAP:URI=\"init/%d.mp4\"\n", in)
			init = in
		}
		fmt.Fprintf(&sb, "#EXTINF:%.3f,\nseg/%d.ts\n", h.Segs[i].Dur, i)
	}
	if h.Ended {
		sb.WriteString("#EXT-X-ENDLIST\n")
	}
	return sb.String()
}

// initOf is the first segment of the run with segment i's EXT-X-MAP; -1:
// it has none.
func (h *HLS) initOf(i int) int {
	if h.Segs[i].Init == nil {
		return -1
	}
	for i > 0 && bytes.Equal(h.Segs[i-1].Init, h.Segs[i].Init) {
		i--
	}
	return i
}

func (h *HLS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v, _ := h.hits.LoadOrStore(r.URL.Path, new(atomic.Int64))
	v.(*atomic.Int64).Add(1)
	h.headers.Store(r.Header.Clone())
	switch {
	case r.URL.Path == "/redirect.m3u8":
		http.Redirect(w, r, "/live/index.m3u8", http.StatusFound)
	case r.URL.Path == "/live/index.m3u8" || r.URL.Path == "/live/noext":
		if h.Cookie {
			http.SetCookie(w, &http.Cookie{Name: "sess", Value: "ok", Path: "/"})
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, h.Playlist())
	case r.URL.Path == "/live/key.bin":
		if h.KeyGone.Load() || h.Key == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(h.Key)
	case strings.HasPrefix(r.URL.Path, "/live/init/"):
		i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/live/init/"), ".mp4"))
		if err != nil || i < 0 || i >= len(h.Segs) || h.Segs[i].Init == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(h.Segs[i].Init) // in the clear, also with Key, as FFmpeg writes it
	case strings.HasPrefix(r.URL.Path, "/live/seg/"):
		i, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/live/seg/"), ".ts"))
		if err != nil || i < 0 || i >= len(h.Segs) {
			http.NotFound(w, r)
			return
		}
		if _, gone := h.Missing.Load(i); gone {
			http.NotFound(w, r)
			return
		}
		if c, err := r.Cookie("sess"); h.Cookie && (err != nil || c.Value != "ok") {
			http.Error(w, "no cookie", http.StatusForbidden)
			return
		}
		data := h.Segs[i].Data
		if h.Key != nil && !h.Encrypted {
			iv := make([]byte, 16)
			binary.BigEndian.PutUint64(iv[8:], uint64(i))
			data = EncryptCBC(h.Key, iv, data)
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

// EncryptCBC encrypts with AES-128-CBC and PKCS#7 padding, as HLS does.
func EncryptCBC(key, iv, plain []byte) []byte {
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	in := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	out := make([]byte, len(in))
	cipher.NewCBCEncrypter(b, iv).CryptBlocks(out, in)
	return out
}

// HLSSegments makes n segments of the synthetic pattern, frames frames each
// (a keyframe at the start of each when frames is a multiple of the GOP).
func HLSSegments(g *Gen, n, frames int) []HLSSegment {
	g.defaults()
	out := make([]HLSSegment, n)
	for i := range out {
		out[i] = HLSSegment{Data: g.Frames(frames), Dur: float64(frames) / float64(g.FPS)}
	}
	return out
}

// LoadHLS reads the segments of a media playlist FFmpeg wrote (its EXTINF
// lines, segment files and EXT-X-MAP, next to the playlist).
func LoadHLS(playlist string) ([]HLSSegment, error) {
	f, err := os.Open(playlist)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []HLSSegment
	dur, disc := -1.0, false
	var init []byte
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			d, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			if dur, err = strconv.ParseFloat(d, 64); err != nil {
				return nil, err
			}
		case line == "#EXT-X-DISCONTINUITY":
			disc = true
		case strings.HasPrefix(line, "#EXT-X-MAP:URI="):
			name := strings.Split(line, "\"")[1]
			if init, err = os.ReadFile(filepath.Join(filepath.Dir(playlist), name)); err != nil {
				return nil, err
			}
		case line == "" || strings.HasPrefix(line, "#"):
		case dur >= 0:
			b, err := os.ReadFile(filepath.Join(filepath.Dir(playlist), line))
			if err != nil {
				return nil, err
			}
			out = append(out, HLSSegment{Data: b, Dur: dur, Disc: disc, Init: init})
			dur, disc = -1, false
		}
	}
	return out, sc.Err()
}
