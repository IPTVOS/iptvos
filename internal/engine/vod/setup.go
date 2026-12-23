package vod

// The default VOD layout the installers write (#71, #105, K-223: nobody
// edits a config). `iptv-agent storage-setup` gives an agent config what
// it lacks of it, on the file system with the most free space:
//
//   - the candidates are the mounted local file systems (ext2/3/4, xfs,
//     btrfs, zfs, f2fs, bcachefs) that are writable and not system places
//     (/boot, /home, /root, /tmp, /usr, /var/log, /run, /snap, Docker's
//     and the container tools' directories, removable media);
//   - the one with the most free space wins; when that is the file system
//     the agent's state directory is on (or none is found), the root is
//     <state dir>/vod, else <mount point>/iptvos-vod;
//   - under the root: library/, state/ and, when the file system has room
//     for it, a pull-through cache cache/ of 10 % of its size (at most
//     500 GB; none below 5 GB); two Watch Folders, watch/movies and
//     watch/series; the derivatives HLS, subtitles and poster.
//
// A config that already has a library keeps it (also a library someone
// set by hand), so an update never moves files; "derivatives" and
// "watch_folders" are added only when the config has no such key.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/confedit"
	"github.com/IPTVOS/iptvos/internal/engine/vod/cache"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
)

// Mount is a mounted file system (/proc/self/mounts).
type Mount struct {
	Dir      string
	Type     string
	ReadOnly bool
}

// DiskFunc tells a directory's file system's free and total bytes.
type DiskFunc func(dir string) (free, total uint64, err error)

// ParseMounts reads /proc/self/mounts.
func ParseMounts(r io.Reader) []Mount {
	var out []Mount
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		ro := false
		for _, o := range strings.Split(f[3], ",") {
			if o == "ro" {
				ro = true
			}
		}
		out = append(out, Mount{Dir: unescapeMount(f[1]), Type: f[2], ReadOnly: ro})
	}
	return out
}

// unescapeMount undoes the octal escapes of a mount point (\040 a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

var dataFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true, "bcachefs": true}

// systemDirs are never a VOD library's place (the agent's unit cannot
// write there, or they are not for data).
var systemDirs = []string{"/boot", "/efi", "/home", "/root", "/tmp", "/usr", "/var/log", "/var/tmp", "/run", "/proc", "/sys", "/dev",
	"/snap", "/var/snap", "/var/lib/docker", "/var/lib/containers", "/var/lib/lxd", "/media"}

func under(p, dir string) bool {
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// mountOf is the mount point dir is on (the longest that contains it).
func mountOf(dir string, mounts []Mount) string {
	best := ""
	for _, m := range mounts {
		if under(dir, m.Dir) && len(m.Dir) > len(best) {
			best = m.Dir
		}
	}
	return best
}

// DefaultRoot picks the directory a new VOD library goes under (the rule
// above): <stateDir>/vod, or <mount point>/iptvos-vod on another file
// system with more free space.
func DefaultRoot(stateDir string, mounts []Mount, disk DiskFunc) string {
	def := filepath.Join(stateDir, "vod")
	home := mountOf(stateDir, mounts)
	type cand struct {
		dir  string
		free uint64
	}
	var cands []cand
	seen := map[string]bool{}
	for _, m := range mounts {
		if seen[m.Dir] || !dataFS[m.Type] || m.ReadOnly || !filepath.IsAbs(m.Dir) || strings.ContainsAny(m.Dir, " \t\n") {
			continue
		}
		sys := false
		for _, s := range systemDirs {
			if m.Dir != "/" && under(m.Dir, s) {
				sys = true
			}
		}
		if sys {
			continue
		}
		seen[m.Dir] = true
		free, _, err := disk(m.Dir)
		if err != nil {
			continue
		}
		cands = append(cands, cand{m.Dir, free})
	}
	if len(cands) == 0 {
		return def
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].free > cands[j].free })
	best := cands[0]
	if best.dir == home {
		return def
	}
	// as much free space where the state directory is: it stays there
	if free, _, err := disk(stateDir); err == nil && free >= best.free {
		return def
	}
	return filepath.Join(best.dir, "iptvos-vod")
}

// Default cache size: 10 % of the file system, at most 500 GB; none when
// that is below 5 GB.
const (
	defaultCacheShare = 10
	maxDefaultCacheMB = 500 << 10
	minDefaultCacheMB = 5 << 10
)

// DefaultCacheMB is the default cache size on a file system of total bytes
// (0: no cache).
func DefaultCacheMB(total uint64) int64 {
	mb := int64(total/100*defaultCacheShare) >> 20
	if mb > maxDefaultCacheMB {
		mb = maxDefaultCacheMB
	}
	if mb < minDefaultCacheMB {
		return 0
	}
	return mb
}

// ErrBadConfig is an agent config SetDefaults cannot read.
var ErrBadConfig = errors.New("vod: the agent config is not a JSON object")

// DefaultDerivatives are what a default layout makes of an import: HLS
// (players asking for .m3u8, the subtitle renditions), WebVTT subtitles
// and a poster. Trickplay costs an encode per title: off.
var DefaultDerivatives = ingest.Derivatives{HLS: true, Subtitles: true, Poster: true}

// SetDefaults gives the agent config conf the default VOD layout under
// root, key by key, and leaves every key it has as it is:
//
//   - no library: library/ and state/ under root (and a cache of cacheMB
//     when > 0, unless it has one);
//   - no "derivatives": DefaultDerivatives;
//   - no "watch_folders": watch/movies (movie) and watch/series (series)
//     under the layout's root (LayoutRoot; root for a library set by hand).
//
// A key set on purpose ("derivatives": {} or "watch_folders": []) stays,
// so an operator can switch them off. It returns the config, whether it
// changed and the directories VOD writes to (the library, the state dir,
// the cache tiers, the default Watch Folders), which the service must be
// allowed to write. Only the "vod" block is rewritten; the rest of the
// file stays as it is, byte for byte.
func SetDefaults(conf []byte, root string, cacheMB int64) ([]byte, bool, []string, error) {
	raw, err := confedit.Get(conf, "vod")
	if err != nil {
		return nil, false, nil, ErrBadConfig
	}
	var v map[string]json.RawMessage
	if raw != nil && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := json.Unmarshal(raw, &v); err != nil || v == nil {
			return nil, false, nil, ErrBadConfig
		}
	}
	var cur Config
	if v != nil {
		if err := json.Unmarshal(raw, &cur); err != nil {
			return nil, false, nil, ErrBadConfig
		}
	}
	if v == nil {
		v = map[string]json.RawMessage{}
	}
	changed := false
	if cur.Library == "" {
		cur.Library, cur.StateDir = filepath.Join(root, "library"), filepath.Join(root, "state")
		v["library"], _ = json.Marshal(cur.Library)
		v["state_dir"], _ = json.Marshal(cur.StateDir)
		if cur.Cache == nil && cacheMB > 0 && !cur.Node {
			cur.Cache = cacheDefault(root, cacheMB)
			v["cache"], _ = json.Marshal(cur.Cache)
		}
		changed = true
	}
	if _, ok := v["derivatives"]; !ok {
		cur.Derivatives = DefaultDerivatives
		v["derivatives"], _ = json.Marshal(cur.Derivatives)
		changed = true
	}
	base := root
	if r := cur.LayoutRoot(); r != "" {
		base = r
	}
	if _, ok := v["watch_folders"]; !ok {
		cur.WatchFolders = defaultWatch(base)
		v["watch_folders"], _ = json.Marshal(cur.WatchFolders)
		changed = true
	}
	dirs := cur.dirs()
	// the default Watch Folders are the layout's own: made and listed (one
	// set by hand is the operator's, it is only read)
	for _, f := range defaultWatch(base) {
		for _, w := range cur.WatchFolders {
			if filepath.Clean(w.Path) == f.Path {
				dirs = append(dirs, f.Path)
			}
		}
	}
	if !changed {
		return conf, false, dirs, nil
	}
	block, _ := json.Marshal(v)
	out, err := confedit.Set(conf, "vod", block)
	if err != nil {
		return nil, false, nil, ErrBadConfig
	}
	return out, true, dirs, nil
}

// LayoutRoot is the directory of a default layout (library/ and state/
// side by side under it), "" for a library set by hand.
func (c *Config) LayoutRoot() string {
	if c.Library == "" || !filepath.IsAbs(c.Library) {
		return ""
	}
	r := filepath.Dir(filepath.Clean(c.Library))
	if filepath.Base(c.Library) != "library" || filepath.Clean(c.StateDir) != filepath.Join(r, "state") {
		return ""
	}
	return r
}

func defaultWatch(root string) []ingest.Folder {
	return []ingest.Folder{
		{Path: filepath.Join(root, "watch", "movies"), Kind: ingest.KindMovie},
		{Path: filepath.Join(root, "watch", "series"), Kind: ingest.KindSeries},
	}
}

func cacheDefault(root string, mb int64) *cache.Config {
	return &cache.Config{Hot: cache.TierConfig{Dir: filepath.Join(root, "cache"), MaxMB: mb}}
}

// dirs are the directories VOD writes to.
func (c *Config) dirs() []string {
	var out []string
	for _, d := range []string{c.Library, c.StateDir} {
		if d != "" {
			out = append(out, d)
		}
	}
	if c.Cache != nil {
		out = append(out, c.Cache.Hot.Dir)
		if c.Cache.Cold != nil {
			out = append(out, c.Cache.Cold.Dir)
		}
	}
	return out
}
