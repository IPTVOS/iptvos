package store

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestHelpSearchWords: short words ("TV", "4K") are found too, where a word
// begins; with a longer word in the search they only sort.
func TestHelpSearchWords(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	const device = "kb-search-test"
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM kb_articles WHERE device = $1`, device) }
	clean()
	defer clean()
	names := map[int]string{}
	for i, a := range []KBArticle{
		{Title: "Watch on a smart TV", Body: "Open the app.",
			Translations: json.RawMessage(`{"de": {"title": "Fernsehen", "body": "App starten.\nzu Hause ansehen"}, "tr": {"title": "", "body": ""}}`)},
		{Title: "Pictures in 4K", Body: "Your line needs 25 Mbit/s."},
		{Title: "Forgotten password", Body: "Use the link in the outvoted form, 100% free."},
		{Title: "Restart the app", Body: "Close it on the device and open it."},
	} {
		a.Kind, a.Audience, a.Device, a.Published, a.Sort = "article", "all", device, true, 9000+i
		saved, err := s.SaveKBArticle(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		names[saved.ID] = strconv.Itoa(i + 1)
	}
	for q, want := range map[string]string{
		"tv":                  "1", // not "outvoted"
		"4K":                  "2",
		"tv?":                 "1",
		"password":            "3",
		"is the app on my tv": "1 4 3", // "the" and "app" select, the rest sorts
		"100%":                "3",
		"xq":                  "",
		"":                    "1 2 3 4",
		"?":                   "1 2 3 4",
		"fernsehen":           "1",
		"zu":                  "1", // where a line begins
		"tr":                  "",  // the languages and the fields' names are not text
		"ti":                  "",
		"title":               "",
		"body":                "",
	} {
		list, err := s.KBArticles(ctx, KBFilter{Query: q})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var got []string
		for _, a := range list {
			if n := names[a.ID]; n != "" {
				got = append(got, n)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: articles %v, want %s", q, got, want)
		}
	}
}
