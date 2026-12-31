// Package i18n provides JSON-file based translations.
//
// Every user-facing string (API errors, panel/UI text, log messages) is looked
// up by key. To add a language, drop a new <code>.json file into locales/
// (e.g. de.json) with the same keys as en.json and rebuild. Missing keys fall
// back to the default language, then to the key itself.
package i18n

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"golang.org/x/text/language"
)

//go:embed locales/*.json
var localeFS embed.FS

type Bundle struct {
	def      atomic.Pointer[string] // default language (Settings › General, changes at runtime)
	codes    []string               // codes[0] is the default language at start
	messages map[string]map[string]string
	matcher  language.Matcher
}

func Load(defaultLang string) (*Bundle, error) {
	entries, err := fs.ReadDir(localeFS, "locales")
	if err != nil {
		return nil, err
	}
	b := &Bundle{messages: map[string]map[string]string{}}
	b.def.Store(&defaultLang)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		code := strings.TrimSuffix(e.Name(), ".json")
		if _, err := language.Parse(code); err != nil {
			return nil, fmt.Errorf("locale %s: invalid language code: %w", e.Name(), err)
		}
		data, err := localeFS.ReadFile("locales/" + e.Name())
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("locale %s: %w", e.Name(), err)
		}
		b.messages[code] = m
	}
	if _, ok := b.messages[defaultLang]; !ok {
		return nil, fmt.Errorf("default language %q has no locale file", defaultLang)
	}

	b.codes = []string{defaultLang}
	var others []string
	for code := range b.messages {
		if code != defaultLang {
			others = append(others, code)
		}
	}
	sort.Strings(others)
	b.codes = append(b.codes, others...)

	tags := make([]language.Tag, len(b.codes))
	for i, code := range b.codes {
		tags[i] = language.MustParse(code)
	}
	b.matcher = language.NewMatcher(tags)
	return b, nil
}

func (b *Bundle) Default() string { return *b.def.Load() }

// SetDefault changes the default language; unknown codes are ignored.
func (b *Bundle) SetDefault(lang string) {
	if _, ok := b.messages[lang]; ok && lang != b.Default() {
		b.def.Store(&lang)
	}
}

// Supported returns the language codes, the default language first.
func (b *Bundle) Supported() []string {
	def := b.Default()
	out := []string{def}
	for _, c := range b.codes {
		if c != def {
			out = append(out, c)
		}
	}
	return out
}

// Match maps a BCP 47 tag or an Accept-Language header value to a supported
// language code. It returns "" when nothing matches confidently.
func (b *Bundle) Match(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	tags, _, err := language.ParseAcceptLanguage(input)
	if err != nil || len(tags) == 0 {
		return ""
	}
	_, idx, conf := b.matcher.Match(tags...)
	if conf == language.No {
		return ""
	}
	return b.codes[idx]
}

// Resolve returns the first candidate that matches a supported language,
// falling back to the default language.
func (b *Bundle) Resolve(candidates ...string) string {
	for _, c := range candidates {
		if code := b.Match(c); code != "" {
			return code
		}
	}
	return b.Default()
}

// ForRequest picks the language for a request. Priority: ?lang= query
// parameter, the user's stored preference, Accept-Language, default.
func (b *Bundle) ForRequest(r *http.Request, userPref string) string {
	return b.Resolve(r.URL.Query().Get("lang"), userPref, r.Header.Get("Accept-Language"))
}

// T translates key into lang. args are key/value pairs that replace {key}
// placeholders in the message.
func (b *Bundle) T(lang, key string, args ...string) string {
	msg, ok := b.messages[lang][key]
	if !ok {
		if msg, ok = b.messages[b.Default()][key]; !ok {
			msg = key
		}
	}
	if len(args) < 2 {
		return msg
	}
	pairs := make([]string, 0, len(args))
	for i := 0; i+1 < len(args); i += 2 {
		pairs = append(pairs, "{"+args[i]+"}", args[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

// ErrorText is an event's error: its text when it is given as a text's key.
func (b *Bundle) ErrorText(lang, msg string) string {
	if b.has(lang, msg) {
		return b.T(lang, msg)
	}
	return msg
}

// Event renders the title of a notification event or an incident (notify.*),
// with the fallbacks health events need: a health check's "notify.health_X"
// without its own text uses the check's own "admin.issue_X", and its
// "notify.resolved_X" without one says "Resolved: <that title>". Without a
// text at all the key is returned, as T does.
func (b *Bundle) Event(lang, key string, args ...string) string {
	for i := 0; i+1 < len(args); i += 2 {
		if args[i] == "error" {
			args = slices.Clone(args)
			args[i+1] = b.ErrorText(lang, args[i+1])
		}
	}
	if b.has(lang, key) {
		return b.T(lang, key, args...)
	}
	if s, ok := strings.CutPrefix(key, "notify.health_"); ok && b.has(lang, "admin.issue_"+s) {
		return b.T(lang, "admin.issue_"+s, args...)
	}
	if s, ok := strings.CutPrefix(key, "notify.resolved_"); ok {
		if title := b.Event(lang, "notify.health_"+s, args...); title != "notify.health_"+s {
			// a resolved event drops the old value and error: drop their placeholders too
			title = strings.TrimSpace(leftOver.ReplaceAllString(title, ""))
			return b.T(lang, "notify.resolved_fallback", "title", title)
		}
	}
	return b.T(lang, key, args...)
}

// leftOver: a placeholder no argument filled, with its lead-in (" – {error}",
// ": {value}", " ({error})").
var leftOver = regexp.MustCompile(`\s*(?:[–:,-]\s*)?\(?\{[a-z_]+\}\)?`)

// has: a text for key in lang or in the default language.
func (b *Bundle) has(lang, key string) bool {
	if _, ok := b.messages[lang][key]; ok {
		return true
	}
	_, ok := b.messages[b.Default()][key]
	return ok
}

// Messages returns every message for lang whose key has one of the prefixes,
// with default-language fallbacks filled in.
func (b *Bundle) Messages(lang string, prefixes ...string) map[string]string {
	out := map[string]string{}
	for _, code := range []string{b.Default(), lang} {
		for k, v := range b.messages[code] {
			for _, p := range prefixes {
				if strings.HasPrefix(k, p) {
					out[k] = v
					break
				}
			}
		}
	}
	return out
}

type ctxKey struct{}

func WithLang(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, ctxKey{}, lang)
}

func LangFrom(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(string)
	return s
}

// AddModule merges a paid module's own texts (docs/modules.md): fsys holds
// one <lang>.json per language of the bundle, and every key starts with
// "m.<key>." – a module never replaces a text of the panel. Called once at
// start, before the bundle is used (the bundle is not locked).
func (b *Bundle) AddModule(key string, fsys fs.FS) error {
	prefix := "m." + key + "."
	read := map[string]map[string]string{}
	for code := range b.messages { // all checked first: nothing is merged from a module with a fault
		data, err := fs.ReadFile(fsys, code+".json")
		if err != nil {
			return fmt.Errorf("module %s: locale %s: %w", key, code, err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(data, &m); err != nil {
			return fmt.Errorf("module %s: locale %s: %w", key, code, err)
		}
		for k := range m {
			if !strings.HasPrefix(k, prefix) {
				return fmt.Errorf("module %s: locale %s: key %q is not below %s", key, code, k, prefix)
			}
		}
		read[code] = m
	}
	for code, m := range read {
		for k, v := range m {
			b.messages[code][k] = v
		}
	}
	return nil
}
