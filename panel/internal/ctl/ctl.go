// Package ctl is the panel side of the host command (`iptvos`, #186): the
// commands that ask the running panel, over its local API with the
// installation's ADMIN_TOKEN (deploy/panel/iptvos passes it in the
// environment, never on the command line and never printed). It runs as
// `iptv-core ctl <command>`; the host's own checks (firewall, ports, the
// support bundle) stay in the shell script.
//
// Output is plain text for people (colours only on a terminal, never with
// NO_COLOR) or JSON with --json. Every command that changes something says
// what it did. A secret (a new password) is printed once, only when asked.
package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Env names the host command sets.
const (
	EnvToken = "IPTVOS_ADMIN_TOKEN" // the panel's ADMIN_TOKEN
	EnvURL   = "IPTVOS_PANEL_URL"   // the panel's local address (default http://127.0.0.1:8080)
)

// ErrUsage: the arguments are wrong (exit 2).
var ErrUsage = errors.New("usage")

// Ctl runs the commands.
type Ctl struct {
	Base   string
	Token  string
	Out    io.Writer
	JSON   bool
	Color  bool
	Client *http.Client
	Now    func() time.Time
	Loc    *time.Location // times typed on the command line
}

// FromEnv makes a Ctl from the host command's environment.
func FromEnv(out io.Writer, tty bool) *Ctl {
	base := strings.TrimRight(os.Getenv(EnvURL), "/")
	if base == "" {
		base = "http://127.0.0.1:8080"
	}
	return &Ctl{Base: base, Token: os.Getenv(EnvToken), Out: out, Color: tty && os.Getenv("NO_COLOR") == "",
		Client: &http.Client{Timeout: 60 * time.Second}, Now: time.Now, Loc: time.Local}
}

// Main runs one command line (without "ctl") and returns the exit code.
func Main(c *Ctl, args []string, errOut io.Writer) int {
	var rest []string
	for _, a := range args {
		if a == "--json" {
			c.JSON = true
			continue
		}
		rest = append(rest, a)
	}
	if c.Token == "" {
		fmt.Fprintln(errOut, "xx the panel's ADMIN_TOKEN is not set (run this through: sudo iptvos …)")
		return 1
	}
	err := c.Run(context.Background(), rest)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrUsage):
		fmt.Fprintln(errOut, "xx "+strings.TrimPrefix(err.Error(), "usage: "))
		return 2
	default:
		fmt.Fprintln(errOut, "xx "+err.Error())
		return 1
	}
}

func usage(s string) error { return fmt.Errorf("%w: usage: iptvos %s", ErrUsage, s) }

// Run dispatches a command.
func (c *Ctl) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usage("<command> (iptvos help)")
	}
	cmd, rest := args[0], args[1:]
	sub := ""
	if len(rest) > 0 {
		sub = rest[0]
	}
	switch cmd {
	case "url":
		return c.url(ctx)
	case "admin":
		switch sub {
		case "list", "":
			return c.adminList(ctx)
		case "password":
			return c.adminPassword(ctx, rest[1:])
		case "2fa-off":
			return c.admin2FAOff(ctx, rest[1:])
		case "unlock":
			return c.adminUnlock(ctx, rest[1:])
		}
		return usage("admin list | password <user> | 2fa-off <user> | unlock <user|ip>")
	case "servers":
		return c.servers(ctx)
	case "versions":
		return c.versions(ctx)
	case "lb":
		if sub == "update" {
			return c.lbUpdate(ctx, rest[1:])
		}
		return usage("lb update <name>|--all")
	case "cert":
		switch sub {
		case "status", "":
			return c.certStatus(ctx)
		case "renew":
			return c.certRenew(ctx)
		}
		return usage("cert status|renew")
	case "backup":
		switch sub {
		case "list", "":
			return c.backupList(ctx)
		case "now":
			return c.backupNow(ctx)
		}
		return usage("backup now|list")
	case "maintenance":
		return c.maintenance(ctx, rest)
	case "move": // the move of Main to another server (move.go, #147)
		return c.move(ctx, rest)
	case "status-page":
		switch sub {
		case "on", "off":
			return c.statusPage(ctx, sub == "on")
		case "status", "":
			return c.statusPageShow(ctx)
		}
		return usage("status-page on|off|status")
	case "doctor":
		return c.doctor(ctx)
	case "release-channel":
		return c.releaseChannel(ctx, rest)
	case "channels":
		return c.channels(ctx, rest)
	case "channel":
		return c.channelAction(ctx, rest)
	case "connections":
		return c.connections(ctx, rest)
	case "kick":
		return c.kick(ctx, rest)
	case "line":
		return c.line(ctx, rest)
	case "access-path":
		return c.accessPathRotate(ctx, rest)
	}
	return usage("<command> (iptvos help): unknown command " + strconv.Quote(cmd))
}

// ---- output ----------------------------------------------------------------------

const (
	cRed    = "31"
	cGreen  = "32"
	cYellow = "33"
	cBlue   = "34"
	cBold   = "1"
	cDim    = "2"
)

func (c *Ctl) paint(code, s string) string {
	if !c.Color || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

func (c *Ctl) printf(format string, a ...any) { fmt.Fprintf(c.Out, format, a...) }

func (c *Ctl) emit(v any) error {
	enc := json.NewEncoder(c.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// done says what a changing command did.
func (c *Ctl) done(format string, a ...any) {
	if c.JSON {
		_ = c.emit(map[string]any{"ok": true, "message": fmt.Sprintf(format, a...)})
		return
	}
	c.printf("%s %s\n", c.paint(cBlue, "==>"), fmt.Sprintf(format, a...))
}

// table prints rows with padded columns (the last one is not padded).
func (c *Ctl) table(head []string, rows [][]string) {
	w := make([]int, len(head))
	for i, h := range head {
		w[i] = len([]rune(h))
	}
	for _, r := range rows {
		for i, v := range r {
			if n := len([]rune(stripANSI(v))); n > w[i] {
				w[i] = n
			}
		}
	}
	line := func(r []string, head bool) {
		var b strings.Builder
		for i, v := range r {
			if head {
				v = c.paint(cBold, v)
			}
			b.WriteString(v)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", w[i]-len([]rune(stripANSI(v)))+2))
			}
		}
		c.printf("%s\n", strings.TrimRight(b.String(), " "))
	}
	line(head, true)
	for _, r := range rows {
		line(r, false)
	}
}

func stripANSI(s string) string {
	for {
		i := strings.Index(s, "\033[")
		if i < 0 {
			return s
		}
		j := strings.IndexByte(s[i:], 'm')
		if j < 0 {
			return s
		}
		s = s[:i] + s[i+j+1:]
	}
}

// ---- the panel's API -------------------------------------------------------------

// apiError is an error answer of the panel.
type apiError struct {
	Status  int
	Code    string
	Message string
	Body    map[string]any
}

func (e *apiError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("the panel says: %s (HTTP %d)", e.Message, e.Status)
	}
	return fmt.Sprintf("the panel answered HTTP %d", e.Status)
}

func (c *Ctl) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return fmt.Errorf("the panel does not answer on %s – next step: sudo iptvos status, sudo iptvos logs core", c.Base)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 300 {
		e := &apiError{Status: resp.StatusCode}
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			e.Body = m
			if er, ok := m["error"].(map[string]any); ok {
				e.Code, _ = er["code"].(string)
				e.Message, _ = er["message"].(string)
			}
		}
		if resp.StatusCode == http.StatusUnauthorized {
			e.Message = "the ADMIN_TOKEN in /opt/iptvos/.env was refused"
		}
		return e
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// ---- url -------------------------------------------------------------------------

type settingsResp struct {
	Values map[string]any `json:"values"`
	Info   map[string]any `json:"info"`
}

func (c *Ctl) url(ctx context.Context) error {
	var s settingsResp
	if err := c.call(ctx, "GET", "/api/admin/settings", nil, &s); err != nil {
		return err
	}
	base, _ := s.Info["public_url"].(string)
	if base == "" {
		base, _ = s.Values["panel_url"].(string)
	}
	path, _ := s.Values["admin_path"].(string)
	reseller, _ := s.Values["reseller_path"].(string)
	base = strings.TrimRight(base, "/")
	out := map[string]string{"admin": "", "reseller": "", "customers": "", "status": ""}
	if base != "" {
		out["admin"], out["reseller"], out["customers"], out["status"] = base+"/"+path, base+"/"+reseller, base+"/account", base+"/status"
	}
	if c.JSON {
		return c.emit(out)
	}
	if base == "" {
		c.printf("The panel has no public address yet (no domain): it is http://<this server's IP>/%s\n", path)
		c.printf("Next step: sudo iptvos domain <name> [e-mail]\n")
		return nil
	}
	c.printf("Admin panel:     %s\n", c.paint(cBold, out["admin"]))
	c.printf("Reseller panel:  %s\n", out["reseller"])
	c.printf("Customer area:   %s\n", out["customers"])
	c.printf("Status page:     %s\n", out["status"])
	return nil
}

// ---- admin -----------------------------------------------------------------------

type account struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Disabled    bool       `json:"disabled"`
	TOTP        bool       `json:"totp_enabled"`
	Passkeys    int        `json:"passkeys"`
	LastLoginAt *time.Time `json:"last_login_at"`
}

var teamRoles = map[string]bool{"owner": true, "admin": true, "viewer": true, "staff": true}

func (c *Ctl) accounts(ctx context.Context) ([]account, error) {
	var list []account
	err := c.call(ctx, "GET", "/api/admin/accounts", nil, &list)
	return list, err
}

func (c *Ctl) adminList(ctx context.Context) error {
	list, err := c.accounts(ctx)
	if err != nil {
		return err
	}
	team := []account{}
	for _, a := range list {
		if teamRoles[a.Role] {
			team = append(team, a)
		}
	}
	sort.Slice(team, func(i, j int) bool { return team[i].ID < team[j].ID })
	if c.JSON {
		return c.emit(team)
	}
	rows := [][]string{}
	for _, a := range team {
		state := c.paint(cGreen, "active")
		if a.Disabled {
			state = c.paint(cDim, "disabled")
		}
		twofa := "–"
		if a.TOTP || a.Passkeys > 0 {
			twofa = "on"
		}
		last := "never"
		if a.LastLoginAt != nil {
			last = c.ago(*a.LastLoginAt)
		}
		rows = append(rows, []string{a.Username, a.Role, a.Email, twofa, state, last})
	}
	c.table([]string{"USER", "ROLE", "E-MAIL", "2FA", "STATE", "LAST SIGN-IN"}, rows)
	return nil
}

// team finds a team account by name or e-mail.
func (c *Ctl) team(ctx context.Context, who string) (account, error) {
	list, err := c.accounts(ctx)
	if err != nil {
		return account{}, err
	}
	for _, a := range list {
		if teamRoles[a.Role] && (strings.EqualFold(a.Username, who) || strings.EqualFold(a.Email, who)) {
			return a, nil
		}
	}
	return account{}, fmt.Errorf("no team account %q – the team: sudo iptvos admin list", who)
}

func (c *Ctl) adminPassword(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return usage("admin password <user>")
	}
	a, err := c.team(ctx, args[0])
	if err != nil {
		return err
	}
	var out struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.call(ctx, "POST", "/api/admin/accounts/"+strconv.FormatInt(a.ID, 10)+"/password", nil, &out); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(out)
	}
	c.done("New password for %s set; every session and API key of the account ended.", out.Username)
	c.printf("\n  %s\n\n", c.paint(cBold, out.Password))
	c.printf("Copy it now: it is not shown again. Change it after signing in (your account › Password).\n")
	return nil
}

func (c *Ctl) admin2FAOff(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return usage("admin 2fa-off <user>")
	}
	a, err := c.team(ctx, args[0])
	if err != nil {
		return err
	}
	if err := c.call(ctx, "POST", "/api/admin/accounts/"+strconv.FormatInt(a.ID, 10)+"/reset-2fa", nil, nil); err != nil {
		return err
	}
	c.done("Two-factor sign-in of %s is off (authenticator app and passkeys removed, sessions ended). Set it up again after signing in.", a.Username)
	return nil
}

func (c *Ctl) adminUnlock(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return usage("admin unlock <user|ip>")
	}
	who := strings.TrimSpace(args[0])
	if isIP(who) {
		if err := c.call(ctx, "POST", "/api/admin/login-limits/unlock", map[string]string{"ip": who}, nil); err != nil {
			return err
		}
		// a ban of the address (too many failed logins of lines or the panel)
		err := c.call(ctx, "DELETE", "/api/admin/security/bans/"+url.PathEscape(who), nil, nil)
		var ae *apiError
		if err != nil && !(errors.As(err, &ae) && ae.Status == http.StatusNotFound) {
			return err
		}
		c.done("%s may sign in again: its failed sign-ins are forgotten and its ban (if any) is lifted.", who)
		return nil
	}
	a, err := c.team(ctx, who)
	if err != nil {
		return err
	}
	if err := c.call(ctx, "POST", "/api/admin/accounts/"+strconv.FormatInt(a.ID, 10)+"/unlock", nil, nil); err != nil {
		return err
	}
	c.done("%s may sign in again: the failed sign-ins counted against the account are forgotten.", a.Username)
	return nil
}

func isIP(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

// ---- servers and versions --------------------------------------------------------

type server struct {
	ID           uint32   `json:"id"`
	Name         string   `json:"name"`
	Role         string   `json:"role"`
	Status       string   `json:"status"`
	PlayAt       string   `json:"play_at"`
	Connected    bool     `json:"connected"`
	Enrolled     bool     `json:"enrolled"`
	AgentVersion string   `json:"agent_version"`
	Protocol     int      `json:"protocol"`
	Viewers      int      `json:"viewers"`
	Draining     bool     `json:"draining"`
	Drain        bool     `json:"drain"`
	Behind       bool     `json:"behind"`
	PingMs       *float64 `json:"ping_ms"`
	Issues       []struct {
		Kind   string `json:"kind"`
		Level  string `json:"level"`
		Reason string `json:"reason"`
		Detail string `json:"detail"`
	} `json:"issues"`
	Cert *struct {
		Kind      string     `json:"kind"`
		Names     []string   `json:"names"`
		State     string     `json:"state"`
		NotAfter  *time.Time `json:"not_after"`
		LastError string     `json:"last_error"`
	} `json:"cert"`
}

type overview struct {
	Servers     []server `json:"servers"`
	Protocol    int      `json:"protocol"`
	Certificate struct {
		Domains   []string   `json:"domains"`
		State     string     `json:"state"`
		NotAfter  *time.Time `json:"not_after"`
		Issuer    string     `json:"issuer"`
		LastError string     `json:"last_error"`
	} `json:"certificate"`
}

func (c *Ctl) overview(ctx context.Context) (overview, error) {
	var o overview
	err := c.call(ctx, "GET", "/api/admin/engine", nil, &o)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return o, errors.New("the stream engine is off – next step: sudo iptvos engine on")
	}
	return o, err
}

func (c *Ctl) state(s server) string {
	switch {
	case s.Status == "pending":
		return c.paint(cBlue, "waiting for enrollment")
	case s.Status == "cancelled":
		return c.paint(cDim, "cancelled")
	case !s.Connected:
		return c.paint(cRed, "away")
	case s.Draining || s.Drain:
		return c.paint(cYellow, "draining")
	}
	return c.paint(cGreen, "online")
}

func (c *Ctl) servers(ctx context.Context) error {
	o, err := c.overview(ctx)
	if err != nil {
		return err
	}
	if c.JSON {
		return c.emit(o.Servers)
	}
	if len(o.Servers) == 0 {
		c.printf("No stream servers yet: Servers › Add load balancer in the panel.\n")
		return nil
	}
	rows := [][]string{}
	for _, s := range o.Servers {
		ping := "–"
		if s.PingMs != nil {
			ping = strconv.Itoa(int(*s.PingMs+0.5)) + " ms"
		}
		errs := []string{}
		for _, i := range s.Issues {
			w := i.Kind
			if i.Reason != "" {
				w += " (" + i.Reason + ")"
			}
			if i.Level == "critical" {
				w = c.paint(cRed, w)
			} else {
				w = c.paint(cYellow, w)
			}
			errs = append(errs, w)
		}
		issues := c.paint(cGreen, "none")
		if len(errs) > 0 {
			issues = strings.Join(errs, ", ")
		}
		rows = append(rows, []string{s.Name, s.Role, c.state(s), s.PlayAt, orDash(s.AgentVersion), strconv.Itoa(s.Viewers), ping, issues})
	}
	c.table([]string{"NAME", "ROLE", "STATE", "ADDRESS", "VERSION", "VIEWERS", "PING", "ERRORS"}, rows)
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

type rollout struct {
	Target  string `json:"target"`
	Servers []struct {
		ID        uint32 `json:"id"`
		Name      string `json:"name"`
		Role      string `json:"role"`
		Version   string `json:"version"`
		Connected bool   `json:"connected"`
		Behind    bool   `json:"behind"`
	} `json:"servers"`
	Updates []struct {
		ServerID uint32 `json:"server_id"`
		State    string `json:"state"`
		Reason   string `json:"reason"`
	} `json:"updates"`
}

func (c *Ctl) versions(ctx context.Context) error {
	var st struct {
		Status struct {
			Current string `json:"current"`
			Latest  string `json:"latest"`
			Channel string `json:"channel"`
		} `json:"status"`
		Servers *rollout `json:"servers"`
	}
	if err := c.call(ctx, "GET", "/api/admin/updates", nil, &st); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(st)
	}
	c.printf("Panel:   %s", c.paint(cBold, st.Status.Current))
	if st.Status.Latest != "" && st.Status.Latest != st.Status.Current {
		c.printf("  (%s on %s: sudo iptvos update)", c.paint(cYellow, st.Status.Latest+" is out"), st.Status.Channel)
	}
	c.printf("\n")
	if st.Servers == nil || len(st.Servers.Servers) == 0 {
		c.printf("No stream servers.\n")
		return nil
	}
	reasons := map[uint32]string{}
	for _, u := range st.Servers.Updates {
		if u.Reason != "" {
			reasons[u.ServerID] = u.State + ": " + u.Reason
		}
	}
	rows := [][]string{}
	behind := 0
	for _, s := range st.Servers.Servers {
		v := orDash(s.Version)
		note := c.paint(cGreen, "same as the panel")
		if s.Behind {
			behind++
			v = c.paint(cYellow, v)
			note = c.paint(cYellow, "behind")
			if r := reasons[s.ID]; r != "" {
				note += " (" + r + ")"
			}
		}
		if !s.Connected {
			note = c.paint(cRed, "away") + " · " + note
		}
		rows = append(rows, []string{s.Name, s.Role, v, note})
	}
	c.table([]string{"SERVER", "ROLE", "AGENT", "AGAINST THE PANEL"}, rows)
	if behind > 0 {
		c.printf("\n%s %d server(s) differ from the panel: sudo iptvos lb update --all\n", c.paint(cYellow, "!!"), behind)
	}
	return nil
}

// lbUpdate asks the panel to update load balancers (their own updater,
// #181), never over SSH from here.
func (c *Ctl) lbUpdate(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return usage("lb update <name>|--all")
	}
	o, err := c.overview(ctx)
	if err != nil {
		return err
	}
	var pick []server
	for _, s := range o.Servers {
		if s.Role != "lb" || s.Status != "active" {
			continue
		}
		if args[0] == "--all" || strings.EqualFold(s.Name, args[0]) || strconv.FormatUint(uint64(s.ID), 10) == args[0] {
			pick = append(pick, s)
		}
	}
	if len(pick) == 0 {
		if args[0] == "--all" {
			c.done("No load balancers to update.")
			return nil
		}
		return fmt.Errorf("no load balancer %q – the servers: sudo iptvos servers", args[0])
	}
	failed := 0
	type res struct {
		Server  string `json:"server"`
		Version string `json:"version"`
		Reason  string `json:"reason,omitempty"`
	}
	var results []res
	for _, s := range pick {
		var out map[string]string
		err := c.call(ctx, "POST", "/api/admin/engine/servers/"+strconv.FormatUint(uint64(s.ID), 10)+"/self-update", nil, &out)
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusConflict {
			reason, _ := ae.Body["reason"].(string)
			results = append(results, res{s.Name, fmt.Sprint(ae.Body["version"]), reason})
			if reason != "current" {
				failed++
			}
			if !c.JSON {
				c.printf("%s %s: %s\n", c.paint(cYellow, "!!"), s.Name, updateReason(reason))
			}
			continue
		}
		if err != nil {
			return err
		}
		results = append(results, res{Server: s.Name, Version: out["version"]})
		if !c.JSON {
			c.done("%s: asked to update to %s (by handover, viewers stay; progress: sudo iptvos versions)", s.Name, out["version"])
		}
	}
	if c.JSON {
		return c.emit(results)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d load balancer(s) not asked", failed, len(pick))
	}
	return nil
}

func updateReason(r string) string {
	switch r {
	case "current":
		return "already on the panel's version"
	case "dev":
		return "the panel is a development build: nothing to update to"
	case "away":
		return "not connected: it is updated when it is back"
	case "no_updater":
		return "its agent cannot update itself yet – Servers › Update agent in the panel (over SSH) once"
	case "busy":
		return "an update runs already"
	case "main":
		return "Main follows the panel's own update (sudo iptvos update)"
	}
	return r
}

// ---- release channel ------------------------------------------------------------

// releaseChannel sets the panel's release channel for `iptvos update
// --channel` (#195): the host's ADMIN_TOKEN may set and leave dev, which the
// panel never offers; stable only once it is published.
func (c *Ctl) releaseChannel(ctx context.Context, args []string) error {
	if len(args) != 1 || (args[0] != "stable" && args[0] != "beta" && args[0] != "dev") {
		return usage("update --channel stable|beta|dev")
	}
	var out struct {
		Status struct {
			Channel string `json:"channel"`
			Latest  string `json:"latest"`
		} `json:"status"`
	}
	slow := *c // the panel reads the channel before it answers
	slow.Client = &http.Client{Timeout: 3 * time.Minute}
	if err := slow.call(ctx, "PUT", "/api/admin/updates/channel", map[string]string{"channel": args[0]}, &out); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(out.Status)
	}
	what := map[string]string{"stable": "the stable channel", "beta": "the beta channel",
		"dev": "the development channel (set on the server; the panel shows it read-only)"}[args[0]]
	c.done("The panel follows %s.", what)
	return nil
}

// ---- certificates ----------------------------------------------------------------

func (c *Ctl) certStatus(ctx context.Context) error {
	o, err := c.overview(ctx)
	if err != nil {
		return err
	}
	if c.JSON {
		type srv struct {
			Name string `json:"name"`
			Cert any    `json:"cert"`
		}
		var list []srv
		for _, s := range o.Servers {
			if s.Cert != nil {
				list = append(list, srv{s.Name, s.Cert})
			}
		}
		return c.emit(map[string]any{"play": o.Certificate, "servers": list})
	}
	pc := o.Certificate
	if len(pc.Domains) == 0 {
		c.printf("Play certificate: none (no play domain: Settings › Streaming)\n")
	} else {
		c.printf("Play certificate for %s: %s%s\n", strings.Join(pc.Domains, ", "), c.certState(pc.State), c.until(pc.NotAfter))
		if pc.LastError != "" {
			c.printf("  last error: %s\n", pc.LastError)
		}
	}
	rows := [][]string{}
	for _, s := range o.Servers {
		if s.Cert == nil || s.Cert.Kind == "none" {
			continue
		}
		rows = append(rows, []string{s.Name, s.Cert.Kind, strings.Join(s.Cert.Names, ", "), c.certState(s.Cert.State), strings.TrimPrefix(c.until(s.Cert.NotAfter), " · ")})
	}
	if len(rows) > 0 {
		c.printf("\n")
		c.table([]string{"SERVER", "KIND", "NAMES", "STATE", "VALID"}, rows)
	}
	return nil
}

func (c *Ctl) certState(s string) string {
	switch s {
	case "ok":
		return c.paint(cGreen, "ok")
	case "failed":
		return c.paint(cRed, "failed")
	case "waiting":
		return c.paint(cBlue, "waiting")
	}
	return orDash(s)
}

func (c *Ctl) until(t *time.Time) string {
	if t == nil {
		return ""
	}
	d := t.Sub(c.Now())
	days := int(d.Hours() / 24)
	s := fmt.Sprintf(" · valid until %s (%d days)", t.In(c.Loc).Format("2006-01-02"), days)
	if days < 7 {
		return c.paint(cYellow, s)
	}
	return s
}

func (c *Ctl) certRenew(ctx context.Context) error {
	if err := c.call(ctx, "POST", "/api/admin/engine/certificate/check", nil, nil); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return errors.New("the stream engine is off: there are no play certificates (the panel's own HTTPS is Caddy's: sudo iptvos cert status)")
		}
		return err
	}
	c.done("The certificates are checked now: those due or failed are renewed (a minute or two). Then: sudo iptvos cert status")
	return nil
}

// ---- backups ---------------------------------------------------------------------

type backupList struct {
	Settings struct {
		Schedule      string `json:"schedule"`
		Hour          int    `json:"hour"`
		Keep          int    `json:"keep"`
		HasPassphrase bool   `json:"has_passphrase"`
	} `json:"settings"`
	Backups []struct {
		Name    string    `json:"name"`
		Size    int64     `json:"size"`
		Created time.Time `json:"created_at"`
	} `json:"backups"`
	Dir     string `json:"dir"`
	Running bool   `json:"running"`
	Last    *struct {
		At    time.Time `json:"at"`
		OK    bool      `json:"ok"`
		Error string    `json:"error"`
	} `json:"last"`
}

func (c *Ctl) backupList(ctx context.Context) error {
	var b backupList
	if err := c.call(ctx, "GET", "/api/admin/backups", nil, &b); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(b)
	}
	sched := b.Settings.Schedule
	if sched == "" || sched == "off" {
		sched = "off"
	} else {
		sched = fmt.Sprintf("%s at %02d:00, %d kept", sched, b.Settings.Hour, b.Settings.Keep)
	}
	pass := "set"
	if !b.Settings.HasPassphrase {
		pass = c.paint(cYellow, "not set (Maintenance › Backups)")
	}
	c.printf("Schedule: %s · passphrase: %s · folder: %s\n", sched, pass, b.Dir)
	if b.Last != nil && !b.Last.OK {
		c.printf("%s the last backup failed: %s\n", c.paint(cRed, "!!"), b.Last.Error)
	}
	if b.Running {
		c.printf("%s a backup runs now\n", c.paint(cBlue, "==>"))
	}
	if len(b.Backups) == 0 {
		c.printf("No backups yet: sudo iptvos backup now\n")
		return nil
	}
	rows := [][]string{}
	for _, x := range b.Backups {
		rows = append(rows, []string{x.Name, x.Created.In(c.Loc).Format("2006-01-02 15:04"), sizeText(x.Size)})
	}
	c.table([]string{"FILE", "MADE", "SIZE"}, rows)
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}

func (c *Ctl) backupNow(ctx context.Context) error {
	err := c.call(ctx, "POST", "/api/admin/backups", nil, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
		return fmt.Errorf("%s – next step: set a backup passphrase in the panel (Maintenance › Backups)", ae.Error())
	}
	if err != nil {
		return err
	}
	c.done("A backup runs now (encrypted with your passphrase). Its file: sudo iptvos backup list")
	return nil
}

// ---- status page -----------------------------------------------------------------

func (c *Ctl) statusPage(ctx context.Context, on bool) error {
	if err := c.call(ctx, "PATCH", "/api/admin/settings", map[string]bool{"status_page": on}, nil); err != nil {
		return err
	}
	if on {
		c.done("The public status page is on (/status).")
	} else {
		c.done("The public status page is off; /status answers \"not available\". Its checks and the team's incidents go on.")
	}
	return nil
}

func (c *Ctl) statusPageShow(ctx context.Context) error {
	var s struct {
		Enabled    bool `json:"enabled"`
		Check      int  `json:"check_minutes"`
		Outage     int  `json:"outage_minutes"`
		Components []struct {
			Key   string `json:"key"`
			Name  string `json:"name"`
			Team  string `json:"team_name"`
			State string `json:"state"`
			Last  string `json:"last_result"`
			Shown bool   `json:"shown"`
			Why   string `json:"why"`
		} `json:"components"`
	}
	if err := c.call(ctx, "GET", "/api/admin/status-page", nil, &s); err != nil {
		return err
	}
	if c.JSON {
		return c.emit(s)
	}
	on := c.paint(cGreen, "on")
	if !s.Enabled {
		on = c.paint(cDim, "off")
	}
	c.printf("Status page: %s · checks every %d min · public after %d min and 3 failed checks\n", on, s.Check, s.Outage)
	rows := [][]string{}
	for _, x := range s.Components {
		shown := "shown"
		if !x.Shown {
			shown = c.paint(cDim, "hidden")
		}
		rows = append(rows, []string{x.Team, x.Name, c.pubState(x.State), x.Last + whyText(x.Why), shown})
	}
	if len(rows) > 0 {
		c.printf("\n")
		c.table([]string{"COMPONENT", "PUBLIC NAME", "PUBLIC STATE", "LAST CHECK", "PAGE"}, rows)
	}
	return nil
}

func whyText(w string) string {
	if w == "" {
		return ""
	}
	return " (" + strings.ReplaceAll(w, "_", " ") + ")"
}

func (c *Ctl) pubState(s string) string {
	switch s {
	case "ok":
		return c.paint(cGreen, "operational")
	case "degraded":
		return c.paint(cYellow, "partly unavailable")
	case "outage":
		return c.paint(cRed, "outage")
	case "maintenance":
		return c.paint(cBlue, "maintenance")
	}
	return s
}

// ---- doctor (the panel's part) ---------------------------------------------------

func (c *Ctl) doctor(ctx context.Context) error {
	type issue struct {
		Level  string            `json:"level"`
		Key    string            `json:"key"`
		Args   map[string]string `json:"args"`
		Link   string            `json:"link"`
		Server string            `json:"server"`
	}
	var h struct {
		Servers []struct {
			Name   string  `json:"name"`
			Status string  `json:"status"`
			Issues []issue `json:"issues"`
		} `json:"servers"`
		Issues []issue `json:"issues"`
	}
	err := c.call(ctx, "GET", "/api/admin/health", nil, &h)
	if err != nil {
		return err
	}
	var inc struct {
		Stats struct {
			Open     int `json:"open"`
			Critical int `json:"critical"`
		} `json:"stats"`
	}
	incErr := c.call(ctx, "GET", "/api/admin/ops-incidents", nil, &inc)
	if c.JSON {
		return c.emit(map[string]any{"health": h, "incidents": inc.Stats})
	}
	failed := 0
	mark := func(ok bool, warn bool) string {
		switch {
		case ok:
			return c.paint(cGreen, "ok  ")
		case warn:
			return c.paint(cYellow, "warn")
		}
		failed++
		return c.paint(cRed, "FAIL")
	}
	c.printf("  %s the panel answers its API\n", mark(true, false))
	for _, sv := range h.Servers {
		h.Issues = append(h.Issues, sv.Issues...)
	}
	if len(h.Issues) == 0 {
		c.printf("  %s no problems on the panel's health page\n", mark(true, false))
	}
	for _, i := range h.Issues {
		what := strings.TrimPrefix(i.Key, "admin.issue_")
		if i.Server != "" {
			what = i.Server + ": " + what
		}
		for k, v := range i.Args {
			if k != "server" && k != "name" {
				what += " " + k + "=" + v
			} else if k == "name" {
				what += " (" + v + ")"
			}
		}
		c.printf("  %s %s – see the panel: %s\n", mark(false, i.Level != "critical"), strings.ReplaceAll(what, "_", " "), i.Link)
	}
	if incErr != nil {
		c.printf("  %s the open incidents cannot be read: %v\n", mark(false, false), incErr)
	} else if inc.Stats.Open > 0 {
		c.printf("  %s %d open incident(s), %d critical – Monitor › Incidents\n", mark(false, inc.Stats.Critical == 0), inc.Stats.Open, inc.Stats.Critical)
	} else {
		c.printf("  %s no open incidents\n", mark(true, false))
	}
	if failed > 0 {
		return errors.New("the panel reports problems (marked FAIL above)")
	}
	return nil
}

func (c *Ctl) ago(t time.Time) string {
	d := c.Now().Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
