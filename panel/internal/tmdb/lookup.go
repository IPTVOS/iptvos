package tmdb

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	linkRe   = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.)?themoviedb\.org/(movie|tv)/(\d{1,9})(?:\D|$)`)
	idRe     = regexp.MustCompile(`(?i)^(?:tmdb(?:id)?\s*[:=-]?\s*|[{\[]tmdb(?:id)?[-=])(\d{1,9})[}\]]?$`)
	numberRe = regexp.MustCompile(`^\d{1,9}$`)
)

// reference reads a title's number from what was typed into a search: a
// themoviedb.org link, "tmdb 123", "{tmdb-123}" or a number alone, which may
// also be a title ("1917": only is false). ok is false for anything else and
// for a link of the other kind, which only is true for.
func reference(text string, tv bool) (id int, only, ok bool) {
	text = strings.TrimSpace(text)
	if m := linkRe.FindStringSubmatch(text); m != nil {
		id, _ = strconv.Atoi(m[2])
		return id, true, strings.EqualFold(m[1], "tv") == tv
	}
	if m := idRe.FindStringSubmatch(text); m != nil {
		id, _ = strconv.Atoi(m[1])
		return id, true, id > 0
	}
	if numberRe.MatchString(text) {
		id, _ = strconv.Atoi(text)
		return id, false, id > 0
	}
	return 0, false, false
}

// Lookup is Search that also takes a title's TMDB number or its
// themoviedb.org link: that title, first or alone.
func (c *Client) Lookup(ctx context.Context, query string, year int, tv bool, lang string) ([]SearchResult, error) {
	id, only, ok := reference(query, tv)
	if only && !ok {
		return nil, nil // the link of a series for a movie, or the other way round
	}
	var out []SearchResult
	if ok {
		path := "/movie/"
		if tv {
			path = "/tv/"
		}
		var r SearchResult
		err := c.get(ctx, path+strconv.Itoa(id), map[string][]string{"language": {lang}}, &r)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if err == nil {
			out = append(out, r)
		}
		if only {
			return out, nil
		}
	}
	found, err := c.Search(ctx, query, year, tv, lang)
	if err != nil {
		return nil, err
	}
	for _, r := range found {
		if len(out) == 0 || r.ID != out[0].ID {
			out = append(out, r)
		}
	}
	return out, nil
}
