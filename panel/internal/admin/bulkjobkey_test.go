package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestBulkJobKey: the key a browser sends with a job comes back with it, so a
// job whose start got no answer is found again; the mass edit itself does
// not see it.
func TestBulkJobKey(t *testing.T) {
	h := testHandler(t)
	var seen string
	next := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = string(b)
		_ = json.NewEncoder(w).Encode(bulkResult{OK: 1})
	}
	code, id := startBulkJob(t, h, next, `{"ids":[1],"action":"enable","key":"k-one"}`)
	if code != http.StatusAccepted {
		t.Fatal(code)
	}
	if v := waitBulkJob(t, h, id); v.Key != "k-one" || strings.Contains(seen, "key") {
		t.Errorf("key %q, the handler got %s", v.Key, seen)
	}
	rr := httptest.NewRecorder()
	h.bulkJobsOf("streams")(rr, httptest.NewRequest(http.MethodGet, "/api/admin/streams/bulk/jobs", nil))
	if !strings.Contains(rr.Body.String(), `"key":"k-one"`) {
		t.Errorf("the list: %s", rr.Body)
	}
	if code, _ := startBulkJob(t, h, next, `{"ids":[1],"action":"enable","key":"`+strings.Repeat("k", 65)+`"}`); code != http.StatusBadRequest {
		t.Errorf("a key of 65: %d", code)
	}
}
