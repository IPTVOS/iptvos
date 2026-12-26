package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCompareBackup(t *testing.T) {
	src, dst, history := t.TempDir(), t.TempDir(), t.TempDir()
	raw, _ := json.Marshal(secrets{AdminKey: token(32), Password: token(24), Hook: token(32)})
	write := func(dir, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	st := []byte("{\"k\":\"store/sample\",\"v\":{\"ID\":\"sample\",\"Currency\":\"EUR\"}}\n")
	for _, dir := range []string{src, dst} {
		write(dir, "secrets.json", raw)
		write(dir, "journal", st)
	}
	run := func(want string) {
		t.Helper()
		var buf bytes.Buffer
		err := compareBackup(src, dst, at, &buf)
		var got recoveryRun
		if (err == nil) != (want == "matched") || json.Unmarshal(buf.Bytes(), &got) != nil || got.Result != want || !got.valid(time.Now()) {
			t.Fatalf("expected %s, got %s, %v", want, got.Result, err)
		}
		if bytes.Contains(buf.Bytes(), []byte("sample")) || bytes.Contains(buf.Bytes(), raw[16:40]) || bytes.Contains(buf.Bytes(), []byte(src)) {
			t.Fatal("private fields")
		}
		if err := importRecovery(history, &buf, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	run("matched")
	// A complete line can disappear while all live record counts stay identical.
	write(src, "journal", append(bytes.Clone(st), st...))
	run("different")
	write(dst, "journal", append(bytes.Clone(st), st...))
	run("matched")
	write(dst, "secrets.json", append(bytes.Clone(raw), ' '))
	run("different")
	write(dst, "secrets.json", raw)
	write(dst, "asset-test", []byte("fixture"))
	run("different")
	write(src, "asset-test", []byte("fixture"))
	run("matched")
	if os.Remove(filepath.Join(dst, "asset-test")) != nil || os.Link(filepath.Join(src, "asset-test"), filepath.Join(dst, "asset-test")) != nil {
		t.Fatal("hard link")
	}
	run("unreadable")
	if os.Remove(filepath.Join(dst, "asset-test")) != nil || os.Symlink(filepath.Join(src, "asset-test"), filepath.Join(dst, "asset-test")) != nil {
		t.Fatal("symlink")
	}
	run("unreadable")
	write(dst, "journal", []byte("{"))
	run("invalid-copy")
	write(src, "journal", []byte("{"))
	run("invalid-source")
	var out bytes.Buffer
	if compareBackup(src, src, at, &out) == nil || compareBackup(src, dst, time.Now().Add(time.Hour).Format(time.RFC3339), &out) == nil || out.Len() != 0 {
		t.Fatal("accepted invalid comparison")
	}
}

func TestRecoveryHistory(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	row := func(i int) recoveryRun {
		at := now.Add(-time.Duration(i) * time.Hour)
		return recoveryRun{Archived: at.Add(-time.Minute), Checked: at, Result: "matched", Source: &backupAudit{Checked: at, Stores: i}, Copy: &backupAudit{Checked: at, Stores: i}}
	}
	encode := func(r recoveryRun) []byte { data, _ := json.Marshal(r); return data }
	put := func(r recoveryRun) error { return importRecovery(dir, bytes.NewReader(encode(r)), now) }
	var group sync.WaitGroup
	for i := range recoveryLimit {
		group.Go(func() {
			if err := put(row(i + 1)); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	rows, err := recoveryHistory(dir, now)
	if err != nil || len(rows) != recoveryLimit {
		t.Fatal("lost a concurrent import", err)
	}
	if put(row(0)) != nil || put(row(0)) != nil || put(row(33)) == nil {
		t.Fatal("retention")
	}
	rows, err = recoveryHistory(dir, now)
	if err != nil || len(rows) != recoveryLimit || rows[0].Source.Stores != 0 || rows[len(rows)-1].Source.Stores != recoveryLimit-1 {
		t.Fatal("order")
	}
	conflict := row(1)
	conflict.Result = "different"
	if put(conflict) == nil || put(row(-1)) == nil {
		t.Fatal("conflicting or future input")
	}
	for _, edit := range []func(*recoveryRun){
		func(r *recoveryRun) { r.Source.Stores++ }, func(r *recoveryRun) { r.Copy = nil }, func(r *recoveryRun) { r.Result = "custom" },
		func(r *recoveryRun) { r.Source.Pending = -1 }, func(r *recoveryRun) { r.Archived = now.Add(time.Hour) }, func(r *recoveryRun) { r.Copy.Moves = 42 },
		func(r *recoveryRun) { r.Copy.Invoices++ }, func(r *recoveryRun) { r.Copy.Checked = now.Add(-time.Hour) },
	} {
		r := row(0)
		edit(&r)
		if r.valid(now) {
			t.Fatal("invalid comparison accepted")
		}
	}
	good := encode(row(0))
	for _, bad := range [][]byte{nil, bytes.Repeat([]byte(" "), 5000), append(bytes.Clone(good), '!'), bytes.Replace(good, []byte(`"moves":0,`), nil, 1), bytes.Replace(good, []byte(`"moves":0,`), []byte(`"moves":1,"moves":0,`), 1)} {
		if importRecovery(dir, bytes.NewReader(bad), now) == nil {
			t.Fatal("malformed input")
		}
	}
	path := filepath.Join(dir, recoveryFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe history")
	}
	if os.WriteFile(path, []byte("{}"), 0600) != nil || put(row(0)) == nil {
		t.Fatal("corrupt history replaced")
	}
}

func TestRecoveryAdminOnly(t *testing.T) {
	r, owner, _ := invitedOwner(t)
	t.Setenv("PAY_DATA", t.TempDir())
	now := r.s.now().UTC()
	run := recoveryRun{Archived: now.Add(-time.Hour), Checked: now.Add(-time.Minute), Result: "invalid-source"}
	buf, _ := json.Marshal(run)
	if err := importRecovery(dataDir(), bytes.NewReader(buf), now); err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Hour)
	raw, _ := json.Marshal(backupCheck{Created: now, Restored: &later})
	if os.WriteFile(filepath.Join(dataDir(), "backup-check.json"), raw, 0600) != nil {
		t.Fatal("fixture")
	}
	if err := os.Symlink(filepath.Join(dataDir(), "backup-check.json"), filepath.Join(dataDir(), "backup-audit.json")); err != nil {
		t.Fatal(err)
	}
	admin := &consoleBrowser{t: t, h: owner.h}
	pass := token(32)
	r.s.console.Users = append(r.s.console.Users, operator{"ops", hash(pass), "admin", ""})
	admin.call("login", map[string]string{"name": "ops", "code": pass}, 200)
	view := admin.call("overview", nil, 200)
	if view["recoveries"] == nil || view["backupInvalid"] != true || view["backup"] != nil || view["backupAudit"] != nil {
		t.Fatal("untrusted backup status")
	}
	merchant := owner.call("overview", nil, 200)
	for _, k := range []string{"recoveries", "backupInvalid", "backup", "backupAudit", "recoveryInvalid"} {
		if _, exists := merchant[k]; exists {
			t.Fatal("operator data in merchant console")
		}
	}
}

func TestLegacyRecoveryReports(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	for _, item := range []struct {
		name, key string
		value     any
	}{
		{"backup-check.json", "backup", backupCheck{Created: now, Restored: &now}},
		{"backup-audit.json", "backupAudit", backupAudit{Checked: now, Stores: 1}},
	} {
		raw, _ := json.Marshal(item.value)
		for _, extra := range []string{"", "{}", "broken"} {
			if err := os.WriteFile(filepath.Join(dir, item.name), append(bytes.Clone(raw), extra...), 0600); err != nil {
				t.Fatal(err)
			}
			view := map[string]any{}
			backupView(view, dir, now)
			if (view[item.key] != nil) != (extra == "") || (view["backupInvalid"] == true) != (extra != "") {
				t.Fatal("legacy report status")
			}
		}
		if err := os.Remove(filepath.Join(dir, item.name)); err != nil {
			t.Fatal(err)
		}
	}
}
