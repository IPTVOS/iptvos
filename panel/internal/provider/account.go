package provider

import (
	"context"
	"encoding/json"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	accountTTL      = 10 * time.Minute
	accountEvery    = 5 * time.Minute
	expiresSoon     = 7 * 24 * time.Hour
	expiresTomorrow = 24 * time.Hour
)

// xcLogin extracts the Xtream Codes API base and login from a playlist URL
// (http://host:port/get.php?username=U&password=P&type=… or the XUI form
// http://host:port/playlist/U/P/m3u_plus).
func xcLogin(raw string) (base, user, pass string, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", "", "", false
	}
	q := u.Query()
	user, pass = q.Get("username"), q.Get("password")
	if user != "" && pass != "" {
		dir := u.Path[:strings.LastIndex(u.Path, "/")+1] // panels may live below a path
		return u.Scheme + "://" + u.Host + strings.TrimSuffix(dir, "/"), user, pass, true
	}
	// XUI playlist URL: /playlist/<user>/<pass>/<type>; stream URLs:
	// /live|movie|series/<user>/<pass>/<id>.<ext> or /<user>/<pass>/<id>.
	// Split the escaped path: a login may hold an escaped "/".
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	for i, s := range parts {
		if s, err := url.PathUnescape(s); err == nil {
			parts[i] = s
		}
	}
	switch {
	case len(parts) >= 3 && (parts[0] == "playlist" || parts[0] == "live" || parts[0] == "movie" || parts[0] == "series"):
		user, pass = parts[1], parts[2]
	case len(parts) == 3 && !strings.Contains(parts[0], "."):
		user, pass = parts[0], parts[1]
	default:
		return "", "", "", false
	}
	return u.Scheme + "://" + u.Host, user, pass, user != "" && pass != ""
}

// flexInt reads numbers that panels send as numbers or strings.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil // unexpected value: treat as unknown
	}
	*f = flexInt(n)
	return nil
}

// Account returns the provider's account state (cached; force re-reads it).
func (s *Service) Account(ctx context.Context, p *store.Provider, force bool) *Account {
	key := "pacc:" + strconv.FormatInt(p.ID, 10)
	if !force {
		if v, ok, _ := s.c.KVGet(ctx, key); ok {
			var a Account
			if json.Unmarshal([]byte(v), &a) == nil {
				return &a
			}
		}
	}
	a := s.readAccount(ctx, p)
	if running, err := s.Running(ctx); err == nil {
		a.Running = len(running[p.ID]) + s.titlesOf(p.ID)
	}
	// The provider's own limit replaces the one stored in the panel.
	if a.Supported && a.Auth && a.Max > 0 && p.MaxConnections != a.Max {
		if err := s.st.SetProviderMaxConnections(context.WithoutCancel(ctx), p.ID, a.Max); err == nil {
			s.log.Info("log.provider_limit_synced", "provider", p.Name, "max", strconv.Itoa(a.Max))
			p.MaxConnections = a.Max
		}
	}
	a.Warnings = accountWarnings(a, p, time.Now())
	if b, err := json.Marshal(a); err == nil {
		_ = s.c.KVSet(context.WithoutCancel(ctx), key, string(b), accountTTL)
	}
	// Kept on the provider row too: the list shows it without a second
	// request and it survives a restart.
	_ = s.st.SaveProviderAccount(context.WithoutCancel(ctx), p.ID, storedAccount(a))
	return a
}

// storedAccount is the account state as kept on the provider row. The
// provider's "no expiry" (exp_date 0 / null) becomes Unlimited.
func storedAccount(a *Account) store.ProviderAccount {
	checked := a.CheckedAt
	return store.ProviderAccount{
		Supported: a.Supported, Auth: a.Auth, Status: a.Status, MaxConnections: a.Max, ActiveCons: a.Active,
		ExpDate: a.ExpDate, Unlimited: a.Supported && a.Auth && a.Error == "" && a.ExpDate == nil,
		IsTrial: a.IsTrial, CheckedAt: &checked, Error: a.Error,
	}
}

func (s *Service) readAccount(ctx context.Context, p *store.Provider) *Account {
	a := &Account{CheckedAt: time.Now().UTC()}
	conn, err := s.Open(p)
	if err != nil {
		a.Error = err.Error()
		return a
	}
	base, user, pass, ok := xcLogin(conn.URL)
	if !ok {
		// The playlist URL is not an Xtream Codes one; its streams may be.
		s.mu.Lock()
		if pl := s.lists[p.ID]; pl != nil && len(pl.Entries) > 0 {
			base, user, pass, ok = xcLogin(pl.Entries[0].URL)
		}
		s.mu.Unlock()
		if !ok {
			return a // plain M3U: nothing to ask
		}
	}
	a.Supported = true
	q := url.Values{"username": {user}, "password": {pass}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/player_api.php?"+q.Encode(), nil)
	if err != nil {
		a.Error = err.Error()
		return a
	}
	ua := conn.UserAgent
	if ua == "" {
		ua = "IPTVOS"
	}
	req.Header.Set("User-Agent", ua)
	client := webhooks.SourceClient(15*time.Second, conn.Proxy)
	resp, err := client.Do(req)
	if err != nil {
		a.Error = err.Error()
		if pass != "" {
			a.Error = strings.ReplaceAll(a.Error, pass, "…") // never leak the password
		}
		return a
	}
	defer resp.Body.Close()
	var body struct {
		UserInfo struct {
			Auth           flexInt `json:"auth"`
			Status         string  `json:"status"`
			ExpDate        flexInt `json:"exp_date"`
			IsTrial        flexInt `json:"is_trial"`
			ActiveCons     flexInt `json:"active_cons"`
			MaxConnections flexInt `json:"max_connections"`
		} `json:"user_info"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		a.Error = "no Xtream Codes answer (" + resp.Status + ")"
		return a
	}
	ui := body.UserInfo
	a.Auth, a.Status, a.IsTrial = ui.Auth == 1, ui.Status, ui.IsTrial == 1
	a.Active, a.Max = int(ui.ActiveCons), int(ui.MaxConnections)
	if ui.ExpDate > 0 {
		t := time.Unix(int64(ui.ExpDate), 0).UTC()
		a.ExpDate = &t
	}
	return a
}

func accountWarnings(a *Account, p *store.Provider, now time.Time) []string {
	w := []string{}
	switch {
	case !a.Supported:
		return w
	case a.Error != "":
		return append(w, "unreachable")
	case !a.Auth:
		return append(w, "auth_failed")
	}
	if a.Status != "" && !strings.EqualFold(a.Status, "active") {
		w = append(w, "not_active")
	}
	if a.ExpDate != nil {
		switch left := a.ExpDate.Sub(now); {
		case left <= 0:
			w = append(w, "expired")
		case left < expiresTomorrow:
			w = append(w, "expires_tomorrow")
		case left < expiresSoon:
			w = append(w, "expires_soon")
		}
	}
	if a.Max > 0 && a.Active >= a.Max {
		w = append(w, "full")
	}
	return w
}

// RunAccounts reads every enabled provider's account regularly and reports
// new problems (login refused, expiry, all connections in use). Expiry is
// reported once a day: 7 days before, the day before and once expired.
// It also reloads a playlist nobody has downloaded for playlistMaxAge, so
// the diff and the missing-source flags stay current (one download).
func (s *Service) RunAccounts(ctx context.Context) {
	t := time.NewTicker(accountEvery)
	defer t.Stop()
	for {
		list, err := s.st.ListProviders(ctx)
		if err == nil {
			for i := range list {
				p := &list[i]
				if !p.Enabled {
					continue
				}
				if p.LastFetchedAt == nil || time.Since(*p.LastFetchedAt) >= playlistMaxAge {
					_, _ = s.Playlist(ctx, p, true) // the error is on the provider row
				}
				a := s.Account(ctx, p, true)
				for _, w := range a.Warnings {
					args := map[string]string{"provider": p.Name, "active": strconv.Itoa(a.Active), "max": strconv.Itoa(a.Max)}
					if a.ExpDate != nil {
						args["date"] = a.ExpDate.Format("2006-01-02")
					}
					level, window := notify.LevelWarning, 12*time.Hour // of the messages; the incident ends with the warning
					switch w {
					case "auth_failed", "expired", "not_active":
						level = notify.LevelCritical
					}
					switch w {
					case "expired", "expires_soon", "expires_tomorrow":
						window = 24 * time.Hour
					}
					s.notify.Notify(notify.Event{Type: notify.TypeHealth, Level: level, Key: "notify.provider_" + w, Args: args,
						Link: "/providers/" + strconv.FormatInt(p.ID, 10), Dedupe: "provider_" + w + ":" + strconv.FormatInt(p.ID, 10), Window: window, ResolveAfter: 6 * accountEvery})
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
