//go:build !linux

package ffsrc

import (
	"os/exec"
	"strconv"
	"strings"
)

// sameCmdline tells whether process pid runs args (ps joins the arguments
// with spaces; development machines only, the servers are Linux).
func sameCmdline(pid int, args []string) bool {
	out, err := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && strings.TrimSpace(string(out)) == strings.Join(args, " ")
}
