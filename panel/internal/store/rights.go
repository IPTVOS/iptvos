package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// Reseller rights (K-244): a reseller group carries them, an account may
// override single rights (only the keys set), and no account gets more than
// the account above it (EffectiveRights).

// Rights are the rights of a reseller group (stored as JSONB) or the
// override of an account (only some keys).
type Rights struct {
	CreateSubs bool  `json:"create_subs"` // may create sub-resellers
	SubGroups  []int `json:"sub_groups"`  // the groups it may create them in
	Packages   []int `json:"packages"`    // the packages it may sell (empty = all)
	// Test lines (nil = the panel's default, Settings › General; per day 0 =
	// none, max active 0 = no cap).
	TrialsPerDay    *int `json:"trials_per_day"`
	TrialsMaxActive *int `json:"trials_max_active"`
	Brand           bool `json:"brand"`        // own brand and domain
	API             bool `json:"api"`          // API keys
	DeleteLines     bool `json:"delete_lines"` // may delete its lines
	// Require2FA: a second factor is needed to use the panel (no key: no).
	Require2FA bool `json:"require_2fa"`
	// SeePasswords, EditRestrictions (no key: yes, as before these existed):
	// may read line passwords; may change a line's countries, apps,
	// addresses, ISP lock and VPN exemption.
	SeePasswords     *bool `json:"see_passwords"`
	EditRestrictions *bool `json:"edit_restrictions"`
	// TrialMinCredits: the balance an account needs to make test lines.
	TrialMinCredits credit.Amount `json:"trial_min_credits"`
	// SubFee: what creating a sub-reseller costs the account, once.
	SubFee credit.Amount `json:"sub_fee"`
	// Cards: may write the renewal reminder's text and address that its
	// lines see over the picture (no key: no).
	Cards bool `json:"cards"`
}

// RightKeys are the keys of Rights (an override uses only these).
var RightKeys = []string{"create_subs", "sub_groups", "packages", "trials_per_day", "trials_max_active", "brand", "api", "delete_lines",
	"require_2fa", "see_passwords", "edit_restrictions", "trial_min_credits", "sub_fee", "cards"}

// Effective are the rights an account actually has.
type Effective struct {
	CreateSubs bool  `json:"create_subs"`
	SubGroups  []int `json:"sub_groups"`
	// AllPackages: every package; else only Packages (may be empty: none).
	AllPackages     bool  `json:"all_packages"`
	Packages        []int `json:"packages"`
	TrialsPerDay    int   `json:"trials_per_day"`
	TrialsMaxActive int   `json:"trials_max_active"` // 0 = no cap
	Brand           bool  `json:"brand"`
	API             bool  `json:"api"`
	DeleteLines     bool  `json:"delete_lines"`
	// A limit rather than a permission: it holds when the account or any
	// account above it has it.
	Require2FA       bool `json:"require_2fa"`
	SeePasswords     bool `json:"see_passwords"`
	EditRestrictions bool `json:"edit_restrictions"`
	// The higher of its own and those of the accounts above (0 = none).
	TrialMinCredits credit.Amount `json:"trial_min_credits"`
	SubFee          credit.Amount `json:"sub_fee"`
	Cards           bool          `json:"cards"`
}

// AllRights is what a team account (and the API token) may do.
func AllRights(d TrialDefaults) Effective {
	return Effective{CreateSubs: true, SubGroups: []int{}, AllPackages: true, Packages: []int{},
		TrialsPerDay: d.PerDay, TrialsMaxActive: d.MaxActive, Brand: true, API: true, DeleteLines: true,
		SeePasswords: true, EditRestrictions: true, Cards: true}
}

// MayPackage reports whether the rights allow selling package id.
func (e Effective) MayPackage(id int) bool { return e.AllPackages || slices.Contains(e.Packages, id) }

// MaySubGroup reports whether the account may create sub-resellers in group id.
func (e Effective) MaySubGroup(id int) bool { return e.CreateSubs && slices.Contains(e.SubGroups, id) }

// TrialDefaults are the panel's default test line limits (Settings).
type TrialDefaults struct{ PerDay, MaxActive int }

// RightsLevel is one account on the way down the tree: its group's rights
// and its own override.
type RightsLevel struct {
	Group    map[string]json.RawMessage
	Override map[string]json.RawMessage
	// Team: the keys of Override the panel's team set (FloorKeys only).
	Team []string
}

// FloorKeys are the rights that bind an account: the group's value is the
// least, whoever manages the account may ask for more, and only the team
// sets less (RightsLevel.Team).
var FloorKeys = []string{"require_2fa", "trial_min_credits", "sub_fee"}

// ResolveRights computes the effective rights of the last account of chain
// (the accounts from the top of its tree down to it): at each level the
// override, else the group's value, and never more than the level above
// (packages intersected, numbers capped, yes/no AND-ed).
func ResolveRights(chain []RightsLevel, d TrialDefaults) Effective {
	var out Effective
	for i, l := range chain {
		own := l.rights().effective(d)
		if i == 0 {
			out = own
			continue
		}
		out = capRights(own, out)
	}
	if len(chain) == 0 {
		out = Effective{SubGroups: []int{}, Packages: []int{}} // nothing
	}
	if !out.CreateSubs {
		out.SubGroups = []int{}
	}
	return out
}

func (l RightsLevel) rights() Rights {
	merged := map[string]json.RawMessage{}
	for k, v := range l.Group {
		merged[k] = v
	}
	for k, v := range l.Override {
		merged[k] = v
	}
	read := func(m map[string]json.RawMessage) Rights {
		var r Rights
		for k, v := range m { // key by key: one bad value does not lose the others
			b, _ := json.Marshal(map[string]json.RawMessage{k: v})
			_ = json.Unmarshal(b, &r)
		}
		return r
	}
	r := read(merged)
	// what binds the group binds the account, unless the team said otherwise
	g := read(l.Group)
	if !slices.Contains(l.Team, "require_2fa") {
		r.Require2FA = r.Require2FA || g.Require2FA
	}
	if !slices.Contains(l.Team, "trial_min_credits") {
		r.TrialMinCredits = max(r.TrialMinCredits, g.TrialMinCredits)
	}
	if !slices.Contains(l.Team, "sub_fee") {
		r.SubFee = max(r.SubFee, g.SubFee)
	}
	return r
}

// TeamKeys are the floor keys of the override next that count as set by the
// team: all of them when the team saves it; when another account saves it,
// those the team had set (was) that it left as they were in the override
// before (old).
func TeamKeys(next, old map[string]json.RawMessage, was []string, byTeam bool) []string {
	out := []string{}
	for _, k := range FloorKeys {
		v, ok := next[k]
		if !ok {
			continue
		}
		if byTeam || (slices.Contains(was, k) && bytes.Equal(bytes.TrimSpace(v), bytes.TrimSpace(old[k]))) {
			out = append(out, k)
		}
	}
	return out
}

func (r Rights) effective(d TrialDefaults) Effective {
	e := Effective{CreateSubs: r.CreateSubs, SubGroups: slices.Clone(r.SubGroups), AllPackages: len(r.Packages) == 0,
		Packages: slices.Clone(r.Packages), TrialsPerDay: d.PerDay, TrialsMaxActive: d.MaxActive,
		Brand: r.Brand, API: r.API, DeleteLines: r.DeleteLines,
		Require2FA: r.Require2FA, SeePasswords: r.SeePasswords == nil || *r.SeePasswords,
		EditRestrictions: r.EditRestrictions == nil || *r.EditRestrictions,
		TrialMinCredits:  r.TrialMinCredits, SubFee: r.SubFee, Cards: r.Cards}
	if e.SubGroups == nil {
		e.SubGroups = []int{}
	}
	if e.AllPackages {
		e.Packages = []int{}
	}
	if r.TrialsPerDay != nil {
		e.TrialsPerDay = *r.TrialsPerDay
	}
	if r.TrialsMaxActive != nil {
		e.TrialsMaxActive = *r.TrialsMaxActive
	}
	return e
}

// capRights limits own to what the account above (up) has.
func capRights(own, up Effective) Effective {
	own.CreateSubs = own.CreateSubs && up.CreateSubs
	own.Brand = own.Brand && up.Brand
	own.API = own.API && up.API
	own.DeleteLines = own.DeleteLines && up.DeleteLines
	own.Cards = own.Cards && up.Cards
	own.SeePasswords = own.SeePasswords && up.SeePasswords
	own.EditRestrictions = own.EditRestrictions && up.EditRestrictions
	// what binds the account above binds the accounts below it
	own.Require2FA = own.Require2FA || up.Require2FA
	own.TrialMinCredits = max(own.TrialMinCredits, up.TrialMinCredits)
	own.SubFee = max(own.SubFee, up.SubFee)
	switch {
	case up.AllPackages:
	case own.AllPackages:
		own.AllPackages, own.Packages = false, slices.Clone(up.Packages)
	default:
		keep := []int{}
		for _, id := range own.Packages {
			if slices.Contains(up.Packages, id) {
				keep = append(keep, id)
			}
		}
		own.Packages = keep
	}
	own.TrialsPerDay = min(own.TrialsPerDay, up.TrialsPerDay)
	switch { // 0 = no cap
	case up.TrialsMaxActive == 0:
	case own.TrialsMaxActive == 0:
		own.TrialsMaxActive = up.TrialsMaxActive
	default:
		own.TrialsMaxActive = min(own.TrialsMaxActive, up.TrialsMaxActive)
	}
	return own
}

// CheckRights validates rights (a group's, all keys; an override's, partial
// is true): known keys, values of the right type and range. Returns a
// message for the caller or "".
func CheckRights(in map[string]json.RawMessage, partial bool) string {
	for k, v := range in {
		if !slices.Contains(RightKeys, k) {
			return "unknown permission " + k
		}
		var err error
		switch k {
		case "create_subs", "brand", "api", "delete_lines", "require_2fa", "see_passwords", "edit_restrictions", "cards":
			var b bool
			err = strictJSON(v, &b)
		case "sub_groups", "packages":
			var ids []int
			if err = strictJSON(v, &ids); err == nil {
				for _, id := range ids {
					if id <= 0 {
						err = fmt.Errorf("bad id")
					}
				}
			}
		case "trials_per_day", "trials_max_active":
			var n *int
			if err = strictJSON(v, &n); err == nil && n != nil && (*n < 0 || (k == "trials_per_day" && *n > 1000) || *n > 10000) {
				err = fmt.Errorf("range")
			}
		case "trial_min_credits", "sub_fee":
			var c credit.Amount
			if err = strictJSON(v, &c); err == nil && (c < 0 || c > credit.Whole(1_000_000)) {
				err = fmt.Errorf("range")
			}
		}
		if err != nil {
			return k + ": invalid value"
		}
	}
	return ""
}

func strictJSON(v json.RawMessage, into any) error {
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		switch into.(type) {
		case **int:
			return nil
		}
		return fmt.Errorf("null")
	}
	return json.Unmarshal(v, into)
}
