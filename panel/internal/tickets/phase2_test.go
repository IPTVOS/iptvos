package tickets

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestAddBusiness(t *testing.T) {
	loc := time.UTC
	h := DefaultHours() // Mon–Fri 9–18
	at := func(s string) time.Time { v, _ := time.ParseInLocation("2006-01-02 15:04", s, loc); return v }
	cases := []struct {
		start string
		min   int
		want  string
	}{
		{"2026-10-05 10:00", 60, "2026-10-05 11:00"},  // Monday inside the hours
		{"2026-10-05 17:30", 60, "2026-10-06 09:30"},  // over the evening
		{"2026-10-05 07:00", 30, "2026-10-05 09:30"},  // before opening
		{"2026-10-09 17:00", 120, "2026-10-12 10:00"}, // Friday → Monday
		{"2026-10-10 12:00", 480, "2026-10-12 17:00"}, // Saturday → Monday
	}
	for _, c := range cases {
		if got := AddBusiness(at(c.start), c.min, h, loc); !got.Equal(at(c.want)) {
			t.Errorf("%s + %d min = %s, want %s", c.start, c.min, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	off := h
	off.Enabled = false
	if got := AddBusiness(at("2026-10-10 12:00"), 60, off, loc); !got.Equal(at("2026-10-10 13:00")) {
		t.Errorf("without hours: %s", got)
	}
}

// On the days the clock changes, 9:00 stays 9:00.
func TestAddBusinessClockChange(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip(err)
	}
	h := Hours{Enabled: true}
	for d := range h.Days {
		h.Days[d] = [2]int{9 * 60, 18 * 60}
	}
	for _, day := range []string{"2026-03-29", "2026-10-25"} { // Sundays: 23 and 25 hours
		start, _ := time.ParseInLocation("2006-01-02 15:04", day+" 07:00", loc)
		want, _ := time.ParseInLocation("2006-01-02 15:04", day+" 10:00", loc)
		if got := AddBusiness(start, 60, h, loc); !got.Equal(want) {
			t.Errorf("%s: %s, want 10:00", day, got.Format("15:04"))
		}
	}
}

func TestPolicyFor(t *testing.T) {
	cat := 3
	list := []store.SLAPolicy{
		{ID: 1, Priority: "high", Enabled: true},
		{ID: 2, Priority: "high", CategoryID: &cat, Enabled: true},
		{ID: 3, Enabled: true},
		{ID: 4, Priority: "urgent", Enabled: false},
	}
	tk := &store.Ticket{Kind: "customer", Priority: "high"}
	if p := policyFor(list, tk); p == nil || p.ID != 1 {
		t.Fatalf("high: %+v", p)
	}
	tk.CategoryID = &cat
	if p := policyFor(list, tk); p == nil || p.ID != 2 {
		t.Fatalf("high + category: %+v", p)
	}
	if p := policyFor(list, &store.Ticket{Priority: "urgent"}); p == nil || p.ID != 3 {
		t.Fatalf("a disabled policy was used: %+v", p)
	}
}

func TestRuleMatches(t *testing.T) {
	cat := 1
	tk := &store.Ticket{Kind: "customer", Priority: "normal", Via: "email", Subject: "No picture on Demo One", CategoryID: &cat}
	if !matches(store.RuleConditions{Kind: "customer", Contains: "demo one"}, tk, "") {
		t.Fatal("should match")
	}
	if matches(store.RuleConditions{Priority: "urgent"}, tk, "") || matches(store.RuleConditions{Via: "web"}, tk, "") {
		t.Fatal("should not match")
	}
	if !matches(store.RuleConditions{Contains: "refund"}, tk, "I want a refund") {
		t.Fatal("text of the message counts")
	}
}
