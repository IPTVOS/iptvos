package ffx

import (
	"os"
	"strconv"
)

// FirstToGo makes a started run the one the kernel ends first when the server
// has no memory left (best effort).
func FirstToGo(pid int) {
	_ = os.WriteFile("/proc/"+strconv.Itoa(pid)+"/oom_score_adj", []byte("1000"), 0)
}
