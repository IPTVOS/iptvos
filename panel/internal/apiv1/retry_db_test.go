package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/admin"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// afterWrite runs after each successful write of the panel's line handlers.
type afterWrite struct {
	Lines
	then func()
}

func (a *afterWrite) Create(w http.ResponseWriter, r *http.Request)  { a.Lines.Create(w, r); a.then() }
func (a *afterWrite) Extend(w http.ResponseWriter, r *http.Request)  { a.Lines.Extend(w, r); a.then() }
func (a *afterWrite) Package(w http.ResponseWriter, r *http.Request) { a.Lines.Package(w, r); a.then() }

// TestRetryAfterBrokenAnswer: a caller that hangs up right after its write
// was booked, or whose answer failed, is charged once: the retry with the
// same Idempotency-Key runs nothing again.
func TestRetryAfterBrokenAnswer(t *testing.T) {
	e, _ := setupLines(t)
	adm := admin.New(&config.Config{SecretKey: "apiv1-test-secret-key"}, e.b, e.log, auth.NewService(e.st, e.c), e.st, e.c,
		nil, e.guard, nil, e.set, nil, nil, nil, nil, nil, nil, nil)
	nothing := func() {}
	hook := &afterWrite{Lines: adm.Lines(), then: nothing}
	a := New(e.guard, e.st, e.b, e.log, "v1.2.3")
	a.SetLines(hook)
	e.mux = http.NewServeMux()
	a.Register(e.mux)
	e.h = a.NotFound(e.mux, e.mux)

	shop := e.account("shop", store.RoleReseller, nil, 100)
	k := e.key(shop, whmcs)
	small, big := e.pkg("Small", 30, 3, 1, false, true), e.pkg("Big", 30, 9, 3, false, true)
	id := lineID(e.ok(call{method: "POST", path: "/api/v1/lines", key: k, body: fmt.Sprintf(`{"package_id":%d}`, small)}, 201))
	path := fmt.Sprintf("/api/v1/lines/%d", id)

	calls := []struct{ name, path, body string }{
		{"renew", path + "/renew", `{}`},
		{"create", "/api/v1/lines", fmt.Sprintf(`{"package_id":%d}`, small)},
		{"change-package", path + "/change-package", fmt.Sprintf(`{"package_id":%d}`, big)},
	}
	for _, c := range calls {
		// the caller hangs up: the call still answers, the retry replays it
		before := e.credits(shop.ID)
		ctx, cancel := context.WithCancel(e.ctx)
		hook.then = cancel
		r := httptest.NewRequest("POST", c.path, strings.NewReader(c.body)).WithContext(ctx)
		r.RemoteAddr = "192.0.2.10:40000"
		r.Header.Set("Authorization", "Bearer "+k)
		r.Header.Set("Idempotency-Key", c.name+":hangup")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		hook.then = nothing
		took := before - e.credits(shop.ID)
		if w.Code > 299 || took <= 0 {
			t.Fatalf("%s: %d %s, %v credits taken", c.name, w.Code, w.Body, took)
		}
		code, _, hd := e.do(call{method: "POST", path: c.path, key: k, idem: c.name + ":hangup", body: c.body})
		if code != w.Code || hd.Get(replayHeader) != "true" || before-e.credits(shop.ID) != took {
			t.Errorf("%s: retry after a hang-up: %d replayed=%q, %v credits taken, want %v", c.name, code, hd.Get(replayHeader), before-e.credits(shop.ID), took)
		}
		if c.name == "change-package" { // back to the small one, so the next change costs again
			if _, err := e.pool.Exec(e.ctx, `UPDATE users SET package_id = $2, max_connections = 1 WHERE id = $1`, id, small); err != nil {
				t.Fatal(err)
			}
		}

		// the line cannot be read back: an error, but the write counts as done
		before = e.credits(shop.ID)
		hook.then = func() {
			if _, err := e.pool.Exec(e.ctx, `ALTER TABLE users RENAME COLUMN notes TO notes_away`); err != nil {
				t.Error(err)
			}
		}
		code, body, _ := e.do(call{method: "POST", path: c.path, key: k, idem: c.name + ":unread", body: c.body})
		if _, err := e.pool.Exec(e.ctx, `ALTER TABLE users RENAME COLUMN notes_away TO notes`); err != nil {
			t.Fatal(err)
		}
		hook.then = nothing
		took = before - e.credits(shop.ID)
		if code != 500 || took <= 0 {
			t.Fatalf("%s with an unreadable line: %d %v, %v credits taken", c.name, code, body, took)
		}
		code, body, hd = e.do(call{method: "POST", path: c.path, key: k, idem: c.name + ":unread", body: c.body})
		if code != 200 || hd.Get(replayHeader) != "true" || body["idempotent_replay"] != "unread" || before-e.credits(shop.ID) != took {
			t.Errorf("%s: retry after an unreadable answer: %d %v, %v credits taken, want %v", c.name, code, body, before-e.credits(shop.ID), took)
		}
	}
}
