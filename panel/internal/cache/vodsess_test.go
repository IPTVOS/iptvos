package cache

import "testing"

func TestVODMember(t *testing.T) {
	s := VODSession{Tag: "a1b2c3d4e5f60718", IP: "203.0.113.7"}
	m := s.Member()
	if m != "vod-a1b2c3d4e5f60718|203.0.113.7" {
		t.Fatalf("member %q", m)
	}
	if got := VODTagOf(m); got != s.Tag {
		t.Fatalf("tag of member: %q", got)
	}
	if got := VODTagOf("vod-a1b2c3d4e5f60718"); got != s.Tag { // as AddConnection's replaced list has it
		t.Fatalf("tag without ip: %q", got)
	}
	for _, live := range []string{"3f2a|203.0.113.7", "ts-abc|::1", "ip|203.0.113.7", ""} {
		if VODTagOf(live) != "" {
			t.Fatalf("%q taken for a VOD session", live)
		}
	}
}
