package store

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestChannelOptions: a stored object without a field takes its default
// (every channel before #102 has '{}'); Clean holds the rules.
func TestChannelOptions(t *testing.T) {
	var o ChannelOptions
	if err := json.Unmarshal([]byte(`{}`), &o); err != nil || o != DefaultChannelOptions() {
		t.Fatalf("{}: %+v %v", o, err)
	}
	if err := json.Unmarshal([]byte(`{"gen_pts":false,"llod":"v3"}`), &o); err != nil || o.GenPTS || o.LLOD != "v3" || !o.FPSRestart || o.Probesize != DefaultProbesize {
		t.Fatalf("partial: %+v %v", o, err)
	}
	d := DefaultChannelOptions()
	if err := d.Clean(); err != nil || !d.Recorded() || d.Direct() {
		t.Fatalf("defaults: %v", err)
	}
	for name, change := range map[string]func(*ChannelOptions){
		"llod":      func(o *ChannelOptions) { o.LLOD = "v1" },
		"threshold": func(o *ChannelOptions) { o.FPSThreshold = 40 },
		"probesize": func(o *ChannelOptions) { o.Probesize = 10 },
		"time":      func(o *ChannelOptions) { o.AutoRestartTime = "6:00" },
		"direct":    func(o *ChannelOptions) { o.DirectSource, o.DirectStream = true, true },
		"sid":       func(o *ChannelOptions) { o.CustomSID = strings.Repeat("1", 65) },
		"transcode": func(o *ChannelOptions) { o.Transcode = "4k" },
		"control":   func(o *ChannelOptions) { o.CustomSID = "a\nb" },
	} {
		o := DefaultChannelOptions()
		change(&o)
		if o.Clean() == nil {
			t.Errorf("%s passed", name)
		}
	}
	o = DefaultChannelOptions()
	o.FPSRestart, o.FPSThreshold = false, 10
	if err := o.Clean(); err != nil || o.FPSThreshold != DefaultFPSThreshold {
		t.Fatalf("threshold of a restart that is off: %+v %v", o, err)
	}
	o = DefaultChannelOptions()
	o.CustomSID, o.DirectSource, o.Transcode = "  2B66 ", true, "720p"
	if err := o.Clean(); err != nil || o.Transcode != "" || o.CustomSID != "2B66" || o.Recorded() {
		t.Fatalf("%+v %v", o, err)
	}
}
