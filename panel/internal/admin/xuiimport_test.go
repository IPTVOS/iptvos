package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/config"
)

const xuiTestDump = "-- MySQL dump\n" +
	"CREATE TABLE `lines` (`id` int, `username` text, `password` text, `exp_date` int, `enabled` int, `admin_enabled` int);\n" +
	"INSERT INTO `lines` VALUES (1,'line1','pass1',NULL,1,1);\n" +
	"CREATE TABLE `streams` (`id` int, `type` int, `stream_source` text, `category_id` text, `stream_display_name` text);\n" +
	"INSERT INTO `streams` VALUES (1,1,'[\"https:\\\\/\\\\/up.example.com\\\\/1.ts\"]','[1]','A');\n" +
	"CREATE TABLE `users` (`id` int, `username` text, `member_group_id` int);\n"

func xuiUploadReq(t *testing.T, name, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte(content))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/admin/import/xui/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func TestXUIUploadAnalyzeDelete(t *testing.T) {
	h := testHandler(t)
	h.cfg = &config.Config{DataDir: t.TempDir()}

	rr := httptest.NewRecorder()
	h.xuiUpload(rr, xuiUploadReq(t, `C:\backups\xui "1".sql`, xuiTestDump))
	if rr.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", rr.Code, rr.Body)
	}
	var up struct {
		ID   string
		Name string
		Size int64
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &up)
	if len(up.ID) != 32 || up.Name != `xui "1".sql` || up.Size != int64(len(xuiTestDump)) {
		t.Fatalf("upload answer %+v", up)
	}
	info, err := os.Stat(h.xuiPath(up.ID))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("backup readable by others: %v", perm)
	}

	rr = httptest.NewRecorder()
	h.xuiAnalyze(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+up.ID+`"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("analyze: %d %s", rr.Code, rr.Body)
	}
	var a struct {
		Schema   string
		Size     int64
		Sections []struct {
			Key   string
			Total int
		}
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &a)
	if a.Schema != "xui.one" || a.Size != up.Size || len(a.Sections) == 0 {
		t.Fatalf("analysis %+v", a)
	}
	if strings.Contains(rr.Body.String(), "pass1") {
		t.Fatal("the analysis carries a line password")
	}

	req := httptest.NewRequest(http.MethodDelete, "/", nil)
	req.SetPathValue("id", up.ID)
	rr = httptest.NewRecorder()
	h.xuiDelete(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rr.Code)
	}
	if _, err := os.Stat(h.xuiPath(up.ID)); !os.IsNotExist(err) {
		t.Fatal("backup still there")
	}
	rr = httptest.NewRecorder()
	h.xuiAnalyze(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+up.ID+`"}`)))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "upload it again") {
		t.Fatalf("analyze after delete: %d %s", rr.Code, rr.Body)
	}
}

func TestXUIRejects(t *testing.T) {
	h := testHandler(t)
	h.cfg = &config.Config{DataDir: t.TempDir()}
	for name, c := range map[string]struct{ content, want string }{
		"playlist":  {"#EXTM3U\n#EXTINF:-1,A\nhttp://example.com/a\n", "not a MySQL"},
		"wordpress": {"CREATE TABLE `wp_posts` (`ID` int);\n", "not an XUI.one"},
		"xtream ui": {"CREATE TABLE `users` (`id` int, `username` text, `password` text, `exp_date` int);\nCREATE TABLE `reg_users` (`id` int);\nCREATE TABLE `streams` (`id` int, `stream_source` text);\n", "Xtream UI"},
	} {
		rr := httptest.NewRecorder()
		h.xuiUpload(rr, xuiUploadReq(t, "x.sql", c.content))
		var up struct{ ID string }
		_ = json.Unmarshal(rr.Body.Bytes(), &up)
		rr = httptest.NewRecorder()
		h.xuiAnalyze(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+up.ID+`"}`)))
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, rr.Code, rr.Body)
		}
	}
	// ids that are not ours never reach the file system
	for _, id := range []string{"", "../../etc/passwd", strings.Repeat("g", 32)} {
		if h.xuiPath(id) != "" {
			t.Errorf("xuiPath(%q) accepted", id)
		}
	}
	rr := httptest.NewRecorder()
	h.xuiUpload(rr, xuiUploadReq(t, "empty.sql", ""))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("empty upload: %d", rr.Code)
	}
	if left, _ := os.ReadDir(filepath.Join(h.cfg.DataDir, "xui-imports")); len(left) != 3 {
		t.Fatalf("files kept: %d (the empty upload must not stay)", len(left))
	}
}

// TestXUIRetention: a backup older than a day is not read and is removed,
// by the analysis and by the sweep.
func TestXUIRetention(t *testing.T) {
	h := testHandler(t)
	h.cfg = &config.Config{DataDir: t.TempDir()}
	upload := func() string {
		rr := httptest.NewRecorder()
		h.xuiUpload(rr, xuiUploadReq(t, "x.sql", xuiTestDump))
		var up struct{ ID string }
		_ = json.Unmarshal(rr.Body.Bytes(), &up)
		old := time.Now().Add(-xuiKeep - time.Minute)
		if err := os.Chtimes(h.xuiPath(up.ID), old, old); err != nil {
			t.Fatal(err)
		}
		return up.ID
	}
	id := upload()
	rr := httptest.NewRecorder()
	h.xuiAnalyze(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"id":"`+id+`"}`)))
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "24 hours") {
		t.Fatalf("old backup analysed: %d %s", rr.Code, rr.Body)
	}
	if _, err := os.Stat(h.xuiPath(id)); !os.IsNotExist(err) {
		t.Fatal("old backup kept after the analysis refused it")
	}
	id = upload()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h.RunXUISweep(ctx) // one sweep, then it sees the cancelled context
	if _, err := os.Stat(h.xuiPath(id)); !os.IsNotExist(err) {
		t.Fatal("the sweep left an old backup")
	}
}

// TestXUIImportRejects: a servers map that is not XUI id → server id, and a
// backup that is not there, are refused before anything is read or written.
func TestXUIImportRejects(t *testing.T) {
	h := testHandler(t)
	h.cfg = &config.Config{DataDir: t.TempDir()}
	for body, want := range map[string]string{
		`{"id":"` + strings.Repeat("a", 32) + `","servers":{"x":1}}`:  "servers",
		`{"id":"` + strings.Repeat("a", 32) + `","servers":{"1":-1}}`: "servers",
		`{"id":"` + strings.Repeat("a", 32) + `","dry_run":true}`:     "upload it again",
		`{"id":"../x"}`: "upload it again",
		`{"id":"` + strings.Repeat("a", 32) + `","start":"on_demand"}`: "invalid JSON body", // the start mode is gone (#132)
		`{"id":"` + strings.Repeat("a", 32) + `","only":"live"}`:       "only:",
		`{"id":"` + strings.Repeat("a", 32) + `","ids":"mine"}`:        "ids:",
	} {
		rr := httptest.NewRecorder()
		h.xuiImport(rr, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), want) {
			t.Errorf("%s: %d %s", body, rr.Code, rr.Body)
		}
	}
}
