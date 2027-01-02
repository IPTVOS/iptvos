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

// autoStarts are the players with a start buffer of their own on Automatic, by
// a word of their User-Agent in lower case. A player that is not here gets
// channel.AutoStartBuffer, and a fixed number of seconds is for everybody.
var autoStarts = []struct {
	word string
	d    time.Duration
}{
	// VLC and LibVLC with their own User-Agent hold one second (network
	// caching), which every viewer has in hand at once as before
	// (buffer.NewEarlyReader); more would only put them behind live.
	{"vlc", 0},
	// FFmpeg's reader, which many apps play with: it reads up to five seconds
	// of the stream to learn what is in it before it gives the first picture.
	// Measured with ffplay (docs/bench.md): 0.2 s with these five seconds, 2
	// to 4 s without.
	{"lavf", channel.LongStartBuffer},
	{"mpv", channel.LongStartBuffer}, // plays with FFmpeg's reader under its own name
}

// autoStart is the start buffer of a player on Automatic.
func autoStart(userAgent string) time.Duration {
	ua := strings.ToLower(userAgent)
	for _, p := range autoStarts {
		if strings.Contains(ua, p.word) {
			return p.d
		}
	}
	return channel.AutoStartBuffer
}

// edgeParam marks a viewer that begins at the newest keyframe whatever the
// channel's start buffer is (Main: a restreamer's line).
const edgeParam = "edge"

// edgeQuery carries the mark, and the card before the channel
// (card_clips.go), over the redirect to the LB session.
func edgeQuery(r *http.Request) string {
	q, out := r.URL.Query(), ""
	if q.Get(edgeParam) != "" {
		out = "&" + edgeParam + "=1"
	}
	if c := q.Get(cardParam); pictureName(c) {
		out += "&" + cardParam + "=" + c
	}
	return out
}

// startBehind is how much of channel id a new MPEG-TS viewer gets at once.
func (a *Agent) startBehind(id string, r *http.Request) time.Duration {
	cfg := a.tab().configs[id]
	if cfg.StartBuffer == 0 || r.URL.Query().Get(edgeParam) != "" {
		return 0
	}
	if cfg.StartBuffer == channel.StartAuto {
		return autoStart(r.UserAgent())
	}
	return cfg.StartBehind()
}
