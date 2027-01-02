package streamlink

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestChannelFromOwnEncoder: a channel whose source is the operator's
// encoder gets a key, its home server listens, and the editor is told where
// the encoder sends to and what it does. Its backup plays until the encoder
// sends and again when it stops; a wrong key, a second encoder and the old
// key after a new one are refused, and the operator sees it.
func TestChannelFromOwnEncoder(t *testing.T) {
	r := newRig(t)
	backup := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(backup.Close)
	ch := r.tempChannel("own", source.IngestSRT, 0)
	if _, err := r.st.Pool().Exec(r.ctx, `INSERT INTO stream_sources (stream_id, sort_order, source_url) VALUES ($1, 0, $2)`, ch, backup.URL); err != nil {
		t.Fatal(err)
	}
	plain := r.tempChannel("fetched", backup.URL, 0)
	one, two := r.addServer("own-one"), r.addServer("own-two")
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": two.id}, {"id": one.id, "is_source": true}}})
	r.setServers(plain, map[string]any{"servers": []map[string]any{{"id": one.id}}})
	url := fmt.Sprintf("/api/admin/engine/channels/%d/ingest", ch)
	get := func() ChannelIngest {
		t.Helper()
		var st ChannelIngest
		if c := r.call("GET", url, nil, &st); c != http.StatusOK {
			t.Fatalf("the encoder's state: %d", c)
		}
		if st.Key != "" || st.Passphrase != "" {
			t.Fatal("a read gives the key out")
		}
		return st
	}
	secrets := func() ChannelIngest {
		t.Helper()
		var st ChannelIngest
		if c := r.call("POST", url+"/secrets", nil, &st); c != http.StatusOK || len(st.Key) != ingestKeyLen {
			t.Fatalf("the key: %d, %d characters", c, len(st.Key))
		}
		return st
	}
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d/ingest", plain), nil, nil); c != http.StatusNotFound {
		t.Errorf("a channel with a fetched source: %d", c)
	}
	if c := r.call("POST", fmt.Sprintf("/api/admin/engine/channels/%d/ingest/new-key", plain), nil, nil); c != http.StatusNotFound {
		t.Errorf("a key for a channel with a fetched source: %d", c)
	}
	waitUntil(t, "the home server listens", 30*time.Second, func() bool { st := get(); return st.State == "waiting" && st.Port != 0 })
	st := get()
	if st.Protocol != "srt" || st.ServerID != one.id || st.ServerName != "own-one" || st.Host != "127.0.0.1" || st.Encrypted {
		t.Fatalf("the state: %+v", st)
	}
	key := secrets().Key
	var sealed string
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT key_enc FROM engine_channel_ingest WHERE stream_id = $1`, ch).Scan(&sealed); err != nil || strings.Contains(sealed, key) {
		t.Fatalf("the stored key: %v", err)
	}
	addr := net.JoinHostPort(st.Host, strconv.Itoa(st.Port))
	send := func(key string) (stop func(), err error) {
		ctx, cancel := context.WithCancel(r.ctx)
		done, err := tstest.SRTSend(ctx, addr, key, &tstest.Gen{}, 4*time.Millisecond)
		if err != nil {
			cancel()
			return nil, err
		}
		stop = func() { cancel(); <-done }
		t.Cleanup(stop)
		return stop, nil
	}
	playing := func(l *testLB) int { // the source the channel plays there (-1: it does not run)
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, cs := range r.e.live[l.id].rep.ChannelStates {
			if cs.ID == chanID(ch) && cs.State == uplink.ChannelRunning {
				return cs.Source
			}
		}
		return -1
	}

	// nobody sends: the backup plays
	u := r.line("ownviewer", "ownpass", 0)
	var play string
	waitUntil(t, "a viewer is sent", 15*time.Second, func() bool {
		var err error
		play, _, err = r.e.PlayURL(r.ctx, u.ID, 0, "127.0.0.1", ch, false)
		return err == nil
	})
	v := r.play(play, false)
	waitUntil(t, "the backup plays", 15*time.Second, func() bool { return playing(one) == 1 })

	// a key that is no channel's
	if _, err := send("not-the-channels-key"); !errors.Is(err, tstest.ErrSRTRefused) {
		t.Fatalf("a wrong key: %v", err)
	}
	waitUntil(t, "the operator sees the refusal", 10*time.Second, func() bool {
		st := get()
		return st.ServerRefused != nil && st.ServerRefused.Why == "key" && st.ServerRefused.Addr == "127.0.0.1" && st.State == "waiting"
	})

	// the encoder: the channel comes to it by itself
	stop, err := send(key)
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the encoder is seen", 10*time.Second, func() bool {
		st := get()
		return st.State == "receiving" && st.Since != nil && st.Addr == "127.0.0.1" && st.Bps > 0 && st.Tracks != nil && st.Tracks.Video != nil
	})
	waitUntil(t, "the channel plays the encoder", 15*time.Second, func() bool { return playing(one) == 0 })
	v.playing(t)
	if _, err := send(key); !errors.Is(err, tstest.ErrSRTRefused) {
		t.Fatalf("a second encoder: %v", err)
	}
	waitUntil(t, "the operator sees the second encoder", 10*time.Second, func() bool {
		st := get()
		return st.Refused != nil && st.Refused.Why == "busy" && st.State == "receiving"
	})

	// it stops: the backup again, and the encoder is let in again at once
	stop()
	waitUntil(t, "the backup plays again", 20*time.Second, func() bool { return playing(one) == 1 && get().State == "waiting" })
	v.playing(t)
	if _, err = send(key); err != nil {
		t.Fatalf("the encoder again: %v", err)
	}
	waitUntil(t, "the encoder plays again", 15*time.Second, func() bool { return playing(one) == 0 })

	// a new key cuts it off; the old key is refused from then on
	var fresh ChannelIngest
	if c := r.call("POST", url+"/new-key", nil, &fresh); c != http.StatusOK || fresh.Key == key || len(fresh.Key) != ingestKeyLen || !fresh.KeyAt.After(st.KeyAt) {
		t.Fatalf("a new key: %d", c)
	}
	waitUntil(t, "the encoder with the old key is cut off", 10*time.Second, func() bool { return get().State == "waiting" })
	if _, err := send(key); !errors.Is(err, tstest.ErrSRTRefused) {
		t.Fatalf("the old key: %v", err)
	}
	v.playing(t)

	// settings: a passphrase is made with the encryption, and only good addresses are taken
	put := func(in map[string]any) (ChannelIngest, int) {
		var st ChannelIngest
		c := r.call("PUT", url, in, &st)
		return st, c
	}
	for what, in := range map[string]map[string]any{"an address that is none": {"allow": []string{"example.test"}}, "a latency of a minute": {"latency_ms": 60000},
		"a negative latency": {"latency_ms": -1}} {
		if _, c := put(in); c != http.StatusBadRequest {
			t.Errorf("%s: %d", what, c)
		}
	}
	set, c := put(map[string]any{"encrypted": true, "latency_ms": 400, "allow": []string{" 192.0.2.0/24 ", "192.0.2.0/24", ""}})
	if c != http.StatusOK || !set.Encrypted || len(set.Passphrase) != ingestPassLen || set.LatencyMS != 400 || len(set.Allow) != 1 || set.Key != fresh.Key {
		t.Fatalf("settings: %d %+v", c, set.Allow)
	}
	if again, _ := put(map[string]any{"encrypted": true, "latency_ms": 400, "allow": []string{}}); again.Passphrase != set.Passphrase {
		t.Error("saving the settings again made another passphrase")
	}
	if _, err := send(fresh.Key); !errors.Is(err, tstest.ErrSRTRefused) {
		t.Fatalf("an encoder without the passphrase: %v", err)
	}
	waitUntil(t, "the operator sees why", 10*time.Second, func() bool { st := get(); return st.Refused != nil && st.Refused.Why == "passphrase" })
	if off, _ := put(map[string]any{}); off.Encrypted || off.Passphrase != "" {
		t.Error("the encryption stays on")
	}

	// the home server alone has what the encoder must show
	has := func(l *testLB) bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		if rep := r.e.live[l.id].rep.Ingest; rep != nil {
			for _, c := range rep.Channels {
				if c.Channel == chanID(ch) {
					return true
				}
			}
		}
		return false
	}
	waitUntil(t, "the list of both servers", 10*time.Second, func() bool { return has(one) && !has(two) })
	if ids := r.e.IngestServers([]int64{ch, plain}, func(id uint32) bool { return id == one.id }); len(ids) != 1 || ids[0] != ch {
		t.Errorf("the channels whose encoder sends to the server: %v", ids)
	}

	// emptying the home server: the window counts the encoders that must be changed
	if mv, err := r.e.planServerMove(context.Background(), one.id, two.id); err != nil || mv.Encoders != 1 {
		t.Errorf("moving the home server's channels: %d encoders, %v", mv.Encoders, err)
	}
	if mv, err := r.e.planServerMove(context.Background(), two.id, one.id); err != nil || mv.Encoders != 0 {
		t.Errorf("moving the other server's channels: %d encoders, %v", mv.Encoders, err)
	}

	// another home server: the address is another one
	r.setServers(ch, map[string]any{"servers": []map[string]any{{"id": two.id}}})
	waitUntil(t, "the other server takes the encoder", 20*time.Second, func() bool {
		st := get()
		return st.ServerID == two.id && st.State == "waiting" && st.Port != 0 && has(two) && !has(one)
	})
	// a channel without a stream server has nowhere to send to
	none := r.tempChannel("nowhere", source.IngestRTMP, 0)
	var lone ChannelIngest
	if c := r.call("GET", fmt.Sprintf("/api/admin/engine/channels/%d/ingest", none), nil, &lone); c != http.StatusOK || lone.State != "no_server" || lone.Protocol != "rtmp" {
		t.Errorf("without a server: %d %q", c, lone.State)
	}
}

// An agent that takes no encoders gets the channel without the encoder's
// source, which it would leave the whole channel out for; the other servers
// get no secret.
func TestForIngest(t *testing.T) {
	set := &uplink.Ingest{Key: "k"}
	enc, file := uplink.Source{URL: source.IngestRTMP}, uplink.Source{URL: "http://192.0.2.1/a.ts"}
	both := uplink.Channel{ID: "c1", Sources: []uplink.Source{enc, file}}
	if c, ok := forIngest(both, set, true, true); !ok || c.Ingest != set || len(c.Sources) != 2 {
		t.Errorf("the home server: %+v", c)
	}
	if c, ok := forIngest(both, set, true, false); !ok || c.Ingest != nil || len(c.Sources) != 2 {
		t.Errorf("another server: %+v", c)
	}
	if c, ok := forIngest(both, set, false, true); !ok || c.Ingest != nil || len(c.Sources) != 1 || c.Sources[0].URL != file.URL {
		t.Errorf("an agent that takes no encoders: %+v", c)
	}
	if _, ok := forIngest(uplink.Channel{Sources: []uplink.Source{enc}}, set, false, true); ok {
		t.Error("an agent that takes no encoders got a channel without a source")
	}
	if len(both.Sources) != 2 {
		t.Error("the channel's own list was changed")
	}
	if c, ok := forProtocol(both, ingestProtocol-1); !ok || len(c.Sources) != 1 || c.Sources[0].URL != file.URL {
		t.Errorf("an agent of the protocol before: %+v", c)
	}
	if c, ok := forIngest(uplink.Channel{Sources: []uplink.Source{file}}, nil, false, true); !ok || len(c.Sources) != 1 {
		t.Errorf("a fetched channel: %+v", c)
	}
}
