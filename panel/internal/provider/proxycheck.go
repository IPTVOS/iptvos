package provider

// The panel's check of a source proxy: is it reachable, how long does it
// take, and from which address and country does it go out. The panel asks
// its own public address through the proxy for a one-time path and sees
// which address the request came from: no outside service is asked.
// Without a public address of the panel (or when the proxy cannot reach
// it) only the proxy itself is checked: whether it answers and takes the
// login (srcproxy.Dialer.Alive). A proxy in a private network is not checked:
// the panel does not go there (WhyPrivate).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// WhyExitUnknown: the proxy is reachable, its exit address could not be seen.
const WhyExitUnknown = "exit_unknown"

// ProxyCheck is the result of a check.
type ProxyCheck struct {
	OK          bool   `json:"ok"`
	MS          int    `json:"ms"`
	Why         string `json:"why"` // a srcproxy.Why… when it failed; WhyExitUnknown
	ExitIP      string `json:"exit_ip"`
	ExitCountry string `json:"exit_country"`
}

// proxyEchoes are the one-time paths of checks on their way.
type proxyEchoes struct {
	mu sync.Mutex
	m  map[string]string // nonce → the address that asked for it ("": nobody yet)
}

func (e *proxyEchoes) open() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	n := hex.EncodeToString(b[:])
	e.mu.Lock()
	if e.m == nil {
		e.m = map[string]string{}
	}
	e.m[n] = ""
	e.mu.Unlock()
	return n
}

func (e *proxyEchoes) close(n string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	ip := e.m[n]
	delete(e.m, n)
	return ip
}

// ProxyEcho answers the one-time path of a running check and notes where
// the request came from. It tells nothing to anybody else.
func (s *Gate) ProxyEcho(w http.ResponseWriter, r *http.Request) {
	n := r.PathValue("nonce")
	s.echoes.mu.Lock()
	_, ok := s.echoes.m[n]
	if ok {
		s.echoes.m[n] = httpx.ClientIP(r)
	}
	s.echoes.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetProxyCheck plugs in the panel's public address and the country of an
// address (GeoIP).
func (s *Gate) SetProxyCheck(panelURL func() string, country func(ip string) string) {
	s.panelURL, s.country = panelURL, country
}

// CheckProxy checks one proxy now.
func (s *Gate) CheckProxy(ctx context.Context, p srcproxy.Proxy) ProxyCheck {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	base := webhooks.SourceClient(0, nil).Transport.(*http.Transport)
	base.DisableKeepAlives, base.ResponseHeaderTimeout = true, 5*time.Second
	d := proxyDialer(base)
	d.ProxyTimeout, d.ConnectTimeout = 5*time.Second, 8*time.Second
	began := time.Now()
	took := func() int { return int(time.Since(began).Milliseconds()) }

	panel := ""
	if s.panelURL != nil {
		panel = strings.TrimRight(s.panelURL(), "/")
	}
	if panel != "" {
		nonce := s.echoes.open()
		tr := d.Transport(base, p)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, panel+"/api/proxy-echo/"+nonce, nil)
		if err == nil {
			resp, rerr := tr.RoundTrip(req)
			ms := took()
			if resp != nil {
				resp.Body.Close()
			}
			tr.CloseIdleConnections()
			ip := s.echoes.close(nonce)
			switch f, why := srcproxy.Judge(p, req, resp, rerr); {
			case f == srcproxy.FaultProxy:
				return ProxyCheck{MS: ms, Why: why}
			case ip != "":
				out := ProxyCheck{OK: true, MS: ms, ExitIP: ip}
				if s.country != nil {
					out.ExitCountry = s.country(ip)
				}
				return out
			}
			// the proxy did not reach the panel's address, or something
			// else answered there: what is left is the proxy itself
		} else {
			s.echoes.close(nonce)
		}
		began = time.Now()
	}
	if f, why := d.Alive(ctx, p); f != srcproxy.FaultNone {
		return ProxyCheck{MS: took(), Why: why}
	}
	return ProxyCheck{OK: true, MS: took(), Why: WhyExitUnknown}
}

// CheckStoredProxy checks proxy id and stores the result. A proxy that
// answers is no longer set aside for the panel's own requests.
func (s *Gate) CheckStoredProxy(ctx context.Context, id int64) (ProxyCheck, error) {
	row, err := s.st.SourceProxyByID(ctx, id)
	if err != nil {
		return ProxyCheck{}, err
	}
	p, ok := proxyset.One(*row, s.box.Open)
	res := ProxyCheck{Why: srcproxy.WhyLogin}
	if ok {
		res = s.CheckProxy(ctx, p)
	}
	if res.OK {
		s.pool.Clear(id)
	}
	err = s.st.SaveSourceProxyCheck(context.WithoutCancel(ctx), id, res.OK, res.MS, res.Why, res.ExitIP, res.ExitCountry)
	return res, err
}

// proxyCheckEvery is how often the proxies are checked by themselves.
const proxyCheckEvery = 10 * time.Minute

// busy: sources use every connection the proxy may have. A check would be one
// too many, and they show that it works.
func (s *Gate) busy(ctx context.Context, p store.SourceProxy) bool {
	x, ok := proxyset.One(p, s.box.Open)
	if p.MaxConnections == 0 || !ok {
		return false
	}
	l, err := s.pool.Start(srcproxy.Route{Proxies: []int64{p.ID}, Table: []srcproxy.Proxy{x}}, "", "").Next(ctx)
	if err == nil {
		l.Release()
	}
	return errors.Is(err, srcproxy.ErrFull)
}

// RunProxyChecks checks every proxy that is switched on, one after another,
// every ten minutes, until ctx ends. One with a limit that is reached is
// left alone.
func (s *Gate) RunProxyChecks(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		list, err := s.st.ListSourceProxies(ctx)
		if err == nil {
			for _, p := range list {
				if !p.Enabled || s.busy(ctx, p) {
					continue
				}
				_, _ = s.CheckStoredProxy(ctx, p.ID)
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}
		t.Reset(proxyCheckEvery)
	}
}
