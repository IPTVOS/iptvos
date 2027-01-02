package admin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamhealth"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// The admin views on the stream engine (#82): the connection list and
// kick, the live channel states and tracks, start / stop / restart and the
// start history take their data from the servers' reports and controls.

// StreamEngine is what the views need of the 2.0 engine (package
// streamlink).
type StreamEngine interface {
	Sessions() []streamlink.LiveSession
	Kick(server uint32, session string) error
	LiveChannels() map[int64]streamlink.ChannelLive
	ServersUp() bool // a stream server is connected and reports
	StartChannel(ctx context.Context, id int64, wait bool) store.StartAttempt
	RestartChannel(ctx context.Context, id int64) (bool, []streamlink.ControlFailure)
	StopChannels(ctx context.Context, ids []int64) int
	Refresh(ctx context.Context) // sends the channels as they are stored now
	StartsOf(ctx context.Context, id int64) ([]store.StartAttempt, error)
	FailedStarts(ctx context.Context, since time.Time) ([]store.StartAttempt, error)
	// PreviewURL: the channel's HLS address on a stream server for the
	// staff preview (no line, no limit).
	PreviewURL(ctx context.Context, ip string, ch int64) (string, error)
	// LivePictures: whether they are on and when each channel's newest came;
	// LivePicture: that picture, a JPEG.
	LivePictures() (on bool, at map[int64]time.Time)
	LivePicture(id int64) (jpeg []byte, at time.Time, ok bool)
	// VODPlayURL: a library title on its stream server (found false: the
	// panel passes it on).
	VODPlayURL(ctx context.Context, lineID int64, maxConn int, ip string, itemID, episodeID int64, hls bool) (dest string, limited, found bool, err error)
	// VODServers: which servers keep files, and their disks.
	VODServers() []streamlink.VODServerView
	// SetDelay stores a channel's Minute Delay by the channel editor's rules;
	// Replan tells the servers (once for many channels).
	SetDelay(ctx context.Context, id int64, minutes int, fallback string) error
	Replan(ctx context.Context)
	// KeptRunning: the channels the servers keep running without a viewer now.
	KeptRunning() map[int64]bool
	// RunStates: what each live channel does now (run_state; runmode.go).
	RunStates() map[int64]streamlink.RunState
	// RunStateOf: of one channel.
	RunStateOf(id int64) streamlink.RunState
	// SourceProxyStates: what the panel and each server see of the source
	// proxies (set aside, connections), by proxy.
	SourceProxyStates() map[int64][]streamlink.SourceProxyOn
}

// qualityEngine: the viewers' connection quality per server and network
// (only: the lines to count; nil: all).
type qualityEngine interface {
	QualitySummary(only map[int64]bool) streamlink.QualitySummary
}

// SetStreamEngine plugs in the stream engine.
func (h *Handler) SetStreamEngine(e StreamEngine) { h.engine2 = e }

// engineConnPrefix marks a 2.0 session's id in the connection list:
// "e<server>:<session>".
const engineConnPrefix = "e"

func engineConnID(server uint32, session string) string {
	return engineConnPrefix + strconv.FormatUint(uint64(server), 10) + ":" + session
}

func parseEngineConnID(id string) (uint32, string, bool) {
	rest, ok := strings.CutPrefix(id, engineConnPrefix)
	if !ok {
		return 0, "", false
	}
	srv, sess, ok := strings.Cut(rest, ":")
	n, err := strconv.ParseUint(srv, 10, 32)
	if !ok || err != nil || sess == "" {
		return 0, "", false
	}
	return uint32(n), sess, true
}

// engineConnections lists the stream servers' sessions as connections:
// channels by their slug, library titles by name (kind movie | episode).
func (h *Handler) engineConnections(ctx context.Context) []connectionView {
	list := h.engine2.Sessions()
	var chans, items, eps []int64
	for _, s := range list {
		switch {
		case s.Channel != 0:
			chans = append(chans, s.Channel)
		case s.EpisodeID != 0:
			eps = append(eps, s.EpisodeID)
		case s.ItemID != 0:
			items = append(items, s.ItemID)
		}
	}
	slugs, _ := h.st.StreamSlugsByID(ctx, chans)
	titles, epNames, _ := h.st.VODNames(ctx, items, eps)
	users := map[int64]string{}
	out := make([]connectionView, 0, len(list))
	for _, s := range list {
		cv := connectionView{ID: engineConnID(s.Server, s.Session), UserID: s.Line, IP: s.IP, UserAgent: s.UserAgent,
			Created: s.Started.UTC().Format(time.RFC3339), Bytes: s.Bytes, Skips: s.Skips, Picture: s.Picture, Server: s.ServerName, Kind: "live", NotPreferred: s.NotPreferred}
		switch {
		case s.Channel != 0:
			cv.Stream = slugs[s.Channel]
			if cv.Stream == "" {
				cv.Stream = strconv.FormatInt(s.Channel, 10)
			}
		case s.EpisodeID != 0:
			cv.Kind, cv.ItemID, cv.EpisodeID, cv.Stream = "episode", s.ItemID, s.EpisodeID, epNames[s.EpisodeID]
		default:
			cv.Kind, cv.ItemID, cv.Stream = "movie", s.ItemID, titles[s.ItemID]
		}
		if q := s.Quality; q.Verdict != "" {
			cv.Quality = &q
		}
		if s.Preview {
			cv.Preview = true
		} else if name, ok := users[s.Line]; ok {
			cv.Username = name
		} else if u, err := h.auth.UserByID(ctx, s.Line); err == nil {
			cv.Username, users[s.Line] = u.Username, u.Username
		}
		if h.geo != nil {
			cv.Country = h.geo.Country(cv.IP)
			_, cv.ISP = h.geo.ASN(cv.IP)
		}
		out = append(out, cv)
	}
	return out
}

// kickEngine ends a 2.0 session on its server.
func (h *Handler) kickEngine(c connectionView) error {
	srv, sess, ok := parseEngineConnID(c.ID)
	if !ok || h.engine2 == nil {
		return store.ErrNotFound
	}
	return h.engine2.Kick(srv, sess)
}

// engineChannelState fills a channel's live state on the stats endpoint.
func engineChannelState(cs *channelState, c streamlink.ChannelLive) {
	cs.Online, cs.Viewers, cs.Source = c.Online, c.Viewers, c.Source
	cs.InKbps = c.InKbps
	if c.Since != nil {
		s := c.Since.UTC().Format(time.RFC3339)
		cs.Since = &s
	}
	if c.Sources > 1 {
		cs.Backups = c.Sources - 1
	}
	if t := c.Tracks; t != nil {
		cs.Tracks = trackNames(t)
		if v := t.Video; v != nil {
			cs.Video, cs.Width, cs.Height = codecName(v.Codec), v.Width, v.Height
		}
	}
	if c.Online {
		q := streamhealth.QualityOf(c)
		cs.Frozen, cs.NoAudio, cs.Loops, cs.LowBitrate = q.Frozen, q.NoAudio, q.Loops, q.LowBitrate
		cs.TranscodeSlow, cs.Qualities = c.TranscodeSlow, c.Qualities
		if t := c.Transcode; t != nil {
			cs.Transcode = &channelTranscode{Encoder: t.Encoder, Note: t.Note, Detail: t.Detail, CPUPct: t.CPUPct, Server: c.TranscodeServer}
		}
		if in := c.Input; in != nil {
			cs.Input = &damagedInput{Seconds: in.Seconds, Lost: in.Lost, Dropped: in.Dropped, Flagged: in.Flagged, Realigned: in.Realigned}
		}
	}
}

// engineLiveInfo is the channel editor's live state from the engine.
func engineLiveInfo(c streamlink.ChannelLive) liveInfo {
	info := liveInfo{Online: c.Online, InKbps: c.InKbps, OutKbps: c.OutKbps, Viewers: c.Viewers, Audio: []string{}, Tracks: []string{}}
	if c.Since != nil {
		s := c.Since.UTC().Format(time.RFC3339)
		info.Since = &s
	}
	if t := c.Tracks; t != nil {
		info.Tracks = trackNames(t)
		if v := t.Video; v != nil {
			info.Video, info.Width, info.Height, info.FPS, info.Profile = codecName(v.Codec), v.Width, v.Height, v.FPS, v.Profile
		}
		for _, a := range t.Audio {
			x := codecName(a.Codec)
			if a.SampleRate > 0 {
				x += fmt.Sprintf(" %g kHz", float64(a.SampleRate)/1000)
				if a.Channels > 0 {
					x += " " + channelLayout(a.Channels)
				}
			}
			info.Audio = append(info.Audio, x)
		}
		info.Sampled = c.TracksAt
	}
	return info
}

// codecNames are FFmpeg's codec names as the channel views show them.
var codecNames = map[string]string{"h264": "H264", "hevc": "H265", "mpeg2video": "MPEG-1/2 Video", "mpeg1video": "MPEG-1/2 Video",
	"mpeg4": "MPEG-4 Video", "aac": "MPEG-4 Audio", "aac_latm": "MPEG-4 Audio", "mp2": "MPEG-1/2 Audio", "mp1": "MPEG-1/2 Audio",
	"mp3": "MPEG-1/2 Audio", "ac3": "AC-3", "eac3": "E-AC-3", "dts": "DTS"}

func codecName(codec string) string {
	if n, ok := codecNames[codec]; ok {
		return n
	}
	return strings.ToUpper(codec)
}

// trackNames are the tracks' codecs as the channel views name them.
func trackNames(t *uplink.Tracks) []string {
	out := []string{}
	if t.Video != nil {
		out = append(out, codecName(t.Video.Codec))
	}
	for _, a := range t.Audio {
		out = append(out, codecName(a.Codec))
	}
	return out
}

// engineTrackReport is a server's track report with the server's name (a
// 2.0 server's id is not a 1.x load balancer's).
type engineTrackReport struct {
	trackReport
	ServerName string `json:"server_name,omitempty"`
	// Passthrough: the probe read the channel's output, which carries
	// every stream listed (the 1.x ingest dropped subtitles).
	Passthrough bool `json:"passthrough"`
}

// engineTracks is the channel editor's "Streams" card from the agent's
// probe of the channel's output (2.0 passes every stream through).
func engineTracks(c streamlink.ChannelLive) []engineTrackReport {
	t := c.Tracks
	if t == nil {
		return []engineTrackReport{}
	}
	r := engineTrackReport{trackReport: trackReport{Server: int(c.TracksServer), At: c.TracksAt, Audio: []trackAudio{},
		Subtitles: []trackSubtitle{}}, ServerName: c.TracksName, Passthrough: true}
	if v := t.Video; v != nil {
		r.Video = &trackVideo{Codec: v.Codec, Width: v.Width, Height: v.Height}
		if v.FPS > 0 {
			r.Video.FPS = strconv.FormatFloat(v.FPS, 'f', -1, 64)
		}
	}
	for _, a := range t.Audio {
		x := trackAudio{Codec: a.Codec, Language: a.Language, Copied: true}
		if a.Channels > 0 {
			x.Channels = channelLayout(a.Channels)
		}
		r.Audio = append(r.Audio, x)
	}
	for _, s := range t.Subtitles {
		r.Subtitles = append(r.Subtitles, trackSubtitle{Codec: s.Codec, Language: s.Language})
	}
	return []engineTrackReport{r}
}

// channelLayout names a channel count as FFmpeg does.
func channelLayout(n int) string {
	switch n {
	case 1:
		return "mono"
	case 2:
		return "stereo"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%d channels", n)
}

// engineStreamID is the stream id of a "live/<slug>" path.
func (h *Handler) engineStreamID(ctx context.Context, path string) (int64, bool) {
	slug, ok := strings.CutPrefix(path, "live/")
	if !ok {
		return 0, false
	}
	ids, err := h.st.StreamIDsBySlug(ctx, []string{slug})
	if err != nil || ids[slug] == 0 {
		return 0, false
	}
	return ids[slug], true
}

// connectionQuality sums the viewers' connection quality up per server and
// per network (GET /api/admin/connections/quality): the team sees every
// viewer; a reseller's lines are few and say nothing of a server or a
// network, so resellers get the verdicts in their list only.
func (h *Handler) connectionQuality(w http.ResponseWriter, r *http.Request) {
	e, ok := h.engine2.(qualityEngine)
	if !ok {
		httpx.JSON(w, http.StatusOK, streamlink.QualitySummary{Servers: []streamlink.QualityGroup{}, Networks: []streamlink.QualityGroup{}})
		return
	}
	httpx.JSON(w, http.StatusOK, e.QualitySummary(nil))
}
