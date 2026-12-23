package analytics

import (
	"net/http/httptest"
	"testing"
)

// The panel's API client puts the interface's language on every request as
// "lang": that is no filter. The visitors' language is asked for as "language".
func TestQueryOfLanguageParam(t *testing.T) {
	q := QueryOf(httptest.NewRequest("GET", "/x?range=today&lang=en", nil))
	if len(q.Filters) != 0 {
		t.Fatalf("the interface's language became a filter: %v", q.Filters)
	}
	q = QueryOf(httptest.NewRequest("GET", "/x?range=today&lang=en&language=de&country=DE", nil))
	if q.Filters["lang"] != "de" || q.Filters["country"] != "DE" || len(q.Filters) != 2 {
		t.Fatalf("filters: %v", q.Filters)
	}
}
