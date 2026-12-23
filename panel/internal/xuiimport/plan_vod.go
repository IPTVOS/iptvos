package xuiimport

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Movies and series (PR 3 of the plan): a movie or an episode moves when its
// source is a URL; files on an XUI server (s:1:/home/…) stay behind. The
// panel's metadata job fills in what XUI did not have (TMDB).

// Episode limits of a remote library (admin checkRemoteTitle).
const (
	maxEpisodes = 5000
	maxSeason   = 1000
	maxEpisode  = 10000
)

// movieTitle is s as a remote movie; ok false when it has no URL to play.
func movieTitle(s Stream) (store.XUITitle, bool) {
	if len(s.Sources) == 0 || !store.ValidSourceURL(s.Sources[0]) {
		return store.XUITitle{}, false
	}
	m := props(s.Properties)
	t := store.RemoteTitle{
		Title:         titleName(s.Name, "Movie", s.ID),
		OriginalTitle: clean(m.str("o_name")),
		Year:          s.Year,
		TMDB:          s.TMDB,
		Overview:      m.str("plot", "description"),
		Poster:        imageURL(m.str("movie_image", "cover_big")),
		Backdrop:      imageURL(m.first("backdrop_path")),
		Genres:        genres(m.str("genre")),
		Rating:        float32(s.Rating),
		Runtime:       m.minutes(),
		ReleaseDate:   date(m.str("release_date", "releasedate")),
		Actors:        m.str("cast", "actors"),
		Director:      m.str("director"),
		Trailer:       m.str("youtube_trailer"),
		URL:           s.Sources[0],
		Container:     container(s.Container),
	}
	if t.TMDB == 0 {
		t.TMDB = m.int("tmdb_id")
	}
	if t.Rating == 0 {
		t.Rating = float32(m.float("rating"))
	}
	if t.Year == 0 && t.ReleaseDate != nil {
		t.Year = t.ReleaseDate.Year()
	}
	return store.XUITitle{XUIID: int64(s.ID), Categories: s.CategoryIDs, Title: t}, true
}

// seriesTitle is se with its episodes that have a URL; ok false when none has.
func seriesTitle(se Series, eps []Episode, streams map[int]*Stream) (store.XUITitle, bool) {
	t := store.RemoteTitle{
		Title:       titleName(se.Title, "Series", se.ID),
		Year:        se.Year,
		TMDB:        se.TMDB,
		Overview:    se.Plot,
		Poster:      imageURL(firstNonEmpty(se.Cover, se.CoverBig)),
		Backdrop:    imageURL(firstOf(se.Backdrop)),
		Genres:      genres(se.Genre),
		Rating:      float32(se.Rating),
		Runtime:     se.RunTime,
		ReleaseDate: date(se.ReleaseDate),
		Actors:      se.Cast,
		Director:    se.Director,
		Trailer:     se.Trailer,
	}
	if t.Year == 0 && t.ReleaseDate != nil {
		t.Year = t.ReleaseDate.Year()
	}
	eps = append([]Episode(nil), eps...)
	sort.SliceStable(eps, func(i, j int) bool {
		if eps[i].Season != eps[j].Season {
			return eps[i].Season < eps[j].Season
		}
		return eps[i].Episode < eps[j].Episode
	})
	x := store.XUITitle{XUIID: int64(se.ID), Categories: se.CategoryIDs}
	for _, e := range eps {
		st := streams[e.StreamID]
		if st == nil || len(st.Sources) == 0 || !store.ValidSourceURL(st.Sources[0]) ||
			e.Season < 0 || e.Season > maxSeason || e.Episode < 0 || e.Episode > maxEpisode || len(t.Episodes) >= maxEpisodes {
			continue
		}
		m := props(st.Properties)
		t.Episodes = append(t.Episodes, store.RemoteEpisode{
			Season: e.Season, Episode: e.Episode,
			Title:     titleName(st.Name, "Episode", st.ID),
			Overview:  m.str("plot", "description"),
			AirDate:   date(m.str("release_date", "air_date")),
			Still:     imageURL(m.str("movie_image")),
			Runtime:   m.minutes(),
			URL:       st.Sources[0],
			Container: container(st.Container),
		})
		x.EpisodeIDs = append(x.EpisodeIDs, int64(st.ID))
	}
	if len(t.Episodes) == 0 {
		return store.XUITitle{}, false
	}
	x.Title = t
	return x, true
}

// meta is a movie_properties object; XUI writes numbers as numbers or strings.
type meta map[string]any

func props(raw string) meta {
	var m meta
	if json.Unmarshal([]byte(raw), &m) != nil {
		return meta{}
	}
	return m
}

// str is the first non-empty text of the keys.
func (m meta) str(keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	return ""
}

// first is the first text of a list (backdrop_path: ["https://…"]), or the text itself.
func (m meta) first(key string) string {
	switch v := m[key].(type) {
	case string:
		return firstOf(v)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func (m meta) float(key string) float64 {
	switch v := m[key].(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return f
	}
	return 0
}

func (m meta) int(key string) int {
	f := m.float(key)
	if f <= 0 || f > math.MaxInt32 {
		return 0
	}
	return int(f)
}

// minutes is the running time: episode_run_time (minutes) or duration_secs.
func (m meta) minutes() int {
	if n := m.int("episode_run_time"); n > 0 && n < 1000 {
		return n
	}
	if s := m.int("duration_secs"); s > 0 {
		return (s + 30) / 60
	}
	return 0
}

// container is XUI's target_container when it is a known one ("" lets the
// library guess from the URL): it goes into relay URLs.
func container(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "mp4", "mkv", "avi", "m4v", "mov", "ts", "m3u8", "webm", "flv", "wmv", "mpg", "mpeg":
		return s
	}
	return ""
}

// firstOf reads a list written as JSON text (streams_series.backdrop_path), or the text itself.
func firstOf(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "[") {
		var l []string
		if json.Unmarshal([]byte(s), &l) == nil {
			for _, x := range l {
				if x = strings.TrimSpace(x); x != "" {
					return x
				}
			}
		}
		return ""
	}
	return s
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// imageURL keeps http(s) image links; anything else is dropped.
func imageURL(s string) string {
	s = strings.TrimSpace(s)
	if store.ValidSourceURL(s) && (strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")) {
		return s
	}
	return ""
}

// genres splits "Action, Drama / Comedy".
func genres(s string) []string {
	out := []string{}
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '/' || r == '|' }) {
		if g = clean(g); g != "" && len(out) < 10 {
			out = append(out, g)
		}
	}
	return out
}

func date(s string) *time.Time {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		if t, err := time.Parse("2006-01-02", s[:10]); err == nil && t.Year() > 1800 {
			return &t
		}
	}
	return nil
}

// titleName is a title as a remote library takes it: no control characters,
// at most 300 characters, "<fallback> <id>" when empty.
func titleName(s, fallback string, id int) string {
	s = clean(s)
	if r := []rune(s); len(r) > 300 {
		s = strings.TrimSpace(string(r[:300]))
	}
	if s == "" {
		return fallback + " " + strconv.Itoa(id)
	}
	return s
}

// clean drops control characters and folds white space.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
