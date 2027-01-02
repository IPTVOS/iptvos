package streamlink

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
// as a whole; one that records only ends later. False: nothing changed.
func followGuide(p *plannedRec, guide []store.EPGProgramme, taken map[int64]bool, now time.Time) bool {
	if p.GuideTitle == "" || p.GuideStart == nil {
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
			if !r.OnlyNew || h.State == planCancelled || h.State == planFailed {
				continue
			}
			if series && g.Episode > 0 && h.Episode == g.Episode && h.Season == cmp.Or(g.Season, r.Season) ||
				g.SubTitle != "" && strings.EqualFold(h.SubTitle, g.SubTitle) {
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
			} else if g.SubTitle != "" { // every film of a library is a title of its own: they are told apart
				p.Title = clipTitle(r.Title + " · " + g.SubTitle)
			} else {
				p.Title = clipTitle(r.Title + " · " + g.Start.In(loc).Format("2006-01-02"))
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

// planGuide lets the open plans follow the guide and the rules plan what
// the guide lists for the next days.
func (e *Engine) planGuide(ctx context.Context, open []plannedRec, now time.Time) error {
	byStream := map[int64][]int{}
	for i, p := range open {
		if p.StreamID != nil && p.GuideTitle != "" && p.State != planSaving {
			byStream[*p.StreamID] = append(byStream[*p.StreamID], i)
		}
	}
	var first error
	for stream, idx := range byStream {
		from, to := open[idx[0]].Start, open[idx[0]].End
		for _, i := range idx {
			if open[i].Start.Before(from) {
				from = open[i].Start
			}
			if open[i].End.After(to) {
				to = open[i].End
			}
		}
		guide, err := e.d.guideOf(ctx, stream, from.Add(-planReach), to.Add(planReach+maxKeep))
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		taken := map[int64]bool{}
		for _, i := range idx { // the first first: two episodes in a row keep their order
			if followGuide(&open[i], guide, taken, now) {
				if err := e.d.savePlan(ctx, open[i]); err != nil {
					first = errors.Join(first, err)
				}
			}
		}
	}
	return errors.Join(first, e.planRules(ctx, now))
}

// planRules adds the plans of every rule.
func (e *Engine) planRules(ctx context.Context, now time.Time) error {
	rules, err := e.d.rules(ctx)
	if err != nil || len(rules) == 0 {
		return err
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, r := range rules {
		hits, err := e.ruleHitsNow(ctx, r, libs, now)
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		for _, h := range hits {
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

// ruleHitsNow is what rule r takes of its channel's guide in the next days.
func (e *Engine) ruleHitsNow(ctx context.Context, r recRule, libs []vodLibrary, now time.Time) ([]ruleHit, error) {
	guide, err := e.d.guideOf(ctx, r.StreamID, now, now.Add(planAhead))
	if err != nil {
		return nil, err
	}
	var had []plannedRec
	if r.ID != 0 {
		if had, err = e.d.plans(ctx, `WHERE p.rule_id = $1 ORDER BY p.starts_at`, r.ID); err != nil {
			return nil, err
		}
	}
	series := slices.ContainsFunc(libs, func(l vodLibrary) bool { return l.ID == r.LibraryID && l.Kind == "series" })
	return ruleHits(r, guide, had, series, e.loc(), now), nil
}

// ruleExpired lists the recordings of a rule whose titles its retention
// removes now: all but the last keep_n, or those older than keep_n days.
// done is the rule's finished recordings that still have their title.
func ruleExpired(r recRule, done []plannedRec, now time.Time) []plannedRec {
	if r.KeepN <= 0 {
		return nil
	}
	slices.SortFunc(done, func(a, b plannedRec) int { return b.End.Compare(a.End) }) // the last first
	switch r.Keep {
	case "last":
		if len(done) > r.KeepN {
			return done[r.KeepN:]
		}
	case "days":
		var out []plannedRec
		for _, p := range done {
			if p.FinishedAt != nil && now.Sub(*p.FinishedAt) > time.Duration(r.KeepN)*24*time.Hour {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

// planRetention deletes the titles a rule no longer keeps, and the finished
// plans that are history.
func (e *Engine) planRetention(ctx context.Context, now time.Time) error {
	if _, err := e.o.Pool.Exec(ctx, `DELETE FROM planned_recordings WHERE state IN ('failed', 'cancelled') AND ends_at < $1
		OR state = 'done' AND rule_id IS NULL AND finished_at < $1`, now.Add(-planHistory)); err != nil {
		return err
	}
	rules, err := e.d.rules(ctx)
	if err != nil {
		return err
	}
	var first error
	for _, r := range rules {
		if r.Keep == "all" {
			continue
		}
		done, err := e.d.plans(ctx, `WHERE p.rule_id = $1 AND p.state = 'done' AND p.removed_at IS NULL`, r.ID)
		if err != nil {
			first = errors.Join(first, err)
			continue
		}
		for _, p := range ruleExpired(r, done, now) {
			if err := e.planRemoveTitle(ctx, p, now); err != nil {
				first = errors.Join(first, err)
			}
		}
	}
	return first
}

// planRemoveTitle deletes the file plan p became, with its title, as the
// library's own delete does.
func (e *Engine) planRemoveTitle(ctx context.Context, p plannedRec, now time.Time) error {
	if p.FileID != nil {
		f, err := e.d.vodFile(ctx, *p.FileID)
		switch {
		case errors.Is(err, errNotFound):
		case err != nil:
			return err
		case f.State == vodReady:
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
		}
	}
	p.RemovedAt = &now
	return e.d.savePlan(ctx, p)
}

// planChecker tells what may go wrong with plans before they begin.
type planChecker struct {
	e     *Engine
	now   time.Time
	open  []plannedRec
	chans map[int64]planChannel
	libs  map[int]bool
	kbps  map[int64]int
	limit int
}

// planCheck prepares the check of plans (with the open ones they may meet).
func (e *Engine) planCheck(ctx context.Context, plans []plannedRec, now time.Time) (*planChecker, error) {
	open, err := e.d.openPlans(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, list := range [][]plannedRec{plans, open} {
		for _, p := range list {
			if p.StreamID != nil {
				ids = append(ids, *p.StreamID)
			}
		}
	}
	c := &planChecker{e: e, now: now, open: open, libs: map[int]bool{}, kbps: map[int64]int{}, limit: e.planLimit(ctx)}
	if c.chans, err = e.d.planChannels(ctx, ids); err != nil {
		return nil, err
	}
	libs, err := e.d.vodLibraries(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range libs {
		c.libs[l.ID] = true
	}
	for id, l := range e.LiveChannels() {
		c.kbps[id] = l.InKbps
	}
	return c, nil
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
	var others []plannedRec // the open plans at the same time
	for _, o := range c.open {
		if o.ID != p.ID && o.StreamID != nil && o.overlaps(p) {
			others = append(others, o)
		}
	}
	e := c.e
	e.mu.Lock()
	defer e.mu.Unlock()
	srv := e.planServer(*p.StreamID)
	code, name := e.planServerWhy(srv, c.now)
	if code != "" {
		out = append(out, planWarning{Code: code, Arg: name})
	}
	if l := e.live[srv]; code == "" && l != nil {
		kbps := c.kbps[*p.StreamID]
		if kbps <= 0 {
			kbps = planKbps
		}
		need := int64(kbps) * 125 * int64(p.to().Sub(p.from())/time.Second)
		free := l.rep.VOD.Free // the copy in the library
		if ch.Days <= 0 && l.rep.Record != nil && l.rep.Record.Disk != "" {
			free = min(free, int64(min(l.rep.Record.Free, 1<<62))) // and the recording itself
		}
		if need > free {
			out = append(out, planWarning{Code: planErrDisk, Arg: gbText(need) + "/" + gbText(free)})
		}
	}
	if prov := ch.Provider; prov != 0 {
		limit := e.chanInfo[chanID(*p.StreamID)].MaxConn
		if pool := e.pools[prov]; pool != nil {
			limit = 0
			for _, a := range pool.accounts {
				limit += e.capOf(prov, pool, a)
			}
		}
		same := map[int64]bool{*p.StreamID: true}
		for _, o := range others {
			if c.chans[*o.StreamID].Provider == prov {
				same[*o.StreamID] = true
			}
		}
		if limit > 0 && len(same) > limit {
			out = append(out, planWarning{Code: planErrProvider, Arg: strconv.Itoa(limit)})
		}
	}
	there := map[int64]bool{*p.StreamID: true}
	for _, o := range others {
		if srv != 0 && e.planServer(*o.StreamID) == srv {
			there[*o.StreamID] = true
		}
		if *o.StreamID == *p.StreamID && !slices.ContainsFunc(out, func(w planWarning) bool { return w.Code == planErrOverlap }) {
			out = append(out, planWarning{Code: planErrOverlap, Arg: o.Title})
		}
	}
	if len(there) > c.limit {
		out = append(out, planWarning{Code: planErrLimit, Arg: fmt.Sprint(c.limit)})
	}
	return out
}
