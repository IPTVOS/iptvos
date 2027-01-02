package streamlink

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Planned recordings: a programme that has not begun yet is recorded when it
// is on and becomes a title of a library, like a kept part of a catch-up
// recording (keep.go).
//
// A plan is a row of planned_recordings. While its time runs (from pre_min
// before the programme to post_min after it) the channel is a recorded one
// for the engine: its timeshift server gets it with Channel.Record, so the
// server starts it without a viewer and records it. A channel with catch-up
// is recorded anyway and nothing changes for it. One without gets
// Channel.RecordMinutes, so what is recorded for the plan is deleted again
// by the server (planSpare after the plan), and no viewer is offered
// catch-up from it: that follows the channel's own catch-up days. When the
// time is over the server copies the part to its library (VODRecord.Partial:
// what there is of it), the channel list goes without the recording again
// and the channel is what it was before.
//
// Towards viewers a planned recording gives way: a viewer's channel may take
// its provider connection (viewers_first, the default; Channel.RecordYields;
// zap.go asks as for a channel nobody watches), and the time the recording
// paused is missing in the title. A plan without viewers_first keeps its
// connection like any recorded channel.
//
// Every state is in the database, so a panel that restarts goes on where it
// was; what a server did not record (it restarted, the source failed, it
// gave its connection away) is missing in the title and counted. A plan
// whose server does not report when its time ends waits for it (planWait):
// the server has the recording, only Main cannot ask for it yet.
//
// The engine's loop looks only at the plans that are due (planTick); the
// guide's work (plans follow the guide, rules plan, "keep" deletes) runs
// beside it, once a minute (planGuideRun, planned_guide.go).

const (
	planProtocol = 28 // Channel.RecordMinutes, VODRecord.Partial
	// planLead: the channel is started this long before the plan's time, so
	// its source plays when the time begins.
	planLead = time.Minute
	// planSpare: how long a server keeps what it recorded for a plan on a
	// channel without catch-up after the plan's end: the time the copy to
	// the library may wait for.
	planSpare = 2 * time.Hour
	// planWait: how long a plan whose time is over waits for a server that
	// does not report (the panel restarted, the link is down) before it
	// fails: as long as the server surely still has the recording.
	planWait = planSpare - 10*time.Minute
	// planNotifyGap: failures within this time are told in one notification.
	planNotifyGap = 10 * time.Minute
	// planAhead: how far a rule looks into the guide.
	planAhead = 7 * 24 * time.Hour
	// planFollow: how often the guide is read for the plans and the rules.
	planFollow = time.Minute
	// planReach: how far the guide may move a programme and its plan follows.
	planReach = 6 * time.Hour
	// planSettle: a recording's problems are noted when it runs this long
	// (the channel list and the server's first report need a moment).
	planSettle = 20 * time.Second
	// planHistory: finished plans without a rule leave the list after this.
	planHistory = 30 * 24 * time.Hour
	// planKbps: the bitrate a channel is estimated with while it does not run.
	planKbps = 8000

	settingPlanLimit = "engine_planned_max" // planned recordings at once per server
	planLimitDefault = 10
)

// Plan states (planned_recordings.state).
const (
	planPlanned   = "planned"
	planRecording = "recording"
	planSaving    = "saving"
	planDone      = "done"
	planFailed    = "failed"
	planCancelled = "cancelled"
)

// Why a plan failed, or what is wrong with it (planned_recordings.error and
// planWarning.Code; the UI has a text for each).
const (
	planErrChannelGone = "channel_gone" // the channel was deleted
	planErrChannelOff  = "channel_off"  // disabled or stopped
	planErrNotAllowed  = "not_allowed"  // Allow Recording off, a direct source or stream, a custom channel
	planErrLibraryGone = "library_gone" // the library was deleted
	planErrNoServer    = "no_server"    // no stream server records the channel
	planErrServerAway  = "server_away"  // arg: the server
	planErrUpdate      = "update"       // arg: the server, whose agent is too old
	planErrLibrary     = "library"      // arg: the server, which has no library
	planErrDisk        = "disk"         // arg: "<GB needed>/<GB free>"
	planErrDiskFull    = "disk_full"    // arg: the server
	planErrProvider    = "provider"     // arg: the provider's connections
	planErrSource      = "source"       // the channel's source does not play
	planErrLimit       = "limit"        // arg: the limit per server
	planErrOverlap     = "overlap"      // arg: the other plan's title (no failure: they share the recording)
	planErrMissed      = "missed"       // its time passed while the panel did not run
	planErrNothing     = "nothing"      // nothing of its time was recorded
	planErrImport      = "import"       // arg: the import's error
	planErrFileGone    = "file_gone"    // the file was deleted before it was ready
	planErrWaiting     = "waiting"      // arg: the server; its time is over and Main waits for the server's report (no failure)
)

// plannedRec is one planned recording.
type plannedRec struct {
	ID           int64      `json:"id"`
	StreamID     *int64     `json:"stream_id"`
	Channel      string     `json:"channel"`
	RuleID       *int64     `json:"rule_id"`
	LibraryID    *int       `json:"library_id"`
	Title        string     `json:"title"`
	Year         int        `json:"year"`
	Season       int        `json:"season"`
	Episode      int        `json:"episode"`
	SubTitle     string     `json:"sub_title"`
	GuideTitle   string     `json:"guide_title"`
	GuideStart   *time.Time `json:"guide_start"`
	Start        time.Time  `json:"starts_at"`
	End          time.Time  `json:"ends_at"`
	Pre          int        `json:"pre_min"`
	Post         int        `json:"post_min"`
	ViewersFirst bool       `json:"viewers_first"`
	State        string     `json:"state"`
	Error        string     `json:"error"`
	ErrorArg     string     `json:"error_arg"`
	Server       *uint32    `json:"server_id"`
	ServerName   string     `json:"server_name"`
	Missing      int        `json:"missing_sec"`
	FileID       *int64     `json:"file_id"`
	BeganAt      *time.Time `json:"began_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	RemovedAt    *time.Time `json:"removed_at"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	Fixed        bool       `json:"fixed"`   // its times were set by hand: it does not follow the guide
	Edited       bool       `json:"edited"`  // changed by hand: a change of its rule leaves it alone
	Expires      bool       `json:"expires"` // its rule's "keep" may delete it though it is older than the setting
	Version      int        `json:"version"`
	// Warnings: what may go wrong with a plan that has not begun (the list
	// and the check before it is saved); ItemID: the title it became.
	Warnings []planWarning `json:"warnings"`
	ItemID   *int64        `json:"item_id"`
}

// from and to are the time the plan records: the programme with its margins.
func (p plannedRec) from() time.Time { return p.Start.Add(-time.Duration(p.Pre) * time.Minute) }
func (p plannedRec) to() time.Time   { return p.End.Add(time.Duration(p.Post) * time.Minute) }

// follows tells whether the plan moves with its programme in the guide.
func (p plannedRec) follows() bool { return !p.Fixed && p.GuideTitle != "" && p.GuideStart != nil }

// overlaps tells whether two plans record at the same time.
func (p plannedRec) overlaps(o plannedRec) bool {
	return p.from().Before(o.to()) && o.from().Before(p.to())
}

func (p plannedRec) open() bool {
	return p.State == planPlanned || p.State == planRecording || p.State == planSaving
}

// planWarning is one thing that may go wrong with a plan, or went wrong.
type planWarning struct {
	Code string `json:"code"`
	Arg  string `json:"arg"`
}

// recRule records every episode of a programme on a channel.
type recRule struct {
	ID           int64     `json:"id"`
	StreamID     int64     `json:"stream_id"`
	Channel      string    `json:"channel"`
	GuideTitle   string    `json:"guide_title"`
	Weekdays     []int16   `json:"weekdays"`    // 0 Sunday … 6; none: every day
	FromMinute   *int      `json:"from_minute"` // the programme starts between these minutes of the panel's day
	ToMinute     *int      `json:"to_minute"`
	OnlyNew      bool      `json:"only_new"`
	LibraryID    int       `json:"library_id"`
	Title        string    `json:"title"`
	Season       int       `json:"season"`
	Pre          int       `json:"pre_min"`
	Post         int       `json:"post_min"`
	ViewersFirst bool      `json:"viewers_first"`
	Keep         string    `json:"keep"` // all | days | last
	KeepN        int       `json:"keep_n"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	KeepSince    time.Time `json:"keep_since"` // when keep was last changed: what it finished before stays
	Version      int       `json:"version"`
	// Older, OlderN: the editor's answer when a changed "keep" would delete
	// recordings made before the change ("delete" with their number, or "keep").
	Older  string `json:"older,omitempty"`
	OlderN int    `json:"older_n,omitempty"`
}

// takes tells whether the rule is for programme p: its title, its day and
// the time it starts at, both by the panel's clock. So a rule for "20:00 to
// 21:00" holds on the day the clocks change as on every other. A window
// over midnight belongs to the evening it begins: "Monday, 23:00 to 01:00"
// takes what starts at 00:30 in the night from Monday to Tuesday.
func (r recRule) takes(p store.EPGProgramme, loc *time.Location) bool {
	if !strings.EqualFold(strings.TrimSpace(p.Title), strings.TrimSpace(r.GuideTitle)) {
		return false
	}
	at := p.Start.In(loc)
	m, day := at.Hour()*60+at.Minute(), at.Weekday()
	if r.FromMinute != nil && r.ToMinute != nil {
		from, to := *r.FromMinute, *r.ToMinute
		switch {
		case from <= to:
			if m < from || m > to {
				return false
			}
		case m >= from:
		case m <= to: // after midnight: the evening before
			day = (day + 6) % 7
		default:
			return false
		}
	}
	return len(r.Weekdays) == 0 || slices.Contains(r.Weekdays, int16(day))
}

// plannedNow is what the plans of a channel ask of the engine now
// (liveChannel.Plan); the zero value: nothing.
type plannedNow struct {
	On      bool // a plan records it now
	Minutes int  // how long the server keeps what it records (Channel.RecordMinutes)
	Yields  bool // every plan that records lets a viewer's channel go first
	from    time.Time
	to      time.Time
}

func (p plannedNow) on() bool { return p.On && p.Minutes > 0 }

// plannedOf is what the plans ask per channel: plans are those that record
// and those whose part is not a file yet. The server keeps the recording
// long enough for the first of them to be copied after the last has ended,
// so a short plan never cuts what a longer one before it still needs.
func plannedOf(plans []plannedRec) map[int64]plannedNow {
	out := map[int64]plannedNow{}
	for _, p := range plans {
		if p.StreamID == nil || p.State != planRecording && p.State != planSaving {
			continue
		}
		n, ok := out[*p.StreamID]
		if !ok || p.from().Before(n.from) {
			n.from = p.from()
		}
		if p.to().After(n.to) {
			n.to = p.to()
		}
		if p.State == planRecording && p.Error != planErrWaiting {
			n.Yields = (!n.On || n.Yields) && p.ViewersFirst
			n.On = true
		}
		n.Minutes = int((n.to.Sub(n.from)+planLead+planSpare)/time.Minute) + 1
		out[*p.StreamID] = n
	}
	return out
}

// withPlan is lc recorded for a plan on a channel without catch-up, for its
// timeshift server.
func withPlan(lc uplink.Channel, p plannedNow) uplink.Channel {
	if !p.on() || lc.Record {
		return lc
	}
	lc.Record, lc.TimeshiftDays, lc.RecordMinutes, lc.RecordYields = true, 1, p.Minutes, p.Yields
	return lc
}

// yieldsPlan: the channel runs only for plans that let viewers go first, so
// its provider connection may be asked back (zap.go).
func (c liveChannel) yieldsPlan() bool { return c.Rec.Days <= 0 && c.Plan.on() && c.Plan.Yields }

// planState is what the engine remembers between two ticks.
type planState struct {
	followed time.Time    // the guide's work last ran (e.mu)
	failed   []plannedRec // failures not told yet (e.mu)
	notified time.Time    // the last notification of a failure (e.mu)
	busy     atomic.Bool  // the guide's work runs
	rules    sync.Mutex   // one run of the rules at a time
	inline   bool         // tests: the guide's work runs inside the tick
}

func (e *Engine) loc() *time.Location {
	if e.o.Location != nil {
		if l := e.o.Location(); l != nil {
			return l
		}
	}
	return time.UTC
}

// planTick moves the plans that are due on: they begin, end and become
// files (the main loop, every tick). The guide's work is started beside it.
func (e *Engine) planTick(ctx context.Context, now time.Time) {
	e.mu.Lock()
	follow := now.Sub(e.plan.followed) >= planFollow || now.Before(e.plan.followed)
	if follow {
		e.plan.followed = now
	}
	e.mu.Unlock()
	if follow {
		if e.plan.inline {
			e.planGuideRun(ctx, now)
		} else if e.plan.busy.CompareAndSwap(false, true) {
			go func() {
				defer e.plan.busy.Store(false)
				e.planGuideRun(ctx, now)
			}()
		}
	}
	due, err := e.d.duePlans(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("planned recordings not loaded", "err", err)
		}
		return
	}
	var failed []plannedRec
	changed := false
	for i := range due {
		p := &due[i]
		before := *p
		switch p.State {
		case planPlanned:
			if now.Before(p.from().Add(-planLead)) {
				continue
			}
			if !now.Before(p.to()) { // its time passed (the panel did not run, it could not begin): what a server has of it
				e.planFinish(ctx, p, now)
			} else if why, arg, fatal := e.planBlocked(ctx, *p, due); fatal {
				e.planFail(p, why, arg, now)
			} else if why != "" { // tried again with every tick until its end: it records what is left
				p.Error, p.ErrorArg = why, arg
			} else {
				p.State, p.BeganAt, p.Error, p.ErrorArg = planRecording, &now, "", ""
			}
		case planRecording:
			if now.Before(p.to()) {
				if p.Error == planErrWaiting { // its end was moved
					p.Error, p.ErrorArg = "", ""
				}
				e.planWatch(p, now)
			} else {
				e.planFinish(ctx, p, now)
			}
		case planSaving:
			e.planSaved(ctx, p, now)
		}
		if before.saved() == p.saved() {
			continue
		}
		if err := e.d.savePlan(ctx, *p); err != nil {
			if !errors.Is(err, errPlanChanged) { // somebody edited it just now: the next tick has it
				e.log.Warn("planned recording not saved", "id", p.ID, "err", err)
			}
			*p = before
			continue
		}
		p.Version++
		if before.State != p.State || (before.Error == planErrWaiting) != (p.Error == planErrWaiting) {
			changed = true
			e.log.Info("planned recording", "id", p.ID, "channel", p.Channel, "title", p.Title, "state", p.State, "error", p.Error)
			if p.State == planFailed {
				failed = append(failed, *p)
			}
		}
	}
	e.planNotify(failed, now)
	if changed { // the channel list follows at once
		e.mu.Lock()
		e.dirty = true
		e.mu.Unlock()
	}
}

// planNotify tells the operator about failed recordings: one notification
// for one, one for many, and no more than one every planNotifyGap.
func (e *Engine) planNotify(failed []plannedRec, now time.Time) {
	e.mu.Lock()
	e.plan.failed = append(e.plan.failed, failed...)
	var send []plannedRec
	if since := now.Sub(e.plan.notified); len(e.plan.failed) > 0 && (e.plan.notified.IsZero() || since >= planNotifyGap || since < 0) {
		send, e.plan.failed, e.plan.notified = e.plan.failed, nil, now
	}
	e.mu.Unlock()
	switch len(send) {
	case 0:
	case 1:
		alert.Send(e.o.Notify, alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Key: "notify.planned_failed",
			Args: map[string]string{"title": send[0].Title, "channel": send[0].Channel}, Link: "/recordings",
			Dedupe: "planned/" + strconv.FormatInt(send[0].ID, 10), ResolveAfter: time.Hour})
	default:
		alert.Send(e.o.Notify, alert.Event{Type: alert.TypeHealth, Level: alert.LevelWarning, Key: "notify.planned_failed_many",
			Args: map[string]string{"n": strconv.Itoa(len(send))}, Link: "/recordings",
			Dedupe: "planned/many/" + strconv.FormatInt(send[0].ID, 10), ResolveAfter: time.Hour})
	}
}

func (e *Engine) planFail(p *plannedRec, code, arg string, now time.Time) {
	p.State, p.Error, p.ErrorArg, p.FinishedAt = planFailed, code, arg, &now
}

// planChannel is a plan's channel as the database has it.
type planChannel struct {
	Name     string
	Enabled  bool
	Stopped  bool
	Live     bool
	Opts     store.ChannelOptions
	Source   string
	Provider int64
	Days     int // catch-up days
}

// why tells why the channel cannot be recorded at all ("": it can).
func (c planChannel) why() string {
	switch {
	case !c.Enabled || c.Stopped:
		return planErrChannelOff
	case !c.Live || !c.Opts.Recorded() || isPlayout(c.Source):
		return planErrNotAllowed
	}
	return ""
}

// planBlocked tells why plan p cannot begin now ("": it can): its channel
// or library is gone or off, or its server records as many as the limit
// allows. fatal: it never can (the channel was deleted).
func (e *Engine) planBlocked(ctx context.Context, p plannedRec, open []plannedRec) (code, arg string, fatal bool) {
	if p.StreamID == nil {
		return planErrChannelGone, "", true
	}
	if p.LibraryID == nil {
		return planErrLibraryGone, "", false
	}
	chans, err := e.d.planChannels(ctx, []int64{*p.StreamID})
	if err != nil {
		return p.Error, p.ErrorArg, false // tried again with the next tick
	}
	c, ok := chans[*p.StreamID]
	if !ok {
		return planErrChannelGone, "", true
	}
	if why := c.why(); why != "" {
		return why, "", false
	}
	limit := e.planLimit(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	srv := e.planServer(*p.StreamID)
	if srv == 0 {
		return "", "", false // it begins; what is wrong shows while it runs
	}
	busy := map[int64]bool{}
	for _, o := range open {
		if o.State == planRecording && o.Error != planErrWaiting && o.StreamID != nil && *o.StreamID != *p.StreamID && e.planServer(*o.StreamID) == srv {
			busy[*o.StreamID] = true
		}
	}
	if len(busy) >= limit {
		return planErrLimit, strconv.Itoa(limit), false
	}
	return "", "", false
}

func (e *Engine) planLimit(ctx context.Context) int {
	v, err := e.d.setting(ctx, settingPlanLimit, "")
	n, perr := strconv.Atoi(v)
	if err != nil || perr != nil || n < 1 {
		return planLimitDefault
	}
	return n
}

// planServer is the server that records channel id for a plan: its timeshift
// server, else the one that would become it (e.mu held); 0: none.
func (e *Engine) planServer(id int64) uint32 {
	ch := chanID(id)
	if s := timeshiftOf(nil, e.planView, ch); s != 0 {
		return s
	}
	if c, ok := e.confs[id]; ok && c.Timeshift != 0 {
		return c.Timeshift
	}
	if s := e.sources[ch]; s != 0 {
		return s
	}
	if o := e.orders[ch]; len(o) > 0 {
		return o[0]
	}
	return 0
}

// planServerWhy tells what keeps server id from recording a plan ("": it
// can), and the server's name (e.mu held).
func (e *Engine) planServerWhy(id uint32, now time.Time) (code, name string) {
	if id == 0 {
		return planErrNoServer, ""
	}
	name = e.servers[id].Name
	l := e.live[id]
	switch {
	case l == nil || !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh:
		return planErrServerAway, name
	case l.rep.Protocol < planProtocol:
		return planErrUpdate, name
	case l.rep.VOD == nil || !l.rep.VOD.Library || l.rep.VOD.LibraryGone:
		return planErrLibrary, name
	case l.rep.Record != nil && l.rep.Record.Disk == "stop":
		return planErrDiskFull, name
	}
	return "", name
}

// planWatch notes where plan p records and what is wrong there now.
func (e *Engine) planWatch(p *plannedRec, now time.Time) {
	if p.StreamID == nil || p.BeganAt != nil && now.Sub(*p.BeganAt) < planSettle {
		return
	}
	ch := chanID(*p.StreamID)
	e.mu.Lock()
	defer e.mu.Unlock()
	id := timeshiftOf(nil, e.planView, ch)
	code, name := e.planServerWhy(id, now)
	if id != 0 {
		p.Server, p.ServerName = &id, name
	}
	arg := name
	if code == "" {
		arg = ""
		for _, c := range recChannels(e.live[id].rep.Record) {
			if c.Channel != ch || recFailure(c.State) == "" {
				continue
			}
			code = planErrSource
			if info := e.chanInfo[ch]; info.Provider != 0 && e.pools[info.Provider] != nil && !e.isLive(ch, now) && e.poolRoom(info.Provider) <= 0 {
				code = planErrProvider
			}
		}
	}
	p.Error, p.ErrorArg = code, arg
}

// planFinish ends plan p: what its server recorded of the time becomes a
// file of the library. A plan that never began (the panel did not run, it
// could not begin) is taken from what a server has of its time all the
// same, whole or in part. While no server reports the time, and the plan's
// server does not report at all, the plan waits for it (planWait).
func (e *Engine) planFinish(ctx context.Context, p *plannedRec, now time.Time) {
	last, lastArg := p.Error, p.ErrorArg // what was wrong until now
	if last == planErrWaiting {
		last, lastArg = "", ""
	}
	if p.StreamID == nil {
		e.planFail(p, planErrChannelGone, "", now)
		return
	}
	if p.LibraryID == nil {
		e.planFail(p, planErrLibraryGone, "", now)
		return
	}
	lib, err := e.keepLibrary(ctx, *p.LibraryID)
	if err != nil {
		if errors.Is(err, errBadVOD) {
			e.planFail(p, planErrLibraryGone, "", now)
		}
		return
	}
	name, ok := keepName(p.Title, p.Year, p.Season, p.Episode, lib.Kind == "series")
	if !ok {
		e.planFail(p, planErrImport, "title", now)
		return
	}
	from, to := p.from(), p.to()
	e.mu.Lock()
	spans := e.keptSpans(chanID(*p.StreamID), now)
	var home uint32
	best := time.Duration(-1)
	why, arg := "", ""
	for _, s := range spans {
		gap, _ := s.missing(from, to)
		if gap >= to.Sub(from) { // nothing of the time
			continue
		}
		if s.Why != "" {
			why, arg = map[string]string{"update": planErrUpdate}[s.Why], s.Name
			if why == "" {
				why = planErrLibrary
			}
			continue
		}
		if best < 0 || gap < best {
			home, best = s.Server, gap
		}
	}
	srv := e.planServer(*p.StreamID)
	if p.Server != nil {
		srv = *p.Server
	}
	away, awayName := e.planServerWhy(srv, now)
	srvName := e.servers[home].Name
	e.mu.Unlock()
	if home == 0 {
		silent := away == planErrServerAway // it has the recording, Main cannot ask for it yet
		switch {
		case why != "":
			e.planFail(p, why, arg, now)
		case silent && now.Before(to.Add(planWait)):
			p.State, p.Error, p.ErrorArg = planRecording, planErrWaiting, awayName
		case silent:
			e.planFail(p, away, awayName, now)
		case last != "":
			e.planFail(p, last, lastArg, now)
		case p.BeganAt == nil:
			e.planFail(p, planErrMissed, "", now)
		default:
			e.planFail(p, planErrNothing, "", now)
		}
		return
	}
	kept := keptRef{VODRecord: uplink.VODRecord{Channel: chanID(*p.StreamID), Num: uint64(*p.StreamID), From: from.UnixMilli(), To: to.UnixMilli(), Partial: true},
		Title: strings.Join(strings.Fields(p.Title), " "), Year: p.Year}
	if lib.Kind == "series" {
		kept.Season, kept.Episode = p.Season, p.Episode
	}
	ref, _ := json.Marshal(kept)
	f, err := e.d.addVOD(ctx, VODFile{State: vodQueued, Source: "record", SourceRef: string(ref), Name: name, Kind: lib.Kind, LibraryID: &lib.ID, Home: &home})
	if err != nil {
		e.log.Warn("planned recording: file not added", "id", p.ID, "err", err)
		return // again with the next tick
	}
	p.State, p.FileID, p.Server, p.ServerName, p.Error, p.ErrorArg = planSaving, &f.ID, &home, srvName, "", ""
	p.Missing = int(max(best, 0) / time.Second)
}

// planSaved follows the file of plan p until it is a title.
func (e *Engine) planSaved(ctx context.Context, p *plannedRec, now time.Time) {
	if p.FileID == nil {
		e.planFail(p, planErrFileGone, "", now)
		return
	}
	f, err := e.d.vodFile(ctx, *p.FileID)
	switch {
	case errors.Is(err, errNotFound):
		e.planFail(p, planErrFileGone, "", now)
	case err != nil:
	case f.State == vodReady:
		p.State, p.FinishedAt = planDone, &now
	case f.State == vodFailed || f.State == vodDuplicate:
		e.planFail(p, planErrImport, f.Error, now)
	case f.State == vodDeleting || f.State == vodDeleted:
		e.planFail(p, planErrFileGone, "", now)
	}
}

// recChannels is the recorders of a report (nil: none).
func recChannels(r *uplink.RecordReport) []uplink.RecordChannel {
	if r == nil {
		return nil
	}
	return r.Channels
}

// saved is what planTick changes of a plan, to tell whether it is written.
func (p plannedRec) saved() string {
	srv, file := uint32(0), int64(0)
	if p.Server != nil {
		srv = *p.Server
	}
	if p.FileID != nil {
		file = *p.FileID
	}
	return fmt.Sprint(p.State, "|", p.Error, "|", p.ErrorArg, "|", srv, p.ServerName, "|", p.Missing, file, p.BeganAt != nil, p.FinishedAt != nil)
}
