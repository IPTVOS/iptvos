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
// sub-resellers' lines) and of the tickets they may read; the team's hooks
// receive every event. What happens to channels and servers is for the team
// alone (events.go).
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
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Event is one occurrence.
type Event struct {
	ID      string    `json:"id"`
	Name    string    `json:"event"`
	Created time.Time `json:"created"`
	Data    any       `json:"data"`
}

type Service struct {
	st  *store.Store
	box *secure.Box
	log *i18n.Logger
	hc  *http.Client
	q   *queue
	// loading: the events of the last run are being read (outbox.go).
	loading sync.RWMutex

	retryAfter [2]time.Duration // before the second and the third attempt
}

func New(st *store.Store, box *secure.Box, log *i18n.Logger) *Service {
	return &Service{st: st, box: box, log: log, q: newQueue(), hc: GuardedClient(10 * time.Second),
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
					if !PublicIP(ip.IP) {
						return nil, ErrPrivate
					}
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
			},
			TLSHandshakeTimeout: 5 * time.Second,
		},
	}
}

// ErrPrivate: the address is refused (PublicIP).
var ErrPrivate = errors.New("the address is in a private network")

// AllowPrivateSources: ALLOW_PRIVATE_SOURCES=1 lets sources (M3U, EPG,
// providers, logos) live in the server's own network – a panel with a LAN
// provider.
var AllowPrivateSources = os.Getenv("ALLOW_PRIVATE_SOURCES") == "1"

// special-purpose ranges beyond what net.IP knows: CGNAT, "this network",
// benchmarking, protocol assignments, reserved; and the IPv6 ranges that
// carry an IPv4 address (NAT64, 6to4, IPv4-compatible) or are site-local
var special = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"100.64.0.0/10", "0.0.0.0/8", "198.18.0.0/15", "192.0.0.0/24", "240.0.0.0/4",
		"64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "::/96", "fec0::/10"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

// PublicIP tells whether ip is an address on the internet, not one of a
// server's own network.
func PublicIP(ip net.IP) bool {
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
// owner account of the line concerned (nil = operator line). It waits for
// no delivery; the event is stored until it was made (outbox.go).
func (s *Service) Publish(ctx context.Context, name string, owner *int64, data any) {
	if s == nil {
		return
	}
	hooks, err := s.st.WebhooksFor(context.WithoutCancel(ctx), name, owner)
	s.publish(ctx, name, hooks, err, data)
}

// PublishFor is Publish for an event whose payload holds something that
// opens a line's login: data(true) goes to the panel's own hooks, the team's
// and those of accounts that may read line passwords, data(false) to the
// hooks of the other accounts.
func (s *Service) PublishFor(ctx context.Context, name string, owner *int64, data func(full bool) any) {
	if s == nil {
		return
	}
	hooks, err := s.st.WebhooksFor(context.WithoutCancel(ctx), name, owner)
	if err != nil || len(hooks) == 0 {
		s.publish(ctx, name, hooks, err, nil)
		return
	}
	sees := map[int64]bool{}
	var full, rest []store.Webhook
	for _, h := range hooks {
		ok := h.AccountID == nil
		if !ok {
			var known bool
			if ok, known = sees[*h.AccountID]; !known {
				ok = s.seesPasswords(ctx, *h.AccountID)
				sees[*h.AccountID] = ok
			}
		}
		if ok {
			full = append(full, h)
		} else {
			rest = append(rest, h)
		}
	}
	if len(full) > 0 {
		s.publish(ctx, name, full, nil, data(true))
	}
	if len(rest) > 0 {
		s.publish(ctx, name, rest, nil, data(false))
	}
}

// seesPasswords: the account may read line passwords (the team; a reseller
// by its permissions). What cannot be looked up counts as no.
func (s *Service) seesPasswords(ctx context.Context, account int64) bool {
	ctx = context.WithoutCancel(ctx)
	a, err := s.st.AdminByID(ctx, account)
	if err != nil {
		return false
	}
	rights, err := s.st.EffectiveRights(ctx, a, store.TrialDefaults{})
	return err == nil && rights.SeePasswords
}

// publish queues the event for hooks (err: they could not be looked up).
func (s *Service) publish(ctx context.Context, name string, hooks []store.Webhook, err error, data any) {
	if err != nil {
		s.log.Error("log.webhook_lookup_failed", "event", name, "error", err.Error())
		return
	}
	if len(hooks) == 0 {
		return
	}
	took := s.enqueue(ctx, hooks, Event{ID: newID(), Name: name, Created: time.Now().UTC(), Data: data})
	for i := range hooks {
		if !took[i] {
			s.log.Warn("log.webhook_dropped", "url", host(hooks[i].URL), "event", name)
		}
	}
}

// Run delivers queued events until ctx ends; failed deliveries are retried
// after 30 s and 5 min (three attempts). It starts with what the last run
// left. queue.go: which one is next.
func (s *Service) Run(ctx context.Context) {
	for {
		err := s.restore(ctx)
		if err == nil {
			break
		}
		if ctx.Err() == nil {
			s.noted(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(outboxAgain):
		}
	}
	s.q.run(ctx, func(j job) { s.attempt(ctx, j) })
}

// attempt delivers a job once and plans the next attempt when it fails.
func (s *Service) attempt(ctx context.Context, j job) {
	if time.Since(j.ev.Created) > outboxKeep {
		s.tooOld(1)
		s.done(ctx, j)
		return
	}
	// the hook as it is now: gone, switched off or its account disabled since,
	// or with a new secret or address
	switch h, err := s.st.WebhookForDelivery(ctx, j.hook.ID); {
	case errors.Is(err, store.ErrNotFound):
		s.done(ctx, j)
		return
	case err == nil:
		j.hook = h
	}
	d, err := s.deliver(ctx, j)
	if err != nil && ctx.Err() != nil { // the panel stops: not an attempt, the next run sends it
		return
	}
	if d != nil {
		_ = s.st.LogDelivery(context.WithoutCancel(ctx), j.hook.ID, *d)
	}
	if err == nil || j.tries >= len(s.retryAfter) {
		s.done(ctx, j)
		return
	}
	wait := s.retryAfter[j.tries]
	j.tries++
	if j.id != 0 {
		s.noted(s.st.RetryOutbox(context.WithoutCancel(ctx), j.id, j.tries, time.Now().Add(wait)))
	}
	s.q.later(j, wait)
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

// deliver sends a job once; the attempt is nil when it could not be made.
func (s *Service) deliver(ctx context.Context, j job) (*store.WebhookDelivery, error) {
	secret, err := s.box.Open(j.hook.SecretEnc)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	d := store.WebhookDelivery{Event: j.ev.Name, EventID: j.ev.ID, Attempt: j.tries + 1}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.hook.URL, bytes.NewReader(j.body))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "IPTVOS-Webhooks/1")
		req.Header.Set("X-IPTVOS-Event", j.ev.Name)
		req.Header.Set("X-IPTVOS-Delivery", j.ev.ID)
		req.Header.Set("X-IPTVOS-Signature", Sign(secret, j.body))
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
	return &d, err
}

// Test sends a "ping" event to one hook now and returns the result.
func (s *Service) Test(ctx context.Context, h store.Webhook) store.WebhookDelivery {
	ev := Event{ID: newID(), Name: "ping", Created: time.Now().UTC(), Data: map[string]string{"message": "IPTVOS webhook test"}}
	body, _ := json.Marshal(ev)
	if d, _ := s.deliver(ctx, job{hook: &h, ev: ev, body: body}); d != nil {
		_ = s.st.LogDelivery(context.WithoutCancel(ctx), h.ID, *d)
	}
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

// RunExpiry emits line.expiring and line.expired (expiry.go; checked every
// 5 minutes; how far each hook got survives restarts, expiry.go).
func (s *Service) RunExpiry(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.expiryRound(ctx)
	}
}

// LineData is the payload of line events (no password hashes). start_hours is
// the time of an activation code that nobody has played yet.
func LineData(u *store.User) map[string]any {
	return map[string]any{
		"id": u.ID, "username": u.Username, "status": u.Status, "exp_date": u.ExpDate, "max_connections": u.MaxConnections,
		"is_trial": u.IsTrial, "owner_id": u.OwnerID, "package_id": u.PackageID, "kind": u.Kind, "customer_id": u.CustomerID,
		"created_at": u.CreatedAt, "external_ref": u.ExternalRef, "start_hours": u.StartHours,
	}
}
