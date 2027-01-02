package xtream

import (
	"net/http"
	"path"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Live delivery: an app asking for .ts gets one MPEG-TS stream (or HLS, as
// set in Settings › Streaming or on the channel), .m3u8 gets HLS. The stream
// comes from one of the channel's stream servers (engine2.go).

// streamExt is the format a request asks for: "ts", "m3u8" or "" (none).
func streamExt(r *http.Request) string {
	last := path.Base(r.URL.Path)
	switch {
	case last == "ts" || strings.HasSuffix(last, ".ts"):
		return "ts"
	case last == "m3u8" || strings.HasSuffix(last, ".m3u8"):
		return "m3u8"
	}
	return ""
}

// scriptPlayer tells whether a live request comes from a player in the page
// (hls.js in the HTML portal's video element), not from the box's own
// player: the portal says so (player=html), or the browser marks the
// request as fetched by a script (Sec-Fetch-Dest: empty). An emulator whose
// gSTB cannot play (WinStbEmu) names itself a MAG in the user agent but plays
// in the page, and hls.js cannot play plain MPEG-TS. A box's ffmpeg sends no
// Sec-Fetch headers.
func scriptPlayer(r *http.Request) bool {
	return r.URL.Query().Get("player") == "html" || r.Header.Get("Sec-Fetch-Dest") == "empty"
}

// playlistExt is the extension of playlist links: get.php's output parameter
// (XC: ts by default, m3u8 / hls on request).
func playlistExt(r *http.Request) string {
	switch strings.ToLower(r.URL.Query().Get("output")) {
	case "m3u8", "hls":
		return "m3u8"
	}
	return "ts"
}

// directLiveLink is the final MPEG-TS address of a live channel for the
// line – the stream server's, with a viewer token – so a client that cannot
// follow redirects (portal apps that hand the address to the TV's player)
// plays straight from the stream server. "" when the channel is not the
// line's or no server can take it (the panel's address then answers).
func (h *Handler) directLiveLink(r *http.Request, u *store.User, id int64) string {
	s, err := h.st.StreamForUser(r.Context(), u.ID, id)
	if err != nil || s.StreamType != "live" || h.engine2 == nil {
		return ""
	}
	return h.engine2Link(r, u, s) // the stream server's address with a viewer token
}

// ---- a line's output formats (store/linedelivery.go) ------------------------

// webPlayer: the request says it comes from the panel's web player. Anybody
// can say so: it is not a protection, and opens nothing but HLS.
func webPlayer(r *http.Request) bool { return r.URL.Query().Get("player") == "web" }

// formatRule: line u is limited to some output formats. A MAG line plays on
// its box whatever the list says, and a restream line has no such rule.
func formatRule(u *store.User) bool { return u.Kind == "line" && len(u.OutFormats) > 0 }

// lineFormat is the format a live or catch-up request of line u is answered
// in. hls: what the request would get without the line's rule; named: the
// request itself names that format (an extension, a parameter). A request
// that names no format gets the one the line may have, so a viewer has a
// picture wherever that is possible; one that names a format the line may
// not have is refused (auth.ErrFormat), and so is the web player on a line
// that may not use it. With the web player allowed it gets HLS, which is
// what it plays; for anything else its word counts for nothing.
func lineFormat(r *http.Request, u *store.User, hls, named bool) (bool, error) {
	if !formatRule(u) {
		return hls, nil
	}
	if webPlayer(r) && hls {
		if store.Plays(u.OutFormats, store.FormatPlayer) {
			return hls, nil
		}
		return hls, auth.ErrFormat
	}
	want, other := store.FormatTS, store.FormatHLS
	if hls {
		want, other = other, want
	}
	switch {
	case store.Plays(u.OutFormats, want):
		return hls, nil
	case !named && store.Plays(u.OutFormats, other):
		return !hls, nil
	}
	return hls, auth.ErrFormat
}

// formatRefused answers a request for a format line u may not have, and
// remembers the refusal (Monitor › Refusals).
func (h *Handler) formatRefused(w http.ResponseWriter, r *http.Request, u *store.User) {
	h.auth.Refused(r.Context(), u, auth.ErrFormat, httpx.ClientIP(r))
	httpx.Text(w, r, h.b, http.StatusForbidden, auth.MessageKey(auth.ErrFormat))
}

// listExt is playlistExt for line u: the extension asked for when the line
// may have it, else the other one; "" when it may have neither (it plays in
// the web player only).
func listExt(r *http.Request, u *store.User) string {
	ext := playlistExt(r)
	if !formatRule(u) {
		return ext
	}
	of := map[string]string{"ts": store.FormatTS, "m3u8": store.FormatHLS}
	for _, e := range []string{ext, "ts", "m3u8"} {
		if store.Plays(u.OutFormats, of[e]) {
			return e
		}
	}
	return ""
}

// appExt is the format of a live link an app asked for as ext ("": none
// named) on line u: the one asked for when the line may have it, else the
// other one, so that the app has a picture (the link says which it is by
// its ending); "" when the line may have neither.
func appExt(u *store.User, ext string) string {
	if !formatRule(u) {
		if ext != "m3u8" {
			ext = "ts"
		}
		return ext
	}
	of := map[string]string{"ts": store.FormatTS, "m3u8": store.FormatHLS}
	for _, e := range []string{ext, "ts", "m3u8"} {
		if of[e] != "" && store.Plays(u.OutFormats, of[e]) {
			return e
		}
	}
	return ""
}

// outputFormats is what player_api.php tells an app of line u.
func outputFormats(u *store.User) []string {
	out := []string{}
	for _, e := range [][2]string{{"m3u8", store.FormatHLS}, {"ts", store.FormatTS}} {
		if !formatRule(u) || store.Plays(u.OutFormats, e[1]) {
			out = append(out, e[0])
		}
	}
	return out
}
