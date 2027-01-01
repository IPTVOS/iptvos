package streamlink

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Sending a channel to other platforms over RTMP (YouTube, a partner's
// server): one of the channel's stream servers keeps it running and publishes
// it (agent/push.go). Which one is chosen here, one at a time: a platform
// takes one sender per stream key.

const (
	pushProtocol = 28 // uplink.Channel.Push
	maxPushes    = 5  // per channel
)

// ChannelPush is a place a channel is sent to. Its stream key is never given
// out again.
type ChannelPush struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"` // without the stream key
	Enabled bool   `json:"enabled"`
	// State is how it does now: "off", "starting", "sending", "failed" (Error;
	// it is tried again) or "no_server" (none that can send runs the channel).
	State      string     `json:"state"`
	Since      *time.Time `json:"since"`
	Error      string     `json:"error"`
	Bytes      int64      `json:"bytes"`
	ServerName string     `json:"server_name"`

	stream int64
	key    string // sealed
}

// pushTarget is the address FFmpeg publishes to.
func pushTarget(url, key string) string { return strings.TrimRight(url, "/") + "/" + key }

// checkPush cleans and checks what an operator entered; key may be empty.
func checkPush(name, rawURL, key string) (string, string, string, bool) {
	name, rawURL, key = strings.Join(strings.Fields(name), " "), strings.TrimRight(strings.TrimSpace(rawURL), "/"), strings.TrimSpace(key)
	u, err := url.Parse(rawURL)
	ok := err == nil && name != "" && len([]rune(name)) <= 100 && len(rawURL) <= 500 && len(key) <= 500 &&
		(u.Scheme == "rtmp" || u.Scheme == "rtmps") && u.Hostname() != "" && strings.Trim(u.Path, "/") != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && // what is secret goes into the key
		!strings.ContainsFunc(rawURL+key, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	return name, rawURL, key, ok
}

const pushCols = `id, stream_id, name, url, stream_key_enc, enabled`

func scanPush(row pgx.CollectableRow) (p ChannelPush, err error) {
	err = row.Scan(&p.ID, &p.stream, &p.Name, &p.URL, &p.key, &p.Enabled)
	return p, err
}

// pushes lists the pushes of channel id; 0: the switched on ones of all.
func (d db) pushes(ctx context.Context, id int64) ([]ChannelPush, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+pushCols+` FROM engine_channel_pushes WHERE CASE WHEN $1 = 0 THEN enabled ELSE stream_id = $1 END ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanPush)
}

// readPushes is the switched on pushes by channel, and what the servers are
// told of them.
func (e *Engine) readPushes(ctx context.Context) (map[string][]ChannelPush, map[string][]uplink.PushTarget, error) {
	list, err := e.d.pushes(ctx, 0)
	if err != nil {
		return nil, nil, err
	}
	by, targets := map[string][]ChannelPush{}, map[string][]uplink.PushTarget{}
	for _, p := range list {
		key, err := e.o.Box.Open(p.key)
		if err != nil {
			e.log.Warn("a channel is not sent: its stream key cannot be read (SECRET_KEY changed?)", "channel", p.stream, "push", p.ID)
			continue
		}
		ch := chanID(p.stream)
		by[ch] = append(by[ch], p)
		targets[ch] = append(targets[ch], uplink.PushTarget{ID: p.ID, URL: pushTarget(p.URL, key)})
	}
	return by, targets, nil
}

// pushServer is the server that sends a channel: the one that does now while
// it can, else the source node, else the first of the order that can; 0: none.
func pushServer(plan *seed.Plan, current uint32, order []uint32, can func(uint32) bool) uint32 {
	if current != 0 && can(current) {
		return current
	}
	if plan != nil && plan.Seed != "" {
		if id := uint32(lbNum(plan.Seed)); can(id) {
			return id
		}
	}
	for _, id := range order {
		if can(id) {
			return id
		}
	}
	return 0
}

// pushing is the server that sent channel ch last, also over a restart of
// the panel: the connected servers' reports name it (e.mu held).
func (e *Engine) pushing(ch string) uint32 {
	if id := e.pushAt[ch]; id != 0 {
		return id
	}
	for id, l := range e.live {
		if l.connected && slices.ContainsFunc(l.rep.Pushes, func(p uplink.PushState) bool { return p.Channel == ch }) {
			return id
		}
	}
	return 0
}

// pushState fills in how p does now (e.mu held).
func (e *Engine) pushState(p *ChannelPush, now time.Time) {
	p.State = "off"
	ch := chanID(p.stream)
	if !p.Enabled || len(e.chanSrc[ch]) == 0 { // switched off, or the channel is stopped
		return
	}
	id := e.pushAt[ch]
	l := e.live[id]
	if id == 0 || l == nil || !l.connected {
		p.State = "no_server"
		return
	}
	p.State, p.ServerName = uplink.PushStarting, e.servers[id].Name
	if now.Sub(l.repAt) > reportFresh {
		return
	}
	for _, s := range l.rep.Pushes {
		if s.ID == p.ID {
			p.State, p.Since, p.Error, p.Bytes = s.State, &s.Since, s.Error, s.Bytes
		}
	}
}

// pushAlarms feeds the pushes' states to the alarms (recordTick; e.mu held).
func (e *Engine) pushAlarms(now time.Time, set func(key, state string, build func() alert.Event)) {
	for ch, list := range e.pushes {
		info, ok := e.chanInfo[ch]
		if !ok {
			continue
		}
		for _, p := range list {
			e.pushState(&p, now)
			state := ""
			if p.State == uplink.PushFailed || p.State == "no_server" {
				state = p.State
			}
			set("push/"+strconv.FormatInt(p.ID, 10), state, func() alert.Event {
				return alert.Event{Level: alert.LevelWarning, Key: "notify.push_" + state, Link: "/channels/" + strings.TrimPrefix(ch, "c"),
					Args: map[string]string{"channel": info.Name, "name": p.Name, "error": p.Error}}
			})
		}
	}
}

// ---- admin API ---------------------------------------------------------------

func (a api) registerPushes(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/channels/{id}/pushes", protect(a.pushList))
	mux.HandleFunc("POST /api/admin/engine/channels/{id}/pushes", protect(a.pushSave))
	mux.HandleFunc("PUT /api/admin/engine/channels/{id}/pushes/{push}", protect(a.pushSave))
	mux.HandleFunc("DELETE /api/admin/engine/channels/{id}/pushes/{push}", protect(a.pushDelete))
}

func (a api) pushList(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	list, err := a.e.d.pushes(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	now := time.Now()
	a.e.mu.Lock()
	for i := range list {
		a.e.pushState(&list[i], now)
	}
	a.e.mu.Unlock()
	httpx.JSON(w, http.StatusOK, map[string]any{"pushes": append([]ChannelPush{}, list...), "max": maxPushes})
}

// pushSave adds a push, or changes one: an empty stream_key keeps the one it
// has, as long as the address stays (a key never goes to another place by
// itself).
func (a api) pushSave(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		StreamKey string `json:"stream_key"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	name, addr, key, ok := checkPush(in.Name, in.URL, in.StreamKey)
	if !ok {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.push_url")
		return
	}
	on := in.Enabled == nil || *in.Enabled
	sealed := ""
	if key != "" {
		sealed = a.e.o.Box.Seal(key)
	}
	if r.PathValue("push") == "" {
		if key == "" {
			httpx.Error(w, r, a.b, http.StatusBadRequest, "error.push_key")
			return
		}
		tag, err := a.e.d.pool.Exec(r.Context(), `INSERT INTO engine_channel_pushes (stream_id, name, url, stream_key_enc, enabled)
			SELECT s.id, $2, $3, $4, $5 FROM streams s WHERE s.id = $1 AND s.stream_type = 'live'
				AND (SELECT count(*) FROM engine_channel_pushes p WHERE p.stream_id = s.id) < $6`, id, name, addr, sealed, on, maxPushes)
		if err != nil || tag.RowsAffected() == 0 {
			a.fail(w, r, cmpErr(err, errNotFound))
			return
		}
	} else {
		push, err := pushID(r)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		var was string
		err = a.e.d.pool.QueryRow(r.Context(), `SELECT url FROM engine_channel_pushes WHERE id = $1 AND stream_id = $2`, push, id).Scan(&was)
		if errors.Is(err, pgx.ErrNoRows) {
			err = errNotFound
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if key == "" && was != addr {
			httpx.Error(w, r, a.b, http.StatusBadRequest, "error.push_key")
			return
		}
		tag, err := a.e.d.pool.Exec(r.Context(), `UPDATE engine_channel_pushes SET name = $3, url = $4, enabled = $5,
			stream_key_enc = CASE WHEN $6 = '' THEN stream_key_enc ELSE $6 END
			WHERE id = $1 AND stream_id = $2 AND ($6 <> '' OR url = $4)`, push, id, name, addr, on, sealed)
		if err != nil || tag.RowsAffected() == 0 {
			a.fail(w, r, cmpErr(err, errNotFound))
			return
		}
	}
	a.e.Replan(r.Context())
	a.pushList(w, r)
}

func (a api) pushDelete(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	push, err := pushID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	tag, err := a.e.d.pool.Exec(r.Context(), `DELETE FROM engine_channel_pushes WHERE id = $1 AND stream_id = $2`, push, id)
	if err != nil || tag.RowsAffected() == 0 {
		a.fail(w, r, cmpErr(err, errNotFound))
		return
	}
	a.e.Replan(r.Context())
	a.pushList(w, r)
}

func pushID(r *http.Request) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue("push"), 10, 64)
	if err != nil || n <= 0 {
		return 0, errNotFound
	}
	return n, nil
}
