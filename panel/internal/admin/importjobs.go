package admin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

//	POST /api/admin/import/jobs/preview  (body of /import/preview)  → 202 {id}
//	POST /api/admin/import/jobs/run      (body of /import)          → 202 {id}
//	GET  /api/admin/import/jobs/{id}     → {state: running | done, phase, status, result}
//
// A playlist download may take ten minutes and a large import several more –
// longer than a browser or proxy keeps a request open. A job runs the same
// handler in the background, detached from the request; the review polls it.
// result is what the handler answered (status its HTTP status). A finished
// job is handed out only to the team member who started it and dropped
// jobGrace after it was first handed out (a preview of a large playlist is
// large; a lost answer can still be asked for again); one nobody asks for
// goes after jobTTL.
//
// Lock order: importJobs.mu before importJob.mu, never the other way round.

const (
	jobTTL      = 10 * time.Minute
	jobGrace    = time.Minute
	maxJobsBusy = 2 // imports running at once (each holds a whole playlist in memory)
)

// Phases a job reports.
const (
	phaseDownload = "download" // fetching the playlist
	phaseReview   = "review"   // grouping it and finding duplicates
	phaseStore    = "store"    // writing the channels
	phaseSeries   = "series"   // writing the series
	phaseRead     = "read"     // reading an uploaded backup (XUI importer)
)

type importJob struct {
	mu       sync.Mutex
	admin    int64
	phase    string
	done     bool
	status   int
	result   json.RawMessage
	finished time.Time
	handed   time.Time // first handed out (zero: not yet)
}

// expired: finished and not asked for within jobTTL, or handed out jobGrace ago.
func (j *importJob) expired(now time.Time) bool {
	return j.done && (now.Sub(j.finished) > jobTTL || !j.handed.IsZero() && now.Sub(j.handed) > jobGrace)
}

type importJobs struct {
	mu   sync.Mutex
	jobs map[string]*importJob
}

var jobs = &importJobs{jobs: map[string]*importJob{}}

type jobKey struct{}

// importPhase tells the job running this request (if any) what it does now.
func importPhase(ctx context.Context, phase string) {
	if j, ok := ctx.Value(jobKey{}).(*importJob); ok {
		j.mu.Lock()
		j.phase = phase
		j.mu.Unlock()
	}
}

// sweep drops expired jobs and counts the running ones; js.mu is held.
func (js *importJobs) sweep() (busy int) {
	now := time.Now()
	for id, j := range js.jobs {
		j.mu.Lock()
		if j.expired(now) {
			delete(js.jobs, id)
		} else if !j.done {
			busy++
		}
		j.mu.Unlock()
	}
	return busy
}

// start registers a job unless too many run; it drops expired ones.
func (js *importJobs) start(admin int64) (string, *importJob, bool) {
	js.mu.Lock()
	defer js.mu.Unlock()
	busy := js.sweep()
	if busy >= maxJobsBusy {
		return "", nil, false
	}
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	id := hex.EncodeToString(raw[:])
	j := &importJob{admin: admin}
	js.jobs[id] = j
	return id, j, true
}

func (js *importJobs) get(id string) *importJob {
	js.mu.Lock()
	defer js.mu.Unlock()
	return js.jobs[id]
}

func (js *importJobs) drop(id string) {
	js.mu.Lock()
	defer js.mu.Unlock()
	delete(js.jobs, id)
}

func (js *importJobs) clean() {
	js.mu.Lock()
	defer js.mu.Unlock()
	js.sweep()
}

// jobRecorder keeps what a handler answers.
type jobRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *jobRecorder) Header() http.Header { return r.header }

func (r *jobRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}

func (r *jobRecorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// importJob runs next as a background job (see the top of the file).
func (h *Handler) importJob(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			h.badRequest(w, r, "request too large")
			return
		}
		admin := adminID(r)
		id, j, ok := jobs.start(admin)
		if !ok {
			httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.bad_request", "detail", "another import is running – try again when it is done")
			return
		}
		// the job outlives the request: same sign-in and language, no cancel
		ctx := context.WithValue(context.WithoutCancel(r.Context()), jobKey{}, j)
		jr := r.Clone(ctx)
		jr.Body = io.NopCloser(bytes.NewReader(body))
		jr.ContentLength = int64(len(body))
		go func() {
			rec := &jobRecorder{header: http.Header{}}
			defer func() {
				p := recover()
				j.mu.Lock()
				defer j.mu.Unlock()
				j.status, j.result = rec.status, json.RawMessage(rec.body.Bytes())
				if p != nil || j.status == 0 || !json.Valid(j.result) {
					h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", "import job ended without an answer")
					fb := &jobRecorder{header: http.Header{}}
					httpx.Error(fb, jr, h.b, http.StatusInternalServerError, "error.internal")
					j.status, j.result = fb.status, json.RawMessage(fb.body.Bytes())
				}
				j.done, j.finished = true, time.Now()
			}()
			next(rec, jr)
		}()
		httpx.JSON(w, http.StatusAccepted, map[string]string{"id": id})
	}
}

func (h *Handler) importJobStatus(w http.ResponseWriter, r *http.Request) {
	jobs.clean()
	id := r.PathValue("id")
	j := jobs.get(id)
	if j == nil || j.admin != adminID(r) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	// read under j.mu, then let go of it: jobs.mu comes before j.mu
	j.mu.Lock()
	done, phase, status, result := j.done, j.phase, j.status, j.result
	if done && j.handed.IsZero() {
		j.handed = time.Now()
	}
	j.mu.Unlock()
	if !done {
		httpx.JSON(w, http.StatusOK, map[string]any{"state": "running", "phase": phase})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"state": "done", "status": status, "result": result})
}
