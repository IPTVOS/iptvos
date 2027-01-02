package channel

import (
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// What a source is read with may change while it plays; what is read may not.
func TestSameSource(t *testing.T) {
	was := source.Spec{URL: "http://src.example/1.ts"}
	now := source.Spec{URL: was.URL, UserAgent: "Player/2", Cookie: "a=1", Headers: map[string]string{"X": "y"}, Proxy: "http://proxy.example:3128"}
	if !SameSource(was, now) || !SameSource(now, was) {
		t.Error("another user agent, cookie, header or proxy made it another source")
	}
	now.URL += "?x"
	if SameSource(was, now) {
		t.Error("another address is the same source")
	}
}

// A 24/7 channel's list that changed is the same source while it has the
// same key: it is followed, not started anew. Without a key it is another.
func TestSameSourceKeyedList(t *testing.T) {
	list := func(key string, files ...string) source.Spec {
		pl := &source.Playout{Key: key}
		for _, f := range files {
			pl.Files = append(pl.Files, source.PlayoutFile{VOD: f})
		}
		return source.Spec{URL: "playout:", Playout: pl}
	}
	if !SameSource(list("7", "a", "b"), list("7", "a", "c")) {
		t.Error("a changed list under the same key is another source")
	}
	if SameSource(list("7", "a", "b"), list("8", "a", "b")) {
		t.Error("another channel's list is the same source")
	}
	if SameSource(list("", "a", "b"), list("", "a", "c")) {
		t.Error("a changed list without a key is the same source")
	}
	if SameSource(list("7", "a"), source.Spec{URL: "http://src.example/1.ts"}) {
		t.Error("a list and an address are the same source")
	}
}
