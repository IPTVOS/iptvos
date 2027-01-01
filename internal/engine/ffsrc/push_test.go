package ffsrc

import (
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

func TestCheckPush(t *testing.T) {
	for u, ok := range map[string]bool{"rtmp://live.example.test/app/key": true, "rtmps://live.example.test:443/app/key?x=1": true, "srt://in.example.test:9000?streamid=a": false,
		"rtmp://live.example.test": false, "http://example.test/x": false, "file:///etc/passwd": false, "rtmp://a b/c": false, "": false} {
		if got := CheckPush(u) == nil; got != ok {
			t.Errorf("%q: %v", u, got)
		}
	}
}

func TestPushErrorHidesTheKey(t *testing.T) {
	const at = "rtmp://live.example.test/app/"
	long := strings.Repeat("x", tailSize)
	for _, c := range []struct {
		stderr, target, want string
		sending              bool
	}{
		{"[rtmp @ 0x55aa] Server error: stream key abcd-1234 is not valid\n[out#0 @ 0x1] Error opening output rtmp://live.example.test/app/abcd-1234: x\n", at + "abcd-1234?token=hush", "Server error: stream key … is not valid", false},
		{"", at + "k", "the platform ended the connection", false},
		{"stream ab%2Bcd-secret denied", at + "ab%2Bcd-secret", "stream … denied", false},
		{"stream ab+cd-secret denied", at + "ab%2Bcd-secret", "stream … denied", false},
		{"no stream some#rest-secret, only rest-secret", at + "some#rest-secret", "no stream …, only …", false},
		{"bad 'it's-secret'", at + "it's-secret", "bad '…'", false},
		{long + "-secret-key: Input/output error\nError writing trailer: Broken pipe", at + "very-secret-key", "Error writing trailer: Broken pipe", false},
		{"[mp2 @ 0x1] Header missing\n[aist#0:1 @ 0x2] Error submitting packet to decoder: x\nav_interleaved_write_frame(): Broken pipe\nError writing trailer", at + "key1", "av_interleaved_write_frame(): Broken pipe", true},
		{"Tag [2][0][0][0] incompatible with output codec id '2' ([0][0][0][0])\nCould not write header", at + "key1", "the picture has a codec that cannot be sent over RTMP", false},
	} {
		if got := pushError(c.stderr, c.target, c.sending).Error(); got != c.want {
			t.Errorf("got  %q\nwant %q", got, c.want)
		}
	}
}

func TestCodecWatch(t *testing.T) {
	table := func(streams ...ts.Stream) []byte {
		out := make([]byte, 2*ts.PacketSize)
		ts.BuildPAT(out, 1, 0x1000, 0, 0)
		if !ts.BuildPMT(out[ts.PacketSize:], 0x1000, ts.PMT{Program: 1, PCRPID: 0x100, Streams: streams}, 0, 0) {
			t.Fatal("no PMT")
		}
		return out
	}
	video, mp2 := ts.Stream{Type: 0x1B, PID: 0x100}, ts.Stream{Type: 0x03, PID: 0x101}
	german := mp2
	german.Info = []byte{0x0A, 4, 'd', 'e', 'u', 0}
	ac3 := ts.Stream{Type: 0x06, PID: 0x101, Info: []byte{0x6A, 1, 0}}
	var w codecWatch
	for i, c := range []struct {
		b       []byte
		changed bool
	}{{table(video, mp2), false}, {table(video, mp2), false}, {table(video, german), false}, {table(video, ac3), true}} {
		if got := w.changed(c.b); got != c.changed {
			t.Errorf("table %d: changed %v", i, got)
		}
	}
}
