package record

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// maxRetentionMs is the retention of an archive whose own is not known (its
// settings file is missing): the longest a channel can keep (365 days).
const maxRetentionMs = 365 * 24 * 3600 * 1000

// metaFile holds an archive's settings in its directory.
const metaFile = "archive.json"

// archiveMeta are the settings an archive keeps on disk: its retention and
// its channel's number, so that an archive whose channel is no longer
// recorded here still expires by age and can still be found and served.
type archiveMeta struct {
	RetentionMs int64  `json:"retention_ms"`
	Num         uint64 `json:"num,omitempty"`
}

func readMeta(dir string) (archiveMeta, bool) {
	var m archiveMeta
	b, err := os.ReadFile(filepath.Join(dir, metaFile))
	if err != nil || json.Unmarshal(b, &m) != nil || m.RetentionMs < 0 {
		return m, false
	}
	return m, true
}

func writeMeta(dir string, m archiveMeta) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+metaFile+".tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, metaFile))
}
