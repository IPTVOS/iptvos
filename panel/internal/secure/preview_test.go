package secure

import (
	"strings"
	"testing"
	"time"
)

func TestPreviews(t *testing.T) {
	key, _ := PreviewKey("0123456789abcdef-secret")
	p, err := NewPreviews(key)
	if err != nil {
		t.Fatal(err)
	}
	tok := p.Issue("bbc-one|hd", 3, time.Minute)
	if !strings.HasPrefix(tok, PreviewPrefix) {
		t.Fatal("prefix missing")
	}
	if slug, ok := p.Resolve(tok); !ok || slug != "bbc-one|hd" {
		t.Fatalf("got %q %v", slug, ok)
	}
	if _, ok := p.Resolve(p.Issue("x", 3, -time.Second)); ok {
		t.Fatal("expired token accepted")
	}
	other, _ := PreviewKey("another-secret-0123456789")
	q, _ := NewPreviews(other)
	if _, ok := q.Resolve(tok); ok {
		t.Fatal("token of another key accepted")
	}
	if _, ok := p.Resolve(tok[:len(tok)-2] + "AA"); ok {
		t.Fatal("forged signature accepted")
	}
	var none *Previews
	if _, ok := none.Resolve(tok); ok {
		t.Fatal("nil previews accepted a token")
	}
}
