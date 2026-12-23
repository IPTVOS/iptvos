package streamhealth

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

func TestQualityOf(t *testing.T) {
	video := &uplink.Tracks{Video: &uplink.VideoTrack{Codec: "h264"}}
	radio := &uplink.Tracks{Audio: []uplink.AudioTrack{{Codec: "aac"}}}
	for _, c := range []struct {
		name string
		in   streamlink.ChannelLive
		want store.StreamQuality
	}{
		{"fine", streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 3000}, store.StreamQuality{}},
		{"silence is no audio", streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 3000, Quality: uplink.ChannelQuality{Silent: true, Loops: 2}},
			store.StreamQuality{NoAudio: true, Loops: 2}},
		{"low bitrate", streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 150}, store.StreamQuality{LowBitrate: true}},
		{"a radio channel's rate is no problem", streamlink.ChannelLive{Online: true, Tracks: radio, InKbps: 128}, store.StreamQuality{}},
		{"frozen, not low bitrate", streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 60, Quality: uplink.ChannelQuality{Frozen: true}},
			store.StreamQuality{Frozen: true}},
		{"rate not known yet", streamlink.ChannelLive{Online: true, Tracks: video}, store.StreamQuality{}},
	} {
		if got := QualityOf(c.in); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestQualityTracker: a problem keeps the time it began while it lasts;
// frozen channels and channels looping loopsNotify times are notified.
func TestQualityTracker(t *testing.T) {
	var tr qualityTracker
	t0 := time.Now()
	video := &uplink.Tracks{Video: &uplink.VideoTrack{Codec: "h264"}}
	live := map[int64]streamlink.ChannelLive{
		1: {Online: true, Tracks: video, InKbps: 2000, Quality: uplink.ChannelQuality{Frozen: true}},
		2: {Online: true, Tracks: video, InKbps: 2000, Quality: uplink.ChannelQuality{Loops: 3}},
		3: {Online: true, Tracks: video, InKbps: 2000, Quality: uplink.ChannelQuality{Loops: 1}},
		4: {Online: true, Tracks: video, InKbps: 2000},
		5: {Online: false, Quality: uplink.ChannelQuality{Frozen: true}},
	}
	frozen, looping := tr.update(live, t0)
	if len(frozen) != 0 || len(looping) != 1 || looping[0] != 2 {
		t.Fatalf("frozen %v (none before a minute) looping %v", frozen, looping)
	}
	if l := tr.list(); len(l) != 3 || l[0].StreamID != 1 || l[2].StreamID != 3 || !l[0].ProblemSince.Equal(t0) {
		t.Fatalf("list %+v", l)
	}
	live[1] = streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 2000, Quality: uplink.ChannelQuality{Frozen: true, NoAudio: true}}
	delete(live, 2)
	// channel 3 loops since t0; its picture freezes only now
	live[3] = streamlink.ChannelLive{Online: true, Tracks: video, InKbps: 2000, Quality: uplink.ChannelQuality{Loops: 1, Frozen: true}}
	frozen, _ = tr.update(live, t0.Add(time.Minute))
	if len(frozen) != 1 || frozen[0] != 1 {
		t.Fatalf("frozen for a minute: %v", frozen)
	}
	if tr.since[1] != t0 || tr.since[3] != t0.Add(time.Minute) || tr.updates != 2 {
		t.Fatalf("since %v (the freeze of 3 begins now, not with its loops)", tr.since)
	}
	l := tr.list()
	if len(l) != 2 || l[1].StreamID != 3 || !l[0].ProblemSince.Equal(t0) || !l[0].NoAudio || !l[0].UpdatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("after a minute %+v", l)
	}
}
