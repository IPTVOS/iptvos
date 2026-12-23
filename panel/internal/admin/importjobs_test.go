package admin

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

// TestImportJob: the handler runs after the request has ended, reports its
// phase, and its answer (also an error) is kept for the status call.
func TestImportJob(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{b: b, log: i18n.NewLogger(b, "en", slog.Default())}
	release := make(chan struct{})
	slow := func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		importPhase(r.Context(), phaseDownload)
		<-release
		if r.Context().Err() != nil {
			t.Error("the job was cancelled with its request")
		}
		if string(body) == `{"bad":true}` {
			h.badRequest(w, r, "nope")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"created":3}`))
	}
	start := func(body string) string {
		rr := httptest.NewRecorder()
		h.importJob(slow)(rr, httptest.NewRequest(http.MethodPost, "/api/admin/import/jobs/run", strings.NewReader(body)))
		if rr.Code != http.StatusAccepted {
			t.Fatalf("start: %d %s", rr.Code, rr.Body)
		}
		var out struct{ ID string }
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return out.ID
	}
	status := func(id string) map[string]any {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/import/jobs/"+id, nil)
		req.SetPathValue("id", id)
		h.importJobStatus(rr, req)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		out["code"] = float64(rr.Code)
		return out
	}
	ok, bad := start(`{}`), start(`{"bad":true}`)
	// a third import waits for one of the two
	rr := httptest.NewRecorder()
	h.importJob(slow)(rr, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{}`)))
	if rr.Code != http.StatusTooManyRequests {
		t.Errorf("third job: %d", rr.Code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for status(ok)["phase"] != phaseDownload && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s := status(ok); s["state"] != "running" || s["phase"] != phaseDownload {
		t.Fatalf("running: %v", s)
	}
	close(release)
	wait := func(id string) map[string]any {
		for time.Now().Before(deadline) {
			if s := status(id); s["state"] == "done" {
				return s
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("job did not finish")
		return nil
	}
	if s := wait(ok); s["status"] != float64(200) || s["result"].(map[string]any)["created"] != float64(3) {
		t.Errorf("done: %v", s)
	}
	if s := wait(bad); s["status"] != float64(400) || s["result"].(map[string]any)["error"] == nil {
		t.Errorf("failed job: %v", s)
	}
	// a lost answer can be asked for again, until jobGrace after the first one
	if s := status(ok); s["state"] != "done" {
		t.Errorf("asked again: %v", s)
	}
	j := jobs.get(ok)
	j.mu.Lock()
	j.handed = time.Now().Add(-2 * jobGrace)
	j.mu.Unlock()
	for _, id := range []string{"nope", ok} {
		if s := status(id); s["code"] != float64(404) {
			t.Errorf("job %s: %v", id, s)
		}
	}
	jobs.drop(bad)
}

// TestImportJobsLockOrder: starting a job while a finished one is handed out
// must not deadlock (the status call used to drop the job under its lock).
func TestImportJobsLockOrder(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{b: b, log: i18n.NewLogger(b, "en", slog.Default())}
	finish := func(j *importJob) {
		j.mu.Lock()
		j.done, j.finished, j.status, j.result = true, time.Now(), 200, json.RawMessage(`{}`)
		j.mu.Unlock()
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 { // admin 0: the test request is not signed in
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20000 {
				id, j, ok := jobs.start(0)
				if !ok {
					continue
				}
				// finished but not expired: the status call reads it under j.mu
				// while the other goroutine's start sweeps it
				finish(j)
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, "/api/admin/import/jobs/"+id, nil)
				req.SetPathValue("id", id)
				h.importJobStatus(rr, req)
				if !strings.Contains(rr.Body.String(), `"done"`) {
					t.Errorf("status: %d %s", rr.Code, rr.Body)
					return
				}
				j.mu.Lock()
				j.handed = time.Now().Add(-2 * jobGrace) // the next sweep drops it
				j.mu.Unlock()
			}
		}()
	}
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("deadlock between jobs.start and importJobStatus")
	}
	jobs.clean()
}
