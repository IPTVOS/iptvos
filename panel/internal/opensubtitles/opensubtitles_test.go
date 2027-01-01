package opensubtitles_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles/ostest"
)

const srt = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"

func TestClient(t *testing.T) {
	ctx := context.Background()
	f, c := ostest.New(t)
	f.Subs = []ostest.Sub{
		{FileID: 11, TMDB: 500, Language: "en", Release: "A.Film.2026.1080p", Name: "a.srt", Downloads: 90, Body: srt},
		{FileID: 12, TMDB: 500, Language: "en", Release: "A.Film.2026.720p", Downloads: 5, Trusted: true, Body: srt},
		{FileID: 13, TMDB: 500, Language: "en", Downloads: 1, HashMatch: true, Body: srt},
		{FileID: 14, TMDB: 500, Language: "en", Downloads: 9999, Machine: true, Body: srt},
		{FileID: 15, TMDB: 500, Language: "de", Downloads: 7, Hearing: true, Body: srt},
		{FileID: 16, TMDB: 500, Language: "en", Downloads: 99999, Several: true, Body: srt},
		{FileID: 21, ParentTMDB: 77, Season: 2, Episode: 3, Language: "en", Body: srt},
	}
	if _, err := c.Login(ctx, f.User, "wrong"); !errors.Is(err, opensubtitles.ErrLogin) {
		t.Fatal(err)
	}
	s, err := c.Login(ctx, f.User, f.Pass)
	if err != nil || s.Account.Allowed != 20 || s.Account.Remaining != -1 || s.Base != f.URL()+"/api/v1" {
		t.Fatalf("%+v %v", s, err)
	}
	if a, err := c.User(ctx, s); err != nil || a.Remaining != 20 {
		t.Fatalf("%+v %v", a, err)
	}

	// the order: the file's hash, trusted, downloads; no machine translation unless asked; no film in parts
	hits, err := c.Search(ctx, s, opensubtitles.Query{TMDB: 500, IMDB: "tt0012345", Languages: []string{"en"}})
	if err != nil || len(hits) != 3 || hits[0].FileID != 13 || hits[1].FileID != 12 || hits[2].FileID != 11 || hits[2].Release != "A.Film.2026.1080p" {
		t.Fatalf("%+v %v", hits, err)
	}
	q := f.Searches[len(f.Searches)-1]
	if q.Get("imdb_id") != "12345" || q.Get("machine_translated") != "exclude" || q.Get("ai_translated") != "exclude" || q.Get("season_number") != "" {
		t.Fatalf("%v", q)
	}
	if hits, _ = c.Search(ctx, s, opensubtitles.Query{TMDB: 500, Languages: []string{"en", "de"}, Machine: true}); len(hits) != 5 || !hits[4].Machine {
		t.Fatalf("%+v", hits)
	}
	if hits, _ = c.Search(ctx, s, opensubtitles.Query{ParentTMDB: 77, Season: 2, Episode: 3}); len(hits) != 1 || hits[0].FileID != 21 {
		t.Fatalf("%+v", hits)
	}
	if _, err := c.Search(ctx, s, opensubtitles.Query{}); err == nil {
		t.Fatal("a search for nothing")
	}

	l, err := c.Download(ctx, s, 11)
	if err != nil || l.Remaining != 19 || l.ResetAt.IsZero() {
		t.Fatalf("%+v %v", l, err)
	}
	if b, err := c.Fetch(ctx, l.URL); err != nil || string(b) != srt {
		t.Fatalf("%q %v", b, err)
	}
	// a link elsewhere, or without TLS, is not followed
	for _, bad := range []string{"https://example.invalid/x.srt", "http://" + f.URL()[len("https://"):] + "/file/11", "https://user@" + f.URL()[len("https://"):] + "/file/11"} {
		if _, err := c.Fetch(ctx, bad); !errors.Is(err, opensubtitles.ErrHost) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	f.Lock()
	f.BadLink = "https://169.254.169.254/latest"
	f.Unlock()
	if _, err := c.Download(ctx, s, 11); !errors.Is(err, opensubtitles.ErrHost) {
		t.Fatal(err)
	}
	f.Lock()
	f.BadLink, f.Used = "", f.Allowed
	f.Unlock()
	var qe *opensubtitles.QuotaError
	if _, err := c.Download(ctx, s, 11); !errors.As(err, &qe) || time.Until(qe.ResetAt) < 5*time.Hour {
		t.Fatalf("%v", err)
	}
	f.Lock()
	f.Rate = 1
	f.Unlock()
	var re *opensubtitles.RateError
	if _, err := c.Search(ctx, s, opensubtitles.Query{TMDB: 500}); !errors.As(err, &re) || re.Wait != 2*time.Second {
		t.Fatalf("%v", err)
	}
	f.Lock()
	f.Expire = true
	f.Unlock()
	if _, err := c.User(ctx, s); !errors.Is(err, opensubtitles.ErrExpired) {
		t.Fatal(err)
	}
	if len(f.Agents) != 1 || !f.Agents["IPTVOS v0.0.0-test"] {
		t.Fatalf("%v", f.Agents)
	}

	if _, err := c.Base("evil.example.org"); !errors.Is(err, opensubtitles.ErrHost) {
		t.Fatal(err)
	}
	real := opensubtitles.New("k", "IPTVOS v1", &http.Client{})
	if b, err := real.Base("vip-api.opensubtitles.com"); err != nil || b != "https://vip-api.opensubtitles.com/api/v1" {
		t.Fatalf("%s %v", b, err)
	}
	for _, bad := range []string{"", "opensubtitles.com.evil.example", "api.opensubtitles.com/x", "a@api.opensubtitles.com", "127.0.0.1"} {
		if _, err := real.Base(bad); err == nil {
			t.Fatalf("%q taken", bad)
		}
	}
}
