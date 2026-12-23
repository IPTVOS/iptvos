package agent

import (
	"bufio"
	"io"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The server's own load in the report (protocol 17, #143): CPU, memory,
// network and uptime of the whole machine from /proc, for the Servers
// page. CPU and network are rates since the previous report; the first
// report after a start has no CPU figure yet (0) and no network rates.
// Protocol 18 (#145) adds the disks (one per device, from /proc/mounts)
// and the network interfaces' addresses, for the server page.

// hostMeter keeps the counters of the previous sample.
type hostMeter struct {
	mu      sync.Mutex
	procDir string // "/proc"; tests use a copy
	sysDir  string // "/sys"; tests use a copy
	at      time.Time
	cpu     cpuCounters
	rx, tx  uint64
	have    bool
	// the disks (protocol 18) are measured apart from the report, at most
	// every diskEvery: a statfs on a mount that hangs (an NFS server gone)
	// must not hold the reports up; the report carries the last result. A
	// mount that does not answer within diskWait is left out until its
	// statfs returns (hung, under hungMu)
	disks     []uplink.HostDisk
	diskAt    time.Time
	measuring bool
	diskWait  time.Duration
	hungMu    sync.Mutex
	hung      map[string]bool
	// tests: the disk usage of a mount point and the interfaces'
	// addresses (nil: record.DiskUsage, net.InterfaceAddrs); diskSync
	// measures within sample
	usage    func(dir string) (total, free uint64, ok bool)
	addrs    func() []string
	diskSync bool
	// the network card's speed (protocol 22, #189), read every nicEvery,
	// and the bytes of its interface at the previous sample (nicIf: the
	// interface they were read on)
	nic          nicInfo
	nicAt        time.Time
	nicRx, nicTx uint64
	nicIf        string
}

// diskEvery is how often the disks are measured.
const diskEvery = 30 * time.Second

type cpuCounters struct{ total, idle uint64 }

// sample reads the load now; nil when /proc cannot be read (not Linux).
func (m *hostMeter) sample(now time.Time) *uplink.HostLoad {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := m.procDir
	if dir == "" {
		dir = "/proc"
	}
	cpu, okCPU := readFile(dir+"/stat", parseCPU)
	mem, okMem := readFile(dir+"/meminfo", parseMem)
	if !okCPU || !okMem {
		return nil
	}
	h := &uplink.HostLoad{Cores: runtime.NumCPU(), MemTotal: mem.total, MemUsed: mem.total - min(mem.avail, mem.total)}
	if up, ok := readFile(dir+"/uptime", parseUptime); ok {
		h.UptimeS = up
	}
	net, okNet := readFile(dir+"/net/dev", parseNetDev)
	if m.nicAt.IsZero() || now.Sub(m.nicAt) >= nicEvery || now.Before(m.nicAt) {
		sys := m.sysDir
		if sys == "" {
			sys = "/sys"
		}
		m.nic, m.nicAt = nicSpeed(dir, sys), now
	}
	nicC, okNIC := net.per[m.nic.ifc]
	okNIC = okNIC && okNet && m.nic.ifc != ""
	if m.have {
		if cpu.total > m.cpu.total {
			dt, idle := cpu.total-m.cpu.total, uint64(0)
			if cpu.idle > m.cpu.idle {
				idle = cpu.idle - m.cpu.idle
			}
			busy := dt - min(idle, dt)
			h.CPUPct = float64(int(1000*float64(busy)/float64(dt))) / 10
		}
		if secs := now.Sub(m.at).Seconds(); okNet && secs > 0 && net.rx >= m.rx && net.tx >= m.tx {
			h.NetInBps = int64(float64(net.rx-m.rx) * 8 / secs)
			h.NetOutBps = int64(float64(net.tx-m.tx) * 8 / secs)
		}
		// the card's own rates: on the same interface as the last sample
		if secs := now.Sub(m.at).Seconds(); okNIC && m.nicIf == m.nic.ifc && secs > 0 && nicC.rx >= m.nicRx && nicC.tx >= m.nicTx {
			h.NICInBps = int64(float64(nicC.rx-m.nicRx) * 8 / secs)
			h.NICOutBps = int64(float64(nicC.tx-m.nicTx) * 8 / secs)
		}
	}
	m.at, m.cpu, m.have = now, cpu, true
	if okNet {
		m.rx, m.tx = net.rx, net.tx
	}
	m.nicIf = ""
	if okNIC {
		m.nicRx, m.nicTx, m.nicIf = nicC.rx, nicC.tx, m.nic.ifc
		h.NICIf = m.nic.ifc
	}
	if mounts, ok := readFile(dir+"/mounts", parseMounts); ok && !m.measuring && (m.diskAt.IsZero() || now.Sub(m.diskAt) >= diskEvery) {
		m.measuring, m.diskAt = true, now
		if m.diskSync {
			m.disks, m.measuring = m.measure(mounts), false
		} else {
			go func() {
				d := m.measure(mounts)
				m.mu.Lock()
				m.disks, m.measuring = d, false
				m.mu.Unlock()
			}()
		}
	}
	h.Disks = m.disks
	h.Addrs = m.interfaceAddrs()
	h.NICMbps, h.NICVirtual = m.nic.mbps, m.nic.virtual && m.nic.mbps > 0
	return h
}

// disks measures the mounts of real file systems, one per device (the
// shortest mount path of a device mounted twice that can be measured: a
// mount that is a file, as a container's /etc/hosts, cannot).
func (m *hostMeter) measure(mounts []mountEntry) []uplink.HostDisk {
	usage := m.usage
	if usage == nil {
		usage = func(dir string) (uint64, uint64, bool) {
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return 0, 0, false
			}
			u, err := record.DiskUsage(dir)
			return u.Total, u.Free, err == nil
		}
	}
	// the shortest mount of each device that can be measured
	list := slices.Clone(mounts)
	slices.SortStableFunc(list, func(a, b mountEntry) int { return len(a.mount) - len(b.mount) })
	done := map[string]bool{}
	var out []uplink.HostDisk
	for _, me := range list {
		if done[me.dev] {
			continue
		}
		total, free, ok := m.statfs(usage, me.mount)
		if !ok || total == 0 {
			continue
		}
		done[me.dev] = true
		out = append(out, uplink.HostDisk{Mount: me.mount, Total: total, Used: total - min(free, total)})
	}
	slices.SortFunc(out, func(a, b uplink.HostDisk) int { return strings.Compare(a.Mount, b.Mount) })
	if len(out) > uplink.MaxHostDisks {
		out = out[:uplink.MaxHostDisks]
	}
	return out
}

// statfs measures one mount, giving up after diskWait (default 5 s); a
// mount that hangs is not asked again until its call returns.
func (m *hostMeter) statfs(usage func(string) (uint64, uint64, bool), mount string) (uint64, uint64, bool) {
	m.hungMu.Lock()
	if m.hung[mount] {
		m.hungMu.Unlock()
		return 0, 0, false
	}
	m.hungMu.Unlock()
	type res struct {
		total, free uint64
		ok          bool
	}
	ch := make(chan res, 1)
	go func() {
		t, f, ok := usage(mount)
		ch <- res{t, f, ok}
	}()
	wait := m.diskWait
	if wait <= 0 {
		wait = 5 * time.Second
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.total, r.free, r.ok
	case <-timer.C:
	}
	m.hungMu.Lock()
	if m.hung == nil {
		m.hung = map[string]bool{}
	}
	m.hung[mount] = true
	m.hungMu.Unlock()
	go func() { // when it comes back, it is measured again
		<-ch
		m.hungMu.Lock()
		delete(m.hung, mount)
		m.hungMu.Unlock()
	}()
	return 0, 0, false
}

// interfaceAddrs lists the network interfaces' addresses, loopback,
// link-local and multicast left out: public ones first (a host's many
// private bridges must not push them out), IPv4 before IPv6.
func (m *hostMeter) interfaceAddrs() []string {
	var raw []string
	if m.addrs != nil {
		raw = m.addrs()
	} else if list, err := net.InterfaceAddrs(); err == nil {
		for _, a := range list {
			raw = append(raw, a.String())
		}
	}
	var v4, v6, p4, p6 []string
	seen := map[netip.Addr]bool{}
	for _, s := range raw {
		a, err := netip.ParseAddr(s)
		if err != nil {
			p, perr := netip.ParsePrefix(s) // "192.0.2.10/24"
			if perr != nil {
				continue
			}
			a = p.Addr()
		}
		a = a.Unmap().WithZone("")
		if !a.IsValid() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsUnspecified() || seen[a] {
			continue
		}
		seen[a] = true
		private := a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a)
		switch {
		case a.Is4() && !private:
			v4 = append(v4, a.String())
		case !private:
			v6 = append(v6, a.String())
		case a.Is4():
			p4 = append(p4, a.String())
		default:
			p6 = append(p6, a.String())
		}
	}
	out := slices.Concat(v4, v6, p4, p6)
	if len(out) > uplink.MaxHostAddrs {
		out = out[:uplink.MaxHostAddrs]
	}
	return out
}

func readFile[T any](path string, parse func(io.Reader) (T, bool)) (T, bool) {
	f, err := os.Open(path)
	if err != nil {
		var zero T
		return zero, false
	}
	defer f.Close()
	return parse(f)
}

// parseCPU reads the "cpu" line of /proc/stat: all jiffies and the idle
// ones (idle and iowait).
func parseCPU(r io.Reader) (cpuCounters, bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		var c cpuCounters
		for i, v := range f[1:] {
			if i >= 8 { // guest and guest_nice are counted in user and nice already
				break
			}
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return cpuCounters{}, false
			}
			c.total += n
			if i == 3 || i == 4 {
				c.idle += n
			}
		}
		return c, true
	}
	return cpuCounters{}, false
}

type memInfo struct{ total, avail uint64 }

// parseMem reads MemTotal and MemAvailable of /proc/meminfo (kB).
func parseMem(r io.Reader) (memInfo, bool) {
	var m memInfo
	var total, avail bool
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			m.total, total = n*1024, true
		case "MemAvailable:":
			m.avail, avail = n*1024, true
		}
	}
	return m, total && avail && m.total > 0
}

// parseUptime reads the seconds since boot of /proc/uptime.
func parseUptime(r io.Reader) (int64, bool) {
	b, err := io.ReadAll(io.LimitReader(r, 256))
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, false
	}
	s, err := strconv.ParseFloat(f[0], 64)
	if err != nil || s < 0 {
		return 0, false
	}
	return int64(s), true
}

// diskFS are the file systems that hold data (not proc, tmpfs, overlay
// layers, snaps …).
var diskFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true,
	"jfs": true, "reiserfs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true, "fuseblk": true, "exfat": true, "vfat": true, "ntfs3": true}

type mountEntry struct{ dev, mount string }

// parseMounts reads /proc/mounts: the mounts of data file systems, and
// the root when it is an overlay (a container).
func parseMounts(r io.Reader) ([]mountEntry, bool) {
	var out []mountEntry
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		dev, mount, fs := f[0], unescapeMount(f[1]), f[2]
		if !diskFS[fs] && !(fs == "overlay" && mount == "/") {
			continue
		}
		if slices.ContainsFunc([]string{"/boot", "/snap", "/proc", "/sys", "/run", "/dev"}, func(p string) bool {
			return mount == p || strings.HasPrefix(mount, p+"/")
		}) {
			continue
		}
		out = append(out, mountEntry{dev: dev, mount: mount})
	}
	return out, true
}

// unescapeMount undoes /proc/mounts' octal escapes (\040 is a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

type netCounters struct{ rx, tx uint64 }

// netDev is /proc/net/dev: the sum over the interfaces (loopback left
// out) and each interface's own bytes (#189: the card's).
type netDev struct {
	netCounters
	per map[string]netCounters
}

// parseNetDev reads the bytes received and sent of /proc/net/dev.
func parseNetDev(r io.Reader) (netDev, bool) {
	c := netDev{per: map[string]netCounters{}}
	seen := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue // the two header lines
		}
		name = strings.TrimSpace(name)
		if name == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		rx, err1 := strconv.ParseUint(f[0], 10, 64)
		tx, err2 := strconv.ParseUint(f[8], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		c.rx += rx
		c.tx += tx
		c.per[name] = netCounters{rx, tx}
		seen = true
	}
	return c, seen
}
