package webhooks

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	expiredScan   = "webhooks_expired_scan"   // how far line.expired was sent: a time, or "time id" within a moment
	expiredBehind = "webhooks_expired_behind" // hooks whose queue was full: {hook id: how far it got}
	expiredKeep   = 7 * 24 * time.Hour        // older expiries are not reported any more
	day           = 24 * time.Hour
)

// expiryWatch is an event about the expiry of lines: sent when a line's
// expiry is days away (0: now).
type expiryWatch struct {
	event        string
	days         int
	scan, behind string // the settings that keep its place
}

// expiring are the days before its expiry a line is named in line.expiring.
var expiring = []int{7, 3, 1}

func expiryWatches() []expiryWatch {
	out := []expiryWatch{{"line.expired", 0, expiredScan, expiredBehind}}
	for _, d := range expiring {
		n := strconv.Itoa(d)
		out = append(out, expiryWatch{"line.expiring", d, "webhooks_expiring_scan_" + n, "webhooks_expiring_behind_" + n})
	}
	return out
}

// due tells whether the event is sent for line u, and the days it has left
// (fewer than the watch's when a hook is behind). line.expiring is not for a
// line that is off, that expired meanwhile or came to the next step, nor in
// the first half of a line's time: a day's test would hear of its end right
// after it began.
func (w expiryWatch) due(u *store.User, now time.Time) (left int, ok bool) {
	if w.days == 0 {
		return 0, true
	}
	next := 0
	for _, d := range expiring {
		if d < w.days {
			next = max(next, d)
		}
	}
	rest := u.ExpDate.Sub(now)
	began := u.CreatedAt
	if u.StartedAt != nil {
		began = *u.StartedAt
	}
	left = int((rest + day - 1) / day)
	return left, u.Status == "active" && u.StartHours == nil && rest > time.Duration(next)*day && now.Sub(began) >= u.ExpDate.Sub(began)/2
}

// mark is a place in the lines by expiry: everything up to line ID of the
// moment At was taken.
type mark struct {
	At time.Time `json:"at"`
	ID int64     `json:"id"`
}

// expiryRound sends line.expiring and line.expired for the lines whose time
// came since the last round.
func (s *Service) expiryRound(ctx context.Context) {
	for _, w := range expiryWatches() {
		s.watchRound(ctx, w)
	}
}

// watchRound goes on with one of them, by the lines' expiry (days ahead of the
// clock). A hook whose queue is full goes on where it stopped in the next
// round; the others do not wait for it.
func (s *Service) watchRound(ctx context.Context, w expiryWatch) {
	here := time.Now().Add(time.Duration(w.days) * day)
	last := mark{At: here.Add(-5 * time.Minute), ID: math.MaxInt64}
	if v, _ := s.st.Setting(ctx, w.scan, ""); v != "" {
		at, id, within := strings.Cut(v, " ")
		if p, err := time.Parse(time.RFC3339, at); err == nil && here.Sub(p) < expiredKeep {
			last.At = p
			if within {
				last.ID, _ = strconv.ParseInt(id, 10, 64)
			}
		}
	}
	behind := map[string]mark{}
	if v, _ := s.st.Setting(ctx, w.behind, ""); v != "" {
		_ = json.Unmarshal([]byte(v), &behind)
	}
	now := mark{At: here.UTC().Truncate(time.Microsecond), ID: math.MaxInt64} // as exact as the database's times
	next := map[string]mark{}
	// what the hooks that fell behind missed, up to where the others are
	for id, from := range behind {
		if here.Sub(from.At) >= expiredKeep {
			from = mark{At: here.Add(-expiredKeep), ID: 0}
		}
		reached, stopped, err := s.sendExpiry(ctx, w, from, last, func(hook string) bool { return hook == id })
		if at, full := stopped[id]; full {
			next[id] = at
		} else if err != nil {
			next[id] = reached
		}
	}
	reached, stopped, err := s.sendExpiry(ctx, w, last, now, func(hook string) bool { _, wait := next[hook]; return !wait })
	scan := now.At.Format(time.RFC3339Nano)
	if err != nil { // on from here
		scan = reached.At.UTC().Format(time.RFC3339Nano) + " " + strconv.FormatInt(reached.ID, 10)
	}
	for id, at := range stopped {
		next[id] = at
	}
	raw, _ := json.Marshal(next)
	if len(next) == 0 {
		raw = nil
	}
	if len(next) > 0 || len(behind) > 0 {
		if s.st.SetSetting(ctx, w.behind, string(raw)) != nil {
			return
		}
	}
	_ = s.st.SetSetting(ctx, w.scan, scan)
}

// sendExpiry queues the event of the lines after from up to until for the
// hooks that take part, and says how far it got; stopped: the hooks without
// room, and how far each of them got.
func (s *Service) sendExpiry(ctx context.Context, w expiryWatch, from, until mark, takes func(hook string) bool) (at mark, stopped map[string]mark, err error) {
	stopped = map[string]mark{}
	owners := map[int64][]store.Webhook{} // the hooks by the line's owner (0: the team's lines)
	at = from
	for {
		list, err := s.st.ExpiredLinesSince(ctx, at.At, at.ID, until.At)
		if err != nil {
			return at, stopped, err
		}
		for i := range list {
			u := &list[i]
			owner := int64(0)
			if u.OwnerID != nil {
				owner = *u.OwnerID
			}
			hooks, known := owners[owner]
			if !known {
				if hooks, err = s.st.WebhooksFor(ctx, w.event, u.OwnerID); err != nil {
					return at, stopped, err
				}
				owners[owner] = hooks
			}
			data := LineData(u)
			left, due := w.due(u, time.Now())
			if w.days > 0 {
				data["days_left"] = left
			}
			ev := Event{Name: w.event, Created: time.Now().UTC(), Data: data}
			var to []store.Webhook
			for k := range hooks {
				id := strconv.FormatInt(hooks[k].ID, 10)
				if _, full := stopped[id]; !full && takes(id) && due {
					to = append(to, hooks[k])
				}
			}
			if len(to) > 0 {
				ev.ID = newID()
				for k, took := range s.enqueue(ctx, to, ev) {
					if !took {
						stopped[strconv.FormatInt(to[k].ID, 10)] = at
					}
				}
			}
			at = mark{At: *u.ExpDate, ID: u.ID}
		}
		if len(list) < store.ExpiredBatch {
			return at, stopped, nil
		}
	}
}
