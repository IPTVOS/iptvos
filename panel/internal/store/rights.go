package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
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
}

// RightKeys are the keys of Rights (an override uses only these).
var RightKeys = []string{"create_subs", "sub_groups", "packages", "trials_per_day", "trials_max_active", "brand", "api", "delete_lines"}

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
}

// AllRights is what a team account (and the API token) may do.
func AllRights(d TrialDefaults) Effective {
	return Effective{CreateSubs: true, SubGroups: []int{}, AllPackages: true, Packages: []int{},
		TrialsPerDay: d.PerDay, TrialsMaxActive: d.MaxActive, Brand: true, API: true, DeleteLines: true}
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
}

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
	var r Rights
	for k, v := range merged { // key by key: one bad value does not lose the others
		b, _ := json.Marshal(map[string]json.RawMessage{k: v})
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func (r Rights) effective(d TrialDefaults) Effective {
	e := Effective{CreateSubs: r.CreateSubs, SubGroups: slices.Clone(r.SubGroups), AllPackages: len(r.Packages) == 0,
		Packages: slices.Clone(r.Packages), TrialsPerDay: d.PerDay, TrialsMaxActive: d.MaxActive,
		Brand: r.Brand, API: r.API, DeleteLines: r.DeleteLines}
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
		case "create_subs", "brand", "api", "delete_lines":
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
