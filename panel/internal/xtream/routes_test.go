package xtream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/web"
)

// Conflicting ServeMux patterns panic at start-up: register the public
// routes of the player API, the pages and payments on one mux.
func TestRoutesRegister(t *testing.T) {
	mux := http.NewServeMux()
	(&Handler{}).Register(mux)
	web.Register(mux)
	(&billing.Service{}).Register(mux, nil)
}

func TestM3UNameCannotAddLines(t *testing.T) {
	in := "Ch\r\nA #EXTINF:-1,Evil"
	if got := m3uName(in); strings.ContainsAny(got, "\r\n ") {
		t.Fatalf("m3uName(%q) = %q", in, got)
	}
	if got := m3uAttr(`Say "hi"` + "\n"); strings.ContainsAny(got, "\"\n") {
		t.Fatalf("m3uAttr = %q", got)
	}
}
