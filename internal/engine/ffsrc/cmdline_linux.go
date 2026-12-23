package ffsrc

import (
	"os"
	"slices"
	"strconv"
	"strings"
)

// sameCmdline tells whether process pid runs exactly args.
func sameCmdline(pid int, args []string) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || len(b) == 0 {
		return false
	}
	return slices.Equal(strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"), args)
}
