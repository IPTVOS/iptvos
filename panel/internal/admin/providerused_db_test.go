package admin

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestImportedTitlesAreUsed: a film or episode of the library is no new or
// unused entry of its provider's playlist, as a channel's source is none.
func TestImportedTitlesAreUsed(t *testing.T) {
	r := newVODRig(t)
	films := "DE | Films $T"
	old := films + " ; Quiet Valley (2018) ; http://one.example/movie/u/p/$T1.mkv"
	r.list(old)
	r.reload()
	r.list(old, films+" ; Harbour Lights (2020) ; http://one.example/movie/u/p/$T2.mkv", films+" ; Winter Ferry (2022) ; http://one.example/movie/u/p/$T3.mkv")
	r.reload()
	fresh := func() int {
		t.Helper()
		w := httptest.NewRecorder()
		r.listProviders(w, httptest.NewRequest("GET", "/", nil))
		var list []struct {
			ID  int64 `json:"id"`
			New int   `json:"new_unimported"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.ID == r.provider.ID {
				return p.New
			}
		}
		t.Fatal("no provider")
		return 0
	}
	entries := func(filter string) (names []string, used []string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/?filter="+filter, nil)
		req.SetPathValue("id", strconv.FormatInt(r.provider.ID, 10))
		w := httptest.NewRecorder()
		r.providerEntries(w, req)
		var out struct {
			Entries []entryView `json:"entries"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		for _, e := range out.Entries {
			names = append(names, e.Name)
			for _, u := range e.UsedBy {
				used = append(used, u.Name)
			}
		}
		return names, used
	}
	if n := fresh(); n != 2 {
		t.Fatalf("before the import: %d new", n)
	}
	r.importAll(nil, films)
	if n := fresh(); n != 0 {
		t.Errorf("after the import: %d new", n)
	}
	if n, _ := entries("unused"); len(n) != 0 {
		t.Errorf("unused: %v", n)
	}
	if n, used := entries("used"); len(n) != 3 || strings.Join(used, ", ") != "Quiet Valley, Harbour Lights, Winter Ferry" {
		t.Errorf("used: %v by %v", n, used)
	}
}
