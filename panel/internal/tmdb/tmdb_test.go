package tmdb

import (
	"errors"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	err := errors.New(`Get "https://api.themoviedb.org/3/find/tt1?api_key=secret123&x=y": dial tcp: timeout`)
	got := redact(err, "secret123")
	if strings.Contains(got.Error(), "secret123") || !strings.Contains(got.Error(), "api_key=***") {
		t.Errorf("key not redacted: %s", got)
	}
	if redact(nil, "k") != nil {
		t.Error("nil error must stay nil")
	}
	if redact(err, "") != err {
		t.Error("without a key the error must be returned as is")
	}
}

func TestCloseTwice(t *testing.T) {
	c := New("k", 5)
	c.Close()
	c.Close() // must not panic
}
