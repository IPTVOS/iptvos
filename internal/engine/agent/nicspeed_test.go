package agent

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeSys writes files below dir (path → content; content "" with a
// trailing slash in the path makes a directory).
func fakeSys(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if name[len(name)-1] == '/' {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const routeHead = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

const defRoute = "\t00000000\t0102000A\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"

func TestNICSpeed(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  nicInfo
	}{
		{"plain card", map[string]string{
			"proc/net/route":              routeHead + "eth0\t00000000\t0102000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" + "eth0\t0002000A\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n",
			"sys/class/net/eth0/speed":    "10000\n",
			"sys/class/net/eth0/device/":  "",
			"sys/class/net/eth1/speed":    "1000\n",
			"sys/class/net/lo/speed":      "-1\n",
			"sys/class/net/docker0/brif/": "",
		}, nicInfo{10000, "eth0", false}},
		{"lowest metric wins", map[string]string{
			"proc/net/route": routeHead + "eth0\t00000000\t0102000A\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" +
				"eth1\t00000000\t0102000A\t0003\t0\t0\t100\t00000000\t0\t0\t0\n",
			"sys/class/net/eth0/speed":   "10000\n",
			"sys/class/net/eth1/speed":   "1000\n",
			"sys/class/net/eth1/device/": "",
		}, nicInfo{1000, "eth1", false}},
		{"virtual card names no speed", map[string]string{
			"proc/net/route":           routeHead + "ens3" + defRoute,
			"sys/class/net/ens3/speed": "-1\n",
		}, nicInfo{0, "ens3", true}},
		{"no speed file", map[string]string{
			"proc/net/route":        routeHead + "venet0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n",
			"sys/class/net/venet0/": "",
		}, nicInfo{0, "venet0", true}},
		// M6: a VM's card names the hypervisor's speed, not the uplink's
		{"virtio in a VM", map[string]string{
			"proc/net/route":                    routeHead + "ens18" + defRoute,
			"sys/class/net/ens18/speed":         "10000\n",
			"sys/class/net/ens18/device/uevent": "DRIVER=virtio_net\nMODALIAS=virtio:d00000001v00001AF4\n",
		}, nicInfo{10000, "ens18", true}},
		{"vmxnet3 in a VM", map[string]string{
			"proc/net/route":                     routeHead + "ens192" + defRoute,
			"sys/class/net/ens192/speed":         "10000\n",
			"sys/class/net/ens192/device/uevent": "DRIVER=vmxnet3\nPCI_ID=15AD:07B0\n",
		}, nicInfo{10000, "ens192", true}},
		{"real card with a driver", map[string]string{
			"proc/net/route":                     routeHead + "enp1s0" + defRoute,
			"sys/class/net/enp1s0/speed":         "25000\n",
			"sys/class/net/enp1s0/device/uevent": "DRIVER=mlx5_core\n",
		}, nicInfo{25000, "enp1s0", false}},
		{"tun", map[string]string{
			"proc/net/route":               routeHead + "tun0" + defRoute,
			"sys/class/net/tun0/speed":     "10\n",
			"sys/class/net/tun0/tun_flags": "0x1001\n",
			"sys/class/net/tun0/device/":   "",
		}, nicInfo{10, "tun0", true}},
		{"veth in a container", map[string]string{
			"proc/net/route":           routeHead + "eth0" + defRoute,
			"sys/class/net/eth0/speed": "10000\n",
		}, nicInfo{10000, "eth0", true}},
		{"bond: its own speed", map[string]string{
			"proc/net/route":                     routeHead + "bond0" + defRoute,
			"sys/class/net/bond0/bonding/slaves": "eno1 eno2 eno3\n",
			"sys/class/net/bond0/speed":          "20000\n",
			"sys/class/net/eno1/speed":           "10000\n",
			"sys/class/net/eno1/device/":         "",
			"sys/class/net/eno2/speed":           "10000\n",
			"sys/class/net/eno2/device/":         "",
			"sys/class/net/eno3/speed":           "-1\n", // down: left out
			"sys/class/net/eno3/device/":         "",
		}, nicInfo{20000, "bond0", false}},
		// M5: active-backup sends on one member at a time; the kernel's
		// bond speed says so, the members' sum would double it
		{"bond: active-backup", map[string]string{
			"proc/net/route":                     routeHead + "bond0" + defRoute,
			"sys/class/net/bond0/bonding/slaves": "eno1 eno2\n",
			"sys/class/net/bond0/bonding/mode":   "active-backup 1\n",
			"sys/class/net/bond0/speed":          "10000\n",
			"sys/class/net/eno1/speed":           "10000\n",
			"sys/class/net/eno1/device/":         "",
			"sys/class/net/eno2/speed":           "10000\n",
			"sys/class/net/eno2/device/":         "",
		}, nicInfo{10000, "bond0", false}},
		{"bond names no speed: sum of members", map[string]string{
			"proc/net/route":                     routeHead + "bond0" + defRoute,
			"sys/class/net/bond0/bonding/slaves": "eno1 eno2\n",
			"sys/class/net/bond0/speed":          "-1\n",
			"sys/class/net/eno1/speed":           "1000\n",
			"sys/class/net/eno1/device/":         "",
			"sys/class/net/eno2/speed":           "1000\n",
			"sys/class/net/eno2/device/":         "",
		}, nicInfo{2000, "bond0", false}},
		{"bridge: its physical port, not the taps", map[string]string{
			"proc/net/route":                     routeHead + "vmbr0" + defRoute,
			"sys/class/net/vmbr0/brif/enp1s0/":   "",
			"sys/class/net/vmbr0/brif/tap100i0/": "",
			"sys/class/net/enp1s0/speed":         "1000\n",
			"sys/class/net/enp1s0/device/":       "",
			"sys/class/net/tap100i0/speed":       "10\n",
			"sys/class/net/tap100i0/tun_flags":   "0x1002\n",
		}, nicInfo{1000, "enp1s0", false}},
		{"bridge with no physical port", map[string]string{
			"proc/net/route":                "br0" + defRoute,
			"sys/class/net/br0/brif/veth1/": "",
			"sys/class/net/veth1/speed":     "10000\n",
		}, nicInfo{0, "br0", true}},
		{"VLAN on a card", map[string]string{
			"proc/net/route":                     routeHead + "eth0.100" + defRoute,
			"sys/class/net/eth0.100/lower_eth0/": "",
			"sys/class/net/eth0.100/speed":       "25000\n", // the kernel passes the parent's through
			"sys/class/net/eth0/speed":           "25000\n",
			"sys/class/net/eth0/device/":         "",
		}, nicInfo{25000, "eth0", false}},
		// L10: a Proxmox host: bridge vmbr0 on VLAN bond0.100 on bond0
		{"bridge on a VLAN on a bond", map[string]string{
			"proc/net/route":                       routeHead + "vmbr0" + defRoute,
			"sys/class/net/vmbr0/brif/bond0.100/":  "",
			"sys/class/net/vmbr0/brif/tap101i0/":   "",
			"sys/class/net/tap101i0/tun_flags":     "0x1002\n",
			"sys/class/net/bond0.100/lower_bond0/": "",
			"sys/class/net/bond0/bonding/slaves":   "eno1 eno2\n",
			"sys/class/net/bond0/speed":            "20000\n",
			"sys/class/net/eno1/speed":             "10000\n",
			"sys/class/net/eno1/device/":           "",
			"sys/class/net/eno2/speed":             "10000\n",
			"sys/class/net/eno2/device/":           "",
		}, nicInfo{20000, "bond0", false}},
		{"IPv6 only", map[string]string{
			"proc/net/route": routeHead,
			"proc/net/ipv6_route": "00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 eth0\n" +
				"00000000000000000000000000000000 00 00000000000000000000000000000000 00 00000000000000000000000000000000 ffffffff 00000001 00000000 00200200 lo\n",
			"sys/class/net/eth0/speed":   "1000\n",
			"sys/class/net/eth0/device/": "",
		}, nicInfo{1000, "eth0", false}},
		{"no default route", map[string]string{
			"proc/net/route":           routeHead + "eth0\t0002000A\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n",
			"sys/class/net/eth0/speed": "1000\n",
		}, nicInfo{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			fakeSys(t, dir, c.files)
			if got := nicSpeed(filepath.Join(dir, "proc"), filepath.Join(dir, "sys")); got != c.want {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// H1: the card's rates are its own interface's, not the sum of every
// interface (a bond and its members, a bridge and its port, a VLAN and
// its parent each count the same bytes).
func TestHostLoadNICRates(t *testing.T) {
	cases := []struct {
		name       string
		route      string
		sys        map[string]string
		dev0, dev1 string // /proc/net/dev lines at 0 s and 10 s
		wantIf     string
		wantOut    int64 // bit/s
		sumOut     int64 // what the sum of every interface says
	}{
		{"bond and its members", "bond0", map[string]string{
			"sys/class/net/bond0/bonding/slaves": "eno1 eno2\n",
			"sys/class/net/bond0/speed":          "2000\n",
			"sys/class/net/eno1/device/":         "",
			"sys/class/net/eno2/device/":         "",
		},
			"  eno1: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n  eno2: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n bond0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n",
			"  eno1: 0 0 0 0 0 0 0 0 600000000 0 0 0 0 0 0 0\n  eno2: 0 0 0 0 0 0 0 0 400000000 0 0 0 0 0 0 0\n bond0: 0 0 0 0 0 0 0 0 1000000000 0 0 0 0 0 0 0\n",
			"bond0", 800_000_000, 1_600_000_000},
		{"bridge and its port", "vmbr0", map[string]string{
			"sys/class/net/vmbr0/brif/enp1s0/": "",
			"sys/class/net/enp1s0/speed":       "1000\n",
			"sys/class/net/enp1s0/device/":     "",
		},
			"enp1s0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n vmbr0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n",
			"enp1s0: 0 0 0 0 0 0 0 0 1000000000 0 0 0 0 0 0 0\n vmbr0: 0 0 0 0 0 0 0 0 900000000 0 0 0 0 0 0 0\n",
			"enp1s0", 800_000_000, 1_520_000_000},
		{"VLAN and its parent", "eth0.100", map[string]string{
			"sys/class/net/eth0.100/lower_eth0/": "",
			"sys/class/net/eth0/speed":           "1000\n",
			"sys/class/net/eth0/device/":         "",
		},
			"  eth0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\neth0.100: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n",
			"  eth0: 0 0 0 0 0 0 0 0 1000000000 0 0 0 0 0 0 0\neth0.100: 0 0 0 0 0 0 0 0 1000000000 0 0 0 0 0 0 0\n",
			"eth0", 800_000_000, 1_600_000_000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			proc := filepath.Join(dir, "proc")
			files := map[string]string{"proc/net/route": routeHead + c.route + defRoute}
			for k, v := range c.sys {
				files[k] = v
			}
			writeProc(t, proc, "cpu  100 0 100 700 100 0 0 0 0 0\n", c.dev0)
			fakeSys(t, dir, files)
			m := &hostMeter{procDir: proc, sysDir: filepath.Join(dir, "sys"), addrs: func() []string { return nil }, diskSync: true}
			at := time.Unix(1000, 0)
			if h := m.sample(at); h == nil || h.NICIf != c.wantIf || h.NICOutBps != 0 {
				t.Fatalf("first: %+v", h)
			}
			writeProc(t, proc, "cpu  200 0 200 1400 200 0 0 0 0 0\n", c.dev1)
			h := m.sample(at.Add(10 * time.Second))
			if h.NICIf != c.wantIf || h.NICOutBps != c.wantOut || h.NetOutBps != c.sumOut {
				t.Errorf("if %q out %d (sum %d), want %q %d (sum %d)", h.NICIf, h.NICOutBps, h.NetOutBps, c.wantIf, c.wantOut, c.sumOut)
			}
		})
	}
}

// The report carries the speed, read again only every nicEvery.
func TestHostLoadNICSpeed(t *testing.T) {
	dir := t.TempDir()
	proc, sys := filepath.Join(dir, "proc"), filepath.Join(dir, "sys")
	writeProc(t, proc, "cpu  100 0 100 700 100 0 0 0 0 0\n", "  eth0: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0\n")
	fakeSys(t, dir, map[string]string{
		"proc/net/route":             routeHead + "eth0\t00000000\t0102000A\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
		"sys/class/net/eth0/speed":   "1000\n",
		"sys/class/net/eth0/device/": "",
	})
	m := &hostMeter{procDir: proc, sysDir: sys, addrs: func() []string { return nil }, diskSync: true}
	at := time.Unix(1000, 0)
	if h := m.sample(at); h == nil || h.NICMbps != 1000 {
		t.Fatalf("first report: %+v", h)
	}
	fakeSys(t, dir, map[string]string{"sys/class/net/eth0/speed": "10000\n"})
	if h := m.sample(at.Add(time.Minute)); h.NICMbps != 1000 {
		t.Errorf("read again before nicEvery: %d", h.NICMbps)
	}
	if h := m.sample(at.Add(nicEvery + time.Minute)); h.NICMbps != 10000 {
		t.Errorf("after nicEvery: %d, want 10000", h.NICMbps)
	}
}
