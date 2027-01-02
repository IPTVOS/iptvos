package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestTranscodeProfiles runs against PostgreSQL (IPTVOS_TEST_DATABASE_URL):
// own profiles are made, copied, changed and deleted; only typed values are
// taken; a channel takes a profile that exists; a profile in use is deleted
// only with what its channels get instead; the logo is written anew.
func TestTranscodeProfiles(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = st, c
	eng := &fakeEngine2{}
	h.engine2 = eng
	clean := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'tcprof%'`)
		_, _ = pool.Exec(ctx, `DELETE FROM transcode_profiles WHERE name LIKE 'tcprof%'`)
	}
	clean()
	defer clean()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/transcode-profiles", h.saveTranscodeProfile)
	mux.HandleFunc("PUT /api/admin/transcode-profiles/{id}", h.saveTranscodeProfile)
	mux.HandleFunc("DELETE /api/admin/transcode-profiles/{id}", h.deleteTranscodeProfile)
	mux.HandleFunc("GET /api/admin/transcode-profiles/{id}/channels", h.transcodeProfileChannels)
	mux.HandleFunc("GET /api/admin/transcode-profiles/{id}/logo", h.transcodeLogo)
	mux.HandleFunc("PUT /api/admin/transcode-profiles/{id}/logo", h.setTranscodeLogo)
	mux.HandleFunc("DELETE /api/admin/transcode-profiles/{id}/logo", h.setTranscodeLogo)
	mux.HandleFunc("PATCH /api/admin/streams/{id}", h.updateStream)
	call := func(method, path string, body []byte, out any) int {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, bytes.NewReader(body)))
		if out != nil && rr.Code < 300 {
			if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
				t.Fatalf("%s %s: %v: %s", method, path, err, rr.Body)
			}
		}
		return rr.Code
	}
	refreshed := func() int {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		n := 0
		for _, c := range eng.calls {
			if c == "refresh" {
				n++
			}
		}
		return n
	}

	// only what the form can send is taken
	for name, body := range map[string]string{
		"no name":            `{"name":" ","spec":{}}`,
		"a codec of its own": `{"name":"tcprof x","spec":{"codec":"libx264 -i /etc/passwd"}}`,
		"too high":           `{"name":"tcprof x","spec":{"height":99999}}`,
		"too much":           `{"name":"tcprof x","spec":{"max_kbps":900000}}`,
		"an argument":        `{"name":"tcprof x","spec":{"args":"-f null"}}`,
		"MP2 in 5.1":         `{"name":"tcprof x","spec":{"audio_codec":"mp2","audio_channels":6}}`,
		"the hardware":       `{"name":"tcprof x","spec":{"hardware":"/dev/dri/renderD129"}}`,
	} {
		if code := call("POST", "/api/admin/transcode-profiles", []byte(body), nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	var p store.TranscodeProfile
	if code := call("POST", "/api/admin/transcode-profiles", []byte(`{"name":" tcprof HEVC ","spec":{"codec":"hevc","height":1080,"max_kbps":5000,"hardware":"card"}}`), &p); code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	if p.Name != "tcprof HEVC" || p.Key != store.TranscodeKey(p.ID) || p.Spec.Codec != "hevc" || p.Spec.Quality != 23 || p.Spec.AudioCodec != "aac" || p.Spec.Hardware != "card" || p.HasLogo || p.Channels != 0 {
		t.Fatalf("%+v", p)
	}
	if code := call("POST", "/api/admin/transcode-profiles", []byte(`{"name":"TCPROF hevc","spec":{}}`), nil); code != http.StatusConflict {
		t.Errorf("the same name again: %d", code)
	}
	base := "/api/admin/transcode-profiles/" + strconv.FormatInt(p.ID, 10)

	// the logo: checked as a channel logo is, written anew, at most 512 pixels
	big := image.NewNRGBA(image.Rect(0, 0, 1600, 400))
	for x := range 1600 {
		big.SetNRGBA(x, 200, color.NRGBA{R: 255, A: 128})
	}
	var up bytes.Buffer
	if err := png.Encode(&up, big); err != nil {
		t.Fatal(err)
	}
	withTail := append(append([]byte{}, up.Bytes()...), []byte("<script>a file may carry more than its picture</script>")...)
	for name, body := range map[string][]byte{"no picture": []byte("#!/bin/sh\n"), "a GIF": []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "nothing": nil} {
		if code := call("PUT", base+"/logo", body, nil); code != http.StatusBadRequest {
			t.Errorf("logo, %s: %d", name, code)
		}
	}
	if code := call("PUT", base+"/logo", withTail, nil); code != http.StatusNoContent {
		t.Fatalf("logo: %d", code)
	}
	stored, err := st.TranscodeLogo(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(stored)); err != nil || cfg.Width != 512 || cfg.Height != 128 || bytes.Contains(stored, []byte("script")) {
		t.Errorf("the stored logo: %v %+v", err, cfg)
	}
	if img, err := png.Decode(bytes.NewReader(stored)); err != nil || img.At(0, 0).(color.NRGBA).A != 0 {
		t.Errorf("its transparency is gone: %v", err)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", base+"/logo", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rr.Body.Bytes(), stored) {
		t.Errorf("GET logo: %d %s", rr.Code, rr.Header().Get("Content-Type"))
	}

	// a copy takes the logo along
	var cp store.TranscodeProfile
	if code := call("POST", "/api/admin/transcode-profiles", []byte(`{"name":"tcprof copy","spec":{"height":480,"max_kbps":1500},"copy_logo_of":`+strconv.FormatInt(p.ID, 10)+`}`), &cp); code != http.StatusCreated || !cp.HasLogo {
		t.Fatalf("copy: %d %+v", code, cp)
	}

	// a channel takes a profile that exists
	s, err := st.CreateStream(ctx, store.NewStream{Name: "Title tcprof1", Slug: "tcprof1", SourceURL: "http://source.example/tcprof1", StreamType: "live", Category: "Transcode test"})
	if err != nil {
		t.Fatal(err)
	}
	opts := func(key string) []byte {
		o := store.DefaultChannelOptions()
		o.Transcode = key
		b, _ := json.Marshal(map[string]any{"engine_options": o})
		return b
	}
	chPath := "/api/admin/streams/" + strconv.FormatInt(s.ID, 10)
	for _, bad := range []string{"p999999999", "p0", "x1", "-vf", "2160p"} {
		if code := call("PATCH", chPath, opts(bad), nil); code != http.StatusBadRequest {
			t.Errorf("transcode %q: %d", bad, code)
		}
	}
	if code := call("PATCH", chPath, opts(p.Key), nil); code != http.StatusOK {
		t.Fatalf("the channel did not take the profile: %d", code)
	}
	var used struct {
		Channels []store.ProfileChannel `json:"channels"`
		Total    int                    `json:"total"`
	}
	if code := call("GET", base+"/channels", nil, &used); code != http.StatusOK || used.Total != 1 || len(used.Channels) != 1 || used.Channels[0].ID != s.ID {
		t.Fatalf("its channels: %d %+v", code, used)
	}

	// a change of a profile in use goes to the stream servers at once; one nobody uses waits for nothing
	before := refreshed()
	if code := call("PUT", "/api/admin/transcode-profiles/"+strconv.FormatInt(cp.ID, 10), []byte(`{"name":"tcprof copy","spec":{"height":576,"max_kbps":1500}}`), nil); code != http.StatusOK || refreshed() != before {
		t.Errorf("a profile without channels: %d, %d refreshes", code, refreshed()-before)
	}
	if code := call("PUT", base, []byte(`{"name":"tcprof HEVC","spec":{"codec":"hevc","height":720,"max_kbps":4000}}`), &p); code != http.StatusOK || p.Spec.Height != 720 || p.Channels != 1 || refreshed() != before+1 {
		t.Errorf("a profile in use: %d %+v, %d refreshes", code, p, refreshed()-before)
	}
	if code := call("PUT", base, []byte(`{"name":"tcprof copy","spec":{}}`), nil); code != http.StatusConflict {
		t.Errorf("renamed to another one's name: %d", code)
	}

	// the mass edit of the advanced options takes own profiles too, if they exist
	bulk := func(key string) int {
		rr := httptest.NewRecorder()
		h.bulkStreams(rr, httptest.NewRequest("POST", "/api/admin/streams/bulk", strings.NewReader(`{"ids":[`+strconv.FormatInt(s.ID, 10)+`],"action":"advanced","advanced":{"transcode":"`+key+`"}}`)))
		return rr.Code
	}
	if code := bulk("p999999999"); code != http.StatusBadRequest {
		t.Errorf("mass edit to a profile that does not exist: %d", code)
	}
	if code := bulk(cp.Key); code != http.StatusOK {
		t.Errorf("mass edit to an own profile: %d", code)
	}
	if got, _ := st.ChannelSettingsOf(ctx, []int64{s.ID}); got[0].Options.Transcode != cp.Key {
		t.Errorf("after the mass edit: %q", got[0].Options.Transcode)
	}
	if code := call("PATCH", chPath, opts(p.Key), nil); code != http.StatusOK {
		t.Fatal(code)
	}

	// in use: deleted only with what its channels get instead
	if code := call("DELETE", base, nil, nil); code != http.StatusConflict {
		t.Errorf("deleted while in use: %d", code)
	}
	for _, bad := range []string{p.Key, "p999999999", "4k"} {
		if code := call("DELETE", base+"?replace="+bad, nil, nil); code != http.StatusBadRequest {
			t.Errorf("replaced by %q: %d", bad, code)
		}
	}
	var del struct {
		Channels int `json:"channels"`
	}
	if code := call("DELETE", base+"?replace="+cp.Key, nil, &del); code != http.StatusOK || del.Channels != 1 {
		t.Fatalf("delete with a replacement: %d %+v", code, del)
	}
	got, err := st.ChannelSettingsOf(ctx, []int64{s.ID})
	if err != nil || len(got) != 1 || got[0].Options.Transcode != cp.Key || !got[0].Options.GenPTS {
		t.Fatalf("the channel after the delete: %v %+v", err, got)
	}
	if code := call("DELETE", "/api/admin/transcode-profiles/"+strconv.FormatInt(cp.ID, 10)+"?replace=", nil, &del); code != http.StatusOK || del.Channels != 1 {
		t.Fatalf("delete, its channels no longer converted: %d %+v", code, del)
	}
	if got, _ := st.ChannelSettingsOf(ctx, []int64{s.ID}); got[0].Options.Transcode != "" {
		t.Errorf("still %q", got[0].Options.Transcode)
	}
	if code := call("DELETE", base, nil, nil); code != http.StatusNotFound {
		t.Errorf("deleted twice: %d", code)
	}
	if list, err := st.TranscodeProfiles(ctx); err != nil || strings.Contains(mustJSON(list), "tcprof") {
		t.Errorf("left: %v %s", err, mustJSON(list))
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestCleanTranscodeLogo: a picture that does not compress is made smaller
// until a stream server takes it.
func TestCleanTranscodeLogo(t *testing.T) {
	noise := image.NewNRGBA(image.Rect(0, 0, 900, 900))
	seed := uint32(1)
	for i := range noise.Pix {
		seed = seed*1664525 + 1013904223
		noise.Pix[i] = byte(seed >> 24)
	}
	var in bytes.Buffer
	if err := png.Encode(&in, noise); err != nil {
		t.Fatal(err)
	}
	out, err := cleanTranscodeLogo(in.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || len(out) > transcodeLogoBytes || cfg.Width > transcodeLogoSide || cfg.Width < 64 {
		t.Errorf("%d bytes, %+v, %v", len(out), cfg, err)
	}
	if _, err := cleanTranscodeLogo(bytes.Repeat([]byte{0}, 64)); err == nil {
		t.Error("no picture passed")
	}
}
