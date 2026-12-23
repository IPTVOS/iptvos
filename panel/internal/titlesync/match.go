// Package titlesync keeps channel names in line with their provider: a
// channel with title sync on takes the name the provider's playlist gives it.
// It costs one playlist download per provider and run – never a stream
// connection.
package titlesync

import (
	"net/url"
	"regexp"
	"strings"
)

// Entry is a channel of the provider's playlist.
type Entry struct {
	Name string
	URL  string
}

// Channel is a panel channel with title sync on.
type Channel struct {
	ID   int64
	Name string
	URL  string // source URL
}

// Rename is a name change to apply.
type Rename struct {
	ID      int64  `json:"id"`
	OldName string `json:"old_name"`
	NewName string `json:"new_name"`
}

// xcPath matches Xtream Codes stream URLs: /live/u/p/123.ts, /u/p/123, /movie/u/p/123.mkv
var xcPath = regexp.MustCompile(`^/(?:live/|movie/|series/)?[^/]+/[^/]+/(\d+)(?:\.[A-Za-z0-9]{1,5})?$`)

// xcKey is "host|kind|id" of an Xtream Codes URL ("" otherwise): it stays the
// same when the line's username / password change.
func xcKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	m := xcPath.FindStringSubmatch(u.Path)
	if m == nil {
		return ""
	}
	kind := "live"
	switch {
	case strings.HasPrefix(u.Path, "/movie/"):
		kind = "movie"
	case strings.HasPrefix(u.Path, "/series/"):
		kind = "series"
	}
	return strings.ToLower(u.Hostname()) + "|" + kind + "|" + m[1]
}

// cleanName is how a provider name is applied (whitespace tidied).
func cleanName(s string) string { return strings.Join(strings.Fields(s), " ") }

// Match finds the channels whose provider name differs from theirs: by exact
// source URL, else by the Xtream Codes channel id. Channels not found in the
// playlist (removed at the provider) and empty names are left alone.
func Match(channels []Channel, entries []Entry) []Rename {
	byURL := make(map[string]string, len(entries))
	byXC := make(map[string]string, len(entries))
	for _, e := range entries {
		name := cleanName(e.Name)
		if name == "" {
			continue
		}
		byURL[strings.TrimSpace(e.URL)] = name
		if k := xcKey(e.URL); k != "" {
			byXC[k] = name
		}
	}
	var out []Rename
	for _, c := range channels {
		name, ok := byURL[strings.TrimSpace(c.URL)]
		if !ok {
			if k := xcKey(c.URL); k != "" {
				name, ok = byXC[k]
			}
		}
		if !ok || name == c.Name || len(name) > 200 {
			continue
		}
		out = append(out, Rename{ID: c.ID, OldName: c.Name, NewName: name})
	}
	return out
}
