package admin

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func (l ruleLine) delivery() string {
	from := slices.DeleteFunc(slices.Clone(l.PackageRules), func(k string) bool {
		return k != store.RuleServer && k != store.RuleFormats && k != store.RuleConn
	})
	return fmt.Sprintf("server=%d formats=%s rule=%s from=%s", l.PreferServer, sorted(l.OutFormats), l.ConnRule, sorted(from))
}

// TestLineDelivery: the stream server, the output formats and the rule for a
// full line come from the package, are the team's to set on a line and in a
// mass edit, and a reseller can change none of them.
func TestLineDelivery(t *testing.T) {
	e := newRulesEnv(t)
	var srv int
	if err := e.h.st.Pool().QueryRow(e.ctx, `INSERT INTO engine_servers (name, play_url, relay_addr, capacity, role, position)
		VALUES ($1, 'http://dl.example.test', '', 0, 'lb', 9) RETURNING id`, "dl"+e.sfx).Scan(&srv); err != nil {
		t.Fatal(err)
	}
	s := strconv.Itoa(srv)
	pkg := e.pkg("delivery", `,"prefer_server":`+s+`,"out_formats":["hls","player"],"conn_rule":"home"`)
	code, body := e.call(e.h.listPackages, e.owner, "GET", "", "")
	if code != http.StatusOK || !strings.Contains(body, `"prefer_server":`+s) || !strings.Contains(body, `"out_formats":["hls","player"]`) || !strings.Contains(body, `"conn_rule":"home"`) {
		t.Fatalf("the package: %d %s", code, body)
	}
	fromPkg := "server=" + s + " formats=hls,player rule=home from=conn_rule,formats,server"
	mine := e.line(e.res, "dl-a", pkg, "")
	if got := e.get(mine.ID).delivery(); got != fromPkg {
		t.Errorf("a reseller's new line: %s", got)
	}
	own := e.line(e.owner, "dl-b", pkg, `,"conn_rule":"newest","out_formats":["ts","hls","player"]`)
	if got := e.get(own.ID).delivery(); got != "server="+s+" formats= rule=newest from=server" {
		t.Errorf("the team's new line: %s", got)
	}

	// a reseller: not on a new line, not on its line, not in a mass edit
	id := strconv.FormatInt(mine.ID, 10)
	// … and it reads none of it: not on its line, in its list or in its packages
	for what, fn := range map[string]func() (int, string){
		"its line":     func() (int, string) { return e.call(e.h.getLine, e.res, "GET", id, "") },
		"its lines":    func() (int, string) { return e.call(e.h.listLines, e.res, "GET", "", "") },
		"its packages": func() (int, string) { return e.call(e.h.listPackages, e.res, "GET", "", "") },
	} {
		code, body := fn()
		for _, k := range []string{"prefer_server", "out_formats", `"conn_rule`, `"server"`, `"formats"`} {
			if code != http.StatusOK || strings.Contains(body, k) {
				t.Errorf("a reseller reads %s in %s (%d)", k, what, code)
			}
		}
	}
	for _, f := range []string{`"prefer_server":0`, `"out_formats":["ts"]`, `"conn_rule":"newest"`} {
		if code, body := e.call(e.h.createLine, e.res, "POST", "", `{"username":"dl-x`+e.sfx+`","password":"pass1234","package_id":`+strconv.Itoa(pkg)+`,`+f+`}`); code != http.StatusForbidden {
			t.Errorf("a reseller's new line with %s: %d %s", f, code, body)
		}
		if code, body := e.call(e.h.updateLine, e.res, "PATCH", id, `{`+f+`}`); code != http.StatusForbidden {
			t.Errorf("a reseller sets %s: %d %s", f, code, body)
		}
		for _, fn := range []http.HandlerFunc{e.h.bulkLinesPreview, e.h.bulkLines} {
			if code, body := e.call(fn, e.res, "POST", "", `{"ids":[`+id+`],"action":"rules","rules":{`+f+`}}`); code != http.StatusForbidden {
				t.Errorf("a reseller's mass edit with %s: %d %s", f, code, body)
			}
		}
	}
	if got := e.get(mine.ID).delivery(); got != fromPkg {
		t.Errorf("the reseller's line after its tries: %s", got)
	}

	// the team: a single line, values that are none
	if code, body := e.call(e.h.updateLine, e.owner, "PATCH", id, `{"out_formats":["ts"]}`); code != http.StatusOK {
		t.Fatalf("the team sets the formats: %d %s", code, body)
	}
	if got := e.get(mine.ID).delivery(); got != "server="+s+" formats=ts rule=home from=conn_rule,server" {
		t.Errorf("after the team's edit: %s", got)
	}
	for _, bad := range []string{`{"out_formats":["dash"]}`, `{"conn_rule":"all"}`, `{"prefer_server":-1}`, `{"prefer_server":99999999}`} {
		if code, body := e.call(e.h.updateLine, e.owner, "PATCH", id, bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}

	// a mass edit: only what is named, only the lines it changes
	ids := fmt.Sprintf("[%d,%d]", mine.ID, own.ID)
	set := `{"ids":` + ids + `,"action":"rules","rules":{"conn_rule":"newest","prefer_server":0}}`
	if code, body := e.call(e.h.bulkLinesPreview, e.owner, "POST", "", set); code != http.StatusOK || body != `{"change":2,"refused_count":0,"unchanged":0}`+"\n" {
		t.Errorf("preview: %d %s", code, body)
	}
	if code, body := e.call(e.h.bulkLines, e.owner, "POST", "", set); code != http.StatusOK || !strings.Contains(body, `"ok":2`) {
		t.Errorf("mass edit: %d %s", code, body)
	}
	if got := e.get(mine.ID).delivery(); got != "server=0 formats=ts rule=newest from=" {
		t.Errorf("after the mass edit: %s", got)
	}
	if got := e.get(own.ID).delivery(); got != "server=0 formats= rule=newest from=" {
		t.Errorf("the other line after the mass edit: %s", got)
	}
	if code, body := e.call(e.h.bulkLinesPreview, e.owner, "POST", "", set); code != http.StatusOK || body != `{"change":0,"refused_count":0,"unchanged":2}`+"\n" {
		t.Errorf("preview of the same again: %d %s", code, body)
	}
}

// The list of connections tells only the team why a viewer is not on the
// server his line prefers.
func TestConnectionsOfAReseller(t *testing.T) {
	list := func() []connectionView {
		return []connectionView{{ID: "a", UserID: 1, NotPreferred: "room"}, {ID: "b", UserID: 2, NotPreferred: "away"}}
	}
	if got := scopedConnections(list(), nil); len(got) != 2 || got[0].NotPreferred != "room" {
		t.Errorf("the team: %+v", got)
	}
	if got := scopedConnections(list(), map[int64]bool{2: true}); len(got) != 1 || got[0].ID != "b" || got[0].NotPreferred != "" {
		t.Errorf("a reseller: %+v", got)
	}
}
