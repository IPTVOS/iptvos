package hostops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSubmitNeedsAgent(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	upd := map[string]string{"file": "iptvos-edge-1.0.1.tar.gz"}
	if _, err := s.Submit(KindUpdate, upd, "panel"); err != ErrNoAgent {
		t.Fatalf("without agent: %v", err)
	}
	_ = os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{"version":"1.0.0"}`), 0o644)
	if _, err := s.Submit(KindUpdate, map[string]string{"file": "../etc/passwd"}, "panel"); err == nil {
		t.Fatal("path accepted")
	}
	if _, err := s.Submit("backup", nil, "panel"); err != ErrBadParams {
		t.Fatalf("unknown kind: %v", err)
	}
	j, err := s.Submit(KindUpdate, upd, "panel")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Submit(KindUpdate, upd, "panel"); err != ErrBusy {
		t.Fatalf("second job: %v", err)
	}
	list := s.List(10)
	if len(list) != 1 || list[0].ID != j.ID || list[0].Status != "queued" || list[0].Kind != KindUpdate || list[0].Params["file"] != upd["file"] {
		t.Fatalf("list = %+v", list)
	}
	// The host moves the job and reports it done.
	_ = os.Rename(filepath.Join(dir, "jobs", "queue", j.ID+".job"), filepath.Join(dir, "jobs", j.ID+".job"))
	_ = os.WriteFile(filepath.Join(dir, "jobs", j.ID+".status"), []byte("done\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "jobs", j.ID+".log"), []byte("\x1b[1;34m==>\x1b[0m IPTVOS 1.0.1 is running.\n"), 0o644)
	list = s.List(10)
	if list[0].Status != "done" || !strings.Contains(list[0].Log, "==> IPTVOS 1.0.1 is running.") {
		t.Fatalf("finished job = %+v", list[0])
	}
	if list[0].Ended == nil || time.Since(*list[0].Ended) > time.Minute {
		t.Fatalf("a finished job says when it ended: %v", list[0].Ended)
	}
	if s.Active() != nil {
		t.Fatal("a finished job is still active")
	}
}

// TestSubmitChannelUpdate: the panel's own server updates from the channel
// it was told (stable or beta) to the version the panel offered.
func TestSubmitChannelUpdate(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	_ = os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{"version":"2.0.0"}`), 0o644)
	for _, bad := range []map[string]string{{"channel": "nightly"}, {"channel": "beta\nurl=x"}, {"version": "2.0.1/../x"}} {
		if _, err := s.Submit(KindUpdate, bad, "owner"); err != ErrBadParams {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	j, err := s.Submit(KindUpdate, map[string]string{"channel": "beta", "version": "2.0.1-beta.2", "url": "https://elsewhere.example/x"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "jobs", "queue", j.ID+".job"))
	if !strings.Contains(string(raw), "channel=beta\n") || !strings.Contains(string(raw), "version=2.0.1-beta.2\n") || strings.Contains(string(raw), "url=") {
		t.Fatalf("job file:\n%s", raw)
	}
}

// TestSubmitEditionSwitch: the package with modules or the open one (docs/modules.md); nothing else.
func TestSubmitEditionSwitch(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	_ = os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{"version":"2.0.0"}`), 0o644)
	for _, bad := range []string{"pro", "modules\nfile=x", "MODULES"} {
		if _, err := s.Submit(KindUpdate, map[string]string{"edition": bad, "version": "2.0.0"}, "owner"); err != ErrBadParams {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	j, err := s.Submit(KindUpdate, map[string]string{"edition": "modules", "version": "2.0.0"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "jobs", "queue", j.ID+".job"))
	if !strings.Contains(string(raw), "edition=modules\n") || !strings.Contains(string(raw), "version=2.0.0\n") {
		t.Fatalf("job file:\n%s", raw)
	}
}

// TestInterruptedJob: a job whose host went away (a reboot in the middle of
// an update) never gets its last status. It must not hold up the next one.
func TestInterruptedJob(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	_ = os.WriteFile(filepath.Join(dir, "agent.json"), []byte(`{"version":"2.0.0"}`), 0o644)
	upd := map[string]string{"channel": "stable"}
	j, err := s.Submit(KindUpdate, upd, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f := func(ext string) string { return filepath.Join(dir, "jobs", j.ID+ext) }
	_ = os.Rename(filepath.Join(dir, "jobs", "queue", j.ID+".job"), f(".job"))
	_ = os.WriteFile(f(".status"), []byte("running\n"), 0o644)
	_ = os.WriteFile(f(".log"), []byte("==> Downloading\n"), 0o644)
	old := time.Now().Add(-3 * time.Hour)
	for _, e := range []string{".job", ".status"} { // a long job: started long ago, its log still grows
		_ = os.Chtimes(f(e), old, old)
	}
	if a := s.Active(); a == nil || a.Status != "running" {
		t.Fatalf("a job that still writes its log is active: %+v", a)
	}
	_ = os.Chtimes(f(".log"), old, old)
	if got := s.List(1)[0]; got.Status != "failed" || got.Ended == nil || !strings.Contains(got.Log, "Downloading") || !strings.Contains(got.Log, "interrupted") {
		t.Fatalf("an interrupted job: %+v", got)
	}
	if _, err := s.Submit(KindUpdate, upd, "owner"); err != nil {
		t.Fatalf("the next job after an interrupted one: %v", err)
	}
}
