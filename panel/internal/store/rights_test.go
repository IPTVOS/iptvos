package store

import (
	"encoding/json"
	"reflect"
	"testing"
)

func raw(t *testing.T, m map[string]any) map[string]json.RawMessage {
	t.Helper()
	out := map[string]json.RawMessage{}
	for k, v := range m {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		out[k] = b
	}
	return out
}

// TestResolveRights: an override wins over the group, null trial limits
// are the panel's defaults, and no account gets more than the one above it.
func TestResolveRights(t *testing.T) {
	d := TrialDefaults{PerDay: 5, MaxActive: 20}
	master := raw(t, map[string]any{"create_subs": true, "sub_groups": []int{2}, "packages": []int{}, "trials_per_day": nil,
		"trials_max_active": nil, "brand": true, "api": true, "delete_lines": true})
	reseller := raw(t, map[string]any{"create_subs": true, "sub_groups": []int{3}, "packages": []int{}, "brand": true, "api": true, "delete_lines": true})
	sub := raw(t, map[string]any{"create_subs": false, "sub_groups": []int{}, "packages": []int{}, "brand": false, "api": false, "delete_lines": true})

	// the top: its group, with the defaults
	got := ResolveRights([]RightsLevel{{Group: master}}, d)
	want := Effective{CreateSubs: true, SubGroups: []int{2}, AllPackages: true, Packages: []int{}, TrialsPerDay: 5, TrialsMaxActive: 20,
		Brand: true, API: true, DeleteLines: true, SeePasswords: true, EditRestrictions: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("top %+v", got)
	}

	// an override on the top: some packages, fewer test lines, no API
	top := RightsLevel{Group: master, Override: raw(t, map[string]any{"packages": []int{1, 2, 3}, "trials_per_day": 2, "api": false})}
	// below it: a reseller that overrides more than the top has
	mid := RightsLevel{Group: reseller, Override: raw(t, map[string]any{"packages": []int{2, 3, 4}, "trials_per_day": 9, "trials_max_active": 0, "api": true})}
	got = ResolveRights([]RightsLevel{top, mid}, d)
	want = Effective{CreateSubs: true, SubGroups: []int{3}, AllPackages: false, Packages: []int{2, 3}, TrialsPerDay: 2, TrialsMaxActive: 20,
		Brand: true, API: false, DeleteLines: true, SeePasswords: true, EditRestrictions: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mid %+v", got)
	}

	// a third level with all packages gets the middle's; brand off in its group;
	// an override cannot switch on what the group above lacks
	low := RightsLevel{Group: sub, Override: raw(t, map[string]any{"create_subs": true, "sub_groups": []int{3}, "trials_max_active": 3})}
	got = ResolveRights([]RightsLevel{top, mid, low}, d)
	want = Effective{CreateSubs: true, SubGroups: []int{3}, AllPackages: false, Packages: []int{2, 3}, TrialsPerDay: 2, TrialsMaxActive: 3,
		Brand: false, API: false, DeleteLines: true, SeePasswords: true, EditRestrictions: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("low %+v", got)
	}

	// a fourth level below an account without create_subs: none either, and no sub_groups
	noSubs := RightsLevel{Group: sub}
	fourth := RightsLevel{Group: reseller}
	got = ResolveRights([]RightsLevel{{Group: master}, noSubs, fourth}, d)
	if got.CreateSubs || len(got.SubGroups) != 0 || got.Brand || got.API || !got.DeleteLines {
		t.Fatalf("fourth %+v", got)
	}

	// disjoint package lists: none at all (not "all")
	a := RightsLevel{Group: master, Override: raw(t, map[string]any{"packages": []int{1}})}
	b := RightsLevel{Group: reseller, Override: raw(t, map[string]any{"packages": []int{2}})}
	got = ResolveRights([]RightsLevel{a, b}, d)
	if got.AllPackages || len(got.Packages) != 0 || got.MayPackage(1) || got.MayPackage(2) {
		t.Fatalf("disjoint %+v", got)
	}

	// trial line cap 0 means no cap: the lower one applies, either way round
	capTop := RightsLevel{Group: master, Override: raw(t, map[string]any{"trials_max_active": 0})}
	capMid := RightsLevel{Group: reseller, Override: raw(t, map[string]any{"trials_max_active": 4})}
	if got = ResolveRights([]RightsLevel{capTop, capMid}, d); got.TrialsMaxActive != 4 {
		t.Fatalf("cap below %d", got.TrialsMaxActive)
	}
	if got = ResolveRights([]RightsLevel{capMid, capTop}, d); got.TrialsMaxActive != 4 {
		t.Fatalf("cap above %d", got.TrialsMaxActive)
	}

	if got := ResolveRights(nil, d); got.CreateSubs || got.AllPackages || got.MayPackage(1) {
		t.Fatalf("empty chain %+v", got)
	}
}

func TestCheckRights(t *testing.T) {
	for _, c := range []struct {
		in map[string]any
		ok bool
	}{
		{map[string]any{}, true},
		{map[string]any{"brand": true, "packages": []int{1, 2}, "trials_per_day": nil, "trials_max_active": 0}, true},
		{map[string]any{"colour": true}, false},
		{map[string]any{"brand": "yes"}, false},
		{map[string]any{"brand": nil}, false},
		{map[string]any{"sub_groups": []int{0}}, false},
		{map[string]any{"trials_per_day": -1}, false},
		{map[string]any{"trials_per_day": 1001}, false},
		{map[string]any{"trials_max_active": 10001}, false},
	} {
		if msg := CheckRights(raw(t, c.in), true); (msg == "") != c.ok {
			t.Errorf("%v: %q", c.in, msg)
		}
	}
}

// TestResolveRightsMore: the rights of 2.1. A group that never heard of
// them leaves things as they were; down the tree a permission can only be
// lost, a duty only added, and of two amounts the higher one counts.
func TestResolveRightsMore(t *testing.T) {
	d := TrialDefaults{PerDay: 5, MaxActive: 20}
	old := raw(t, map[string]any{"create_subs": true, "sub_groups": []int{2}, "packages": []int{}})
	got := ResolveRights([]RightsLevel{{Group: old}}, d)
	if !got.SeePasswords || !got.EditRestrictions || got.Require2FA || got.TrialMinCredits != 0 || got.SubFee != 0 {
		t.Fatalf("a group from before: %+v", got)
	}
	strict := raw(t, map[string]any{"see_passwords": false, "edit_restrictions": false, "require_2fa": true, "trial_min_credits": 10, "sub_fee": 2.5})
	loose := raw(t, map[string]any{"see_passwords": true, "edit_restrictions": true, "require_2fa": false, "trial_min_credits": 3, "sub_fee": 1})
	for name, chain := range map[string][]RightsLevel{
		"strict above":                     {{Group: strict}, {Group: loose}},
		"strict below":                     {{Group: loose}, {Group: strict}},
		"an override below cannot undo it": {{Group: strict}, {Group: old, Override: loose}},
	} {
		got := ResolveRights(chain, d)
		if got.SeePasswords || got.EditRestrictions || !got.Require2FA || got.TrialMinCredits != 100 || got.SubFee != 25 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// an override on the account itself wins over its group for what it may
	// do; what binds the group stays, unless the team set the override
	got = ResolveRights([]RightsLevel{{Group: strict, Override: loose}}, d)
	if !got.SeePasswords || !got.EditRestrictions || !got.Require2FA || got.TrialMinCredits != 100 || got.SubFee != 25 {
		t.Errorf("own override: %+v", got)
	}
	got = ResolveRights([]RightsLevel{{Group: strict, Override: loose, Team: FloorKeys}}, d)
	if !got.SeePasswords || !got.EditRestrictions || got.Require2FA || got.TrialMinCredits != 30 || got.SubFee != 10 {
		t.Errorf("own override by the team: %+v", got)
	}
	got = ResolveRights([]RightsLevel{{Group: strict, Override: loose, Team: []string{"sub_fee"}}}, d)
	if !got.Require2FA || got.TrialMinCredits != 100 || got.SubFee != 10 {
		t.Errorf("one key by the team: %+v", got)
	}
	// more than the group asks is anybody's to set
	more := raw(t, map[string]any{"require_2fa": true, "trial_min_credits": 40, "sub_fee": 9})
	got = ResolveRights([]RightsLevel{{Group: loose, Override: more}}, d)
	if !got.Require2FA || got.TrialMinCredits != 400 || got.SubFee != 90 {
		t.Errorf("an override that asks for more: %+v", got)
	}
	// the team has every permission and owes nothing
	if a := AllRights(d); !a.SeePasswords || !a.EditRestrictions || a.Require2FA || a.TrialMinCredits != 0 || a.SubFee != 0 {
		t.Errorf("team: %+v", a)
	}
	for _, bad := range []map[string]any{{"sub_fee": -1}, {"trial_min_credits": 2000000}, {"sub_fee": 0.25}, {"require_2fa": "yes"}, {"see_passwords": 1}} {
		if CheckRights(raw(t, bad), false) == "" {
			t.Errorf("%v was accepted", bad)
		}
	}
	if msg := CheckRights(strict, false); msg != "" {
		t.Errorf("valid rights refused: %s", msg)
	}
}

// TestTeamKeys: which keys of a saved override count as the team's.
func TestTeamKeys(t *testing.T) {
	low := raw(t, map[string]any{"require_2fa": false, "sub_fee": 1, "brand": true})
	if got := TeamKeys(low, nil, nil, true); !reflect.DeepEqual(got, []string{"require_2fa", "sub_fee"}) {
		t.Errorf("saved by the team: %v", got)
	}
	if got := TeamKeys(low, nil, nil, false); len(got) != 0 {
		t.Errorf("saved by another account: %v", got)
	}
	// another account saves what the team had set: unchanged keys stay the team's
	next := raw(t, map[string]any{"require_2fa": false, "sub_fee": 2, "trial_min_credits": 0})
	if got := TeamKeys(next, low, []string{"require_2fa", "sub_fee"}, false); !reflect.DeepEqual(got, []string{"require_2fa"}) {
		t.Errorf("saved again by another account: %v", got)
	}
	// a key the team never set does not become the team's by having the same value
	if got := TeamKeys(low, low, nil, false); len(got) != 0 {
		t.Errorf("never the team's: %v", got)
	}
}

// TestOrderWithoutAccess: only the order of a new line loses its reference.
func TestOrderWithoutAccess(t *testing.T) {
	line := Order{Ref: "0123456789abcdefghijklmn", Kind: "line", CheckoutURL: "https://panel.example.com/shop/order/0123456789abcdefghijklmn", InvoiceID: "inv"}
	if got := line.WithoutAccess(); got.Ref != "01234567" || got.CheckoutURL != "" || got.InvoiceID != "" {
		t.Errorf("a new line: %+v", got)
	}
	if line.Ref != "0123456789abcdefghijklmn" {
		t.Error("the order itself changed")
	}
	for _, kind := range []string{"credits", "renew"} {
		o := Order{Ref: "0123456789abcdefghijklmn", Kind: kind, CheckoutURL: "https://pay.example.com/i/1", InvoiceID: "inv"}
		if got := o.WithoutAccess(); got.Ref != o.Ref || got.CheckoutURL != o.CheckoutURL || got.InvoiceID != o.InvoiceID {
			t.Errorf("%s: %+v", kind, got)
		}
	}
	if got := (Order{Ref: "abc", Kind: "line"}).WithoutAccess(); got.Ref != "abc" {
		t.Errorf("a short reference: %+v", got)
	}
}
