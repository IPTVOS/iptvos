package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
)

// TestStyleFilesAreServed: every file the panel's style sheet loads has a route.
func TestStyleFilesAreServed(t *testing.T) {
	css, err := os.ReadFile("../../ui/src/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux)
	found := regexp.MustCompile(`url\('(/static/[^']+)'\)`).FindAllSubmatch(css, -1)
	if len(found) == 0 {
		t.Fatal("no files in the style sheet: is it still read right?")
	}
	for _, m := range found {
		path := string(m[1])
		if _, pattern := mux.Handler(httptest.NewRequest("GET", path, nil)); pattern == "" {
			t.Errorf("%s has no route", path)
		}
	}
}
