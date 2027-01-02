package streamlink

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The admin API of planned recordings (the Recordings page). It is for the
// staff that may change the stream servers, like keeping a part of a
// recording (keep.go); resellers and customers have none.
//
//	GET    /api/admin/engine/recordings                 the plans, the rules, the libraries and the limit
//	GET    /api/admin/engine/recordings/channels?q=     the live channels of that name, to choose one
//	GET    /api/admin/engine/recordings/guide?stream_id= a channel's coming programmes and what is known about recording it
//	POST   /api/admin/engine/recordings/check           a plan → what may go wrong with it (nothing is saved)
//	POST   /api/admin/engine/recordings                 a plan
//	PUT    /api/admin/engine/recordings/{id}            one that has not begun: everything; one that records: its end
//	POST   /api/admin/engine/recordings/{id}/cancel     it does not begin, or stops
//	POST   /api/admin/engine/recordings/{id}/retry      a failed one again
//	DELETE /api/admin/engine/recordings/{id}            a finished one leaves the list (its title stays)
//	POST   /api/admin/engine/recordings/rules/preview   a rule → what it takes in the next days (nothing is saved)
//	POST   /api/admin/engine/recordings/rules           a rule: every episode of a programme
//	PUT    /api/admin/engine/recordings/rules/{id}
//	DELETE /api/admin/engine/recordings/rules/{id}      with its plans that have not begun
//	PUT    /api/admin/engine/recordings/settings        {max_per_server}
func (a api) registerPlanned(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/recordings", protect(a.planList))
	mux.HandleFunc("GET /api/admin/engine/recordings/channels", protect(a.planChannels))
	mux.HandleFunc("GET /api/admin/engine/recordings/guide", protect(a.planGuide))
	mux.HandleFunc("POST /api/admin/engine/recordings/check", protect(a.planSave))
	mux.HandleFunc("POST /api/admin/engine/recordings", protect(a.planSave))
	mux.HandleFunc("PUT /api/admin/engine/recordings/{id}", protect(a.planSave))
	mux.HandleFunc("POST /api/admin/engine/recordings/{id}/cancel", protect(a.planCancel))
	mux.HandleFunc("POST /api/admin/engine/recordings/{id}/retry", protect(a.planRetry))
	mux.HandleFunc("DELETE /api/admin/engine/recordings/{id}", protect(a.planDelete))
	mux.HandleFunc("POST /api/admin/engine/recordings/rules/preview", protect(a.ruleSave))
	mux.HandleFunc("POST /api/admin/engine/recordings/rules", protect(a.ruleSave))
	mux.HandleFunc("PUT /api/admin/engine/recordings/rules/{id}", protect(a.ruleSave))
	mux.HandleFunc("DELETE /api/admin/engine/recordings/rules/{id}", protect(a.ruleDelete))
	mux.HandleFunc("PUT /api/admin/engine/recordings/settings", protect(a.planSettings))
}

// planHistoryRows: how many finished plans the list shows.
const planHistoryRows = 200

func planError(status int, key string, args ...string) error { return &vodError{status, key, args} }

func actor(ctx context.Context) string {
	if p := adminauth.PrincipalFrom(ctx); p != nil && p.Admin != nil {
		return p.Admin.Username
	}
	return ""
}

// replan lets the channel list follow the plans at once.
func (e *Engine) planChanged() {
	e.mu.Lock()
	e.dirty = true
	e.mu.Unlock()
}

func (a api) planList(w http.ResponseWriter, r *http.Request) {
	ctx, now := r.Context(), time.Now()
	open, err := a.e.d.openPlans(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	over, err := a.e.d.plans(ctx, `WHERE p.state IN ('done', 'failed', 'cancelled') ORDER BY COALESCE(p.finished_at, p.ends_at) DESC, p.id DESC LIMIT $1`, planHistoryRows)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	check, err := a.e.planCheck(ctx, open, now)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	for i := range open {
		if open[i].State == planPlanned {
			open[i].Warnings = check.warnings(open[i])
		}
	}
	rules, err := a.e.d.rules(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	libs, err := a.e.d.vodLibraries(ctx)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plans": append(open, over...), "rules": rules, "libraries": libs,
		"max_per_server": check.limit, "days_ahead": int(planAhead / (24 * time.Hour)), "history_days": int(planHistory / (24 * time.Hour))})
}

// planChannels finds live channels by name, for who may plan recordings
// without the right for the channels' own list.
func (a api) planChannels(w http.ResponseWriter, r *http.Request) {
	type channel struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		HasGuide bool   `json:"has_guide"`
	}
	rows, err := a.e.o.Pool.Query(r.Context(), `SELECT id, name, COALESCE(epg_channel_id, '') <> '' FROM streams
		WHERE stream_type = 'live' AND ($1 = '' OR position(lower($1) in lower(name)) > 0)
		ORDER BY position(lower($1) in lower(name)), name, id LIMIT 30`, strings.TrimSpace(r.URL.Query().Get("q")))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer rows.Close()
	out := []channel{}
	for rows.Next() {
		var c channel
		if err := rows.Scan(&c.ID, &c.Name, &c.HasGuide); err != nil {
			a.fail(w, r, err)
			return
		}
		out = append(out, c)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// planGuide answers a channel's coming programmes, what its guide tells
// about them, and whether the channel can be recorded.
func (a api) planGuide(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("stream_id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(w, r, errBadVOD)
		return
	}
	ctx, now := r.Context(), time.Now()
	chans, err := a.e.d.planChannels(ctx, []int64{id})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ch, ok := chans[id]
	if !ok {
		a.fail(w, r, errNotFound)
		return
	}
	guide, err := a.e.d.guideOf(ctx, id, now, now.Add(planAhead))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out := map[string]any{"channel": ch.Name, "why": ch.why(), "catchup_days": ch.Days, "has_guide": guide != nil,
		"repeats":  slices.ContainsFunc(guide, func(p store.EPGProgramme) bool { return p.Shown != 0 }),
		"episodes": slices.ContainsFunc(guide, func(p store.EPGProgramme) bool { return p.Episode > 0 })}
	if guide == nil {
		guide = []store.EPGProgramme{}
	}
	for i := range guide {
		guide[i].Description = "" // not shown; a week of them is long
	}
	out["programmes"] = guide
	httpx.JSON(w, http.StatusOK, out)
}

// planInput is a plan as the editor sends it.
type planInput struct {
	StreamID     int64     `json:"stream_id"`
	LibraryID    int       `json:"library_id"`
	Title        string    `json:"title"`
	Year         int       `json:"year"`
	Season       int       `json:"season"`
	Episode      int       `json:"episode"`
	SubTitle     string    `json:"sub_title"`
	GuideTitle   string    `json:"guide_title"` // "": the times were entered by hand
	Start        time.Time `json:"starts_at"`
	End          time.Time `json:"ends_at"`
	Pre          int       `json:"pre_min"`
	Post         int       `json:"post_min"`
	ViewersFirst bool      `json:"viewers_first"`
}

const (
	planMaxPre  = 60
	planMaxPost = 180
)

// apply puts the input into p, checked; series: its library is one of series.
func (in planInput) apply(p *plannedRec, lib vodLibrary, now time.Time) error {
	if _, ok := keepName(in.Title, in.Year, in.Season, in.Episode, lib.Kind == "series"); !ok {
		return errBadVOD
	}
	if in.Pre < 0 || in.Pre > planMaxPre || in.Post < 0 || in.Post > planMaxPost || !in.End.After(in.Start) || len(in.SubTitle) > 500 || len(in.GuideTitle) > 500 {
		return errBadVOD
	}
	span := in.End.Sub(in.Start) + time.Duration(in.Pre+in.Post)*time.Minute
	if span > maxKeep {
		return planError(http.StatusBadRequest, "error.engine_plan_long", "hours", strconv.Itoa(int(maxKeep/time.Hour)))
	}
	if !in.End.After(now) {
		return planError(http.StatusConflict, "error.engine_plan_over")
	}
	p.LibraryID, p.Title, p.Year, p.SubTitle = &lib.ID, strings.Join(strings.Fields(in.Title), " "), in.Year, strings.TrimSpace(in.SubTitle)
	p.Season, p.Episode = 0, 0
	if lib.Kind == "series" {
		p.Season, p.Episode = in.Season, in.Episode
	}
	guide := strings.TrimSpace(in.GuideTitle)
	if guide != p.GuideTitle || !in.Start.Equal(p.Start) { // a time entered by hand is where the guide is looked for again
		p.GuideTitle, p.GuideStart = guide, nil
		if guide != "" {
			at := in.Start
			p.GuideStart = &at
		}
	}
	p.Start, p.End, p.Pre, p.Post, p.ViewersFirst = in.Start, in.End, in.Pre, in.Post, in.ViewersFirst
	return nil
}

// planSave checks a plan (…/check), adds it or changes it.
func (a api) planSave(w http.ResponseWriter, r *http.Request) {
	var in planInput
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	ctx, now := r.Context(), time.Now()
	p := plannedRec{State: planPlanned, CreatedBy: actor(ctx), StreamID: &in.StreamID}
	if r.Method == http.MethodPut {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			a.fail(w, r, errNotFound)
			return
		}
		if p, err = a.e.d.plan(ctx, id); err != nil {
			a.fail(w, r, err)
			return
		}
		switch p.State {
		case planPlanned:
		case planRecording: // only its end
			if !in.End.After(p.Start) || in.Post < 0 || in.Post > planMaxPost || in.End.Sub(p.Start)+time.Duration(p.Pre+in.Post)*time.Minute > maxKeep {
				a.fail(w, r, errBadVOD)
				return
			}
			if !in.End.Equal(p.End) {
				p.GuideTitle, p.GuideStart = "", nil // an end set by hand stays
			}
			p.End, p.Post = in.End, in.Post
			if err := a.e.d.savePlan(ctx, p); err != nil {
				a.fail(w, r, err)
				return
			}
			a.e.planChanged()
			httpx.JSON(w, http.StatusOK, p)
			return
		default:
			a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_state"))
			return
		}
		if p.StreamID == nil || *p.StreamID != in.StreamID {
			a.fail(w, r, errBadVOD)
			return
		}
	}
	chans, err := a.e.d.planChannels(ctx, []int64{in.StreamID})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ch, ok := chans[in.StreamID]
	if !ok || ch.why() == planErrNotAllowed {
		a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_channel"))
		return
	}
	lib, err := a.e.keepLibrary(ctx, in.LibraryID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := in.apply(&p, lib, now); err != nil {
		a.vodFail(w, r, err)
		return
	}
	p.Channel = ch.Name
	check, err := a.e.planCheck(ctx, []plannedRec{p}, now)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p.Warnings = check.warnings(p)
	switch {
	case strings.HasSuffix(r.URL.Path, "/check"):
		httpx.JSON(w, http.StatusOK, p)
		return
	case p.ID == 0:
		if p.ID, err = a.e.d.addPlan(ctx, p); err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusCreated, p)
	default:
		if err := a.e.d.savePlan(ctx, p); err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, p)
	}
}

func (a api) planOf(w http.ResponseWriter, r *http.Request) (plannedRec, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.fail(w, r, errNotFound)
		return plannedRec{}, false
	}
	p, err := a.e.d.plan(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return p, false
	}
	return p, true
}

// planCancel: a plan does not begin, or its recording stops and nothing of
// it is kept.
func (a api) planCancel(w http.ResponseWriter, r *http.Request) {
	p, ok := a.planOf(w, r)
	if !ok {
		return
	}
	if p.State != planPlanned && p.State != planRecording {
		a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_state"))
		return
	}
	now := time.Now()
	p.State, p.FinishedAt, p.Error, p.ErrorArg = planCancelled, &now, "", ""
	if err := a.e.d.savePlan(r.Context(), p); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.planChanged()
	httpx.JSON(w, http.StatusOK, p)
}

// planRetry: a failed plan is tried again. While its time runs it records
// what is left of it; afterwards what a server still holds of the time (a
// channel with catch-up) becomes the title.
func (a api) planRetry(w http.ResponseWriter, r *http.Request) {
	p, ok := a.planOf(w, r)
	if !ok {
		return
	}
	if p.State != planFailed {
		a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_state"))
		return
	}
	p.Error, p.ErrorArg, p.FinishedAt, p.FileID, p.Missing = "", "", nil, nil, 0
	if p.State = planRecording; time.Now().Before(p.to()) {
		p.State, p.BeganAt = planPlanned, nil
	}
	if err := a.e.d.savePlan(r.Context(), p); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.planChanged()
	httpx.JSON(w, http.StatusOK, p)
}

func (a api) planDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := a.planOf(w, r)
	if !ok {
		return
	}
	if p.open() {
		a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_state"))
		return
	}
	if err := a.e.d.deletePlan(r.Context(), p.ID); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// check checks a rule as the editor sends it; series: its library's kind.
func (r *recRule) check(lib vodLibrary) bool {
	r.GuideTitle, r.Title = strings.TrimSpace(r.GuideTitle), strings.Join(strings.Fields(r.Title), " ")
	if _, ok := keepName(r.Title, 0, r.Season, 1, lib.Kind == "series"); !ok || r.GuideTitle == "" || len(r.GuideTitle) > 500 {
		return false
	}
	if lib.Kind != "series" {
		r.Season = 0
	}
	slices.Sort(r.Weekdays)
	r.Weekdays = slices.Compact(r.Weekdays)
	for _, d := range r.Weekdays {
		if d < 0 || d > 6 {
			return false
		}
	}
	if (r.FromMinute == nil) != (r.ToMinute == nil) {
		return false
	}
	for _, m := range []*int{r.FromMinute, r.ToMinute} {
		if m != nil && (*m < 0 || *m > 1439) {
			return false
		}
	}
	switch r.Keep {
	case "all":
		r.KeepN = 0
	case "days", "last":
		if r.KeepN < 1 || r.KeepN > 3650 {
			return false
		}
	default:
		return false
	}
	return r.Pre >= 0 && r.Pre <= planMaxPre && r.Post >= 0 && r.Post <= planMaxPost
}

// ruleSave previews a rule (…/preview), adds it or changes it. A changed
// rule plans anew: its plans that have not begun go and come as it takes
// them now; one that was cancelled stays cancelled.
func (a api) ruleSave(w http.ResponseWriter, r *http.Request) {
	var in recRule
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	ctx, now := r.Context(), time.Now()
	preview := strings.HasSuffix(r.URL.Path, "/preview")
	in.CreatedBy = actor(ctx)
	if r.Method == http.MethodPut || preview && in.ID != 0 {
		if r.Method == http.MethodPut {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil {
				a.fail(w, r, errNotFound)
				return
			}
			in.ID = id
		}
		old, err := a.e.d.rule(ctx, in.ID)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		in.StreamID, in.CreatedBy = old.StreamID, old.CreatedBy // a rule stays with its channel
	} else {
		in.ID = 0
	}
	chans, err := a.e.d.planChannels(ctx, []int64{in.StreamID})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ch, ok := chans[in.StreamID]
	if !ok || ch.why() == planErrNotAllowed {
		a.vodFail(w, r, planError(http.StatusConflict, "error.engine_plan_channel"))
		return
	}
	in.Channel = ch.Name
	lib, err := a.e.keepLibrary(ctx, in.LibraryID)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if !in.check(lib) {
		a.fail(w, r, errBadVOD)
		return
	}
	if preview {
		hits, err := a.e.rulePreview(ctx, in, lib, now)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"hits": hits})
		return
	}
	status := http.StatusOK
	if in.ID == 0 {
		status = http.StatusCreated
	} else if _, err := a.e.o.Pool.Exec(ctx, `DELETE FROM planned_recordings WHERE rule_id = $1 AND state = 'planned' AND starts_at - make_interval(mins => pre_min + 1) > $2`, in.ID, now); err != nil {
		a.fail(w, r, err)
		return
	}
	if in.ID, err = a.e.d.saveRule(ctx, in); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.planRules(ctx, now); err != nil { // its plans are in the list at once
		a.e.log.Warn("planned recordings: the rules were not applied", "err", err)
	}
	httpx.JSON(w, status, in)
}

// rulePreview is what rule r would take in the next days, each with what
// may go wrong with it. A rule that exists is shown as if its plans that
// have not begun were made anew.
func (e *Engine) rulePreview(ctx context.Context, r recRule, lib vodLibrary, now time.Time) ([]ruleHit, error) {
	guide, err := e.d.guideOf(ctx, r.StreamID, now, now.Add(planAhead))
	if err != nil {
		return nil, err
	}
	var had []plannedRec
	if r.ID != 0 {
		all, err := e.d.plans(ctx, `WHERE p.rule_id = $1 ORDER BY p.starts_at`, r.ID)
		if err != nil {
			return nil, err
		}
		for _, p := range all {
			if p.State != planPlanned {
				had = append(had, p)
			}
		}
	}
	hits := ruleHits(r, guide, had, lib.Kind == "series", e.loc(), now)
	var plans []plannedRec
	for _, h := range hits {
		if h.Skip == "" {
			plans = append(plans, h.Plan)
		}
	}
	check, err := e.planCheck(ctx, plans, now)
	if err != nil {
		return nil, err
	}
	if r.ID != 0 { // not against its own plans, which it replaces
		check.open = slices.DeleteFunc(check.open, func(p plannedRec) bool { return p.RuleID != nil && *p.RuleID == r.ID && p.State == planPlanned })
	}
	for i := range hits {
		if hits[i].Skip == "" {
			hits[i].Plan.Warnings = check.warnings(hits[i].Plan)
		}
	}
	return hits, nil
}

func (a api) ruleDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		a.fail(w, r, errNotFound)
		return
	}
	if err := a.e.d.deleteRule(r.Context(), id); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a api) planSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Max int `json:"max_per_server"`
	}
	if err := decode(r, &in); err != nil || in.Max < 1 || in.Max > 500 {
		a.fail(w, r, errBadVOD)
		return
	}
	if err := a.e.d.setSetting(r.Context(), settingPlanLimit, strconv.Itoa(in.Max)); err != nil {
		a.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"max_per_server": in.Max})
}
