package i18n

import (
	"regexp"
	"strings"
	"testing"
)

// TestEvent: a notification's or an incident's title is never its key. A
// health check without its own notify.health_X text uses admin.issue_X, its
// notify.resolved_X says "Resolved: <title>"; own texts stay as they are.
func TestEvent(t *testing.T) {
	b, err := Load("en")
	if err != nil {
		t.Fatal(err)
	}
	if got := b.Event("en", "notify.health_cpu", "server", "Main", "value", "97"); got != b.T("en", "notify.health_cpu", "server", "Main", "value", "97") {
		t.Errorf("own text: %q", got)
	}
	args := []string{"server", "Main", "url", "http://tv.example.com"}
	issue := b.T("en", "admin.issue_stream_http", args...)
	if got := b.Event("en", "notify.health_stream_http", args...); got != issue {
		t.Errorf("health fallback: %q, want %q", got, issue)
	}
	if got := b.Event("en", "notify.resolved_stream_http", args...); got != "Resolved: "+issue {
		t.Errorf("resolved fallback: %q", got)
	}
	if got := b.Event("en", "notify.nothing_like_this"); got != "notify.nothing_like_this" {
		t.Errorf("unknown key: %q", got)
	}
	// every health check has a title, raised and resolved, in every language;
	// a resolved event carries no value and no error (notify/watch.go), and
	// its title shows no placeholder for them
	all := map[string]string{}
	for _, msg := range b.messages[b.Default()] {
		for _, m := range placeholder.FindAllStringSubmatch(msg, -1) {
			all[m[1]] = "x"
		}
	}
	var raised, resolved []string
	for k := range all {
		raised = append(raised, k, "x")
		if k != "value" && k != "error" {
			resolved = append(resolved, k, "x")
		}
	}
	for _, lang := range b.Supported() {
		for key := range b.messages[b.Default()] {
			check, ok := strings.CutPrefix(key, "admin.issue_")
			if !ok {
				continue
			}
			if got := b.Event(lang, "notify.health_"+check, raised...); strings.HasPrefix(got, "notify.") || strings.Contains(got, "{") {
				t.Errorf("%s notify.health_%s: %q", lang, check, got)
			}
			if got := b.Event(lang, "notify.resolved_"+check, resolved...); strings.HasPrefix(got, "notify.") || strings.Contains(got, "{value}") || strings.Contains(got, "{error}") {
				t.Errorf("%s notify.resolved_%s: %q", lang, check, got)
			}
		}
	}
}

var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)
