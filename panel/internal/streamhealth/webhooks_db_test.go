package streamhealth

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestOutageWebhooks: channel.down with the alarm of an outage, channel.up
// with its end; a short failure sends neither.
func TestOutageWebhooks(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	hk, err := st.SaveWebhook(ctx, 0, store.Webhook{URL: "https://hooks.example.com/x", SecretEnc: "x", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteWebhook(ctx, hk.ID)
	slug := "outage-" + words.Digits(8)
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, 'http://a.example/1.ts') RETURNING id`, slug).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, id)
	log := i18n.NewLogger(b, "en", slog.Default())
	s := New(st, nil, log)
	s.notify = &sent{}
	s.SetWebhooks(webhooks.New(st, nil, log))

	s.SourceFailures(id, 0, 1, false, false) // a blip
	s.ChannelPlays(id, 0)
	for range 2 {
		s.SourceFailures(id, 0, 1, false, true)
	}
	s.ChannelPlays(id, 0)
	s.ChannelPlays(id, 0)
	s.SourceFailures(id, 0, 1, false, true)
	if _, err := pool.Exec(ctx, `UPDATE streams SET stopped_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	s.endIdle(ctx)
	// deleted during its outage: told once
	if _, err := pool.Exec(ctx, `UPDATE streams SET stopped_at = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	s.SourceFailures(id, 0, 1, false, true)
	s.endIdle(ctx)
	if _, err := pool.Exec(ctx, `DELETE FROM streams WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	s.endIdle(ctx)
	s.endIdle(ctx)

	rows, err := pool.Query(ctx, `SELECT event, body FROM webhook_outbox WHERE webhook_id = $1 ORDER BY id`, hk.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var ev, body string
		if err := rows.Scan(&ev, &body); err != nil {
			t.Fatal(err)
		}
		var v struct {
			Data struct {
				ID           int64
				Name, Reason string
			}
		}
		if err := json.Unmarshal([]byte(body), &v); err != nil || v.Data.Name != slug || v.Data.ID != id {
			t.Errorf("%s: %s (%v)", ev, body, err)
		}
		got = append(got, ev+" "+v.Data.Reason)
	}
	if want := []string{"channel.down ", "channel.up playing", "channel.down ", "channel.up off", "channel.down ", "channel.up off"}; !slices.Equal(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
}
