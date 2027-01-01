package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
)

// storageSetupCmd: iptv-agent storage-setup -config <file> -state <dir> [-owner iptvos]
// (vod-setup is the same command under its first name, #71)
//
// The installers (deploy/panel/iptvos, lbinstall.sh) run it as root on
// every install and update (#71, #104, #105, K-223: nobody edits the
// config). It gives the config what it lacks of the default storage, key
// by key, and keeps every key it has:
//
//   - a VOD library, state dir and cache (vod.DefaultRoot: the file system
//     with the most free space), the derivatives (HLS, subtitles, poster)
//     and two Watch Folders, movies and series (vod.SetDefaults);
//   - a recording directory beside the library (record.SetDefaults), so
//     catch-up and Minute Delay record.
//
// Its directories are made and given to the owner. It prints "changed" or
// "same", then the directories the agent writes to, one per line (the
// service's ReadWritePaths). Further storage belongs here as well, so the
// installers stay as they are.
func storageSetupCmd(name string, args []string) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	conf := fs.String("config", "", "the agent config (JSON)")
	state := fs.String("state", "", "the agent's state directory (the default storage goes under it on its file system)")
	owner := fs.String("owner", "", "the service user that gets the directories")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *conf == "" || *state == "" || !filepath.IsAbs(*state) {
		fmt.Fprintln(os.Stderr, "usage: iptv-agent "+name+" -config <file> -state <absolute dir> [-owner <user>]")
		return 2
	}
	var mounts []vod.Mount
	if f, err := os.Open("/proc/self/mounts"); err == nil {
		mounts = vod.ParseMounts(f)
		f.Close()
	}
	if err := storageSetup(*conf, *state, vod.DefaultRoot(*state, mounts, diskUsage), *owner, diskUsage, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, name+":", err)
		return 1
	}
	return 0
}

func diskUsage(dir string) (uint64, uint64, error) {
	u, err := record.DiskUsage(dir)
	return u.Free, u.Total, err
}

// storageSetup gives the config at confPath the default storage under root
// (what it lacks of it; stateDir is the agent's state directory) and makes
// the directories.
func storageSetup(confPath, stateDir, root, owner string, disk vod.DiskFunc, out io.Writer) error {
	// the parents made here must be readable by the service whatever umask
	// root has (a hardened host's 027 would lock it out of its own storage)
	defer syscall.Umask(syscall.Umask(0o022))
	b, err := os.ReadFile(confPath)
	if err != nil {
		return err
	}
	st, err := os.Stat(confPath)
	if err != nil {
		return err
	}
	var cacheMB int64
	if _, total, err := disk(filepath.Dir(root)); err == nil {
		cacheMB = vod.DefaultCacheMB(total)
	}
	nb, changed, dirs, err := vod.SetDefaults(b, root, cacheMB)
	if err != nil {
		return err
	}
	// the recordings go beside the library (the same disk rules guard both:
	// imports pause when the recording disk is full)
	var lib struct {
		VOD vod.Config `json:"vod"`
	}
	if err := json.Unmarshal(nb, &lib); err != nil {
		return err
	}
	recRoot := root
	if r := lib.VOD.LayoutRoot(); r != "" {
		recRoot = r
	}
	if !lib.VOD.Node { // a VOD node has no channels: nothing to record
		nb2, recChanged, recDir, err := record.SetDefaults(nb, record.DefaultDir(recRoot, stateDir))
		if err != nil {
			return err
		}
		nb, changed = nb2, changed || recChanged
		dirs = append(dirs, recDir)
	}
	uid, gid := -1, -1
	if owner != "" {
		u, err := user.Lookup(owner)
		if err != nil {
			return err
		}
		uid, _ = strconv.Atoi(u.Uid)
		gid, _ = strconv.Atoi(u.Gid)
	}
	// a library known before whose disk is not mounted now: its directories
	// are on that disk, and making them on the mount point would fill the
	// system disk. They stay listed (the service may write there once it is back)
	away := vod.LibraryAway(lib.VOD, stateDir)
	beside := filepath.Dir(filepath.Clean(lib.VOD.Library))
	// absolute paths, cleaned (a relative one set by hand is the agent's to
	// refuse); a path the unit file or the installers' line-by-line reading
	// would take apart is refused. The directories first: a config naming
	// one that cannot be made is not written
	var made []string
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			continue
		}
		if strings.ContainsFunc(d, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '%' || r == '\\' }) {
			return fmt.Errorf("%q: control characters, %% and \\ are not allowed in a storage path", d)
		}
		if d = filepath.Clean(d); slices.Contains(made, d) {
			continue
		}
		if !away || !strings.HasPrefix(d, beside+"/") {
			if err := safeMkdir(d, uid, gid); err != nil {
				return err
			}
		}
		made = append(made, d)
	}
	if changed {
		if err := writeConf(confPath, st, nb); err != nil {
			return err
		}
	}
	word := "same"
	if changed {
		word = "changed"
	}
	fmt.Fprintln(out, word)
	for _, d := range made {
		fmt.Fprintln(out, d)
	}
	return nil
}

// writeConf replaces the config at confPath (st: its stat) with b, keeping
// its mode and owner.
func writeConf(confPath string, st os.FileInfo, b []byte) error {
	tmp := confPath + ".new"
	if err := os.WriteFile(tmp, b, st.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Chmod(tmp, st.Mode().Perm()); err != nil {
		os.Remove(tmp)
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok { // the config's owner stays
		if err := os.Lchown(tmp, int(sys.Uid), int(sys.Gid)); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, confPath); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
