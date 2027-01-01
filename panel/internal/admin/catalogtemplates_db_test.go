package admin

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Every ready template is complete and accepted in the five languages.
func TestReadyTemplates(t *testing.T) {
	for _, lang := range []string{"en", "de", "es", "fr", "tr", "xx", ""} {
		for _, r := range readyContent(lang) {
			if msg := (&Handler{}).checkContent(&r.CatalogContent); msg != "" {
				t.Errorf("%s %s: %s", lang, r.Key, msg)
			}
			seen := map[string]bool{}
			for _, c := range r.Categories {
				if k := c.Type + strings.ToLower(c.Name); seen[k] {
					t.Errorf("%s %s: %s twice", lang, r.Key, c.Name)
				} else {
					seen[k] = true
				}
			}
			for _, b := range r.Bouquets {
				if len(b.Categories) == 0 {
					t.Errorf("%s %s: bouquet %s is empty", lang, r.Key, b.Name)
				}
			}
		}
	}
	bad := store.CatalogContent{Categories: []store.TemplateCategory{{Name: "A", Type: "live"}}, Bouquets: []store.TemplateBouquet{{Name: "B", Categories: []int{1}}}}
	if (&Handler{}).checkContent(&bad) == "" {
		t.Error("a bouquet may name a category that is not there")
	}
}

// A template makes what is missing and leaves what is there; the operator's
// own one holds the categories made by hand and brings them back.
func TestCatalogTemplates(t *testing.T) {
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
	st := store.New(pool)
	tag := fmt.Sprint(time.Now().UnixNano())
	in := store.CatalogContent{
		Categories: []store.TemplateCategory{{Name: "News " + tag, Type: "live"}, {Name: "Late " + tag, Type: "live", Adult: true}, {Name: "News " + tag, Type: "vod", Language: "de-DE"}},
		Bouquets:   []store.TemplateBouquet{{Name: "Basic " + tag, Categories: []int{0, 2}}, {Name: "Empty " + tag}},
	}
	if c, b, err := st.ApplyCatalogContent(ctx, in); err != nil || c != 3 || b != 2 {
		t.Fatalf("made %d %d %v", c, b, err)
	}
	// again, in other letters, with one more bouquet over an existing category
	again := in
	again.Categories = slices.Clone(in.Categories)
	again.Categories[0].Name = strings.ToUpper(in.Categories[0].Name)
	again.Bouquets = []store.TemplateBouquet{{Name: "basic " + tag, Categories: []int{1}}, {Name: "More " + tag, Categories: []int{0}}}
	if c, b, err := st.ApplyCatalogContent(ctx, again); err != nil || c != 0 || b != 1 {
		t.Fatalf("again: %d %d %v", c, b, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO categories (name, category_type, auto_rule) VALUES ($1, 'vod', '{"library":1,"type":"genre","genre":1}')`, "Auto "+tag); err != nil {
		t.Fatal(err)
	}
	own, err := st.SaveCatalogTemplate(ctx, "Mine "+tag)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCatalogTemplate(ctx, "Mine "+tag); err != store.ErrConflict {
		t.Errorf("the name again: %v", err)
	}
	list, err := st.CatalogTemplates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(x store.CatalogTemplate) bool { return x.ID == own.ID })
	if i < 0 {
		t.Fatal("the template is not listed")
	}
	got := list[i]
	var names []string
	for _, b := range got.Bouquets {
		if strings.HasSuffix(b.Name, tag) {
			s := strings.Fields(b.Name)[0]
			for _, p := range b.Categories {
				c := got.Categories[p]
				s += fmt.Sprintf(" %s/%s", strings.Fields(c.Name)[0], c.Type)
			}
			names = append(names, s)
		}
	}
	slices.Sort(names)
	if want := "Basic News/live News/vod|Empty|More News/live"; strings.Join(names, "|") != want {
		t.Errorf("bouquets %q, want %q", strings.Join(names, "|"), want)
	}
	for _, c := range got.Categories {
		if c.Name == "Auto "+tag {
			t.Error("an automatic category is in the template")
		}
		if c.Name == "Late "+tag && !c.Adult || c.Name == "News "+tag && c.Type == "vod" && c.Language != "de-DE" {
			t.Errorf("%+v", c)
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM bouquets WHERE name LIKE '%' || $1; `, tag); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM categories WHERE name LIKE '%' || $1`, tag); err != nil {
		t.Fatal(err)
	}
	if c, b, err := st.ApplyCatalogContent(ctx, got.CatalogContent); err != nil || c != 3 || b != 3 {
		t.Errorf("brought back: %d %d %v", c, b, err)
	}
	if err := st.DeleteCatalogTemplate(ctx, own.ID); err != nil {
		t.Error(err)
	}
	if err := st.DeleteCatalogTemplate(ctx, own.ID); err != store.ErrNotFound {
		t.Errorf("deleted twice: %v", err)
	}
}
