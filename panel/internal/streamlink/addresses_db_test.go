package streamlink

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// addrServer makes a load balancer row with its first address (no agent).
func (r *rig) addrServer(name, play string) uint32 {
	r.t.Helper()
	s, err := r.e.d.create(r.ctx, serverIn{Name: name, PlayURL: play, Role: RoleLB})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.e.d.ensureFirstAddresses(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	return s.ID
}

func (r *rig) addrList(id uint32) []PlayAddress {
	r.t.Helper()
	all, err := r.e.d.playAddresses(r.ctx)
	if err != nil {
		r.t.Fatal(err)
	}
	return all[id]
}

func (r *rig) playURL(id uint32) string {
	r.t.Helper()
	s, err := r.e.d.server(r.ctx, id)
	if err != nil {
		r.t.Fatal(err)
	}
	return s.PlayURL
}

func addrUniq(p string) string { return fmt.Sprintf("%s%d", p, time.Now().UnixNano()%1e9) }

// M4: play_url follows the first enabled general address (not a disabled
// one, not one for a reseller); the server form's address replaces the
// first general row, and an address for a reseller or a country becomes
// general when the form names it.
func TestAddressListPlayURL(t *testing.T) {
	r := newRig(t)
	id := r.addrServer("own", "http://192.0.2.50")
	res := r.resellerAccount(addrUniq("res"), 0)
	first := r.addrList(id)[0]

	// the reseller's row first, the first general row disabled
	in := []addrIn{
		{URL: "https://res.example.test", Enabled: true, ResellerID: &res},
		{ID: first.ID, URL: first.URL, Enabled: false},
		{URL: "http://192.0.2.51", Enabled: true},
	}
	if err := r.e.d.setAddresses(r.ctx, id, AddrFailover, in); err != nil {
		t.Fatal(err)
	}
	if u := r.playURL(id); u != "http://192.0.2.51" {
		t.Fatalf("play_url: %s", u)
	}
	list := r.addrList(id)
	if len(list) != 3 || list[0].ResellerID == nil || *list[0].ResellerID != res {
		t.Fatalf("the list: %+v", list)
	}
	resRow := list[0]

	// left out of the list: removed
	if err := r.e.d.setAddresses(r.ctx, id, AddrFailover, []addrIn{{ID: list[2].ID, URL: list[2].URL, Enabled: true},
		{ID: resRow.ID, URL: resRow.URL, Enabled: true, ResellerID: &res}}); err != nil {
		t.Fatal(err)
	}
	list = r.addrList(id)
	if len(list) != 2 || list[0].URL != "http://192.0.2.51" || list[1].ID != resRow.ID {
		t.Fatalf("after the list: %+v", list)
	}

	// the server form replaces the first general row, never the reseller's
	if err := r.e.d.replaceFirstAddress(r.ctx, id, "http://192.0.2.52"); err != nil {
		t.Fatal(err)
	}
	list = r.addrList(id)
	if len(list) != 2 || list[0].URL != "http://192.0.2.52" || list[1].ID != resRow.ID || r.playURL(id) != "http://192.0.2.52" {
		t.Fatalf("after the form: %+v", list)
	}
	// a row for a reseller becomes general when the form names it
	if err := r.e.d.replaceFirstAddress(r.ctx, id, resRow.URL); err != nil {
		t.Fatal(err)
	}
	list = r.addrList(id)
	if list[0].ID != resRow.ID || !list[0].general() || !list[0].Enabled || r.playURL(id) != resRow.URL {
		t.Fatalf("a reseller's row named by the form: %+v", list[0])
	}
	// an address not checked yet is usable, a failing one is not
	if !(PlayAddress{Enabled: true, State: AddrPending}).usable() || (PlayAddress{Enabled: true, State: AddrFailed}).usable() ||
		(PlayAddress{Enabled: false, State: AddrOK}).usable() {
		t.Fatal("usable")
	}
}

// M5: a failed certificate waits by the name: removing the address and
// adding it again (a new row) does not try again at once.
func TestAddrCertBackoffByName(t *testing.T) {
	r := newRig(t)
	if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO engine_addr_cert_failures (name, failed_at, error) VALUES ('again.example.test', now(), 'rate limited')
		ON CONFLICT (name) DO UPDATE SET failed_at = now(), error = 'rate limited'`); err != nil {
		t.Fatal(err)
	}
	err := r.e.addrCertOne(r.ctx, addrTarget{a: PlayAddress{ID: 999999, URL: "https://again.example.test"}, named: true})
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("a new row for a failed name: %v", err)
	}
}
