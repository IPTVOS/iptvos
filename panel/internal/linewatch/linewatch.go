// Package linewatch records where lines are used from and detects shared
// accounts: a line used from more IPs or countries within 24 hours than the
// panel allows raises an alert and, if configured, is disabled.
package linewatch

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

const (
	touchEvery = 10 * time.Minute // one database write per line and IP within this time
	window     = 24 * time.Hour   // sharing rule window
	alertEvery = 6 * time.Hour    // one alert per line within this time
)

// Countries answers the country of an IP ("" = unknown).
type Countries interface{ Country(ip string) string }

// Networks is what a Countries may also know: the network (ASN) of an IP,
// kept with the address for Security › Networks.
type Networks interface {
	ASN(ip string) (uint, string)
	ASNReady() bool
}

type Service struct {
	st     *store.Store
	c      *cache.Cache
	set    *settings.Service
	geo    Countries
	notify alert.Notifier
	log    *i18n.Logger
	hooks  *webhooks.Service // line.updated, line.suspended (nil: none)
}

func New(st *store.Store, c *cache.Cache, set *settings.Service, geo Countries, n alert.Notifier, log *i18n.Logger) *Service {
	return &Service{st: st, c: c, set: set, geo: geo, notify: n, log: log}
}

// SetWebhooks sends the events of a line disabled here. Set before the first use.
func (s *Service) SetWebhooks(h *webhooks.Service) { s.hooks = h }

// Seen records a use of line u from ip (ua may be empty). Cheap on the hot
// path: only the first use per IP within touchEvery reaches the database.
func (s *Service) Seen(ctx context.Context, u *store.User, ip, ua string) {
	if s == nil || u == nil || ip == "" {
		return
	}
	key := "lip:" + strconv.FormatInt(u.ID, 10) + ":" + ip
	if ok, err := s.c.KVSetNX(ctx, key, "1", touchEvery); err != nil || !ok {
		return
	}
	country := ""
	var asn *int64
	if s.geo != nil {
		country = s.geo.Country(ip)
		if n, ok := s.geo.(Networks); ok && n.ASNReady() {
			a, _ := n.ASN(ip)
			asn = new(int64)
			*asn = int64(a)
		}
	}
	if err := s.st.TouchLineIP(ctx, u.ID, ip, country, ua, asn); err != nil {
		return
	}
	s.check(ctx, u)
}

// Over reports whether the spread exceeds the panel's limits.
func Over(v *settings.Values, ips, countries int) bool {
	return (v.ShareMaxIPs > 0 && ips > v.ShareMaxIPs) || (v.ShareMaxCountries > 0 && countries > v.ShareMaxCountries)
}

func (s *Service) check(ctx context.Context, u *store.User) {
	if u.Kind == "restream" {
		return // bought to relay to its servers: not sharing
	}
	v := s.set.Get()
	if v.ShareMaxIPs <= 0 && v.ShareMaxCountries <= 0 {
		return
	}
	ips, countries, err := s.st.LineSpread(ctx, u.ID, time.Now().Add(-window))
	if err != nil || !Over(v, ips, countries) {
		return
	}
	if ok, err := s.c.KVSetNX(ctx, "share:"+strconv.FormatInt(u.ID, 10), "1", alertEvery); err != nil || !ok {
		return // already reported
	}
	args := map[string]string{"user": u.Username, "ips": strconv.Itoa(ips), "countries": strconv.Itoa(countries)}
	disable := v.ShareAction == "disable" && u.Status == "active"
	if disable {
		st := "disabled"
		if nu, err := s.st.UpdateUser(ctx, u.ID, store.UserPatch{Status: &st}); err == nil {
			_ = s.c.InvalidateUser(ctx, nu) // running streams are stopped by the session monitor
			s.hooks.Publish(ctx, "line.updated", nu.OwnerID, webhooks.LineData(nu))
			s.hooks.Publish(ctx, "line.suspended", nu.OwnerID, webhooks.LineData(nu))
		} else {
			disable = false
		}
	}
	key, level := "notify.sharing", alert.LevelWarning
	if disable {
		key, level = "notify.sharing_disabled", alert.LevelCritical
	}
	s.log.Warn("log.sharing", "user", u.Username, "ips", args["ips"], "countries", args["countries"], "disabled", strconv.FormatBool(disable))
	details, _ := json.Marshal(map[string]any{"ips": ips, "countries": countries, "disabled": disable})
	_ = s.st.InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "lines.sharing", TargetType: "lines",
		TargetID: strconv.FormatInt(u.ID, 10), TargetName: u.Username, Status: 200, Details: details})
	alert.Send(s.notify, alert.Event{Type: alert.TypeSecurity, Level: level, Key: key, Args: args, Link: "/lines/" + strconv.FormatInt(u.ID, 10) + "/edit"})
}

// networkDays: Security › Networks shows this many days, so only addresses
// seen in them get their network filled in. Older rows stay untouched.
const (
	networkDays  = 30
	networkBatch = 500
	networkPause = 250 * time.Millisecond
)

// RunNetworks fills in the network of the addresses stored before it was
// kept with them (or while the network database was missing): once per
// start, those of the last 30 days only, in small batches with pauses, as
// soon as the database is there.
func (s *Service) RunNetworks(ctx context.Context) {
	n, ok := s.geo.(Networks)
	if !ok {
		return
	}
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	for !n.ASNReady() {
		if !wait(time.Minute) {
			return
		}
	}
	since := time.Now().AddDate(0, 0, -networkDays)
	for {
		keys, next, err := s.st.LineIPsWithoutNetwork(ctx, since, networkBatch)
		if err != nil || len(keys) == 0 {
			return
		}
		asns := make([]int64, len(keys))
		for i, k := range keys {
			a, _ := n.ASN(k.IP)
			asns[i] = int64(a)
		}
		filled, err := s.st.SetLineIPNetworks(ctx, keys, asns)
		if err != nil || (filled == 0 && !next.After(since)) { // nothing moves: give up rather than turn in place
			return
		}
		since = next
		if !wait(networkPause) { // leave room for the viewers' own writes
			return
		}
	}
}
