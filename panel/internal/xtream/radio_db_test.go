package xtream

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestRadioChannel: a live channel marked as a radio station is told to
// apps as one (stream_type, radio="true" in a playlist); an import keeps the
// playlist's mark, and the mark can be taken away again. Runs against IPTVOS_TEST_DATABASE_URL.
func TestRadioChannel(t *testing.T) {
	r := newXMLTVRig(t)
	tv := r.channel("tv", 0)
	radio, err := r.st.CreateStream(r.ctx, store.NewStream{Name: "radio", Slug: "radio" + r.tag, SourceURL: "http://src.example/radio" + r.tag, StreamType: "live", Radio: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.st.DeleteStream(r.ctx, radio.ID) })
	if !radio.Radio || tv.Radio {
		t.Fatalf("created: radio %v, television %v", radio.Radio, tv.Radio)
	}
	// apps without a radio section would drop it: it stays "live" until the panel's owner says otherwise
	if e := r.h.streamEntry("", 1, *radio, "0", ageLock{}); e["stream_type"] != "live" || e["radio"] != 1 {
		t.Errorf("stream_type %v radio %v, want live and 1", e["stream_type"], e["radio"])
	}
	on, off := true, false
	if _, err := r.h.set.Update(r.ctx, map[string]any{"radio_type": true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.h.set.Update(r.ctx, map[string]any{"radio_type": false}) })
	if e := r.h.streamEntry("", 1, *radio, "0", ageLock{}); e["stream_type"] != "radio_streams" {
		t.Errorf("announced: stream_type %v, want radio_streams", e["stream_type"])
	}
	if e := r.h.streamEntry("", 1, *tv, "0", ageLock{}); e["stream_type"] != "live" || e["radio"] != nil {
		t.Errorf("a television channel: stream_type %v", e["stream_type"])
	}
	if a := m3uCatchup(*radio); a != ` radio="true"` {
		t.Errorf("playlist attributes %q", a)
	}
	if s, err := r.st.UpdateStream(r.ctx, radio.ID, store.StreamPatch{Radio: &off}); err != nil || s.Radio {
		t.Fatalf("taking the mark away: %v, %+v", err, s)
	}
	if s, err := r.st.UpdateStream(r.ctx, tv.ID, store.StreamPatch{Radio: &on}); err != nil || !s.Radio {
		t.Fatalf("setting the mark: %v, %+v", err, s)
	}

	_, err = r.st.Import(r.ctx, []store.ImportEntry{
		{Name: "Imported station" + r.tag, Group: "Radio" + r.tag, Type: "live", URL: "http://src.example/in-radio" + r.tag, Radio: true},
		{Name: "Imported channel" + r.tag, Group: "Radio" + r.tag, Type: "live", URL: "http://src.example/in-tv" + r.tag},
	}, store.ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		r.exec(`DELETE FROM streams WHERE source_url LIKE 'http://src.example/in-%' || $1 || '%'`, r.tag)
		r.exec(`DELETE FROM categories WHERE name = 'Radio' || $1`, r.tag)
	})
	rows, err := r.st.Pool().Query(r.ctx, `SELECT name, radio FROM streams WHERE source_url LIKE 'http://src.example/in-%' || $1 || '%' ORDER BY name`, r.tag)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		var is bool
		if err := rows.Scan(&name, &is); err != nil {
			t.Fatal(err)
		}
		got[name[:len(name)-len(r.tag)]] = is
	}
	if len(got) != 2 || !got["Imported station"] || got["Imported channel"] {
		t.Fatalf("imported: %v", got)
	}
}
