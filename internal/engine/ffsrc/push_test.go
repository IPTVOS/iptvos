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
