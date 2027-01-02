// Package ostest is a stand-in for the OpenSubtitles API in tests: no test
// talks to the real service.
package ostest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/opensubtitles"
)

// Sub is a subtitle the stand-in has.
type Sub struct {
	FileID             int64
	TMDB, ParentTMDB   int
	Season, Episode    int
	Language           string
	Release, Name      string
	Downloads          int
	Hearing, Machine   bool
	AI, Forced         bool // translated by an AI; only what is foreign in the film
	Trusted, HashMatch bool
	Body               string // the file
	Several            bool   // a film in two parts
}

// Fake is the stand-in. Change its fields under Lock.
type Fake struct {
	sync.Mutex
	Key, User, Pass string
	Allowed, Used   int
	VIP             bool
	Subs            []Sub
	Rate            int  // answer the next requests with 429
	Expire          bool // the next request with a token gets 401 once
	Logins          int
	Searches        []url.Values
	Raw             []string // the searches as they came
	Downloads       []int64
	Agents          map[string]bool
	BadLink         string        // a download link to give instead of the own one
	Fetches         []int64       // the files read from their links
	FailFetch       int           // answer the next reads of a file with 503
	FailDownload    int           // answer the next download requests with 500
	BadTokens       bool          // no token is taken: 401 to every request with one
	Skew            time.Duration // the service's clock runs this much ahead of ours
	Sloppy          []string      // searches the real service would have redirected

	srv   *httptest.Server
	token int
}

// New starts the stand-in (HTTPS) and returns a client that talks to it.
func New(t testing.TB) (*Fake, *opensubtitles.Client) {
	f := &Fake{Key: "k-" + strings.Repeat("x", 30), User: "operator", Pass: "secret-pass", Allowed: 20, Agents: map[string]bool{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f, f.Client(f.Key)
}

// Client returns a client that talks to the stand-in with key.
func (f *Fake) Client(key string) *opensubtitles.Client {
	host := strings.TrimPrefix(f.srv.URL, "https://")
	return opensubtitles.New(key, "IPTVOS v0.0.0-test", f.srv.Client()).StandIn(f.srv.URL+"/api/v1", func(h string) bool {
		return h == strings.Split(host, ":")[0]
	})
}

// URL is the stand-in's address.
func (f *Fake) URL() string { return f.srv.URL }

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	f.Agents[r.Header.Get("User-Agent")] = true
	if strings.HasPrefix(r.URL.Path, "/file/") {
		id, _ := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/file/"), 10, 64)
		f.Fetches = append(f.Fetches, id)
		if f.FailFetch > 0 {
			f.FailFetch--
			http.Error(w, "try later", http.StatusServiceUnavailable)
			return
		}
		for _, s := range f.Subs {
			if s.FileID == id {
				fmt.Fprint(w, s.Body)
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	say := func(code int, v any) {
		w.Header().Set("Date", time.Now().Add(f.Skew).UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Api-Key") != f.Key || !strings.Contains(r.Header.Get("User-Agent"), " v") {
		say(http.StatusForbidden, map[string]any{"message": "You cannot consume this service"})
		return
	}
	if f.Rate > 0 {
		f.Rate--
		w.Header().Set("Retry-After", "2")
		say(http.StatusTooManyRequests, map[string]any{"message": "Throttle limit reached"})
		return
	}
	reset := time.Now().Add(f.Skew + 6*time.Hour).UTC().Truncate(time.Second)
	user := map[string]any{"allowed_downloads": f.Allowed, "level": "Sub leecher", "vip": f.VIP}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	if path == "/login" {
		f.Logins++
		var in struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Username != f.User || in.Password != f.Pass {
			say(http.StatusUnauthorized, map[string]any{"message": "Error, invalid username/password"})
			return
		}
		f.token++
		say(http.StatusOK, map[string]any{"user": user, "base_url": strings.TrimPrefix(f.srv.URL, "https://"), "token": "tok-" + strconv.Itoa(f.token), "status": 200})
		return
	}
	if r.Header.Get("Authorization") != "Bearer tok-"+strconv.Itoa(f.token) || f.Expire || f.BadTokens {
		f.Expire = false
		say(http.StatusUnauthorized, map[string]any{"message": "invalid token"})
		return
	}
	switch path {
	case "/infos/user":
		user["remaining_downloads"] = f.Allowed - f.Used
		say(http.StatusOK, map[string]any{"data": user})
	case "/subtitles":
		q := r.URL.Query()
		f.Searches = append(f.Searches, q)
		f.Raw = append(f.Raw, r.URL.RawQuery)
		if why := sloppy(r.URL.RawQuery); why != "" {
			f.Sloppy = append(f.Sloppy, why+": "+r.URL.RawQuery)
			say(http.StatusBadRequest, map[string]any{"message": "the real service redirects this search: " + why})
			return
		}
		num := func(k string) int { n, _ := strconv.Atoi(q.Get(k)); return n }
		data := []any{}
		for _, s := range f.Subs {
			if num("tmdb_id") != s.TMDB || num("parent_tmdb_id") != s.ParentTMDB || num("season_number") != s.Season || num("episode_number") != s.Episode {
				continue
			}
			if l := q.Get("languages"); l != "" && !strings.Contains(","+l+",", ","+s.Language+",") {
				continue
			}
			if (s.Machine && q.Get("machine_translated") != "include") || (s.AI && q.Get("ai_translated") == "exclude") ||
				(s.Forced && q.Get("foreign_parts_only") == "exclude") {
				continue
			}
			files := []any{map[string]any{"file_id": s.FileID, "file_name": s.Name}}
			if s.Several {
				files = append(files, map[string]any{"file_id": s.FileID + 1, "file_name": s.Name + " CD2"})
			}
			data = append(data, map[string]any{"id": strconv.FormatInt(s.FileID, 10), "type": "subtitle", "attributes": map[string]any{
				"language": s.Language, "download_count": s.Downloads, "hearing_impaired": s.Hearing, "machine_translated": s.Machine, "ai_translated": s.AI, "foreign_parts_only": s.Forced,
				"from_trusted": s.Trusted, "moviehash_match": s.HashMatch, "release": s.Release, "upload_date": "2026-03-01T10:00:00.000Z",
				"feature_details": map[string]any{"movie_name": "2026 - A Film"}, "files": files}})
		}
		say(http.StatusOK, map[string]any{"total_count": len(data), "data": data})
	case "/download":
		var in struct {
			FileID int64 `json:"file_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.Downloads = append(f.Downloads, in.FileID)
		if f.FailDownload > 0 {
			f.FailDownload--
			say(http.StatusInternalServerError, map[string]any{"message": "try later"})
			return
		}
		if f.Used >= f.Allowed {
			say(http.StatusNotAcceptable, map[string]any{"requests": f.Used + 1, "remaining": -1, "message": "You have downloaded your allowed subtitles", "reset_time_utc": reset.Format(time.RFC3339)})
			return
		}
		f.Used++
		link := f.srv.URL + "/file/" + strconv.FormatInt(in.FileID, 10)
		if f.BadLink != "" {
			link = f.BadLink
		}
		say(http.StatusOK, map[string]any{"link": link, "file_name": "x.srt", "requests": f.Used, "remaining": f.Allowed - f.Used,
			"message": "Your quota will be renewed in 06 hours and 00 minutes", "reset_time": "06 hours and 00 minutes", "reset_time_utc": reset.Format("2006-01-02T15:04:05.000Z")})
	default:
		http.NotFound(w, r)
	}
}

// defaults are the search parameters' default values (the service's
// description): a search that names one is redirected.
var defaults = map[string]string{"type": "all", "hearing_impaired": "include", "foreign_parts_only": "include", "trusted_sources": "include",
	"machine_translated": "exclude", "ai_translated": "include", "moviehash_match": "include"}

// sloppy says why the service would redirect a search ("": it would not):
// parameters not sorted, not lower case, with a default value, an id with a
// leading zero, languages not sorted.
func sloppy(raw string) string {
	last := ""
	for _, kv := range strings.Split(raw, "&") {
		k, v, _ := strings.Cut(kv, "=")
		v, _ = url.QueryUnescape(v)
		switch {
		case k == "query" && strings.TrimSpace(v) != v:
			return "spaces around the text"
		case k <= last:
			return "not sorted"
		case kv != strings.ToLower(kv):
			return "not lower case"
		case defaults[k] == v:
			return "default value of " + k
		case strings.HasSuffix(k, "_id") && strings.HasPrefix(v, "0"):
			return "leading zero in " + k
		case k == "order_by" || k == "order_direction":
			return "ordered"
		}
		if l := strings.Split(v, ","); k == "languages" && !sort.StringsAreSorted(l) {
			return "languages not sorted"
		}
		last = k
	}
	return ""
}
