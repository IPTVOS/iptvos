package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

type commandsReply struct {
	Online   bool               `json:"online"`
	Commands []store.BoxCommand `json:"commands"`
}

func (e *lineEnv) commands(id int64) []store.BoxCommand {
	e.t.Helper()
	list, err := e.st.BoxCommands(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

// liveChannel makes a channel, in an adult category when asked.
func (e *lineEnv) liveChannel(adult bool) int64 {
	e.t.Helper()
	slug := "cmd" + words.Digits(9)
	var cat int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO categories (name, is_adult) VALUES ($1, $2) RETURNING id`, "Commands "+slug, adult).Scan(&cat); err != nil {
		e.t.Fatal(err)
	}
	s, err := e.st.CreateStream(e.ctx, store.NewStream{Name: "Channel " + slug, Slug: slug, SourceURL: "http://source.example/" + slug, StreamType: "live", CategoryID: &cat})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		_ = e.st.DeleteStream(e.ctx, s.ID)
		_, _ = e.pool.Exec(e.ctx, `DELETE FROM categories WHERE id = $1`, cat)
	})
	return s.ID
}

// Resellers command the boxes of their and their sub-resellers' lines only;
// to them another line does not exist, one by one and in a mass action.
func TestLineCommandRights(t *testing.T) {
	e := newLineEnv(t)
	owner, res, other := e.account("cowner", "owner", 0), e.account("cres", store.RoleReseller, 0), e.account("cother", store.RoleReseller, 0)
	sub := e.account("csub", store.RoleReseller, 0)
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET parent_id = $2 WHERE id = $1`, sub.ID, res.ID); err != nil {
		t.Fatal(err)
	}
	own, below, foreign, seen := e.box("cown", res), e.box("cbelow", sub), e.box("cforeign", other), e.box("cseen", res)
	for _, c := range []struct {
		by   *store.Admin
		line int64
		kind string
		want int
	}{{res, own, "reload", 201}, {res, below, "restart", 201}, {res, foreign, "reload", 404}, {sub, own, "reload", 404}, {owner, foreign, "reload", 201}, {owner, seen, "restart", 201}, {owner, own, "restart", 409}} {
		if got := e.call(e.h.sendLineCommand, c.by, "POST", c.line, `{"kind":"`+c.kind+`"}`, nil); got != c.want {
			t.Errorf("%s: %s to %d: %d, want %d", c.by.Username, c.kind, c.line, got, c.want)
		}
	}
	if c := e.call(e.h.lineCommands, res, "GET", foreign, "", nil); c != 404 {
		t.Errorf("reading another's commands: %d", c)
	}
	var list commandsReply
	if c := e.call(e.h.lineCommands, res, "GET", own, "", &list); c != 200 || list.Online || len(list.Commands) != 1 ||
		list.Commands[0].SentBy != res.Username || list.Commands[0].State != "waiting" {
		t.Errorf("the reseller reads: %d %+v", c, list)
	}
	if c := e.call(e.h.lineCommands, res, "GET", seen, "", &list); c != 200 || len(list.Commands) != 1 || list.Commands[0].SentBy != "" {
		t.Errorf("the reseller reads who sent from above: %d %+v", c, list)
	}
	var count struct{ Boxes int }
	if c := e.call(e.h.lineBoxCount, res, "POST", 0, fmt.Sprintf(`{"ids":[%d,%d,%d]}`, own, below, foreign), &count); c != 200 || count.Boxes != 2 {
		t.Errorf("the reseller counts boxes: %d %+v", c, count)
	}

	plain := e.line("cplain", res, e.pkg("cplain", 1, 1), 1, 5)
	third := e.box("cthird", res)
	ids, _ := json.Marshal([]int64{own, third, foreign, plain})
	var r bulkResult
	if c := e.call(e.h.bulkLines, res, "POST", 0, fmt.Sprintf(`{"ids":%s,"action":"box_command","command":"reload"}`, ids), &r); c != 200 ||
		r.OK != 1 || r.NoBox != 1 || len(r.Failed) != 2 {
		t.Errorf("mass command: %d %+v", c, r) // own: the same waits already; foreign: not there
	}
	if n := len(e.commands(foreign)); n != 1 { // the owner's
		t.Errorf("the other reseller's line has %d commands", n)
	}
}

// What is refused: unknown commands, lines without a box, a channel the line
// does not have or an adult one, a second command while one waits, the same
// kind within its gap (whoever sends it), more lines an hour than the
// sender's allowance.
func TestLineCommandLimits(t *testing.T) {
	e := newLineEnv(t)
	owner, second := e.account("kowner", "owner", 0), e.account("ksecond", "admin", 0)
	a, b, plain := e.box("ka", owner), e.box("kb", owner), e.line("kplain", owner, e.pkg("kplain", 1, 1), 1, 5)
	ch, late := e.liveChannel(false), e.liveChannel(true)
	refused := func(what string, by *store.Admin, line int64, body string, status int, code string) {
		t.Helper()
		var r errReply
		if c := e.call(e.h.sendLineCommand, by, "POST", line, body, &r); c != status || r.Error.Code != code {
			t.Errorf("%s: %d %q, want %d %q", what, c, r.Error.Code, status, code)
		}
	}
	taken := func(line int64) {
		t.Helper()
		if _, err := e.st.TakeBoxCommand(e.ctx, line, "portal"); err != nil {
			t.Fatal(err)
		}
	}
	refused("unknown", owner, a, `{"kind":"format"}`, 400, "error.bad_request")
	refused("no channel named", owner, a, `{"kind":"channel"}`, 400, "error.bad_request")
	refused("no box", owner, plain, `{"kind":"reload"}`, 409, errNoBoxCommand)
	refused("not a channel of the line", owner, a, `{"kind":"channel","stream_id":999999999}`, 409, "error.box_channel_missing")
	refused("adult channel", owner, a, fmt.Sprintf(`{"kind":"channel","stream_id":%d}`, late), 409, "error.box_channel_adult")

	var made struct {
		Online  bool             `json:"online"`
		Command store.BoxCommand `json:"command"`
	}
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, fmt.Sprintf(`{"kind":"channel","stream_id":%d}`, ch), &made); c != 201 ||
		made.Command.Label == "" || made.Command.State != "waiting" || made.Online ||
		made.Command.ExpiresAt.Sub(made.Command.NotBefore) != store.BoxCommandWait {
		t.Fatalf("open a channel: %d %+v", c, made)
	}
	refused("a second command while one waits", second, a, `{"kind":"restart"}`, 409, "error.box_command_waiting")
	taken(a)
	refused("the channel again at once", owner, a, fmt.Sprintf(`{"kind":"channel","stream_id":%d}`, ch), 409, "error.box_command_recent")
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, `{"kind":"restart"}`, nil); c != 201 {
		t.Fatalf("restart: %d", c)
	}
	taken(a)
	refused("restart after the box took it", second, a, `{"kind":"restart"}`, 409, "error.box_restart_recent")

	// withdrawn before the box asks; what a box took stays
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, `{"kind":"reload"}`, &made); c != 201 {
		t.Fatalf("reload: %d", c)
	}
	cancel := func(by *store.Admin, line, cid int64) int {
		r := httptest.NewRequest("DELETE", "/api/admin/lines", nil)
		r.SetPathValue("id", strconv.FormatInt(line, 10))
		r.SetPathValue("cid", strconv.FormatInt(cid, 10))
		w := httptest.NewRecorder()
		e.h.cancelLineCommand(w, r.WithContext(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: by, Role: by.Role})))
		return w.Code
	}
	if c := cancel(owner, b, made.Command.ID); c != 409 {
		t.Errorf("withdrawing through another line: %d", c)
	}
	if c := cancel(owner, a, made.Command.ID); c != 204 {
		t.Errorf("withdraw: %d", c)
	}
	if c := cancel(owner, a, made.Command.ID); c != 409 {
		t.Errorf("withdraw twice: %d", c)
	}
	if _, err := e.st.TakeBoxCommand(e.ctx, a, "portal"); err == nil {
		t.Error("the box got a withdrawn command")
	}
	if list := e.commands(a); list[0].State != "cancelled" || list[1].State != "sent" {
		t.Errorf("states: %s %s", list[0].State, list[1].State)
	}
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, `{"kind":"reload"}`, nil); c != 201 {
		t.Errorf("a withdrawn reload does not count for the gap: %d", c)
	}

	// the boxes of a mass action have their turns one after another
	bulk := fmt.Sprintf(`{"ids":[%d,%d,%d],"action":"box_command","command":"restart"}`, a, b, plain)
	var r bulkResult
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, &r); c != 200 || r.OK != 1 || r.NoBox != 1 || len(r.Failed) != 1 || r.Failed[0].ID != a {
		t.Fatalf("mass restart: %d %+v", c, r)
	}
	if list := e.commands(b); len(list) != 1 || list[0].NotBefore.Sub(list[0].CreatedAt) < 50*time.Millisecond {
		t.Errorf("the second box of a mass action waits its turn: %+v", list)
	}
	var count struct{ Boxes int }
	if c := e.call(e.h.lineBoxCount, owner, "POST", 0, fmt.Sprintf(`{"ids":[%d,%d,%d]}`, a, b, plain), &count); c != 200 || count.Boxes != 2 {
		t.Errorf("boxes among the lines: %d %+v", c, count)
	}

	// every line of a mass action counts in the sender's hour
	defer func(n int64) { lineCommandsPerHour = n }(lineCommandsPerHour)
	lineCommandsPerHour = 11 // nine counted so far
	r = bulkResult{}
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, &r); c != 200 || len(r.Failed) != 2 || r.NoBox != 1 {
		t.Fatalf("mass command: %d %+v", c, r) // both refused for their own reasons, both counted
	}
	refused("too many", owner, b, `{"kind":"reload"}`, 429, "error.line_command_rate")
	r = bulkResult{}
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, &r); c != 200 || r.OK != 0 || len(r.Failed) != 2 || r.Failed[0].Status != 429 {
		t.Errorf("mass command over the allowance: %d %+v", c, r)
	}
	refused("another sender is not held back by it", second, b, `{"kind":"reload"}`, 409, "error.box_command_waiting")
}

// A mass action of commands can be taken back: it stops, and what no box has
// taken yet is withdrawn.
func TestLineCommandWithdraw(t *testing.T) {
	e := newLineEnv(t)
	owner, other := e.account("wowner", "owner", 0), e.account("wother", "admin", 0)
	a, b, c := e.box("wa", owner), e.box("wb", owner), e.box("wc", owner)
	j := &bulkJob{Kind: "lines", Action: "box_command", Total: 3, admin: owner.ID, start: time.Now()}
	if !bulkJobList.start(j) {
		t.Fatal("no room for a job")
	}
	as := func(by *store.Admin, method, body string) *http.Request {
		r := httptest.NewRequest(method, "/api/admin/lines", strings.NewReader(body))
		r.SetPathValue("id", j.ID)
		return r.WithContext(context.WithValue(adminauth.WithPrincipal(r.Context(), &adminauth.Principal{Admin: by, Role: by.Role}), bulkJobKey{}, j))
	}
	chunk := func(ids ...int64) (res bulkResult) {
		t.Helper()
		list, _ := json.Marshal(ids)
		w := httptest.NewRecorder()
		e.h.bulkLines(w, as(owner, "POST", fmt.Sprintf(`{"ids":%s,"action":"box_command","command":"reload"}`, list)))
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != 200 {
			t.Fatalf("chunk: %d %s", w.Code, w.Body)
		}
		return res
	}
	if r := chunk(a, b); r.OK != 2 {
		t.Fatalf("first chunk: %+v", r)
	}
	if _, err := e.st.TakeBoxCommand(e.ctx, a, "portal"); err != nil { // the first box's turn is at once
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if e.h.withdrawBulkCommands(w, as(other, "POST", "")); w.Code != 404 {
		t.Errorf("another account's job: %d", w.Code)
	}
	var v bulkJobView
	w = httptest.NewRecorder()
	e.h.withdrawBulkCommands(w, as(owner, "POST", ""))
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 || v.Withdrawn == nil || *v.Withdrawn != 1 {
		t.Fatalf("withdraw: %d %s", w.Code, w.Body)
	}
	if r := chunk(c); r.OK != 0 || len(r.Failed) != 1 || r.Failed[0].Status != 409 {
		t.Errorf("a chunk after it: %+v", r)
	}
	for line, want := range map[int64]string{a: "sent", b: "cancelled"} {
		if list := e.commands(line); len(list) != 1 || list[0].State != want {
			t.Errorf("line %d: %+v, want %s", line, list, want)
		}
	}
	if n := len(e.commands(c)); n != 0 {
		t.Errorf("a line the job did not reach has %d commands", n)
	}
}
