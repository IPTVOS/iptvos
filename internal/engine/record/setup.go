package record

// The default recording directory the installers write (#104, K-223:
// nobody edits a config). `iptv-agent storage-setup` gives an agent config
// without "record.dir" one next to the VOD library, on the file system with
// the most free space (DefaultDir); the disk rules above (85/92/97 %, 5 GB
// floor) keep it from filling that disk. A config with a directory keeps it.

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/IPTVOS/iptvos/internal/engine/confedit"
)

// ErrBadConfig is an agent config SetDefaults cannot read.
var ErrBadConfig = errors.New("record: the agent config is not a JSON object")

// DefaultDir is the recording directory beside a storage root that
// vod.DefaultRoot made: <state dir>/vod gives <state dir>/record,
// <mount>/iptvos-vod gives <mount>/iptvos-record. Any other root (a
// library set by hand, maybe a disk mounted there) keeps the recordings
// inside it: <root>/record.
func DefaultDir(root, stateDir string) string {
	root = filepath.Clean(root)
	if root == filepath.Join(stateDir, "vod") {
		return filepath.Join(stateDir, "record")
	}
	if filepath.Base(root) == "iptvos-vod" {
		return filepath.Join(filepath.Dir(root), "iptvos-record")
	}
	return filepath.Join(root, "record")
}

// SetDefaults gives the agent config conf "record.dir" = dir when it has
// none; its other record keys and the rest of the file stay as they are.
// It returns the config, whether it changed and the recording directory
// (the one it had, or dir).
func SetDefaults(conf []byte, dir string) ([]byte, bool, string, error) {
	raw, err := confedit.Get(conf, "record")
	if err != nil {
		return nil, false, "", ErrBadConfig
	}
	var r map[string]json.RawMessage
	if raw != nil && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := json.Unmarshal(raw, &r); err != nil || r == nil {
			return nil, false, "", ErrBadConfig
		}
	}
	var cur struct {
		Dir string `json:"dir"`
	}
	if r != nil {
		if err := json.Unmarshal(raw, &cur); err != nil {
			return nil, false, "", ErrBadConfig
		}
	}
	if cur.Dir != "" {
		return conf, false, cur.Dir, nil
	}
	if !filepath.IsAbs(dir) {
		return nil, false, "", errors.New("record: the default directory must be absolute")
	}
	if r == nil {
		r = map[string]json.RawMessage{}
	}
	r["dir"], _ = json.Marshal(dir)
	block, _ := json.Marshal(r)
	out, err := confedit.Set(conf, "record", block)
	if err != nil {
		return nil, false, "", ErrBadConfig
	}
	return out, true, dir, nil
}
