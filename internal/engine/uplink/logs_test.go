package uplink

import (
	"context"
	"strings"
	"testing"
	"time"
)

// An agent's answer to MsgLogs reaches Main bounded, and only from a server
// Main knows.
func TestLogsAnswer(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(7), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{ID: id}
	ctx := context.Background()
	ans := LogsAnswer{Ref: "r1", Lines: []LogLine{{At: time.Now(), Level: "info", Text: "started"}}}
	if c.Logs(ctx, ans) == nil {
		t.Fatal("a Main that takes none took it")
	}
	var got []LogsAnswer
	r.hub.OnLogs = func(lb uint32, a LogsAnswer) {
		if lb != 7 {
			t.Errorf("lb %d", lb)
		}
		got = append(got, a)
	}
	if err := c.Logs(ctx, ans); err != nil {
		t.Fatal(err)
	}
	big := LogsAnswer{Ref: "r2"}
	for range MaxLogLines + 20 {
		big.Lines = append(big.Lines, LogLine{Level: "info", Text: strings.Repeat("x", MaxLogText+100)})
	}
	if err := c.Logs(ctx, big); err != nil {
		t.Fatal(err)
	}
	if c.Logs(ctx, LogsAnswer{}) == nil {
		t.Error("an answer to nothing was taken")
	}
	r.reg.denied.Store(7)
	if c.Logs(ctx, ans) == nil {
		t.Error("taken from a cancelled server")
	}
	if len(got) != 2 || got[0].Ref != "r1" || len(got[1].Lines) != MaxLogLines || len(got[1].Lines[0].Text) != MaxLogText {
		t.Fatalf("handed on: %d answers", len(got))
	}
}
