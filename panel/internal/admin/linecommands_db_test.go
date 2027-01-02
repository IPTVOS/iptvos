package admin

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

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
	own, below, foreign := e.box("cown", res), e.box("cbelow", sub), e.box("cforeign", other)
	for _, c := range []struct {
		by   *store.Admin
		line int64
		kind string
		want int
	}{{res, own, "reload", 201}, {res, below, "restart", 201}, {res, foreign, "reload", 404}, {sub, own, "reload", 404}, {owner, foreign, "reload", 201}, {owner, own, "restart", 201}} {
		if got := e.call(e.h.sendLineCommand, c.by, "POST", c.line, `{"kind":"`+c.kind+`"}`, nil); got != c.want {
			t.Errorf("%s: %s to %d: %d, want %d", c.by.Username, c.kind, c.line, got, c.want)
		}
	}
	if c := e.call(e.h.lineCommands, res, "GET", foreign, "", nil); c != 404 {
		t.Errorf("reading another's commands: %d", c)
	}
	var list commandsReply
	if c := e.call(e.h.lineCommands, res, "GET", own, "", &list); c != 200 || list.Online || len(list.Commands) != 2 ||
		list.Commands[0].SentBy != "" || list.Commands[1].SentBy != res.Username || list.Commands[1].State != "waiting" {
		t.Errorf("the reseller reads: %d %+v", c, list)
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
// does not have or an adult one, the same command twice while it waits, a
// second restart within the gap (also once the box took the first), too many
// sends an hour.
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
	refused("the same channel again", owner, a, fmt.Sprintf(`{"kind":"channel","stream_id":%d}`, ch), 409, "error.box_command_waiting")
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, `{"kind":"restart"}`, nil); c != 201 {
		t.Fatalf("restart: %d", c)
	}
	refused("restart again", second, a, `{"kind":"restart"}`, 409, "error.box_restart_recent")
	for { // the box takes all of it
		if _, err := e.st.TakeBoxCommand(e.ctx, a, "portal"); err != nil {
			break
		}
	}
	refused("restart after the box took it", owner, a, `{"kind":"restart"}`, 409, "error.box_restart_recent")
	if c := e.call(e.h.sendLineCommand, owner, "POST", a, fmt.Sprintf(`{"kind":"channel","stream_id":%d}`, ch), nil); c != 201 {
		t.Errorf("the channel once more after the box took it: %d", c)
	}

	// a mass action is one send, and its boxes have their turns one after another
	bulk := fmt.Sprintf(`{"ids":[%d,%d,%d],"action":"box_command","command":"restart"}`, a, b, plain)
	var r bulkResult
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, &r); c != 200 || r.OK != 1 || r.NoBox != 1 || len(r.Failed) != 1 || r.Failed[0].ID != a {
		t.Fatalf("mass restart: %d %+v", c, r)
	}
	if list := e.commands(b); len(list) != 1 || list[0].NotBefore.Sub(list[0].CreatedAt) < 50*time.Millisecond {
		t.Errorf("the second box of a mass action waits its turn: %+v", list)
	}
	for range lineCommandsPerHour - 8 { // eight counted so far
		if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, nil); c != 200 {
			t.Fatalf("mass command: %d", c)
		}
	}
	refused("too often", owner, b, `{"kind":"reload"}`, 429, "error.line_command_rate")
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, nil); c != 429 {
		t.Errorf("mass command too often: %d", c)
	}
	refused("another sender is not held back", second, b, `{"kind":"restart"}`, 409, "error.box_restart_recent")
}
