package tmdb

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type fakeAPI map[string]string

func (f fakeAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := f[r.URL.Path]
	code := http.StatusOK
	if !ok {
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestLookup(t *testing.T) {
	c := New("k", 50)
	defer c.Close()
	c.http.Transport = fakeAPI{
		"/3/movie/1917":   `{"id":1917,"title":"Number"}`,
		"/3/movie/27205":  `{"id":27205,"title":"Example Movie","release_date":"2010-07-15"}`,
		"/3/tv/4711":      `{"id":4711,"name":"Example Show"}`,
		"/3/search/movie": `{"results":[{"id":5,"title":"1917"},{"id":1917,"title":"Number"}]}`,
		"/3/search/tv":    `{"results":[{"id":6,"name":"Found"}]}`,
	}
	for _, x := range []struct {
		q    string
		tv   bool
		want []int
	}{
		{"https://www.themoviedb.org/movie/27205-example-movie?language=de", false, []int{27205}},
		{"themoviedb.org/tv/4711", true, []int{4711}},
		{"https://www.themoviedb.org/tv/4711", false, nil}, // a series' link for a movie
		{"tmdb 27205", false, []int{27205}}, {"{tmdb-27205}", false, []int{27205}}, {"tmdb:99", false, nil},
		{"1917", false, []int{1917, 5}}, // the number, and the title
		{"99", false, []int{5, 1917}}, {"Example", false, []int{5, 1917}}, {"Example", true, []int{6}},
	} {
		res, err := c.Lookup(context.Background(), x.q, 0, x.tv, "en-US")
		if err != nil {
			t.Fatal(err)
		}
		var got []int
		for _, r := range res {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, x.want) {
			t.Errorf("%q tv=%v: %v, want %v", x.q, x.tv, got, x.want)
		}
	}
}
