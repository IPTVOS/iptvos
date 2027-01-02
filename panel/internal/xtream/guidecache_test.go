package xtream

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

// TestGuideVariants: of one guide only a few documents in lines' own
// languages are kept and one is made at a time; a line that would be one too
// many is told at once to take the document for everybody, and waits for
// nothing.
func TestGuideVariants(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		c := newGuideCache(dir)
		c.free = func(string) uint64 { return 8 << 30 }
		key := func(s string) string { return strings.Repeat(s, 64) }
		text := func(s string) func(context.Context, io.Writer) error {
			return func(_ context.Context, w io.Writer) error { _, err := io.WriteString(w, s); return err }
		}
		get := func(k, of string, render func(context.Context, io.Writer) error) error {
			d, err := c.open(context.Background(), key(k), of, render)
			if err == nil {
				d.Close()
			}
			return err
		}
		common := key("0")
		// while one variant is made, a second language is not made beside it
		started, finish := make(chan struct{}), make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- get("a", common, func(ctx context.Context, w io.Writer) error {
				close(started)
				<-finish
				return text("a")(ctx, w)
			})
		}()
		<-started
		if err := get("b", common, text("b")); !errors.Is(err, errGuideVariant) {
			t.Fatalf("a second variant while the first is made: %v", err)
		}
		if dir != "" { // the document for everybody is made meanwhile (in memory one at a time)
			if err := get("0", "", text("0")); err != nil {
				t.Fatal(err)
			}
		}
		waits := make(chan error, 1)
		go func() { waits <- get("a", common, text("never")) }() // the same language: waits for the one made
		close(finish)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := <-waits; err != nil {
			t.Fatal(err)
		}
		// as many as are kept, then no more
		if err := get("b", common, text("b")); err != nil {
			t.Fatalf("the second variant: %v", err)
		}
		if err := get("c", common, text("c")); !errors.Is(err, errGuideVariant) {
			t.Fatalf("a third variant: %v", err)
		}
		if err := get("a", common, text("never")); err != nil {
			t.Fatalf("a variant that is there: %v", err)
		}
		// another guide has its own
		if err := get("d", key("9"), text("d")); err != nil {
			t.Fatalf("a variant of another guide: %v", err)
		}
		c.mu.Lock()
		if len(c.making) != 0 {
			t.Errorf("still in the making: %v", c.making)
		}
		c.mu.Unlock()
	}
}
