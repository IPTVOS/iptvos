package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/backup"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

type remoteStore map[string]string

func (m remoteStore) Setting(_ context.Context, k, def string) (string, error) {
	if v, ok := m[k]; ok {
		return v, nil
	}
	return def, nil
}
func (m remoteStore) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

type remoteBox struct{}

func (remoteBox) Seal(p string) string          { return "sealed" }
func (remoteBox) Open(s string) (string, error) { return "secret-value", nil }

type remoteLog struct{}

func (remoteLog) Info(string, ...string)  {}
func (remoteLog) Warn(string, ...string)  {}
func (remoteLog) Error(string, ...string) {}

// The second place's secret never comes back to the page, and what is wrong is said.
func TestBackupRemoteAnswers(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	st := remoteStore{"backup_remote": `{"kind":"sftp","keep":3,"host":"backup.example","port":22,"user":"u","secret":"sealed"}`}
	h := &Handler{b: b, backups: backup.New(st, remoteBox{}, t.TempDir(), backup.Source{}, nil, remoteLog{})}
	w := httptest.NewRecorder()
	h.listBackups(w, httptest.NewRequest("GET", "/api/admin/backups", nil))
	if s := w.Body.String(); w.Code != 200 || !strings.Contains(s, `"has_secret":true`) || strings.Contains(s, "sealed") || strings.Contains(s, "secret-value") {
		t.Fatalf("%d %s", w.Code, s)
	}
	for body, code := range map[string]string{
		`{"kind":"sftp","keep":3,"host":"other.example","user":"u"}`: "error.backup_secret_needed",
		`{"kind":"ftp","keep":3}`:                                    "error.bad_request",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/api/admin/backups/remote", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		h.setBackupRemote(w, r)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), code) {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}
