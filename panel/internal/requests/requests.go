// Package requests handles "please add this title" requests and problem
// reports from resellers (panel) and lines (apps / web player).
package requests

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod"
)

var (
	ErrDisabled   = errors.New("requests are disabled")
	ErrLimit      = errors.New("daily limit reached")
	ErrDuplicate  = errors.New("already requested")
	ErrAvailable  = errors.New("already available")
	ErrNoLibrary  = errors.New("no library for this language")
	ErrBadReason  = errors.New("invalid reason")
	ErrBadMessage = errors.New("message too long")
	ErrNoTMDB     = errors.New("TMDB is not configured")
)

var Reasons = map[string]bool{"no_playback": true, "buffering": true, "wrong_audio": true, "bad_quality": true,
	"wrong_epg": true, "wrong_content": true, "missing_episode": true, "other": true}

type Service struct {
	st  *store.Store
	set *settings.Service
	vod *vod.Service
	log *i18n.Logger

	notify alert.Notifier
	sugg   suggestCache // TMDB lists of Suggest
}

// SetNotifier reports new requests and problem reports.
func (s *Service) SetNotifier(n alert.Notifier) { s.notify = n }

func New(st *store.Store, set *settings.Service, v *vod.Service, log *i18n.Logger) *Service {
	return &Service{st: st, set: set, vod: v, log: log}
}

// Requester identifies who asks (panel account or line).
type Requester struct {
	Kind string // account | line
	ID   int64
	Name string
}

// libraryFor finds the library of a kind and language ("de" -> "de-DE"):
// one of the stream servers' libraries, where the operator adds the title.
func (s *Service) libraryFor(ctx context.Context, kind, lang string) (*store.Library, error) {
	libs, err := s.st.ListLibraries(ctx)
	if err != nil {
		return nil, err
	}
	for i := range libs {
		l := &libs[i]
		if l.Enabled && !l.Adult && l.Source == "remote" && l.Kind == kind && strings.HasPrefix(l.Language, lang) {
			return l, nil
		}
	}
	return nil, ErrNoLibrary
}

// Create files a request; it waits for the owner or an admin.
func (s *Service) Create(ctx context.Context, by Requester, kind string, tmdbID int, lang, note string) (*store.Request, error) {
	v := s.set.Get()
	if !v.RequestsEnabled {
		return nil, ErrDisabled
	}
	if utf8.RuneCountInString(note) > 500 {
		return nil, ErrBadMessage
	}
	if n, _ := s.st.RequestsToday(ctx, by.Kind, by.ID); v.RequestsPerDay > 0 && n >= v.RequestsPerDay {
		return nil, ErrLimit
	}
	if _, err := s.libraryFor(ctx, kind, lang); err != nil {
		return nil, err
	}
	state, err := s.st.MediaState(ctx, kind, lang, []int{tmdbID})
	if err != nil {
		return nil, err
	}
	if st := state[tmdbID]; st.ItemID > 0 && kind == "movie" {
		return nil, ErrAvailable
	}
	if dup, _ := s.st.OpenRequestFor(ctx, by.Kind, by.ID, kind, tmdbID, lang); dup {
		return nil, ErrDuplicate
	}
	c := s.vod.TMDB(ctx)
	if c == nil {
		return nil, ErrNoTMDB
	}
	tmLang := map[string]string{"de": "de-DE", "en": "en-US", "tr": "tr-TR", "es": "es-ES", "fr": "fr-FR"}[lang]
	if tmLang == "" {
		tmLang = "en-US"
	}
	d, err := c.Details(ctx, tmdbID, kind == "series", tmLang)
	if err != nil {
		return nil, err
	}
	year := 0
	if len(d.ReleaseDate) >= 4 {
		year, _ = strconv.Atoi(d.ReleaseDate[:4])
	}
	req, err := s.st.CreateRequest(ctx, store.NewRequest{RequesterKind: by.Kind, RequesterID: by.ID, RequesterName: by.Name, Kind: kind,
		TMDB: d.ID, Title: d.Title, Year: year, Poster: d.Poster, Language: lang, Note: strings.TrimSpace(note)})
	if err != nil {
		return nil, err
	}
	s.log.Info("log.request_created", "title", req.Title, "by", by.Name)
	alert.Send(s.notify, alert.Event{Type: alert.TypeRequests, Level: alert.LevelInfo, Key: "notify.request_new", Link: "/requests",
		Args: map[string]string{"title": req.Title, "by": by.Name}})
	// Never approved by itself: the panel's owner or an admin decides.
	_, _ = s.st.MarkRequestsAvailable(ctx)
	return s.st.RequestByID(ctx, req.ID)
}

// Approve accepts a request and every open request for the same title: the
// operator adds the title to a library; the requests become "available" once
// it is there (store.MarkRequestsAvailable). Nothing is searched or
// downloaded.
func (s *Service) Approve(ctx context.Context, id int64, by string) error {
	req, err := s.st.RequestByID(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.st.DecideRequest(ctx, id, "approved", "", by); err != nil {
		return err
	}
	_, _ = s.st.MarkRequestsAvailable(ctx)
	s.log.Info("log.request_approved", "title", req.Title, "by", by)
	return nil
}

// RefreshAvailable completes approved requests whose title arrived in a library.
func (s *Service) RefreshAvailable(ctx context.Context) { _, _ = s.st.MarkRequestsAvailable(ctx) }

func (s *Service) Decline(ctx context.Context, id int64, reply, by string) error {
	if _, err := s.st.DecideRequest(ctx, id, "declined", reply, by); err != nil {
		return err
	}
	return nil
}

// Report files a problem report.
func (s *Service) Report(ctx context.Context, by Requester, targetKind string, targetID *int64, targetName, reason, message string) (*store.Report, error) {
	if !Reasons[reason] {
		return nil, ErrBadReason
	}
	if utf8.RuneCountInString(message) > 1000 {
		return nil, ErrBadMessage
	}
	switch targetKind {
	case "channel", "movie", "series", "episode", "other":
	default:
		return nil, ErrBadReason
	}
	if n, _ := s.st.ReportsToday(ctx, by.Kind, by.ID); n >= 30 {
		return nil, ErrLimit
	}
	if targetName == "" && targetID != nil {
		targetName = s.targetName(ctx, targetKind, *targetID)
	}
	// The name comes from the player: kept short (lists, notifications).
	if r := []rune(strings.TrimSpace(targetName)); len(r) > 200 {
		targetName = string(r[:200])
	}
	r, err := s.st.CreateReport(ctx, store.NewReport{ReporterKind: by.Kind, ReporterID: by.ID, ReporterName: by.Name, TargetKind: targetKind,
		TargetID: targetID, TargetName: targetName, Reason: reason, Message: strings.TrimSpace(message)})
	if err == nil {
		s.log.Info("log.report_created", "target", targetName, "reason", reason, "by", by.Name)
		alert.Send(s.notify, alert.Event{Type: alert.TypeReports, Level: alert.LevelWarning, Key: "notify.report_new", Link: "/reports",
			Args: map[string]string{"target": targetName, "reason": reason, "by": by.Name}})
	}
	return r, err
}

func (s *Service) targetName(ctx context.Context, kind string, id int64) string {
	switch kind {
	case "channel":
		if st, err := s.st.StreamByID(ctx, id); err == nil {
			return st.Name
		}
	case "movie", "series":
		if it, err := s.st.ItemByID(ctx, id); err == nil {
			return it.Title
		}
	}
	return ""
}

// Hit is a TMDB search result with its state on this panel.
type Hit struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Year      int    `json:"year"`
	Poster    string `json:"poster"`
	Overview  string `json:"overview"`
	InLibrary bool   `json:"in_library"`
	ItemID    int64  `json:"item_id,omitempty"`
	Requested bool   `json:"requested"`

	// suggestions only
	Rating   float64  `json:"rating,omitempty"`
	Genres   []string `json:"genres,omitempty"`
	Requests int      `json:"requests,omitempty"` // open requests of lines and resellers
}

// Lookup searches TMDB and marks titles that are in a library of that
// language or already requested.
func (s *Service) Lookup(ctx context.Context, query, kind, lang string) ([]Hit, error) {
	out := []Hit{}
	c := s.vod.TMDB(ctx)
	if c == nil {
		return nil, ErrNoTMDB
	}
	if len(query) < 2 {
		return out, nil
	}
	tmLang := map[string]string{"de": "de-DE", "en": "en-US", "tr": "tr-TR", "es": "es-ES", "fr": "fr-FR"}[lang]
	if tmLang == "" {
		tmLang = "en-US"
	}
	res, err := c.Search(ctx, query, 0, kind == "series", tmLang)
	if err != nil {
		return nil, err
	}
	if len(res) > 20 {
		res = res[:20]
	}
	ids := make([]int, len(res))
	for i, x := range res {
		ids[i] = x.ID
	}
	state, err := s.st.MediaState(ctx, kind, lang, ids)
	if err != nil {
		return nil, err
	}
	for _, x := range res {
		st := state[x.ID]
		out = append(out, Hit{ID: x.ID, Title: x.DisplayTitle(), Year: x.Year(), Poster: x.PosterURL(), Overview: x.Overview,
			InLibrary: st.ItemID > 0, ItemID: st.ItemID, Requested: st.Requested})
	}
	return out, nil
}
