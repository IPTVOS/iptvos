package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestWebhookErrorText: an error that is a text of the panel reaches a
// webhook as that text; any other stays word for word.
func TestWebhookErrorText(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Message string
		Args    map[string]string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { _ = json.NewDecoder(r.Body).Decode(&got) }))
	defer srv.Close()
	s := &Service{b: b, client: srv.Client(), serverName: func() string { return "DEMO" }}
	for in, want := range map[string]string{"admin.bks_reason_space": b.T("en", "admin.bks_reason_space"), "connection refused": "connection refused"} {
		ev := Event{Type: TypeHealth, Level: LevelWarning, Key: "notify.health_backup", Args: map[string]string{"error": in, "n": "2"}}
		if err := s.sendWebhook(context.Background(), Config{URL: srv.URL}, s.render(ev, 0), ev); err != nil {
			t.Fatal(err)
		}
		if got.Args["error"] != want || got.Args["n"] != "2" || ev.Args["error"] != in {
			t.Errorf("%s: %+v (event %v)", in, got, ev.Args)
		}
	}
}
