// Package webhooks delivers events of the public API to the URLs the team
// and resellers register (Account › API & webhooks): JSON POSTs signed with
// HMAC-SHA256, retried three times, every attempt logged.
//
// Request:
//
//	POST <url>
//	Content-Type: application/json
//	X-IPTVOS-Event: line.created
//	X-IPTVOS-Delivery: <event id>
//	X-IPTVOS-Signature: sha256=<hex HMAC-SHA256 of the body with the hook's secret>
//
//	{"id": "...", "event": "line.created", "created": "2026-10-07T12:00:00Z", "data": {...}}
//
// Resellers' hooks only receive events of their own lines (and their
// sub-resellers' lines); the team's hooks receive every event.
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Events the API emits.
var Events = []string{
	"line.created", "line.updated", "line.extended", "line.deleted", "line.expired",
	"line.suspended", "line.unsuspended", "credits.low",
	"order.paid", "order.pending", "customer.registered",
}

// Event is one occurrence.
type Event struct {
	ID      string    `json:"id"`
	Name    string    `json:"event"`
	Created time.Time `json:"created"`
	Data    any       `json:"data"`
	owner   *int64    // owner account of the line (scoping)
}

type job struct {
	hook  store.Webhook
	ev    Event
	tries int
}

type Service struct {
	st    *store.Store
	box   *secure.Box
	log   *i18n.Logger
	hc    *http.Client
	queue chan job

	retryAfter [2]time.Duration // before the second and the third attempt
}

const (
	queueSize = 2000
	laneSize  = 1000 // events waiting for one hook
)

func New(st *store.Store, box *secure.Box, log *i18n.Logger) *Service {
	return &Service{st: st, box: box, log: log, queue: make(chan job, queueSize), hc: GuardedClient(10 * time.Second),
		retryAfter: [2]time.Duration{30 * time.Second, 5 * time.Minute}}
}

// GuardedClient is an HTTP client for URLs that users configure: it never
// follows redirects (the target is the configured URL) and refuses
// addresses in the server's own network.
func GuardedClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy: nil,
			// The address is checked after DNS: a name that points into the
			// server's network (Docker services, LAN) is refused.
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
				if err != nil {
					return nil, err
				}
				for _, ip := range ips {
					if !publicIP(ip.IP) {
						return nil, errPrivate
					}
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
			},
			TLSHandshakeTimeout: 5 * time.Second,
		},
	}
}

var errPrivate = errors.New("the address is in a private network")

// AllowPrivateSources: ALLOW_PRIVATE_SOURCES=1 lets sources (M3U, EPG,
// providers, logos) live in the server's own network – a panel with a LAN
// provider.
var AllowPrivateSources = os.Getenv("ALLOW_PRIVATE_SOURCES") == "1"

// special-purpose ranges beyond what net.IP knows: CGNAT, "this network",
// benchmarking, NAT64 (cloud metadata lives behind some of these)
var special = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"100.64.0.0/10", "0.0.0.0/8", "198.18.0.0/15", "64:ff9b::/96"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

func publicIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil { // an IPv4 address, also in its IPv4-mapped IPv6 form (::ffff:a.b.c.d)
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	for _, n := range special {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// SourceClient is the client for sources users configure (M3U, EPG,
// providers, logos): redirects are followed, but every hop is
// dialled through the same guard, so a redirect into the server's network
// is refused too. A proxy, when set, is dialled through the guard as well.
func SourceClient(timeout time.Duration, proxy *url.URL) *http.Client {
	c := GuardedClient(timeout)
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	tr := c.Transport.(*http.Transport)
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
		tr.DisableKeepAlives = true
	}
	if AllowPrivateSources {
		tr.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	}
	return c
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "evt_" + hex.EncodeToString(b[:])
}

// Publish queues event name for the hooks that receive it; owner is the
// owner account of the line concerned (nil = operator line). Never blocks.
func (s *Service) Publish(ctx context.Context, name string, owner *int64, data any) {
	if s == nil {
		return
	}
	hooks, err := s.st.WebhooksFor(context.WithoutCancel(ctx), name, owner)
	if err != nil || len(hooks) == 0 {
		return
	}
	ev := Event{ID: newID(), Name: name, Created: time.Now().UTC(), Data: data, owner: owner}
	for _, h := range hooks {
		select {
		case s.queue <- job{hook: h, ev: ev}:
		default:
			s.dropped(job{hook: h, ev: ev})
		}
	}
}

// Run delivers queued events; failed deliveries are retried after 30 s and
// 5 min (three attempts). Every hook has its own line: an address that
// answers slowly or not at all does not hold up the others, and one hook's
// events go out one after another.
func (s *Service) Run(ctx context.Context) {
	lanes, done := map[int64]chan job{}, make(chan int64)
	count := map[int64]int{}
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-done:
			if count[id]--; count[id] == 0 { // nothing waits: the hook's line ends
				close(lanes[id])
				delete(lanes, id)
				delete(count, id)
			}
		case j := <-s.queue:
			id := j.hook.ID
			if lanes[id] == nil {
				lanes[id] = make(chan job, laneSize)
				go s.lane(ctx, id, lanes[id], done)
			}
			if count[id] == laneSize {
				s.dropped(j)
				continue
			}
			count[id]++
			lanes[id] <- j // never blocks: at most laneSize are counted in
		}
	}
}

func (s *Service) lane(ctx context.Context, id int64, jobs <-chan job, done chan<- int64) {
	for j := range jobs {
		s.attempt(ctx, j)
		select {
		case done <- id:
		case <-ctx.Done():
			return
		}
	}
}

// attempt delivers a job once and plans the next attempt when it fails.
func (s *Service) attempt(ctx context.Context, j job) {
	// the hook as it is now: switched off or deleted since, or with a new secret or address
	switch h, err := s.st.WebhookByID(ctx, j.hook.ID); {
	case errors.Is(err, store.ErrNotFound) || (err == nil && !h.Enabled):
		return
	case err == nil:
		j.hook = *h
	}
	if s.deliver(ctx, j) == nil || j.tries >= 2 {
		return
	}
	wait := s.retryAfter[j.tries]
	j.tries++
	time.AfterFunc(wait, func() {
		select {
		case s.queue <- j:
		default:
			s.dropped(j)
		}
	})
}

func (s *Service) dropped(j job) {
	s.log.Warn("log.webhook_dropped", "url", host(j.hook.URL), "event", j.ev.Name)
}

func host(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return "?"
}

// Sign returns the signature header value of body.
func Sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

var errStatus = errors.New("not accepted")

func (s *Service) deliver(ctx context.Context, j job) error {
	secret, err := s.box.Open(j.hook.SecretEnc)
	if err != nil {
		return err
	}
	body, err := json.Marshal(j.ev)
	if err != nil {
		return err
	}
	start := time.Now()
	d := store.WebhookDelivery{Event: j.ev.Name, EventID: j.ev.ID, Attempt: j.tries + 1}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.hook.URL, bytes.NewReader(body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "IPTVOS-Webhooks/1")
		req.Header.Set("X-IPTVOS-Event", j.ev.Name)
		req.Header.Set("X-IPTVOS-Delivery", j.ev.ID)
		req.Header.Set("X-IPTVOS-Signature", Sign(secret, body))
		var resp *http.Response
		if resp, err = s.hc.Do(req); err == nil {
			resp.Body.Close()
			d.Status = resp.StatusCode
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				err = errStatus
			}
		}
	}
	d.DurationMS = int(time.Since(start).Milliseconds())
	if err != nil && err != errStatus {
		d.Error = strings.ReplaceAll(err.Error(), j.hook.URL, host(j.hook.URL))
	}
	if err == errStatus {
		d.Error = strings.TrimSpace("HTTP " + strconv.Itoa(d.Status) + " " + http.StatusText(d.Status))
	}
	_ = s.st.LogDelivery(context.WithoutCancel(ctx), j.hook.ID, d)
	return err
}

// Test sends a "ping" event to one hook now and returns the result.
func (s *Service) Test(ctx context.Context, h store.Webhook) store.WebhookDelivery {
	ev := Event{ID: newID(), Name: "ping", Created: time.Now().UTC(), Data: map[string]string{"message": "IPTVOS webhook test"}}
	_ = s.deliver(ctx, job{hook: h, ev: ev})
	if list, err := s.st.WebhookDeliveries(ctx, h.ID); err == nil && len(list) > 0 {
		return list[0]
	}
	return store.WebhookDelivery{Event: "ping"}
}

// ValidURL accepts http(s) URLs of public hosts: hooks must not reach into
// the server's own network.
func ValidURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || len(raw) > 500 {
		return false
	}
	h := u.Hostname()
	if h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return false
	}
	if ip := net.ParseIP(h); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified()) {
		return false
	}
	return true
}

// ---- expired lines ------------------------------------------------------------------------

// RunExpiry emits line.expired for lines whose expiry passed (checked every
// 5 minutes; the last scan time survives restarts).
func (s *Service) RunExpiry(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.expiredRound(ctx)
	}
}

// expiredRound sends line.expired for what expired since the last round.
func (s *Service) expiredRound(ctx context.Context) {
	last := time.Now().Add(-5 * time.Minute)
	if v, _ := s.st.Setting(ctx, "webhooks_expired_scan", ""); v != "" {
		if p, err := time.Parse(time.RFC3339, v); err == nil && time.Since(p) < 7*24*time.Hour {
			last = p
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond) // as exact as the database's times
	list, err := s.st.ExpiredLinesSince(ctx, last, now)
	if err != nil {
		return
	}
	for i := range list {
		u := &list[i]
		s.Publish(ctx, "line.expired", u.OwnerID, LineData(u))
	}
	if n := len(list); n >= store.ExpiredBatch && list[n-1].ExpDate != nil { // more than one round takes: the next goes on here
		now = list[n-1].ExpDate.UTC()
	}
	_ = s.st.SetSetting(ctx, "webhooks_expired_scan", now.Format(time.RFC3339Nano))
}

// LineData is the payload of line events (no password hashes).
func LineData(u *store.User) map[string]any {
	return map[string]any{
		"id": u.ID, "username": u.Username, "status": u.Status, "exp_date": u.ExpDate, "max_connections": u.MaxConnections,
		"is_trial": u.IsTrial, "owner_id": u.OwnerID, "package_id": u.PackageID, "kind": u.Kind, "customer_id": u.CustomerID,
		"created_at": u.CreatedAt, "external_ref": u.ExternalRef,
	}
}
