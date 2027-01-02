package ingest

import (
	"testing"
	"time"
)

// A publisher with the channel's key: sound for 2.2 s, then pictures.
func TestRTMPSoundThenPictures(t *testing.T) {
	s := testServer(t, rtmpEntry())
	k := rtmpDial(t, s.Addr(RTMP))
	if code := k.publish("live", testKey); code != "NetStream.Publish.Start" {
		t.Fatal(code)
	}
	go func() { _, _ = collect(t, s, "c1", 6*time.Second) }()
	_, _ = k.c.Write(chunked(0, 5, 128, 8, 1, 0, []byte{0xAF, 0, 0x11, 0x90}))
	for i := uint32(0); i < 110; i++ {
		_, _ = k.c.Write(chunked(0, 5, 128, 8, 1, i*21, []byte{0xAF, 1, 1, 2, 3}))
		time.Sleep(21 * time.Millisecond)
	}
	_, _ = k.c.Write(chunked(0, 4, 128, 9, 1, 2400, avcConfig()))
	_, _ = k.c.Write(chunked(0, 4, 128, 9, 1, 2400, frame(true, 0, 64)))
	time.Sleep(time.Second)
	if !stateOf(s, "c1").Receiving {
		t.Error("the encoder was cut off when its picture came after the sound")
	}
}
