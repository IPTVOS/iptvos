package domains

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// The Cloudflare check of a domain (Settings › Domains › Check Cloudflare)
// asks the domain the way browsers, apps and boxes do and looks at what
// Cloudflare makes of it: the encryption mode, forced HTTPS, visitor checks
// in front of the player API, answers from its cache, changed pages.
//
// It asks with a probe: a request signed by this running panel, which the
// panel answers itself on any path – with what it saw of the request (HTTP or
// HTTPS, through Cloudflare or not) and the same no-store as every answer
// that holds a line's data. No handler runs, so a probe is no sign-in try and
// costs nobody's limits.

// Finding is one result of a Cloudflare check. The page words it by its key:
// what is wrong, what it does to customers and where to change it.
type Finding struct {
	Key   string            `json:"key"`
	Level string            `json:"level"` // bad | warn | info | ok
	Args  map[string]string `json:"args,omitempty"`
	Fix   *Fix              `json:"fix,omitempty"` // the change the panel can make with the API token
}

// Fix is one change of a zone's setting, shown before it is made.
type Fix struct {
	ID      string `json:"id"`      // what the panel is asked to do (dns.Fixes)
	Zone    string `json:"zone"`    // the zone's name
	Setting string `json:"setting"` // Cloudflare's name of the setting
	From    string `json:"from"`
	To      string `json:"to"`
}

// Finding levels.
const (
	LevelBad  = "bad"  // customers are hit now
	LevelWarn = "warn" // some are, or will be
	LevelInfo = "info"
	LevelOK   = "ok"
)

const (
	probeHeader = "X-Iptvos-Probe"
	seenHeader  = "X-Iptvos-Seen"
	probePlain  = "plain"
	probePage   = "page"
	// probeAgent is how the check names itself: not a browser, like the apps
	// and boxes whose requests a bot protection stops.
	probeAgent = "IPTVOS-Check/1 (player app)"
)

// probePageBody is the page a page probe gets: a script and an e-mail
// address, which Cloudflare's page features rewrite when they are on.
const probePageBody = `<!doctype html><html><head><meta charset="utf-8"><title>check</title><script src="/static/check.js"></script></head><body><a href="mailto:check@example.com">check@example.com</a></body></html>`

// appPaths are asked like an app or box would: the player API, the
// playlist, the guide, the portal, a stream link and the apps' API.
var appPaths = []string{"/player_api.php", "/get.php", "/xmltv.php", "/c/portal.php", "/play/check", "/api/line/guide"}

// cachePaths are asked twice: what holds a line's data or sends it on. The
// film's name ends like a file Cloudflare caches without being told to.
var cachePaths = []string{"/player_api.php", "/get.php", "/xmltv.php", "/play/check", "/movie/check/check/1.mp4"}

func (s *Service) probeSig(kind, nonce string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("probe:" + kind + ":" + nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// probe answers a probe of this panel (true), on any path.
func (s *Service) probe(w http.ResponseWriter, r *http.Request) bool {
	v := r.Header.Get(probeHeader)
	if v == "" {
		return false
	}
	p := strings.Split(v, ".")
	if len(p) != 3 || !askRe.MatchString(p[1]) || !hmac.Equal([]byte(p[2]), []byte(s.probeSig(p[0], p[1]))) {
		return false
	}
	edge := "0"
	if clientip.ViaEdge(r) {
		edge = "1"
	}
	h := w.Header()
	h.Set(answerHeader, s.answer(p[1]))
	named := "0"
	if clientip.EdgeNames(r) {
		named = "1"
	}
	h.Set(seenHeader, "proto="+clientip.Scheme(r)+"; edge="+edge+"; named="+named)
	h.Set("Cache-Control", "no-store")
	if p[0] == probePage {
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, probePageBody)
		return true
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, p[1])
	return true
}

// probed is what came back for a probe.
type probed struct {
	err      error
	status   int
	ours     bool        // this panel answered this very probe
	header   http.Header // of the answer
	body     string
	location string
}

func (p probed) seen(what string) string {
	for _, f := range strings.Split(p.header.Get(seenHeader), ";") {
		if k, v, ok := strings.Cut(strings.TrimSpace(f), "="); ok && k == what {
			return v
		}
	}
	return ""
}

// stopped: Cloudflare asked for a visitor check or refused, instead of
// passing the request on.
func (p probed) stopped() bool {
	if p.err != nil || p.ours {
		return false
	}
	return p.header.Get("Cf-Mitigated") != "" || (p.status == http.StatusForbidden || p.status == http.StatusTooManyRequests || p.status == http.StatusServiceUnavailable) && p.fromCloudflare()
}

func (p probed) fromCloudflare() bool {
	return strings.EqualFold(p.header.Get("Server"), "cloudflare") || p.header.Get("Cf-Ray") != ""
}

// ask sends one probe. signed false: a plain request (what the panel's own
// routes or the proxy in front of it answer).
func (s *Service) ask(ctx context.Context, url, kind string, signed bool) probed {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	nonce := hex.EncodeToString(b)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return probed{err: err}
	}
	req.Header.Set("User-Agent", probeAgent)
	if signed {
		req.Header.Set(probeHeader, kind+"."+nonce+"."+s.probeSig(kind, nonce))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return probed{err: err}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return probed{status: resp.StatusCode, header: resp.Header, body: string(body), location: resp.Header.Get("Location"),
		ours: signed && hmac.Equal([]byte(resp.Header.Get(answerHeader)), []byte(s.answer(nonce)))}
}

// hostTime is the longest the check of one name takes; allTime the longest
// the check of all names takes, with allAtOnce of them asked at a time. The
// page waits for the answer: it has to come well within the time a proxy in
// front of the panel allows a request.
const (
	hostTime  = 35 * time.Second
	allTime   = 50 * time.Second
	allAtOnce = 8
)

// CheckCloudflareAll checks hosts side by side and gives their findings in
// the same order. A name whose turn did not come within allTime has one
// finding, not_checked.
func (s *Service) CheckCloudflareAll(ctx context.Context, hosts []string) [][]Finding {
	ctx, cancel := context.WithTimeout(ctx, allTime)
	defer cancel()
	out := make([][]Finding, len(hosts))
	slots := make(chan struct{}, allAtOnce)
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
				out[i] = s.CheckCloudflare(ctx, h)
			case <-ctx.Done():
				out[i] = []Finding{{Key: "not_checked", Level: LevelInfo}}
			}
		}()
	}
	wg.Wait()
	return out
}

// CheckCloudflare asks host through Cloudflare and tells what it found. A
// name that does not run through Cloudflare has one finding, not_proxied.
func (s *Service) CheckCloudflare(ctx context.Context, host string) []Finding {
	ctx, cancel := context.WithTimeout(ctx, hostTime)
	defer cancel()
	ips, err := s.resolver.LookupHost(ctx, host)
	if err != nil || len(ips) == 0 || s.proxied == nil || slices.ContainsFunc(ips, func(ip string) bool { return !s.proxied(ip) }) {
		return []Finding{{Key: "not_proxied", Level: LevelInfo}}
	}
	finding := func(level, key string, args ...string) Finding {
		f := Finding{Key: key, Level: level}
		for i := 0; i+1 < len(args); i += 2 {
			if f.Args == nil {
				f.Args = map[string]string{}
			}
			f.Args[args[i]] = args[i+1]
		}
		return f
	}
	var out []Finding
	add := func(level, key string, args ...string) { out = append(out, finding(level, key, args...)) }

	// 1 · HTTPS: the encryption mode between Cloudflare and this server
	p := s.ask(ctx, "https://"+host+"/healthz", probePlain, true)
	var cert *tls.CertificateVerificationError
	switch {
	case p.err != nil && ctx.Err() != nil:
		add(LevelInfo, "not_checked")
		return out
	case p.err != nil && (errors.As(p.err, &cert) || strings.Contains(p.err.Error(), "certificate") || strings.Contains(p.err.Error(), "tls")):
		add(LevelBad, "edge_cert")
		return out
	case p.err != nil:
		add(LevelInfo, "no_answer", "error", p.err.Error())
		return out
	case !p.ours && (p.status == 525 || p.status == 526):
		add(LevelBad, "ssl_origin", "code", strconv.Itoa(p.status))
		return out
	case !p.ours && p.status >= 520 && p.status <= 530:
		add(LevelBad, "unreachable", "code", strconv.Itoa(p.status))
		return out
	case !p.ours && p.stopped():
		add(LevelBad, "challenge", "paths", "/ (HTTPS)")
		return out // nothing gets through: the rest cannot be asked
	case !p.ours:
		add(LevelInfo, "no_answer", "error", "HTTP "+strconv.Itoa(p.status))
		return out
	case p.seen("proto") == "http":
		add(LevelBad, "ssl_flexible")
	default:
		add(LevelOK, "ssl_ok")
	}
	switch {
	case p.seen("edge") == "0": // through Cloudflare, from a network the panel's list does not have
		add(LevelWarn, "networks_old")
	case p.seen("named") == "0": // Cloudflare did not say who asked (its header is taken out at the zone)
		add(LevelBad, "no_visitor_ip")
	}

	// the rest side by side, each part's findings in its place
	parts := make([][]Finding, 4)
	var wg sync.WaitGroup
	part := func(i int, f func(add func(level, key string, args ...string))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f(func(level, key string, args ...string) { parts[i] = append(parts[i], finding(level, key, args...)) })
		}()
	}

	part(0, func(add func(level, key string, args ...string)) {
		// 2 · plain HTTP stays HTTP: old boxes and many apps cannot follow to HTTPS
		forced := false
		switch p := s.ask(ctx, "http://"+host+"/healthz", probePlain, true); {
		case p.err != nil:
			add(LevelWarn, "http_closed")
		case !p.ours && p.status >= 300 && p.status < 400 && strings.HasPrefix(p.location, "https://"):
			forced = true
			add(LevelWarn, "https_forced")
		case !p.ours && p.stopped():
			add(LevelBad, "challenge", "paths", "/ (HTTP)")
		case p.ours:
			add(LevelOK, "http_ok")
		}
		// 3 · the path a certificate authority asks when this server's certificate
		// is issued or renewed. The proxy in front of the panel answers it, so only
		// what Cloudflare does with it is looked at.
		switch p := s.ask(ctx, "http://"+host+"/.well-known/acme-challenge/iptvos-check", probePlain, false); {
		case p.err != nil:
		case p.status >= 300 && p.status < 400 && !forced:
			add(LevelWarn, "acme_blocked", "how", "redirect")
		case p.stopped():
			add(LevelWarn, "acme_blocked", "how", "challenge")
		}
	})

	// 4 · apps and boxes: no visitor check in front of what they ask
	part(1, func(add func(level, key string, args ...string)) {
		stops := make([]bool, len(appPaths))
		var wg sync.WaitGroup
		for i, path := range appPaths {
			wg.Add(1)
			go func() {
				defer wg.Done()
				stops[i] = s.ask(ctx, "https://"+host+path, probePlain, true).stopped()
			}()
		}
		wg.Wait()
		var stopped []string
		for i, path := range appPaths {
			if stops[i] {
				stopped = append(stopped, path)
			}
		}
		if len(stopped) > 0 {
			add(LevelBad, "challenge", "paths", strings.Join(stopped, ", "))
		} else {
			add(LevelOK, "apps_ok")
		}
	})

	// 5 · nothing with a line's data comes from Cloudflare's cache: asked
	// twice, the second answer must be this panel's to the second question –
	// also when only the password in the address differs
	part(2, func(add func(level, key string, args ...string)) {
		type hit struct{ status, age string }
		hits := make([]*hit, len(cachePaths))
		var wg sync.WaitGroup
		for i, path := range cachePaths {
			wg.Add(1)
			go func() {
				defer wg.Done()
				u := "https://" + host + path + "?username=iptvos-check&password="
				if first := s.ask(ctx, u+"a", probePlain, true); !first.ours {
					return // stopped or broken: said above
				}
				for _, again := range []string{"a", "b"} {
					p := s.ask(ctx, u+again, probePlain, true)
					if p.err != nil || p.ours && !strings.EqualFold(p.header.Get("Cf-Cache-Status"), "HIT") {
						continue
					}
					if p.header.Get(answerHeader) == "" {
						continue // not an answer of this panel at all
					}
					hits[i] = &hit{p.header.Get("Cf-Cache-Status"), p.header.Get("Age")}
					return
				}
			}()
		}
		wg.Wait()
		var cached []string
		status, age := "", ""
		for i, path := range cachePaths {
			if hits[i] != nil {
				cached = append(cached, path)
				status, age = hits[i].status, hits[i].age
			}
		}
		if len(cached) > 0 {
			add(LevelBad, "cached", "paths", strings.Join(cached, ", "), "status", orDash(status), "age", orDash(age))
		} else {
			add(LevelOK, "cache_ok")
		}
	})

	// 6 · the pages arrive as the panel sent them
	part(3, func(add func(level, key string, args ...string)) {
		if p := s.ask(ctx, "https://"+host+"/account", probePage, true); p.ours && p.body != probePageBody {
			what := "other"
			switch {
			case strings.Contains(p.body, "rocket-loader"):
				what = "rocket_loader"
			case strings.Contains(p.body, "email-protection") || strings.Contains(p.body, "__cf_email__"):
				what = "email_obfuscation"
			}
			add(LevelWarn, "html_changed", "what", what)
		} else if p.ours {
			add(LevelOK, "pages_ok")
		}
	})
	wg.Wait()
	for _, f := range parts {
		out = append(out, f...)
	}
	return out
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}
