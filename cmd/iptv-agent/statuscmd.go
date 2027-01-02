package main

// iptv-agent status -config /etc/iptvos/agent.json [-json] [-field NAME] [-channel ID]
//
// The running agent's state from its status listener (status.json), for
// the operator's `iptvos status|check|update|test` on a load balancer
// (lbinstall.sh, #186): a summary, one value (-field: version, link.state,
// link.main_version, link.decision, link.cert_not_after, viewers, channels,
// draining, previous.pid, previous.viewers: the process from before the last
// update while it still serves viewers, workers.follow: it moves to an
// installed worker program by itself) or one channel (-channel c12 or 12). Exit 3: the agent does not
// answer; 4: no such channel.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
)

func statusCmd(args []string) int {
	return runStatus(args, os.Stdout, os.Stderr)
}

func runStatus(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(errOut)
	cfgPath := fs.String("config", os.Getenv("IPTV_AGENT_CONFIG"), "agent config (JSON): its status listener")
	addr := fs.String("addr", "", "the status listener (instead of -config)")
	asJSON := fs.Bool("json", false, "the whole status.json")
	field := fs.String("field", "", "one value")
	ch := fs.String("channel", "", "one channel (c12 or 12)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *addr == "" {
		cfg, err := agent.LoadConfig(*cfgPath)
		if err != nil {
			fmt.Fprintln(errOut, "status: config:", err)
			return 2
		}
		*addr = cfg.Listen
	}
	if strings.HasPrefix(*addr, ":") {
		*addr = "127.0.0.1" + *addr
	}
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Get("http://" + *addr + "/status.json")
	if err != nil {
		fmt.Fprintln(errOut, "status: the agent does not answer on", *addr)
		return 3
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		fmt.Fprintln(errOut, "status: the agent answered", resp.Status)
		return 3
	}
	if *asJSON {
		_, _ = out.Write(raw)
		return 0
	}
	var st agent.StatusView
	if err := json.Unmarshal(raw, &st); err != nil {
		fmt.Fprintln(errOut, "status:", err)
		return 3
	}
	if *ch != "" {
		return printChannel(out, errOut, st, *ch)
	}
	if *field != "" {
		v, ok := statusField(st, *field)
		if !ok {
			fmt.Fprintln(errOut, "status: unknown field", *field)
			return 2
		}
		fmt.Fprintln(out, v)
		return 0
	}
	printStatus(out, st)
	return 0
}

func statusField(st agent.StatusView, f string) (string, bool) {
	l := st.Link
	if l == nil {
		l = &agent.LinkView{}
	}
	switch f {
	case "version":
		return l.Version, true
	case "link.state":
		return l.State, true
	case "link.main_version":
		return l.MainVersion, true
	case "link.decision":
		return l.Decision, true
	case "link.cert_not_after":
		if l.CertNotAfter == nil {
			return "", true
		}
		return l.CertNotAfter.UTC().Format(time.RFC3339), true
	case "viewers":
		return strconv.FormatInt(st.Viewers, 10), true
	case "channels":
		return strconv.Itoa(st.ChannelsRunning), true
	case "draining":
		return strconv.FormatBool(st.Draining), true
	case "workers.follow":
		return strconv.FormatBool(st.WorkersFollow), true
	case "previous.pid", "previous.viewers":
		switch {
		case st.Previous == nil && f == "previous.pid":
			return "", true
		case st.Previous == nil:
			return "0", true
		case f == "previous.pid":
			return strconv.Itoa(st.Previous.PID), true
		}
		return strconv.Itoa(st.Previous.Viewers), true
	}
	return "", false
}

func printStatus(out io.Writer, st agent.StatusView) {
	p := func(k, v string) { fmt.Fprintf(out, "  %-18s %s\n", k+":", v) }
	if l := st.Link; l != nil {
		p("Agent", orDash(l.Version))
		main := l.State
		if l.AwaySince != nil {
			main += " since " + l.AwaySince.Local().Format("2006-01-02 15:04:05")
		}
		if l.MainVersion != "" {
			main += " · panel " + l.MainVersion
			if l.Version != "" && l.Version != l.MainVersion {
				main += " (this agent differs: sudo iptvos update)"
			}
		}
		p("Main", main)
		p("Admission", l.Decision)
		p("Bridge", strconv.Itoa(int(l.BridgeSeconds))+" s without Main")
		if l.CertNotAfter != nil {
			p("Link certificate", "valid until "+l.CertNotAfter.Local().Format("2006-01-02")+fmt.Sprintf(" (%d days)", int(time.Until(*l.CertNotAfter).Hours()/24)))
		}
	}
	p("Viewers", strconv.FormatInt(st.Viewers, 10))
	p("Channels", strconv.Itoa(st.ChannelsRunning)+" running")
	if o := st.Previous; o != nil {
		p("Old process", fmt.Sprintf("pid %d still serves %d of them (until %s at the latest)", o.PID, o.Viewers, o.Until.Local().Format("15:04")))
	}
	if st.Draining {
		p("Draining", "yes: no new viewers (sudo iptvos drain off)")
	} else {
		p("Draining", "no")
	}
	p("Uptime", (time.Duration(st.UptimeSeconds) * time.Second).String())
}

func printChannel(out, errOut io.Writer, st agent.StatusView, id string) int {
	if !strings.HasPrefix(id, "c") {
		id = "c" + id
	}
	for _, c := range st.Channels {
		if c.ID != id {
			continue
		}
		state := "idle (starts with its first viewer)"
		if c.Running {
			state = "running"
		}
		fmt.Fprintf(out, "  %-12s %s\n", "Channel:", c.ID)
		fmt.Fprintf(out, "  %-12s %s · %d viewer(s)\n", "State:", state, c.Viewers)
		for i, s := range c.Sources {
			w := "standby"
			switch {
			case s.Active:
				w = "playing"
			case s.BreakerOpen:
				w = "failing (paused)"
			}
			line := fmt.Sprintf("source %d: %s (%s)", i+1, w, s.Address)
			if s.LastError != "" {
				line += " – " + s.LastError
			}
			fmt.Fprintf(out, "  %-12s %s\n", "", line)
		}
		if c.LastFailure != "" {
			fmt.Fprintf(out, "  %-12s %s\n", "Last error:", c.LastFailure)
		}
		return 0
	}
	fmt.Fprintf(errOut, "status: channel %s is not on this server (its list comes from the panel)\n", id)
	return 4
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}
