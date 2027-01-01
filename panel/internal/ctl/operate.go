package ctl

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The remaining operator commands of #186: channels, viewers, lines and the
// admin access path. Everything goes through the panel's admin API, as the
// panel's own pages do.
//
//	channels [--down|--no-server]
//	channel restart|stop|start <id|slug>
//	connections [--line <name>] [--server <name>]
//	kick <line|ip>
//	line show|enable|disable|extend <name> [days]
//	access-path rotate

// ---- channels --------------------------------------------------------------------

type stream struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Slug       string     `json:"stream_slug"`
	StreamType string     `json:"stream_type"`
	Enabled    bool       `json:"enabled"`
	StoppedAt  *time.Time `json:"stopped_at"`
}

// channelView is one line of `iptvos channels`.
type channelView struct {
	ID       int64  `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	State    string `json:"state"` // running | starting | down | idle | stopped | disabled | unknown (the engine is off)
	Reason   string `json:"reason,omitempty"`
	Viewers  int    `json:"viewers"`
	NoServer bool   `json:"no_server,omitempty"` // a live channel without a stream server in its list (#188)
}

// liveChannels: the panel's live channels, by id.
func (c *Ctl) liveChannels(ctx context.Context) ([]stream, error) {
	var all []stream
	if err := c.call(ctx, "GET", "/api/admin/streams", nil, &all); err != nil {
		return nil, err
	}
	live := all[:0]
	for _, s := range all {
		if s.StreamType == "" || s.StreamType == "live" {
			live = append(live, s)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].ID < live[j].ID })
	return live, nil
}

// engineGet reads an engine endpoint; false when the stream engine is off.
func (c *Ctl) engineGet(ctx context.Context, path string, out any) (bool, error) {
	err := c.call(ctx, "GET", path, nil, out)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return false, nil
	}
	return err == nil, err
}

func (c *Ctl) channels(ctx context.Context, args []string) error {
	down, noServer := false, false
	for _, a := range args {
		switch a {
		case "--down":
			down = true
		case "--no-server":
			noServer = true
		default:
			return usage("channels [--down|--no-server]")
		}
	}
	list, err := c.liveChannels(ctx)
	if err != nil {
		return err
	}
	var states struct {
		Channels map[string]struct {
			State   string `json:"state"`
			Reason  string `json:"reason"`
			Viewers int    `json:"viewers"`
		} `json:"channels"`
	}
	engine, err := c.engineGet(ctx, "/api/admin/engine/states", &states)
	if err != nil {
		return err
	}
	var ns struct {
		IDs []int64 `json:"ids"`
	}
	if engine {
		if _, err := c.engineGet(ctx, "/api/admin/engine/channels/no-server", &ns); err != nil {
			return err
		}
	}
	without := map[int64]bool{}
	for _, id := range ns.IDs {
		without[id] = true
	}
	out := []channelView{}
	for _, s := range list {
		v := channelView{ID: s.ID, Slug: s.Slug, Name: s.Name, State: "idle", NoServer: without[s.ID]}
		switch st, ok := states.Channels[strconv.FormatInt(s.ID, 10)]; {
		case !s.Enabled:
			v.State = "disabled"
		case s.StoppedAt != nil:
			v.State = "stopped"
		case !engine:
			v.State = "unknown"
		case ok && st.State != "":
			v.State, v.Reason, v.Viewers = st.State, st.Reason, st.Viewers
		}
		if (down && v.State != "down") || (noServer && !v.NoServer) {
			continue
		}
		out = append(out, v)
	}
	if c.JSON {
		return c.emit(out)
	}
	if !engine {
		c.printf("%s the stream engine is off: no channel states (sudo iptvos engine on)\n", c.paint(cYellow, "!!"))
	}
	if len(out) == 0 {
		switch {
		case down:
			c.printf("No channel is down.\n")
		case noServer:
			c.printf("Every live channel has a stream server.\n")
		default:
			c.printf("No live channels yet.\n")
		}
		return nil
	}
	rows := [][]string{}
	for _, v := range out {
		why := v.Reason
		if v.NoServer {
			why = strings.TrimPrefix(why+", no stream server", ", ")
		}
		rows = append(rows, []string{strconv.FormatInt(v.ID, 10), v.Slug, v.Name, c.channelState(v.State), strconv.Itoa(v.Viewers), orDash(strings.ReplaceAll(why, "_", " "))})
	}
	c.table([]string{"ID", "SLUG", "NAME", "STATE", "VIEWERS", "WHY"}, rows)
	return nil
}

func (c *Ctl) channelState(s string) string {
	switch s {
	case "running":
		return c.paint(cGreen, s)
	case "starting":
		return c.paint(cBlue, s)
	case "down":
		return c.paint(cRed, s)
	case "stopped", "disabled", "unknown":
		return c.paint(cDim, s)
	}
	return s
}

// findChannel: a live channel by id or slug.
func (c *Ctl) findChannel(ctx context.Context, ref string) (stream, error) {
	list, err := c.liveChannels(ctx)
	if err != nil {
		return stream{}, err
	}
	for _, s := range list {
		if strconv.FormatInt(s.ID, 10) == ref || strings.EqualFold(s.Slug, ref) {
			return s, nil
		}
	}
	return stream{}, fmt.Errorf("no live channel %q – the channels: sudo iptvos channels", ref)
}

func (c *Ctl) channelAction(ctx context.Context, args []string) error {
	if len(args) != 2 || (args[0] != "restart" && args[0] != "stop" && args[0] != "start") {
		return usage("channel restart|stop|start <id|slug>")
	}
	action := args[0]
	s, err := c.findChannel(ctx, args[1])
	if err != nil {
		return err
	}
	var res struct {
		Restarted    bool `json:"restarted"`
		Disconnected int  `json:"disconnected"`
		Kicked       []struct {
			Name string `json:"name"`
		} `json:"kicked"`
		Failed []struct {
			Name  string `json:"name"`
			Error string `json:"error"`
		} `json:"failed"`
		Start *struct {
			OK         bool   `json:"ok"`
			Reason     string `json:"reason"`
			Detail     string `json:"detail"`
			ServerName string `json:"server_name"`
		} `json:"start"`
	}
	// start and restart wait for the channel to answer (the warm-up, at most 30 s)
	body := map[string]any{"action": action, "wait": action != "stop"}
	if err := c.call(ctx, "POST", "/api/admin/streams/"+strconv.FormatInt(s.ID, 10)+"/control", body, &res); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Code == "error.stream_disabled" {
			return fmt.Errorf("%s is disabled – enable it in the panel first", s.Slug)
		}
		return err
	}
	if c.JSON {
		return c.emit(map[string]any{"channel": s.Slug, "action": action, "result": res})
	}
	name := s.Slug
	switch action {
	case "stop":
		c.done("%s is stopped: off its servers, %d viewer(s) disconnected. It stays stopped until: sudo iptvos channel start %s", name, res.Disconnected, name)
		return nil
	case "restart":
		for _, f := range res.Failed {
			c.printf("%s %s: %s\n", c.paint(cYellow, "!!"), f.Name, f.Error)
		}
		if res.Restarted {
			var on []string
			for _, k := range res.Kicked {
				on = append(on, k.Name)
			}
			c.done("%s restarted on %s: its sources are read again, the viewers stay.", name, strings.Join(on, ", "))
			return nil
		}
	}
	if res.Start == nil {
		c.done("%s is asked to start.", name)
		return nil
	}
	if !res.Start.OK {
		why := strings.ReplaceAll(res.Start.Reason, "_", " ")
		if res.Start.Detail != "" {
			why += " – " + res.Start.Detail
		}
		return fmt.Errorf("%s did not start%s: %s (sudo iptvos channels --down)", name, onServer(res.Start.ServerName), why)
	}
	c.done("%s runs%s.", name, onServer(res.Start.ServerName))
	return nil
}

func onServer(n string) string {
	if n == "" {
		return ""
	}
	return " on " + n
}

// ---- viewers ---------------------------------------------------------------------

type connection struct {
	ID         string `json:"id"`
	UserID     int64  `json:"user_id"`
	Username   string `json:"username"`
	Stream     string `json:"stream"`
	StreamName string `json:"stream_name"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Created    string `json:"created"`
	Bytes      int64  `json:"bytes"`
	Preview    bool   `json:"preview"`
	Country    string `json:"country"`
	Server     string `json:"server"`
	Kind       string `json:"kind"`
}

// serverName: where the viewer is ("" is the panel's relay on Main).
func (cn connection) serverName() string {
	if cn.Server == "" {
		return "Main"
	}
	return cn.Server
}

func (c *Ctl) connectionsList(ctx context.Context) ([]connection, error) {
	var list []connection
	err := c.call(ctx, "GET", "/api/admin/connections", nil, &list)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusBadGateway {
		return nil, errors.New("the stream servers do not answer – sudo iptvos servers")
	}
	return list, err
}

func (c *Ctl) connections(ctx context.Context, args []string) error {
	var line, server string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--line" && i+1 < len(args):
			line = args[i+1]
			i++
		case args[i] == "--server" && i+1 < len(args):
			server = args[i+1]
			i++
		default:
			return usage("connections [--line <name>] [--server <name>]")
		}
	}
	list, err := c.connectionsList(ctx)
	if err != nil {
		return err
	}
	if line != "" {
		u, err := matchUsername(connUsernames(list), line)
		if err != nil {
			return err
		}
		if u != "" {
			line = u
		}
	}
	out := []connection{}
	for _, cn := range list {
		if (line != "" && cn.Username != line) || (server != "" && !strings.EqualFold(cn.serverName(), server)) {
			continue
		}
		out = append(out, cn)
	}
	if c.JSON {
		return c.emit(out)
	}
	if len(out) == 0 {
		c.printf("No viewers%s.\n", filterText(line, server))
		return nil
	}
	rows := [][]string{}
	for _, cn := range out {
		what := cn.StreamName
		if what == "" {
			what = cn.Stream
		}
		if cn.Kind != "" && cn.Kind != "live" {
			what += " (" + cn.Kind + ")"
		}
		who := cn.Username
		if cn.Preview {
			who = c.paint(cDim, "preview")
		}
		since := "–"
		if t, err := time.Parse(time.RFC3339, cn.Created); err == nil {
			since = c.ago(t)
		}
		rows = append(rows, []string{who, what, cn.serverName(), cn.IP, orDash(cn.Country), since, sizeText(cn.Bytes)})
	}
	c.table([]string{"LINE", "WATCHING", "SERVER", "IP", "COUNTRY", "SINCE", "DATA"}, rows)
	c.printf("\n%d viewer(s)%s\n", len(out), filterText(line, server))
	return nil
}

func filterText(line, server string) string {
	var f []string
	if line != "" {
		f = append(f, "of line "+line)
	}
	if server != "" {
		f = append(f, "on "+server)
	}
	if len(f) == 0 {
		return ""
	}
	return " " + strings.Join(f, " ")
}

// kick ends the connections of a line or of an address now.
func (c *Ctl) kick(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] == "" {
		return usage("kick <line|ip>")
	}
	who := args[0]
	list, err := c.connectionsList(ctx)
	if err != nil {
		return err
	}
	byIP := isIP(who)
	if !byIP {
		u, err := matchUsername(connUsernames(list), who)
		if err != nil {
			return err
		}
		if u != "" {
			who = u
		}
	}
	n, gone := 0, 0
	for _, cn := range list {
		if (byIP && cn.IP != who) || (!byIP && cn.Username != who) {
			continue
		}
		err := c.call(ctx, "POST", "/api/admin/connections/"+url.PathEscape(cn.ID)+"/kick", nil, nil)
		var ae *apiError
		switch {
		case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
			gone++ // it ended meanwhile
		case err != nil:
			return err
		default:
			n++
		}
	}
	if c.JSON {
		return c.emit(map[string]any{"ok": true, "kicked": n, "ended_before": gone})
	}
	if n == 0 && gone == 0 {
		return fmt.Errorf("no viewer %s %q – the viewers: sudo iptvos connections", map[bool]string{true: "at", false: "of the line"}[byIP], who)
	}
	if byIP {
		c.done("%d connection(s) from %s ended. They may connect again; to keep the address out: Settings › Blocked IPs.", n, who)
	} else {
		c.done("%d connection(s) of %s ended. The line may connect again; to stop it: sudo iptvos line disable %s", n, who, who)
	}
	return nil
}

// ---- lines -----------------------------------------------------------------------

type line struct {
	ID                int64      `json:"id"`
	Username          string     `json:"username"`
	Status            string     `json:"status"`
	ExpDate           *time.Time `json:"exp_date"`
	StartHours        *int       `json:"start_hours,omitempty"` // an activation code nobody has played yet
	MaxConnections    int        `json:"max_connections"`
	ActiveConnections int        `json:"active_connections"`
	IsTrial           bool       `json:"is_trial"`
	CreatedAt         time.Time  `json:"created_at"`
	OwnerID           *int64     `json:"owner_id"`
	PackageID         *int       `json:"package_id"`
	Kind              string     `json:"kind"`
	CustomerEmail     string     `json:"customer_email"`
	AllowedIPs        []string   `json:"allowed_ips"`
	AllowedCountries  []string   `json:"allowed_countries"`
	Paused            bool       `json:"paused"`
	ExternalRef       string     `json:"external_ref"`
}

func (c *Ctl) findLine(ctx context.Context, name string) (line, error) {
	var list []line
	if err := c.call(ctx, "GET", "/api/admin/lines", nil, &list); err != nil {
		return line{}, err
	}
	names := make([]string, len(list))
	for i := range list {
		names[i] = list[i].Username
	}
	u, err := matchUsername(names, name)
	if err != nil {
		return line{}, err
	}
	for i := range list {
		if u != "" && list[i].Username == u {
			return list[i], nil
		}
	}
	return line{}, fmt.Errorf("no line %q", name)
}

// matchUsername picks the line a name means: the exact username first; only
// when none, a case-insensitive match that is unique ("" when none). Several
// case-insensitive matches are an error that names them.
func matchUsername(names []string, want string) (string, error) {
	var fold []string
	seen := map[string]bool{}
	for _, n := range names {
		if n == want {
			return n, nil
		}
		if strings.EqualFold(n, want) && !seen[n] {
			seen[n] = true
			fold = append(fold, n)
		}
	}
	switch len(fold) {
	case 0:
		return "", nil
	case 1:
		return fold[0], nil
	}
	sort.Strings(fold)
	return "", fmt.Errorf("%q matches several lines (%s) – give the exact name", want, strings.Join(fold, ", "))
}

// connUsernames: the lines of the connections (previews have none).
func connUsernames(list []connection) []string {
	names := make([]string, 0, len(list))
	for _, cn := range list {
		if cn.Username != "" {
			names = append(names, cn.Username)
		}
	}
	return names
}

func (c *Ctl) line(ctx context.Context, args []string) error {
	const u = "line show|enable|disable <name> | line extend <name> [days]"
	if len(args) < 2 {
		return usage(u)
	}
	sub, name := args[0], args[1]
	switch {
	case (sub == "show" || sub == "enable" || sub == "disable") && len(args) == 2:
	case sub == "extend" && len(args) <= 3:
	default:
		return usage(u)
	}
	days := 0
	if sub == "extend" && len(args) == 3 {
		n, err := strconv.Atoi(args[2])
		if err != nil || n < 1 || n > 3660 {
			return usage("line extend <name> [days] (1-3660 days; without: the line's package)")
		}
		days = n
	}
	l, err := c.findLine(ctx, name)
	if err != nil {
		return err
	}
	id := strconv.FormatInt(l.ID, 10)
	switch sub {
	case "show":
		return c.lineShow(l)
	case "enable", "disable":
		status := map[string]string{"enable": "active", "disable": "disabled"}[sub]
		if l.Status == status {
			c.done("%s is %s already.", l.Username, lineStatus(status))
			return nil
		}
		if err := c.call(ctx, "PATCH", "/api/admin/lines/"+id, map[string]string{"status": status}, nil); err != nil {
			return err
		}
		if sub == "enable" {
			c.done("%s is enabled%s.", l.Username, map[bool]string{true: " (its ban is lifted)", false: ""}[l.Status == "banned"])
		} else {
			c.done("%s is disabled: it cannot start playing any more. Its viewers now: sudo iptvos kick %s; back: sudo iptvos line enable %s", l.Username, l.Username, l.Username)
		}
		return nil
	}
	// extend: by days, or with the line's own package (its length, as a renewal in the panel)
	body := map[string]any{"days": days}
	if days == 0 {
		if l.PackageID == nil {
			return fmt.Errorf("%s has no package: give the days (sudo iptvos line extend %s 30)", l.Username, l.Username)
		}
		body = map[string]any{"package_id": *l.PackageID}
	}
	var out line
	if err := c.call(ctx, "POST", "/api/admin/lines/"+id+"/extend", body, &out); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(out)
	}
	until := "no expiry"
	if out.ExpDate != nil {
		until = "until " + out.ExpDate.In(c.Loc).Format("2006-01-02 15:04")
	}
	if out.StartHours != nil {
		until = fmt.Sprintf("%d days from the first use", *out.StartHours/24)
	}
	c.done("%s extended: valid %s.", l.Username, until)
	return nil
}

func lineStatus(s string) string {
	if s == "active" {
		return "enabled"
	}
	return s
}

func (c *Ctl) lineShow(l line) error {
	if c.JSON {
		return c.emit(l)
	}
	state := c.paint(cGreen, "active")
	switch {
	case l.Status != "active":
		state = c.paint(cRed, l.Status)
	case l.Paused:
		state = c.paint(cYellow, "paused (an account above it is paused)")
	case l.ExpDate != nil && l.ExpDate.Before(c.Now()):
		state = c.paint(cRed, "expired")
	}
	exp := "never"
	if l.ExpDate != nil {
		exp = l.ExpDate.In(c.Loc).Format("2006-01-02 15:04")
		if d := l.ExpDate.Sub(c.Now()); d > 0 {
			exp += fmt.Sprintf(" (in %d days)", int(d.Hours()/24))
			if l.StartHours != nil {
				exp = fmt.Sprintf("%d days from the first use, to be used by %s", *l.StartHours/24, l.ExpDate.In(c.Loc).Format("2006-01-02"))
			}
		}
	}
	kind := "line"
	if l.Kind == "mag" {
		kind = "MAG device"
	}
	if l.IsTrial {
		kind += ", trial"
	}
	c.printf("Line:         %s (#%d, %s)\n", c.paint(cBold, l.Username), l.ID, kind)
	c.printf("State:        %s\n", state)
	c.printf("Valid until:  %s\n", exp)
	c.printf("Connections:  %d of %d now\n", l.ActiveConnections, l.MaxConnections)
	if l.CustomerEmail != "" {
		c.printf("Customer:     %s\n", l.CustomerEmail)
	}
	if l.ExternalRef != "" {
		c.printf("Billing:      %s\n", l.ExternalRef)
	}
	if len(l.AllowedIPs) > 0 || len(l.AllowedCountries) > 0 {
		c.printf("Allowed:      %s\n", strings.Join(append(append([]string{}, l.AllowedIPs...), l.AllowedCountries...), ", "))
	}
	c.printf("Created:      %s\n", l.CreatedAt.In(c.Loc).Format("2006-01-02"))
	c.printf("Its viewers:  sudo iptvos connections --line %s\n", l.Username)
	return nil
}

// ---- access path -----------------------------------------------------------------

// accessPathRotate gives the admin panel a new random access path: the old
// one stops at once (sign-in pages under it answer "not found"); the new
// full address is printed once. With IPTVOS_CTL_RESULT the host command gets
// the new path in that file (for its .env), never on a command line.
func (c *Ctl) accessPathRotate(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] != "rotate" {
		return usage("access-path rotate")
	}
	path, err := randomAccessCode()
	if err != nil {
		return err
	}
	if err := c.call(ctx, "PATCH", "/api/admin/settings", map[string]string{"admin_path": path}, nil); err != nil {
		return err
	}
	if f := os.Getenv(EnvResult); f != "" {
		if err := os.WriteFile(f, []byte(path+"\n"), 0o600); err != nil {
			return fmt.Errorf("the new access path is set, but not written to %s: %w", f, err)
		}
	}
	var s settingsResp
	_ = c.call(ctx, "GET", "/api/admin/settings", nil, &s)
	base, _ := s.Info["public_url"].(string)
	if base == "" {
		base, _ = s.Values["panel_url"].(string)
	}
	full := strings.TrimRight(base, "/") + "/" + path
	if base == "" {
		full = "http://<this server's address>/" + path
	}
	if c.JSON {
		return c.emit(map[string]string{"admin_path": path, "admin_url": full})
	}
	c.done("The admin panel has a new access path; the old one stops now.")
	c.printf("\n  %s\n\n", c.paint(cBold, full))
	c.printf("Note it now and tell your team. Later: sudo iptvos url\n")
	return nil
}

// EnvResult: a file the host command reads a command's result from (the new access path).
const EnvResult = "IPTVOS_CTL_RESULT"

// randomAccessCode: 12 characters a-z0-9, starting with a letter (a valid,
// unreserved access code).
func randomAccessCode() (string, error) {
	const letters, alnum = "abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	for i := range b {
		set := alnum
		if i == 0 {
			set = letters
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", err
		}
		b[i] = set[n.Int64()]
	}
	return string(b), nil
}
