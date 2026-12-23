package altcha

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	altchalib "github.com/altcha-org/altcha-lib-go"
)

type memStore struct {
	mu sync.Mutex
	m  map[string]bool
	n  map[string]int64
}

func (s *memStore) Hit(_ context.Context, key string, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n == nil {
		s.n = map[string]int64{}
	}
	s.n[key]++
	return s.n[key], nil
}

func (s *memStore) HashIncr(_ context.Context, key, field string, n int64, _ time.Duration) {
	s.Hit(context.Background(), key+"|"+field, 0)
}

func (s *memStore) HashGetAll(_ context.Context, key string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.n {
		if f, ok := strings.CutPrefix(k, key+"|"); ok {
			out[f] = strconv.FormatInt(v, 10)
		}
	}
	return out
}

func (s *memStore) KVSetNX(_ context.Context, key, _ string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m[key] {
		return false, nil
	}
	s.m[key] = true
	return true, nil
}

func solve(t *testing.T, s *Service) string {
	t.Helper()
	c, err := s.Challenge()
	if err != nil {
		t.Fatal(err)
	}
	sol, err := altchalib.SolveChallenge(c.Challenge, c.Salt, altchalib.Algorithm(c.Algorithm), int(c.MaxNumber), 0, nil)
	if err != nil || sol == nil {
		t.Fatal("not solved", err)
	}
	b, _ := json.Marshal(altchalib.Payload{Algorithm: c.Algorithm, Challenge: c.Challenge, Number: int64(sol.Number), Salt: c.Salt, Signature: c.Signature})
	return base64.StdEncoding.EncodeToString(b)
}

func TestVerifyOnce(t *testing.T) {
	s := New("secret", &memStore{m: map[string]bool{}}, nil, nil)
	p := solve(t, s)
	if !s.Verify(context.Background(), p) {
		t.Fatal("a valid solution was refused")
	}
	if s.Verify(context.Background(), p) {
		t.Fatal("a solution counted twice")
	}
	other := New("other-secret", &memStore{m: map[string]bool{}}, nil, nil)
	if other.Verify(context.Background(), solve(t, s)) {
		t.Fatal("a solution signed with another key was accepted")
	}
	if s.Verify(context.Background(), "e30=") || s.Verify(context.Background(), "") {
		t.Fatal("garbage accepted")
	}
}

func TestRequire(t *testing.T) {
	on := true
	s := New("secret", &memStore{m: map[string]bool{}}, nil, func() bool { return on })
	h := s.Require(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	do := func(payload string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		if payload != "" {
			r.Header.Set(Header, payload)
		}
		rec := httptest.NewRecorder()
		defer func() { _ = recover() }() // httpx.Error with a nil bundle in tests
		h(rec, r)
		return rec.Code
	}
	if do(solve(t, s)) != http.StatusNoContent {
		t.Fatal("solved request refused")
	}
	if c := do(""); c == http.StatusNoContent {
		t.Fatal("unsolved request passed")
	}
	on = false
	if do("") != http.StatusNoContent {
		t.Fatal("switched off: the form must work without a solution")
	}
}

// Many puzzles from one address: it gets harder ones, and the statistics count it.
func TestHardForBots(t *testing.T) {
	st := &memStore{m: map[string]bool{}}
	s := New("secret", st, nil, nil)
	ctx := context.Background()
	for i := 0; i < suspicious; i++ {
		if c, _ := s.ChallengeFor(ctx, "10.0.0.1"); c.MaxNumber != MaxNumber {
			t.Fatalf("puzzle %d already hard", i)
		}
	}
	if c, _ := s.ChallengeFor(ctx, "10.0.0.1"); c.MaxNumber != HardNumber {
		t.Fatal("no hard puzzle for a busy address")
	}
	if c, _ := s.ChallengeFor(ctx, "10.0.0.2"); c.MaxNumber != MaxNumber {
		t.Fatal("another address got a hard puzzle")
	}
	d := s.Stats(ctx, 1)[0]
	if d.Issued != suspicious+2 || d.Hard != 1 {
		t.Fatalf("stats %+v", d)
	}
}
