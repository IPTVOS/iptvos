package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A source made of an uploaded guide is imported; a new file for it is read at
// once and the old one goes; an address that names no upload is refused.
func TestEPGUploadSource(t *testing.T) {
	e := newLineEnv(t)
	e.h.epg = epg.New(e.st, e.h.log)
	e.h.epg.SetUploadDir(t.TempDir())
	do := func(fn http.HandlerFunc, method, path, id string, body []byte, want int, out any) {
		t.Helper()
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		fn(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	upload := func(channels int) string {
		at := time.Now().UTC().Add(time.Hour)
		guide := "<tv>"
		for i := range channels {
			guide += fmt.Sprintf(`<channel id="demo.%d"><display-name>Demo %d</display-name></channel><programme start="%s +0000" stop="%s +0000" channel="demo.%d"><title>Show</title></programme>`,
				i, i, at.Format("20060102150405"), at.Add(time.Hour).Format("20060102150405"), i)
		}
		var out struct{ URL string }
		do(e.h.uploadEPG, "POST", "/api/admin/epg/upload?name=guide.xml", "", []byte(guide+"</tv>"), http.StatusOK, &out)
		return out.URL
	}
	body := func(url string) []byte {
		b, _ := json.Marshal(map[string]any{"name": "upload" + e.sfx, "url": url})
		return b
	}
	imported := func(id, channels int) {
		t.Helper()
		for range 100 {
			if s, err := e.st.EPGSourceByID(e.ctx, id); err == nil && s.ChannelCount == channels {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("source %d has not %d channels", id, channels)
	}
	const path = "/api/admin/epg/sources"
	do(e.h.uploadEPG, "POST", "/api/admin/epg/upload?name=x.xml", "", []byte("no guide"), http.StatusBadRequest, nil)
	do(e.h.createEPGSource, "POST", path, "", body("upload:../x"), http.StatusBadRequest, nil)

	first, second := upload(1), upload(2)
	var src store.EPGSource
	do(e.h.createEPGSource, "POST", path, "", body(first), http.StatusCreated, &src)
	id := strconv.Itoa(src.ID)
	imported(src.ID, 1)
	do(e.h.updateEPGSource, "PATCH", path, id, body(second), http.StatusOK, nil)
	imported(src.ID, 2)
	if e.h.epg.HasUpload(first) || !e.h.epg.HasUpload(second) {
		t.Fatal("the replaced file stays, or the new one is gone")
	}
	do(e.h.deleteEPGSource, "DELETE", path, id, nil, http.StatusNoContent, nil)
	if e.h.epg.HasUpload(second) {
		t.Fatal("the file stays without its source")
	}
}
