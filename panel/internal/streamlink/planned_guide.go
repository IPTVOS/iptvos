package streamlink

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The guide's part of planned recordings: a plan follows its programme when
// the guide moves it, the rules take the episodes the guide lists, and what
// a rule recorded is kept as long as the rule says.

// followGuide moves plan p to where guide has its programme now: the one of
// its title nearest to where the guide had it, at most planReach away, that
// no other plan took (taken, by its start). A plan that has not begun moves
// as a whole; one that records only ends later. A plan whose times were set
// by hand stays where it was put. False: nothing changed.
func followGuide(p *plannedRec, guide []store.EPGProgramme, taken map[int64]bool, now time.Time) bool {
	if !p.follows() {
		return false
	}
	best, dist := -1, planReach+1
	for i, g := range guide {
		if !strings.EqualFold(strings.TrimSpace(g.Title), p.GuideTitle) || taken[g.Start.Unix()] {
			continue
		}
		if d := g.Start.Sub(*p.GuideStart).Abs(); d < dist {
			best, dist = i, d
		}
	}
	if best < 0 {
		return false // the guide does not list it (any more): the plan keeps its time
	}
	g := guide[best]
	taken[g.Start.Unix()] = true
	if p.State == planRecording || !now.Before(p.from().Add(-planLead)) {
		// it records: the end may move, while the recording stays one a server keeps
		if g.Stop.After(p.End) && g.Stop.Sub(p.from()) <= maxKeep && g.Start.Sub(p.Start).Abs() < time.Minute {
			p.End = g.Stop
			return true
		}
		return false
	}
	if g.Start.Equal(p.Start) && g.Stop.Equal(p.End) || !g.Stop.After(g.Start) || g.Stop.Sub(g.Start) > maxKeep {
		return false
	}
	start := g.Start
	p.Start, p.End, p.GuideStart = g.Start, g.Stop, &start
	return true
}

// ruleHit is a programme a rule is for, with the plan it makes of it, or
// why it makes none: "planned" (it has one), "repeat" (the guide calls it a
// repeat) or "recorded" (the rule has this episode).
type ruleHit struct {
	Programme store.EPGProgramme `json:"programme"`
	Skip      string             `json:"skip"`
	Plan      plannedRec         `json:"plan"`
}

// ruleHits lists what rule r takes of guide after now. had is the rule's
// plans so far, in every state; series: its library is one of series, so
// each recording needs a season and a number: the guide's when it names
// them, else the rule's season and the next free number.
func ruleHits(r recRule, guide []store.EPGProgramme, had []plannedRec, series bool, loc *time.Location, now time.Time) []ruleHit {
	out := []ruleHit{}
	had = slices.Clone(had)
	next := map[int]int{} // per season: the highest number so far
	for _, h := range had {
		next[h.Season] = max(next[h.Season], h.Episode)
	}
	for _, g := range guide {
		if !g.Start.After(now) || !g.Stop.After(g.Start) || g.Stop.Sub(g.Start) > maxKeep || !r.takes(g, loc) {
			continue
		}
		hit := ruleHit{Programme: g}
		for _, h := range had {
			if h.GuideStart != nil && h.GuideStart.Equal(g.Start) || h.Start.Before(g.Stop) && g.Start.Before(h.End) {
				hit.Skip = "planned"
				break
			}
			if h.State == planCancelled || h.State == planFailed {
				continue
			}
			// a series has an episode once: the guide's number again is the same episode again
			if series && g.Episode > 0 && h.Episode == g.Episode && h.Season == cmp.Or(g.Season, r.Season) ||
				r.OnlyNew && g.SubTitle != "" && strings.EqualFold(h.SubTitle, g.SubTitle) {
				hit.Skip = "recorded"
			}
		}
		if hit.Skip == "" && r.OnlyNew && g.Shown == store.EPGRepeat {
			hit.Skip = "repeat"
		}
		if hit.Skip == "" {
			start, stream, rule, lib := g.Start, r.StreamID, r.ID, r.LibraryID
			p := plannedRec{StreamID: &stream, Channel: r.Channel, RuleID: &rule, LibraryID: &lib, Title: r.Title, SubTitle: g.SubTitle,
				GuideTitle: strings.TrimSpace(g.Title), GuideStart: &start, Start: g.Start, End: g.Stop, Pre: r.Pre, Post: r.Post,
				ViewersFirst: r.ViewersFirst, State: planPlanned, CreatedBy: r.CreatedBy, Warnings: []planWarning{}}
			if series {
				p.Season, p.Episode = r.Season, 0
				if g.Episode > 0 {
					p.Episode = g.Episode
					if g.Season > 0 {
						p.Season = g.Season
					}
				} else {
					p.Episode = next[p.Season] + 1
				}
				next[p.Season] = max(next[p.Season], p.Episode)
			} else { // every film of a library is a title of its own: they are told apart, a repeat by its day and time
				when := g.Start.In(loc).Format("2006-01-02 15.04")
				p.Title = clipTitle(r.Title + " · " + cmp.Or(g.SubTitle, when))
				if slices.ContainsFunc(had, func(h plannedRec) bool { return strings.EqualFold(h.Title, p.Title) }) {
					p.Title = clipTitle(r.Title + " · " + g.SubTitle + " · " + when)
				}
			}
			hit.Plan = p
			had = append(had, p)
		}
		out = append(out, hit)
	}
	return out
}

func clipTitle(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

// planGuideRun is the guide's work, once a minute beside the engine's loop:
// the plans follow the guide, the rules plan what it lists for the next
// days, and what a rule no longer keeps is deleted. The guide is read once,
// for all channels together.
func (e *Engine) planGuideRun(ctx context.Context, now time.Time) {
	warn := func(what string, err error) {
		if err != nil && ctx.Err() == nil {
			e.log.Warn("planned recordings: "+what, "err", err)
		}
	}
	plans, err := e.d.followingPlans(ctx)
	if err != nil {
		warn("plans not loaded", err)
		return
	}
	e.plan.rules.Lock() // a rule that is saved meanwhile waits: its plans are made of what it is then
	defer e.plan.rules.Unlock()
	rules, err := e.d.rules(ctx)
	if err != nil {
		warn("rules not loaded", err)
		return
	}
	guides, err := e.planGuides(ctx, plans, rules, now)
	if err != nil {
		warn("the guide was not read", err)
		return
	}
	byStream := map[int64][]int{}
	for i, p := range plans {
		byStream[*p.StreamID] = append(byStream[*p.StreamID], i)
	}
	for stream, idx := range byStream {
		guide, ok := guides[stream]
		if !ok {
			continue
		}
		taken := map[int64]bool{}
		for _, i := range idx { // the first first: two episodes in a row keep their order
			if followGuide(&plans[i], guide, taken, now) {
				if err := e.d.savePlan(ctx, plans[i]); err != nil && !errors.Is(err, errPlanChanged) {
					warn("a plan did not follow the guide", err)
				}
			}
		}
	}
	warn("the rules were not applied", e.planRulesWith(ctx, rules, guides, now))
	warn("retention", e.planRetention(ctx, rules, now))
}

// planGuides reads the guide for the plans that follow it and for the rules.
func (e *Engine) planGuides(ctx context.Context, plans []plannedRec, rules []recRule, now time.Time) (map[int64][]store.EPGProgramme, error) {
	want := map[int64]map[string]bool{}
	add := func(stream int64, title string) {
		if want[stream] == nil {
			want[stream] = map[string]bool{}
		}
		want[stream][guideKey(title)] = true
	}
	for _, p := range plans {
		add(*p.StreamID, p.GuideTitle)
	}
	for _, r := range rules {
		add(r.StreamID, r.GuideTitle)
	}
	return e.d.guides(ctx, want, now.Add(-planReach-maxKeep), now.Add(planAhead+planReach+maxKeep))
}

// planRules adds the plans of every rule.
func (e *Engine) planRules(ctx context.Context, now time.Time) error {
	e.plan.rules.Lock()
	defer e.plan.rules.Unlock()
	return e.planRulesLocked(ctx, now)
}

func (e *Engine) planRulesLocked(ctx context.Context, now time.Time) error {
	rules, err := e.d.rules(ctx)
	if err != nil || len(rules) == 0 {
		return err
	}
	guides, err := e.planGuides(ctx, nil, rules, now)
	if err != nil {
		return err
	}
	return e.planRulesWith(ctx, rules, guides, now)
}

// planRulesWith adds the plans rules make of guides. One run at a time
// (e.plan.rules held): two at once would number the same episode twice (the
// database keeps a second plan for the same programme out anyway).
func (e *Engine) planRulesWith(ctx context.Context, rules []recRule, guides map[int64][]store.EPGProgramme, now time.Time) error {
	if len(rules) == 0 {
		return nil
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return err
	}
	loc, until := e.loc(), now.Add(planAhead)
	var first error
	for _, r := range rules {
		guide := slices.DeleteFunc(slices.Clone(guides[r.StreamID]), func(g store.EPGProgramme) bool { return !g.Start.Before(until) })
		if !slices.ContainsFunc(guide, func(g store.EPGProgramme) bool { return g.Start.After(now) && r.takes(g, loc) }) {
			continue // nothing of it in the guide: nothing to plan
		}
		had, err := e.d.plans(ctx, `WHERE p.rule_id = $1 ORDER BY p.starts_at`, r.ID)
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		series := slices.ContainsFunc(libs, func(l vodLibrary) bool { return l.ID == r.LibraryID && l.Kind == "series" })
		for _, h := range ruleHits(r, guide, had, series, loc, now) {
			if h.Skip != "" {
				continue
			}
			if _, err := e.d.addPlan(ctx, h.Plan); err != nil {
				first = errors.Join(first, err)
			}
		}
	}
	return first
}

// ruleExpired lists the recordings of a rule whose titles its "keep"
// removes now: all but the last keep_n, or those older than keep_n days.
// done is the rule's finished recordings that still have their title. Only
// what the rule finished after "keep" was last set is removed, and what the
// operator named when he set it (Expires): a changed setting never deletes
// by itself what was recorded under another.
func ruleExpired(r recRule, done []plannedRec, now time.Time) []plannedRec {
	if r.KeepN <= 0 {
		return nil
	}
	done = slices.Clone(done)
	slices.SortFunc(done, func(a, b plannedRec) int { return b.End.Compare(a.End) }) // the last first
	var out []plannedRec
	for i, p := range done {
		if !p.Expires && (p.FinishedAt == nil || !p.FinishedAt.After(r.KeepSince)) {
			continue
		}
		switch r.Keep {
		case "last":
			if i >= r.KeepN {
				out = append(out, p)
			}
		case "days":
			if p.FinishedAt != nil && now.Sub(*p.FinishedAt) > time.Duration(r.KeepN)*24*time.Hour {
				out = append(out, p)
			}
		}
	}
	return out
}

// ruleDone is the finished recordings of rule id that still have their title.
func (d db) ruleDone(ctx context.Context, id int64) ([]plannedRec, error) {
	return d.plans(ctx, `WHERE p.rule_id = $1 AND p.state = 'done' AND p.removed_at IS NULL`, id)
}

// planRetention deletes the titles a rule no longer keeps, and the finished
// plans that are history.
func (e *Engine) planRetention(ctx context.Context, rules []recRule, now time.Time) error {
	if _, err := e.o.Pool.Exec(ctx, `DELETE FROM planned_recordings WHERE state IN ('failed', 'cancelled') AND ends_at < $1
		OR state = 'done' AND rule_id IS NULL AND finished_at < $1`, now.Add(-planHistory)); err != nil {
		return err
	}
	var first error
	for _, r := range rules {
		if r.Keep == "all" {
			continue
		}
		done, err := e.d.ruleDone(ctx, r.ID)
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		for _, p := range ruleExpired(r, done, now) {
			if err := e.planRemoveTitle(ctx, r, p, now); err != nil {
				first = errors.Join(first, err)
			}
		}
	}
	return first
}

// planUntouched tells whether file f is still what plan p of rule r made:
// in the rule's library, under the name the plan gave it, its title not
// edited by hand. Anything else is the operator's own now and stays.
func (d db) planUntouched(ctx context.Context, r recRule, p plannedRec, f VODFile) (bool, error) {
	name, ok := keepName(p.Title, p.Year, p.Season, p.Episode, f.Kind == "series")
	if !ok || f.Name != name || f.LibraryID == nil || p.LibraryID == nil || *f.LibraryID != *p.LibraryID || *f.LibraryID != r.LibraryID {
		return false, nil
	}
	var touched bool
	err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT library_id <> $3 OR cardinality(own_fields) > 0 FROM vod_items WHERE id = $1), false)
		OR COALESCE((SELECT cardinality(own_fields) > 0 FROM vod_episodes WHERE id = $2), false)`, f.ItemID, f.EpisodeID, r.LibraryID).Scan(&touched)
	return !touched, err
}

// planRemoveTitle deletes the file plan p of rule r became, with its title,
// as the library's own delete does, and writes it into the audit log. A
// title the operator moved, renamed or edited is left alone for good.
func (e *Engine) planRemoveTitle(ctx context.Context, r recRule, p plannedRec, now time.Time) error {
	if p.FileID != nil {
		f, err := e.d.vodFile(ctx, *p.FileID)
		switch {
		case errors.Is(err, errNotFound):
		case err != nil:
			return err
		case f.State == vodReady:
			if same, err := e.d.planUntouched(ctx, r, p, f); err != nil {
				return err
			} else if !same {
				_, err := e.o.Pool.Exec(ctx, `UPDATE planned_recordings SET rule_id = NULL, expires = false, version = version + 1 WHERE id = $1`, p.ID)
				return err // no longer the rule's
			}
			if f.Home != nil {
				if s := e.vodServers(now)[*f.Home]; s.st != nil && s.st.LibraryGone {
					return nil // the file would stay on its disk: when the disk is back
				}
			}
			if err := e.d.dropVODTitle(ctx, f); err != nil {
				return err
			}
			f.State, f.Stage, f.ItemID, f.EpisodeID = vodDeleting, "", nil, nil
			if err := e.d.saveVOD(ctx, f); err != nil {
				return err
			}
			details, _ := json.Marshal(map[string]any{"rule": r.Title, "channel": p.Channel, "keep": r.Keep, "keep_n": r.KeepN, "file": f.Name})
			_ = store.New(e.o.Pool).InsertAudit(ctx, store.AuditEntry{Actor: "system", Role: "system", Action: "engine.recording_keep_delete", TargetType: "engine",
				TargetID: strconv.FormatInt(p.ID, 10), TargetName: f.Name, Status: 200, Details: details})
		}
	}
	p.RemovedAt = &now
	return e.d.savePlan(ctx, p)
}

// planChecker tells what may go wrong with plans before they begin. What
// it needs of the engine is read once (planCheck), so a list of thousands
// of plans is checked without asking the engine for each.
type planChecker struct {
	now   time.Time
	open  []plannedRec // by from()
	chans map[int64]planChannel
	libs  map[int]bool
	kbps  map[int64]int
	limit int
	srv   map[int64]uint32 // channel -> the server that records it
	srvs  map[uint32]planSrv
	conns map[int64]int // channel -> its provider's connections (0: no limit known)
	// the open plans once more, as the check walks them: when each records and on which channel
	froms, tos  []time.Time
	streams     []int64
	same, there map[int64]bool // scratch of warnings
}

type planSrv struct {
	code, name string // what keeps it from recording ("": nothing)
	free       int64  // room for the copy in the library
	recFree    int64  // and for the recording (-1: not told)
}

// planSpanMax: no plan records longer than this, with its margins.
const planSpanMax = maxKeep + (planMaxPre+planMaxPost)*time.Minute

// planCheck prepares the check of plans (with the open ones they may meet).
func (e *Engine) planCheck(ctx context.Context, plans []plannedRec, now time.Time) (*planChecker, error) {
	open, err := e.d.openPlans(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(open, func(a, b plannedRec) int { return a.from().Compare(b.from()) })
	ids := map[int64]bool{}
	for _, list := range [][]plannedRec{plans, open} {
		for _, p := range list {
			if p.StreamID != nil {
				ids[*p.StreamID] = true
			}
		}
	}
	c := &planChecker{now: now, open: open, libs: map[int]bool{}, kbps: map[int64]int{}, limit: e.planLimit(ctx),
		srv: map[int64]uint32{}, srvs: map[uint32]planSrv{}, conns: map[int64]int{}, same: map[int64]bool{}, there: map[int64]bool{}}
	c.index()
	if c.chans, err = e.d.planChannels(ctx, slices.Collect(maps.Keys(ids))); err != nil {
		return nil, err
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range libs {
		c.libs[l.ID] = true
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	wanted := map[string]int64{}
	for id := range ids {
		wanted[chanID(id)] = id
		srv := e.planServer(id)
		c.srv[id] = srv
		if _, ok := c.srvs[srv]; !ok {
			s := planSrv{recFree: -1}
			s.code, s.name = e.planServerWhy(srv, now)
			if l := e.live[srv]; l != nil && s.code == "" {
				s.free = l.rep.VOD.Free
				if l.rep.Record != nil && l.rep.Record.Disk != "" {
					s.recFree = int64(min(l.rep.Record.Free, 1<<62))
				}
			}
			c.srvs[srv] = s
		}
		if prov := c.chans[id].Provider; prov != 0 {
			limit := e.chanInfo[chanID(id)].MaxConn
			if pool := e.pools[prov]; pool != nil {
				limit = 0
				for _, a := range pool.accounts {
					limit += e.capOf(prov, pool, a)
				}
			}
			c.conns[id] = limit
		}
	}
	for id, l := range e.live { // the rate of the channels that run, where their source is read
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, cs := range l.rep.ChannelStates {
			if stream, ok := wanted[cs.ID]; ok {
				if in := int(cs.InBps / 1000); e.sources[cs.ID] == id || in > c.kbps[stream] {
					c.kbps[stream] = in
				}
			}
		}
	}
	return c, nil
}

// index notes when the open plans record.
func (c *planChecker) index() {
	c.froms, c.tos, c.streams = make([]time.Time, len(c.open)), make([]time.Time, len(c.open)), make([]int64, len(c.open))
	for i := range c.open {
		o := &c.open[i]
		c.froms[i], c.tos[i] = o.Start.Add(-time.Duration(o.Pre)*time.Minute), o.End.Add(time.Duration(o.Post)*time.Minute)
		if o.StreamID != nil {
			c.streams[i] = *o.StreamID
		}
	}
}

// others calls f for every open plan that records while p does (i: its
// place in c.open).
func (c *planChecker) others(p *plannedRec, f func(i int)) {
	from, to := p.from(), p.to()
	i, _ := slices.BinarySearchFunc(c.froms, from.Add(-planSpanMax), func(o, t time.Time) int { return o.Compare(t) })
	for ; i < len(c.open) && c.froms[i].Before(to); i++ {
		if c.streams[i] != 0 && from.Before(c.tos[i]) && c.open[i].ID != p.ID {
			f(i)
		}
	}
}

// server is the name of the server that would record plan p.
func (c *planChecker) server(p plannedRec) string {
	if p.StreamID == nil {
		return ""
	}
	return c.srvs[c.srv[*p.StreamID]].name
}

// warnings lists what may go wrong with plan p.
func (c *planChecker) warnings(p plannedRec) []planWarning {
	out := []planWarning{}
	if p.StreamID == nil {
		return append(out, planWarning{Code: planErrChannelGone})
	}
	ch, ok := c.chans[*p.StreamID]
	if !ok {
		return append(out, planWarning{Code: planErrChannelGone})
	}
	if why := ch.why(); why != "" {
		return append(out, planWarning{Code: why})
	}
	if p.LibraryID == nil || !c.libs[*p.LibraryID] {
		out = append(out, planWarning{Code: planErrLibraryGone})
	}
	srvID := c.srv[*p.StreamID]
	srv := c.srvs[srvID]
	if srv.code != "" {
		out = append(out, planWarning{Code: srv.code, Arg: srv.name})
	} else {
		kbps := c.kbps[*p.StreamID]
		if kbps <= 0 {
			kbps = planKbps
		}
		need := int64(kbps) * 125 * int64(p.to().Sub(p.from())/time.Second)
		free := srv.free // the copy in the library
		if ch.Days <= 0 && srv.recFree >= 0 {
			free = min(free, srv.recFree) // and the recording itself
		}
		if need > free {
			out = append(out, planWarning{Code: planErrDisk, Arg: gbText(need) + "/" + gbText(free)})
		}
	}
	same, there, overlap := c.same, c.there, -1 // the channels of its provider and on its server at that time
	clear(same)
	clear(there)
	same[*p.StreamID], there[*p.StreamID] = true, true
	c.others(&p, func(i int) {
		o := c.streams[i]
		if ch.Provider != 0 && c.chans[o].Provider == ch.Provider {
			same[o] = true
		}
		if srvID != 0 && c.srv[o] == srvID {
			there[o] = true
		}
		if o == *p.StreamID && overlap < 0 {
			overlap = i
		}
	})
	if limit := c.conns[*p.StreamID]; ch.Provider != 0 && limit > 0 && len(same) > limit {
		out = append(out, planWarning{Code: planErrProvider, Arg: strconv.Itoa(limit)})
	}
	if overlap >= 0 {
		out = append(out, planWarning{Code: planErrOverlap, Arg: c.open[overlap].Title})
	}
	if len(there) > c.limit {
		out = append(out, planWarning{Code: planErrLimit, Arg: fmt.Sprint(c.limit)})
	}
	return out
}
