package storefront

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func cleanOne(t *testing.T, typ, data string) (store.SFSection, error) {
	t.Helper()
	out, err := Clean([]store.SFSection{{Type: typ, ID: typ + "-1", Data: json.RawMessage(data)}})
	if err != nil {
		return store.SFSection{}, err
	}
	return out[0], nil
}

// A section picture is an upload of the storefront; its alt text is kept
// with it and dropped without it.
func TestCleanPicture(t *testing.T) {
	sec, err := cleanOne(t, "features", `{"image":"/sf/media/north/0123456789abcdef.webp","image_alt":{"en":"  A sofa  "},"items":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	var f Features
	if err := json.Unmarshal(sec.Data, &f); err != nil || f.Image != "/sf/media/north/0123456789abcdef.webp" || f.ImageAlt["en"] != "A sofa" {
		t.Fatalf("picture not kept: %s (%v)", sec.Data, err)
	}
	sec, err = cleanOne(t, "cta", `{"image_alt":{"en":"Nothing"},"target":"trial"}`)
	if err != nil || strings.Contains(string(sec.Data), "image_alt") {
		t.Fatalf("alt text without a picture kept: %s (%v)", sec.Data, err)
	}
	for _, typ := range []string{"features", "devices", "how", "richtext", "cta"} {
		if _, err := cleanOne(t, typ, `{"image":"https://img.example/a.webp"}`); err == nil {
			t.Errorf("%s: an image that is not an upload is taken", typ)
		}
	}
}

// A comparison keeps the rows it knows, once each, in the order given.
func TestCleanCompare(t *testing.T) {
	sec, err := cleanOne(t, "compare", `{"title":{"en":"  Side by side "},"rows":["features","price","nope","price","price_typed"],"category_ids":[3],"prices":[1]}`)
	if err != nil {
		t.Fatal(err)
	}
	var d Compare
	if err := json.Unmarshal(sec.Data, &d); err != nil {
		t.Fatal(err)
	}
	if d.Title["en"] != "Side by side" || strings.Join(d.Rows, ",") != "features,price" || len(d.CategoryIDs) != 1 {
		t.Errorf("tidied: %+v", d)
	}
	if strings.Contains(string(sec.Data), "prices") {
		t.Errorf("an unknown field is stored: %s", sec.Data)
	}
	if got := Text(sec, "en", "en"); got != "Side by side\n" {
		t.Errorf("the words of a comparison are its title and intro, got %q", got)
	}
	if _, err := cleanOne(t, "compare", `{"title":{"en":"`+strings.Repeat("x", maxShort+1)+`"}}`); err == nil {
		t.Error("a title over the limit passes")
	}
}

// Troubleshooting is checked like the other lists, and all its words count.
func TestCleanTroubleshoot(t *testing.T) {
	sec, err := cleanOne(t, "troubleshoot", `{"title":{"en":"If it stops"},"items":[{"problem":{"en":" Black screen "},"first":{"en":"Restart."}}],"checklist":[{"en":"Your device"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := Text(sec, "en", "en"); got != "If it stops\nBlack screen\nRestart.\nYour device\n" {
		t.Errorf("words: %q", got)
	}
	items := strings.Repeat(`{"problem":{"en":"x"},"first":{"en":"y"}},`, 11)
	if _, err := cleanOne(t, "troubleshoot", `{"items":[`+strings.TrimSuffix(items, ",")+`]}`); err == nil {
		t.Error("11 problems pass")
	}
	if _, err := cleanOne(t, "troubleshoot", `{"checklist":[{},{},{},{},{},{},{}]}`); err == nil {
		t.Error("7 points to send pass")
	}
	if _, err := cleanOne(t, "troubleshoot", `{"items":[{"problem":{"en":"`+strings.Repeat("x", maxShort+1)+`"}}]}`); err == nil {
		t.Error("a problem over the limit passes")
	}
}

// The limits count characters, as the editor does: a headline of 200
// letters with two bytes each passes, one more letter does not.
func TestCleanCountsCharacters(t *testing.T) {
	if _, err := cleanOne(t, "cta", `{"headline":{"tr":"`+strings.Repeat("ş", maxShort)+`"}}`); err != nil {
		t.Errorf("200 characters of 2 bytes: %v", err)
	}
	if _, err := cleanOne(t, "cta", `{"headline":{"tr":"`+strings.Repeat("ş", maxShort+1)+`"}}`); err == nil {
		t.Error("201 characters pass")
	}
	if _, err := cleanOne(t, "faq", `{"items":[{"q":{"en":"`+strings.Repeat("ü", 300)+`"},"a":{"en":"`+strings.Repeat("ö", 3000)+`"}}]}`); err != nil {
		t.Errorf("a question of 300 and an answer of 3000 characters: %v", err)
	}
}
