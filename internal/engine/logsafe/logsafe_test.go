package logsafe

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func TestErrorsKeepTheHostOnly(t *testing.T) {
	var out strings.Builder
	log := New(&out).With("worker", "w1")
	get := &url.Error{Op: "Get", URL: "http://src.example.com:8080/live/u1/HIDE/7.ts?token=HIDE", Err: errors.New("EOF")}
	log.Info("source ended", "err", get, "source", 1)
	log.Info("source ended", "err", fmt.Errorf("second try: %w", &url.Error{Op: "Get", URL: "rtsp://u1:HIDE@cam.example.com/x", Err: errors.New("refused")}))
	log.Info("import failed", "err", "open http://src.example.com/HIDE: EOF")
	log.Info("no error", "err", nil, "address", "http://127.0.0.1:80/status")
	s := out.String()
	if strings.Contains(s, "HIDE") {
		t.Errorf("a login in the log:\n%s", s)
	}
	for _, want := range []string{`Get \"http://src.example.com:8080\": EOF`, "rtsp://cam.example.com", `"source":1`, `"worker":"w1"`, `"err":null`, "http://127.0.0.1:80/status"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %s in:\n%s", want, s)
		}
	}
}
