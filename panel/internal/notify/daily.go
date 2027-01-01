package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"html"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Daily channel report: e-mail gets the problems of single channels once a
// day – an overview (how many channels, down now, problems, downtime) and a
// report (one row per channel) – instead of every report of the interval and
// every recovery. Telegram, webhooks and the incident keep the interval
// (digest.go); server problems and mass outages are still e-mailed at once.

const (
	dailyAtHour  = 9                // local time of the daily report
	dailyRetry   = 30 * time.Minute // after a report nobody got
	dailyListMax = 40               // channels in the e-mail's table (the panel has them all)
)

// dayStat is one channel since the last daily report.
type dayStat struct {
	name, link string
	kinds      map[string]int       // kind -> counted problems
	last       map[string]time.Time // kind -> last counted (one per episode)
	hits       int
	downs      int           // times it went down
	downSince  time.Time     // down now (zero: playing)
	downFor    time.Duration // downtime that ended
	lastHit    time.Time
}

// dailyLine is one channel of the daily report.
type dailyLine struct {
	Name, Link string
	Kinds      map[string]int
	Hits       int
	Downs      int
	DownNow    bool
	Downtime   time.Duration
	Last       time.Time
}

// dayCount takes a channel event into the day (g.mu held); it runs whether
// the interval reports are on or not.
func (g *digest) dayCount(link, name, kind string, resolved bool, now time.Time) {
	if g.day == nil {
		g.day = map[string]*dayStat{}
	}
	c := g.day[link]
	if c == nil {
		c = &dayStat{link: link, kinds: map[string]int{}, last: map[string]time.Time{}}
		g.day[link] = c
	}
	c.name = name
	g.touched(link)
	if resolved {
		if !c.downSince.IsZero() {
			c.downFor += now.Sub(c.downSince)
			c.downSince = time.Time{}
		}
		return
	}
	if (kind == "down" || kind == "dead") && c.downSince.IsZero() {
		c.downSince = now
		c.downs++
	}
	if t, ok := c.last[kind]; ok && now.Sub(t) < digestEpisode {
		return
	}
	c.last[kind] = now
	c.kinds[kind]++
	c.hits++
	c.lastHit = now
}

// dayTaken is a day out of the counter, until its report is sent.
type dayTaken struct {
	stats map[string]*dayStat
	since time.Time
	at    time.Time
}

// takeDay returns the day's channels (down now first, then by downtime and
// problems) and starts the next day: channels still down stay in it. When the
// report cannot be sent, putBack makes the taken day part of the next one.
func (g *digest) takeDay(now time.Time) (lines []dailyLine, taken dayTaken) {
	g.mu.Lock()
	defer g.mu.Unlock()
	taken = dayTaken{g.day, g.daySince, now}
	next := map[string]*dayStat{}
	for link, c := range g.day {
		l := dailyLine{Name: c.name, Link: link, Kinds: c.kinds, Hits: c.hits, Downs: c.downs, Downtime: c.downFor, Last: c.lastHit}
		if !c.downSince.IsZero() {
			l.DownNow = true
			l.Downtime += now.Sub(c.downSince)
			next[link] = &dayStat{name: c.name, link: link, kinds: map[string]int{}, last: map[string]time.Time{}, downSince: now}
		}
		if l.Hits > 0 || l.DownNow {
			lines = append(lines, l)
		}
	}
	g.day, g.daySince, g.dayWhole = next, now, true
	sort.Slice(lines, func(a, b int) bool {
		x, y := lines[a], lines[b]
		if x.DownNow != y.DownNow {
			return x.DownNow
		}
		if x.Downtime != y.Downtime {
			return x.Downtime > y.Downtime
		}
		if x.Hits != y.Hits {
			return x.Hits > y.Hits
		}
		return x.Name < y.Name
	})
	return lines, taken
}

// putBack adds a taken day to the running one.
func (g *digest) putBack(t dayTaken) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.day == nil {
		g.day = map[string]*dayStat{}
	}
	g.daySince, g.dayWhole = t.since, true
	for link, old := range t.stats {
		c := g.day[link]
		if c == nil {
			c = &dayStat{name: old.name, link: link, kinds: map[string]int{}, last: map[string]time.Time{}}
			g.day[link] = c
		}
		c.hits += old.hits
		c.downs += old.downs
		c.downFor += old.downFor
		if !old.downSince.IsZero() { // down when it was taken: counted from then on in the running day
			c.downFor += t.at.Sub(old.downSince)
		}
		for k, n := range old.kinds {
			c.kinds[k] += n
		}
		for k, at := range old.last {
			if at.After(c.last[k]) {
				c.last[k] = at
			}
		}
		if old.lastHit.After(c.lastHit) {
			c.lastHit = old.lastHit
		}
	}
}

// savedStat is a dayStat in the database.
type savedStat struct {
	Name      string               `json:"name"`
	Kinds     map[string]int       `json:"kinds"`
	Last      map[string]time.Time `json:"last"`
	Hits      int                  `json:"hits"`
	Downs     int                  `json:"downs"`
	DownSince time.Time            `json:"down_since"`
	DownFor   time.Duration        `json:"down_for"`
	LastHit   time.Time            `json:"last_hit"`
}

// loadDay adds the day the last run left to what was counted since the start.
func (s *Service) loadDay(ctx context.Context) error {
	since, saved, err := s.st.DailyChannels(ctx)
	if err != nil || since.IsZero() {
		return err
	}
	now := time.Now()
	stats := map[string]*dayStat{}
	s.dg.mu.Lock()
	for link, raw := range saved {
		var v savedStat
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		stats[link] = &dayStat{name: v.Name, link: link, kinds: v.Kinds, last: v.Last, hits: v.Hits, downs: v.Downs, downSince: v.DownSince, downFor: v.DownFor, lastHit: v.LastHit}
		if v.DownSince.IsZero() {
			continue
		}
		// Still down, as far as is known: the health record says when it plays.
		if s.dg.day == nil {
			s.dg.day = map[string]*dayStat{}
		}
		if s.dg.day[link] == nil {
			s.dg.day[link] = &dayStat{name: v.Name, link: link, kinds: map[string]int{}, last: map[string]time.Time{}, downSince: now}
		}
	}
	s.dg.mu.Unlock()
	s.dg.putBack(dayTaken{stats, since, now})
	return nil
}

// saveDay writes what changed since the last time.
func (s *Service) saveDay(ctx context.Context) {
	g := s.dg
	g.mu.Lock()
	whole := g.dayWhole
	out := map[string]json.RawMessage{}
	for link, c := range g.day {
		if !whole && !g.dayDirty[link] {
			continue
		}
		if raw, err := json.Marshal(savedStat{c.name, c.kinds, c.last, c.hits, c.downs, c.downSince, c.downFor, c.lastHit}); err == nil {
			out[link] = raw
		}
	}
	since, dirty := g.daySince, g.dayDirty
	g.dayDirty, g.dayWhole = nil, false
	g.mu.Unlock()
	if !whole && len(out) == 0 {
		return
	}
	if err := s.st.SaveDailyChannels(ctx, since, out, whole); err != nil {
		g.mu.Lock() // again the next time
		g.dayWhole = g.dayWhole || whole
		for link := range dirty {
			g.touched(link)
		}
		g.mu.Unlock()
		if ctx.Err() == nil {
			s.log.Warn("log.daily_save_failed", "error", err.Error())
		}
	}
}

// touched marks a channel of the day as changed (g.mu held).
func (g *digest) touched(link string) {
	if g.dayDirty == nil {
		g.dayDirty = map[string]bool{}
	}
	g.dayDirty[link] = true
}

// emailDaily: events e-mail does not get one by one – they are in the daily report.
func emailDaily(ev Event) bool {
	return channelEvent(ev) || ev.Key == "notify.stream_digest" || ev.Key == "notify.stream_digest_ok"
}

// dailyDue: the report of today is not out: the running day began before
// today's report time, and that has come.
func dailyDue(since, now time.Time) bool {
	at := time.Date(now.Year(), now.Month(), now.Day(), dailyAtHour, 0, 0, 0, now.Location())
	return !now.Before(at) && since.Before(at)
}

// WatchDaily e-mails the daily channel report around 09:00 in the timezone tz
// returns; the day is kept in the database. A report that cannot be sent is
// tried again every dailyRetry.
func (s *Service) WatchDaily(ctx context.Context, tz func() *time.Location) {
	if tz == nil {
		tz = func() *time.Location { return time.UTC }
	}
	loaded := s.loadDay(ctx) == nil
	var retry time.Time
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			if loaded {
				end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				s.saveDay(end)
				cancel()
			}
			return
		case <-t.C:
		}
		if !loaded { // the database did not answer: nothing is written over the saved day
			if loaded = s.loadDay(ctx) == nil; !loaded {
				continue
			}
		}
		now := time.Now().In(tz())
		s.dg.mu.Lock()
		since := s.dg.daySince
		s.dg.mu.Unlock()
		if dailyDue(since, now) && !now.Before(retry) && !s.sendDaily(ctx, now) {
			retry = now.Add(dailyRetry)
		}
		s.saveDay(ctx)
	}
}

// endDeleted: a channel deleted while it was down is not down any more. It is
// in this report a last time.
func (s *Service) endDeleted(ctx context.Context, now time.Time) {
	if s.st == nil {
		return
	}
	g := s.dg
	g.mu.Lock()
	links := map[int64]string{}
	for link, c := range g.day {
		id, ok := strings.CutPrefix(link, "/channels/")
		if n, err := strconv.ParseInt(id, 10, 64); ok && err == nil && !c.downSince.IsZero() {
			links[n] = link
		}
	}
	g.mu.Unlock()
	if len(links) == 0 {
		return
	}
	gone, err := s.st.StreamsGone(ctx, slices.Collect(maps.Keys(links)))
	if err != nil {
		return // the next report
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, id := range gone {
		if c := g.day[links[id]]; c != nil && !c.downSince.IsZero() {
			c.downFor += now.Sub(c.downSince)
			c.downSince = time.Time{}
			g.touched(links[id])
		}
	}
}

// sendDaily e-mails the day's report to the e-mail channels with channel
// events. The day is over when one of them took it, or when there is none;
// false: nobody did, and the day goes on.
func (s *Service) sendDaily(ctx context.Context, now time.Time) bool {
	s.endDeleted(ctx, now)
	lines, day := s.dg.takeDay(now)
	if len(lines) == 0 || s.st == nil {
		return true
	}
	chans, err := s.st.ListNotifyChannels(ctx)
	if err != nil {
		s.dg.putBack(day)
		return false
	}
	var to []int
	for i, c := range chans {
		if c.Kind == "email" && c.Enabled && slices.Contains(c.Events, TypeStream) {
			to = append(to, i)
		}
	}
	if len(to) == 0 {
		return true
	}
	subject, text, body := s.dailyMail(s.b.Default(), lines, day.since.In(now.Location()), now)
	sent := false
	for _, i := range to {
		c := chans[i]
		some, err := s.mailTo(ctx, c, subject, text, body)
		sent = sent || some
		errText := ""
		if err != nil {
			errText = err.Error()
			s.log.Warn("log.notify_failed", "channel", c.Name, "error", errText)
		}
		_ = s.st.NotifyResult(ctx, c.ID, errText)
	}
	if !sent {
		s.dg.putBack(day)
	}
	return sent
}

// mailTo sends one e-mail to every address of an e-mail channel; sent: at
// least one got it.
func (s *Service) mailTo(ctx context.Context, c store.NotifyChannel, subject, text, body string) (sent bool, err error) {
	if s.mail == nil || !s.mail.Enabled() {
		return false, errors.New("e-mail is not configured on this server (SMTP settings)")
	}
	cfg, err := s.config(c)
	if err != nil {
		return false, err
	}
	var errs []string
	for _, to := range strings.Split(cfg.To, ",") {
		if to = strings.TrimSpace(to); to == "" {
			continue
		}
		if err := s.mail.Send(ctx, mailer.Message{Category: "report", To: to, Subject: subject, Text: text, HTML: body}); err != nil {
			errs = append(errs, to+": "+err.Error())
		} else {
			sent = true
		}
	}
	if len(errs) > 0 {
		return sent, errors.New(strings.Join(errs, "; "))
	}
	return sent, nil
}

// fmtDuration: 2 h 15 min, 45 min, < 1 min.
func fmtDuration(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case d <= 0:
		return "–"
	case m < 1:
		return "< 1 min"
	case m < 60:
		return strconv.Itoa(m) + " min"
	case m%60 == 0:
		return strconv.Itoa(m/60) + " h"
	}
	return strconv.Itoa(m/60) + " h " + strconv.Itoa(m%60) + " min"
}

// colours of the report (mailkit's layout: the card, the text, the lines)
const (
	dColInk    = "#1b1d21"
	dColMuted  = "#6b7280"
	dColLine   = "#e2e5e9"
	dColBlue   = "#3b82f6"
	dColRed    = "#dc2626"
	dColRedBg  = "#fef2f2"
	dColAmber  = "#b45309"
	dColAmbBg  = "#fffbeb"
	dColGreen  = "#15803d"
	dColGrnBg  = "#f0fdf4"
	dColTileBg = "#f8fafc"
)

// dailyMail renders the report: subject, text and HTML.
func (s *Service) dailyMail(lang string, lines []dailyLine, since, now time.Time) (subject, text, body string) {
	T := func(key string, args ...string) string { return s.b.T(lang, key, args...) }
	esc := html.EscapeString
	down, hits := 0, 0
	var downtime time.Duration
	kinds := map[string]int{}
	for _, l := range lines {
		if l.DownNow {
			down++
		}
		hits += l.Hits
		downtime += l.Downtime
		for k, n := range l.Kinds {
			kinds[k] += n
		}
	}
	n := strconv.Itoa(len(lines))
	subject = "[" + s.serverName() + "] " + T("notify.daily_subject", "date", now.Format("02.01.2006"), "n", n, "down", strconv.Itoa(down))
	period := since.Format("02.01. 15:04") + " – " + now.Format("02.01. 15:04")
	panel := ""
	if s.webURL() != "" {
		panel = s.webURL() + s.adminPath()
	}
	kindList := func(m map[string]int) string {
		var out []string
		for k, c := range m {
			out = append(out, T("notify.dk_"+k)+" "+strconv.Itoa(c))
		}
		sort.Strings(out)
		return strings.Join(out, ", ")
	}

	// the text part
	var tb strings.Builder
	fmt.Fprintf(&tb, "%s – %s\n%s\n\n", T("notify.daily_heading"), s.serverName(), period)
	fmt.Fprintf(&tb, "%s\n%s: %s\n%s: %d\n%s: %d\n%s: %s\n", strings.ToUpper(T("notify.daily_overview")),
		T("notify.daily_channels"), n, T("notify.daily_down_now"), down, T("notify.daily_problems"), hits, T("notify.daily_downtime"), fmtDuration(downtime))
	if len(kinds) > 0 {
		fmt.Fprintf(&tb, "%s: %s\n", T("notify.daily_by_kind"), kindList(kinds))
	}
	fmt.Fprintf(&tb, "\n%s\n", strings.ToUpper(T("notify.daily_report")))
	for i, l := range lines {
		if i == dailyListMax {
			fmt.Fprintf(&tb, "%s\n", T("notify.daily_more", "n", strconv.Itoa(len(lines)-dailyListMax)))
			break
		}
		status := T("notify.daily_status_ok")
		if l.DownNow {
			status = T("notify.daily_status_down")
		}
		fmt.Fprintf(&tb, "• %s – %s – %d× (%s) – %s %s\n", l.Name, status, l.Hits, kindList(l.Kinds), T("notify.daily_col_downtime"), fmtDuration(l.Downtime))
	}
	if panel != "" {
		fmt.Fprintf(&tb, "\n%s: %s/channels\n", T("notify.daily_open"), panel)
	}
	fmt.Fprintf(&tb, "\n%s\n", T("notify.daily_footer"))
	text = tb.String()

	// the HTML part
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light"></head>`)
	fmt.Fprintf(&b, `<body style="margin:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:%s">`, dColInk)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">`)
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="max-width:640px;background:#ffffff;border:1px solid %s;border-radius:14px"><tr><td style="padding:28px">`, dColLine)
	fmt.Fprintf(&b, `<p style="margin:0 0 4px;font-size:13px;font-weight:700;color:%s;letter-spacing:.04em;text-transform:uppercase">%s</p>`, dColBlue, esc(s.serverName()))
	fmt.Fprintf(&b, `<h1 style="margin:0 0 4px;font-size:22px;line-height:1.3">%s</h1>`, esc(T("notify.daily_heading")))
	fmt.Fprintf(&b, `<p style="margin:0 0 24px;font-size:14px;color:%s">%s</p>`, dColMuted, esc(period))

	section := func(title string) {
		fmt.Fprintf(&b, `<p style="margin:0 0 10px;font-size:12px;font-weight:700;color:%s;letter-spacing:.06em;text-transform:uppercase">%s</p>`, dColMuted, esc(title))
	}
	section(T("notify.daily_overview"))
	tile := func(label, value, color string) {
		fmt.Fprintf(&b, `<td width="25%%" style="padding:4px"><div style="background:%s;border:1px solid %s;border-radius:10px;padding:12px 10px">`+
			`<div style="font-size:22px;font-weight:700;color:%s">%s</div><div style="font-size:12px;color:%s;margin-top:2px">%s</div></div></td>`,
			dColTileBg, dColLine, color, esc(value), dColMuted, esc(label))
	}
	downColor := dColGreen
	if down > 0 {
		downColor = dColRed
	}
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 -4px 12px"><tr>`)
	tile(T("notify.daily_channels"), n, dColInk)
	tile(T("notify.daily_down_now"), strconv.Itoa(down), downColor)
	tile(T("notify.daily_problems"), strconv.Itoa(hits), dColInk)
	tile(T("notify.daily_downtime"), fmtDuration(downtime), dColInk)
	b.WriteString(`</tr></table>`)
	if len(kinds) > 0 {
		keys := make([]string, 0, len(kinds))
		for k := range kinds {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(a, c int) bool {
			return kinds[keys[a]] > kinds[keys[c]] || kinds[keys[a]] == kinds[keys[c]] && keys[a] < keys[c]
		})
		fmt.Fprintf(&b, `<p style="margin:0 0 24px;font-size:13px;color:%s">%s: `, dColMuted, esc(T("notify.daily_by_kind")))
		for _, k := range keys {
			fmt.Fprintf(&b, `<span style="display:inline-block;margin:2px 4px 2px 0;padding:2px 8px;border-radius:999px;background:%s;color:%s;font-size:12px">%s <b>%d</b></span>`,
				dColAmbBg, dColAmber, esc(T("notify.dk_"+k)), kinds[k])
		}
		b.WriteString(`</p>`)
	}

	section(T("notify.daily_report"))
	th := `style="padding:8px 6px;border-bottom:2px solid ` + dColLine + `;text-align:left;font-size:12px;color:` + dColMuted + `;font-weight:600"`
	fmt.Fprintf(&b, `<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="border-collapse:collapse;font-size:13px;margin-bottom:8px"><tr><th %s>%s</th><th %s>%s</th><th %s>%s</th><th %s>%s</th></tr>`,
		th, esc(T("notify.daily_col_channel")), th, esc(T("notify.daily_col_status")), th, esc(T("notify.daily_col_problems")), th, esc(T("notify.daily_col_downtime")))
	td := `style="padding:9px 6px;border-bottom:1px solid ` + dColLine + `;vertical-align:top"`
	for i, l := range lines {
		if i == dailyListMax {
			break
		}
		name := esc(l.Name)
		if panel != "" {
			name = fmt.Sprintf(`<a href="%s" style="color:%s;text-decoration:none;font-weight:600">%s</a>`, esc(panel+l.Link), dColInk, name)
		} else {
			name = `<b>` + name + `</b>`
		}
		if !l.Last.IsZero() {
			name += fmt.Sprintf(`<div style="font-size:11px;color:%s;margin-top:2px">%s</div>`, dColMuted, esc(T("notify.daily_last", "time", l.Last.In(now.Location()).Format("02.01. 15:04"))))
		}
		label, fg, bg := T("notify.daily_status_ok"), dColGreen, dColGrnBg
		if l.DownNow {
			label, fg, bg = T("notify.daily_status_down"), dColRed, dColRedBg
		}
		status := fmt.Sprintf(`<span style="display:inline-block;padding:2px 8px;border-radius:999px;background:%s;color:%s;font-size:12px;font-weight:600;white-space:nowrap">%s</span>`, bg, fg, esc(label))
		probs := fmt.Sprintf(`<b>%d×</b>`, l.Hits)
		if k := kindList(l.Kinds); k != "" {
			probs += fmt.Sprintf(`<div style="font-size:11px;color:%s;margin-top:2px">%s</div>`, dColMuted, esc(k))
		}
		dt := esc(fmtDuration(l.Downtime))
		if l.Downs > 0 {
			dt += fmt.Sprintf(`<div style="font-size:11px;color:%s;margin-top:2px">%s</div>`, dColMuted, esc(T("notify.daily_downs", "n", strconv.Itoa(l.Downs))))
		}
		fmt.Fprintf(&b, `<tr><td %s>%s</td><td %s>%s</td><td %s>%s</td><td %s style="white-space:nowrap">%s</td></tr>`, td, name, td, status, td, probs, td, dt)
	}
	b.WriteString(`</table>`)
	if len(lines) > dailyListMax {
		fmt.Fprintf(&b, `<p style="margin:8px 0 0;font-size:13px;color:%s">%s</p>`, dColMuted, esc(T("notify.daily_more", "n", strconv.Itoa(len(lines)-dailyListMax))))
	}
	if panel != "" {
		fmt.Fprintf(&b, `<p style="margin:22px 0 0"><a href="%s" style="display:inline-block;background:%s;color:#ffffff;text-decoration:none;font-weight:600;font-size:15px;padding:12px 22px;border-radius:10px">%s</a></p>`,
			esc(panel+"/channels"), dColBlue, esc(T("notify.daily_open")))
	}
	fmt.Fprintf(&b, `</td></tr></table><p style="max-width:640px;font-size:12px;line-height:1.5;color:#9aa1ad;margin:16px 0 0">%s</p>`, esc(T("notify.daily_footer")))
	b.WriteString(`</td></tr></table></body></html>`)
	return subject, text, b.String()
}
