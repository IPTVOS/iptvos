package webhooks

import (
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type job struct {
	id    int64 // in the table webhook_outbox (0: not there)
	hook  *store.Webhook
	ev    Event
	body  []byte // ev as it is sent
	tries int
	due   time.Time // restore: not before
}

// The bounds of the queue. Its lists grow with use; nothing is reserved.
const (
	hookMax   = 5000  // events waiting for one hook, those waiting for a retry included
	hookShare = 2000  // always free for a hook, however much waits for the others
	queueMax  = 50000 // events waiting for all hooks together (beyond the shares)

	maxSends  = 32              // deliveries at the same time
	maxSlow   = 16              // of them to hooks that answered slowly the last time
	slowAfter = 2 * time.Second // from here on an answer is slow
)

// queue holds the events of each hook in their order. One hook gets one
// event at a time; hooks take turns, and those that answer slowly or not at
// all have only part of the deliveries, so the others always go on.
type queue struct {
	mu     sync.Mutex
	hooks  map[int64]*waiting
	total  int
	slow   map[int64]bool // answered slowly the last time
	ready  [2][]int64     // hooks whose turn is next: quick, slow
	active [2]int         // deliveries under way: quick, slow
	send   func(job)      // nil: not running
}

type waiting struct {
	jobs    []job
	retries int  // waiting for their next attempt
	busy    bool // an event is under way, or its turn is waited for
}

func newQueue() *queue { return &queue{hooks: map[int64]*waiting{}, slow: map[int64]bool{}} }

// add queues a job; false when there is no room.
func (q *queue) add(j job) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.fits(j.hook.ID) {
		return false
	}
	q.total++
	q.put(j)
	return true
}

// room tells whether add would take a job of the hook.
func (q *queue) room(hook int64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.fits(hook)
}

func (q *queue) fits(hook int64) bool {
	h := q.hooks[hook]
	if h == nil {
		return true
	}
	n := len(h.jobs) + h.retries
	return n < hookMax && (n < hookShare || q.total < queueMax)
}

// restore adds the jobs of the last run before run, ahead of what was added
// since; those among them that were added since are left out. It returns the
// jobs without room.
func (q *queue) restore(jobs []job) (refused []job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	since, here := q.hooks, map[int64]bool{}
	q.hooks, q.ready, q.total = map[int64]*waiting{}, [2][]int64{}, 0
	for _, h := range since {
		for _, j := range h.jobs {
			here[j.id] = true
		}
	}
	for _, j := range jobs {
		if here[j.id] {
			continue
		}
		if !q.fits(j.hook.ID) {
			refused = append(refused, j)
			continue
		}
		q.total++
		if wait := time.Until(j.due); wait > 0 {
			if q.hooks[j.hook.ID] == nil {
				q.hooks[j.hook.ID] = &waiting{}
			}
			q.wait(j, wait)
		} else {
			q.put(j)
		}
	}
	for _, h := range since { // taken already
		for _, j := range h.jobs {
			q.total++
			q.put(j)
		}
	}
	return refused
}

// later queues a job of a delivery under way again after d (it keeps its room).
func (q *queue) later(j job, d time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.total++
	q.wait(j, d)
}

// wait puts a job that is counted already after d; its hook is there.
func (q *queue) wait(j job, d time.Duration) {
	h := q.hooks[j.hook.ID]
	h.retries++
	time.AfterFunc(d, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		h.retries--
		q.put(j)
	})
}

// put adds a job that is counted already.
func (q *queue) put(j job) {
	id := j.hook.ID
	h := q.hooks[id]
	if h == nil {
		h = &waiting{}
		q.hooks[id] = h
	}
	h.jobs = append(h.jobs, j)
	if !h.busy {
		h.busy = true
		q.turn(id)
	}
	q.next()
}

func (q *queue) turn(id int64) {
	c := q.class(id)
	q.ready[c] = append(q.ready[c], id)
}

func (q *queue) class(id int64) int {
	if q.slow[id] {
		return 1
	}
	return 0
}

// next starts deliveries while there is room for them.
func (q *queue) next() {
	for q.send != nil && q.active[0]+q.active[1] < maxSends {
		c := 0
		if len(q.ready[1]) > 0 && (q.active[1] == 0 || len(q.ready[0]) == 0 && q.active[1] < maxSlow) {
			c = 1 // one at least, however busy the quick ones are
		}
		if len(q.ready[c]) == 0 {
			return
		}
		id := q.ready[c][0]
		q.ready[c] = q.ready[c][1:]
		h := q.hooks[id]
		j := h.jobs[0]
		h.jobs[0] = job{}
		h.jobs = h.jobs[1:]
		q.active[c]++
		go q.deliver(j, c, q.send)
	}
}

func (q *queue) deliver(j job, class int, send func(job)) {
	start := time.Now()
	send(j)
	took := time.Since(start)
	q.mu.Lock()
	defer q.mu.Unlock()
	id := j.hook.ID
	q.active[class]--
	q.total--
	if took >= slowAfter {
		q.slow[id] = true
	} else {
		delete(q.slow, id)
	}
	h := q.hooks[id]
	switch {
	case len(h.jobs) > 0:
		q.turn(id)
	case h.retries > 0:
		h.busy, h.jobs = false, nil
	default:
		delete(q.hooks, id)
	}
	q.next()
}

// run sends the queued jobs until ctx ends.
func (q *queue) run(ctx context.Context, send func(job)) {
	q.mu.Lock()
	q.send = send
	q.next()
	q.mu.Unlock()
	<-ctx.Done()
	q.mu.Lock()
	q.send = nil
	q.mu.Unlock()
}
