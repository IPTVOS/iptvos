package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// asAgent is the profile as the agent builds it from Main's message.
func asAgent(u uplink.TranscodeProfile) ffsrc.Profile {
	p := ffsrc.Profile{Codec: u.Codec, Height: u.Height, FPS: u.FPS, Quality: u.Quality, MaxKbps: u.MaxKbps, Keyframe: u.Keyframe, Deinterlace: u.Deinterlace,
		AudioCodec: u.AudioCodec, AudioKbps: u.AudioKbps, AudioChannels: u.AudioChannels, Normalize: u.Normalize, Hardware: u.Hardware}
	if l := u.Logo; l != nil {
		p.Logo = &ffsrc.Logo{PNG: l.PNG, Corner: l.Corner, Size: l.Size, Margin: l.Margin, Opacity: l.Opacity}
	}
	return p
}

// TestOwnProfilesToServers runs against PostgreSQL: a server gets the own
// profiles its channels name, with the logo, and its limits; what the panel
// takes as a profile the stream server takes too.
func TestOwnProfilesToServers(t *testing.T) {
	r := newRig(t)
	ctx := r.ctx
	// the widest and the narrowest profile the panel takes
	wide := store.TranscodeSpec{Codec: "hevc", Height: 2160, FPS: 60, Quality: 16, MaxKbps: 50000, Keyframe: 10, Deinterlace: true, AudioCodec: "ac3", AudioKbps: 640, AudioChannels: 6,
		Normalize: true, Hardware: "card", LogoCorner: "bl", LogoSize: 50, LogoMargin: 20, LogoOpacity: 10}
	narrow := store.TranscodeSpec{Codec: "h264", Height: 144, FPS: 10, Quality: 35, MaxKbps: 200, Keyframe: 1, AudioCodec: "mp2", AudioKbps: 32, AudioChannels: 1,
		Hardware: "auto", LogoCorner: "tr", LogoSize: 1, LogoMargin: 0, LogoOpacity: 100}
	stamp := time.Now().UnixNano() % 1e9
	var keys []string
	for i, s := range []store.TranscodeSpec{wide, narrow, store.DefaultTranscodeSpec()} {
		if err := s.Clean(); err != nil {
			t.Fatal(err)
		}
		p, err := r.st.CreateTranscodeProfile(ctx, fmt.Sprintf("tc-e2e-%d-%d", stamp, i), s, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.DeleteTranscodeProfile(context.Background(), p.ID, new(string)) })
		keys = append(keys, p.Key)
	}
	id0, _ := store.OwnTranscode(keys[0])
	if err := r.st.SetTranscodeLogo(ctx, id0, onePixelPNG); err != nil {
		t.Fatal(err)
	}
	var chans []int64
	for i, key := range []string{keys[0], keys[1], keys[0], "720p"} {
		slug := fmt.Sprintf("tc-e2e-%d-%d", stamp, i)
		var ch int64
		if err := r.st.Pool().QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://source.example/x.ts') RETURNING id`, slug).Scan(&ch); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
		o := store.DefaultChannelOptions()
		o.Transcode = key
		if _, err := r.st.UpdateStream(ctx, ch, store.StreamPatch{EngineOptions: &o}); err != nil {
			t.Fatal(err)
		}
		chans = append(chans, ch)
	}
	var mine []uplink.Channel
	for _, ch := range chans {
		mine = append(mine, r.message(ch))
	}
	if mine[0].Transcode != keys[0] || mine[3].Transcode != "720p" {
		t.Fatalf("the channels' profiles: %q %q", mine[0].Transcode, mine[3].Transcode)
	}
	r.e.mu.Lock()
	profiles := r.e.tcProfiles
	r.e.mu.Unlock()
	tc := transcodingFor(mine, profiles, transcodeLimits{MaxChannels: 4})
	if tc == nil || len(tc.Profiles) != 2 || tc.MaxChannels != 4 {
		t.Fatalf("a server gets the profiles its channels name, once each: %+v", tc)
	}
	byID := map[string]uplink.TranscodeProfile{}
	for _, p := range tc.Profiles {
		byID[p.ID] = p
		if err := asAgent(p).Check(); err != nil {
			t.Errorf("the stream server refuses a profile the panel took: %v", err)
		}
	}
	if p := byID[keys[0]]; p.Hardware != "card" || p.Logo == nil || p.Logo.Corner != "bl" || p.Logo.Size != 50 || len(p.Logo.PNG) != len(onePixelPNG) || p.AudioChannels != 6 {
		t.Errorf("%+v", p)
	}
	if p := byID[keys[1]]; p.Hardware != "" || p.Logo != nil || p.MaxKbps != 200 {
		t.Errorf("automatic is the agent's empty word, no picture no logo: %+v", p)
	}
	// a lower quality needs its profile there too
	lower := mine[3]
	lower.Qualities = []string{"480p", keys[1]}
	if tc := transcodingFor([]uplink.Channel{lower}, profiles, transcodeLimits{}); tc == nil || len(tc.Profiles) != 1 || tc.Profiles[0].ID != keys[1] {
		t.Errorf("the profiles of a channel's lower qualities: %+v", tc)
	}
	if transcodingFor(mine[3:], profiles, transcodeLimits{}) != nil {
		t.Error("a server without own profiles and limits gets nothing")
	}
	// a changed profile is sent again: it is part of what the list's hash covers
	edited := map[string]uplink.TranscodeProfile{}
	for k, p := range profiles {
		edited[k] = p
	}
	p0 := edited[keys[0]]
	p0.MaxKbps--
	edited[keys[0]] = p0
	if was := chansHash(mine, tc); was == chansHash(mine, transcodingFor(mine, edited, transcodeLimits{MaxChannels: 4})) || was == chansHash(mine, nil) {
		t.Error("the hash does not see a profile's change")
	}

	// the server's limits
	l := r.addServer("tc-limits")
	path := fmt.Sprintf("/api/admin/engine/servers/%d/transcoding", l.id)
	for _, bad := range []map[string]any{{"max_channels": -1, "max_cpu": 50}, {"max_channels": 1, "max_cpu": 101}, {"max_channels": 1, "max_cpu": 5}, {"max_cpu": 50}} {
		if c := r.call("PUT", path, bad, nil); c != http.StatusBadRequest {
			t.Errorf("%v: %d", bad, c)
		}
	}
	if c := r.call("PUT", path, map[string]any{"max_channels": 3, "max_cpu": 60}, nil); c != http.StatusNoContent {
		t.Fatalf("limits: %d", c)
	}
	var v ServerTranscoding
	waitUntil(t, "the server's report", 10*time.Second, func() bool {
		return r.call("GET", path, nil, &v) == http.StatusOK && v.Reported && v.Detected
	})
	if v.MaxChannels != 3 || v.MaxCPU != 60 || v.DefaultCPU != ffsrc.DefaultCPULimit || len(v.Cards) != 0 || v.Running != 0 {
		t.Errorf("%+v", v)
	}
	r.e.mu.Lock()
	got := r.e.tcLimits[l.id]
	r.e.mu.Unlock()
	if got != (transcodeLimits{MaxChannels: 3, MaxCPU: 60}) {
		t.Errorf("the engine's copy: %+v", got)
	}
}

// onePixelPNG is a PNG of one transparent pixel.
var onePixelPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82")
