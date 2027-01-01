package notify

import (
	"context"
	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Issue is a health problem as the health page shows it.
type Issue struct {
	Level  string // warning | critical (info issues are not reported)
	Key    string // i18n key of the health page, e.g. admin.issue_offline
	Args   map[string]string
	Link   string
	Server string
}

// identity ignores changing values (CPU %, disk %) so a problem stays the
// same problem while it lasts.
func (i Issue) identity() string {
	keys := make([]string, 0, len(i.Args))
	for k := range i.Args {
		if k != "value" && k != "error" {
			keys = append(keys, k+"="+i.Args[k])
		}
	}
	sort.Strings(keys)
	return i.Key + "|" + i.Server + "|" + strings.Join(keys, ",")
}

const (
	healthEvery     = time.Minute
	raiseWarning    = 5 // polls a warning must last before it is reported (busy CPU for a minute is normal)
	raiseCritical   = 2 // polls for critical problems
	resolveAfter    = 2 // polls without the problem before "resolved" is sent
	expiringWithin  = 3 * 24 * time.Hour
	expiringAtHour  = 9  // local time of the daily line digest
	expiringUntil   = 20 // … and until when a missed one is sent later that day
	expiringMaxList = 15
)

type tracked struct {
	issue    Issue
	seen     int // consecutive polls with the issue
	missing  int // consecutive polls without it
	critical int // consecutive polls with the issue being critical
	reported bool
	level    string // the highest level reported
}

// watcher turns health snapshots into raise / resolve events.
type watcher struct {
	state map[string]*tracked
}

func newWatcher() *watcher { return &watcher{state: map[string]*tracked{}} }

// step takes one snapshot and returns the events to send. A snapshot that is
// not complete (the database did not answer) says nothing about the problems
// it lacks: they are neither gone nor new.
func (w *watcher) step(issues []Issue, complete bool) []Event {
	var out []Event
	present := map[string]bool{}
	for _, is := range issues {
		if is.Level != LevelWarning && is.Level != LevelCritical {
			continue
		}
		id := is.identity()
		present[id] = true
		t := w.state[id]
		if t == nil {
			t = &tracked{}
			w.state[id] = t
		}
		t.issue, t.missing = is, 0
		t.seen++
		need := raiseWarning
		if is.Level == LevelCritical {
			need = raiseCritical
			t.critical++
		} else {
			t.critical = 0
		}
		// a reported warning that got critical is reported once more; one
		// that swings between the two is not
		worse := t.reported && t.level != LevelCritical && t.critical >= raiseCritical
		if (!t.reported && t.seen >= need) || worse {
			t.reported, t.level = true, is.Level
			out = append(out, Event{Type: TypeHealth, Level: is.Level, Key: "notify.health_" + strings.TrimPrefix(is.Key, "admin.issue_"), Args: is.Args, Link: is.Link,
				Incident: "health:" + id, ResolveAfter: -1}) // open until the issue is gone
		}
	}
	if !complete {
		return out
	}
	for id, t := range w.state {
		if present[id] {
			continue
		}
		t.missing++
		t.seen, t.critical = 0, 0
		if t.missing < resolveAfter {
			continue
		}
		if t.reported {
			args := map[string]string{} // without the old value / error
			for k, v := range t.issue.Args {
				if k != "value" && k != "error" {
					args[k] = v
				}
			}
			out = append(out, Event{Type: TypeHealth, Level: LevelResolved, Key: "notify.resolved_" + strings.TrimPrefix(t.issue.Key, "admin.issue_"), Args: args, Link: t.issue.Link,
				Incident: "health:" + id})
		}
		delete(w.state, id)
	}
	return out
}

// WatchHealth polls the health issues every minute and reports problems
// that last, and their recovery.
func (s *Service) WatchHealth(ctx context.Context, issues func(context.Context) (list []Issue, complete bool)) {
	w := newWatcher()
	// the health incidents open from before the restart: the watcher takes
	// them as reported, so an issue that is gone by now gets its "resolved"
	// (else the incident stayed open, with hourly reminders, after a restart)
	if s.st != nil {
		if list, err := s.st.OpsIncidents(ctx, false, 500); err == nil {
			for _, i := range list {
				id, ok := strings.CutPrefix(i.Key, "health:")
				if !ok || i.Type != TypeHealth {
					continue
				}
				w.state[id] = &tracked{reported: true, level: i.Level, issue: Issue{Level: i.Level, Key: "admin.issue_" + strings.TrimPrefix(i.TitleKey, "notify.health_"), Args: i.Args, Link: i.Link}}
			}
		}
	}
	t := time.NewTicker(healthEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for _, ev := range w.step(issues(ctx)) {
				s.Notify(ev)
				if f := s.onHealth.Load(); f != nil {
					(*f)(ev.Key, ev.Args, ev.Link)
				}
			}
		}
	}
}

// OnHealth calls f with every event of the health watcher (a problem that
// lasts, and its end): the API's webhooks.
func (s *Service) OnHealth(f func(key string, args map[string]string, link string)) {
	s.onHealth.Store(&f)
}

// ExpiryConfig is read on every check (settings may change).
type ExpiryConfig struct {
	NoticeDays   int  // reseller e-mails list lines expiring within this many days
	ResellerMail bool // send them
}

// expiryDayKey: the setting with the day the expiring lines were last sent.
const expiryDayKey = "notify.expiry_day"

// WatchExpiring sends one message a day (around 09:00 in the timezone tz returns) listing the
// lines that expire within three days, and – when enabled – an e-mail to
// every reseller about their own expiring lines. A panel that was off then,
// or whose database did not answer, sends them later that day (until 20:00).
func (s *Service) WatchExpiring(ctx context.Context, tz func() *time.Location, cfg func() ExpiryConfig) {
	if tz == nil {
		tz = func() *time.Location { return time.UTC }
	}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		s.expiringStep(ctx, time.Now().In(tz()), cfg())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// expiringStep sends the day's messages when they are due.
func (s *Service) expiringStep(ctx context.Context, now time.Time, c ExpiryConfig) {
	const layout = "2006-01-02"
	today := now.Format(layout)
	last, err := s.st.Setting(ctx, expiryDayKey, "")
	if err != nil {
		return
	}
	if last == "" { // the first start of a version that keeps the day: the one before may have sent today's
		last = today
		if now.Hour() < expiringAtHour {
			last = now.AddDate(0, 0, -1).Format(layout)
		}
		if s.st.SetSetting(ctx, expiryDayKey, last) != nil {
			return
		}
	}
	if last == today || now.Hour() < expiringAtHour || now.Hour() >= expiringUntil {
		return
	}
	lines, err := s.st.ExpiringLines(ctx, expiringWithin)
	if err != nil {
		return // the next step tries again
	}
	var theirs []store.User
	mail := c.ResellerMail && c.NoticeDays > 0 && s.mail != nil && s.mail.Enabled()
	if mail {
		if theirs, err = s.st.ExpiringLines(ctx, time.Duration(c.NoticeDays)*24*time.Hour); err != nil {
			return
		}
	}
	// noted before the e-mails go out: a restart in between must not send
	// them all again
	if s.st.SetSetting(ctx, expiryDayKey, today) != nil {
		return
	}
	if len(lines) > 0 {
		names := make([]string, 0, expiringMaxList)
		for i, u := range lines {
			if i == expiringMaxList {
				names = append(names, "…")
				break
			}
			names = append(names, u.Username+" ("+u.ExpDate.In(now.Location()).Format("02.01. 15:04")+")")
		}
		s.Notify(Event{Type: TypeLines, Level: LevelInfo, Key: "notify.lines_expiring", Link: "/lines?filter=due",
			Args:   map[string]string{"n": strconv.Itoa(len(lines)), "names": strings.Join(names, ", ")},
			Dedupe: "lines_expiring:" + today, Window: 23 * time.Hour})
	}
	if mail {
		s.mailExpiring(ctx, now.Location(), theirs)
	}
}

// mailResellers e-mails every reseller the list of their lines that expire
// within the given time (one mail per reseller, in their language).
func (s *Service) mailResellers(ctx context.Context, tz *time.Location, within time.Duration) (sent int, err error) {
	if s.mail == nil || !s.mail.Enabled() {
		return 0, errors.New("e-mail is not configured on this server (SMTP settings)")
	}
	lines, err := s.st.ExpiringLines(ctx, within)
	if err != nil {
		return 0, err
	}
	return s.mailExpiring(ctx, tz, lines), nil
}

// mailExpiring e-mails lines to their resellers.
func (s *Service) mailExpiring(ctx context.Context, tz *time.Location, lines []store.User) (sent int) {
	byOwner := map[int64][]string{}
	for _, u := range lines {
		if u.OwnerID != nil {
			byOwner[*u.OwnerID] = append(byOwner[*u.OwnerID], "- "+u.Username+" ("+u.ExpDate.In(tz).Format("02.01.2006 15:04")+")")
		}
	}
	for owner, list := range byOwner {
		a, err := s.st.AdminByID(ctx, owner)
		if err != nil || a.Disabled || a.Email == "" {
			continue
		}
		lang := a.Lang
		if lang == "" {
			lang = s.b.Default()
		}
		n := strconv.Itoa(len(list))
		body := s.b.T(lang, "mail.expiry_body", "name", a.Username, "n", n) + "\n\n" + strings.Join(list, "\n")
		if s.webURL() != "" {
			body += "\n\n" + s.webURL() + s.accountPath(a.Role) + "/lines?filter=due"
		}
		if err := s.mail.Send(ctx, mailer.Message{Category: "expiry", To: a.Email, Subject: "[" + s.serverName() + "] " + s.b.T(lang, "mail.expiry_subject", "n", n), Text: body}); err != nil {
			s.log.Warn("log.notify_failed", "channel", a.Email, "error", err.Error())
			continue
		}
		sent++
	}
	return sent
}

// MailResellersNow sends the reseller reminders right away (Settings button).
func (s *Service) MailResellersNow(ctx context.Context, tz *time.Location, days int) (int, error) {
	if days <= 0 {
		days = 3
	}
	return s.mailResellers(ctx, tz, time.Duration(days)*24*time.Hour)
}
