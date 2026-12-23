package sysmon

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Native installations (no Docker): every part runs as a systemd service, so
// its CPU, memory and processes come from the service's cgroup (v2).
// Network rates per service are not available this way (the host total is).

// cgroupRoot is the system.slice the core's own service runs in (from
// /proc/self/cgroup: "0::/system.slice/iptvos-core.service" on a server, one
// level deeper when systemd itself runs in a container or VM slice); the
// other services are its siblings.
var cgroupRoot = func() string {
	if b, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if p, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok && strings.HasSuffix(p, ".service") {
				return filepath.Join("/sys/fs/cgroup", filepath.Dir(p))
			}
		}
	}
	return "/sys/fs/cgroup/system.slice"
}()

// unitSample is the previous CPU reading of a service.
type unitSample struct {
	at  time.Time
	cpu uint64 // microseconds
}

func readKV(path string) map[string]uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	out := map[string]uint64{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		out[k] = n
	}
	return out
}

func readUint(path string) uint64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n
}

// systemdAvailable reports whether the units' cgroups can be read.
func (m *Monitor) systemdAvailable() bool {
	if len(m.o.Units) == 0 {
		return false
	}
	_, err := os.Stat(cgroupRoot)
	return err == nil
}

func (m *Monitor) systemdStats(now time.Time) []ServiceStats {
	services := []ServiceStats{}
	for name, unit := range m.o.Units {
		dir := filepath.Join(cgroupRoot, unit)
		if _, err := os.Stat(dir); err != nil {
			continue // not running here
		}
		s := ServiceStats{Service: name, PIDs: int(readUint(filepath.Join(dir, "pids.current")))}
		// working set like `docker stats`: without reclaimable page cache
		mem := readUint(filepath.Join(dir, "memory.current"))
		if inactive := readKV(filepath.Join(dir, "memory.stat"))["inactive_file"]; mem > inactive {
			mem -= inactive
		}
		s.MemBytes = mem
		cur := unitSample{at: now, cpu: readKV(filepath.Join(dir, "cpu.stat"))["usage_usec"]}
		if prev, ok := m.prevUnit[unit]; ok && cur.cpu >= prev.cpu {
			if sec := cur.at.Sub(prev.at).Seconds(); sec > 0 {
				s.CPUPct = float64(cur.cpu-prev.cpu) / 1e6 / sec * 100
			}
		}
		m.prevUnit[unit] = cur
		services = append(services, s)
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Service < services[j].Service })
	return services
}
