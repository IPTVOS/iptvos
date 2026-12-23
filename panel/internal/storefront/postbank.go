package storefront

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sync"
)

// The post bank (posts.json, next to the copy bank) holds the demo posts a
// storefront is given: help articles, device guides, blog and news posts,
// each in every language of the panel, with tags, a tone (formal, friendly,
// short) and a picture of the demo set that suits it. A new storefront gets
// a few of them at random (fill), the editor adds one more on request; both
// are stored marked as sample until the owner rewrites them.

//go:embed posts.json
var postsJSON []byte

// PostLangs are the languages every post of the bank is written in.
var PostLangs = []string{"en", "de", "tr", "es", "fr"}

// postTones are the tone families of the bank (as in the copy bank).
var postTones = []string{"formal", "friendly", "short"}

// postHeroes are the pictures of the demo set a post may suggest.
var postHeroes = []string{"ember", "velvet", "aurora", "floodlight", "velocity", "volt", "morning", "paper", "blocks", "pop", "slate", "dusk"}

var postSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// bankPost is one post of the bank in every language.
type bankPost struct {
	Kind                 string   `json:"kind"`
	Slug                 string   `json:"slug"`
	Tone                 string   `json:"tone"`
	Tags                 []string `json:"tags"`
	Hero                 string   `json:"hero"`
	Title, Summary, Body cv
}

var (
	postsOnce sync.Once
	posts     []bankPost
	postsErr  error
)

func loadPosts() ([]bankPost, error) {
	postsOnce.Do(func() { posts, postsErr = parsePosts(postsJSON) })
	return posts, postsErr
}

// parsePosts reads a post bank and checks every post: a known kind, tone and
// picture, a slug a post may have (once), and a title and a text in every
// language.
func parsePosts(data []byte) ([]bankPost, error) {
	var list []bankPost
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("post bank: %w", err)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("post bank: no posts")
	}
	slugs := map[string]bool{}
	for i := range list {
		p := &list[i]
		switch {
		case !slices.Contains([]string{"blog", "news", "offer", "help"}, p.Kind):
			return nil, fmt.Errorf("post bank: %s: kind %q", p.Slug, p.Kind)
		case !postSlugRe.MatchString(p.Slug) || len(p.Slug) > 80 || slugs[p.Slug]:
			return nil, fmt.Errorf("post bank: slug %q", p.Slug)
		case !slices.Contains(postTones, p.Tone):
			return nil, fmt.Errorf("post bank: %s: tone %q", p.Slug, p.Tone)
		case !slices.Contains(postHeroes, p.Hero):
			return nil, fmt.Errorf("post bank: %s: picture %q", p.Slug, p.Hero)
		}
		slugs[p.Slug] = true
		for _, l := range PostLangs {
			if p.Title.Text[l] == "" || p.Body.Text[l] == "" {
				return nil, fmt.Errorf("post bank: %s: no %s text", p.Slug, l)
			}
		}
	}
	return list, nil
}

// SamplePost is a demo post of a storefront in one language (Hero: the
// picture of the demo set that suits it).
type SamplePost struct {
	Kind, Slug, Lang, Title, Summary, Body, Tone, Hero string
	Tags                                               []string
}

// SamplePosts are n demo posts (a blog, a help text …) in every language of
// the storefront: real reading, stored marked as sample until rewritten.
func (w *Writer) SamplePosts(n int) []SamplePost {
	return w.SamplePostsExcept(n, nil)
}

// SamplePostsExcept are n demo posts the storefront does not have yet (have:
// a slug it has; nil = none), in every language of the storefront – none
// when it has them all.
func (w *Writer) SamplePostsExcept(n int, have func(slug string) bool) []SamplePost {
	list := w.posts
	idx := w.pickN(len(list), n, func(i int) bool { return have == nil || !have(list[i].Slug) }, map[int]bool{})
	var out []SamplePost
	for _, i := range idx {
		p := &list[i]
		title, summary, body := w.text(&p.Title), w.text(&p.Summary), w.text(&p.Body)
		for _, l := range w.langList() {
			if title[l] == "" || body[l] == "" {
				continue
			}
			out = append(out, SamplePost{Kind: p.Kind, Slug: p.Slug, Lang: l, Title: title[l], Summary: summary[l], Body: body[l],
				Tone: p.Tone, Hero: p.Hero, Tags: slices.Clone(p.Tags)})
		}
	}
	return out
}
