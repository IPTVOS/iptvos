package agent

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The network card's speed (protocol 22, #189): the link speed of the
// interface the server's default route leaves through, as ethtool reports
// it (/sys/class/net/<if>/speed, Mbit/s). A bond counts its own speed (the
// kernel's figure for its mode: the sum of its active members, or the one
// active member of an active-backup bond), else the sum of its members; a
// bridge its fastest physical port; a VLAN its parent's. A card that names
// no speed (-1, or no file) stays unknown (0): the panel then asks the
// operator for the provider's port speed.
//
// The card's bytes are counted on the interface whose speed counts (a bond
// itself, a bridge's port, a VLAN's parent): the sum of every interface
// counts a bond and its members, a bridge and its port, a VLAN and its
// parent several times over. A virtual card (a VM's virtio, vmxnet3 or
// emulated e1000, a veth, tun or tap) names a speed that says nothing
// about the host's uplink: the report marks it (NICVirtual) and the panel
// does not limit by it.

// nicEvery is how often the speed is read again (a bond may gain or lose a
// member, a card may renegotiate).
const nicEvery = 5 * time.Minute

// nicInfo is what the agent knows of the default route's card.
type nicInfo struct {
	mbps    int    // link speed, 0: unknown
	ifc     string // the interface whose bytes count ("": no default route)
	virtual bool   // the speed comes from a virtual card
}

// nicSpeed is the default route's card: its speed in Mbit/s (0 when
// unknown), the interface to count its bytes on and whether it is virtual.
func nicSpeed(procDir, sysDir string) nicInfo {
	ifc := defaultRouteIf(procDir)
	if ifc == "" {
		return nicInfo{}
	}
	return linkOf(filepath.Join(sysDir, "class", "net"), ifc, 0)
}

// defaultRouteIf is the interface of the IPv4 default route with the
// lowest metric (/proc/net/route), else of the IPv6 one
// (/proc/net/ipv6_route); "" when there is none.
func defaultRouteIf(procDir string) string {
	if ifc, ok := readFile(filepath.Join(procDir, "net", "route"), parseRoute4); ok && ifc != "" {
		return ifc
	}
	ifc, _ := readFile(filepath.Join(procDir, "net", "ipv6_route"), parseRoute6)
	return ifc
}

// parseRoute4 reads /proc/net/route: Iface Destination Gateway Flags RefCnt
// Use Metric Mask … (hexadecimal); the default route has destination and
// mask 0 and is up (flag 0x1).
func parseRoute4(r io.Reader) (string, bool) {
	best, bestMetric := "", int64(-1)
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 8 || f[0] == "Iface" || f[1] != "00000000" || f[7] != "00000000" || f[0] == "lo" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&1 == 0 {
			continue
		}
		metric, err := strconv.ParseInt(f[6], 10, 64)
		if err != nil {
			continue
		}
		if bestMetric < 0 || metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	return best, true
}

// parseRoute6 reads /proc/net/ipv6_route: destination, its prefix length,
// source, its length, next hop, metric, refcount, use, flags, interface;
// the default route is ::/0 (not the "unreachable" route on lo).
func parseRoute6(r io.Reader) (string, bool) {
	best, bestMetric := "", uint64(0)
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 || f[1] != "00" || strings.Trim(f[0], "0") != "" || f[9] == "lo" {
			continue
		}
		metric, err := strconv.ParseUint(f[5], 16, 32)
		if err != nil {
			continue
		}
		if best == "" || metric < bestMetric {
			best, bestMetric = f[9], metric
		}
	}
	return best, true
}

// linkOf resolves interface ifc below netDir (/sys/class/net), following
// bonds, bridges and VLANs a few levels deep.
func linkOf(netDir, ifc string, depth int) nicInfo {
	if depth > 4 || !ifName(ifc) {
		return nicInfo{}
	}
	dir := filepath.Join(netDir, ifc)
	// a bond: its own speed first (the kernel knows its mode: an
	// active-backup bond is as fast as its active member), else the sum of
	// its members that name one; virtual when no member is physical
	if b, err := os.ReadFile(filepath.Join(dir, "bonding", "slaves")); err == nil {
		out := nicInfo{ifc: ifc, virtual: true}
		sum := 0
		for _, m := range strings.Fields(string(b)) {
			mi := linkOf(netDir, m, depth+1)
			sum += mi.mbps
			if !mi.virtual {
				out.virtual = false
			}
		}
		if out.mbps = readSpeed(filepath.Join(dir, "speed")); out.mbps == 0 {
			out.mbps = sum
		}
		return out
	}
	// a bridge: its fastest physical port (a card, a bond, or a VLAN on
	// one); taps and veths name speeds of their own that say nothing about
	// the uplink. Its bytes are that port's: the bridge itself counts only
	// what the host sends, not its guests
	if ports, err := os.ReadDir(filepath.Join(dir, "brif")); err == nil {
		best := nicInfo{ifc: ifc, virtual: true}
		for _, p := range ports {
			if !physical(netDir, p.Name(), 0) {
				continue
			}
			if pi := linkOf(netDir, p.Name(), depth+1); pi.ifc != "" && (best.ifc == ifc || pi.mbps > best.mbps) {
				best = pi
			}
		}
		return best
	}
	// a VLAN (or a macvlan) on one card: that card's speed and bytes (the
	// card carries its other VLANs too)
	if lower := lowerOf(dir); lower != "" {
		return linkOf(netDir, lower, depth+1)
	}
	return nicInfo{mbps: readSpeed(filepath.Join(dir, "speed")), ifc: ifc, virtual: virtualNIC(dir)}
}

// ifName: a plain interface name (never a path).
func ifName(ifc string) bool {
	return ifc != "" && !strings.ContainsAny(ifc, "/\x00") && ifc != "." && ifc != ".."
}

// lowerOf is the one interface below a VLAN or macvlan (its lower_<if>
// link), "" when there is none or more than one.
func lowerOf(dir string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	lower := ""
	for _, e := range ents {
		if name, ok := strings.CutPrefix(e.Name(), "lower_"); ok {
			if lower != "" {
				return ""
			}
			lower = name
		}
	}
	return lower
}

// physical: a card with a device behind it, a bond, or a VLAN on one.
func physical(netDir, ifc string, depth int) bool {
	if depth > 4 || !ifName(ifc) {
		return false
	}
	dir := filepath.Join(netDir, ifc)
	if _, err := os.Stat(filepath.Join(dir, "device")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "bonding")); err == nil {
		return true
	}
	if lower := lowerOf(dir); lower != "" {
		return physical(netDir, lower, depth+1)
	}
	return false
}

// virtualDrivers are the drivers of the network cards hypervisors give
// their guests: their speed is whatever the hypervisor reports (often a
// fixed 10000 or 1000), not the host's uplink.
var virtualDrivers = map[string]bool{
	"virtio_net": true, "vmxnet3": true, "vmxnet": true, "e1000": true, "hv_netvsc": true,
	"xen_netfront": true, "xen-netfront": true, "vif": true, "pcnet32": true, "8139cp": true, "ne2k-pci": true,
}

// virtualNIC: a card without a device (veth, dummy …), a tun or tap, or
// one whose driver is a hypervisor's.
func virtualNIC(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "tun_flags")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return true
	}
	return virtualDrivers[nicDriver(dir)]
}

// nicDriver is the driver of a card: its device's uevent (DRIVER=), else
// the name its driver link points to.
func nicDriver(dir string) string {
	if b, err := os.ReadFile(filepath.Join(dir, "device", "uevent")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if d, ok := strings.CutPrefix(strings.TrimSpace(l), "DRIVER="); ok {
				return d
			}
		}
	}
	if t, err := os.Readlink(filepath.Join(dir, "device", "driver")); err == nil {
		return filepath.Base(t)
	}
	return ""
}

// readSpeed reads a speed file: Mbit/s, 0 for -1, "unknown" or an error
// (a card that is down cannot be read at all).
func readSpeed(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || n <= 0 || n >= 1<<31-1 { // -1 and SPEED_UNKNOWN as unsigned
		return 0
	}
	return int(n)
}
