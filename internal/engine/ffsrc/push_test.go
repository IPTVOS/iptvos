package ffsrc

import "testing"

func TestCheckPush(t *testing.T) {
	for u, ok := range map[string]bool{"rtmp://live.example.test/app/key": true, "rtmps://live.example.test:443/app/key?x=1": true, "srt://in.example.test:9000?streamid=a": true,
		"rtmp://live.example.test": false, "srt://in.example.test": false, "http://example.test/x": false, "file:///etc/passwd": false, "rtmp://a b/c": false, "": false} {
		if got := CheckPush(u) == nil; got != ok {
			t.Errorf("%q: %v", u, got)
		}
	}
}

func TestPushErrorHidesTheKey(t *testing.T) {
	got := pushError("[rtmp @ 0x55aa] Server error: stream key abcd-1234 is not valid\n[out#0 @ 0x1] Error opening output rtmp://live.example.test/app/abcd-1234: x\n",
		"rtmp://live.example.test/app/abcd-1234?token=hush").Error()
	if got != "Server error: stream key … is not valid" {
		t.Errorf("%q", got)
	}
	if got := pushError("", "srt://in.example.test:9000").Error(); got != "the platform ended the connection" {
		t.Errorf("%q", got)
	}
}
