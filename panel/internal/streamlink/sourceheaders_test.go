package streamlink

import (
	"reflect"
	"testing"
)

func TestSourceHeaders(t *testing.T) {
	h := map[string]string{"Cookie": "a=1", "Authorization": "Basic eA=="}
	main := "https://up.example.com/live/1.ts"
	if got := sourceHeaders(main, "https://UP.example.com/live/1b.ts", h); !reflect.DeepEqual(got, h) {
		t.Errorf("same host: %v", got)
	}
	// a backup at another provider gets none of them
	if got := sourceHeaders(main, "https://other.example.com/1.ts", h); len(got) != 0 {
		t.Errorf("other host: %v", got)
	}
	// an RTSP source on the same host: not the headers its client sets itself
	if got := sourceHeaders("rtsp://cam.example.com/a", "rtsp://cam.example.com/b", h); !reflect.DeepEqual(got, map[string]string{"Cookie": "a=1"}) {
		t.Errorf("rtsp: %v", got)
	}
}
