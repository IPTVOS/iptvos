package streamlink

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Keeping a programme: a part of a channel's catch-up recording becomes a
// title of a library. The server that holds the recording copies the part and
// imports it like any file, so it is the file's home; it can be moved like
// every other one.

const (
	keepProtocol = 28 // uplink.VODImport.Record
	// maxKeep is the longest part: a film with its breaks, a match, a night's
	// concert. Longer ones are a slip of the date.
	maxKeep = 12 * time.Hour
	// keepGap: no more than this part of a programme may be missing in the
	// recording (1/keepGap; the agent checks the same, wholePart).
	keepGap = 10
)

// keptSpan is what a server holds of a channel's recording, from its first
// to its last picture.
type keptSpan struct {
	Server uint32    `json:"server"`
	Name   string    `json:"name"`
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	// Why the server cannot keep a part of it: "" (it can), "update" (its
	// agent is too old) or "library" (it has no library, or its disk is away).
	Why string `json:"why"`
	// Missing is how many seconds the gaps in between last.
	Missing int64 `json:"missing"`

	pieces [][2]int64 // unix ms, without the gaps
}

// missing is how much of [from, to) s does not hold; false: too much to keep
// it, or its start or end is outside s.
func (s keptSpan) missing(from, to time.Time) (time.Duration, bool) {
	a, b := from.UnixMilli(), to.UnixMilli()
	gap := b - a
	for _, p := range s.pieces {
		gap -= max(0, min(p[1], b)-max(p[0], a))
	}
	return time.Duration(gap) * time.Millisecond, !s.From.After(from) && !s.To.Before(to) && gap <= (b-a)/keepGap
}

// keptSpans lists the recordings of channel ch on the connected servers,
// those that can keep a part first, then the one that holds the most
// (e.mu held).
func (e *Engine) keptSpans(ch string, now time.Time) []keptSpan {
	out := []keptSpan{}
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh || l.rep.Record == nil {
			continue
		}
		s := keptSpan{Server: id, Name: e.servers[id].Name}
		for _, x := range l.rep.Record.Archives { // oldest first, a new one after every gap of a minute
			if x.Channel == ch && x.Last > x.First {
				s.pieces = append(s.pieces, [2]int64{x.First, x.Last})
			}
		}
		if len(s.pieces) == 0 {
			continue
		}
		slices.SortFunc(s.pieces, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
		s.From, s.To = time.UnixMilli(s.pieces[0][0]), time.UnixMilli(s.pieces[len(s.pieces)-1][1])
		gap, _ := s.missing(s.From, s.To)
		s.Missing = int64(max(gap, 0) / time.Second)
		switch {
		case l.rep.Protocol < keepProtocol:
			s.Why = "update"
		case l.rep.VOD == nil || !l.rep.VOD.Library || l.rep.VOD.LibraryGone:
			s.Why = "library"
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b keptSpan) int {
		if keptBefore(a, b) {
			return -1
		}
		return 1
	})
	return out
}

func keptBefore(a, b keptSpan) bool {
	if (a.Why == "") != (b.Why == "") {
		return a.Why == ""
	}
	if x, y := a.To.Sub(a.From), b.To.Sub(b.From); x != y {
		return x > y
	}
	return a.Server < b.Server
}

// keptIn is the span of spans that can keep [from, to) with the least missing;
// -1: none.
func keptIn(spans []keptSpan, from, to time.Time) (best int, gap time.Duration) {
	best = -1
	for i, s := range spans {
		if g, ok := s.missing(from, to); ok && s.Why == "" && (best < 0 || g < gap) {
			best, gap = i, g
		}
	}
	return best, gap
}

// keptProgramme is a programme a server holds from its start to its end.
type keptProgramme struct {
	Title    string    `json:"title"`
	SubTitle string    `json:"sub_title"`
	Start    time.Time `json:"start"`
	Stop     time.Time `json:"stop"`
	Missing  int64     `json:"missing"` // seconds, in gaps of the recording
}

// keptProgrammes lists the programmes of channel id in spans, the last first.
func (e *Engine) keptProgrammes(ctx context.Context, id int64, spans []keptSpan) ([]keptProgramme, error) {
	out := []keptProgramme{}
	var from, to time.Time
	for _, s := range spans {
		if s.Why != "" {
			continue
		}
		if from.IsZero() || s.From.Before(from) {
			from = s.From
		}
		if s.To.After(to) {
			to = s.To
		}
	}
	if from.IsZero() {
		return out, nil
	}
	var guide string
	var offset int
	if err := e.o.Pool.QueryRow(ctx, `SELECT COALESCE(epg_channel_id, ''), epg_offset FROM streams WHERE id = $1`, id).Scan(&guide, &offset); err != nil {
		return out, err
	}
	if guide == "" {
		return out, nil
	}
	shift := time.Duration(offset) * time.Minute
	list, err := store.New(e.o.Pool).Programmes(ctx, []string{guide}, from.Add(-shift), to.Add(-shift), 0)
	if err != nil {
		return out, err
	}
	for _, p := range slices.Backward(list) {
		k := keptProgramme{Title: p.Title, SubTitle: p.SubTitle, Start: p.Start.Add(shift), Stop: p.Stop.Add(shift)}
		if i, gap := keptIn(spans, k.Start, k.Stop); i >= 0 {
			k.Missing = int64(max(gap, 0) / time.Second)
			out = append(out, k)
		}
	}
	return out, nil
}

// keepList answers what of a channel's recording is there, the programmes in
// it and the libraries one can go to.
func (a api) keepList(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(w, r, errBadVOD)
		return
	}
	a.e.mu.Lock()
	spans := a.e.keptSpans(chanID(id), time.Now())
	a.e.mu.Unlock()
	libs, err := a.e.d.vodLibraries(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	programmes, err := a.e.keptProgrammes(r.Context(), id, spans)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"spans": spans, "programmes": programmes, "libraries": libs})
}

// keep makes a part of a channel's recording a title of a library.
func (a api) keep(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(w, r, errBadVOD)
		return
	}
	var in struct {
		LibraryID int       `json:"library_id"`
		From      time.Time `json:"from"`
		To        time.Time `json:"to"`
		Title     string    `json:"title"`
		Year      int       `json:"year"`
		Season    int       `json:"season"`
		Episode   int       `json:"episode"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	lib, err := a.e.keepLibrary(r.Context(), in.LibraryID)
	if err != nil {
		a.vodFail(w, r, err)
		return
	}
	name, ok := keepName(in.Title, in.Year, in.Season, in.Episode, lib.Kind == "series")
	if !ok || !in.To.After(in.From) || in.To.Sub(in.From) > maxKeep {
		a.fail(w, r, errBadVOD)
		return
	}
	home, err := a.e.keepServer(id, in.From, in.To, time.Now())
	if err != nil {
		a.vodFail(w, r, err)
		return
	}
	kept := keptRef{VODRecord: uplink.VODRecord{Channel: chanID(id), Num: uint64(id), From: in.From.UnixMilli(), To: in.To.UnixMilli()},
		Title: strings.Join(strings.Fields(in.Title), " "), Year: in.Year}
	if lib.Kind == "series" {
		kept.Season, kept.Episode = in.Season, in.Episode
	}
	ref, _ := json.Marshal(kept)
	out, err := a.e.d.addVOD(r.Context(), VODFile{State: vodQueued, Source: "record", SourceRef: string(ref), Name: name, Kind: lib.Kind, LibraryID: &lib.ID, Home: &home})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func (e *Engine) keepLibrary(ctx context.Context, id int) (vodLibrary, error) {
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return vodLibrary{}, err
	}
	for _, l := range libs {
		if l.ID == id {
			return l, nil
		}
	}
	return vodLibrary{}, errBadVOD
}

// keepServer is the server whose recording holds the whole part.
func (e *Engine) keepServer(ch int64, from, to, now time.Time) (uint32, error) {
	if to.After(now) {
		return 0, &vodError{http.StatusConflict, "error.engine_keep_running", nil}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var no error = &vodError{http.StatusConflict, "error.engine_keep_gone", nil}
	spans := e.keptSpans(chanID(ch), now)
	if i, _ := keptIn(spans, from, to); i >= 0 {
		return spans[i].Server, nil
	}
	for _, s := range spans {
		if _, ok := s.missing(from, to); !ok || s.Why == "" {
			continue
		}
		switch s.Why {
		case "update":
			no = &vodError{http.StatusConflict, "error.engine_keep_update", []string{"server", s.Name}}
		default:
			no = &vodError{http.StatusConflict, "error.engine_keep_library", []string{"server", s.Name}}
		}
	}
	return 0, no
}

// keptRef is a kept part's source_ref: what the server copies, and the title
// as it was entered. Its name says the same, but reading a name back may not
// ("CSI: Miami" looks like a language tag and a title).
type keptRef struct {
	uplink.VODRecord
	Title   string `json:"title"`
	Year    int    `json:"year,omitempty"`
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
}

// title is f's title for its library. Every kept film is a title of its own:
// two broadcasts may have the same name.
func (k keptRef) title(f *VODFile, file store.RemoteEpisode) store.RemoteTitle {
	t := store.RemoteTitle{Title: k.Title, Year: k.Year}
	t.Key = store.RemoteKey(t.Title, t.Year)
	if f.Kind == "series" {
		file.Season, file.Episode = k.Season, k.Episode
		t.Episodes = []store.RemoteEpisode{file}
		return t
	}
	t.Key += fmt.Sprintf(" #%d", f.ID)
	t.URL, t.Container, t.Runtime = file.URL, file.Container, file.Runtime
	return t
}

// keepName is the name of the file in the list; false: no title, or an episode without its numbers.
func keepName(title string, year, season, episode int, series bool) (string, bool) {
	title = strings.Join(strings.Fields(strings.NewReplacer("/", " ", "\\", " ", "\x00", "").Replace(title)), " ")
	if title == "" || len([]rune(title)) > 200 || year != 0 && (year < 1900 || year > 2100) {
		return "", false
	}
	if year != 0 {
		title += fmt.Sprintf(" (%d)", year)
	}
	if series {
		if season < 0 || season > 999 || episode < 1 || episode > 9999 {
			return "", false
		}
		title += fmt.Sprintf(" S%02dE%02d", season, episode)
	}
	return title + ".ts", true
}
