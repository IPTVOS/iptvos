package ctl

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// `iptvos maintenance` (#186, #187): the panel's maintenance windows.
//
//	maintenance list
//	maintenance announce --title T --start TIME (--end TIME | --minutes N) [--announce now|1d|3d|7d|TIME]
//	                     [--text T] [--components a,b] [--broadcast] [--reseller-read-only]
//	maintenance start [ID]                    a scheduled one now; without ID a new one at once:
//	maintenance start --title T [--minutes N] [--text T] [--components a,b] [--broadcast] [--reseller-read-only]
//	maintenance end [ID]                      the running one (the only one, or ID)
//	maintenance extend ID MINUTES
//	maintenance cancel ID
//
// TIME: "2026-12-24 02:00" (this server's time zone) or RFC 3339.

type maint struct {
	ID           int64      `json:"id"`
	Title        string     `json:"title"`
	Body         string     `json:"body"`
	Components   []string   `json:"components"`
	StartsAt     time.Time  `json:"starts_at"`
	EndsAt       time.Time  `json:"ends_at"`
	AnnounceFrom *time.Time `json:"announce_from"`
	State        string     `json:"state"`
	Broadcast    bool       `json:"broadcast"`
	Emergency    bool       `json:"emergency"`
}

const maintUsage = "maintenance list | announce --title T --start TIME (--end TIME|--minutes N) [--announce now|1d|3d|7d|TIME] [--text T] [--components a,b] [--broadcast] [--reseller-read-only] | start [ID] | start --title T [--minutes N] | end [ID] | extend ID MINUTES | cancel ID"

func (c *Ctl) maintenance(ctx context.Context, args []string) error {
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "list":
		return c.maintList(ctx)
	case "announce":
		return c.maintAnnounce(ctx, args, false)
	case "start":
		if len(args) == 1 && isID(args[0]) {
			return c.maintAct(ctx, args[0], "start", nil, "started now")
		}
		if len(args) == 0 {
			return usage("maintenance start ID (a scheduled one now) | start --title T [--minutes N] (a new one at once)")
		}
		return c.maintAnnounce(ctx, args, true)
	case "end":
		id, err := c.pickRunning(ctx, args)
		if err != nil {
			return err
		}
		return c.maintAct(ctx, id, "end", nil, "ended now; its components count again from the next check")
	case "extend":
		if len(args) != 2 || !isID(args[0]) {
			return usage("maintenance extend ID MINUTES")
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 {
			return usage("maintenance extend ID MINUTES (a whole number of minutes)")
		}
		return c.maintAct(ctx, args[0], "extend", map[string]int{"minutes": n}, fmt.Sprintf("extended by %d min", n))
	case "cancel":
		if len(args) != 1 || !isID(args[0]) {
			return usage("maintenance cancel ID")
		}
		return c.maintAct(ctx, args[0], "cancel", nil, "cancelled; its announcement is gone")
	}
	return usage(maintUsage)
}

func isID(s string) bool {
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n > 0
}

func (c *Ctl) maints(ctx context.Context) ([]maint, error) {
	var out struct {
		Maintenance []maint `json:"maintenance"`
	}
	err := c.call(ctx, "GET", "/api/admin/maintenance", nil, &out)
	return out.Maintenance, err
}

func (c *Ctl) maintList(ctx context.Context) error {
	list, err := c.maints(ctx)
	if err != nil {
		return err
	}
	if c.JSON {
		return c.emit(list)
	}
	if len(list) == 0 {
		c.printf("No maintenance. A new one: sudo iptvos maintenance announce --title … --start … --minutes …\n")
		return nil
	}
	rows := [][]string{}
	for _, m := range list {
		comps := "everything"
		if len(m.Components) > 0 {
			comps = strings.Join(m.Components, ",")
		}
		ann := "at once"
		if m.AnnounceFrom != nil {
			ann = m.AnnounceFrom.In(c.Loc).Format("2006-01-02 15:04")
		}
		rows = append(rows, []string{strconv.FormatInt(m.ID, 10), c.maintState(m.State), m.StartsAt.In(c.Loc).Format("2006-01-02 15:04"),
			m.EndsAt.In(c.Loc).Format("2006-01-02 15:04"), ann, comps, m.Title})
	}
	c.table([]string{"ID", "STATE", "START", "END", "ANNOUNCED", "COMPONENTS", "TITLE"}, rows)
	return nil
}

func (c *Ctl) maintState(s string) string {
	switch s {
	case "running":
		return c.paint(cYellow, s)
	case "scheduled":
		return c.paint(cBlue, s)
	case "done":
		return c.paint(cGreen, s)
	}
	return c.paint(cDim, s)
}

// parseTime reads "2026-12-24 02:00" (c.Loc), "2026-12-24T02:00" or RFC 3339.
func (c *Ctl) parseTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, l := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(l, s, c.Loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: not a time: %q (\"2026-12-24 02:00\" in this server's time zone, or RFC 3339)", ErrUsage, s)
}

// maintAnnounce schedules a window (now: starts it at once).
func (c *Ctl) maintAnnounce(ctx context.Context, args []string, now bool) error {
	in := map[string]any{"components": []string{}}
	var start, end time.Time
	minutes := 0
	announce := "3d"
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() (string, error) {
			if i+1 >= len(args) {
				return "", usage(maintUsage + " (" + a + " needs a value)")
			}
			i++
			return args[i], nil
		}
		var v string
		var err error
		switch a {
		case "--broadcast":
			in["broadcast"] = true
			continue
		case "--reseller-read-only": // while it runs, reseller accounts read and change nothing
			in["reseller_read_only"] = true
			continue
		case "--title", "--text", "--start", "--end", "--minutes", "--announce", "--components":
			if v, err = val(); err != nil {
				return err
			}
		default:
			return usage(maintUsage + " (unknown " + strconv.Quote(a) + ")")
		}
		switch a {
		case "--title":
			in["title"] = v
		case "--text":
			in["body"] = v
		case "--start":
			if start, err = c.parseTime(v); err != nil {
				return err
			}
		case "--end":
			if end, err = c.parseTime(v); err != nil {
				return err
			}
		case "--minutes":
			if minutes, err = strconv.Atoi(v); err != nil || minutes < 1 {
				return usage("… --minutes N (a whole number of minutes)")
			}
		case "--announce":
			announce = v
		case "--components":
			var list []string
			for _, x := range strings.Split(v, ",") {
				if x = strings.TrimSpace(x); x != "" {
					list = append(list, x)
				}
			}
			in["components"] = list
		}
	}
	if t, _ := in["title"].(string); strings.TrimSpace(t) == "" {
		return usage(maintUsage + " (--title is required)")
	}
	if now {
		in["now"] = true
		if minutes > 0 {
			in["minutes"] = minutes
		}
		if !end.IsZero() {
			in["ends_at"] = end
		}
	} else {
		if start.IsZero() {
			return usage(maintUsage + " (--start is required)")
		}
		if end.IsZero() {
			if minutes == 0 {
				return usage(maintUsage + " (--end or --minutes)")
			}
			end = start.Add(time.Duration(minutes) * time.Minute)
		}
		in["starts_at"], in["ends_at"] = start, end
		switch announce {
		case "now", "0":
		case "1d", "3d", "7d":
			d, _ := strconv.Atoi(strings.TrimSuffix(announce, "d"))
			at := start.AddDate(0, 0, -d)
			if at.After(c.Now()) {
				in["announce_from"] = at
			}
		default:
			at, err := c.parseTime(announce)
			if err != nil {
				return err
			}
			in["announce_from"] = at
		}
	}
	var m maint
	if err := c.call(ctx, "POST", "/api/admin/maintenance", in, &m); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(m)
	}
	if now {
		c.done("Maintenance #%d %q runs now until %s: on the status page, the customer area and the reseller panel; the checks of its components pause.",
			m.ID, m.Title, m.EndsAt.In(c.Loc).Format("2006-01-02 15:04"))
		return nil
	}
	ann := "now"
	if m.AnnounceFrom != nil {
		ann = "from " + m.AnnounceFrom.In(c.Loc).Format("2006-01-02 15:04")
	}
	c.done("Maintenance #%d %q scheduled %s – %s, announced %s.", m.ID, m.Title, m.StartsAt.In(c.Loc).Format("2006-01-02 15:04"),
		m.EndsAt.In(c.Loc).Format("2006-01-02 15:04"), ann)
	return nil
}

// pickRunning: the window ID given, else the only running one.
func (c *Ctl) pickRunning(ctx context.Context, args []string) (string, error) {
	if len(args) == 1 && isID(args[0]) {
		return args[0], nil
	}
	if len(args) > 0 {
		return "", usage("maintenance end [ID]")
	}
	list, err := c.maints(ctx)
	if err != nil {
		return "", err
	}
	var run []maint
	for _, m := range list {
		if m.State == "running" {
			run = append(run, m)
		}
	}
	switch len(run) {
	case 0:
		return "", fmt.Errorf("no maintenance runs now (sudo iptvos maintenance list)")
	case 1:
		return strconv.FormatInt(run[0].ID, 10), nil
	}
	return "", fmt.Errorf("%d maintenance windows run: name one (sudo iptvos maintenance end ID)", len(run))
}

func (c *Ctl) maintAct(ctx context.Context, id, action string, body any, what string) error {
	var m maint
	err := c.call(ctx, "POST", "/api/admin/maintenance/"+id+"/"+action, body, &m)
	if ae, ok := err.(*apiError); ok && ae.Status == 409 {
		return fmt.Errorf("maintenance #%s cannot be %s now: it already started, ended or was cancelled (sudo iptvos maintenance list)", id, map[string]string{
			"start": "started", "end": "ended", "cancel": "cancelled", "extend": "extended"}[action])
	}
	if err != nil {
		return err
	}
	if c.JSON {
		return c.emit(m)
	}
	c.done("Maintenance #%d %q %s (ends %s).", m.ID, m.Title, what, m.EndsAt.In(c.Loc).Format("2006-01-02 15:04"))
	return nil
}
