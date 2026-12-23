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
		Brand: true, API: true, DeleteLines: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("top %+v", got)
	}

	// an override on the top: some packages, fewer test lines, no API
	top := RightsLevel{Group: master, Override: raw(t, map[string]any{"packages": []int{1, 2, 3}, "trials_per_day": 2, "api": false})}
	// below it: a reseller that overrides more than the top has
	mid := RightsLevel{Group: reseller, Override: raw(t, map[string]any{"packages": []int{2, 3, 4}, "trials_per_day": 9, "trials_max_active": 0, "api": true})}
	got = ResolveRights([]RightsLevel{top, mid}, d)
	want = Effective{CreateSubs: true, SubGroups: []int{3}, AllPackages: false, Packages: []int{2, 3}, TrialsPerDay: 2, TrialsMaxActive: 20,
		Brand: true, API: false, DeleteLines: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mid %+v", got)
	}

	// a third level with all packages gets the middle's; brand off in its group;
	// an override cannot switch on what the group above lacks
	low := RightsLevel{Group: sub, Override: raw(t, map[string]any{"create_subs": true, "sub_groups": []int{3}, "trials_max_active": 3})}
	got = ResolveRights([]RightsLevel{top, mid, low}, d)
	want = Effective{CreateSubs: true, SubGroups: []int{3}, AllPackages: false, Packages: []int{2, 3}, TrialsPerDay: 2, TrialsMaxActive: 3,
		Brand: false, API: false, DeleteLines: true}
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
