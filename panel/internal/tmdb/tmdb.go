// Package tmdb is a small, rate-limited client for The Movie Database API v3.
package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	base      = "https://api.themoviedb.org/3"
	imgPoster = "https://image.tmdb.org/t/p/w500"
	imgBack   = "https://image.tmdb.org/t/p/w1280"
	imgStill  = "https://image.tmdb.org/t/p/w300"
)

var ErrNotFound = errors.New("not found on TMDB")
var ErrUnauthorized = errors.New("TMDB API key is invalid")

type Client struct {
	key    string
	http   *http.Client
	tokens chan struct{}
	stop   chan struct{}
	once   sync.Once
	done   func(error)
}

// Watch learns how each request went (nil: TMDB answered, also with "not
// found"). Set before the first request.
func (c *Client) Watch(f func(error)) { c.done = f }

// New returns a client limited to perSecond requests (TMDB allows ~50/s).
func New(key string, perSecond int) *Client {
	c := &Client{key: key, http: &http.Client{Timeout: 20 * time.Second}, tokens: make(chan struct{}, perSecond), stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(time.Second / time.Duration(perSecond))
		defer t.Stop()
		for {
			select {
			case <-c.stop:
				return
			case <-t.C:
				select {
				case c.tokens <- struct{}{}:
				default:
				}
			}
		}
	}()
	return c
}

// Close stops the rate limiter. It may be called more than once, and calls
// still in flight finish: a client whose key was replaced in the panel is
// closed while metadata workers may be using it, and once the ticker is gone
// nobody would refill the tokens, so get no longer waits for one.
func (c *Client) Close() { c.once.Do(func() { close(c.stop) }) }

// redact hides the API key, which travels in the query string and therefore
// shows up in url.Error texts; those end up in metadata_error and the panel.
func redact(err error, key string) error {
	if err == nil || key == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), key, "***"))
}

func (c *Client) get(ctx context.Context, path string, q url.Values, v any) error {
	err := c.ask(ctx, path, q, v)
	if c.done != nil && ctx.Err() == nil {
		if errors.Is(err, ErrNotFound) {
			c.done(nil)
		} else {
			c.done(err)
		}
	}
	return err
}

func (c *Client) ask(ctx context.Context, path string, q url.Values, v any) error {
	if q == nil {
		q = url.Values{}
	}
	q.Set("api_key", c.key)
	for attempt := 0; ; attempt++ {
		select {
		case <-c.tokens:
		case <-c.stop: // closed: no limiter left, let the call through
		case <-ctx.Done():
			return ctx.Err()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path+"?"+q.Encode(), nil)
		if err != nil {
			return redact(err, c.key)
		}
		resp, err := c.http.Do(req)
		if err != nil {
			if attempt < 2 && ctx.Err() == nil {
				continue
			}
			return redact(err, c.key)
		}
		switch {
		case resp.StatusCode == http.StatusOK:
			err = json.NewDecoder(resp.Body).Decode(v)
			resp.Body.Close()
			return err
		case resp.StatusCode == http.StatusTooManyRequests && attempt < 5:
			wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			time.Sleep(time.Duration(max(wait, 1)) * time.Second)
			continue
		case resp.StatusCode == http.StatusNotFound:
			resp.Body.Close()
			return ErrNotFound
		case resp.StatusCode == http.StatusUnauthorized:
			resp.Body.Close()
			return ErrUnauthorized
		case resp.StatusCode >= 500 && attempt < 2:
			resp.Body.Close()
			time.Sleep(time.Second)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		resp.Body.Close()
		return fmt.Errorf("TMDB %s: %s %s", path, resp.Status, strings.TrimSpace(string(b)))
	}
}

// Check validates the API key.
func (c *Client) Check(ctx context.Context) error {
	var v map[string]any
	return c.get(ctx, "/configuration", nil, &v)
}

// ---- lookups -----------------------------------------------------------------------

// Find resolves an IMDb (tt…) or TVDB id to a TMDB id.
func (c *Client) Find(ctx context.Context, externalID, source string, tv bool) (int, error) {
	var r struct {
		Movies []struct{ ID int } `json:"movie_results"`
		TV     []struct{ ID int } `json:"tv_results"`
	}
	if err := c.get(ctx, "/find/"+url.PathEscape(externalID), url.Values{"external_source": {source}}, &r); err != nil {
		return 0, err
	}
	if tv && len(r.TV) > 0 {
		return r.TV[0].ID, nil
	}
	if !tv && len(r.Movies) > 0 {
		return r.Movies[0].ID, nil
	}
	return 0, ErrNotFound
}

type SearchResult struct {
	ID       int     `json:"id"`
	Title    string  `json:"title"`
	Name     string  `json:"name"`
	OrigT    string  `json:"original_title"`
	OrigN    string  `json:"original_name"`
	Date     string  `json:"release_date"`
	AirDate  string  `json:"first_air_date"`
	Poster   string  `json:"poster_path"`
	Backdrop string  `json:"backdrop_path"`
	Overview string  `json:"overview"`
	Pop      float64 `json:"popularity"`
	Vote     float64 `json:"vote_average"`
	Votes    int     `json:"vote_count"`
	GenreIDs []int   `json:"genre_ids"`
	Adult    bool    `json:"adult"`
}

func (r SearchResult) DisplayTitle() string {
	if r.Title != "" {
		return r.Title
	}
	return r.Name
}

// OriginalTitle: the title in the language it was made in.
func (r SearchResult) OriginalTitle() string {
	if r.OrigT != "" {
		return r.OrigT
	}
	return r.OrigN
}

func (r SearchResult) Year() int {
	d := r.Date
	if d == "" {
		d = r.AirDate
	}
	if len(d) >= 4 {
		y, _ := strconv.Atoi(d[:4])
		return y
	}
	return 0
}

func (r SearchResult) PosterURL() string { return img(imgPoster, r.Poster) }

// BackdropURL: the wide picture (w1280), "" without.
func (r SearchResult) BackdropURL() string { return img(imgBack, r.Backdrop) }

// Search finds movies (tv=false) or series by title and optional year.
// SearchAdult finds the movies TMDB flags as adult: only these, nothing else.
func (c *Client) SearchAdult(ctx context.Context, query, lang string) ([]SearchResult, error) {
	out := []SearchResult{}
	for page := 1; page <= 5 && len(out) < 20; page++ { // mixed with all other movies: page 1 may hold none
		var r struct {
			Results    []SearchResult `json:"results"`
			TotalPages int            `json:"total_pages"`
		}
		if err := c.get(ctx, "/search/movie", url.Values{"query": {query}, "language": {lang}, "include_adult": {"true"}, "page": {strconv.Itoa(page)}}, &r); err != nil {
			return nil, err
		}
		for _, x := range r.Results {
			if x.Adult {
				out = append(out, x)
			}
		}
		if page >= r.TotalPages {
			break
		}
	}
	return out, nil
}

func (c *Client) Search(ctx context.Context, query string, year int, tv bool, lang string) ([]SearchResult, error) {
	q := url.Values{"query": {query}, "language": {lang}, "include_adult": {"false"}}
	path := "/search/movie"
	if tv {
		path = "/search/tv"
		if year > 0 {
			q.Set("first_air_date_year", strconv.Itoa(year))
		}
	} else if year > 0 {
		q.Set("year", strconv.Itoa(year))
	}
	var r struct {
		Results []SearchResult `json:"results"`
	}
	if err := c.get(ctx, path, q, &r); err != nil {
		return nil, err
	}
	// A year can be off by one (festival vs. release date): retry without it.
	if len(r.Results) == 0 && year > 0 {
		return c.Search(ctx, query, 0, tv, lang)
	}
	return r.Results, nil
}

// ---- details -------------------------------------------------------------------------------

type Details struct {
	ID            int
	IMDB          string
	TVDB          int
	Title         string
	OriginalTitle string
	Overview      string
	Poster        string
	Backdrop      string
	Genres        []string
	GenreIDs      []int // TMDB's genre ids, the same in every language (Genres[i] is GenreIDs[i])
	Rating        float32
	Runtime       int
	ReleaseDate   string
	Actors        []string
	Director      string
	Trailer       string
	Seasons       []int
	// SeasonEpisodes: how many episodes TMDB has in each season (a series)
	SeasonEpisodes map[int]int
	Adult          bool   // TMDB flags it as adult
	Status         string // series: Returning Series, Ended, Canceled …; movies: Released, Post Production …
	// Certifications: the age rating per country (ISO code → "16", "PG-13"),
	// the countries that have one (certification.go).
	Certifications map[string]string
}

type detailsJSON struct {
	ID            int     `json:"id"`
	Adult         bool    `json:"adult"`
	IMDB          string  `json:"imdb_id"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	Overview      string  `json:"overview"`
	Poster        string  `json:"poster_path"`
	Backdrop      string  `json:"backdrop_path"`
	Vote          float32 `json:"vote_average"`
	Runtime       int     `json:"runtime"`
	RunTimes      []int   `json:"episode_run_time"`
	ReleaseDate   string  `json:"release_date"`
	FirstAir      string  `json:"first_air_date"`
	Status        string  `json:"status"`
	Genres        []struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"genres"`
	CreatedBy []struct {
		Name string `json:"name"`
	} `json:"created_by"`
	Credits struct {
		Cast []struct {
			Name string `json:"name"`
		} `json:"cast"`
		Crew []struct {
			Name string `json:"name"`
			Job  string `json:"job"`
		} `json:"crew"`
	} `json:"credits"`
	Videos struct {
		Results []struct {
			Key  string `json:"key"`
			Site string `json:"site"`
			Type string `json:"type"`
		} `json:"results"`
	} `json:"videos"`
	External struct {
		IMDB string `json:"imdb_id"`
		TVDB int    `json:"tvdb_id"`
	} `json:"external_ids"`
	Seasons []struct {
		Number       int `json:"season_number"`
		EpisodeCount int `json:"episode_count"`
	} `json:"seasons"`
	ReleaseDates struct { // movies
		Results []struct {
			Country string `json:"iso_3166_1"`
			Dates   []struct {
				Certification string `json:"certification"`
				Type          int    `json:"type"`
			} `json:"release_dates"`
		} `json:"results"`
	} `json:"release_dates"`
	ContentRatings struct { // series
		Results []struct {
			Country string `json:"iso_3166_1"`
			Rating  string `json:"rating"`
		} `json:"results"`
	} `json:"content_ratings"`
}

// certifications: a film's rating per country is that of its cinema release
// (types 2 and 3), else of any other release. A country can name several (a
// shorter cut, a later release): the highest age counts, and one Age cannot
// read never takes the place of one it can. A series' ratings likewise.
func (d *detailsJSON) certifications() map[string]string {
	out := map[string]string{}
	type rank struct {
		cinema bool
		age    int
	}
	best := map[string]rank{}
	add := func(country, text string, cinema bool) {
		age, ok := Age(country, text)
		if b, have := best[country]; !ok || have && (b.cinema && !cinema || b.cinema == cinema && b.age >= age) {
			return
		}
		best[country], out[country] = rank{cinema, age}, strings.TrimSpace(text)
	}
	for _, c := range d.ReleaseDates.Results {
		for _, r := range c.Dates {
			add(c.Country, r.Certification, r.Type == 2 || r.Type == 3)
		}
	}
	for _, c := range d.ContentRatings.Results {
		add(c.Country, c.Rating, false)
	}
	return out
}

func img(prefix, p string) string {
	if p == "" {
		return ""
	}
	return prefix + p
}

// Details fetches a movie or series in lang; empty overviews fall back to English.
func (c *Client) Details(ctx context.Context, id int, tv bool, lang string) (*Details, error) {
	path := "/movie/" + strconv.Itoa(id)
	if tv {
		path = "/tv/" + strconv.Itoa(id)
	}
	ratings := "release_dates" // the age ratings come with the same request
	if tv {
		ratings = "content_ratings"
	}
	q := url.Values{"language": {lang}, "append_to_response": {"credits,videos,external_ids," + ratings},
		"include_video_language": {lang[:2] + ",en,null"}}
	var d detailsJSON
	if err := c.get(ctx, path, q, &d); err != nil {
		return nil, err
	}
	if strings.TrimSpace(d.Overview) == "" && !strings.HasPrefix(lang, "en") {
		var en struct {
			Overview string `json:"overview"`
		}
		if c.get(ctx, path, url.Values{"language": {"en-US"}}, &en) == nil {
			d.Overview = en.Overview
		}
	}
	out := &Details{
		ID: d.ID, IMDB: firstNonEmpty(d.IMDB, d.External.IMDB), TVDB: d.External.TVDB,
		Title: firstNonEmpty(d.Title, d.Name), OriginalTitle: firstNonEmpty(d.OriginalTitle, d.OriginalName),
		Overview: d.Overview, Poster: img(imgPoster, d.Poster), Backdrop: img(imgBack, d.Backdrop),
		Adult: d.Adult, Rating: d.Vote, Runtime: d.Runtime, ReleaseDate: firstNonEmpty(d.ReleaseDate, d.FirstAir), Status: d.Status,
		Certifications: d.certifications(),
	}
	if out.Runtime == 0 && len(d.RunTimes) > 0 {
		out.Runtime = d.RunTimes[0]
	}
	for _, g := range d.Genres {
		out.Genres = append(out.Genres, g.Name)
		out.GenreIDs = append(out.GenreIDs, g.ID)
	}
	for i, a := range d.Credits.Cast {
		if i >= 6 {
			break
		}
		out.Actors = append(out.Actors, a.Name)
	}
	for _, cr := range d.Credits.Crew {
		if cr.Job == "Director" {
			out.Director = cr.Name
			break
		}
	}
	if out.Director == "" && len(d.CreatedBy) > 0 {
		out.Director = d.CreatedBy[0].Name
	}
	for _, v := range d.Videos.Results {
		if v.Site == "YouTube" && (v.Type == "Trailer" || out.Trailer == "") {
			out.Trailer = v.Key
			if v.Type == "Trailer" {
				break
			}
		}
	}
	for _, s := range d.Seasons {
		if out.SeasonEpisodes == nil {
			out.SeasonEpisodes = map[int]int{}
		}
		out.SeasonEpisodes[s.Number] = s.EpisodeCount
		out.Seasons = append(out.Seasons, s.Number)
	}
	return out, nil
}

type Episode struct {
	Season   int
	Episode  int
	Title    string
	Overview string
	AirDate  string
	Still    string
	Runtime  int
}

// Season returns the episodes of one season of a series.
func (c *Client) Season(ctx context.Context, tvID, season int, lang string) ([]Episode, error) {
	var r struct {
		Episodes []struct {
			Number   int    `json:"episode_number"`
			Season   int    `json:"season_number"`
			Name     string `json:"name"`
			Overview string `json:"overview"`
			AirDate  string `json:"air_date"`
			Still    string `json:"still_path"`
			Runtime  int    `json:"runtime"`
		} `json:"episodes"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(tvID)+"/season/"+strconv.Itoa(season), url.Values{"language": {lang}}, &r); err != nil {
		return nil, err
	}
	out := make([]Episode, 0, len(r.Episodes))
	for _, e := range r.Episodes {
		out = append(out, Episode{Season: e.Season, Episode: e.Number, Title: e.Name, Overview: e.Overview,
			AirDate: e.AirDate, Still: img(imgStill, e.Still), Runtime: e.Runtime})
	}
	return out, nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// Genre is one of TMDB's genres in a language.
type Genre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Genres lists TMDB's movie (or TV) genres with their names in a language.
// DiscoverAdult: popular movies TMDB flags as adult, walking a few pages.
func (c *Client) DiscoverAdult(ctx context.Context, lang string) ([]SearchResult, error) {
	out := []SearchResult{}
	for page := 1; page <= 5 && len(out) < 20; page++ {
		list, err := c.Discover(ctx, false, lang, url.Values{"include_adult": {"true"}, "sort_by": {"popularity.desc"}, "page": {strconv.Itoa(page)}})
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		for _, x := range list {
			if x.Adult {
				out = append(out, x)
			}
		}
	}
	return out, nil
}

// SeasonInfo: a season of a series, without its episodes.
type SeasonInfo struct {
	Number  int    `json:"season_number"`
	AirDate string `json:"air_date"`
}

// Seasons lists the seasons of a series.
func (c *Client) Seasons(ctx context.Context, tvID int) ([]SeasonInfo, error) {
	var r struct {
		Seasons []SeasonInfo `json:"seasons"`
	}
	if err := c.get(ctx, "/tv/"+strconv.Itoa(tvID), url.Values{}, &r); err != nil {
		return nil, err
	}
	return r.Seasons, nil
}

func (c *Client) GenreList(ctx context.Context, tv bool, language string) ([]Genre, error) {
	path := "/genre/movie/list"
	if tv {
		path = "/genre/tv/list"
	}
	var out struct {
		Genres []Genre `json:"genres"`
	}
	if err := c.get(ctx, path, url.Values{"language": {language}}, &out); err != nil {
		return nil, err
	}
	return out.Genres, nil
}

// ---- lists (suggestions) --------------------------------------------------------------

// Trending lists the movies (or series) trending this week.
func (c *Client) Trending(ctx context.Context, tv bool, lang string, page int) ([]SearchResult, error) {
	kind := "movie"
	if tv {
		kind = "tv"
	}
	return c.list(ctx, "/trending/"+kind+"/week", url.Values{"language": {lang}, "page": {strconv.Itoa(max(page, 1))}})
}

// Discover lists movies (or series) by TMDB's discover filters (q: with_original_language,
// sort_by, release_date.gte …); adult titles are left out.
func (c *Client) Discover(ctx context.Context, tv bool, lang string, q url.Values) ([]SearchResult, error) {
	path := "/discover/movie"
	if tv {
		path = "/discover/tv"
	}
	v := url.Values{"language": {lang}, "include_adult": {"false"}}
	for k, x := range q {
		v[k] = x
	}
	return c.list(ctx, path, v)
}

func (c *Client) list(ctx context.Context, path string, q url.Values) ([]SearchResult, error) {
	var r struct {
		Results []SearchResult `json:"results"`
	}
	if err := c.get(ctx, path, q, &r); err != nil {
		return nil, err
	}
	return r.Results, nil
}
