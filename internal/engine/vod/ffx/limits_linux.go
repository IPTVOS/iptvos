package ffx

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// limit sets the address-space limit and the priority of a started run.
// Both are set from outside right after the start: Linux has no way to set
// them for the child between fork and exec from Go. FFmpeg starts its
// threads (which inherit the priority) and maps its buffers only after it
// has parsed its arguments and opened the input, so the window is the
// dynamic loader's time.
func limit(pid int, as uint64, nice int) error {
	var errs []error
	if as > 0 {
		if err := unix.Prlimit(pid, unix.RLIMIT_AS, &unix.Rlimit{Cur: as, Max: as}, nil); err != nil {
			errs = append(errs, err)
		}
	}
	if nice != 0 {
		if err := syscall.Setpriority(syscall.PRIO_PROCESS, pid, nice); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
