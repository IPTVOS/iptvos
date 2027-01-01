package xtream

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// emptyEvents is what a box with nothing to show has always been answered.
const emptyEvents = `{"additional_services_on":"1","data":[],"msgs":0}`

const pollEvents = "type=watchdog&action=get_events&cur_play_type=1&event_active_id=0&init=0"

type boxEvent struct {
	Msgs        int             `json:"msgs"`
	ID          int64           `json:"id"`
	Event       string          `json:"event"`
	Msg         string          `json:"msg"`
	NeedConfirm int             `json:"need_confirm"`
	Reboot      *int            `json:"reboot_after_ok"`
	Data        json.RawMessage `json:"data"`
}

func (p *playerPanel) setting(key string, v any) {
	p.Helper()
	if _, err := p.h.set.Update(context.Background(), map[string]any{key: v}); err != nil {
		p.Fatal(err)
	}
}

// boxPanel is a panel without a broadcast, with the usual expiry notice.
func boxPanel(t *testing.T) *playerPanel {
	p := newPlayerPanel(t)
	was := p.h.set.Get()
	p.Cleanup(func() {
		_, _ = p.h.set.Update(context.Background(), map[string]any{"broadcast_message": was.BroadcastMessage, "expiry_notice_days": float64(was.ExpiryNoticeDays)})
	})
	p.setting("broadcast_message", "")
	p.setting("expiry_notice_days", 7.0)
	return p
}

func (p *playerPanel) send(u *store.User, text string, wait time.Duration) *store.BoxMessage {
	p.Helper()
	m, err := p.st.SendBoxMessage(context.Background(), u.ID, text, nil, time.Now().Add(wait))
	if err != nil {
		p.Fatal(err)
	}
	if err := BoxMessageSent(context.Background(), p.h.c, u.ID); err != nil {
		p.Fatal(err)
	}
	return m
}

func (p *playerPanel) empty(call func(string, any), query string) {
	p.Helper()
	var raw json.RawMessage
	if call(query, &raw); string(raw) != emptyEvents {
		p.Errorf("%s: %s, want the empty answer", query, raw)
	}
}

// A message reaches the box once, in the shape boxes read; confirming it is
// answered like a poll without news, and a box without messages hears exactly
// what it did before there were any.
func TestBoxMessageEvent(t *testing.T) {
	p := boxPanel(t)
	box, other := p.line("mag", ""), p.line("mag", "")
	call, callOther := p.portal(box), p.portal(other)
	p.empty(call, pollEvents)
	p.empty(call, "type=stb&action=get_events")

	m := p.send(box, "First line\nsecond", time.Hour)
	p.send(box, "Another one", time.Hour)
	p.empty(call, "type=watchdog&action=confirm_event&event_active_id=0") // only a poll takes a message
	var ev, in boxEvent
	call(pollEvents, &ev)
	if ev.Msgs != 1 || ev.ID != m.ID || ev.Event != "send_msg" || ev.NeedConfirm != 1 || ev.Reboot == nil || *ev.Reboot != 0 || ev.Msg != "First line\nsecond" {
		t.Fatalf("event: %+v", ev)
	}
	if err := json.Unmarshal(ev.Data, &in); err != nil {
		t.Fatal(err)
	}
	if ev.Data = nil; !reflect.DeepEqual(ev, in) {
		t.Errorf("in data %+v, beside it %+v", in, ev)
	}
	p.empty(call, "type=watchdog&action=get_events&event_active_id=1") // the first is still on the screen
	p.empty(call, "type=watchdog&action=confirm_event&event_active_id=1")
	if call(pollEvents, &ev); ev.Msg != "Another one" {
		t.Errorf("the second message: %+v", ev)
	}
	p.empty(call, pollEvents)
	p.empty(p.portal(box), pollEvents) // the box started again
	p.empty(callOther, pollEvents)

	list, err := p.st.BoxMessages(context.Background(), box.ID)
	if err != nil || len(list) != 2 || list[1].State != "delivered" || list[1].DeliveredAt == nil {
		t.Errorf("sent messages: %+v %v", list, err)
	}
}

// Polls without news read Redis only: a row the panel was not told of stays
// unseen until something is sent.
func TestBoxPollsWithoutDatabase(t *testing.T) {
	p := boxPanel(t)
	p.setting("broadcast_message", "Tonight")
	box := p.line("mag", "")
	call := p.portal(box)
	var ev boxEvent
	if call(pollEvents, &ev); ev.Msg != "Tonight" {
		t.Fatalf("broadcast: %+v", ev)
	}
	p.empty(call, pollEvents)
	p.insert(`INSERT INTO box_messages (user_id, text, expires_at) VALUES ($1, 'quiet', now() + interval '1 hour')`, box.ID)
	p.empty(call, pollEvents)
	if err := BoxMessageSent(context.Background(), p.h.c, box.ID); err != nil {
		t.Fatal(err)
	}
	if call(pollEvents, &ev); ev.Msg != "quiet" {
		t.Errorf("after the mark: %+v", ev)
	}
}

// The broadcast and the expiry notice come once per text, the notice in the
// line's language and under the conditions of apps.
func TestBoxNotices(t *testing.T) {
	p := boxPanel(t)
	box := p.line("mag", "")
	p.setLine(box, `lang_preference = 'de', exp_date = now() + interval '30 days'`)
	call := p.portal(box)
	p.empty(call, pollEvents)

	p.setLine(box, `exp_date = now() + interval '3 days'`)
	var ev boxEvent
	if call(pollEvents, &ev); !strings.Contains(ev.Msg, "Abonnement läuft am") {
		t.Errorf("expiry notice: %+v", ev)
	}
	p.empty(call, pollEvents)
	p.setLine(box, `exp_date = now() + interval '5 days'`) // another date, another text
	if call(pollEvents, &ev); !strings.Contains(ev.Msg, "Abonnement läuft am") {
		t.Errorf("new end date: %+v", ev)
	}
	p.empty(call, pollEvents)

	for _, text := range []string{"Maintenance tonight", "Maintenance tomorrow"} {
		p.setting("broadcast_message", text)
		if call(pollEvents, &ev); ev.Msg != text {
			t.Errorf("broadcast: %+v, want %q", ev, text)
		}
		p.empty(call, pollEvents)
	}
	// back to a text it knows, with the cache gone
	p.setting("broadcast_message", "Maintenance tonight")
	if err := p.h.c.KVDel(context.Background(), boxStateKey(box.ID)); err != nil {
		t.Fatal(err)
	}
	p.empty(call, pollEvents)
}

// A message that waited too long is not shown, nor is one on a line that may
// not watch.
func TestBoxMessageTooLate(t *testing.T) {
	p := boxPanel(t)
	box := p.line("mag", "")
	call := p.portal(box)
	p.send(box, "gone", time.Hour)
	if _, err := p.pool.Exec(context.Background(), `UPDATE box_messages SET expires_at = now() - interval '1 second' WHERE user_id = $1`, box.ID); err != nil {
		t.Fatal(err)
	}
	p.empty(call, pollEvents)
	if list, err := p.st.BoxMessages(context.Background(), box.ID); err != nil || len(list) != 1 || list[0].State != "expired" {
		t.Errorf("state: %+v %v", list, err)
	}
	p.send(box, "for later", time.Hour)
	p.setLine(box, `exp_date = now() - interval '1 day'`)
	p.empty(call, pollEvents)
	p.setLine(box, `exp_date = NULL`)
	var ev boxEvent
	if call(pollEvents, &ev); ev.Msg != "for later" {
		t.Errorf("after the renewal: %+v", ev)
	}
}

// Two requests at the same moment do not both get a message.
func TestBoxMessageTakenOnce(t *testing.T) {
	p := boxPanel(t)
	box := p.line("mag", "")
	p.send(box, "once", time.Hour)
	var wg sync.WaitGroup
	got := make(chan int64, 8)
	for range 8 {
		wg.Go(func() {
			if m, err := p.st.TakeBoxMessage(context.Background(), box.ID); err == nil {
				got <- m.ID
			}
		})
	}
	wg.Wait()
	if len(got) != 1 {
		t.Errorf("taken %d times", len(got))
	}
}

// The panel's own portal gets messages with its ping, when it asks for them.
func TestBoxMessageByPing(t *testing.T) {
	p := boxPanel(t)
	ctx := context.Background()
	box := p.line("mag", "")
	devs, err := p.st.LineDevices(ctx, box.ID)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := p.st.EnsurePortalToken(ctx, box)
	if err != nil {
		t.Fatal(err)
	}
	w := p.do("POST", "/s/"+tok+"/stb/api/login", url.Values{"mac": {devs[0].MAC}, "sn": {"B1"}, "model": {"MAG250"}, "device_id": {"d1"}})
	var in struct{ Username, Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &in); err != nil || in.Token == "" {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	ping := "/stb/api/ping?username=" + in.Username + "&password=" + in.Token
	quiet := func(target string) {
		t.Helper()
		if w := p.do("GET", target, nil); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
			t.Errorf("ping: %d %s", w.Code, w.Body)
		}
	}
	quiet(ping + "&messages=1")
	p.send(box, `<b onclick="x()">Hello</b>`, time.Hour)
	quiet(ping) // a page loaded before it knew messages
	w = p.do("GET", ping+"&messages=1", nil)
	var out struct{ Message boxText }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Message.Text != `<b onclick="x()">Hello</b>` {
		t.Errorf("message: %d %s", w.Code, w.Body)
	}
	quiet(ping + "&messages=1")
}

// Messages go with their line, old ones with the cleanup; the broadcast of now
// stays noted however long it is up.
func TestBoxMessagesCleanedUp(t *testing.T) {
	p := boxPanel(t)
	ctx := context.Background()
	box := p.line("mag", "")
	p.insert(`INSERT INTO box_messages (user_id, text, created_at, expires_at) VALUES ($1, 'old', now() - interval '40 days', now() - interval '33 days')`, box.ID)
	p.insert(`INSERT INTO box_messages (user_id, text, expires_at) VALUES ($1, 'new', now() + interval '1 day')`, box.ID)
	if _, err := p.pool.Exec(ctx, `INSERT INTO box_notices (user_id, key, shown_at) SELECT $1, k, now() - interval '200 days' FROM unnest($2::text[]) k`,
		box.ID, []string{store.BroadcastNotice("now"), store.BroadcastNotice("then")}); err != nil {
		t.Fatal(err)
	}
	if err := p.st.PruneBoxMessages(ctx, "now"); err != nil {
		t.Fatal(err)
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := p.pool.QueryRow(ctx, sql, box.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	messages, notices := `SELECT count(*) FROM box_messages WHERE user_id = $1`, `SELECT count(*) FROM box_notices WHERE user_id = $1`
	if m, n := count(messages), count(notices); m != 1 || n != 1 {
		t.Errorf("after the cleanup: %d messages, %d notices, want 1 and 1", m, n)
	}
	if _, err := p.st.DeleteUser(ctx, box.ID); err != nil {
		t.Fatal(err)
	}
	if m, n := count(messages), count(notices); m != 0 || n != 0 {
		t.Errorf("after the line: %d messages, %d notices", m, n)
	}
}
