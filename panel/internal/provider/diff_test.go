package provider

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func entry(name, group, url string) store.ImportEntry {
	return store.ImportEntry{Name: name, Group: group, URL: url}
}

func TestCompare(t *testing.T) {
	prev := Snapshot([]store.ImportEntry{
		entry("DE: Demo One", "DE", "http://x/1"),
		entry("DE: Demo Two", "DE", "http://x/2"),
		entry("DE: Demo Three", "DE", "http://x/3"),
		entry("DE: Demo Four", "DE", "http://x/4"),
		entry("DE: Demo Four", "DE", "http://x/4"), // repeated URL counts once
	})
	cur := Snapshot([]store.ImportEntry{
		entry("DE: Demo One HD", "DE", "http://x/1"), // renamed
		entry("DE: Demo Two", "DE", "http://x/2"),    // unchanged
		entry("DE: Demo Three", "DE", "http://x/30"), // URL changed
		entry("DE: Demo Five", "DE", "http://x/5"),   // new
	})
	d := Compare(prev, cur)
	if d.AddedCount != 1 || d.RemovedCount != 1 || d.RenamedCount != 1 || d.URLChangedCount != 1 {
		t.Fatalf("counts %+v", d)
	}
	if d.Added[0].Name != "DE: Demo Five" || d.Removed[0].Name != "DE: Demo Four" || d.Renamed[0].To != "DE: Demo One HD" || d.URLChanged[0].Name != "DE: Demo Three" {
		t.Fatalf("names %+v", d)
	}
	if d.URLChanged[0].Key != EntryKey("http://x/30") {
		t.Fatal("URL change should point at the new entry")
	}
	if !Compare(cur, cur).Empty() {
		t.Fatal("same playlist is not empty")
	}
}

func TestCompareKeepsFiftyNames(t *testing.T) {
	var cur []store.ImportEntry
	for i := 0; i < 120; i++ {
		cur = append(cur, entry("Ch "+string(rune('A'+i%26))+string(rune('a'+i/26)), "G", "http://x/"+string(rune('0'+i%10))+string(rune('a'+i/10))))
	}
	d := Compare(nil, Snapshot(cur))
	if d.AddedCount != 120 || len(d.Added) != diffNames {
		t.Fatalf("added %d, names %d", d.AddedCount, len(d.Added))
	}
}
