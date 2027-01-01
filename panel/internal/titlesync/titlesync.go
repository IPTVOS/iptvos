package titlesync

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	tick          = 10 * time.Minute
	retryAfter    = 30 * time.Minute // after a failed download
	historyMaxAge = 365 * 24 * time.Hour
)

// ErrProviderOff: a disabled provider is not synced.
var ErrProviderOff = errors.New("provider disabled")

// Result of a sync of one provider.
type Result struct {
	ProviderID int64    `json:"provider_id"`
	Checked    int      `json:"checked"` // channels with title sync
	Renamed    []Rename `json:"renamed"`
}

type Service struct {
	st     *store.Store
	prov   *provider.Service
	set    *settings.Service
	log    *i18n.Logger
	notify *notify.Service

	mu    sync.Mutex
	last  map[int64]time.Time // last completed sync per provider
	tried map[int64]time.Time // last failed one
}

func New(st *store.Store, prov *provider.Service, set *settings.Service, log *i18n.Logger) *Service {
	return &Service{st: st, prov: prov, set: set, log: log, last: map[int64]time.Time{}, tried: map[int64]time.Time{}}
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// due: the provider's interval is over, and retryAfter since a failure.
func (s *Service) due(id int64, every time.Duration, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return now.Sub(s.last[id]) >= every && now.Sub(s.tried[id]) >= retryAfter
}

// ran notes how a sync of the provider ended.
func (s *Service) ran(id int64, ok bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ok {
		s.last[id] = now
		delete(s.tried, id)
	} else {
		s.tried[id] = now
	}
}

// Run syncs every provider with title-synced channels every TitleSyncHours.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		hours := s.set.Get().TitleSyncHours
		if hours <= 0 {
			continue
		}
		_ = s.st.PruneNameHistory(ctx, time.Now().Add(-historyMaxAge))
		ids, err := s.st.ProvidersWithNameSync(ctx)
		if err != nil {
			continue
		}
		for _, id := range ids {
			if !s.due(id, time.Duration(hours)*time.Hour, time.Now()) {
				continue
			}
			if _, err := s.Sync(ctx, id); err != nil && !errors.Is(err, ErrProviderOff) {
				s.log.Warn("log.title_sync_failed", "provider", strconv.FormatInt(id, 10), "error", err.Error())
			}
		}
	}
}

// Sync downloads the provider's playlist (no stream connection) and renames
// its title-synced channels whose name changed there.
func (s *Service) Sync(ctx context.Context, providerID int64) (*Result, error) {
	res, err := s.sync(ctx, providerID)
	if !errors.Is(err, ErrProviderOff) {
		s.ran(providerID, err == nil, time.Now())
	}
	return res, err
}

func (s *Service) sync(ctx context.Context, providerID int64) (*Result, error) {
	p, err := s.st.ProviderByID(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if !p.Enabled {
		return nil, ErrProviderOff
	}
	pl, err := s.prov.Playlist(ctx, p, true)
	if err != nil {
		return nil, err
	}
	streams, err := s.st.NameSyncStreams(ctx, providerID)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, len(pl.Entries))
	for i, e := range pl.Entries {
		entries[i] = Entry{Name: e.Name, URL: e.URL}
	}
	channels := make([]Channel, len(streams))
	for i, c := range streams {
		channels[i] = Channel{ID: c.ID, Name: c.Name, URL: c.SourceURL}
	}
	res := &Result{ProviderID: providerID, Checked: len(channels), Renamed: []Rename{}}
	for _, r := range Match(channels, entries) {
		ok, err := s.st.SyncName(ctx, r.ID, r.OldName, r.NewName, providerID)
		if err != nil || !ok {
			continue
		}
		res.Renamed = append(res.Renamed, r)
		details, _ := json.Marshal(map[string]any{"from": r.OldName, "to": r.NewName, "provider_id": providerID})
		_ = s.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "streams.title_sync", TargetType: "streams",
			TargetID: strconv.FormatInt(r.ID, 10), TargetName: r.NewName, Status: 200, Details: details})
	}
	if n := len(res.Renamed); n > 0 {
		s.log.Info("log.title_synced", "provider", p.Name, "count", strconv.Itoa(n))
		if s.notify != nil {
			names := make([]string, 0, min(n, 5))
			for _, r := range res.Renamed[:min(n, 5)] {
				names = append(names, r.OldName+" → "+r.NewName)
			}
			list := strings.Join(names, ", ")
			if n > 5 {
				list += " …"
			}
			s.notify.Notify(notify.Event{Type: notify.TypeStream, Level: notify.LevelInfo, Key: "notify.titles_synced",
				Args: map[string]string{"n": strconv.Itoa(n), "provider": p.Name, "list": list}, Link: "/channels"})
		}
	}
	return res, nil
}
