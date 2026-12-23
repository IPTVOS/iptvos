package xtream

import (
	"net/http"
	"path"
	"strings"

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
