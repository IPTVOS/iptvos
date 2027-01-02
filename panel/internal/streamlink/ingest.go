package streamlink

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// A channel whose source is the operator's own encoder: its main source is
// "ingest:srt" or "ingest:rtmp" (streams.source_url), and the encoder sends
// to the channel's home server, the source server of its list or else the
// first one. That server alone gets what the encoder must show (the key,
// the passphrase, the allowed addresses), and only when its agent says that
// it takes encoders (Report.Ingest); it is the channel's source node, the
// others relay from it. While no encoder sends, the channel's backups play
// like after any source that fails.

const (
	ingestProtocol  = 28 // uplink.Channel.Ingest
	ingestKeyLen    = 24
	ingestPassLen   = 24
	ingestAlphabet  = "abcdefghijkmnpqrstuvwxyz23456789" // no look-alikes: a key is also typed into a hardware encoder
	ingestKeepState = 30 * time.Second                   // a report older than this says nothing of the encoder
)

// isIngest tells whether a channel's main source is an own encoder.
func isIngest(src string) bool { return source.IsIngest(src) }

func ingestSecret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the OS CSPRNG never fails on supported platforms
	}
	for i := range b {
		b[i] = ingestAlphabet[int(b[i])%len(ingestAlphabet)]
	}
	return string(b)
}

// ingestRow is a channel's row of engine_channel_ingest.
type ingestRow struct {
	key, pass string // sealed
	latency   int
	allow     []string
	keyAt     time.Time
}

// ingestRows reads the rows of the channels ids and makes those that are
// missing: a channel gets its key when it is first seen with an own encoder.
func (e *Engine) ingestRows(ctx context.Context, ids []int64) (map[int64]ingestRow, error) {
	out := map[int64]ingestRow{}
	if len(ids) == 0 {
		return out, nil
	}
	read := func() error {
		rows, err := e.d.pool.Query(ctx, `SELECT stream_id, key_enc, passphrase_enc, latency_ms, allow, key_at FROM engine_channel_ingest WHERE stream_id = ANY($1)`, ids)
		if err != nil {
			return err
		}
		var id int64
		var r ingestRow
		_, err = pgx.ForEachRow(rows, []any{&id, &r.key, &r.pass, &r.latency, &r.allow, &r.keyAt}, func() error {
			out[id] = r
			return nil
		})
		return err
	}
	if err := read(); err != nil {
		return nil, err
	}
	missing := false
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			missing = true
			if _, err := e.d.pool.Exec(ctx, `INSERT INTO engine_channel_ingest (stream_id, key_enc) SELECT id, $2 FROM streams WHERE id = $1
				ON CONFLICT (stream_id) DO NOTHING`, id, e.o.Box.Seal(ingestSecret(ingestKeyLen))); err != nil {
				return nil, err
			}
		}
	}
	if missing {
		if err := read(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// open is what the home server is told (nil: a secret cannot be read, or
// the row does not pass the agent's own check).
func (e *Engine) openIngest(r ingestRow) *uplink.Ingest {
	key, err := e.o.Box.Open(r.key)
	if err != nil {
		return nil
	}
	set := &uplink.Ingest{Key: key, LatencyMS: r.latency, Allow: r.allow}
	if r.pass != "" {
		if set.Passphrase, err = e.o.Box.Open(r.pass); err != nil {
			return nil
		}
	}
	if (source.Ingest{Key: set.Key, Passphrase: set.Passphrase, LatencyMS: set.LatencyMS, Allow: set.Allow}).Validate() != nil {
		return nil
	}
	return set
}

// readIngest gives the channels with an own encoder their settings (Build).
func (e *Engine) readIngest(ctx context.Context, chans []liveChannel) error {
	var ids []int64
	for _, c := range chans {
		if isIngest(c.Source) {
			ids = append(ids, c.ID)
		}
	}
	rows, err := e.ingestRows(ctx, ids)
	if err != nil {
		return err
	}
	for i := range chans {
		if r, ok := rows[chans[i].ID]; ok {
			chans[i].Ingest = e.openIngest(r)
		}
	}
	return nil
}

// forIngest is channel c as a server gets it: its home server with what the
// encoder must show; an agent that takes no encoders without the encoder's
// source, which it would refuse the whole channel for (false: it has no
// other source).
func forIngest(c uplink.Channel, set *uplink.Ingest, takes, home bool) (uplink.Channel, bool) {
	if len(c.Sources) == 0 || !isIngest(c.Sources[0].URL) {
		return c, true
	}
	if !takes {
		c.Sources = c.Sources[1:]
		return c, len(c.Sources) > 0
	}
	if home {
		c.Ingest = set
	}
	return c, true
}

// ChannelIngest is a channel's own encoder for the editor: where it sends
// to and what the home server sees of it. The key and the passphrase are in
// Key and Passphrase only for those who may change the channel.
type ChannelIngest struct {
	Protocol   string `json:"protocol"` // "srt" or "rtmp"
	ServerID   uint32 `json:"server_id"`
	ServerName string `json:"server_name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	// State: "receiving", "waiting", "no_server" (the channel has no stream
	// server), "offline" (its home server is not connected), "update_agent"
	// (the server's agent takes no encoders), "port" (Error: why the port
	// does not listen) or "secret" (the key cannot be read: make a new one).
	State   string                `json:"state"`
	Error   string                `json:"error"`
	Since   *time.Time            `json:"since"`
	Addr    string                `json:"addr"`
	Bps     int64                 `json:"bps"`
	Tracks  *uplink.Tracks        `json:"tracks"`
	RTTMS   int                   `json:"rtt_ms"`
	Lost    uint64                `json:"lost"`
	Dropped uint64                `json:"dropped"`
	Refused *uplink.IngestRefusal `json:"refused"`
	// ServerRefused: the server's last refused attempt with a key that is no
	// channel's (an encoder with a mistyped or an old key shows up here).
	ServerRefused *uplink.IngestRefusal `json:"server_refused"`
	Encrypted     bool                  `json:"encrypted"`
	LatencyMS     int                   `json:"latency_ms"`
	Allow         []string              `json:"allow"`
	KeyAt         time.Time             `json:"key_at"`

	Key        string `json:"key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

// ingestHome is the home server of a channel with an own encoder: the
// source server of its list, else the first of it (0: it has no list).
func ingestHome(conf chanConf) uint32 {
	for _, s := range conf.Servers {
		if s.Source {
			return s.ID
		}
	}
	if len(conf.Servers) > 0 {
		return conf.Servers[0].ID
	}
	return 0
}

// ingestState fills in where channel id's encoder sends to and what its
// home server reports of it.
func (e *Engine) ingestState(id int64, out *ChannelIngest, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	ch := chanID(id)
	home := ingestHome(e.confs[id])
	s, ok := e.servers[home]
	if home == 0 || !ok {
		out.State = "no_server"
		return
	}
	out.ServerID, out.ServerName = home, s.Name
	if u, err := url.Parse(s.PlayURL); err == nil {
		out.Host = u.Hostname()
	}
	l := e.live[home]
	switch {
	case l == nil || !l.connected || now.Sub(l.repAt) > ingestKeepState:
		out.State = "offline"
		return
	case l.rep.Ingest == nil:
		out.State = "update_agent"
		return
	}
	rep := l.rep.Ingest
	out.Port = rep.SRTPort
	if out.Protocol == "rtmp" {
		out.Port = rep.RTMPPort
	}
	out.State, out.ServerRefused = "waiting", rep.Refused
	if msg := rep.Errors[out.Protocol]; msg != "" {
		out.State, out.Error = "port", msg
	}
	for _, st := range rep.Channels {
		if st.Channel != ch {
			continue
		}
		out.Refused = st.Refused
		if st.Receiving {
			out.State, out.Since, out.Addr, out.Bps, out.Tracks = "receiving", st.Since, st.Addr, st.Bps, st.Tracks
			out.RTTMS, out.Lost, out.Dropped = st.RTTMS, st.Lost, st.Dropped
		}
	}
}

// IngestServers tells, for the channels ids, which have an own encoder that
// sends to one of the servers from: moving them away changes the address
// the encoder must send to.
func (e *Engine) IngestServers(ids []int64, from func(uint32) bool) []int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []int64
	for _, id := range ids {
		if c, ok := e.chanInfo[chanID(id)]; ok && isIngest(c.Source) && from(ingestHome(e.confs[id])) {
			out = append(out, id)
		}
	}
	return out
}

// ---- admin API ---------------------------------------------------------------

func (a api) registerIngest(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /api/admin/engine/channels/{id}/ingest", protect(a.ingestGet))
	mux.HandleFunc("PUT /api/admin/engine/channels/{id}/ingest", protect(a.ingestSave))
	mux.HandleFunc("POST /api/admin/engine/channels/{id}/ingest/secrets", protect(a.ingestSecrets))
	mux.HandleFunc("POST /api/admin/engine/channels/{id}/ingest/new-key", protect(a.ingestNewKey))
}

// ingestOf reads channel id's own encoder; secrets: with the key and the
// passphrase.
func (a api) ingestOf(ctx context.Context, id int64, secrets bool) (*ChannelIngest, error) {
	var src string
	err := a.e.d.pool.QueryRow(ctx, `SELECT source_url FROM streams WHERE id = $1 AND stream_type = 'live'`, id).Scan(&src)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !isIngest(src) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := a.e.ingestRows(ctx, []int64{id})
	if err != nil {
		return nil, err
	}
	r := rows[id]
	out := &ChannelIngest{Protocol: source.IngestProto(src), Encrypted: r.pass != "", LatencyMS: r.latency, Allow: append([]string{}, r.allow...), KeyAt: r.keyAt}
	a.e.ingestState(id, out, time.Now())
	set := a.e.openIngest(r)
	if set == nil {
		out.State = "secret"
	} else if secrets {
		out.Key, out.Passphrase = set.Key, set.Passphrase
	}
	return out, nil
}

func (a api) ingestAnswer(w http.ResponseWriter, r *http.Request, secrets bool) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	out, err := a.ingestOf(r.Context(), id, secrets)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, out)
}

// ingestGet is the state without the secrets: a read, which every role has.
func (a api) ingestGet(w http.ResponseWriter, r *http.Request) { a.ingestAnswer(w, r, false) }

// ingestSecrets is the state with the key and the passphrase. It is a POST
// so that only those who may change the channel get them.
func (a api) ingestSecrets(w http.ResponseWriter, r *http.Request) { a.ingestAnswer(w, r, true) }

// ingestSave changes the settings: encryption on or off (a passphrase is
// made, or dropped), the latency, the allowed addresses.
func (a api) ingestSave(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Encrypted bool     `json:"encrypted"`
		LatencyMS int      `json:"latency_ms"`
		Allow     []string `json:"allow"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	cur, err := a.ingestOf(r.Context(), id, false)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	allow := []string{}
	for _, v := range in.Allow {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(allow, v) {
			allow = append(allow, v)
		}
	}
	bad := len(allow) > source.IngestAllowMax
	for _, v := range allow {
		if _, err := source.ParseAllow(v); err != nil {
			bad = true
		}
	}
	if bad {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.ingest_allow")
		return
	}
	if in.LatencyMS < 0 || in.LatencyMS > int(source.IngestLatencyMax/time.Millisecond) {
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.ingest_latency")
		return
	}
	if cur.Protocol != "srt" { // RTMP has neither
		in.Encrypted, in.LatencyMS = false, 0
	}
	pass := ""
	if in.Encrypted && !cur.Encrypted {
		pass = a.e.o.Box.Seal(ingestSecret(ingestPassLen))
	}
	if _, err := a.e.d.pool.Exec(r.Context(), `UPDATE engine_channel_ingest SET latency_ms = $2, allow = $3,
		passphrase_enc = CASE WHEN NOT $4 THEN '' WHEN $5 <> '' THEN $5 ELSE passphrase_enc END WHERE stream_id = $1`,
		id, in.LatencyMS, allow, in.Encrypted, pass); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.Replan(r.Context())
	a.ingestAnswer(w, r, true)
}

// ingestNewKey makes a new key, and a new passphrase where there is one.
// The encoder that sends with the old ones is cut off with the next plan.
func (a api) ingestNewKey(w http.ResponseWriter, r *http.Request) {
	id, err := streamID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.ingestOf(r.Context(), id, false); err != nil {
		a.fail(w, r, err)
		return
	}
	if _, err := a.e.d.pool.Exec(r.Context(), `UPDATE engine_channel_ingest SET key_enc = $2, key_at = now(),
		passphrase_enc = CASE WHEN passphrase_enc = '' THEN '' ELSE $3 END WHERE stream_id = $1`,
		id, a.e.o.Box.Seal(ingestSecret(ingestKeyLen)), a.e.o.Box.Seal(ingestSecret(ingestPassLen))); err != nil {
		a.fail(w, r, err)
		return
	}
	a.e.Replan(r.Context())
	a.ingestAnswer(w, r, true)
}
