package statusclip

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
)

func TestDefaultClips(t *testing.T) {
	for _, k := range Kinds {
		b, err := defaults.ReadFile("clips/" + string(k) + ".ts")
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if !IsTS(b) {
			t.Errorf("%s: not MPEG-TS", k)
		}
		if d := Duration(b); d < 9*time.Second || d > 11*time.Second {
			t.Errorf("%s: duration %v, want about 10 s", k, d)
		}
	}
}

func TestForError(t *testing.T) {
	cases := map[error]Kind{
		auth.ErrExpired: Expired, auth.ErrBanned: Banned, auth.ErrDisabled: Banned, auth.ErrSuspended: Banned,
		auth.ErrMaxConnections: Limit, auth.ErrCountryNotAllowed: Blocked, auth.ErrVPNNotAllowed: Blocked,
		fmt.Errorf("wrapped: %w", auth.ErrExpired): Expired,
	}
	for err, want := range cases {
		if k, ok := ForError(err); !ok || k != want {
			t.Errorf("%v: got %q %v, want %q", err, k, ok, want)
		}
	}
	for _, err := range []error{auth.ErrInvalidCredentials, auth.ErrMissingCredentials, nil} {
		if _, ok := ForError(err); ok {
			t.Errorf("%v: no clip expected", err)
		}
	}
}

func TestPlaylist(t *testing.T) {
	p := playlist(Expired, 10*time.Second, time.Unix(1000, 0))
	for _, want := range []string{"#EXT-X-MEDIA-SEQUENCE:100\n", "#EXT-X-TARGETDURATION:11\n", "/status-clip/expired.ts?n=100", "/status-clip/expired.ts?n=102", "#EXT-X-DISCONTINUITY\n"} {
		if !strings.Contains(p, want) {
			t.Errorf("playlist misses %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "#EXT-X-ENDLIST") {
		t.Error("must stay live")
	}
}

func TestIsTS(t *testing.T) {
	if IsTS([]byte("not a video")) || IsTS(make([]byte, 188*4)) {
		t.Error("garbage accepted")
	}
}

// A HEAD request gets the clip's headers at once: the loop of a clip that
// plays for minutes would block the player's next request on the connection.
func TestServeHead(t *testing.T) {
	s := New(t.TempDir(), nil)
	done := make(chan *httptest.ResponseRecorder, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		w := httptest.NewRecorder()
		s.Serve(w, httptest.NewRequestWithContext(ctx, "HEAD", "/live/u/p/1.ts", nil), Expired, false, nil)
		done <- w
	}()
	select {
	case w := <-done:
		if w.Header().Get("Content-Type") != "video/mp2t" || w.Body.Len() != 0 {
			t.Errorf("%q, %d bytes", w.Header().Get("Content-Type"), w.Body.Len())
		}
	case <-time.After(3 * time.Second):
		t.Error("a HEAD request plays the whole clip")
	}
}
