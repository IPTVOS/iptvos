package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestCreateStreamServers (#523, #61, #188): what the editor sends (catch-up)
// is taken – before, the editor's archive_days was refused. Without a stream
// server on the panel a live channel names none; once there is one, a live
// channel is refused without server_ids naming it and gets its list with
// them (#188, the owner's correction: no channel without a server).
func TestCreateStreamServers(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	tag := words.Digits(8)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug LIKE $1`, "create-"+tag+"%")
	})
	post := func(body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h.createStream(rr, httptest.NewRequest(http.MethodPost, "/api/admin/streams", strings.NewReader(body)))
		return rr
	}
	if rr := post(`{"name":"Create A","stream_slug":"create-` + tag + `-a","source_url":"http://live.example.com/a.ts","stream_type":"live"}`); rr.Code != http.StatusCreated {
		t.Fatalf("without servers (the stream servers carry it, #61): %d %s", rr.Code, rr.Body)
	}
	rr := post(`{"name":"Create B","stream_slug":"create-` + tag + `-b","source_url":"http://live.example.com/b.ts","stream_type":"live","archive_days":2,"category_ids":[]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("editor body: %d %s", rr.Code, rr.Body)
	}
	var days int
	if err := pool.QueryRow(ctx, `SELECT archive_days FROM streams WHERE stream_slug = $1`, "create-"+tag+"-b").Scan(&days); err != nil || days != 2 {
		t.Fatalf("created: days %d %v", days, err)
	}
	// the 1.x fields are gone (#132): the on-demand mode and the catch-up server of the editor's old list;
	// values an edit refuses are refused here as well
	for _, f := range []string{`"on_demand":true`, `"archive_server_id":0`,
		`"archive_days":31`, `"archive_days":-1`, `"delivery":{"ts_output":"nonsense"}`} {
		if rr := post(`{"name":"Create C","stream_slug":"create-` + tag + `-c","source_url":"http://live.example.com/c.ts",` + f + `}`); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", f, rr.Code)
		}
	}

	// a stream server on the panel: server_ids is required and kept (#188)
	var srv int32
	if err := pool.QueryRow(ctx, `INSERT INTO engine_servers (name, role, status, cert_fp) VALUES ($1, 'lb', 'active', 'fp') RETURNING id`, "create-"+tag).Scan(&srv); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM engine_servers WHERE id = $1`, srv) })
	for _, f := range []string{``, `,"server_ids":[]`, `,"server_ids":[999999]`} {
		if rr := post(`{"name":"Create D","stream_slug":"create-` + tag + `-d","source_url":"http://live.example.com/d.ts"` + f + `}`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "channel_no_server") {
			t.Errorf("no server %q: %d %s", f, rr.Code, rr.Body)
		}
	}
	if rr := post(`{"name":"Create E","stream_slug":"create-` + tag + `-e","source_url":"http://live.example.com/e.ts","server_ids":[` + strconv.Itoa(int(srv)) + `]}`); rr.Code != http.StatusCreated {
		t.Fatalf("with a server: %d %s", rr.Code, rr.Body)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM engine_channel_servers c JOIN streams s ON s.id = c.stream_id WHERE s.stream_slug = $1 AND c.server_id = $2`,
		"create-"+tag+"-e", srv).Scan(&n); err != nil || n != 1 {
		t.Fatalf("the list of the new channel: %d %v", n, err)
	}
}
