package store

import "testing"

// An own encoder is a live channel's main source in the editor; nowhere else
// is it an address (a backup, a playlist entry, a replaced address).
func TestChannelSourceError(t *testing.T) {
	for _, u := range []string{"ingest:srt", "ingest:rtmp"} {
		if err := ChannelSourceError(u); err != nil {
			t.Errorf("%s as a channel's main source: %v", u, err)
		}
		if SourceURLError(u) == nil || ValidSourceURL(u) {
			t.Errorf("%s passes as an address", u)
		}
	}
	for _, u := range []string{"ingest:hls", "ingest:", "INGEST:SRT", "ingest:srt?key=x", "ingest://srt"} {
		if ChannelSourceError(u) == nil {
			t.Errorf("%s passes as an own encoder", u)
		}
	}
	if err := ChannelSourceError("http://192.0.2.1/a.ts"); err != nil {
		t.Errorf("an address: %v", err)
	}
}
