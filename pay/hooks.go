package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type delivery struct {
	Store   string    `json:"store"`
	Hook    string    `json:"hook"`
	Payment string    `json:"payment"`
	Tries   int       `json:"tries"`
	Next    time.Time `json:"next"`
}

var retryAfter = []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

func (s *server) addHook(r *http.Request, st *payStore) (any, error) {
	var in struct {
		URL    string   `json:"url"`
		Secret string   `json:"secret"`
		Events []string `json:"events"`
		Route  string   `json:"route"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	u, err := url.Parse(in.URL)
	if err != nil || !webURL(in.URL) || (u.Scheme != "https" && !s.cfg.PrivateHooks) {
		return nil, bad("bad_url", "url must be a public https address")
	}
	if len(in.Secret) < 16 || len(in.Secret) > 200 {
		return nil, bad("bad_secret", "secret must have 16 to 200 characters")
	}
	if !validRoute(in.Route) || len(in.Events) > 1 || len(in.Events) == 1 && in.Events[0] != "payment.updated" {
		return nil, bad("events", "Choose a supported payment update filter.")
	}
	h := webhook{Route: in.Route, ID: "wh" + token(12), URL: in.URL, Secret: in.Secret}
	err = s.change(st.ID, func(st *payStore) error {
		if len(st.Hooks) >= 5 {
			return bad("too_many", "A store can have 5 webhooks")
		}
		st.Hooks = append(st.Hooks, h)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{"id": h.ID}, nil
}

func (s *server) dropHook(r *http.Request, st *payStore) (any, error) {
	return nil, s.change(st.ID, func(st *payStore) error {
		for i, h := range st.Hooks {
			if h.ID == r.PathValue("id") {
				st.Hooks = append(st.Hooks[:i:i], st.Hooks[i+1:]...)
				return nil
			}
		}
		return errNotFound
	})
}

func sign(secret string, at time.Time, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(m, "%d.", at.Unix())
	m.Write(body)
	return fmt.Sprintf("t=%d,v1=%s", at.Unix(), hex.EncodeToString(m.Sum(nil)))
}

// deliver sends what is due. A newer change of the same payment replaces the
// waiting one: the receiver reads the payment's state itself.
// deliver sends what is due and waits for it. Each store has its own few
// connections, so a slow server of one merchant delays nobody else. A store
// that an earlier pass still serves is left to that pass.
func (s *server) deliver(ctx context.Context) {
	type row struct {
		key string
		d   delivery
	}
	due := map[string][]row{}
	for _, k := range s.j.list("out/") {
		var d delivery
		if s.j.get(k, &d) && !s.now().Before(d.Next) {
			due[d.Store] = append(due[d.Store], row{k, d})
		}
	}
	var wg sync.WaitGroup
	for store, rows := range due {
		if _, busy := s.delivering.LoadOrStore(store, true); busy {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.delivering.Delete(store)
			var mine sync.WaitGroup
			sem := make(chan struct{}, 8)
			for _, r := range rows {
				mine.Add(1)
				sem <- struct{}{}
				go func() {
					defer func() { <-sem; mine.Done() }()
					s.send(ctx, r.key, r.d)
				}()
			}
			mine.Wait()
		}()
	}
	wg.Wait()
}

func (s *server) send(ctx context.Context, k string, d delivery) {
	var st payStore
	var h *webhook
	if s.j.get("store/"+d.Store, &st) {
		for i := range st.Hooks {
			if st.Hooks[i].ID == d.Hook {
				h = &st.Hooks[i]
			}
		}
	}
	var err error
	status := 0
	if h != nil {
		status, err = s.post(ctx, h, d.Payment)
	}
	defer s.lock("pay/" + d.Payment)()
	var now delivery
	if !s.j.get(k, &now) || !now.Next.Equal(d.Next) {
		return // changed meanwhile: the newer one goes out next
	}
	if h != nil && s.console != nil {
		result := "Delivered"
		if err != nil {
			result = "Retry scheduled"
			if d.Tries >= len(retryAfter) {
				result = "Retries exhausted"
			}
		}
		s.recordEvent(logItem{Store: d.Store, Action: "webhook " + d.Payment, Result: result, Attempt: &attempt{Invoice: d.Payment, Hook: d.Hook, Number: d.Tries + 1, HTTP: status}})
	}
	if err == nil || d.Tries >= len(retryAfter) {
		if err != nil {
			slog.Warn("webhook given up", "store", d.Store, "payment", d.Payment, "http_status", status)
		}
		_ = s.j.put(k, nil)
		return
	}
	d.Next = s.now().Add(retryAfter[d.Tries])
	d.Tries++
	_ = s.j.put(k, d)
}

func (s *server) post(ctx context.Context, h *webhook, payment string) (int, error) {
	body, _ := json.Marshal(map[string]string{"type": "payment.updated", "payment_id": payment})
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("IPTVOS-Pay-Signature", sign(h.Secret, s.now(), body))
	res, err := s.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.CopyN(io.Discard, res.Body, 64<<10)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.StatusCode, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return res.StatusCode, nil
}

// hookClient follows no redirects and, unless private is set, connects to
// public addresses only. The check is on the address really dialled.
func hookClient(private bool) *http.Client {
	d := outboundDialer(private)
	return hookTransport(d)
}
func outboundDialer(private bool) *net.Dialer {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if !private {
		d.Control = func(_, addr string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(addr)
			if err != nil || !public(ap.Addr()) {
				return errors.New("not a public address")
			}
			return nil
		}
	}
	return d
}
func hookTransport(d *net.Dialer) *http.Client {
	return &http.Client{
		Timeout:       15 * time.Second,
		Transport:     &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var reserved = func() (out []netip.Prefix) {
	for _, p := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2002::/16", "2001::/32"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return
}()

func public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// run delivers webhooks and looks at every open payment once a minute, so a
// lost call from Bitcart only delays an order.
func (s *server) run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	var wg sync.WaitGroup
	defer wg.Wait()
	// Payments are found while slow webhooks are still being sent.
	var sweeping atomic.Bool
	for last := (time.Time{}); ; {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		if s.now().Sub(last) >= time.Minute && sweeping.CompareAndSwap(false, true) {
			last = s.now()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer sweeping.Store(false)
				s.sweep(ctx)
				s.cleanupClaims()
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.deliver(ctx)
		}()
	}
}

func (s *server) sweep(ctx context.Context) {
	// A slow Bitcart must not delay the payments of the address pools.
	pool, upstream := make(chan struct{}, 8), make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, k := range s.j.list("pay/") {
		var rec payRecord
		if !s.j.get(k, &rec) || rec.Final {
			continue
		}
		sem := upstream
		if rec.Tron != nil && rec.Tron.Upstream == "" {
			sem = pool
		}
		wg.Add(1)
		go func() {
			sem <- struct{}{}
			defer func() { <-sem; wg.Done() }()
			_ = s.refresh(ctx, k[len("pay/"):])
		}()
	}
	wg.Wait()
	for _, k := range s.j.list("code/") {
		var p pairing
		if s.j.get(k, &p) && s.now().After(p.Expires) {
			_ = s.j.put(k, nil)
		}
	}
}
