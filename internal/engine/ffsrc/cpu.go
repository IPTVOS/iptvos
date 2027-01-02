package ffsrc

import (
	"strconv"
	"strings"
)

// parseTicks reads the line of /proc/<pid>/stat. The program's name may hold
// spaces and brackets: the fields are counted from its last ")".
func parseTicks(s string) (uint64, bool) {
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, false
	}
	f := strings.Fields(s[i+1:]) // f[0] is the state, field 3
	if len(f) < 13 {
		return 0, false
	}
	u, err1 := strconv.ParseUint(f[11], 10, 64)
	k, err2 := strconv.ParseUint(f[12], 10, 64)
	return u + k, err1 == nil && err2 == nil
}
