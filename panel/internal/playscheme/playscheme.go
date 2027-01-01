// Package playscheme decides whether a viewer is sent to a stream server's
// HTTPS or HTTP address (#192, owner 19 Dec 2026: "HTTPS everywhere by
// itself, never forced").
//
// Every stream server serves its viewer routes over HTTPS (with a
// certificate for its play address: the play domain's, or the Let's
// Encrypt certificate for its IP address, #182) and over plain HTTP on port
// 80. Which one a viewer gets depends on its player: HTTPS where it is
// known to work (a browser, the panel's web player, our apps, a client
// that reached the panel over HTTPS), HTTP for MAG and other old set-top
// boxes and for players nothing is known about. A line can force one
// (Lines › Playback address). HTTPS is only handed out where the server
// serves it for that address now; otherwise the viewer gets HTTP, which
// always works. An "HTTPS only" switch that turns HTTP play addresses off
// is on the roadmap, not here.
package playscheme

import (
	"context"
	"net/http"
	"regexp"
	"strings"
)

// A line's playback address setting (users.play_scheme).
const (
	Auto  = "auto"  // by the player (Choose)
	HTTPS = "https" // HTTPS whenever the server has a certificate for the address
	HTTP  = "http"  // always plain HTTP
)

// Values are the settings a line may have.
var Values = []string{Auto, HTTPS, HTTP}

// Valid tells whether v is a line setting.
func Valid(v string) bool { return v == Auto || v == HTTPS || v == HTTP }

// Client is what the panel knows of a player's TLS.
type Client int

const (
	Unknown Client = iota // a player that said nothing helpful: HTTP
	TLS                   // a browser, the web player, our apps, or it came over HTTPS: HTTPS
	Legacy                // a MAG or another old set-top box: HTTP
)

// Choose is the scheme a viewer gets: line is the line's setting ("" counts
// as auto), httpsOK whether the server serves HTTPS for the address now.
func Choose(line string, client Client, httpsOK bool) string {
	if !httpsOK {
		return "http" // plain HTTP always works
	}
	switch line {
	case HTTP:
		return "http"
	case HTTPS:
		return "https"
	}
	if client == TLS {
		return "https"
	}
	return "http"
}

type key struct{}

// Pref is a request's line setting and player.
type Pref struct {
	Line   string
	Client Client
}

// With tells the stream engine (PlayURL, VODPlayURL) the line's setting
// and the player. Without it the play address stays as the server has it.
func With(ctx context.Context, line string, client Client) context.Context {
	return context.WithValue(ctx, key{}, Pref{Line: line, Client: client})
}

// From is the preference With set.
func From(ctx context.Context) (Pref, bool) {
	p, ok := ctx.Value(key{}).(Pref)
	return p, ok
}

// legacyUA names an Infomir box or its software by token: a model
// ("MAG250", "MAG 424"), its portal app (stbapp) or the maker; not any
// "mag" inside a word (Magenta, ImageMagick).
var legacyUA = regexp.MustCompile(`(?i)\bmag ?\d{3,4}[a-z]*\b|\bstbapp\b|\binfomir`)

// Classify tells what is known of the player of request r (a play request
// or a playlist/portal request whose links it will open). secure: the
// request came over HTTPS (httpx.Scheme); box: a portal session (a MAG or
// a protocol app such as Smart STB or StbEmu).
//
// Old set-top boxes first: a MAG's own player, or a portal session's
// (box or app, its stream links), is not trusted with TLS even when its
// portal page came over HTTPS; a line set to HTTPS still gets it (Choose).
// Then anything that reached the panel over HTTPS, a browser (it sends
// Sec-Fetch headers; a page on HTTPS cannot play HTTP anyway) and our own
// apps (their user agent names IPTVOS). The rest is unknown.
func Classify(r *http.Request, secure, box bool) Client {
	ua := strings.ToLower(r.UserAgent())
	script := r.URL.Query().Get("player") == "html" || r.Header.Get("Sec-Fetch-Dest") == "empty"
	if !script && (box || legacyUA.MatchString(ua)) {
		return Legacy
	}
	if secure || script || r.Header.Get("Sec-Fetch-Mode") != "" || strings.Contains(ua, "iptvos") || strings.Contains(ua, "iptv-os") {
		return TLS
	}
	return Unknown
}

type probeKey struct{}

// Probe marks a request that only asks about an address (HEAD): nothing of
// the viewer's ends for it.
func Probe(ctx context.Context) context.Context { return context.WithValue(ctx, probeKey{}, true) }

// IsProbe tells whether ctx is of such a request.
func IsProbe(ctx context.Context) bool { v, _ := ctx.Value(probeKey{}).(bool); return v }

type agentKey struct{}

// WithAgent notes the User-Agent of the player that asks: it tells two
// devices behind one address apart.
func WithAgent(ctx context.Context, agent string) context.Context {
	return context.WithValue(ctx, agentKey{}, agent)
}

// Agent is what WithAgent noted.
func Agent(ctx context.Context) string { v, _ := ctx.Value(agentKey{}).(string); return v }

type noWaitKey struct{}

// NoWait marks a request with another way to play behind it: a line that is
// full is refused at once.
func NoWait(ctx context.Context) context.Context { return context.WithValue(ctx, noWaitKey{}, true) }

// WaitsNot tells whether ctx is of such a request.
func WaitsNot(ctx context.Context) bool { v, _ := ctx.Value(noWaitKey{}).(bool); return v }
