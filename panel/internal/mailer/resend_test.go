package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResend(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		if got["subject"] == "fail" {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"name":"validation_error","message":"The from domain is not verified"}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"x"}`))
	}))
	defer srv.Close()
	resendURL = srv.URL
	cfg := Config{Provider: "resend", APIKey: "re_test", From: "IPTVOS <admin@iptv-os.com>"}
	m := New(cfg)
	if !m.Enabled() {
		t.Fatal("resend with a key and a sender is enabled")
	}
	if err := m.Send(context.Background(), Message{To: "a@b.example", Subject: "hi", Text: "x", Unsubscribe: "https://iptv-os.com/u"}); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer re_test" || got["from"] != `"IPTVOS" <admin@iptv-os.com>` && got["from"] != "IPTVOS <admin@iptv-os.com>" {
		t.Fatalf("auth %q from %v", auth, got["from"])
	}
	if h, _ := got["headers"].(map[string]any); h["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("headers %v", got["headers"])
	}
	if err := m.Send(context.Background(), Message{To: "a@b.example", Subject: "fail", Text: "x"}); err == nil || err.Error() != "Resend: The from domain is not verified (422)" {
		t.Fatalf("error %v", err)
	}
}

func TestResendBatch(t *testing.T) {
	var got []map[string]any
	var path, idem string
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		path, idem = r.URL.Path, r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"data":[{"id":"a1"},{"id":"a2"}]}`))
	}))
	defer srv.Close()
	resendURL = srv.URL + "/emails"
	m := New(Config{Provider: "resend", APIKey: "re_test", From: "IPTVOS <admin@iptv-os.com>"})
	msgs := []Message{{To: "a@b.example", Subject: "s", Text: "x", Tags: map[string]string{"campaign": "7"}, From: "IPTVOS News <news@iptv-os.com>"}, {To: "c@d.example", Subject: "s", Text: "y"}}
	_, err := m.SendBatch(context.Background(), msgs, "c7-0")
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter.Seconds() != 2 {
		t.Fatalf("want a rate limit error, got %v", err)
	}
	ids, err := m.SendBatch(context.Background(), msgs, "c7-0")
	if err != nil || len(ids) != 2 || ids[1] != "a2" {
		t.Fatalf("ids %v err %v", ids, err)
	}
	if path != "/emails/batch" || idem != "c7-0" || len(got) != 2 || got[0]["from"] == got[1]["from"] {
		t.Fatalf("path %s idem %s got %v", path, idem, got)
	}
	if tags, _ := got[0]["tags"].([]any); len(tags) != 1 {
		t.Fatalf("tags %v", got[0]["tags"])
	}
}
