// Package logring keeps the last log lines of a program in memory, so the
// panel can show them without anyone opening a shell on the server. The ring
// is bounded in lines and in the length of a line, and every line is
// scrubbed before it is kept (logsafe.Scrub): what the ring never held
// cannot leak from it.
package logring

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/logsafe"
)

// Size is the number of lines a ring keeps unless New is told otherwise.
const Size = 2000

// Line is one log line.
type Line struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"` // debug, info, warn or error
	Text  string    `json:"text"`
}

// Ring is the last lines of a log.
type Ring struct {
	mu    sync.Mutex
	lines []Line
	next  int // where the next line goes once the ring is full
	full  bool
}

// New returns a ring of size lines (0: Size).
func New(size int) *Ring {
	if size <= 0 {
		size = Size
	}
	return &Ring{lines: make([]Line, 0, size)}
}

// Add keeps a line; its text is scrubbed here.
func (r *Ring) Add(at time.Time, level, text string) {
	l := Line{At: at, Level: level, Text: logsafe.Scrub(text)}
	r.mu.Lock()
	if len(r.lines) < cap(r.lines) {
		r.lines = append(r.lines, l)
	} else {
		r.lines[r.next] = l
		r.next = (r.next + 1) % len(r.lines)
		r.full = true
	}
	r.mu.Unlock()
}

// Filter chooses lines.
type Filter struct {
	Level    string // the lowest level: "" or debug (all), info, warn, error
	Contains string // a part of the text, in any case
	Limit    int    // at most this many, the newest (0: MaxRead)
}

// MaxRead is the most lines one Read returns.
const MaxRead = 500

var rank = map[string]int{"debug": 0, "info": 1, "warn": 2, "error": 3}

// Read returns the newest lines that match, oldest first.
func (r *Ring) Read(f Filter) []Line {
	if f.Limit <= 0 || f.Limit > MaxRead {
		f.Limit = MaxRead
	}
	low, want := rank[f.Level], strings.ToLower(f.Contains)
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Line, 0, min(f.Limit, len(r.lines)))
	n := len(r.lines)
	for i := 1; i <= n && len(out) < f.Limit; i++ { // newest first
		l := r.lines[(r.next+n-i)%n]
		if rank[l.Level] < low || (want != "" && !strings.Contains(strings.ToLower(strings.ReplaceAll(l.Text, logsafe.Mark, "")), want)) {
			continue
		}
		out = append(out, l)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// Handler passes every record on to next and keeps it in the ring.
func Handler(next slog.Handler, ring *Ring) slog.Handler { return &handler{next: next, ring: ring} }

// nameKeys are the values of a record that name somebody: a line, an
// account, a customer. They are marked (logsafe.Mark) where they stand, in the
// message and after it, so that a reader who may not see names gets none.
var nameKeys = map[string]bool{"user": true, "username": true, "line": true, "login": true, "customer": true, "as": true, "by": true,
	"email": true, "reseller": true, "owner": true, "from": true, "to": true, "parent": true, "admin": true, "who": true, "serial": true}

var versionRe = regexp.MustCompile(`^v?\d+(\.\d+)+`)

// nameOf is the name a value says ("": none; an update goes from a version to another).
func nameOf(a slog.Attr) string {
	if !nameKeys[a.Key] || a.Value.Kind() != slog.KindString || versionRe.MatchString(a.Value.String()) {
		return ""
	}
	return a.Value.String()
}

type handler struct {
	next  slog.Handler
	ring  *Ring
	attrs string // of WithAttrs, ready to append
	group string
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	var sb strings.Builder
	var names []string
	said := false // the message was made of its values (it names its key): they are not repeated after it
	rec.Attrs(func(a slog.Attr) bool {
		if a.Key == "msg_key" {
			said = true
		} else if n := nameOf(a); n != "" {
			names = append(names, n)
		}
		return true
	})
	sb.WriteString(logsafe.MarkNames(rec.Message, names...))
	sb.WriteString(h.attrs)
	if !said {
		rec.Attrs(func(a slog.Attr) bool {
			writeAttr(&sb, h.group, a)
			return sb.Len() < 4*logsafe.MaxLine
		})
	}
	at := rec.Time
	if at.IsZero() {
		at = time.Now()
	}
	h.ring.Add(at, levelName(rec.Level), sb.String())
	return h.next.Handle(ctx, rec)
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	var sb strings.Builder
	sb.WriteString(h.attrs)
	for _, a := range attrs {
		writeAttr(&sb, h.group, a)
	}
	return &handler{next: h.next.WithAttrs(attrs), ring: h.ring, attrs: sb.String(), group: h.group}
}

func (h *handler) WithGroup(name string) slog.Handler {
	g := h.group
	if name != "" {
		g += name + "."
	}
	return &handler{next: h.next.WithGroup(name), ring: h.ring, attrs: h.attrs, group: g}
}

// writeAttr appends " key=value"; a value with blanks is quoted, so that
// Scrub sees where the value of a name that means access data ends.
func writeAttr(sb *strings.Builder, group string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			writeAttr(sb, group+a.Key+".", g)
		}
		return
	}
	s := v.String()
	if strings.ContainsAny(s, " \t\n\"") {
		s = `"` + strings.NewReplacer(`"`, `'`, "\n", " ").Replace(s) + `"`
	}
	if nameOf(a) != "" {
		s = logsafe.Mark + strings.Trim(s, `"`) + logsafe.Mark
	}
	sb.WriteString(" " + group + a.Key + "=" + s)
}

func levelName(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "error"
	case l >= slog.LevelWarn:
		return "warn"
	case l >= slog.LevelInfo:
		return "info"
	}
	return "debug"
}
