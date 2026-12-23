package sysmon

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DiskUsage is the used and total size of the file system holding dir.
func DiskUsage(dir string) (used, total uint64, ok bool) {
	var fs syscall.Statfs_t
	if dir == "" || syscall.Statfs(dir, &fs) != nil || fs.Blocks == 0 {
		return 0, 0, false
	}
	bs := uint64(fs.Bsize)
	total = fs.Blocks * bs
	return total - fs.Bavail*bs, total, true
}

// SelfService is the service name of this process when it is the only one
// known (the panel lists it as "Core (Go)").
const SelfService = "iptv-core"

// SelfSampler measures this process from /proc/self: CPU as % of one core
// against the previous call, resident memory and threads. The fallback when
// neither Docker nor systemd units can be read.
type SelfSampler struct {
	prevAt  time.Time
	prevCPU float64 // seconds
}

const clockTicks = 100.0 // USER_HZ on Linux

func (s *SelfSampler) Sample(now time.Time) (ServiceStats, bool) {
	st, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return ServiceStats{}, false
	}
	out := ServiceStats{Service: SelfService}
	// fields after the command: utime 14, stime 15, num_threads 20
	i := strings.LastIndexByte(string(st), ')')
	if i < 0 {
		return ServiceStats{}, false
	}
	f := strings.Fields(string(st)[i+1:])
	if len(f) < 18 {
		return ServiceStats{}, false
	}
	ut, _ := strconv.ParseFloat(f[11], 64)
	stime, _ := strconv.ParseFloat(f[12], 64)
	out.PIDs, _ = strconv.Atoi(f[17])
	cpu := (ut + stime) / clockTicks
	if sec := now.Sub(s.prevAt).Seconds(); !s.prevAt.IsZero() && sec > 0 && cpu >= s.prevCPU {
		out.CPUPct = (cpu - s.prevCPU) / sec * 100
	}
	s.prevAt, s.prevCPU = now, cpu
	if sm, err := os.ReadFile("/proc/self/statm"); err == nil {
		if f := strings.Fields(string(sm)); len(f) > 1 {
			rss, _ := strconv.ParseUint(f[1], 10, 64)
			out.MemBytes = rss * uint64(os.Getpagesize())
		}
	}
	return out, true
}
