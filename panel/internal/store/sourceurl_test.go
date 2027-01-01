package store

import "testing"

// TestSourceURLError: the editor and the importers take exactly the sources
// the 2.0 engine reads (source.Spec.Validate).
func TestSourceURLError(t *testing.T) {
	for _, u := range []string{"http://h/a.ts", "https://h/a.m3u8", "https://h/a.mp4", "rtsp://h/a", "rtsps://h/a",
		"rtmp://h/app/key", "rtmps://h/app/key", "srt://h:9000?streamid=x", "udp://239.1.1.1:5000", "udp://@239.1.1.1:5000?iface=eth1",
		"udp://:5000", "rtp://239.1.1.1:5000", "udp://@239.1.1.1:5000?pkt_size=1316&overrun_nonfatal=1"} {
		if err := SourceURLError(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"", "ftp://h/a", "file:///etc/passwd", "pipe:0", "playout:x", "http:///a", "srt://h",
		"udp://example.com:5000", "rtp://example.com:5000", "udp://239.1.1.1", "udp://239.1.1.1:5000?foo=1", "rtmp://"} {
		if err := SourceURLError(u); err == nil {
			t.Errorf("%s: accepted", u)
		}
	}
}
