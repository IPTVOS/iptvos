package logsafe

import (
	"net/netip"
	"strings"
	"testing"
)

func TestScrub(t *testing.T) {
	secrets := []string{"hunter2pw", "s3cr3tTok", "alice", "bobpass", "AKIAabcdefghijklmnopqrstuvwxyz0123456789", "jane@example.org", "00:1A:79:AB:CD:EF", "MIIEvQIBADANBg"}
	lines := []string{
		`open source: Get "http://alice:hunter2pw@provider.example:8080/live/alice/bobpass/12.ts?token=s3cr3tTok": EOF`,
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
