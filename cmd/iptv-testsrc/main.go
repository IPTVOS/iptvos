// Command iptv-testsrc serves synthetic MPEG-TS test channels for the
// stream agent's local development and load tests. The streams are a test
// pattern (fake H.264 access units and audio frames with real timestamps);
// no real channel is involved.
//
//	iptv-testsrc -listen 127.0.0.1:9100 -channels 50
//	iptv-testsrc -listen :9100 -tls-listen :9443 -tls-dir /out/tls -tls-hosts testsrc,127.0.0.1
//
// Routes: /ch/<n>.ts plays channel n at real time; /dead/<n>.ts answers 404;
// /flaky/<n>.ts answers 503; /stall/<n>.ts sends two seconds and then goes
// silent; /short/<n>.ts sends ten seconds and ends.
//
// Chaos routes for load tests (tools/bench), each fault about every
// -chaos-every (the first one at a random point between half and one and a
// half of it, so channels do not fail together):
// /silent/<n>.ts goes silent and keeps the connection open (a stalled
// source: the reader has to notice by its stall timer); /restart/<n>.ts ends
// the connection (an encoder restart: the next connection starts the clock
// again); /jump/<n>.ts moves its clock one hour ahead inside the connection.
//
// Damaged and protected sources (tstest.Faults), for the readers' handling of
// them: /torn/<n>.ts cuts a packet short in the middle of a write and
// /flip/<n>.ts sends one without its sync byte, /lose/<n>.ts leaves one out,
// each about every two seconds;
// /wide192/<n>.ts and /wide204/<n>.ts send 192- and 204-byte packets;
// /cookie/<n>.ts sets a cookie and redirects to /cookied/<n>.ts, which
// answers 403 without it; /empty/<n>.ts answers 200 without a byte. As HLS,
// with addresses that run out after -token-ttl (403 from then on):
// /token/<n>/master.m3u8 (the master playlist issues the token of the media
// playlist and its segments; with ?audio=1 the sound is a rendition of its
// own) and /token/<n>/index.m3u8 (a media playlist without a master, every
// answer of which issues a new token for its segments). These routes write
// no events.
//
// Live MPEG-DASH (tstest.DASH; fMP4 of the same kind, picture and sound in
// segments of their own, two qualities): /dash/number/<n>/manifest.mpd
// (segments counted by the clock), /dash/time/<n>/manifest.mpd (a timeline),
// /dash/periods/<n>/manifest.mpd (a new period every five segments),
// /dash/edge/<n>/manifest.mpd (404 at the live edge),
// /dash/token/<n>/manifest.mpd (a redirect to addresses that run out after
// -token-ttl), /dash/drm/<n>/manifest.mpd (names an encryption: refused) and
// /dash/static/<n>/manifest.mpd (an ended presentation). No events either.
//
// GET /events?since=<seq> lists what happened (connect, close, silent, end,
// jump) per channel with the wall clock, for the bench collector to match the
// agent's stall detection and recovery against.
//
// With -tls-listen the same routes are served over HTTPS with a self-signed
// certificate made at start for -tls-hosts; its certificate is written to
// <tls-dir>/cert.pem so an agent can trust it (workers.ca_file).
package main

import (
	"flag"
	"log"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9100", "address")
	channels := flag.Int("channels", 50, "number of channels")
	kbps := flag.Int("kbps", 4000, "approximate bit rate per channel")
	gop := flag.Int("gop", 25, "frames between keyframes (25 frames a second)")
	pieces := flag.Int("pieces", 1, "each frame is sent in this many pieces over its 40 ms (a source that arrives evenly, as over a long line)")
	every := flag.Duration("chaos-every", 45*time.Second, "mean time between faults on the chaos routes")
	tlsListen := flag.String("tls-listen", "", "also serve over HTTPS on this address")
	tlsDir := flag.String("tls-dir", "", "with -tls-listen: directory for the generated cert.pem")
	tlsHosts := flag.String("tls-hosts", "127.0.0.1,localhost", "with -tls-listen: names and addresses of the certificate")
	tokenTTL := flag.Duration("token-ttl", 20*time.Second, "how long an address of the /token routes is good")
	flag.Parse()
	if *gop < 4 {
		log.Fatal("-gop: at least 4 frames")
	}

	frame := *kbps * 1000 / 8 / 25 // bytes per frame at 25 fps
	s := &server{
		frame:    frame / 3, // (the second quality's pictures are three times the first one's)
		channels: *channels,
		pieces:   *pieces,
		every:    *every,
		events:   newEventLog(100_000),
		gen: func(n int) *tstest.Gen {
			return &tstest.Gen{Base: int64(n) * 1_000_000, GOP: *gop, KeySize: frame * 3, FrameSize: frame * (*gop - 3) / (*gop - 1)}
		},
	}
	mux := s.routes(*tokenTTL)
	if *tlsListen != "" {
		cfg, err := selfSigned(strings.Split(*tlsHosts, ","), *tlsDir)
		if err != nil {
			log.Fatal(err)
		}
		srv := &http.Server{Addr: *tlsListen, Handler: mux, TLSConfig: cfg}
		go func() { log.Fatal(srv.ListenAndServeTLS("", "")) }()
		log.Printf("test sources over HTTPS on %s", *tlsListen)
	}
	log.Printf("test sources on %s (%d channels, ~%d kbit/s)", *listen, *channels, *kbps)
	log.Fatal(http.ListenAndServe(*listen, mux))
}

// routes are the tool's routes.
func (s *server) routes(tokenTTL time.Duration) *http.ServeMux {
	mux := http.NewServeMux()
	for _, m := range []string{"ch", "short", "stall", "silent", "restart", "jump"} {
		mux.HandleFunc("GET /"+m+"/{n}", s.route(m))
	}
	mux.HandleFunc("GET /dead/{n}", http.NotFound)
	mux.HandleFunc("GET /flaky/{n}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	mux.HandleFunc("GET /events", s.events.serve)
	(&tstest.Faults{Gen: s.gen, TokenTTL: tokenTTL}).Register(mux)
	(&tstest.DASH{TokenTTL: tokenTTL, Frame: s.frame}).Register(mux)
	return mux
}

type server struct {
	frame    int // bytes of a picture of the DASH routes' first quality
	channels int
	pieces   int
	every    time.Duration
	events   *eventLog
	gen      func(n int) *tstest.Gen
}

const frameTime = 40 * time.Millisecond

func (s *server) route(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("n"), ".ts"))
		if err != nil || n < 0 || (mode == "ch" && n >= s.channels) { // the test routes take any number, as before
			http.NotFound(w, r)
			return
		}
		s.events.add(n, mode, "connect", r.RemoteAddr)
		why := s.play(w, r, n, mode)
		s.events.add(n, mode, why, r.RemoteAddr)
	}
}

// play streams channel n until the client goes away ("close") or the route's
// fault ends it ("end"); a silent connection waits for the client to leave.
func (s *server) play(w http.ResponseWriter, r *http.Request, n int, mode string) string {
	w.Header().Set("Content-Type", "video/mp2t")
	rc := http.NewResponseController(w)
	g := s.gen(n)
	frames := -1
	switch mode {
	case "short":
		frames = 250
	case "stall":
		frames = 50
	}
	nextFault := func() int { // frames until the next fault
		f := s.every.Seconds() * (0.5 + rand.Float64())
		return max(1, int(f*25))
	}
	fault := -1
	switch mode {
	case "silent", "restart", "jump":
		fault = nextFault()
	}
	start := time.Now()
	for i := 0; frames < 0 || i < frames; i++ {
		if i == fault {
			switch mode {
			case "silent":
				s.events.add(n, mode, "silent", r.RemoteAddr)
				<-r.Context().Done()
				return "close"
			case "restart":
				return "end"
			case "jump":
				g.Base += 3600 * 90_000 // one hour ahead
				s.events.add(n, mode, "jump", r.RemoteAddr)
				fault = i + nextFault()
			}
		}
		b := g.Next()
		pieces := max(s.pieces, 1)
		size := (len(b)/pieces/188 + 1) * 188
		for k := 0; len(b) > 0; k++ {
			n := min(size, len(b))
			if _, err := w.Write(b[:n]); err != nil {
				return "close"
			}
			_ = rc.Flush()
			if b = b[n:]; len(b) > 0 {
				time.Sleep(time.Until(start.Add(time.Duration(i)*frameTime + time.Duration(k+1)*frameTime/time.Duration(pieces))))
			}
		}
		wait := time.Until(start.Add(time.Duration(i+1) * frameTime))
		select {
		case <-r.Context().Done():
			return "close"
		case <-time.After(wait):
		}
	}
	if mode == "stall" {
		s.events.add(n, mode, "silent", r.RemoteAddr)
		<-r.Context().Done()
		return "close"
	}
	return "end"
}
