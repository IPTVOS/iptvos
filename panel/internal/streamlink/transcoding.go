package streamlink

// Transcoding beyond the built-in profiles: the operator's own profiles go
// to the servers with their channels, each server has limits for what
// conversion may take of it, and the server page shows what the server
// converts with.
//
//	GET /api/admin/engine/servers/{id}/transcoding
//	PUT /api/admin/engine/servers/{id}/transcoding  {max_channels, max_cpu}

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// transcodeLimits is what conversion may take of a server.
type transcodeLimits struct {
	MaxChannels int `json:"max_channels"` // at once; 0: no limit
	MaxCPU      int `json:"max_cpu"`      // percent of the processor; 0: the agent's default
}

// DefaultTranscodeCPU is the agent's limit when the operator set none
// (ffsrc.DefaultCPULimit).
const DefaultTranscodeCPU = 80

// ownProfiles reads the own profiles as the servers get them, by their key.
func (d db) ownProfiles(ctx context.Context) (map[string]uplink.TranscodeProfile, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, spec, logo FROM transcode_profiles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uplink.TranscodeProfile{}
	for rows.Next() {
		var id int64
		var s store.TranscodeSpec
		var logo []byte
		if err := rows.Scan(&id, &s, &logo); err != nil {
			return nil, err
		}
		if s.Clean() != nil { // never sent: its channels are passed on as they are, and the agent says so
			continue
		}
		p := uplink.TranscodeProfile{ID: store.TranscodeKey(id), Codec: s.Codec, Height: s.Height, FPS: s.FPS, Quality: s.Quality, MaxKbps: s.MaxKbps,
			Keyframe: s.Keyframe, Deinterlace: s.Deinterlace, AudioCodec: s.AudioCodec, AudioKbps: s.AudioKbps, AudioChannels: s.AudioChannels,
			Normalize: s.Normalize, Hardware: s.Hardware}
		if p.Hardware == "auto" {
			p.Hardware = ""
		}
		if len(logo) > 0 {
			p.Logo = &uplink.TranscodeLogo{PNG: logo, Corner: s.LogoCorner, Size: s.LogoSize, Margin: s.LogoMargin, Opacity: s.LogoOpacity}
		}
		out[p.ID] = p
	}
	return out, rows.Err()
}

func (d db) transcodeLimits(ctx context.Context) (map[uint32]transcodeLimits, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, transcode_max, transcode_cpu FROM engine_servers WHERE transcode_max <> 0 OR transcode_cpu <> 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint32]transcodeLimits{}
	for rows.Next() {
		var id int32
		var l transcodeLimits
		if err := rows.Scan(&id, &l.MaxChannels, &l.MaxCPU); err != nil {
			return nil, err
		}
		out[uint32(id)] = l
	}
	return out, rows.Err()
}

func (d db) setTranscodeLimits(ctx context.Context, id uint32, l transcodeLimits) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET transcode_max = $2, transcode_cpu = $3 WHERE id = $1`, int32(id), l.MaxChannels, l.MaxCPU)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

// transcodingFor is what server id gets with its channels: the own profiles
// they name, in the order of their keys, and its limits. nil: nothing to
// say (no own profile in use there, no limit set).
func transcodingFor(chans []uplink.Channel, profiles map[string]uplink.TranscodeProfile, l transcodeLimits) *uplink.Transcoding {
	t := &uplink.Transcoding{MaxChannels: l.MaxChannels, MaxCPU: l.MaxCPU}
	seen := map[string]bool{}
	for _, c := range chans {
		for _, key := range append([]string{c.Transcode}, c.Qualities...) {
			if p, ok := profiles[key]; ok && !seen[p.ID] {
				seen[p.ID] = true
				t.Profiles = append(t.Profiles, p)
			}
		}
	}
	if len(t.Profiles) == 0 && l == (transcodeLimits{}) {
		return nil
	}
	sort.Slice(t.Profiles, func(i, j int) bool { return t.Profiles[i].ID < t.Profiles[j].ID })
	return t
}

// chansHash is the hash of what a server gets with its channel list: the
// list's own while there is nothing to say about transcoding.
func chansHash(chans []uplink.Channel, t *uplink.Transcoding) [32]byte {
	var v any = chans
	if t != nil {
		v = struct {
			C []uplink.Channel
			T *uplink.Transcoding
		}{chans, t}
	}
	b, _ := json.Marshal(v)
	return sha256.Sum256(b)
}

// ConvertedChannel is a channel a server converts now.
type ConvertedChannel struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Encoder string  `json:"encoder"` // "cpu", a card's kind, "": passed on as it is
	Note    string  `json:"note,omitempty"`
	Detail  string  `json:"detail,omitempty"`
	CPUPct  float64 `json:"cpu_pct"`
	Quality int     `json:"quality,omitempty"` // a lower quality made beside the channel: its height
}

// ServerTranscoding is the server page's transcoding card.
type ServerTranscoding struct {
	// Reported: the server's agent says what it converts with (false: not
	// connected, or an agent before it).
	Reported bool                   `json:"reported"`
	Detected bool                   `json:"detected"` // it has looked for graphics cards
	Cards    []uplink.TranscodeCard `json:"cards"`
	Running  int                    `json:"running"`
	PassedOn int                    `json:"passed_on"`
	// Qualities: lower qualities made beside channels; they count against the
	// limit of channels too.
	Qualities int                `json:"qualities"`
	CPUPct    float64            `json:"cpu_pct"` // of all cores, what its conversions take
	Cores     int                `json:"cores"`   // 0: not known
	Channels  []ConvertedChannel `json:"channels"`
	transcodeLimits
	DefaultCPU int `json:"default_cpu"`
}

// ServerTranscoding reads it for server id.
func (e *Engine) ServerTranscoding(ctx context.Context, id uint32) (ServerTranscoding, error) {
	out := ServerTranscoding{Cards: []uplink.TranscodeCard{}, Channels: []ConvertedChannel{}, DefaultCPU: DefaultTranscodeCPU}
	if _, err := e.d.server(ctx, id); err != nil {
		return out, err
	}
	limits, err := e.d.transcodeLimits(ctx)
	if err != nil {
		return out, err
	}
	out.transcodeLimits = limits[id]
	e.mu.Lock()
	defer e.mu.Unlock()
	l := e.live[id]
	if l == nil || !l.connected || l.repAt.IsZero() || time.Since(l.repAt) > reportFresh || l.rep.Transcode == nil {
		return out, nil
	}
	t := l.rep.Transcode
	out.Reported, out.Detected, out.Running, out.PassedOn, out.CPUPct = true, t.Detected, t.Running, t.PassedOn, t.CPUPct
	out.Qualities = t.Qualities
	out.Cards = append(out.Cards, t.Cards...)
	if h := l.rep.Host; h != nil {
		out.Cores = h.Cores
	}
	for _, cs := range l.rep.ChannelStates {
		sid, ok := streamOf(cs.ID)
		if !ok {
			continue
		}
		for _, q := range cs.Qualities {
			if q.Encoder != "" {
				out.Channels = append(out.Channels, ConvertedChannel{ID: sid, Name: e.chanInfo[cs.ID].Name, Encoder: q.Encoder, Note: q.Note, Detail: q.Detail, CPUPct: q.CPUPct, Quality: q.Height})
			}
		}
		if cs.Transcode == nil {
			continue
		}
		out.Channels = append(out.Channels, ConvertedChannel{ID: sid, Name: e.chanInfo[cs.ID].Name, Encoder: cs.Transcode.Encoder,
			Note: cs.Transcode.Note, Detail: cs.Transcode.Detail, CPUPct: cs.Transcode.CPUPct})
	}
	sort.Slice(out.Channels, func(i, j int) bool {
		if a, b := out.Channels[i], out.Channels[j]; a.CPUPct != b.CPUPct {
			return a.CPUPct > b.CPUPct
		}
		if a, b := out.Channels[i], out.Channels[j]; a.ID != b.ID {
			return a.ID < b.ID
		}
		return out.Channels[i].Quality > out.Channels[j].Quality
	})
	return out, nil
}

func (a api) transcoding(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	v, err := a.e.ServerTranscoding(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (a api) setTranscoding(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		MaxChannels *int `json:"max_channels"`
		MaxCPU      *int `json:"max_cpu"`
	}
	if err := decode(r, &in); err != nil || in.MaxChannels == nil || in.MaxCPU == nil ||
		*in.MaxChannels < 0 || *in.MaxChannels > 1000 || *in.MaxCPU < 0 || *in.MaxCPU > 100 || (*in.MaxCPU > 0 && *in.MaxCPU < 10) {
		a.fail(w, r, errBadServer)
		return
	}
	if err := a.e.d.setTranscodeLimits(r.Context(), id, transcodeLimits{MaxChannels: *in.MaxChannels, MaxCPU: *in.MaxCPU}); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.Replan(r.Context()) // the server gets its limits now
	w.WriteHeader(http.StatusNoContent)
}
