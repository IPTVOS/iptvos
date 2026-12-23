package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLineUsername runs against a throwaway database (IPTVOS_TEST_DATABASE_URL):
// a used name is seen as taken, ?name= reports typed names, the endpoint
// hands out free, well-formed names and a rename cannot take a used name.
func TestLineUsername(t *testing.T) {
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

	used := "used" + words.Digits(8)
	if _, err := st.CreateUser(ctx, store.NewUser{Username: used, Status: "active", MaxConnections: 1, Kind: "line"}, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE username = $1`, used) })
	if taken, err := st.UsernameTaken(ctx, used); err != nil || !taken {
		t.Fatalf("existing name: %v %v", taken, err)
	}
	if taken, err := st.UsernameTaken(ctx, used+"x"); err != nil || taken {
		t.Fatalf("free name: %v %v", taken, err)
	}

	h := &Handler{st: st}
	for name, want := range map[string]struct{ valid, taken bool }{
		used: {true, true}, used + "x": {true, false}, "bad/name": {false, false}, "": {false, false},
	} {
		rec := httptest.NewRecorder()
		h.lineUsername(rec, httptest.NewRequest(http.MethodGet, "/api/admin/lines/username?name="+url.QueryEscape(name), nil))
		var out struct {
			Username string `json:"username"`
			Valid    bool   `json:"valid"`
			Taken    bool   `json:"taken"`
		}
		if rec.Code != http.StatusOK || json.NewDecoder(rec.Body).Decode(&out) != nil {
			t.Fatalf("check %q: status %d: %s", name, rec.Code, rec.Body)
		}
		if out.Username != name || out.Valid != want.valid || out.Taken != want.taken {
			t.Fatalf("check %q: got %+v, want %+v", name, out, want)
		}
	}
	re := regexp.MustCompile(`^[a-z]{4,9}[0-9]{1,5}$`)
	for range 5 {
		rec := httptest.NewRecorder()
		h.lineUsername(rec, httptest.NewRequest(http.MethodGet, "/api/admin/lines/username", nil))
		var out struct {
			Username string `json:"username"`
		}
		if rec.Code != http.StatusOK || json.NewDecoder(rec.Body).Decode(&out) != nil {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		if !re.MatchString(out.Username) || !lineNameRe.MatchString(out.Username) || len(out.Username) > 16 {
			t.Fatalf("bad username %q", out.Username)
		}
		if taken, _ := st.UsernameTaken(ctx, out.Username); taken {
			t.Fatalf("%q is in use", out.Username)
		}
	}

	other, err := st.CreateUser(ctx, store.NewUser{Username: used + "o", Status: "active", MaxConnections: 1, Kind: "line"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, other.ID) })
	if _, err := st.UpdateUser(ctx, other.ID, store.UserPatch{Username: &used}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("rename onto a used name: %v", err)
	}
	renamed := used + "r"
	if u, err := st.UpdateUser(ctx, other.ID, store.UserPatch{Username: &renamed}); err != nil || u.Username != renamed {
		t.Fatalf("rename: %v %v", u, err)
	}
}
