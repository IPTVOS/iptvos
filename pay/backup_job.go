package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"time"
)

// The host worker publishes a small report through a read-only mount.
// The console never receives a repository address or a backup credential.
type backupJob struct {
	Target       string     `json:"target"`
	State        string     `json:"state"`
	Phase        string     `json:"phase"`
	Started      time.Time  `json:"started"`
	Updated      time.Time  `json:"updated"`
	LastVerified *time.Time `json:"lastVerified"`
}

func (j backupJob) valid(now time.Time) bool {
	if j.Target != "local" && j.Target != "s3" && !(j.Target == "unset" && j.Phase == "setup") {
		return false
	}
	if j.Started.IsZero() || j.Updated.Before(j.Started) || j.Updated.After(now) {
		return false
	}
	if j.State == "verified" {
		return j.Phase == "complete" && j.LastVerified != nil && j.LastVerified.Equal(j.Updated)
	}
	if j.State != "running" && j.State != "failed" || j.LastVerified != nil && (j.LastVerified.IsZero() || j.LastVerified.After(j.Started)) {
		return false
	}
	switch j.Phase {
	case "setup", "capture", "database", "gateway", "upload", "restore", "compare":
		return true
	}
	return false
}

func backupJobView(view map[string]any, dir string, now time.Time) {
	var j backupJob
	err := readReport(dir, "status.json", func(r io.Reader) error {
		raw, err := io.ReadAll(io.LimitReader(r, 4097))
		if err != nil || len(raw) > 4096 {
			return errRecovery
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&j) != nil || dec.Decode(new(any)) != io.EOF || !j.valid(now) {
			return errRecovery
		}
		return nil
	})
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		view["jobInvalid"] = true
		return
	}
	view["backupJob"] = j
	view["jobStale"] = now.Sub(j.Updated) > 36*time.Hour || j.State == "running" && now.Sub(j.Started) > 2*time.Hour
}
