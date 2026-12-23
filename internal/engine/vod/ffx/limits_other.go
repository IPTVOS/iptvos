//go:build !linux

package ffx

import "syscall"

// limit sets the priority of a started run. The address-space limit is
// Linux only (the servers); elsewhere it is not applied.
func limit(pid int, _ uint64, nice int) error {
	if nice == 0 {
		return nil
	}
	return syscall.Setpriority(syscall.PRIO_PROCESS, pid, nice)
}
