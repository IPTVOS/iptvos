package webhooks

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The queue (queue.go) decides which event is next; the table webhook_outbox
// has the same events, so that those waiting, for a retry too, go on after a
// restart. An event whose delivery was cut off by the restart is sent again
// with the same id.

const (
	outboxKeep  = 24 * time.Hour   // older events are not delivered any more
	outboxAgain = 10 * time.Second // the events could not be read: the next try
)

// enqueue queues ev for the hooks and says which of them had room, in their
// order. What the database does not take is delivered all the same, but does
// not survive a restart.
func (s *Service) enqueue(ctx context.Context, hooks []store.Webhook, ev Event) []bool {
	ctx = context.WithoutCancel(ctx)
	took := make([]bool, len(hooks))
	body, err := json.Marshal(ev)
	if err != nil {
		s.log.Error("log.webhook_queue_failed", "error", err.Error())
		return took
	}
	ev.Data = nil     // in the body
	s.loading.RLock() // between the two steps the event is not in the queue yet
	defer s.loading.RUnlock()
	var ids []int64
	for i := range hooks {
		if s.q.room(hooks[i].ID) {
			ids = append(ids, hooks[i].ID)
			took[i] = true
		}
	}
	if len(ids) == 0 {
		return took
	}
	rows, err := s.st.AddOutbox(ctx, ids, store.OutboxEvent{Event: ev.Name, EventID: ev.ID, Body: body, Created: ev.Created})
	s.noted(err)
	for i := range hooks {
		if took[i] {
			j := job{id: rows[hooks[i].ID], hook: &hooks[i], ev: ev, body: body}
			if took[i] = s.q.add(j); !took[i] { // filled up meanwhile
				s.done(ctx, j)
			}
		}
	}
	return took
}

// done takes a job off the table: delivered, given up or without room.
func (s *Service) done(ctx context.Context, j job) {
	if j.id != 0 {
		s.noted(s.st.DeleteOutbox(context.WithoutCancel(ctx), j.id))
	}
}

func (s *Service) noted(err error) {
	if err != nil {
		s.log.Error("log.webhook_queue_failed", "error", err.Error())
	}
}

func (s *Service) tooOld(n int64) {
	if n > 0 {
		s.log.Warn("log.webhooks_too_old", "count", strconv.FormatInt(n, 10), "hours", strconv.Itoa(int(outboxKeep.Hours())))
	}
}

// restore puts the events the last run left into the queue; before run.
func (s *Service) restore(ctx context.Context) error {
	s.loading.Lock()
	defer s.loading.Unlock()
	n, err := s.st.DeleteOldOutbox(ctx, time.Now().Add(-outboxKeep))
	if err != nil {
		return err
	}
	s.tooOld(n)
	hooks, err := s.st.ListWebhooks(ctx, nil)
	if err != nil {
		return err
	}
	list, err := s.st.Outbox(ctx)
	if err != nil {
		return err
	}
	byID := make(map[int64]*store.Webhook, len(hooks))
	for i := range hooks {
		byID[hooks[i].ID] = &hooks[i]
	}
	jobs := make([]job, 0, len(list))
	for _, e := range list {
		h := byID[e.WebhookID]
		if h == nil { // deleted meanwhile, its events with it
			continue
		}
		j := job{id: e.ID, hook: h, ev: Event{ID: e.EventID, Name: e.Event, Created: e.Created}, body: e.Body, tries: e.Tries}
		if e.Due != nil {
			j.due = *e.Due
		}
		jobs = append(jobs, j)
	}
	for _, j := range s.q.restore(jobs) {
		s.log.Warn("log.webhook_dropped", "url", host(j.hook.URL), "event", j.ev.Name)
		s.done(ctx, j)
	}
	return nil
}
