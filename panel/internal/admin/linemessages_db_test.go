package admin

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// box makes a line with a set-top box.
func (e *lineEnv) box(name string, owner *store.Admin) int64 {
	e.t.Helper()
	d := words.Digits(6)
	u, err := e.st.CreateUser(e.ctx, store.NewUser{Username: name + e.sfx, Status: "active", MaxConnections: 1, Kind: "mag", OwnerID: &owner.ID,
		MACs: []string{"00:1A:79:" + d[:2] + ":" + d[2:4] + ":" + d[4:]}}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return u.ID
}

func (e *lineEnv) messages(id int64) []store.BoxMessage {
	e.t.Helper()
	list, err := e.st.BoxMessages(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return list
}

// Resellers send to their and their sub-resellers' lines only; to them another
// line does not exist, one by one and in a mass message.
func TestLineMessageRights(t *testing.T) {
	e := newLineEnv(t)
	owner, res, other := e.account("mowner", "owner", 0), e.account("mres", store.RoleReseller, 0), e.account("mother", store.RoleReseller, 0)
	sub := e.account("msub", store.RoleReseller, 0)
	if _, err := e.pool.Exec(e.ctx, `UPDATE admins SET parent_id = $2 WHERE id = $1`, sub.ID, res.ID); err != nil {
		t.Fatal(err)
	}
	own, below, foreign := e.box("mown", res), e.box("mbelow", sub), e.box("mforeign", other)
	body := `{"text":"Hello"}`
	for _, c := range []struct {
		by   *store.Admin
		line int64
		want int
	}{{res, own, 201}, {res, below, 201}, {res, foreign, 404}, {sub, own, 404}, {owner, foreign, 201}, {owner, own, 201}} {
		if got := e.call(e.h.sendLineMessage, c.by, "POST", c.line, body, nil); got != c.want {
			t.Errorf("%s to %d: %d, want %d", c.by.Username, c.line, got, c.want)
		}
	}
	if c := e.call(e.h.lineMessages, res, "GET", foreign, "", nil); c != 404 {
		t.Errorf("reading another's messages: %d", c)
	}
	var list []store.BoxMessage
	if c := e.call(e.h.lineMessages, res, "GET", own, "", &list); c != 200 || len(list) != 2 || list[0].SentBy != "" || list[1].SentBy != res.Username {
		t.Errorf("the reseller reads: %d %+v", c, list)
	}
	if e.call(e.h.lineMessages, owner, "GET", own, "", &list); list[0].SentBy != owner.Username {
		t.Errorf("the team reads: %+v", list)
	}

	plain := e.line("mplain", res, e.pkg("mplain", 1, 1), 1, 5)
	ids, _ := json.Marshal([]int64{own, below, foreign, plain})
	var r bulkResult
	if c := e.call(e.h.bulkLines, res, "POST", 0, fmt.Sprintf(`{"ids":%s,"action":"message","text":"To all","days":1}`, ids), &r); c != 200 ||
		r.OK != 2 || r.NoBox != 1 || len(r.Failed) != 1 || r.Failed[0].ID != foreign || r.Failed[0].Status != 404 {
		t.Errorf("mass message: %d %+v", c, r)
	}
	if n := len(e.messages(foreign)); n != 1 { // the owner's
		t.Errorf("the other reseller's line has %d messages", n)
	}
}

// Limits: length, waiting time, messages waiting per line, messages per sender
// and hour (a mass message is one); lines without a box are refused.
func TestLineMessageLimits(t *testing.T) {
	e := newLineEnv(t)
	owner, second := e.account("lowner", "owner", 0), e.account("lsecond", "admin", 0)
	a, b, plain := e.box("la", owner), e.box("lb", owner), e.line("lplain", owner, e.pkg("lplain", 1, 1), 1, 5)
	refused := func(what string, by *store.Admin, line int64, body string, status int, code string) {
		t.Helper()
		var r errReply
		if c := e.call(e.h.sendLineMessage, by, "POST", line, body, &r); c != status || r.Error.Code != code {
			t.Errorf("%s: %d %q, want %d %q", what, c, r.Error.Code, status, code)
		}
	}
	refused("no text", owner, a, `{"text":" \u0000\n "}`, 400, "error.line_message_length")
	refused("too long", owner, a, `{"text":"`+strings.Repeat("ü", store.BoxMessageMax+1)+`"}`, 400, "error.line_message_length")
	refused("too many days", owner, a, `{"text":"x","days":31}`, 400, "error.bad_request")
	refused("no box", owner, plain, `{"text":"x"}`, 409, errNoBox)

	for i := range store.BoxMessagePending {
		if c := e.call(e.h.sendLineMessage, owner, "POST", a, `{"text":"`+strings.Repeat("ü", store.BoxMessageMax)+`"}`, nil); c != 201 {
			t.Fatalf("message %d: %d", i+1, c)
		}
	}
	refused("line full", owner, a, `{"text":"x"}`, 409, "error.line_messages_full")
	if _, err := e.st.TakeBoxMessage(e.ctx, a); err != nil {
		t.Fatal(err)
	}
	if c := e.call(e.h.sendLineMessage, owner, "POST", a, `{"text":"x"}`, nil); c != 201 { // seven counted so far
		t.Errorf("after the box took one: %d", c)
	}

	bulk := fmt.Sprintf(`{"ids":[%d,%d],"action":"message","text":"x"}`, b, plain)
	for range lineMessagesPerHour - store.BoxMessagePending - 2 {
		if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, nil); c != 200 {
			t.Fatalf("mass message: %d", c)
		}
	}
	refused("too often", owner, b, `{"text":"x"}`, 429, "error.line_message_rate")
	if c := e.call(e.h.bulkLines, owner, "POST", 0, bulk, nil); c != 429 {
		t.Errorf("mass message too often: %d", c)
	}
	refused("another sender is not held back", second, b, `{"text":"x"}`, 409, "error.line_messages_full")
}
