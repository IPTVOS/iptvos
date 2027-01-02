package opensubtitles_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	// machine translations are left out by default; that of an AI is said
	if q.Get("imdb_id") != "12345" || q.Has("machine_translated") || q.Get("ai_translated") != "exclude" || q.Has("season_number") || q.Has("foreign_parts_only") {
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
	if b, err := c.Fetch(ctx, l.URL, 1<<20); err != nil || string(b) != srt {
		t.Fatalf("%q %v", b, err)
	}
	if b, err := c.Fetch(ctx, l.URL, 1<<20); err != nil || string(b) != srt { // a link can be read again; only the request counted
		t.Fatalf("%q %v", b, err)
	}
	if _, err := c.Fetch(ctx, l.URL, len(srt)-1); !errors.Is(err, opensubtitles.ErrLarge) {
		t.Fatal(err)
	}
	if f.Used != 1 || len(f.Fetches) != 3 {
		t.Fatalf("used %d, read %v", f.Used, f.Fetches)
	}
	// a link elsewhere, or without TLS, is not followed
	for _, bad := range []string{"https://example.invalid/x.srt", "http://" + f.URL()[len("https://"):] + "/file/11", "https://user@" + f.URL()[len("https://"):] + "/file/11"} {
		if _, err := c.Fetch(ctx, bad, 1<<20); !errors.Is(err, opensubtitles.ErrHost) {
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

// TestSearchAsDocumented: a search goes out the way the service's
// description asks (sorted, lower case, no default values, ids without
// leading zeros); the stand-in refuses any other, as the service redirects it.
func TestSearchAsDocumented(t *testing.T) {
	ctx := context.Background()
	f, c := ostest.New(t)
	f.Subs = []ostest.Sub{
		{FileID: 31, TMDB: 500, Language: "en", Body: srt},
		{FileID: 32, TMDB: 500, Language: "en", Forced: true, Downloads: 50, Body: srt},
		{FileID: 33, TMDB: 500, Language: "pt-br", AI: true, Body: srt},
		{FileID: 34, ParentTMDB: 77, Season: 1, Episode: 2, Language: "de", Body: srt},
	}
	s, err := c.Login(ctx, f.User, f.Pass)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		q    opensubtitles.Query
		raw  string
		hits []int64
	}{
		{opensubtitles.Query{TMDB: 500, Languages: []string{"pt-BR", "en", "de"}}, "ai_translated=exclude&languages=de,en,pt-br&tmdb_id=500", []int64{32, 31}},
		{opensubtitles.Query{TMDB: 500, Languages: []string{"en"}, NoForced: true}, "ai_translated=exclude&foreign_parts_only=exclude&languages=en&tmdb_id=500", []int64{31}},
		{opensubtitles.Query{TMDB: 500, Machine: true}, "machine_translated=include&tmdb_id=500", []int64{32, 31, 33}},
		{opensubtitles.Query{IMDB: "TT0000500"}, "ai_translated=exclude&imdb_id=500", nil},
		{opensubtitles.Query{IMDB: "tt12x"}, "", nil},
		{opensubtitles.Query{ParentTMDB: 77, Season: 1, Episode: 2}, "ai_translated=exclude&episode_number=2&parent_tmdb_id=77&season_number=1", []int64{34}},
		{opensubtitles.Query{ParentIMDB: "tt0077", Season: 1, Episode: 2, Languages: []string{"de"}}, "ai_translated=exclude&episode_number=2&languages=de&parent_imdb_id=77&season_number=1", nil},
		{opensubtitles.Query{Text: "A Film OF 2026"}, "ai_translated=exclude&query=a+film+of+2026", nil},
	} {
		before := len(f.Searches)
		hits, err := c.Search(ctx, s, tc.q)
		if tc.raw == "" {
			if err == nil || len(f.Searches) != before {
				t.Errorf("%+v: searched", tc.q)
			}
			continue
		}
		if err != nil {
			t.Errorf("%+v: %v", tc.q, err)
			continue
		}
		if got := f.Raw[len(f.Raw)-1]; got != tc.raw {
			t.Errorf("%+v went out as %s, want %s", tc.q, got, tc.raw)
		}
		var ids []int64
		for _, h := range hits {
			ids = append(ids, h.FileID)
		}
		if !slices.Equal(ids, tc.hits) {
			t.Errorf("%+v: hits %v, want %v", tc.q, ids, tc.hits)
		}
	}
	if len(f.Sloppy) != 0 {
		t.Fatalf("searches the service would redirect: %v", f.Sloppy)
	}
	if hits, _ := c.Search(ctx, s, opensubtitles.Query{TMDB: 500, Languages: []string{"en"}}); len(hits) != 2 || !hits[0].Forced || hits[0].Uploaded.IsZero() {
		t.Fatalf("%+v", hits)
	}
}

// TestServiceClock: the time the allowance is back is the service's; on a
// machine whose clock is off it is the same moment, not the same digits.
func TestServiceClock(t *testing.T) {
	ctx := context.Background()
	for _, skew := range []time.Duration{0, 3 * time.Hour, -3 * time.Hour} {
		f, c := ostest.New(t)
		f.Skew = skew
		f.Subs = []ostest.Sub{{FileID: 11, TMDB: 500, Language: "en", Body: srt}}
		s, err := c.Login(ctx, f.User, f.Pass)
		if err != nil {
			t.Fatal(err)
		}
		l, err := c.Download(ctx, s, 11)
		if d := time.Until(l.ResetAt); err != nil || d < 6*time.Hour-time.Minute || d > 6*time.Hour+time.Minute {
			t.Fatalf("clock off by %s: back in %s (%v)", skew, d, err)
		}
		f.Lock()
		f.Used = f.Allowed
		f.Unlock()
		var qe *opensubtitles.QuotaError
		if _, err := c.Download(ctx, s, 11); !errors.As(err, &qe) {
			t.Fatal(err)
		} else if d := time.Until(qe.ResetAt); d < 6*time.Hour-time.Minute || d > 6*time.Hour+time.Minute {
			t.Fatalf("clock off by %s: back in %s", skew, d)
		}
	}
}

// TestAnswersRead: numbers as the description types them ("number": with a
// fraction too), an answer without what is left, a date that is none.
func TestAnswersRead(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch strings.TrimPrefix(r.URL.Path, "/api/v1") {
		case "/login":
			fmt.Fprint(w, `{"user":{"allowed_downloads":1000.0,"allowed_translations":5,"level":"VIP Member","user_id":66,"ext_installed":false,"vip":true},"base_url":"`+r.Host+`","token":"t","status":200}`)
		case "/infos/user":
			fmt.Fprint(w, `{"data":{"allowed_downloads":"1000","level":"VIP Member","user_id":66,"vip":true,"downloads_count":1,"remaining_downloads":999.0}}`)
		case "/subtitles":
			fmt.Fprint(w, `{"total_pages":1,"total_count":2,"per_page":60,"page":1,"data":[
				{"id":"9","type":"subtitle","attributes":{"subtitle_id":"9","language":"EN","download_count":7.0,"new_download_count":1,"hearing_impaired":false,"hd":true,"fps":23.976,
				 "votes":0,"ratings":0.0,"from_trusted":null,"foreign_parts_only":false,"upload_date":"yesterday","ai_translated":false,"nb_cd":1,"machine_translated":false,"release":"R",
				 "comments":"","legacy_subtitle_id":null,"uploader":{"uploader_id":null,"name":"x","rank":"y"},"feature_details":{"feature_id":1,"feature_type":"Movie","year":2026,"title":"T","movie_name":"2026 - T","imdb_id":5,"tmdb_id":500},
				 "url":"https://www.opensubtitles.com/en/subtitles/legacy/9","related_links":[],"files":[{"file_id":41.0,"cd_number":1,"file_name":"r.srt"}]}},
				{"id":"10","type":"subtitle","attributes":{"language":null,"files":[{"file_id":"42","file_name":null}]}}]}`)
		case "/download":
			fmt.Fprint(w, `{"link":"https://`+r.Host+`/file/41","file_name":"r.srt","requests":1,"message":"x","reset_time":"x"}`)
		}
	}))
	defer srv.Close()
	host := strings.Split(strings.TrimPrefix(srv.URL, "https://"), ":")[0]
	c := opensubtitles.New("k", "IPTVOS v0.0.0-test", srv.Client()).StandIn(srv.URL+"/api/v1", func(h string) bool { return h == host })
	s, err := c.Login(ctx, "u", "p")
	if err != nil || s.Account.Allowed != 1000 || !s.Account.VIP || s.Account.Remaining != -1 {
		t.Fatalf("%+v %v", s, err)
	}
	if a, err := c.User(ctx, s); err != nil || a.Allowed != 1000 || a.Remaining != 999 {
		t.Fatalf("%+v %v", a, err)
	}
	hits, err := c.Search(ctx, s, opensubtitles.Query{TMDB: 500})
	if err != nil || len(hits) != 2 || hits[0].FileID != 41 || hits[0].Language != "en" || hits[0].Downloads != 7 || !hits[0].Uploaded.IsZero() || hits[1].FileID != 42 {
		t.Fatalf("%+v %v", hits, err)
	}
	if l, err := c.Download(ctx, s, 41); err != nil || l.Remaining != -1 || !l.ResetAt.IsZero() {
		t.Fatalf("%+v %v", l, err)
	}
}
