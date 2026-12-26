package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	recoveryFile  = "recovery-history.json"
	recoveryLimit = 30
)

var (
	errRecovery   = errors.New("invalid recovery report")
	errComparison = errors.New("gateway comparison failed")
)

// Offline comparisons are operator evidence, separate from actual database
// restores. File contents, fingerprints, names and paths never leave the CLI.
type recoveryRun struct {
	Archived time.Time    `json:"archived"`
	Checked  time.Time    `json:"checked"`
	Result   string       `json:"result"`
	Source   *backupAudit `json:"source"`
	Copy     *backupAudit `json:"copy"`
}

func (a backupAudit) valid(now time.Time) bool {
	if a.Checked.IsZero() || a.Checked.After(now) || a.Moves > a.Stores || a.Orders != a.Invoices {
		return false
	}
	for _, n := range []int{a.Moves, a.Stores, a.Invoices, a.Orders, a.Pending, a.Encrypted} {
		if n < 0 || n > 1<<53-1 {
			return false
		}
	}
	return true
}

func (r recoveryRun) valid(now time.Time) bool {
	if r.Archived.IsZero() || r.Checked.Before(r.Archived) || r.Checked.After(now) {
		return false
	}
	for _, a := range []*backupAudit{r.Source, r.Copy} {
		if a != nil && (!a.valid(now) || !a.Checked.Equal(r.Checked)) {
			return false
		}
	}
	switch r.Result {
	case "invalid-source":
		return r.Source == nil && r.Copy == nil
	case "invalid-copy":
		return r.Source != nil && r.Copy == nil
	case "different", "unreadable":
		return r.Source != nil && r.Copy != nil
	case "matched":
		return r.Source != nil && r.Copy != nil && *r.Source == *r.Copy
	}
	return false
}

func compareBackup(source, copyDir, archived string, out io.Writer) error {
	at, err := time.Parse(time.RFC3339, archived)
	if err != nil || at.IsZero() || at.After(time.Now()) {
		return errRecovery
	}
	a, err := os.Lstat(source)
	b, other := os.Lstat(copyDir)
	if err != nil || other != nil || !a.IsDir() || !b.IsDir() || os.SameFile(a, b) {
		return errors.New("mount two distinct offline directories")
	}
	r := recoveryRun{Archived: at.UTC(), Result: "invalid-source"}
	var original, restored backupAudit
	releaseSource, err := holdBackup(source)
	if err == nil {
		defer releaseSource()
	}
	if err == nil && auditBackup(source, &original) == nil {
		r.Source = &original
		r.Result = "invalid-copy"
		releaseCopy, err := holdBackup(copyDir)
		if err == nil {
			defer releaseCopy()
		}
		if err == nil && auditBackup(copyDir, &restored) == nil {
			r.Copy = &restored
			r.Result = compareFiles(source, copyDir)
		}
	}
	r.Checked = time.Now().UTC()
	original.Checked, restored.Checked = r.Checked, r.Checked
	if r.Result == "matched" && original != restored {
		r.Result = "different"
	}
	if err := json.NewEncoder(out).Encode(r); err != nil {
		return err
	}
	if r.Result != "matched" {
		return errComparison
	}
	return nil
}

// Compare both inventories, including unreferenced assets and optional
// configuration. Exclude transient locks, health reports and this history.
func recoveryFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		switch name {
		case "journal", "secrets.json", "console.json", "console-mainnet.json", "account-mail.json":
		default:
			if !strings.HasPrefix(name, "asset-") {
				continue
			}
		}
		names = append(names, name)
	}
	return names, nil
}

func recoveryFileDigest(path string) ([]byte, os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, nil, errComparison
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil || n != info.Size() {
		return nil, nil, errComparison
	}
	return h.Sum(nil), info, nil
}

func compareFiles(source, copyDir string) string {
	a, err := recoveryFiles(source)
	b, other := recoveryFiles(copyDir)
	if err != nil || other != nil {
		return "unreadable"
	}
	if !slices.Equal(a, b) {
		return "different"
	}
	for _, name := range a {
		left, l, err := recoveryFileDigest(filepath.Join(source, name))
		right, r, other := recoveryFileDigest(filepath.Join(copyDir, name))
		if err != nil || other != nil || os.SameFile(l, r) {
			return "unreadable"
		}
		if !bytes.Equal(left, right) {
			return "different"
		}
	}
	return "matched"
}

// Require unmodified machine output. Missing counts, duplicate keys,
// unrecognized fields and trailing content must not become success records.
func readRecovery(input io.Reader, max int64, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(input, max+1))
	if err != nil || int64(len(raw)) > max || json.Unmarshal(raw, dst) != nil {
		return errRecovery
	}
	canonical, err := json.Marshal(dst)
	if err != nil || !bytes.Equal(bytes.TrimSpace(raw), canonical) {
		return errRecovery
	}
	return nil
}

func readReport(dir, name string, read func(io.Reader) error) error {
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return errRecovery
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return read(f)
}

func recoveryHistory(dir string, now time.Time) ([]recoveryRun, error) {
	var rows []recoveryRun
	err := readReport(dir, recoveryFile, func(r io.Reader) error { return readRecovery(r, 64<<10, &rows) })
	if os.IsNotExist(err) {
		return []recoveryRun{}, nil
	}
	if err != nil || len(rows) == 0 || len(rows) > recoveryLimit {
		return nil, errRecovery
	}
	for i, row := range rows {
		if !row.valid(now) || i > 0 && !rows[i-1].Checked.After(row.Checked) {
			return nil, errRecovery
		}
	}
	return rows, nil
}

func importRecovery(dir string, input io.Reader, now time.Time) error {
	var run recoveryRun
	if readRecovery(input, 4096, &run) != nil || !run.valid(now) {
		return errRecovery
	}
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return errors.New("cannot lock recovery reports")
	}
	rows, err := recoveryHistory(dir, now)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if run.Checked.Equal(r.Checked) {
			if run.Archived.Equal(r.Archived) && run.Result == r.Result && equalAudit(run.Source, r.Source) && equalAudit(run.Copy, r.Copy) {
				return nil
			}
			return errRecovery
		}
	}
	if len(rows) == recoveryLimit && run.Checked.Before(rows[len(rows)-1].Checked) {
		return errors.New("report predates retained history")
	}
	rows = append(rows, run)
	slices.SortFunc(rows, func(a, b recoveryRun) int { return b.Checked.Compare(a.Checked) })
	rows = rows[:min(len(rows), recoveryLimit)]
	f, err := os.CreateTemp(dir, ".recovery-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(json.NewEncoder(f).Encode(rows), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, recoveryFile)); err != nil {
		return err
	}
	return syncDir(dir)
}

func equalAudit(a, b *backupAudit) bool {
	return a == b || a != nil && b != nil && *a == *b
}

type backupCheck struct {
	Created  time.Time  `json:"created"`
	Restored *time.Time `json:"restored"`
}

func backupView(view map[string]any, dir string, now time.Time) {
	var check backupCheck
	var audit backupAudit
	legacy := func(name string, v any) bool {
		err := readReport(dir, name, func(r io.Reader) error {
			raw, err := io.ReadAll(io.LimitReader(r, (64<<10)+1))
			if err != nil || len(raw) > 64<<10 {
				return errRecovery
			}
			return json.Unmarshal(raw, v)
		})
		if err != nil && !os.IsNotExist(err) {
			view["backupInvalid"] = true
		}
		return err == nil
	}
	if legacy("backup-check.json", &check) {
		if !check.Created.IsZero() && !check.Created.After(now) && (check.Restored == nil || !check.Restored.Before(check.Created) && !check.Restored.After(now)) {
			view["backup"] = check
		} else {
			view["backupInvalid"] = true
		}
	}
	if legacy("backup-audit.json", &audit) {
		if audit.valid(now) {
			view["backupAudit"] = audit
		} else {
			view["backupInvalid"] = true
		}
	}
	rows, err := recoveryHistory(dir, now)
	if err != nil {
		view["recoveryInvalid"] = true
	} else {
		view["recoveries"] = rows
	}
}
