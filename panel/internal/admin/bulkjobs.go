package admin

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Mass edits as background jobs, for selections of any size (IPT-200):
//
//	POST /api/admin/streams/bulk/jobs     (body of /streams/bulk)  → 202 {id, total}
//	POST /api/admin/lines/bulk/jobs       (body of /lines/bulk)    → 202 {id, total}
//	     key (optional, up to 64 characters): comes back with the job, so a caller whose start got no answer finds it
//	GET  /api/admin/streams/bulk/jobs     the caller's jobs (running first), so a reopened page finds a running one
//	GET  /api/admin/streams/bulk/jobs/{id}
//	     → {id, kind, action, state: running | done, total, done, ok, failed_count, failed, failed_ids, unclear_ids, error, …}
//	(the same two GETs under /lines/)
//
// A job runs the regular bulk handler on chunks of maxBulk ids, detached from
// the request (same sign-in, language and permissions), so every id is
// checked and changed exactly as by POST …/bulk. done counts the ids handled
// so far. A chunk the handler refuses as a whole (an unknown action, a
// missing value, no permission) ends the job with that error; ids it could
// not change are in failed (the first maxJobFails) and failed_count; when it
// is done, failed_ids names all ids surely not changed: those and the ones it
// did not get to. A change (or a whole chunk) that broke off without an answer
// may have been made: unclear_ids. The job goes on when the browser closes; it
// is recorded in the audit log when it
// ends. A finished job is kept bulkJobTTL.

const (
	maxBulkJob      = 200000 // ids per job
	maxBulkJobsBusy = 4      // jobs running at once (panel-wide)
	maxJobFails     = 500    // failures listed per job (all are counted)
	bulkJobTTL      = 30 * time.Minute
)

type bulkJob struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // streams | lines
	Action string `json:"action"`
	Total  int    `json:"total"`
	Key    string `json:"key,omitempty"` // the caller's own
	admin  int64
	start  time.Time
	done   atomic.Int64 // ids handled (progress)
	// messageSent: the sender's limit has counted it (bulkMessage)
	messageSent atomic.Bool
	// commandTurn: how many boxes of a command have their turn (bulkCommand);
	// withdrawn: the sender took it back, withdrawnN commands no box had taken
	commandTurn atomic.Int64
	withdrawn   atomic.Bool
	withdrawnN  atomic.Int64

	mu       sync.Mutex
	finished time.Time
	res      bulkResult
	fails    int
	undone   []int64         // every id not changed: failed, or not reached when the job stopped
	err      json.RawMessage // the handler's error answer that stopped the job
	errCode  int
}

// bulkJobView is what the status call answers.
type bulkJobView struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Action       string          `json:"action"`
	Key          string          `json:"key,omitempty"`
	State        string          `json:"state"` // running | done
	Total        int             `json:"total"`
	Done         int             `json:"done"`
	OK           int             `json:"ok"`
	FailedCount  int             `json:"failed_count"`
	Failed       []bulkFail      `json:"failed"`
	FailedIDs    []int64         `json:"failed_ids,omitempty"`  // once done: all of them, with those a stopped job did not reach
	UnclearIDs   []int64         `json:"unclear_ids,omitempty"` // once done: changes that broke off without an answer, made or not
	NeverExpires int             `json:"never_expires,omitempty"`
	NoBox        int             `json:"no_box,omitempty"`
	Withdrawn    *int64          `json:"withdrawn,omitempty"` // a mass action of commands that was taken back: how many no box had taken
	Disconnected int             `json:"disconnected,omitempty"`
	Restarting   int             `json:"restarting,omitempty"`
	Unchanged    int             `json:"unchanged,omitempty"`
	Starting     *passRef        `json:"starting,omitempty"`
	Status       int             `json:"status,omitempty"` // the HTTP status of the error
	Error        json.RawMessage `json:"error,omitempty"`  // {code, message} of the answer that stopped the job
	Started      time.Time       `json:"started"`
	Finished     *time.Time      `json:"finished,omitempty"`
}

func (j *bulkJob) view() bulkJobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := bulkJobView{ID: j.ID, Kind: j.Kind, Action: j.Action, Key: j.Key, State: "running", Total: j.Total, Done: int(j.done.Load()),
		OK: j.res.OK, FailedCount: j.fails, Failed: j.res.Failed, Disconnected: j.res.Disconnected, Restarting: j.res.Restarting,
		NeverExpires: j.res.NeverExpires, NoBox: j.res.NoBox, Unchanged: j.res.Unchanged, Starting: j.res.Starting, Started: j.start}
	if v.Failed == nil {
		v.Failed = []bulkFail{}
	}
	if j.withdrawn.Load() {
		n := j.withdrawnN.Load()
		v.Withdrawn = &n
	}
	if !j.finished.IsZero() {
		f := j.finished
		v.State, v.Finished = "done", &f
		v.Status, v.Error, v.FailedIDs, v.UnclearIDs = j.errCode, j.err, j.undone, j.res.UnclearIDs
	}
	return v
}

// add merges a chunk's result.
func (j *bulkJob) add(r bulkResult) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.res.OK += r.OK
	j.fails += len(r.Failed)
	if room := maxJobFails - len(j.res.Failed); room > 0 {
		j.res.Failed = append(j.res.Failed, r.Failed[:min(room, len(r.Failed))]...)
	}
	for _, f := range r.Failed {
		j.undone = append(j.undone, f.ID)
	}
	j.res.UnclearIDs = append(j.res.UnclearIDs, r.UnclearIDs...)
	j.res.NeverExpires += r.NeverExpires
	j.res.NoBox += r.NoBox
	j.res.Disconnected += r.Disconnected
	j.res.Restarting += r.Restarting
	j.res.Unchanged += r.Unchanged
	if r.Starting != nil {
		j.res.Starting = r.Starting
	}
}

type bulkJobs struct {
	mu   sync.Mutex
	jobs map[string]*bulkJob
}

var bulkJobList = &bulkJobs{jobs: map[string]*bulkJob{}}

// start registers a job unless too many run; finished ones past bulkJobTTL go.
func (js *bulkJobs) start(j *bulkJob) bool {
	js.mu.Lock()
	defer js.mu.Unlock()
	busy := 0
	for id, o := range js.jobs {
		o.mu.Lock()
		switch {
		case o.finished.IsZero():
			busy++
		case time.Since(o.finished) > bulkJobTTL:
			delete(js.jobs, id)
		}
		o.mu.Unlock()
	}
	if busy >= maxBulkJobsBusy {
		return false
	}
	var raw [12]byte
	_, _ = rand.Read(raw[:])
	j.ID = hex.EncodeToString(raw[:])
	js.jobs[j.ID] = j
	return true
}

func (js *bulkJobs) get(id string) *bulkJob {
	js.mu.Lock()
	defer js.mu.Unlock()
	return js.jobs[id]
}

// of lists an admin's jobs of a kind, newest first.
func (js *bulkJobs) of(admin int64, kind string) []*bulkJob {
	js.mu.Lock()
	defer js.mu.Unlock()
	var out []*bulkJob
	for _, j := range js.jobs {
		if j.admin == admin && j.Kind == kind {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].start.After(out[b].start) })
	return out
}

type bulkJobKey struct{}

// bulkStep counts n more handled ids for the job running this request (if any).
func bulkStep(ctx context.Context, n int) {
	if j, ok := ctx.Value(bulkJobKey{}).(*bulkJob); ok {
		j.done.Add(int64(n))
	}
}

// bulkJob runs next (bulkStreams or bulkLines) as a background job, see the
// top of the file.
func (h *Handler) bulkJob(kind string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
		if err != nil {
			h.badRequest(w, r, "request too large")
			return
		}
		var fields map[string]json.RawMessage
		var in struct {
			IDs    []int64 `json:"ids"`
			Action string  `json:"action"`
			Key    string  `json:"key"`
		}
		if json.Unmarshal(body, &fields) != nil || json.Unmarshal(body, &in) != nil {
			h.badRequest(w, r, "invalid JSON")
			return
		}
		if len(in.IDs) == 0 || len(in.IDs) > maxBulkJob {
			h.badRequest(w, r, "1–"+strconv.Itoa(maxBulkJob)+" ids are required")
			return
		}
		if in.Action == "" {
			h.badRequest(w, r, errUnknownAction.Error())
			return
		}
		if len(in.Key) > 64 {
			h.badRequest(w, r, "key: at most 64 characters")
			return
		}
		delete(fields, "key")
		ids := dedupe(in.IDs)
		j := &bulkJob{Kind: kind, Action: in.Action, Key: in.Key, Total: len(ids), admin: adminID(r), start: time.Now()}
		if !bulkJobList.start(j) {
			httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.bad_request", "detail", "other mass edits are running – try again when one is done")
			return
		}
		// the job outlives the request: same sign-in and language, no cancel
		ctx := context.WithValue(context.WithoutCancel(r.Context()), bulkJobKey{}, j)
		base := r.Clone(ctx)
		go h.runBulkJob(j, base, fields, ids, next)
		httpx.JSON(w, http.StatusAccepted, map[string]any{"id": j.ID, "total": j.Total})
	}
}

func (h *Handler) runBulkJob(j *bulkJob, r *http.Request, fields map[string]json.RawMessage, ids []int64, next http.HandlerFunc) {
	reached := 0 // ids with a result
	at := 0      // ids handed to the handler
	defer func() {
		if p := recover(); p != nil {
			h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", "bulk job ended without an answer")
			fb := &jobRecorder{header: http.Header{}}
			httpx.Error(fb, r, h.b, http.StatusInternalServerError, "error.internal")
			j.stop(fb.status, fb.body.Bytes())
		}
		j.mu.Lock()
		j.res.UnclearIDs = append(j.res.UnclearIDs, ids[reached:at]...)
		j.undone = append(j.undone, ids[at:]...)
		j.finished = time.Now()
		ok, fails, unclear, code := j.res.OK, j.fails, len(j.res.UnclearIDs), j.errCode
		j.mu.Unlock()
		if h.guard != nil {
			status := http.StatusOK
			if code != 0 {
				status = code
			}
			details, _ := json.Marshal(map[string]any{"action": j.Action, "ids": j.Total, "ok": ok, "failed": fails, "unclear": unclear})
			h.guard.Audit(r, store.AuditEntry{Action: j.Kind + ".bulk_job", TargetType: j.Kind, TargetID: j.ID, TargetName: j.Action, Status: status, Details: details})
		}
	}()
	for from := 0; from < len(ids); from += maxBulk {
		if h.heldForMaintenance(r) { // read-only since the job began: it ends here, the rest is in failed_ids
			fb := &jobRecorder{header: http.Header{}}
			httpx.Error(fb, r, h.b, http.StatusServiceUnavailable, "error.maintenance_read_only")
			j.stop(fb.status, fb.body.Bytes())
			return
		}
		chunk := ids[from:min(from+maxBulk, len(ids))]
		fields["ids"], _ = json.Marshal(chunk)
		payload, _ := json.Marshal(fields)
		req := r.Clone(r.Context())
		req.Body = io.NopCloser(bytes.NewReader(payload))
		req.ContentLength = int64(len(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := &jobRecorder{header: http.Header{}}
		at = from + len(chunk)
		next(rec, req)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		if rec.status >= 400 {
			at = from // refused as a whole
			j.stop(rec.status, rec.body.Bytes())
			return
		}
		var res bulkResult
		if err := json.Unmarshal(rec.body.Bytes(), &res); err != nil {
			h.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
			fb := &jobRecorder{header: http.Header{}}
			httpx.Error(fb, r, h.b, http.StatusInternalServerError, "error.internal")
			j.stop(fb.status, fb.body.Bytes())
			return
		}
		j.add(res)
		reached = at
		// actions without steps of their own (start/stop, servers) move on per chunk
		if d := int64(from + len(chunk)); j.done.Load() < d {
			j.done.Store(d)
		}
	}
}

// stop ends the job with the error answer body (status code).
func (j *bulkJob) stop(code int, body []byte) {
	var e struct {
		Error json.RawMessage `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	j.mu.Lock()
	j.errCode, j.err = code, e.Error
	j.mu.Unlock()
}

func dedupe(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (h *Handler) bulkJobStatus(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		j := bulkJobList.get(r.PathValue("id"))
		if j == nil || j.Kind != kind || j.admin != adminID(r) {
			httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
			return
		}
		httpx.JSON(w, http.StatusOK, j.view())
	}
}

// bulkJobsOf lists the caller's jobs (without the failures, see the status call).
func (h *Handler) bulkJobsOf(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		list := bulkJobList.of(adminID(r), kind)
		out := make([]bulkJobView, 0, len(list))
		for _, j := range list {
			v := j.view()
			v.Failed, v.FailedIDs, v.UnclearIDs = []bulkFail{}, nil, nil
			out = append(out, v)
		}
		httpx.JSON(w, http.StatusOK, out)
	}
}
