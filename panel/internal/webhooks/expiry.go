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
)

// mark is a place in the lines by expiry: everything up to line ID of the
// moment At was taken.
type mark struct {
	At time.Time `json:"at"`
	ID int64     `json:"id"`
}

// expiredRound sends line.expired for what expired since the last round. A
// hook whose queue is full goes on where it stopped in the next round; the
// others do not wait for it.
func (s *Service) expiredRound(ctx context.Context) {
	last := mark{At: time.Now().Add(-5 * time.Minute), ID: math.MaxInt64}
	if v, _ := s.st.Setting(ctx, expiredScan, ""); v != "" {
		at, id, within := strings.Cut(v, " ")
		if p, err := time.Parse(time.RFC3339, at); err == nil && time.Since(p) < expiredKeep {
			last.At = p
			if within {
				last.ID, _ = strconv.ParseInt(id, 10, 64)
			}
		}
	}
	behind := map[string]mark{}
	if v, _ := s.st.Setting(ctx, expiredBehind, ""); v != "" {
		_ = json.Unmarshal([]byte(v), &behind)
	}
	now := mark{At: time.Now().UTC().Truncate(time.Microsecond), ID: math.MaxInt64} // as exact as the database's times
	next := map[string]mark{}
	// what the hooks that fell behind missed, up to where the others are
	for id, from := range behind {
		if time.Since(from.At) >= expiredKeep {
			from = mark{At: time.Now().Add(-expiredKeep), ID: 0}
		}
		reached, stopped, err := s.sendExpired(ctx, from, last, func(hook string) bool { return hook == id })
		if at, full := stopped[id]; full {
			next[id] = at
		} else if err != nil {
			next[id] = reached
		}
	}
	reached, stopped, err := s.sendExpired(ctx, last, now, func(hook string) bool { _, wait := next[hook]; return !wait })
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
		if s.st.SetSetting(ctx, expiredBehind, string(raw)) != nil {
			return
		}
	}
	_ = s.st.SetSetting(ctx, expiredScan, scan)
}

// sendExpired queues line.expired of the lines after from up to until for the
// hooks that take part, and says how far it got; stopped: the hooks without
// room, and how far each of them got.
func (s *Service) sendExpired(ctx context.Context, from, until mark, takes func(hook string) bool) (at mark, stopped map[string]mark, err error) {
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
				if hooks, err = s.st.WebhooksFor(ctx, "line.expired", u.OwnerID); err != nil {
					return at, stopped, err
				}
				owners[owner] = hooks
			}
			ev := Event{Name: "line.expired", Created: time.Now().UTC(), Data: LineData(u)}
			var to []store.Webhook
			for k := range hooks {
				id := strconv.FormatInt(hooks[k].ID, 10)
				if _, full := stopped[id]; !full && takes(id) {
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
