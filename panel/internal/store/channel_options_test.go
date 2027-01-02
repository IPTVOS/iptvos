package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestChannelOptions: a stored object without a field takes its default
// (every channel before #102 has '{}'); Clean holds the rules.
func TestChannelOptions(t *testing.T) {
	var o ChannelOptions
	if err := json.Unmarshal([]byte(`{}`), &o); err != nil || !o.Equal(DefaultChannelOptions()) {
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
		"quality":   func(o *ChannelOptions) { o.Qualities = []string{"720p", "4k"} },
		"twice":     func(o *ChannelOptions) { o.Qualities = []string{"720p", "p3", "720p"} },
		"four":      func(o *ChannelOptions) { o.Qualities = []string{"1080p", "720p", "480p", "p3"} },
		"start":     func(o *ChannelOptions) { o.StartBuffer = "4" },
		"control":   func(o *ChannelOptions) { o.CustomSID = "a\nb" },
		"keep half": func(o *ChannelOptions) { o.KeepRunning, o.KeepFrom = true, "18:00" },
		"keep same": func(o *ChannelOptions) { o.KeepRunning, o.KeepFrom, o.KeepTo = true, "18:00", "18:00" },
		"keep time": func(o *ChannelOptions) { o.KeepRunning, o.KeepFrom, o.KeepTo = true, "18:00", "24:00" },
	} {
		o := DefaultChannelOptions()
		change(&o)
		if o.Clean() == nil {
			t.Errorf("%s passed", name)
		}
	}
	for _, v := range append([]string{""}, StartBuffers...) {
		o := DefaultChannelOptions()
		if o.StartBuffer = v; o.Clean() != nil {
			t.Errorf("start buffer %q refused", v)
		}
	}
	// lower qualities: none for a direct channel, and nothing ready without one
	for _, direct := range []bool{false, true} {
		o = DefaultChannelOptions()
		o.Qualities, o.QualitiesReady, o.DirectSource = []string{"720p", "p3"}, true, direct
		if err := o.Clean(); err != nil || (len(o.Qualities) == 0) != direct || o.QualitiesReady == direct {
			t.Errorf("qualities, direct %v: %+v %v", direct, o, err)
		}
	}
	if b, _ := json.Marshal(o); !strings.Contains(string(b), `"qualities":[]`) {
		t.Errorf("%s", b)
	}
	if err := json.Unmarshal([]byte(`{"qualities":null}`), &o); err != nil || o.Qualities == nil || !o.Equal(DefaultChannelOptions()) {
		t.Errorf("null: %+v %v", o, err)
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

// TestKeepRunning: off by default; all day, between two times of the panel's
// clock, over midnight, and on the days the clocks change. A Direct Stream
// has no channel to keep, and the times of a switch that is off are dropped.
func TestKeepRunning(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	keep := func(from, to string) ChannelOptions {
		o := DefaultChannelOptions()
		o.KeepRunning, o.KeepFrom, o.KeepTo = true, from, to
		if err := o.Clean(); err != nil {
			t.Fatalf("%s-%s: %v", from, to, err)
		}
		return o
	}
	if DefaultChannelOptions().KeepsAt(at("2027-01-15 12:00")) {
		t.Fatal("kept running by default")
	}
	if o := keep("", ""); !o.KeepsAt(at("2027-01-15 03:00")) || !o.KeepsAt(at("2027-01-15 23:59")) {
		t.Fatal("all day")
	}
	for _, c := range []struct {
		from, to, at string
		want         bool
	}{
		{"18:00", "23:00", "2027-01-15 17:59", false},
		{"18:00", "23:00", "2027-01-15 18:00", true},
		{"18:00", "23:00", "2027-01-15 22:59", true},
		{"18:00", "23:00", "2027-01-15 23:00", false},
		// over midnight
		{"22:00", "02:00", "2027-01-15 21:59", false},
		{"22:00", "02:00", "2027-01-15 22:00", true},
		{"22:00", "02:00", "2027-01-15 23:59", true},
		{"22:00", "02:00", "2027-01-16 00:00", true},
		{"22:00", "02:00", "2027-01-16 01:59", true},
		{"22:00", "02:00", "2027-01-16 02:00", false},
		{"22:00", "02:00", "2027-01-16 12:00", false},
	} {
		if got := keep(c.from, c.to).KeepsAt(at(c.at)); got != c.want {
			t.Errorf("%s-%s at %s: %v", c.from, c.to, c.at, got)
		}
	}

	// 28 March 2027: 02:00 becomes 03:00. A window that ends in the hour that
	// is left out ends with it; one that begins in it begins at 03:00.
	before := at("2027-03-28 01:59")
	after := before.Add(time.Minute) // 03:00 summer time
	if after.Hour() != 3 {
		t.Fatalf("the clocks did not go forward: %s", after)
	}
	if o := keep("01:00", "02:30"); !o.KeepsAt(before) || o.KeepsAt(after) {
		t.Error("a window that ends in the hour left out")
	}
	if o := keep("02:30", "05:00"); o.KeepsAt(before) || !o.KeepsAt(after) {
		t.Error("a window that begins in the hour left out")
	}
	if o := keep("23:00", "04:00"); !o.KeepsAt(before) || !o.KeepsAt(after) || o.KeepsAt(at("2027-03-28 04:00")) {
		t.Error("over midnight and the change")
	}
	// 31 October 2027: 03:00 becomes 02:00, the hour from 02:00 comes twice
	// and counts both times.
	first := at("2027-10-31 01:59").Add(time.Minute) // 02:00 summer time
	second := first.Add(time.Hour)                   // 02:00 winter time
	if first.Hour() != 2 || second.Hour() != 2 || first.Equal(second) {
		t.Fatalf("the clocks did not go back: %s, %s", first, second)
	}
	o := keep("02:00", "03:00")
	if !o.KeepsAt(first) || !o.KeepsAt(second.Add(59*time.Minute)) || o.KeepsAt(second.Add(time.Hour)) || o.KeepsAt(first.Add(-time.Minute)) {
		t.Error("the hour that comes twice")
	}
	if o := keep("22:00", "02:30"); !o.KeepsAt(first) || !o.KeepsAt(second.Add(29*time.Minute)) || o.KeepsAt(second.Add(30*time.Minute)) {
		t.Error("over midnight and the hour that comes twice")
	}

	// the same moment in another zone is another time of day: the caller
	// passes the panel's
	if keep("18:00", "23:00").KeepsAt(at("2027-01-15 18:30").UTC()) {
		t.Error("the time of another zone counted")
	}

	d := DefaultChannelOptions()
	d.KeepRunning, d.DirectStream = true, true
	if err := d.Clean(); err != nil || d.KeepRunning {
		t.Fatalf("a Direct Stream kept running: %+v %v", d, err)
	}
	d = DefaultChannelOptions()
	d.KeepRunning, d.DirectSource = true, true
	if err := d.Clean(); err != nil || !d.KeepsAt(at("2027-01-15 12:00")) {
		t.Fatalf("a direct source is a channel and can be kept: %+v %v", d, err)
	}
	d = DefaultChannelOptions()
	d.KeepFrom, d.KeepTo = "nonsense", "18:00"
	if err := d.Clean(); err != nil || d.KeepFrom != "" || d.KeepTo != "" {
		t.Fatalf("the times of a switch that is off: %+v %v", d, err)
	}
}
