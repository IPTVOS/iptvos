package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlunkSend(t *testing.T) {
	var got map[string]any
	var auth, idem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/send" {
			http.NotFound(w, r)
			return
		}
		auth, idem = r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"success":true,"data":{"emails":[{"contact":{"id":"c1","email":"a@b.test"},"email":"em_1","status":"queued"}],"timestamp":"x"}}`))
	}))
	defer srv.Close()
	m := New(Config{Provider: "plunk", APIKey: "sk_test", From: "IPTVOS <no-reply@mail.iptv-os.test>", Host: srv.URL})
	if !m.Enabled() {
		t.Fatal("not enabled")
	}
	var logged string
	m.SetHooks(Hooks{After: func(_ context.Context, _ Message, id string) { logged = id }})
	id, err := m.SendID(context.Background(), Message{To: "A <a@b.test>", Subject: "Hi", Text: "x < y", FromName: "Panel One", ReplyTo: "help@panel.test", Unsubscribe: "https://u.test/x"})
	if err != nil || id != "em_1" || logged != "em_1" {
		t.Fatalf("id %q logged %q err %v", id, logged, err)
	}
	if auth != "Bearer sk_test" || idem != "" {
		t.Fatalf("auth %q idem %q", auth, idem)
	}
	from := got["from"].(map[string]any)
	if got["to"] != "a@b.test" || from["email"] != "no-reply@mail.iptv-os.test" || from["name"] != "Panel One" || got["reply"] != "help@panel.test" {
		t.Fatalf("body %v", got)
	}
	if b := got["body"].(string); b != `<pre style="font-family:inherit;white-space:pre-wrap">x &lt; y</pre>` {
		t.Fatalf("body %q", b)
	}
	if h := got["headers"].(map[string]any); h["List-Unsubscribe"] != "<https://u.test/x>" {
		t.Fatalf("headers %v", h)
	}
	// the batch: one request each, keyed per message
	ids, err := m.SendBatch(context.Background(), []Message{{To: "a@b.test", Subject: "s", Text: "t"}}, "k")
	if err != nil || len(ids) != 1 || ids[0] != "em_1" || idem != "k-0" {
		t.Fatalf("batch %v %v %q", ids, err, idem)
	}
	// Before refuses
	no := errors.New("suppressed")
	m.SetHooks(Hooks{Before: func(context.Context, Message) error { return no }})
	if _, err := m.SendID(context.Background(), Message{To: "a@b.test", Subject: "s", Text: "t"}); !errors.Is(err, no) {
		t.Fatalf("before: %v", err)
	}
}

func TestPlunkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":"VALIDATION_ERROR","message":"domain not verified"}}`))
	}))
	defer srv.Close()
	err := SendWith(context.Background(), Config{Provider: "plunk", APIKey: "sk_x", From: "a@b.test", Host: srv.URL}, Message{To: "c@d.test", Subject: "s", Text: "t"})
	if err == nil || err.Error() != "Plunk: domain not verified (400)" {
		t.Fatalf("err %v", err)
	}
	// a 422 names the fields
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"success":false,"error":{"code":"VALIDATION_ERROR","message":"Request validation failed","errors":[{"field":"subject","message":"Subject contains invalid characters","code":"invalid_string"}]}}`))
	}))
	defer srv2.Close()
	err = SendWith(context.Background(), Config{Provider: "plunk", APIKey: "sk_x", From: "a@b.test", Host: srv2.URL}, Message{To: "c@d.test", Subject: "s", Text: "t"})
	if err == nil || err.Error() != "Plunk: Request validation failed: subject Subject contains invalid characters (422)" {
		t.Fatalf("err %v", err)
	}
}

// A multi-line subject (the channel report) goes out as its first line – a line
// break in the subject is refused by Plunk and corrupts SMTP headers.
func TestSubjectOneLine(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"success":true,"data":{"emails":[{"email":"em_1","status":"queued"}]}}`))
	}))
	defer srv.Close()
	m := New(Config{Provider: "plunk", APIKey: "sk_x", From: "a@b.test", Host: srv.URL})
	if err := m.Send(context.Background(), Message{To: "c@d.test", Subject: " Channel report: 3 channels\r\n- one\n- two", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	if got["subject"] != "Channel report: 3 channels" {
		t.Fatalf("subject %q", got["subject"])
	}
	if s := Subject("a\tb\x00c"); s != "a b c" {
		t.Fatalf("control chars: %q", s)
	}
	if s := Subject(strings.Repeat("x", 600)); len([]rune(s)) != maxSubject || !strings.HasSuffix(s, "…") {
		t.Fatalf("long: %d", len([]rune(s)))
	}
}
