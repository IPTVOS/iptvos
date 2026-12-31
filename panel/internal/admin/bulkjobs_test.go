package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func testHandler(t *testing.T) *Handler {
	t.Helper()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{b: b, log: i18n.NewLogger(b, "en", slog.Default())}
}

func startBulkJob(t *testing.T, h *Handler, next http.HandlerFunc, body string) (int, string) {
	t.Helper()
	rr := httptest.NewRecorder()
	h.bulkJob("streams", next)(rr, httptest.NewRequest(http.MethodPost, "/api/admin/streams/bulk/jobs", strings.NewReader(body)))
	var out struct{ ID string }
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out.ID
}

func bulkJobState(t *testing.T, h *Handler, id string) bulkJobView {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/streams/bulk/jobs/"+id, nil)
	req.SetPathValue("id", id)
	h.bulkJobStatus("streams")(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status %s: %d %s", id, rr.Code, rr.Body)
	}
	var v bulkJobView
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func waitBulkJob(t *testing.T, h *Handler, id string) bulkJobView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if v := bulkJobState(t, h, id); v.State == "done" {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return bulkJobView{}
}

func idsJSON(n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprint(i + 1)
	}
	return "[" + strings.Join(ids, ",") + "]"
}

// TestBulkJob: a selection above maxBulk runs in chunks of the regular
// handler after its request ended, reports how far it got, keeps the
// failures and goes on when nobody watches (IPT-200).
func TestBulkJob(t *testing.T) {
	h := testHandler(t)
	const n = 12001 // three chunks
	var chunks atomic.Int64
	gate := make(chan struct{})
	var sawAction atomic.Value
	next := func(w http.ResponseWriter, r *http.Request) {
		var in bulkIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.IDs) > maxBulk {
			t.Errorf("chunk: %v, %d ids", err, len(in.IDs))
		}
		sawAction.Store(in.Action)
		if chunks.Add(1) == 2 {
			<-gate // the second chunk waits: the job is half done
		}
		if r.Context().Err() != nil {
			t.Error("the job was cancelled with its request")
		}
		res := bulkResult{Failed: []bulkFail{}}
		for _, id := range in.IDs {
			bulkStep(r.Context(), 1)
			if id%1000 == 0 {
				res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusNotFound})
				continue
			}
			res.OK++
		}
		httpx.JSON(w, http.StatusOK, res)
	}
	// duplicates count once
	code, id := startBulkJob(t, h, next, `{"action":"delete","ids":`+strings.TrimSuffix(idsJSON(n), "]")+`,1,2]}`)
	if code != http.StatusAccepted || id == "" {
		t.Fatalf("start: %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for chunks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if v := bulkJobState(t, h, id); v.State != "running" || v.Total != n || v.Done < maxBulk || v.Done >= n || v.OK != maxBulk-5 {
		t.Fatalf("half way: %+v", v)
	}
	// a reopened page finds the running job
	rr := httptest.NewRecorder()
	h.bulkJobsOf("streams")(rr, httptest.NewRequest(http.MethodGet, "/api/admin/streams/bulk/jobs", nil))
	var list []bulkJobView
	_ = json.Unmarshal(rr.Body.Bytes(), &list)
	if !slices.ContainsFunc(list, func(v bulkJobView) bool { return v.ID == id && v.State == "running" }) {
		t.Errorf("list: %s", rr.Body)
	}
	close(gate)
	v := waitBulkJob(t, h, id)
	if chunks.Load() != 3 || sawAction.Load() != "delete" {
		t.Errorf("chunks %d, action %v", chunks.Load(), sawAction.Load())
	}
	if v.Done != n || v.OK != n-12 || v.FailedCount != 12 || len(v.Failed) != 12 || v.Failed[0].ID != 1000 || v.Error != nil {
		t.Errorf("done: %+v", v)
	}
	// another kind does not see it
	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/admin/lines/bulk/jobs/"+id, nil)
	req.SetPathValue("id", id)
	h.bulkJobStatus("lines")(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("other kind: %d", rr.Code)
	}
}

// A chunk the handler refuses as a whole ends the job with its error, which
// the status call hands on (the progress popup shows it).
func TestBulkJobRefused(t *testing.T) {
	h := testHandler(t)
	next := func(w http.ResponseWriter, r *http.Request) { h.badRequest(w, r, "values is required") }
	code, id := startBulkJob(t, h, next, `{"action":"categories_set","ids":[1,2,3]}`)
	if code != http.StatusAccepted {
		t.Fatal(code)
	}
	v := waitBulkJob(t, h, id)
	var e struct{ Code, Message string }
	_ = json.Unmarshal(v.Error, &e)
	if v.Status != http.StatusBadRequest || !strings.Contains(e.Message, "values is required") || v.OK != 0 {
		t.Errorf("refused: %+v %s", v, v.Error)
	}
	for body, want := range map[string]int{`{"action":"delete","ids":[]}`: 400, `{"ids":[1]}`: 400, `nope`: 400,
		`{"action":"delete","ids":` + idsJSON(maxBulkJob+1) + `}`: 400} {
		if code, _ := startBulkJob(t, h, next, body); code != want {
			t.Errorf("%.40s: %d", body, code)
		}
	}
}

// TestDeleteStreamsBatch runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): the batched bulk delete gives what DELETE
// /streams/{id} gives for each id (deleted, or 404 for a missing one).
func TestDeleteStreamsBatch(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	h := testHandler(t)
	h.st = st

	mk := func(n int, prefix string) []int64 {
		var ids []int64
		for i := range n {
			s, err := st.CreateStream(ctx, store.NewStream{Name: "Channel", Slug: fmt.Sprintf("%s%d", prefix, i), SourceURL: "http://source.example/ch", StreamType: "live", Category: "Bulk test"})
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, s.ID)
		}
		return ids
	}
	const n = deleteChunk + 7 // two statements
	batch := mk(n, "bulkdel")
	single := mk(3, "onedel")
	missing := batch[len(batch)-1] + 1_000_000

	req := httptest.NewRequest(http.MethodPost, "/api/admin/streams/bulk", nil)
	res := h.deleteStreams(req, append(slices.Clone(batch), missing))
	if res.OK != n || len(res.Failed) != 1 || res.Failed[0].ID != missing || res.Failed[0].Status != http.StatusNotFound {
		t.Fatalf("batch: ok %d failed %+v", res.OK, res.Failed)
	}
	for _, id := range batch {
		if _, err := st.StreamByID(ctx, id); err == nil {
			t.Fatalf("stream %d still there", id)
		}
	}
	// the same through the per-id handler
	per := h.each(req, append(slices.Clone(single), missing), http.MethodDelete, h.deleteStream, nil)
	if per.OK != len(single) || len(per.Failed) != 1 || per.Failed[0].ID != missing || per.Failed[0].Status != res.Failed[0].Status {
		t.Fatalf("per id: %+v", per)
	}
	// deleting again: all missing
	if again := h.deleteStreams(req, batch[:3]); again.OK != 0 || len(again.Failed) != 3 {
		t.Errorf("again: %+v", again)
	}
}

// TestBulkJobFailedIDs: when a job is done it names every line it did not
// change – more than the listed failures, and those a stopped job never
// reached – and counts the ones it left alone on purpose.
func TestBulkJobFailedIDs(t *testing.T) {
	h := testHandler(t)
	const n = maxBulk + 100
	chunk := 0
	next := func(w http.ResponseWriter, r *http.Request) {
		chunk++
		if chunk == 2 {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.forbidden")
			return
		}
		var in bulkIn
		_ = json.NewDecoder(r.Body).Decode(&in)
		res := bulkResult{Failed: []bulkFail{}, OK: len(in.IDs) - 703, NeverExpires: 3}
		for _, id := range in.IDs[:700] {
			res.Failed = append(res.Failed, bulkFail{ID: id, Status: http.StatusConflict})
		}
		httpx.JSON(w, http.StatusOK, res)
	}
	_, id := startBulkJob(t, h, next, `{"action":"extend","ids":`+idsJSON(n)+`}`)
	v := waitBulkJob(t, h, id)
	if v.FailedCount != 700 || len(v.Failed) != maxJobFails || v.NeverExpires != 3 || v.Status != http.StatusForbidden {
		t.Fatalf("counts: %d failed, %d listed, %d never expire, status %d", v.FailedCount, len(v.Failed), v.NeverExpires, v.Status)
	}
	if len(v.FailedIDs) != 800 || v.FailedIDs[699] != 700 || v.FailedIDs[700] != maxBulk+1 || v.FailedIDs[799] != n {
		t.Fatalf("failed_ids: %d", len(v.FailedIDs))
	}
}

// TestBulkJobUnclear: a change that breaks off without an answer may have
// been made. The job goes on, names that line apart, and offers for a second
// run only those surely not changed.
func TestBulkJobUnclear(t *testing.T) {
	h := testHandler(t)
	const n = 2*maxBulk + 100
	extended := map[int64]int{}
	one := func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		switch id {
		case 7:
			httpx.Error(w, r, h.b, http.StatusConflict, "error.insufficient_credits")
			return
		case 40:
			extended[id]++
			panic("after the change")
		}
		extended[id]++
		httpx.JSON(w, http.StatusOK, nil)
	}
	next := func(w http.ResponseWriter, r *http.Request) {
		var in bulkIn
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.IDs[0] > maxBulk {
			extended[in.IDs[0]]++
			panic("between the lines")
		}
		httpx.JSON(w, http.StatusOK, h.each(r, in.IDs, http.MethodPost, one, nil))
	}
	_, id := startBulkJob(t, h, next, `{"action":"extend","ids":`+idsJSON(n)+`}`)
	v := waitBulkJob(t, h, id)
	for _, id := range v.FailedIDs {
		if extended[id] > 0 {
			t.Fatalf("line %d is offered again though it was changed", id)
		}
	}
	// 7 failed, the third chunk was not reached; 40 and the second chunk are unclear
	if v.OK != maxBulk-2 || v.FailedCount != 1 || len(v.FailedIDs) != 101 || v.FailedIDs[0] != 7 || v.FailedIDs[1] != 2*maxBulk+1 {
		t.Errorf("%d ok, %d failed, %d offered again", v.OK, v.FailedCount, len(v.FailedIDs))
	}
	if len(v.UnclearIDs) != maxBulk+1 || v.UnclearIDs[0] != 40 || v.UnclearIDs[1] != maxBulk+1 {
		t.Errorf("%d unclear", len(v.UnclearIDs))
	}
	if v.Status != http.StatusInternalServerError {
		t.Errorf("status %d", v.Status)
	}
}
