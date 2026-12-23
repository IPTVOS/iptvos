package storefront

import (
	"encoding/json"
	"reflect"
	"slices"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The languages of a section, text by text: which texts the main language
// has and another one lacks, and filling only those from another version of
// the section (what the copy bank wrote in that language). The other texts,
// images, links and settings stay as they are.

// MissingLangs lists the languages (of langs, def excluded) in which some
// text of a section is empty while def has it, in the order of langs.
func MissingLangs(sec store.SFSection, def string, langs []string) []string {
	v, err := Decode(sec)
	if err != nil {
		return nil
	}
	miss := map[string]bool{}
	eachL(reflect.ValueOf(v), func(m reflect.Value) {
		if mapText(m, def) == "" {
			return
		}
		for _, l := range langs {
			if l != def && mapText(m, l) == "" {
				miss[l] = true
			}
		}
	})
	var out []string
	for _, l := range langs {
		if miss[l] {
			out = append(out, l)
		}
	}
	return out
}

// FillMissing copies the texts in lang that sec lacks from src (a section of
// the same type and build) and returns the result; what sec has stays.
func FillMissing(sec, src store.SFSection, lang string) (store.SFSection, bool) {
	a, err := Decode(sec)
	if err != nil || src.Type != sec.Type {
		return sec, false
	}
	b, err := Decode(src)
	if err != nil {
		return sec, false
	}
	changed := false
	fillL(reflect.ValueOf(a), reflect.ValueOf(b), lang, &changed)
	if !changed {
		return sec, false
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return sec, false
	}
	sec.Data = raw
	return sec, true
}

// FillMissingL is FillMissing for one text: dst gets src's text in lang when
// it has none.
func FillMissingL(dst, src L, lang string) (L, bool) {
	if dst[lang] != "" || src[lang] == "" {
		return dst, false
	}
	out := L{}
	for k, v := range dst {
		out[k] = v
	}
	out[lang] = src[lang]
	return out, true
}

var stringMap = reflect.TypeOf(L(nil))

// eachL calls fn with every text (an L) in a section's data.
func eachL(v reflect.Value, fn func(reflect.Value)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			eachL(v.Elem(), fn)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			eachL(v.Field(i), fn)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			eachL(v.Index(i), fn)
		}
	case reflect.Map:
		if v.Type() == stringMap {
			fn(v)
		}
	}
}

// mapText is m[key] of a text ("" when there is none).
func mapText(m reflect.Value, key string) string {
	if m.IsNil() {
		return ""
	}
	if x := m.MapIndex(reflect.ValueOf(key)); x.IsValid() {
		return x.String()
	}
	return ""
}

// fillL walks a and b side by side and fills the texts of a that are empty
// in lang from b (lists as far as both have items).
func fillL(a, b reflect.Value, lang string, changed *bool) {
	switch a.Kind() {
	case reflect.Pointer:
		if !a.IsNil() && !b.IsNil() {
			fillL(a.Elem(), b.Elem(), lang, changed)
		}
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			fillL(a.Field(i), b.Field(i), lang, changed)
		}
	case reflect.Slice:
		for i := 0; i < min(a.Len(), b.Len()); i++ {
			fillL(a.Index(i), b.Index(i), lang, changed)
		}
	case reflect.Map:
		if a.Type() != stringMap || !a.CanSet() {
			return
		}
		src := mapText(b, lang)
		if src == "" || mapText(a, lang) != "" {
			return
		}
		if a.IsNil() {
			a.Set(reflect.MakeMap(a.Type()))
		}
		a.SetMapIndex(reflect.ValueOf(lang), reflect.ValueOf(src))
		*changed = true
	}
}

// LangsOf is the languages a storefront writes in, its main one first.
func LangsOf(f *store.Storefront) []string {
	out := []string{f.DefaultLang}
	for _, l := range f.Langs {
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}
