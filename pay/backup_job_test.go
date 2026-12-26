package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupJob(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PAY_BACKUP_STATUS_DIR", dir)
	r, owner, _ := invitedOwner(t)
	admin := &consoleBrowser{t: t, h: owner.h}
	pass := token(32)
	r.s.console.Users = append(r.s.console.Users, operator{"ops", hash(pass), "admin", ""})
	admin.call("login", map[string]string{"name": "ops", "code": pass}, 200)
	now := r.s.now().UTC()
	read := func(raw []byte) map[string]any {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "status.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		v := map[string]any{}
		backupJobView(v, dir, now)
		return v
	}
	check := func(j backupJob, valid, stale bool) {
		t.Helper()
		raw, _ := json.Marshal(j)
		v := read(raw)
		if (v["backupJob"] != nil) != valid || valid && v["jobStale"] != stale || !valid && v["jobInvalid"] != true {
			t.Fatal("wrong status")
		}
	}
	j := backupJob{Target: "local", State: "running", Phase: "capture", Started: now.Add(-time.Minute), Updated: now}
	check(j, true, false)
	j.Started = now.Add(-3 * time.Hour)
	check(j, true, true)
	j.State = "failed"
	check(j, true, false)
	j.State, j.Phase, j.Target = "verified", "complete", "s3"
	check(j, false, false)
	j.LastVerified = &j.Updated
	check(j, true, false)
	if admin.call("overview", nil, 200)["backupJob"] == nil || owner.call("overview", nil, 200)["backupJob"] != nil {
		t.Fatal("job visibility")
	}
	j.Updated = now.Add(-37 * time.Hour)
	j.Started = j.Updated
	check(j, true, true)
	j.Target, j.Phase, j.State = "unset", "setup", "failed"
	j.LastVerified = nil
	check(j, true, true)
	j.Phase = "upload"
	check(j, false, false)
	j.Target = "anything"
	check(j, false, false)
	j.Target = "local"
	j.LastVerified = &j.Updated
	j.State, j.Phase = "verified", "complete"
	j.Updated = now.Add(time.Minute)
	check(j, false, false)
	j.Updated = now
	raw, _ := json.Marshal(j)
	for _, bad := range [][]byte{append(raw, '!'), append(raw[:len(raw)-1], []byte(`,"endpoint":"private"}`)...), make([]byte, 4100)} {
		if read(bad)["jobInvalid"] != true {
			t.Fatal("unexpected job report")
		}
	}
}
