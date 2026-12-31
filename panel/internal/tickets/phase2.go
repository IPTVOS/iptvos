package tickets

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// ---- business hours -----------------------------------------------------------------------

const hoursKey = "ticket_hours"

// Hours are the support hours (minutes from midnight per weekday, Monday
// first; start >= end = closed). SLA policies with business hours count only these.
type Hours struct {
	Enabled bool      `json:"enabled"`
	Days    [7][2]int `json:"days"`
}

// DefaultHours: Monday to Friday 9:00–18:00.
func DefaultHours() Hours {
	h := Hours{Enabled: true}
	for d := 0; d < 5; d++ {
		h.Days[d] = [2]int{9 * 60, 18 * 60}
	}
	return h
}

// SetTimezone sets the zone of the support hours (the panel's timezone, read when needed).
func (s *Service) SetTimezone(loc func() *time.Location) { s.tz = loc }

func (s *Service) loc() *time.Location {
	if s.tz == nil {
		return time.UTC
	}
	return s.tz()
}

func (s *Service) Hours(ctx context.Context) Hours {
	raw, _ := s.st.Setting(ctx, hoursKey, "")
	var h Hours
	if raw == "" || json.Unmarshal([]byte(raw), &h) != nil {
		return DefaultHours()
	}
	return h
}

func (s *Service) SetHours(ctx context.Context, h Hours) error {
	for _, d := range h.Days {
		if d[0] < 0 || d[1] > 24*60 || d[0] > 24*60 || d[1] < 0 {
			return ErrInvalid
		}
	}
	b, _ := json.Marshal(h)
	return s.st.SetSetting(ctx, hoursKey, string(b))
}

// weekday index with Monday = 0.
func weekday(t time.Time) int { return (int(t.Weekday()) + 6) % 7 }

// AddBusiness adds minutes counting only the support hours.
func AddBusiness(start time.Time, minutes int, h Hours, loc *time.Location) time.Time {
	if !h.Enabled {
		return start.Add(time.Duration(minutes) * time.Minute)
	}
	open := false
	for _, d := range h.Days {
		if d[1] > d[0] {
			open = true
		}
	}
	if !open {
		return start.Add(time.Duration(minutes) * time.Minute)
	}
	cur := start.In(loc)
	left := time.Duration(minutes) * time.Minute
	y, m, d := cur.Date()
	for i := range 800 { // day by day in the calendar: a day has 23 or 25 hours when the clock changes
		day := time.Date(y, m, d+i, 0, 0, 0, 0, time.UTC)
		win := h.Days[weekday(day)]
		if win[1] <= win[0] {
			continue
		}
		ws, we := clock(day, win[0], loc), clock(day, win[1], loc)
		if cur.Before(ws) {
			cur = ws
		}
		if avail := we.Sub(cur); left <= avail {
			return cur.Add(left)
		} else if avail > 0 {
			left -= avail
			cur = we
		}
	}
	return cur
}

// clock is the moment the clocks in loc show min minutes after midnight on a
// day of the calendar. At a midnight that the clock change skips it is the change.
func clock(day time.Time, min int, loc *time.Location) time.Time {
	want := day.Add(time.Duration(min) * time.Minute)
	t := time.Date(want.Year(), want.Month(), want.Day(), want.Hour(), want.Minute(), 0, 0, loc)
	if t.Day() != want.Day() {
		t = t.Add(time.Hour)
	}
	return t
}

// ---- SLA ------------------------------------------------------------------------------

// policyFor picks the most specific enabled policy that matches the ticket.
func policyFor(list []store.SLAPolicy, t *store.Ticket) *store.SLAPolicy {
	var best *store.SLAPolicy
	bestScore := -1
	for i := range list {
		p := &list[i]
		if !p.Enabled || (p.Kind != "" && p.Kind != t.Kind) || (p.Priority != "" && p.Priority != t.Priority) ||
			(p.CategoryID != nil && (t.CategoryID == nil || *t.CategoryID != *p.CategoryID)) {
			continue
		}
		score := 0
		if p.Kind != "" {
			score++
		}
		if p.Priority != "" {
			score++
		}
		if p.CategoryID != nil {
			score += 2
		}
		if score > bestScore {
			best, bestScore = p, score
		}
	}
	return best
}

// applySLA sets the policy and the due times (from the ticket's creation).
func (s *Service) applySLA(ctx context.Context, t *store.Ticket) {
	list, err := s.st.SLAPolicies(ctx)
	if err != nil {
		return
	}
	p := policyFor(list, t)
	if p == nil {
		_ = s.st.SetTicketSLA(ctx, t.ID, nil, nil, nil)
		return
	}
	h := s.Hours(ctx)
	if !p.BusinessHours {
		h.Enabled = false
	}
	first := AddBusiness(t.CreatedAt, p.FirstResponseMinutes, h, s.loc())
	res := AddBusiness(t.CreatedAt, p.ResolutionMinutes, h, s.loc())
	var fp *time.Time
	if t.FirstResponseAt == nil {
		fp = &first
	}
	_ = s.st.SetTicketSLA(ctx, t.ID, &p.ID, fp, &res)
	if t.Status == "pending" {
		_ = s.st.PauseSLA(ctx, t.ID)
	}
}

// transition keeps the SLA clock right when a status changes and runs the status rules.
func (s *Service) transition(ctx context.Context, id int64, from, to string) {
	if from == to || to == "" {
		return
	}
	if to == "pending" {
		_ = s.st.PauseSLA(ctx, id)
	} else if from == "pending" {
		_ = s.st.ResumeSLA(ctx, id)
	}
	if to == "resolved" {
		if t, err := s.st.TicketByID(ctx, id); err == nil {
			s.runRules(ctx, t, "resolved", "")
		}
	}
}

// slaRound marks overdue tickets and tells the handler.
func (s *Service) slaRound(ctx context.Context) {
	first, res, err := s.st.SLABreaches(ctx)
	if err != nil {
		return
	}
	for kind, ids := range map[string][]int64{"first": first, "resolution": res} {
		for _, id := range ids {
			_ = s.st.AddTicketEvent(ctx, id, nil, "", "sla_breached", map[string]any{"kind": kind})
			if t, err := s.st.TicketByID(ctx, id); err == nil {
				s.alertHandler(ctx, t, "notify.ticket_sla_"+kind, notify.LevelWarning)
			}
		}
	}
}

// alertHandler tells the side that answers: the team by its notification
// channels, an account by e-mail.
func (s *Service) alertHandler(ctx context.Context, t *store.Ticket, key, level string) {
	args := map[string]string{"subject": t.Subject, "id": strconv.FormatInt(t.ID, 10)}
	if t.HandlerID == nil {
		if s.notify != nil {
			s.notify.Notify(notify.Event{Type: notify.TypeTickets, Level: level, Key: key, Args: args,
				Link: "/tickets/" + strconv.FormatInt(t.ID, 10), Dedupe: key + ":" + strconv.FormatInt(t.ID, 10), Window: 24 * time.Hour})
		}
		return
	}
	acc, err := s.st.AdminByID(ctx, *t.HandlerID)
	if err != nil || acc.Email == "" || acc.Disabled || !s.mailReady() {
		return
	}
	lang := s.b.Resolve(acc.Lang, "", "")
	kv := []string{"subject", t.Subject, "id", strconv.FormatInt(t.ID, 10)}
	body := s.b.T(lang, key, kv...)
	if link := s.panelLink(acc.Role, t.ID); link != "" {
		body += "\n\n" + s.b.T(lang, "mail.ticket_open", "url", link)
	}
	go func() {
		_ = s.mail.Send(context.WithoutCancel(ctx), mailMessage(acc.Email, s.serverName(), "["+s.serverName()+"] "+s.b.T(lang, key, kv...), body))
	}()
}

// ---- rules ----------------------------------------------------------------------------

var ruleTriggers = map[string]bool{"created": true, "requester_reply": true, "unanswered": true, "pending": true, "resolved": true}
var ruleActions = map[string]bool{"set_priority": true, "set_category": true, "add_tag": true, "assign": true, "set_status": true, "reply": true, "note": true, "notify": true}

// ValidRule checks a rule before it is stored.
func (s *Service) ValidRule(ctx context.Context, a Actor, r *store.TicketRule) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 || !ruleTriggers[r.Trigger] || len(r.Actions) == 0 || len(r.Actions) > 10 {
		return ErrInvalid
	}
	if (r.Trigger == "unanswered" || r.Trigger == "pending") && r.AfterMinutes < 5 {
		return ErrInvalid
	}
	if utf8.RuneCountInString(r.Conditions.Contains) > 100 {
		return ErrInvalid
	}
	for _, ac := range r.Actions {
		if !ruleActions[ac.Type] {
			return ErrInvalid
		}
		switch ac.Type {
		case "set_priority":
			if !priorities[ac.Value] {
				return ErrInvalid
			}
		case "set_status":
			if !handlerStatuses[ac.Value] {
				return ErrInvalid
			}
		case "assign":
			if !a.Team {
				return ErrInvalid // only the team has several people per ticket
			}
		case "reply":
			id, _ := strconv.Atoi(ac.Value)
			rep, err := s.st.TicketReplyByID(ctx, id)
			if err != nil || (rep.AccountID != nil && (a.Team || *rep.AccountID != a.AdminID)) {
				return ErrInvalid
			}
		case "note", "add_tag":
			if strings.TrimSpace(ac.Value) == "" || len(ac.Value) > 2000 {
				return ErrInvalid
			}
		}
	}
	return nil
}

func matches(c store.RuleConditions, t *store.Ticket, text string) bool {
	if c.Kind != "" && c.Kind != t.Kind {
		return false
	}
	if c.CategoryID != nil && (t.CategoryID == nil || *t.CategoryID != *c.CategoryID) {
		return false
	}
	if c.Priority != "" && c.Priority != t.Priority {
		return false
	}
	if c.Via != "" && c.Via != t.Via {
		return false
	}
	if c.Contains != "" {
		hay := strings.ToLower(t.Subject + "\n" + text)
		if !strings.Contains(hay, strings.ToLower(c.Contains)) {
			return false
		}
	}
	return true
}

// runRules applies the handler's event rules of a trigger to a ticket.
func (s *Service) runRules(ctx context.Context, t *store.Ticket, trigger, text string) {
	rules, err := s.st.TicketRules(ctx, t.HandlerID, trigger, true)
	if err != nil {
		return
	}
	for _, r := range rules {
		if matches(r.Conditions, t, text) {
			if ok, _ := s.st.RuleRunOnce(ctx, r.ID, t.ID, time.Now()); ok {
				t = s.applyRule(ctx, r, t)
			}
		}
	}
}

// timeRulesRound runs the rules that wait (unanswered, waiting for the requester).
func (s *Service) timeRulesRound(ctx context.Context) {
	rules, err := s.st.TimeRules(ctx)
	if err != nil {
		return
	}
	for _, r := range rules {
		list, err := s.st.TimeRuleTickets(ctx, r)
		if err != nil {
			s.log.Warn("log.ticket_rule_failed", "rule", r.Name, "error", err.Error())
			continue
		}
		for i := range list {
			t := &list[i]
			if !matches(r.Conditions, t, "") {
				continue
			}
			if ok, _ := s.st.RuleRunOnce(ctx, r.ID, t.ID, t.LastMessageAt); ok {
				s.applyRule(ctx, r, t)
			}
		}
	}
}

// applyRule carries out a rule's actions (rules do not start other rules).
func (s *Service) applyRule(ctx context.Context, r store.TicketRule, t *store.Ticket) *store.Ticket {
	who := "⚙ " + r.Name
	_ = s.st.AddTicketEvent(ctx, t.ID, nil, who, "rule", map[string]any{"rule": r.ID, "name": r.Name})
	for _, ac := range r.Actions {
		cur, err := s.st.TicketByID(ctx, t.ID)
		if err != nil {
			return t
		}
		switch ac.Type {
		case "set_priority":
			v := ac.Value
			if nt, err := s.st.UpdateTicket(ctx, t.ID, store.TicketPatch{Priority: &v}, nil, who); err == nil {
				s.applySLA(ctx, nt)
			}
		case "set_category":
			id, _ := strconv.Atoi(ac.Value)
			if nt, err := s.st.UpdateTicket(ctx, t.ID, store.TicketPatch{CategoryID: &id}, nil, who); err == nil {
				s.applySLA(ctx, nt)
			}
		case "add_tag":
			tag := strings.ToLower(strings.TrimSpace(ac.Value))
			if slices.Contains(cur.Tags, tag) {
				continue
			}
			tags := append(append([]string{}, cur.Tags...), tag)
			_, _ = s.st.UpdateTicket(ctx, t.ID, store.TicketPatch{Tags: &tags}, nil, who)
		case "assign":
			if id, err := strconv.ParseInt(ac.Value, 10, 64); err == nil && cur.HandlerID == nil {
				_, _ = s.st.UpdateTicket(ctx, t.ID, store.TicketPatch{AssigneeID: &id}, nil, who)
			}
		case "set_status":
			v := ac.Value
			if _, err := s.st.UpdateTicket(ctx, t.ID, store.TicketPatch{Status: &v}, nil, who); err == nil {
				s.transition(ctx, t.ID, cur.Status, v)
			}
		case "reply":
			id, _ := strconv.Atoi(ac.Value)
			if rep, err := s.st.TicketReplyByID(ctx, id); err == nil {
				s.autoReply(ctx, cur, fillVars(rep.Body, cur), "")
			}
		case "note":
			m := store.TicketMessage{Kind: "note", Side: "handler", AuthorName: who, Body: ac.Value}
			_, _, _ = s.st.AddTicketMessage(ctx, t.ID, m, nil, "")
		case "notify":
			s.alertHandler(ctx, cur, "notify.ticket_rule", notify.LevelInfo)
		}
	}
	if nt, err := s.st.TicketByID(ctx, t.ID); err == nil {
		return nt
	}
	return t
}

// fillVars fills the placeholders a rule's reply can use.
func fillVars(body string, t *store.Ticket) string {
	return strings.NewReplacer("{customer_name}", firstNonEmpty(t.RequesterName, t.AccountName), "{line_username}", t.LineName,
		"{ticket}", "#"+strconv.FormatInt(t.ID, 10)).Replace(body)
}

// autoReply answers a ticket in the name of its handler (signed as an
// automatic message) and moves it to status ("" = waiting for the requester).
func (s *Service) autoReply(ctx context.Context, t *store.Ticket, body, status string) {
	if status == "" {
		status = "pending"
	}
	name := s.b.T(s.b.Resolve(t.Lang, "", ""), "mail.ticket_automatic")
	m := store.TicketMessage{Kind: "reply", Side: "handler", AuthorName: name, Body: body}
	nt, id, err := s.st.AddTicketMessage(ctx, t.ID, m, nil, status)
	if err != nil {
		return
	}
	m.ID, m.TicketID = id, t.ID
	s.transition(ctx, t.ID, t.Status, status)
	s.announce(ctx, nt, m, false)
}

// ---- incidents ------------------------------------------------------------------------

// incidentText is an incident's text in a language (falls back to English).
func incidentText(i *store.Incident, lang, field string) string {
	var tr map[string]map[string]string
	_ = json.Unmarshal(i.Translations, &tr)
	if v := tr[lang][field]; v != "" {
		return v
	}
	switch field {
	case "title":
		return i.Title
	case "message":
		return i.Message
	}
	return i.Resolution
}

// linkIncident attaches a new customer ticket to the open incident about its channel.
func (s *Service) linkIncident(ctx context.Context, t *store.Ticket) {
	if t.Kind != "customer" {
		return
	}
	inc, err := s.st.IncidentForStream(ctx, t.StreamID)
	if err != nil || inc == nil || (len(inc.StreamIDs) > 0 && t.StreamID == nil) {
		return
	}
	if s.st.LinkTicketIncident(ctx, t.ID, inc.ID) == nil {
		_ = s.st.AddTicketEvent(ctx, t.ID, nil, "", "incident", map[string]any{"incident": inc.ID})
	}
}

var ErrIncidentClosed = errors.New("the incident is already resolved")

// ResolveIncident ends an incident and, when set, answers its open tickets
// (in each handler's name, as an automatic message) and resolves them.
func (s *Service) ResolveIncident(ctx context.Context, id int64, by string) (int, error) {
	ok, err := s.st.ResolveIncident(ctx, id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrIncidentClosed
	}
	inc, err := s.st.IncidentByID(ctx, id)
	if err != nil {
		return 0, err
	}
	list, err := s.st.IncidentOpenTickets(ctx, id)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range list {
		t := &list[i]
		_ = s.st.AddTicketEvent(ctx, t.ID, nil, by, "incident_resolved", map[string]any{"incident": id})
		if !inc.Notify {
			continue
		}
		body := incidentText(inc, s.b.Resolve(t.Lang, "", ""), "resolution")
		if strings.TrimSpace(body) == "" {
			body = s.b.T(s.b.Resolve(t.Lang, "", ""), "mail.ticket_incident_resolved", "title", incidentText(inc, t.Lang, "title"))
		}
		s.autoReply(ctx, t, body, "resolved")
		n++
	}
	return n, nil
}

// incidentRound resolves incidents whose channels run again and warns the
// team about channels many customers report without an incident.
func (s *Service) incidentRound(ctx context.Context) {
	if list, err := s.st.Incidents(ctx, true); err == nil {
		for _, inc := range list {
			if !inc.AutoResolve || len(inc.StreamIDs) == 0 || time.Since(inc.CreatedAt) < 5*time.Minute {
				continue
			}
			healthy := true
			for _, sid := range inc.StreamIDs {
				st, err := s.st.TicketChannelState(ctx, sid)
				if err != nil || !(st.Status == "" || st.Status == "ok") || (st.OkAt != nil && time.Since(*st.OkAt) > 10*time.Minute) {
					healthy = false
					break
				}
			}
			if healthy {
				_, _ = s.ResolveIncident(ctx, inc.ID, "auto")
			}
		}
	}
	reports, err := s.st.StreamReports(ctx, time.Now().Add(-time.Hour))
	if err != nil || s.notify == nil {
		return
	}
	for sid, n := range reports {
		if n < 3 {
			continue
		}
		name := strconv.FormatInt(sid, 10)
		if st, err := s.st.TicketChannelState(ctx, sid); err == nil {
			name = st.Name
		}
		s.notify.Notify(notify.Event{Type: notify.TypeTickets, Level: notify.LevelWarning, Key: "notify.ticket_outage",
			Args: map[string]string{"channel": name, "n": strconv.Itoa(n)}, Link: "/tickets?tab=incidents",
			Dedupe: "ticket_outage:" + strconv.FormatInt(sid, 10), Window: time.Hour})
	}
}

// ---- ratings --------------------------------------------------------------------------

// Rate stores the requester's rating of a resolved or closed ticket.
func (s *Service) Rate(ctx context.Context, a Actor, t *store.Ticket, rating int, comment string) error {
	if s.Access(ctx, a, t) != Requester || (t.Status != "resolved" && t.Status != "closed") || rating < 1 || rating > 5 {
		return ErrNotAllowed
	}
	comment = strings.TrimSpace(comment)
	if len([]rune(comment)) > 1000 {
		return ErrInvalid
	}
	if err := s.st.RateTicket(ctx, t.ID, rating, comment); err != nil {
		return err
	}
	_ = s.st.AddTicketEvent(ctx, t.ID, a.adminPtr(), a.Name, "rated", map[string]any{"rating": rating})
	if rating <= 2 {
		s.alertHandler(ctx, t, "notify.ticket_low_rating", notify.LevelWarning)
	}
	return nil
}

// Quality returns SLA and satisfaction figures of the actor's tier.
func (s *Service) Quality(ctx context.Context, a Actor, from, to time.Time) (*store.TicketQuality, error) {
	var f store.TicketFilter
	if a.Team {
		f.Any = true
	} else {
		sub, err := s.st.SubtreeIDs(ctx, a.AdminID)
		if err != nil {
			return nil, err
		}
		f.Handlers = append([]int64{a.AdminID}, sub...)
	}
	return s.st.TicketQualityFor(ctx, f, from, to)
}
