//go:build linux || darwin || freebsd

package record

import "syscall"

// DiskUsage measures the file system that holds dir (free: what an
// unprivileged process may still use).
func DiskUsage(dir string) (Usage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return Usage{}, err
	}
	bs := uint64(st.Bsize)
	return Usage{Total: uint64(st.Blocks) * bs, Free: uint64(st.Bavail) * bs}, nil
}
