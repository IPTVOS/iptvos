package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// rulesEnv is a panel with a team account, a reseller and a second reseller.
type rulesEnv struct {
	t     *testing.T
	h     *Handler
	ctx   context.Context
	sfx   string
	owner *adminauth.Principal
	res   *adminauth.Principal
	other *adminauth.Principal
}

func newRulesEnv(t *testing.T) *rulesEnv {
	h := newsHandler(t)
	h.cfg.SessionTTL = time.Hour
	// a cache that remembers open sessions (lineHandler's forgets them at once)
	c, err := cache.New(context.Background(), cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute, ConnWindow: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	guard, err := adminauth.New(h.cfg, h.st, c, h.b, h.log, nil)
	if err != nil {
		t.Fatal(err)
	}
	guard.SetSettings(h.set)
	h = New(h.cfg, h.b, h.log, auth.NewService(h.st, c), h.st, c, nil, guard, nil, h.set, nil, nil, nil, nil, nil, nil, nil)
	e := &rulesEnv{t: t, h: h, ctx: context.Background(), sfx: words.Digits(8)}
	account := func(name, role string) *adminauth.Principal {
		a, err := h.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name + e.sfx, Email: name + e.sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return &adminauth.Principal{Admin: a, Role: a.Role}
	}
	e.owner, e.res, e.other = account("rlowner", "owner"), account("rlres", store.RoleReseller), account("rlother", store.RoleReseller)
	return e
}

// call runs a handler as p; id is the path value, query the query string.
func (e *rulesEnv) call(fn http.HandlerFunc, p *adminauth.Principal, method, id, body string) (int, string) {
	e.t.Helper()
	path, query, _ := strings.Cut(id, "?")
	r := httptest.NewRequest(method, "/api/admin/x/"+path+"?"+query, strings.NewReader(body))
	if path != "" {
		r.SetPathValue("id", path)
	}
	w := httptest.NewRecorder()
	fn(w, r.WithContext(adminauth.WithPrincipal(r.Context(), p)))
	return w.Code, w.Body.String()
}

// pkg makes a free package with the given JSON fields on top.
func (e *rulesEnv) pkg(name, fields string) int {
	e.t.Helper()
	code, body := e.call(e.h.createPackage, e.owner, "POST", "", `{"name":"`+name+e.sfx+`","duration_days":30,"max_connections":3,"credits":0`+fields+`}`)
	var p struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &p); err != nil || code != http.StatusCreated {
		e.t.Fatalf("package %s: %d %s", name, code, body)
	}
	return p.ID
}

type ruleLine struct {
	ID               int64    `json:"id"`
	Username         string   `json:"username"`
	Kind             string   `json:"kind"`
	MaxConnections   int      `json:"max_connections"`
	AllowedCountries []string `json:"allowed_countries"`
	AllowedUAs       []string `json:"allowed_uas"`
	AllowedIPs       []string `json:"allowed_ips"`
	ISPLock          bool     `json:"isp_lock"`
	AllowVPN         bool     `json:"allow_vpn"`
	PackageRules     []string `json:"package_rules"`
	MACs             []string `json:"macs"`
	PackageID        *int     `json:"package_id"`
	PreferServer     int      `json:"prefer_server"`
	OutFormats       []string `json:"out_formats"`
	ConnRule         string   `json:"conn_rule"`
}

// line makes a line as p with the JSON fields on top.
func (e *rulesEnv) line(p *adminauth.Principal, name string, pkg int, fields string) ruleLine {
	e.t.Helper()
	code, body := e.call(e.h.createLine, p, "POST", "", `{"username":"`+name+e.sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+fields+`}`)
	var l ruleLine
	if err := json.Unmarshal([]byte(body), &l); err != nil || code != http.StatusCreated {
		e.t.Fatalf("line %s: %d %s", name, code, body)
	}
	return l
}

func (e *rulesEnv) get(id int64) ruleLine {
	e.t.Helper()
	code, body := e.call(e.h.getLine, e.owner, "GET", strconv.FormatInt(id, 10), "")
	var l ruleLine
	if err := json.Unmarshal([]byte(body), &l); err != nil || code != http.StatusOK {
		e.t.Fatalf("line %d: %d %s", id, code, body)
	}
	return l
}

func sorted(l []string) string {
	l = slices.Clone(l)
	slices.Sort(l)
	return strings.Join(l, ",")
}

func (l ruleLine) rules() string {
	// how the line is served has its own test (linedelivery_db_test.go)
	from := slices.DeleteFunc(slices.Clone(l.PackageRules), func(k string) bool {
		return k == store.RuleServer || k == store.RuleFormats || k == store.RuleConn
	})
	return fmt.Sprintf("countries=%s apps=%s lock=%v vpn=%v from=%s", sorted(l.AllowedCountries), sorted(l.AllowedUAs), l.ISPLock, l.AllowVPN, sorted(from))
}

// TestPackageRulesReachNewLines: the team's and a reseller's new line, an
// activation code and a MAG line start with the package's defaults; what the
// maker gives wins; a package for the other kind of line refuses.
func TestPackageRulesReachNewLines(t *testing.T) {
	e := newRulesEnv(t)
	pkg := e.pkg("rules", `,"allowed_countries":["de","AT"],"allowed_uas":["PlayerOne"],"isp_lock":true,"allow_vpn":true`)
	// the package shows its defaults to the team and to a reseller
	for _, p := range []*adminauth.Principal{e.owner, e.res} {
		code, body := e.call(e.h.listPackages, p, "GET", "", "")
		if code != http.StatusOK || !strings.Contains(body, `"allowed_countries":["DE","AT"]`) || !strings.Contains(body, `"line_kinds":"all"`) {
			t.Fatalf("packages of %s: %d %s", p.Role, code, body)
		}
	}
	const all = "countries=AT,DE apps=PlayerOne lock=true vpn=true from=apps,countries,isp_lock,vpn"
	if got := e.line(e.owner, "rl-team", pkg, "").rules(); got != all {
		t.Errorf("the team's line: %s", got)
	}
	if got := e.line(e.res, "rl-res", pkg, "").rules(); got != all {
		t.Errorf("a reseller's line: %s", got)
	}
	if got := e.line(e.owner, "rl-own", pkg, `,"allowed_countries":[],"isp_lock":false`).rules(); got != "countries= apps=PlayerOne lock=false vpn=true from=apps,vpn" {
		t.Errorf("a line made with values of its own: %s", got)
	}
	code, body := e.call(e.h.createLine, e.owner, "POST", "", `{"kind":"mag","macs":["00:1A:79:`+e.sfx[:2]+`:`+e.sfx[2:4]+`:`+e.sfx[4:6]+`"],"package_id":`+strconv.Itoa(pkg)+`}`)
	var mag ruleLine
	// a box takes everything but the apps
	if err := json.Unmarshal([]byte(body), &mag); err != nil || code != http.StatusCreated || mag.rules() != "countries=AT,DE apps= lock=true vpn=true from=apps,countries,isp_lock,vpn" {
		t.Errorf("a MAG line: %d %s", code, body)
	}
	// activation codes
	code, body = e.call(e.h.createLineCodes, e.owner, "POST", "", `{"package_id":`+strconv.Itoa(pkg)+`,"count":2,"prefix":"rl`+e.sfx[:4]+`"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("codes: %d %s", code, body)
	}
	var n int
	if err := e.h.st.Pool().QueryRow(e.ctx, `SELECT count(*) FROM users WHERE username LIKE $1 AND isp_lock AND allow_vpn AND allowed_countries @> '{DE,AT}'
		AND package_rules @> '{countries,apps,isp_lock,vpn}'`, "rl"+e.sfx[:4]+"%").Scan(&n); err != nil || n != 2 {
		t.Errorf("%d of 2 codes took the package's rules (%v)", n, err)
	}

	// a package for one kind of line
	lineOnly := e.pkg("lineonly", `,"line_kinds":"line"`)
	magOnly := e.pkg("magonly", `,"line_kinds":"mag"`)
	if code, body := e.call(e.h.createLine, e.owner, "POST", "", `{"kind":"mag","macs":["00:1A:79:AA:`+e.sfx[:2]+`:`+e.sfx[2:4]+`"],"package_id":`+strconv.Itoa(lineOnly)+`}`); code != http.StatusConflict || !strings.Contains(body, "package_line_kind") {
		t.Errorf("a MAG line with a package for lines: %d %s", code, body)
	}
	if code, body := e.call(e.h.createLine, e.res, "POST", "", `{"username":"rl-no`+e.sfx+`","password":"pass1234","package_id":`+strconv.Itoa(magOnly)+`}`); code != http.StatusConflict || !strings.Contains(body, "package_line_kind") {
		t.Errorf("a line with a package for MAG lines: %d %s", code, body)
	}
	if code, body := e.call(e.h.createLineCodes, e.owner, "POST", "", `{"package_id":`+strconv.Itoa(magOnly)+`,"count":1,"prefix":"rm`+e.sfx[:4]+`"}`); code != http.StatusConflict {
		t.Errorf("codes with a package for MAG lines: %d %s", code, body)
	}
	if code, body := e.call(e.h.createPackage, e.owner, "POST", "", `{"name":"bad`+e.sfx+`","duration_days":30,"line_kinds":"box"}`); code != http.StatusBadRequest {
		t.Errorf("an unknown kind: %d %s", code, body)
	}
	if code, body := e.call(e.h.createPackage, e.owner, "POST", "", `{"name":"bad`+e.sfx+`","duration_days":30,"allowed_countries":["Germany"]}`); code != http.StatusBadRequest {
		t.Errorf("a country that is no code: %d %s", code, body)
	}
}

// TestPackageChangeAndApply: renewing with the line's package changes
// nothing, another package gives its defaults except where the line has its
// own; changed defaults reach the lines only when they are applied.
func TestPackageChangeAndApply(t *testing.T) {
	e := newRulesEnv(t)
	home := e.pkg("home", `,"allowed_countries":["DE"],"isp_lock":true`)
	world := e.pkg("world", `,"allowed_uas":["PlayerTwo"],"allow_vpn":true`)
	a := e.line(e.owner, "pc-a", home, "")
	b := e.line(e.owner, "pc-b", home, "")
	id := func(l ruleLine) string { return strconv.FormatInt(l.ID, 10) }
	// b gets countries by hand, in the line editor
	if code, body := e.call(e.h.updateLine, e.owner, "PATCH", id(b), `{"allowed_countries":["FR"]}`); code != http.StatusOK {
		t.Fatalf("edit: %d %s", code, body)
	}
	// the defaults change: nothing moves, a renewal with the same package included
	if code, body := e.call(e.h.updatePackage, e.owner, "PATCH", strconv.Itoa(home), `{"allowed_countries":["DE","CH"],"isp_lock":false}`); code != http.StatusOK {
		t.Fatalf("package: %d %s", code, body)
	}
	if code, body := e.call(e.h.extendLine, e.owner, "POST", id(a), `{"package_id":`+strconv.Itoa(home)+`}`); code != http.StatusOK {
		t.Fatalf("renew: %d %s", code, body)
	}
	if got := e.get(a.ID).rules(); got != "countries=DE apps= lock=true vpn=false from=apps,countries,isp_lock,vpn" {
		t.Errorf("after the defaults changed and a renewal: %s", got)
	}
	// the preview and the apply
	code, body := e.call(e.h.packageRulesPreview, e.owner, "GET", strconv.Itoa(home), "")
	if code != http.StatusOK || body != `{"lines":2,"change":2,"by_hand":1,"unchanged":0}`+"\n" {
		t.Errorf("preview: %d %s", code, body)
	}
	if got := e.get(a.ID).rules(); !strings.Contains(got, "countries=DE ") {
		t.Errorf("the preview changed a line: %s", got)
	}
	if code, body := e.call(e.h.applyPackageRules, e.owner, "POST", strconv.Itoa(home), ""); code != http.StatusOK || !strings.Contains(body, `"change":2`) {
		t.Errorf("apply: %d %s", code, body)
	}
	if got := e.get(a.ID).rules(); got != "countries=CH,DE apps= lock=false vpn=false from=apps,countries,isp_lock,vpn" {
		t.Errorf("applied to a: %s", got)
	}
	if got := e.get(b.ID).rules(); got != "countries=FR apps= lock=false vpn=false from=apps,isp_lock,vpn" {
		t.Errorf("applied to b, whose countries were set by hand: %s", got)
	}
	// another package: b keeps its countries and takes the rest
	if code, body := e.call(e.h.changeLinePackage, e.owner, "POST", id(b), `{"package_id":`+strconv.Itoa(world)+`}`); code != http.StatusOK {
		t.Fatalf("change package: %d %s", code, body)
	}
	if got := e.get(b.ID).rules(); got != "countries=FR apps=PlayerTwo lock=false vpn=true from=apps,isp_lock,vpn" {
		t.Errorf("b in another package: %s", got)
	}
	// a renewal with another package does the same for a
	if code, body := e.call(e.h.extendLine, e.owner, "POST", id(a), `{"package_id":`+strconv.Itoa(world)+`}`); code != http.StatusOK {
		t.Fatalf("renew with another package: %d %s", code, body)
	}
	if got := e.get(a.ID).rules(); got != "countries= apps=PlayerTwo lock=false vpn=true from=apps,countries,isp_lock,vpn" {
		t.Errorf("a renewed with another package: %s", got)
	}
}

// TestBulkRules: only what is named changes, only on lines that do not have
// it yet, with the rights of a single edit; the preview counts the same.
func TestBulkRules(t *testing.T) {
	e := newRulesEnv(t)
	pkg := e.pkg("bulk", "")
	mine := e.line(e.res, "bk-a", pkg, `,"allowed_uas":["KeepMe"]`)
	has := e.line(e.res, "bk-b", pkg, `,"allowed_countries":["DE"]`)
	theirs := e.line(e.other, "bk-c", pkg, "")
	ids := fmt.Sprintf("[%d,%d,%d]", mine.ID, has.ID, theirs.ID)
	set := `,"action":"rules","rules":{"allowed_countries":["de"]}}`
	// a reseller: its two lines, one of which has the countries already
	code, body := e.call(e.h.bulkLinesPreview, e.res, "POST", "", `{"ids":`+ids+set)
	if code != http.StatusOK || body != `{"change":1,"refused_count":1,"unchanged":1}`+"\n" {
		t.Errorf("a reseller's preview: %d %s", code, body)
	}
	if got := e.get(mine.ID).rules(); !strings.Contains(got, "countries= ") {
		t.Errorf("the preview changed a line: %s", got)
	}
	code, body = e.call(e.h.bulkLines, e.res, "POST", "", `{"ids":`+ids+set)
	var res struct {
		OK     int `json:"ok"`
		Failed []struct {
			ID     int64 `json:"id"`
			Status int   `json:"status"`
		} `json:"failed"`
	}
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != http.StatusOK || res.OK != 1 || len(res.Failed) != 1 || res.Failed[0].ID != theirs.ID || res.Failed[0].Status != http.StatusNotFound {
		t.Errorf("a reseller's mass edit: %d %s", code, body)
	}
	if got := e.get(mine.ID).rules(); got != "countries=DE apps=KeepMe lock=false vpn=false from=isp_lock,vpn" {
		t.Errorf("the reseller's line: %s", got)
	}
	if got := e.get(theirs.ID).rules(); !strings.Contains(got, "countries= ") {
		t.Errorf("another reseller's line changed: %s", got)
	}
	// the VPN exemption is the team's
	for _, fn := range []http.HandlerFunc{e.h.bulkLinesPreview, e.h.bulkLines} {
		if code, body := e.call(fn, e.res, "POST", "", `{"ids":`+ids+`,"action":"rules","rules":{"allow_vpn":true}}`); code != http.StatusForbidden {
			t.Errorf("a reseller allows VPN: %d %s", code, body)
		}
	}
	// the team: addresses, ISP lock, VPN; then the lock's provider is reset
	all := `{"ids":` + ids + `,"action":"rules","rules":{"allowed_ips":["203.0.113.7","198.51.100.9/24"],"isp_lock":true,"allow_vpn":true,"allowed_uas":[]}}`
	if code, body := e.call(e.h.bulkLinesPreview, e.owner, "POST", "", all); code != http.StatusOK || body != `{"change":3,"refused_count":0,"unchanged":0}`+"\n" {
		t.Errorf("the team's preview: %d %s", code, body)
	}
	if code, body := e.call(e.h.bulkLines, e.owner, "POST", "", all); code != http.StatusOK || !strings.Contains(body, `"ok":3`) {
		t.Errorf("the team's mass edit: %d %s", code, body)
	}
	got := e.get(mine.ID)
	if got.rules() != "countries=DE apps= lock=true vpn=true from=" || sorted(got.AllowedIPs) != "198.51.100.0/24,203.0.113.7" {
		t.Errorf("after the team's mass edit: %s, addresses %v", got.rules(), got.AllowedIPs)
	}
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE users SET isp_asn = 64500, isp_name = 'Example Net' WHERE id = $1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	reset := `{"ids":` + ids + `,"action":"rules","rules":{"reset_isp":true}}`
	if code, body := e.call(e.h.bulkLinesPreview, e.owner, "POST", "", reset); code != http.StatusOK || body != `{"change":1,"refused_count":0,"unchanged":2}`+"\n" {
		t.Errorf("preview of a reset: %d %s", code, body)
	}
	if code, body := e.call(e.h.bulkLines, e.owner, "POST", "", reset); code != http.StatusOK || !strings.Contains(body, `"ok":1`) {
		t.Errorf("reset: %d %s", code, body)
	}
	var asn int64
	if err := e.h.st.Pool().QueryRow(e.ctx, `SELECT isp_asn FROM users WHERE id = $1`, mine.ID).Scan(&asn); err != nil || asn != 0 {
		t.Errorf("the provider after the reset: %d (%v)", asn, err)
	}
	// nothing named, a rule that is none, an invalid value
	for _, bad := range []string{`{}`, `{"play_scheme":"http"}`, `{"allowed_countries":["Germany"]}`, `{"allowed_ips":["not-an-address"]}`} {
		if code, _ := e.call(e.h.bulkLinesPreview, e.owner, "POST", "", `{"ids":`+ids+`,"action":"rules","rules":`+bad+`}`); code != http.StatusBadRequest {
			t.Errorf("rules %s: %d", bad, code)
		}
	}
}

// TestConvertLine: both ways with a running session, the rights of
// resellers, a MAC that is taken and the cases that would lose money.
func TestConvertLine(t *testing.T) {
	e := newRulesEnv(t)
	pkg := e.pkg("conv", "")
	lineOnly := e.pkg("convline", `,"line_kinds":"line"`)
	l := e.line(e.res, "cv-a", pkg, "")
	id := strconv.FormatInt(l.ID, 10)
	mac := func(n int) string { return fmt.Sprintf("00:1A:79:%s:%s:%02X", e.sfx[:2], e.sfx[2:4], n) }
	watch := func(tag string) {
		t.Helper()
		now := time.Now().UnixMilli()
		if err := e.h.c.StartVODSession(e.ctx, cache.VODSession{Tag: tag + e.sfx, UserID: l.ID, IP: "203.0.113.7", ItemID: 1, Started: now, Last: now}); err != nil {
			t.Fatal(err)
		}
	}
	watching := func() int {
		t.Helper()
		list, err := e.h.c.WatchingVOD(e.ctx)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range list {
			if s.UserID == l.ID {
				n++
			}
		}
		return n
	}
	type plan struct {
		Stops          []string `json:"stops"`
		Connections    [2]int   `json:"connections"`
		Sessions       int      `json:"sessions"`
		Refused        string   `json:"refused"`
		Message        string   `json:"message"`
		ConfirmPackage bool     `json:"confirm_package"`
	}
	check := func(p *adminauth.Principal, lineID, to string) plan {
		t.Helper()
		code, body := e.call(e.h.convertLineCheck, p, "GET", lineID+"?to="+to, "")
		var out plan
		if err := json.Unmarshal([]byte(body), &out); err != nil || code != http.StatusOK {
			t.Fatalf("check %s: %d %s", to, code, body)
		}
		return out
	}

	// another reseller does not see the line
	if code, _ := e.call(e.h.convertLine, e.other, "POST", id, `{"to":"mag","mac":"`+mac(1)+`"}`); code != http.StatusNotFound {
		t.Errorf("another reseller: %d", code)
	}
	// what would happen, with a session open
	watch("one")
	if p := check(e.res, id, "mag"); p.Refused != "" || p.Sessions != 1 || p.Connections != [2]int{3, 1} || strings.Join(p.Stops, ",") != "login,connections" {
		t.Errorf("plan to MAG: %+v", p)
	}
	// a MAC of another line
	taken := e.line(e.owner, "cv-taken", pkg, "")
	if code, body := e.call(e.h.convertLine, e.owner, "POST", strconv.FormatInt(taken.ID, 10), `{"to":"mag","mac":"`+mac(2)+`"}`); code != http.StatusOK {
		t.Fatalf("to MAG: %d %s", code, body)
	}
	if code, body := e.call(e.h.convertLine, e.res, "POST", id, `{"to":"mag","mac":"`+mac(2)+`"}`); code != http.StatusConflict || !strings.Contains(body, "stb_mac_taken") {
		t.Errorf("a MAC that is taken: %d %s", code, body)
	}
	for _, bad := range []string{`{"to":"mag"}`, `{"to":"mag","mac":"nonsense"}`, `{"to":"restream"}`} {
		if code, _ := e.call(e.h.convertLine, e.res, "POST", id, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if got := e.get(l.ID); got.Kind != "line" || got.Username != l.Username || watching() != 1 {
		t.Fatalf("a refused change touched the line: %+v, %d sessions", got, watching())
	}
	// to MAG, by its reseller
	old, err := e.h.st.UserByID(e.ctx, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	var before, after int
	count := `SELECT count(*) FROM credit_log WHERE line_id = $1`
	_ = e.h.st.Pool().QueryRow(e.ctx, count, l.ID).Scan(&before)
	code, body := e.call(e.h.convertLine, e.res, "POST", id, `{"to":"mag","mac":"`+mac(3)+`"}`)
	var done struct {
		Line          ruleLine `json:"line"`
		SessionsEnded int      `json:"sessions_ended"`
	}
	if err := json.Unmarshal([]byte(body), &done); err != nil || code != http.StatusOK {
		t.Fatalf("to MAG: %d %s", code, body)
	}
	if m := done.Line; m.Kind != "mag" || m.MaxConnections != 1 || len(m.MACs) != 1 || m.MACs[0] != mac(3) || m.Username == l.Username ||
		m.PackageID == nil || *m.PackageID != pkg || done.SessionsEnded != 1 || watching() != 0 {
		t.Errorf("as a MAG line: %+v, %d sessions ended, %d left", m, done.SessionsEnded, watching())
	}
	now, err := e.h.st.UserByID(e.ctx, l.ID)
	if err != nil {
		t.Fatal(err)
	}
	if now.PasswordHash == old.PasswordHash || !now.ExpDate.Equal(*old.ExpDate) || now.OwnerID == nil || *now.OwnerID != e.res.ID() {
		t.Errorf("the old password still signs in, or the line lost its expiry or owner")
	}
	if _, err := e.h.st.UserByUsername(e.ctx, l.Username); err != store.ErrNotFound {
		t.Errorf("the old user name is still there: %v", err)
	}
	// and back, with a session of the box open
	watch("two")
	if p := check(e.res, id, "line"); p.Refused != "" || p.Sessions != 1 || p.Connections != [2]int{1, 3} || strings.Join(p.Stops, ",") != "box" {
		t.Errorf("plan back: %+v", p)
	}
	code, body = e.call(e.h.convertLine, e.res, "POST", id, `{"to":"line"}`)
	if err := json.Unmarshal([]byte(body), &done); err != nil || code != http.StatusOK {
		t.Fatalf("back: %d %s", code, body)
	}
	if m := done.Line; m.Kind != "line" || m.MaxConnections != 3 || len(m.MACs) != 0 || m.Username == l.Username || strings.HasPrefix(m.Username, "mag") ||
		done.SessionsEnded != 1 || watching() != 0 {
		t.Errorf("back as a line: %+v, %d sessions ended, %d left", m, done.SessionsEnded, watching())
	}
	// its user name and password are read the usual way
	if code, body := e.call(e.h.lineAccess, e.res, "GET", id, ""); code != http.StatusOK || !strings.Contains(body, done.Line.Username) || !strings.Contains(body, `"password":"`) {
		t.Errorf("access after the change: %d %s", code, body)
	}
	if d, _ := e.h.st.LineDevices(e.ctx, l.ID); len(d) != 0 {
		t.Errorf("the box stayed: %+v", d)
	}
	_ = e.h.st.Pool().QueryRow(e.ctx, count, l.ID).Scan(&after)
	if before != after {
		t.Errorf("the changes booked credits: %d entries before, %d after", before, after)
	}
	if code, body := e.call(e.h.convertLine, e.res, "POST", id, `{"to":"line"}`); code != http.StatusConflict || !strings.Contains(body, "convert_same_kind") {
		t.Errorf("a line to a line: %d %s", code, body)
	}

	// money: extra connections that were paid for
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE users SET extra_connections = 2, max_connections = 5 WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	if p := check(e.owner, id, "mag"); p.Refused != "error.convert_extra_connections" || p.Message == "" || p.Message == p.Refused {
		t.Errorf("plan with paid extra connections: %+v", p)
	}
	if code, body := e.call(e.h.convertLine, e.owner, "POST", id, `{"to":"mag","mac":"`+mac(4)+`","confirm_package":true}`); code != http.StatusConflict || !strings.Contains(body, "convert_extra_connections") {
		t.Errorf("paid extra connections: %d %s", code, body)
	}
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE users SET extra_connections = 0, max_connections = 3 WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	// a restream line
	rs, err := e.h.st.CreateUser(e.ctx, store.NewUser{Username: "cv-rs" + e.sfx, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 5, Kind: "restream"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, body := e.call(e.h.convertLine, e.owner, "POST", strconv.FormatInt(rs.ID, 10), `{"to":"mag","mac":"`+mac(5)+`"}`); code != http.StatusConflict || !strings.Contains(body, "convert_restream") {
		t.Errorf("a restream line: %d %s", code, body)
	}

	// a package for lines only: a reseller cannot, the team confirms
	only := e.line(e.res, "cv-only", lineOnly, "")
	oid := strconv.FormatInt(only.ID, 10)
	if p := check(e.res, oid, "mag"); p.Refused != "error.convert_package_kind" {
		t.Errorf("a reseller's plan, package for lines only: %+v", p)
	}
	if code, body := e.call(e.h.convertLine, e.res, "POST", oid, `{"to":"mag","mac":"`+mac(6)+`","confirm_package":true}`); code != http.StatusForbidden {
		t.Errorf("a reseller, package for lines only: %d %s", code, body)
	}
	if p := check(e.owner, oid, "mag"); p.Refused != "" || !p.ConfirmPackage {
		t.Errorf("the team's plan, package for lines only: %+v", p)
	}
	if code, body := e.call(e.h.convertLine, e.owner, "POST", oid, `{"to":"mag","mac":"`+mac(6)+`"}`); code != http.StatusConflict || !strings.Contains(body, "convert_package_confirm") {
		t.Errorf("the team without confirming: %d %s", code, body)
	}
	if code, body := e.call(e.h.convertLine, e.owner, "POST", oid, `{"to":"mag","mac":"`+mac(6)+`","confirm_package":true}`); code != http.StatusOK {
		t.Errorf("the team, confirmed: %d %s", code, body)
	}
	// a banned line is the team's to change
	if _, err := e.h.st.Pool().Exec(e.ctx, `UPDATE users SET status = 'banned' WHERE id = $1`, l.ID); err != nil {
		t.Fatal(err)
	}
	if code, body := e.call(e.h.convertLine, e.res, "POST", id, `{"to":"mag","mac":"`+mac(7)+`"}`); code != http.StatusConflict || !strings.Contains(body, "line_banned") {
		t.Errorf("a reseller's banned line: %d %s", code, body)
	}
}

// TestLineRulesRights: who the new routes admit. Staff needs the Lines right
// to write, the viewer role only reads, a reseller never reaches a
// package's defaults.
func TestLineRulesRights(t *testing.T) {
	e := newRulesEnv(t)
	mux := http.NewServeMux()
	e.h.registerLineRules(mux)
	e.h.registerLineConvert(mux)
	mux.HandleFunc("POST /api/admin/lines/bulk", e.h.guard.ProtectAny(e.h.bulkLines))
	pkg := e.pkg("rights", "")
	line := e.line(e.owner, "rr-a", pkg, "")
	session := func(name, role string, perms map[string]string) string {
		a, err := e.h.st.CreateAdmin(e.ctx, store.NewAdmin{Username: name + e.sfx, Email: name + e.sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.h.st.SetAdminPermissions(e.ctx, a.ID, perms); err != nil {
			t.Fatal(err)
		}
		tok := name + e.sfx
		if err := e.h.c.KVSet(e.ctx, "as:"+secure.HashToken(tok), strconv.FormatInt(a.ID, 10), time.Hour); err != nil {
			t.Fatal(err)
		}
		return tok
	}
	who := map[string]string{
		"admin": session("rradmin", "admin", nil), "viewer": session("rrviewer", "viewer", nil), "reseller": session("rrres", store.RoleReseller, nil),
		"lines":   session("rrlines", "staff", map[string]string{"lines": "write"}),
		"reads":   session("rrreads", "staff", map[string]string{"lines": "read"}),
		"support": session("rrsup", "staff", map[string]string{"support": "write"}),
	}
	// allowed: the guard let the request through (a reseller then finds no
	// line of its own: 404 – it is not refused for its role)
	allowed := func(as, method, path, body string) bool {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "iptvos_session", Value: who[as]})
		r.Header.Set("X-Requested-With", "iptvos")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code == http.StatusUnauthorized {
			t.Fatalf("%s %s as %s: %d", method, path, as, w.Code)
		}
		return w.Code != http.StatusForbidden
	}
	lp, pp := fmt.Sprintf("/api/admin/lines/%d/convert", line.ID), fmt.Sprintf("/api/admin/packages/%d/line-rules", pkg)
	ids := fmt.Sprintf(`{"ids":[%d],"action":"rules","rules":{"isp_lock":false}}`, line.ID)
	for _, c := range []struct {
		method, path, body, may string
	}{
		{"GET", lp + "?to=mag", "", "admin viewer reseller lines reads"},
		{"POST", lp, `{"to":"restream"}`, "admin reseller lines"}, // nothing is changed: 400 behind the right
		{"POST", "/api/admin/lines/bulk/preview", ids, "admin reseller lines"},
		{"POST", "/api/admin/lines/bulk", ids, "admin reseller lines"},
		// a package's defaults are the team's, like the package (its area is Lines)
		{"GET", pp, "", "admin lines reads"},
		{"POST", pp, "", "admin lines"},
	} {
		for as := range who {
			want := strings.Contains(" "+c.may+" ", " "+as+" ")
			if got := allowed(as, c.method, c.path, c.body); got != want {
				t.Errorf("%s %s as %s: allowed %v, want %v", c.method, c.path, as, got, want)
			}
		}
	}
	if got := e.get(line.ID); got.Kind != "line" || got.Username != line.Username {
		t.Errorf("the line changed: %+v", got)
	}
}

// TestBoxesKindsAndTheTeamsRule: a MAG line never gets allowed apps (made
// with some, or in a mass edit); another package has to be for the line's
// kind, its own always renews it; only the team sets the VPN exemption; an
// open order that buys extra connections stops the way to MAG.
func TestBoxesKindsAndTheTeamsRule(t *testing.T) {
	e := newRulesEnv(t)
	pkg := e.pkg("bx", `,"allowed_uas":["PlayerOne"]`)
	lineOnly := e.pkg("bxline", `,"line_kinds":"line"`)
	mac := func(n int) string { return fmt.Sprintf("00:1A:79:%s:%s:%02X", e.sfx[4:6], e.sfx[6:8], n) }
	makeBox := func(p *adminauth.Principal, n int, fields string) ruleLine {
		t.Helper()
		code, body := e.call(e.h.createLine, p, "POST", "", `{"kind":"mag","macs":["`+mac(n)+`"],"package_id":`+strconv.Itoa(pkg)+fields+`}`)
		var l ruleLine
		if err := json.Unmarshal([]byte(body), &l); err != nil || code != http.StatusCreated {
			t.Fatalf("MAG line: %d %s", code, body)
		}
		return l
	}
	id := func(l ruleLine) string { return strconv.FormatInt(l.ID, 10) }
	updated := func(l ruleLine) (at time.Time) {
		t.Helper()
		if err := e.h.st.Pool().QueryRow(e.ctx, `SELECT updated_at FROM users WHERE id = $1`, l.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	// apps: not from the package, not from the form, not from a mass edit
	box := makeBox(e.res, 1, `,"allowed_uas":["PlayerOne"]`)
	if len(box.AllowedUAs) != 0 {
		t.Errorf("a MAG line made with apps has %v", box.AllowedUAs)
	}
	line := e.line(e.res, "bx-a", pkg, "")
	ids := fmt.Sprintf("[%d,%d]", line.ID, box.ID)
	apps := `{"ids":` + ids + `,"action":"rules","rules":{"allowed_uas":["PlayerTwo"]}}`
	if code, body := e.call(e.h.bulkLinesPreview, e.res, "POST", "", apps); code != http.StatusOK || body != `{"change":1,"refused_count":0,"unchanged":1}`+"\n" {
		t.Errorf("preview of apps for a line and a box: %d %s", code, body)
	}
	before := updated(line)
	if code, body := e.call(e.h.bulkLines, e.res, "POST", "", apps); code != http.StatusOK || !strings.Contains(body, `"ok":1`) {
		t.Errorf("apps for a line and a box: %d %s", code, body)
	}
	if !updated(line).After(before) {
		t.Errorf("the mass edit did not move updated_at")
	}
	both := `{"ids":` + ids + `,"action":"rules","rules":{"allowed_uas":["PlayerThree"],"isp_lock":true}}`
	if code, body := e.call(e.h.bulkLines, e.res, "POST", "", both); code != http.StatusOK || !strings.Contains(body, `"ok":2`) {
		t.Errorf("apps and the ISP lock for a line and a box: %d %s", code, body)
	}
	if got := e.get(box.ID); len(got.AllowedUAs) != 0 || !got.ISPLock {
		t.Errorf("the box after the mass edits: %s", got.rules())
	}
	if got := e.get(line.ID); sorted(got.AllowedUAs) != "PlayerThree" || !got.ISPLock {
		t.Errorf("the line after the mass edits: %s", got.rules())
	}

	// only the team sets the VPN exemption
	for _, v := range []string{"true", "false"} {
		if code, body := e.call(e.h.createLine, e.res, "POST", "", `{"username":"bx-vpn`+e.sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+`,"allow_vpn":`+v+`}`); code != http.StatusForbidden || !strings.Contains(body, "reseller_line_fields") {
			t.Errorf("a reseller makes a line with allow_vpn %s: %d %s", v, code, body)
		}
		if code, body := e.call(e.h.updateLine, e.res, "PATCH", id(line), `{"allow_vpn":`+v+`}`); code != http.StatusForbidden || !strings.Contains(body, "reseller_line_fields") {
			t.Errorf("a reseller sets allow_vpn %s: %d %s", v, code, body)
		}
	}
	if code, body := e.call(e.h.updateLine, e.owner, "PATCH", id(line), `{"allow_vpn":true}`); code != http.StatusOK || !e.get(line.ID).AllowVPN {
		t.Errorf("the team sets allow_vpn: %d %s", code, body)
	}
	if code, body := e.call(e.h.updateLine, e.res, "PATCH", id(line), `{"notes":"still mine"}`); code != http.StatusOK || !e.get(line.ID).AllowVPN {
		t.Errorf("a reseller edits a line the team exempted: %d %s", code, body)
	}

	// another package has to be for the line's kind
	other := `{"package_id":` + strconv.Itoa(lineOnly) + `}`
	for name, fn := range map[string]http.HandlerFunc{"renewal": e.h.extendLine, "package change": e.h.changeLinePackage} {
		for _, p := range []*adminauth.Principal{e.res, e.owner} {
			if code, body := e.call(fn, p, "POST", id(box), other); code != http.StatusConflict || !strings.Contains(body, "package_line_kind") {
				t.Errorf("%s of a MAG line with a package for lines, as %s: %d %s", name, p.Role, code, body)
			}
		}
	}
	code, body := e.call(e.h.bulkLines, e.owner, "POST", "", `{"ids":`+ids+`,"action":"extend","package_id":`+strconv.Itoa(lineOnly)+`}`)
	var res struct {
		OK     int `json:"ok"`
		Failed []struct {
			ID     int64 `json:"id"`
			Status int   `json:"status"`
		} `json:"failed"`
	}
	if err := json.Unmarshal([]byte(body), &res); err != nil || code != http.StatusOK || res.OK != 1 || len(res.Failed) != 1 || res.Failed[0].ID != box.ID || res.Failed[0].Status != http.StatusConflict {
		t.Errorf("mass renewal with a package for lines: %d %s", code, body)
	}
	if got := e.get(box.ID); got.PackageID == nil || *got.PackageID != pkg {
		t.Errorf("the box changed its package: %+v", got.PackageID)
	}
	// its own package renews it, whatever the package is for by now
	if code, body := e.call(e.h.updatePackage, e.owner, "PATCH", strconv.Itoa(pkg), `{"line_kinds":"line"}`); code != http.StatusOK {
		t.Fatalf("package: %d %s", code, body)
	}
	if code, body := e.call(e.h.extendLine, e.res, "POST", id(box), `{"package_id":`+strconv.Itoa(pkg)+`}`); code != http.StatusOK {
		t.Errorf("renewal of a MAG line with its own package: %d %s", code, body)
	}

	// an open order buys an extra connection: the line stays a line
	plain := e.line(e.owner, "bx-order", lineOnly, "")
	if _, err := e.h.st.Pool().Exec(e.ctx, `INSERT INTO orders (ref, kind, user_id, package_id, description, amount_cents, currency, extra_connections)
		VALUES ($1, 'renew', $2, $3, 'test', 100, 'EUR', 1)`, "bx-"+e.sfx, plain.ID, lineOnly); err != nil {
		t.Fatal(err)
	}
	code, body = e.call(e.h.convertLineCheck, e.owner, "GET", id(plain)+"?to=mag", "")
	if code != http.StatusOK || !strings.Contains(body, `"refused":"error.convert_open_order"`) {
		t.Errorf("plan with an open order: %d %s", code, body)
	}
	if code, body := e.call(e.h.convertLine, e.owner, "POST", id(plain), `{"to":"mag","mac":"`+mac(9)+`","confirm_package":true}`); code != http.StatusConflict || !strings.Contains(body, "convert_open_order") {
		t.Errorf("to MAG with an open order: %d %s", code, body)
	}
}
