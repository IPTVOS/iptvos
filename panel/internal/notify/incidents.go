package notify

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Incidents: a health or stream problem from its first alert until it is
// over – opened by a warning or critical alert, counted again on every
// repeat (also those the dedupe window keeps from the channels), escalated by
// a critical one, closed by a resolved alert of the same key or when it was
// not raised again for a while. Someone can acknowledge one (the hourly
// reminders of a critical one stop), add notes and resolve it by hand.

const (
	incidentQueue    = 512
	incidentSweep    = time.Minute
	incidentRemind   = time.Hour
	incidentDefault  = 2 * time.Hour
	incidentKeyLimit = 200
)

type incidents struct {
	queue chan Event
	mu    sync.RWMutex
	open  map[string]bool // keys of the open ones (HasIncident)
}

func incidentKey(ev Event) string {
	k := ev.Incident
	if k == "" {
		k = ev.Dedupe
	}
	if len(k) > incidentKeyLimit {
		k = k[:incidentKeyLimit]
	}
	return k
}

func incidentType(t string) bool { return t == TypeHealth || t == TypeStream }

// trackIncident hands an alert to the incident worker (never blocks).
func (s *Service) trackIncident(ev Event) {
	if s.inc == nil || !incidentType(ev.Type) || incidentKey(ev) == "" {
		return
	}
	if ev.Level != LevelWarning && ev.Level != LevelCritical && ev.Level != LevelResolved {
		return
	}
	select {
	case s.inc.queue <- ev:
	default:
	}
}

// HasIncident: an incident of key is open (cheap; for callers that resolve on recovery).
func (s *Service) HasIncident(key string) bool {
	if s == nil || s.inc == nil {
		return false
	}
	s.inc.mu.RLock()
	defer s.inc.mu.RUnlock()
	return s.inc.open[key]
}

// Resolve closes the incident of key now (a recovery the caller saw).
func (s *Service) Resolve(typ, key, msgKey string, args map[string]string, link string) {
	if s.HasIncident(key) {
		s.Notify(Event{Type: typ, Level: LevelResolved, Key: msgKey, Args: args, Link: link, Incident: key})
	}
}

// Forget: an incident closed by hand (a new alert opens a new one).
func (s *Service) Forget(key string) {
	if s != nil && s.inc != nil {
		s.setOpen(key, false)
	}
}

func (s *Service) setOpen(key string, open bool) {
	s.inc.mu.Lock()
	defer s.inc.mu.Unlock()
	if open {
		s.inc.open[key] = true
	} else {
		delete(s.inc.open, key)
	}
}

// runIncidents keeps the incidents until ctx ends.
func (s *Service) runIncidents(ctx context.Context) {
	if keys, err := s.st.OpenOpsIncidentKeys(ctx); err == nil {
		for _, k := range keys {
			s.setOpen(k, true)
		}
	}
	t := time.NewTicker(incidentSweep)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-s.inc.queue:
			s.applyIncident(ctx, ev)
		case <-t.C:
			if quiet, err := s.st.ResolveQuietOpsIncidents(ctx); err == nil {
				for _, i := range quiet {
					s.setOpen(i.Key, false)
				}
			}
			if time.Since(last) > 10*time.Minute {
				last = time.Now()
				s.remindIncidents(ctx)
				s.st.PruneOpsIncidents(ctx)
			}
		}
	}
}

func (s *Service) applyIncident(ctx context.Context, ev Event) {
	key := incidentKey(ev)
	if ev.Level == LevelResolved {
		if _, err := s.st.ResolveOpsIncident(ctx, key, "auto"); err == nil {
			s.setOpen(key, false)
		}
		return
	}
	if ev.Repeat && !s.HasIncident(key) { // closed by hand: it opens again with a new problem
		return
	}
	after := ev.ResolveAfter
	if after == 0 {
		after = incidentDefault
	}
	if _, _, _, err := s.st.RaiseOpsIncident(ctx, key, ev.Type, ev.Level, ev.Key, ev.Args, ev.Link, after); err == nil {
		s.setOpen(key, true)
	}
}

// ReminderRules says how the reminders of the alert thresholds' incidents go
// out (events.Rules.Reminder): those have channels and quiet hours of their own.
type ReminderRules struct {
	Prefix string                                   // their incidents' keys begin so
	Rule   func(key string) (only []int, hold bool) // the channels (empty: all), and whether the quiet hours hold them now
}

func (s *Service) SetReminderRules(r ReminderRules) { s.remind.Store(&r) }

// remindIncidents: a critical incident nobody acknowledged is sent again every hour.
func (s *Service) remindIncidents(ctx context.Context) {
	rules, except := s.remind.Load(), ""
	if rules != nil {
		if _, hold := rules.Rule(rules.Prefix); hold { // due until the quiet hours end
			except = rules.Prefix
		}
	}
	list, err := s.st.OpsIncidentsToRemind(ctx, incidentRemind, except)
	if err != nil {
		return
	}
	for _, i := range list {
		var only []int
		if rules != nil && strings.HasPrefix(i.Key, rules.Prefix) {
			only, _ = rules.Rule(i.Key)
		}
		var args []string
		for k, v := range i.Args {
			args = append(args, k, v)
		}
		title := s.b.Event(s.b.Default(), i.TitleKey, args...)
		since := time.Since(i.OpenedAt).Round(time.Minute)
		s.queue <- Event{Type: i.Type, Level: LevelCritical, Key: "notify.incident_reminder",
			Args: map[string]string{"title": strings.TrimSpace(title), "since": since.String(), "id": strconv.FormatInt(i.ID, 10)},
			Link: "/incidents/" + strconv.FormatInt(i.ID, 10), Only: only}
		_ = s.st.AddOpsIncidentNote(ctx, i.ID, "reminded", "auto", "")
	}
}
