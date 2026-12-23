package i18n

import (
	"testing"
	"testing/fstest"
)

func TestAddModule(t *testing.T) {
	b, err := Load("en")
	if err != nil {
		t.Fatal(err)
	}
	all := fstest.MapFS{}
	for _, c := range b.Supported() {
		all[c+".json"] = &fstest.MapFile{Data: []byte(`{"m.apps.title":"Apps ` + c + `"}`)}
	}
	if err := b.AddModule("apps", all); err != nil {
		t.Fatal(err)
	}
	if b.T("de", "m.apps.title") != "Apps de" || b.Messages("tr", "m.")["m.apps.title"] != "Apps tr" {
		t.Fatal("module texts not merged")
	}
	bad := fstest.MapFS{}
	for k, v := range all {
		bad[k] = v
	}
	bad["en.json"] = &fstest.MapFile{Data: []byte(`{"admin.nav_section_modules":"x"}`)}
	if err := b.AddModule("apps", bad); err == nil || b.T("en", "admin.nav_section_modules") == "x" {
		t.Fatal("a module replaced a panel text")
	}
	delete(all, "fr.json")
	if err := b.AddModule("apps", all); err == nil {
		t.Fatal("a missing language passed")
	}
}
