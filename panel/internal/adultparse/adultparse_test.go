package adultparse

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	s := Parse("SomeStudio.26.11.01.Jane.Doe.Life.On.A.Beach.XXX.1080p.MP4-GRP")
	if s.Kind != Scene || s.Studio != "Some Studio" || s.Date.Format("2006-01-02") != "2026-11-01" || s.Title != "Jane Doe Life On A Beach" || s.Blocked != "" {
		t.Fatalf("%+v", s)
	}
	if se, ep := s.EpisodeNumbers(); se != 2026 || ep/100 != 1101 {
		t.Fatalf("episode %d %d", se, ep)
	}
	if o := Parse("SomeStudio.26.11.01.Other.Title.XXX.1080p.MP4-GRP"); func() bool { _, a := s.EpisodeNumbers(); _, b := o.EpisodeNumbers(); return a == b }() {
		t.Fatal("two scenes of a day share an episode")
	}
	m := Parse("Grand.Feature.29.XXX.720p.WEB-DL.x264")
	if m.Kind != Movie || m.Title != "Grand Feature 29" {
		t.Fatalf("%+v", m)
	}
	y := Parse("Grand.Feature.2024.XXX.1080p.WEB-DL")
	if y.Kind != Movie || y.Title != "Grand Feature" || y.Year != 2024 {
		t.Fatalf("%+v", y)
	}
	for _, n := range []string{"SomeStudio.ImageSet.XXX-GRP", "Some.Site.PACK.XXX.1080p"} {
		if Parse(n).Kind != Skip {
			t.Fatalf("%s: %+v", n, Parse(n))
		}
	}
	for _, n := range []string{"Holiday.Video.1080p", "Studio.26.13.40.Bad.Date"} {
		if k := Parse(n).Kind; k != Unknown {
			t.Fatalf("%s: %s", n, k)
		}
	}
}

func TestBlock(t *testing.T) {
	for _, n := range []string{"Young.Girl.Something.29.XXX.720p", "BestTeens.26.01.02.Title.XXX.1080p", "bestteenstudio.26.01.02.Title.XXX", "Studio.26.01.02.A.Schoolgirl.Story.XXX", "Studio.26.01.02.She.Is.16yo.XXX", "Studio.26.01.02.17.years.old.XXX"} {
		if Parse(n).Blocked == "" {
			t.Fatalf("%s not blocked", n)
		}
	}
	for _, n := range []string{"Studio18.26.11.01.Jane.Doe.Title.XXX.1080p", "Studio.26.01.02.Jane.Steen.Title.XXX", "Studio.26.01.02.She.Is.25yo.XXX", "Some.Mirror.Feature.XXX.720p"} {
		if b := Parse(n).Blocked; b != "" {
			t.Fatalf("%s blocked by %s", n, b)
		}
	}
}

func TestStudioID(t *testing.T) {
	if StudioID("My Studio") >= 0 || StudioID("My Studio") != StudioID("mystudio") || StudioID("My Studio") == StudioID("Other") {
		t.Error("a studio's stand-in id must be negative, stable and its own")
	}
}

func TestSeries(t *testing.T) {
	r := Release{Kind: Scene, Studio: "Some Studio", Title: "Mind Games Episode 2", Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}
	if f, s, e := r.Slot(); f != "Some Studio - Mind Games" || s != 1 || e != 2 {
		t.Fatal(f, s, e)
	}
	r.Title = "Mind Games - Part 03 Jane Doe"
	if f, s, e := r.Slot(); f != "Some Studio - Mind Games" || s != 1 || e != 3 {
		t.Fatal(f, s, e)
	}
	r.Title = "Jane Doe Perspective"
	if f, _, _ := r.Slot(); f != "Some Studio" {
		t.Fatal(f)
	}
}
