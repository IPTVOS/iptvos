package ffsrc

import (
	"os"
	"strconv"
)

// procTicks is the processor time process pid has used, all its threads, in
// ticks (utime and stime of /proc/<pid>/stat).
func procTicks(pid int) (uint64, bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	return parseTicks(string(b))
}
