package xuiimport

import (
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Resellers (PR 5 of the plan). XUI's admin accounts do not move; a reseller
// keeps its user name, e-mail, credits, DNS and notes. Its password cannot
// move (XUI keeps a one-way hash): the account gets an unusable one and the
// operator sends it an invitation from the Resellers page.

// resellerMoves: the XUI accounts that move as resellers, by id.
func resellerMoves(p *Panel) map[int]Member {
	groups := map[int]Group{}
	for _, g := range p.Groups {
		groups[g.ID] = g
	}
	out := map[int]Member{}
	for _, m := range p.Members {
		if groups[m.GroupID].Admin || !resellerNameRe.MatchString(m.Username) {
			continue
		}
		out[m.ID] = m
	}
	return out
}

// tier: levels from the top reseller down to m (1 = no reseller above), and
// m's parent as it moves: its owner when that moves too. The tree keeps its
// depth (the panel has no limit); without an XUI reseller group the depth
// picks a preset group (store).
func tier(m Member, moves map[int]Member) (depth, parent int) {
	var chain []int // m's owners that move, nearest first
	seen := map[int]bool{m.ID: true}
	for id := m.OwnerID; id > 0 && !seen[id]; {
		o, ok := moves[id]
		if !ok {
			break
		}
		seen[id] = true
		chain = append(chain, id)
		id = o.OwnerID
	}
	if len(chain) == 0 {
		return 1, 0
	}
	return len(chain) + 1, chain[0]
}

// resellerGroups: XUI's member groups of resellers (is_reseller, not
// is_admin), by id.
func resellerGroups(p *Panel) map[int]Group {
	out := map[int]Group{}
	for _, g := range p.Groups {
		if g.Reseller && !g.Admin {
			out[g.ID] = g
		}
	}
	return out
}

// groupsOf: the XUI reseller groups of the resellers that move, with their
// permissions as the panel keeps them: sub-resellers (create_sub_resellers;
// in the groups XUI's sub-resellers of its accounts are in), test lines a
// day (total_allowed_gen_trials), deleting lines (delete_users), the
// packages XUI lets the group sell (users_packages.groups), an own brand
// when one of its resellers has a DNS in XUI or it may create sub-resellers,
// the API when it may create sub-resellers (XUI has neither switch).
func groupsOf(p *Panel, rs []store.XUIReseller) []store.XUIResellerGroup {
	xg := resellerGroups(p)
	byXUI := map[int]store.XUIReseller{}
	for _, r := range rs {
		byXUI[r.XUIID] = r
	}
	used := map[int]bool{}
	subs := map[int]map[int]bool{} // group → groups of its accounts' sub-resellers
	dns := map[int]bool{}
	for _, r := range rs {
		if r.GroupXUIID == 0 {
			continue
		}
		used[r.GroupXUIID] = true
		if r.DNS != "" || r.DNSInvalid {
			dns[r.GroupXUIID] = true
		}
		if pg := byXUI[r.ParentXUIID].GroupXUIID; r.ParentXUIID > 0 && pg > 0 {
			if subs[pg] == nil {
				subs[pg] = map[int]bool{}
			}
			subs[pg][r.GroupXUIID] = true
		}
	}
	var out []store.XUIResellerGroup
	for id := range used {
		g := xg[id]
		x := store.XUIResellerGroup{XUIID: g.ID, Name: name(g.Name, "XUI group", g.ID), CreateSubs: g.SubResell,
			DeleteLines: g.DeleteUser, Brand: g.SubResell || dns[id], API: g.SubResell}
		if r := []rune(x.Name); len(r) > 60 { // the panel's limit for a group name
			x.Name = strings.TrimSpace(string(r[:60]))
		}
		if g.TrialsSet {
			n := max(g.TrialsMax, 0)
			x.TrialsPerDay = &n
		}
		if g.SubResell {
			for s := range subs[id] {
				x.SubGroups = append(x.SubGroups, s)
			}
			sort.Ints(x.SubGroups)
		}
		for _, pk := range p.Packages {
			if !pk.Addon && slices.Contains(pk.Groups, id) {
				x.Packages = append(x.Packages, pk.ID)
			}
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].XUIID < out[j].XUIID })
	return out
}

// resellers: the XUI resellers that move, parents before their accounts.
func resellers(p *Panel) []store.XUIReseller {
	moves := resellerMoves(p)
	xg := resellerGroups(p)
	lines := map[int][]int64{}
	for _, l := range p.Lines {
		if l.MemberID > 0 {
			lines[l.MemberID] = append(lines[l.MemberID], int64(l.ID))
		}
	}
	var out []store.XUIReseller
	for _, m := range moves {
		depth, parent := tier(m, moves)
		r := store.XUIReseller{
			XUIID: m.ID, Username: m.Username, Email: strings.ToLower(strings.TrimSpace(m.Email)), ParentXUIID: parent, Depth: depth,
			Credits: credits(m.Credits), Enabled: m.Enabled, DNS: dnsURL(m.DNS), Lines: lines[m.ID], Registered: m.Registered,
			Notes: cut(strings.TrimSpace(m.Notes), "Imported from XUI (reseller "+strconv.Itoa(m.ID)+")."),
		}
		if _, ok := xg[m.GroupID]; ok {
			r.GroupXUIID = m.GroupID
		}
		r.DNSInvalid = r.DNS == "" && strings.TrimSpace(m.DNS) != ""
		if !emailOK(r.Email) {
			r.Email = ""
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].XUIID < out[j].XUIID
	})
	// an e-mail address the backup has twice: the first account keeps it
	seen := map[string]bool{}
	for i := range out {
		if e := out[i].Email; e != "" {
			if seen[e] {
				out[i].Email = ""
			}
			seen[e] = true
		}
	}
	return out
}

// credits is an XUI balance as IPTV OS keeps it: one decimal place
// (rounded, internal/credit), none below zero, at most credit.Max.
func credits(f float64) credit.Amount {
	if math.IsNaN(f) || f <= 0 {
		return 0
	}
	return min(credit.FromFloat(min(f, credit.Max.Float())), credit.Max)
}

// dnsURL is XUI's reseller DNS as IPTV OS takes it (scheme://host[:port]),
// or "" when it is not one. XUI often keeps a bare host name.
func dnsURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// emailOK: an address the panel takes for an account (adminauth validEmail).
func emailOK(e string) bool {
	at := strings.LastIndex(e, "@")
	return at > 0 && at < len(e)-3 && strings.Contains(e[at:], ".") && len(e) <= 254 && !strings.ContainsAny(e, " <>")
}
