package logsafe

import (
	"net/netip"
	"strings"
	"testing"
)

func TestScrub(t *testing.T) {
	secrets := []string{"hunter2pw", "s3cr3tTok", "alice", "bobpass", "AKIAabcdefghijklmnopqrstuvwxyz0123456789", "jane@example.org", "00:1A:79:AB:CD:EF", "MIIEvQIBADANBg"}
	lines := []string{
		`source failed: Get "http://alice:hunter2pw@provider.example:8080/live/alice/bobpass/12.ts?token=s3cr3tTok": EOF`,
		`viewer refused path=/live/alice/bobpass/55.m3u8 reason=expired`,
		`request /alice/bobpass/77.ts from 203.0.113.9`,
		`password=hunter2pw user=alice token: s3cr3tTok`,
		`{"api_key":"s3cr3tTok","username":"alice","stream_key": "hunter2pw"}`,
		`Authorization: Bearer s3cr3tTok.abcdef`,
		`key AKIAabcdefghijklmnopqrstuvwxyz0123456789 loaded`,
		`mail to jane@example.org failed`,
		`box 00:1A:79:AB:CD:EF signed in`,
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBg\n-----END PRIVATE KEY-----",
		`get.php?username=alice&password=bobpass&type=m3u`,
		`Cookie: session=hunter2pw; other=1`,
	}
	for _, l := range lines {
		out := Scrub(l)
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("Scrub(%q) = %q: still has %q", l, out, s)
			}
		}
	}
	if out := Scrub(`source failed: http://provider.example:8080/x/y`); !strings.Contains(out, "http://provider.example:8080") {
		t.Errorf("the host of a source is kept: %q", out)
	}
	if out := Scrub("channel c12 running on source 1 after 3 failures at 12:30:05"); out != "channel c12 running on source 1 after 3 failures at 12:30:05" {
		t.Errorf("a harmless line changed: %q", out)
	}
	if out := Scrub(strings.Repeat("a b ", 2000)); len(out) > MaxLine+4 {
		t.Errorf("a long line is cut: %d bytes", len(out))
	}
}

func TestAddresses(t *testing.T) {
	in := "viewer 203.0.113.9 and [2001:db8::1]:443 at 12:30:05 version 2.1.0"
	out := Hidden(in)
	if strings.Contains(out, "203.0.113.9") || strings.Contains(out, "2001:db8::1") {
		t.Errorf("addresses stay: %q", out)
	}
	if !strings.Contains(out, "12:30:05") || !strings.Contains(out, "2.1.0") {
		t.Errorf("a time or a version was taken for an address: %q", out)
	}
	n := 0
	Addresses(in, func(netip.Addr) string { n++; return "x" })
	if n != 2 {
		t.Errorf("addresses found: %d, want 2", n)
	}
}

// Words that only look like the name of access data stay, and a value's
// name is not taken for a part of a key.
func TestScrubKeepsPlainWords(t *testing.T) {
	for in, want := range map[string]string{
		"Restore test passed: 30 lines, 5 channels":   "Restore test passed: 30 lines, 5 channels",
		"made msg_key=log.backup_made":                "made msg_key=log.backup_made",
		"name=backup-20300102-030200-auto.archive":    "name=backup-20300102-030200-auto.archive",
		"keyframes=250 users: 12":                     "keyframes=250 users: 12",
		"password: hunter22 passwd=x1 api_key=abc":    "password: [removed] passwd=[removed] api_key=[removed]",
		"id=0123456789abcdef0123456789abcdef01234567": "id=[removed]",
	} {
		if got := Scrub(in); got != want {
			t.Errorf("%q\n got  %q\n want %q", in, got, want)
		}
	}
}

func TestNames(t *testing.T) {
	text := MarkNames("Line anna refused from 192.0.2.1: anna is expired (by al)", "anna", "al")
	if got := Names(text, nil); got != "Line anna refused from 192.0.2.1: anna is expired (by al)" {
		t.Errorf("shown: %q", got)
	}
	if got := NoNames(text); got != "Line [name] refused from 192.0.2.1: [name] is expired (by [name])" {
		t.Errorf("hidden: %q", got)
	}
	if got := Scrub(text); Names(got, nil) != "Line anna refused from 192.0.2.1: anna is expired (by al)" {
		t.Errorf("scrubbed: %q", got)
	}
	// a text cut inside a name hides its rest
	cut := text[:len("Line ")+len(Mark)+2]
	if got := NoNames(cut); got != "Line [name]" {
		t.Errorf("cut: %q", got)
	}
	if got := Names("no marks", func(string) string { return "x" }); got != "no marks" {
		t.Errorf("%q", got)
	}
}
