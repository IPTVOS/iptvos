package agent

import (
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
)

// The start buffer (channel.Options.StartBuffer): a new MPEG-TS viewer of a
// running channel begins some seconds behind live and gets them in one
// piece, so a player that wants two or three seconds of media before it
// plays shows the picture at once and keeps that reserve. The channel's
// buffer holds those seconds (buffer.Prebuffer); a new HLS output begins
// there too, so its first segments exist at once.
//
// It is for players only. Relays between servers, recorders, a line's
// visible fingerprint, Minute Delay and a viewer an upgrade hands over read
// the channel in other ways and begin as before. A line that passes the
// channel on says so itself: Main adds edge=1 to its address.

// plainStarts are the players that get no start buffer on Automatic,
// by a word of their User-Agent in lower case. They play from the first
// keyframe or hold one second at most, which every viewer has in hand at
// once as before (buffer.NewEarlyReader); seconds more would only put them
// behind live. These are the players' documented defaults. A player that is
// not here gets the buffer, and a fixed number of seconds is for everybody.
var plainStarts = []string{
	"vlc",  // VLC and LibVLC with their own User-Agent: 1 s of network caching
	"lavf", // FFmpeg's reader (ffplay, tools that copy or probe a stream): no buffer of its own
	"mpv",  // mpv: plays as soon as it has a picture
}

func plainStart(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	for _, w := range plainStarts {
		if strings.Contains(ua, w) {
			return true
		}
	}
	return false
}

// edgeParam marks a viewer that begins at the newest keyframe whatever the
// channel's start buffer is (Main: a restreamer's line).
const edgeParam = "edge"

// edgeQuery carries the mark over the redirect to the LB session.
func edgeQuery(r *http.Request) string {
	if r.URL.Query().Get(edgeParam) == "" {
		return ""
	}
	return "&" + edgeParam + "=1"
}

// startBehind is how much of channel id a new MPEG-TS viewer gets at once.
func (a *Agent) startBehind(id string, r *http.Request) time.Duration {
	cfg := a.tab().configs[id]
	if cfg.StartBuffer == 0 || r.URL.Query().Get(edgeParam) != "" {
		return 0
	}
	if cfg.StartBuffer == channel.StartAuto && plainStart(r.UserAgent()) {
		return 0
	}
	return cfg.StartBehind()
}
