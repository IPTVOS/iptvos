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
