package xuiimport

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Packages and lines (PR 4 of the plan). Lines keep their login; the
// panel's rules for a line's login apply (admin createLine).

var lineNameRe = regexp.MustCompile(`^[a-zA-Z0-9_.@-]{1,64}$`)

// validLogin: the panel takes this user name and password for a line.
func validLogin(user, pass string) bool {
	return lineNameRe.MatchString(user) && auth.ValidLinePassword(pass)
}

// days is an XUI duration in days (owner's decision: a month is 30 days, a year 365).
func days(n int, unit string) int {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "hours", "hour":
		return max((n+23)/24, 1)
	case "months", "month":
		return n * 30
	case "years", "year":
		return n * 365
	}
	return n
}

// hours is an XUI trial duration in hours, within the panel's 1-720.
func hours(n int, unit string) int {
	h := n
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "days", "day":
		h = n * 24
	case "months", "month":
		h = n * 30 * 24
	case "years", "year":
		h = n * 365 * 24
	}
	return min(max(h, 1), 720)
}

// packages: an XUI package's official variant, and its trial variant as a
// second package. Add-ons do not move.
func packages(p *Panel) []store.XUIPackage {
	var out []store.XUIPackage
	for _, pk := range p.Packages {
		if pk.Addon {
			continue
		}
		nm := name(pk.Name, "XUI package", pk.ID)
		if pk.Official || !pk.Trial {
			out = append(out, store.XUIPackage{
				XUIID: pk.ID, Name: nm, DurationDays: max(days(pk.OfficialDuration, pk.OfficialUnit), 1),
				Credits: credits(pk.OfficialCredits), MaxConnections: pk.MaxConnections, Enabled: pk.Official, Bouquets: pk.Bouquets,
			})
		}
		if pk.Trial {
			tn := nm
			if pk.Official || !pk.Trial {
				tn = name(nm+" Trial", "XUI package", pk.ID)
			}
			h := hours(pk.TrialDuration, pk.TrialUnit)
			out = append(out, store.XUIPackage{
				XUIID: pk.ID, Trial: true, Name: tn, DurationDays: max((h+23)/24, 1), TrialHours: h,
				Credits: credits(pk.TrialCredits), MaxConnections: pk.MaxConnections, Enabled: true, Bouquets: pk.Bouquets,
			})
		}
	}
	return out
}

// uaRule: a user agent the panel takes.
func uaRule(v string) (string, bool) { return v, len(v) <= 100 }

// lineMoves says which lines do not move and why (a skip code), and gives
// each MAG line that moves its box: the first of its devices whose MAC no
// earlier device of a line that can move has. The analysis and the import
// share it, so both count the same lines.
func lineMoves(p *Panel) (skips map[int]string, boxes map[int]MagDevice) {
	bqs := map[int]bool{}
	for _, b := range p.Bouquets {
		bqs[b.ID] = true
	}
	// every entry left out: an empty list would allow every IP or user agent
	allGone := func(in []string, f func(string) (string, bool)) bool {
		out, dropped := rules(in, f)
		return dropped && len(out) == 0
	}
	pre := map[int]string{} // what a line does not pass on its own
	for _, l := range p.Lines {
		switch {
		case !validLogin(l.Username, l.Password):
			pre[l.ID] = "lines.bad_login"
		case !anyOf(l.Bouquets, bqs):
			pre[l.ID] = "lines.no_bouquets" // no bouquet here would mean every channel
		case allGone(l.AllowedIPs, ipRule) || allGone(l.AllowedUAs, uaRule):
			pre[l.ID] = "lines.rules_invalid"
		}
	}
	// boxes: only for lines that can move, so a skipped line takes no MAC; a
	// restream line is not a MAG line
	restream := map[int]bool{}
	for _, l := range p.Lines {
		restream[l.ID] = l.Restreamer
	}
	magLines := map[int]bool{} // lines with a MAG device, whatever is_mag says
	boxes = map[int]MagDevice{}
	macs := map[string]bool{}
	for _, d := range p.MagDevices {
		magLines[d.LineID] = true
		mac := normMAC(d.MAC)
		if _, skip := pre[d.LineID]; skip || restream[d.LineID] || mac == "" || macs[mac] {
			continue
		}
		if _, ok := boxes[d.LineID]; ok {
			continue // a MAG line is one box here
		}
		macs[mac] = true
		d.MAC = mac
		boxes[d.LineID] = d
	}
	skips = map[int]string{}
	names := map[string]bool{}
	for _, l := range p.Lines {
		_, hasBox := boxes[l.ID]
		switch {
		case pre[l.ID] == "lines.bad_login":
			skips[l.ID] = pre[l.ID]
		case names[l.Username]: // the name of a line that moves
			skips[l.ID] = "lines.duplicate"
		case pre[l.ID] != "":
			skips[l.ID] = pre[l.ID]
		case (l.MAG || magLines[l.ID]) && !l.Restreamer && !hasBox:
			skips[l.ID] = "lines.mag_no_box" // as a normal line it would play outside a MAG box
		default:
			names[l.Username] = true // the first line of a name that moves
			continue
		}
		delete(boxes, l.ID)
	}
	return skips, boxes
}

// lines: the lines the analysis counts as moving, with their MAG box.
func lines(p *Panel, seal func(string) string) []store.XUILine {
	groups := map[int]Group{}
	for _, g := range p.Groups {
		groups[g.ID] = g
	}
	members := map[int]Member{}
	for _, m := range p.Members {
		members[m.ID] = m
	}
	skips, box := lineMoves(p)
	extra := map[int][]string{} // further boxes of a MAG line: it has one here
	for _, d := range p.MagDevices {
		if mac := normMAC(d.MAC); mac != "" && box[d.LineID].MAC != "" && box[d.LineID].MAC != mac && !slices.Contains(extra[d.LineID], mac) {
			extra[d.LineID] = append(extra[d.LineID], mac)
		}
	}
	var out []store.XUILine
	for _, l := range p.Lines {
		if _, skip := skips[l.ID]; skip {
			continue
		}
		x := store.XUILine{
			XUIID: int64(l.ID), Username: l.Username, Password: l.Password, Status: "active",
			MaxConnections: l.MaxConnections, Trial: l.Trial, Bouquets: l.Bouquets, PackageXUIID: l.PackageID,
			Kind: "line", ISPLock: l.ISPLock,
			ISPASN: asn(l.ASNumber), ISPName: clean(l.ISPDesc),
			ResellerLine: l.MemberID > 0 && isReseller(members[l.MemberID], groups),
		}
		if x.ResellerLine {
			x.MemberXUIID = l.MemberID
		}
		var d1, d2 bool
		x.AllowedIPs, d1 = rules(l.AllowedIPs, ipRule)
		x.AllowedUAs, d2 = rules(l.AllowedUAs, uaRule)
		x.RulesDropped = d1 || d2
		x.SettingsDropped = droppedSettings(l)
		x.ExtraBoxes = extra[l.ID]
		x.Notes, x.AdminNotes = notes(l, x)
		switch {
		case !l.AdminEnabled:
			x.Status = "banned"
		case !l.Enabled:
			x.Status = "disabled"
		}
		if l.ExpDate > 0 {
			t := time.Unix(l.ExpDate, 0).UTC()
			x.ExpDate = &t
		}
		if l.CreatedAt > 0 {
			t := time.Unix(l.CreatedAt, 0).UTC()
			x.CreatedAt = &t
		}
		if l.Restreamer {
			x.Kind = "restream"
		}
		if d, ok := box[l.ID]; ok {
			x.Kind, x.MAC, x.MACModel = "mag", d.MAC, clean(d.STBType)
		}
		if seal != nil {
			x.PasswordEnc = seal(l.Password)
		}
		out = append(out, x)
	}
	return out
}

// notes splits XUI's notes of a line: the reseller's notes and the contact
// go to the line's notes (its owner sees them), XUI's admin notes and the
// import line to the admin notes (the team only), with what x leaves out.
func notes(l Line, x store.XUILine) (notes, admin string) {
	notes = strings.TrimSpace(l.ResellerNotes)
	if c := strings.TrimSpace(l.Contact); c != "" {
		notes = strings.TrimSpace(notes + "\nContact: " + c)
	}
	imp := "Imported from XUI (line " + strconv.Itoa(l.ID) + ")."
	if x.RulesDropped {
		imp += " Allowed IPs or user agents the panel does not take were left out."
	}
	if len(x.SettingsDropped) > 0 {
		imp += " Not taken over: " + strings.Join(x.SettingsDropped, ", ") + "."
	}
	if len(x.ExtraBoxes) > 0 {
		imp += " Further MAG boxes not taken over: " + strings.Join(x.ExtraBoxes[:min(len(x.ExtraBoxes), 20)], ", ") + "."
	}
	return cut(notes, ""), cut(strings.TrimSpace(l.AdminNotes), imp)
}

// outputNames: XUI's output formats (see restrictsOutputs).
var outputNames = map[int]string{1: "ts", 2: "m3u8", 3: "rtmp"}

// droppedSettings are the settings of an XUI line the panel does not have.
func droppedSettings(l Line) (out []string) {
	if l.ForcedCountry != "" {
		out = append(out, "forced country "+clean(l.ForcedCountry))
	}
	if l.ForceServerID > 0 {
		out = append(out, "forced server "+strconv.Itoa(l.ForceServerID))
	}
	if l.BypassUA {
		out = append(out, "user-agent bypass")
	}
	if restrictsOutputs(l.AllowedOutputs) {
		var ids []string
		for _, o := range l.AllowedOutputs {
			if n := outputNames[o]; n != "" {
				ids = append(ids, n)
			} else {
				ids = append(ids, "#"+strconv.Itoa(o))
			}
		}
		out = append(out, "outputs only "+strings.Join(ids, "/"))
	}
	return out
}

// cut joins text and tail (on its own line) within 2000 characters; the
// tail is kept whole, text is cut.
func cut(text, tail string) string {
	if text == "" {
		return tail
	}
	if tail != "" {
		tail = "\n" + tail
	}
	r := []rune(text)
	if room := 2000 - len([]rune(tail)); len(r) > room {
		r = r[:room]
	}
	return string(r) + tail
}

// asn reads "AS12345" or "12345".
func asn(s string) int64 {
	s = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(s)), "AS")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 4294967295 {
		return 0
	}
	return n
}

// maxRules: entries per allowed-IP or user-agent list (admin Restrictions).
const maxRules = 50

// rules normalises a list as the panel takes it; dropped says an entry was
// left out (invalid, or past maxRules).
func rules(in []string, f func(string) (string, bool)) (out []string, dropped bool) {
	out = []string{}
	seen := map[string]bool{}
	for _, v := range in {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		n, ok := f(v)
		if !ok || len(out) >= maxRules {
			dropped = true
			continue
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out, dropped
}

func ipRule(v string) (string, bool) {
	if p, err := netip.ParsePrefix(v); err == nil {
		return p.Masked().String(), true
	}
	a, err := netip.ParseAddr(v)
	return a.Unmap().String(), err == nil
}
