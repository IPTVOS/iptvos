package agent

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func writeProc(t *testing.T, dir string, stat, net string) {
	t.Helper()
	files := map[string]string{
		"stat":    stat,
		"meminfo": "MemTotal:        8000000 kB\nMemFree:          100000 kB\nMemAvailable:    6000000 kB\n",
		"uptime":  "93784.52 371234.10\n",
		"net/dev": "Inter-|   Receive                                                |  Transmit\n" +
			" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
			"    lo: 999999 10 0 0 0 0 0 0 999999 10 0 0 0 0 0 0\n" + net,
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHostLoad(t *testing.T) {
	dir := t.TempDir()
	m := &hostMeter{procDir: dir}
	at := time.Unix(1000, 0)
	writeProc(t, dir, "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3 4\n",
		"  eth0: 1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0\n  eth1: 500 1 0 0 0 0 0 0 0 1 0 0 0 0 0 0\n")
	h := m.sample(at)
	if h == nil {
		t.Fatal("no load")
	}
	// the first sample: memory and uptime, no rates yet
	if h.MemTotal != 8000000*1024 || h.MemUsed != 2000000*1024 || h.UptimeS != 93784 || h.CPUPct != 0 || h.NetInBps != 0 || h.NetOutBps != 0 {
		t.Fatalf("first sample: %+v", h)
	}
	// 1000 jiffies later, 250 of them idle or iowait: 75 % busy; 10 s with
	// 10,000 bytes in and 5,000 out (loopback left out)
	writeProc(t, dir, "cpu  500 0 450 900 150 0 0 0 0 0\n",
		"  eth0: 8000 1 0 0 0 0 0 0 7000 1 0 0 0 0 0 0\n  eth1: 3500 1 0 0 0 0 0 0 0 1 0 0 0 0 0 0\n")
	h = m.sample(at.Add(10 * time.Second))
	if h.CPUPct != 75 {
		t.Errorf("cpu %v, want 75", h.CPUPct)
	}
	if h.NetInBps != 8000 || h.NetOutBps != 4000 {
		t.Errorf("network in %d out %d, want 8000 and 4000 bit/s", h.NetInBps, h.NetOutBps)
	}
	// counters that went back (an interface removed) give no rate, not a negative one
	writeProc(t, dir, "cpu  600 0 450 900 150 0 0 0 0 0\n", "  eth0: 10 1 0 0 0 0 0 0 10 1 0 0 0 0 0 0\n")
	if h = m.sample(at.Add(20 * time.Second)); h.NetInBps != 0 || h.NetOutBps != 0 || h.CPUPct != 100 {
		t.Errorf("after a reset: %+v", h)
	}
}

func TestHostLoadNoProc(t *testing.T) {
	m := &hostMeter{procDir: filepath.Join(t.TempDir(), "missing")}
	if h := m.sample(time.Now()); h != nil {
		t.Fatalf("load without /proc: %+v", h)
	}
}

// Main's agent_restart (protocol 17) hands over to a new process like an
// upgrade, once at a time.
func TestAgentRestartMessage(t *testing.T) {
	a := New(Config{}, channel.Timing{}, nil)
	var calls atomic.Int32
	release := make(chan struct{})
	a.OnUpgrade(func(stopWorkers bool) (upgrade.Result, error) {
		if stopWorkers {
			t.Error("a restart stops no workers")
		}
		calls.Add(1)
		<-release
		return upgrade.Result{}, nil
	})
	l := &LB{a: a, log: slog.New(slog.DiscardHandler)}
	l.onMessage(uplink.Message{Type: uplink.MsgAgentRestart})
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	l.onMessage(uplink.Message{Type: uplink.MsgAgentRestart}) // while the first runs: ignored
	close(release)
	for l.restarting.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d handovers, want 1", n)
	}
}

// TestHostDisksAndAddrs (protocol 18, #145): one disk per device (its
// shortest mount), file systems that hold no data and files left out; the
// interfaces' addresses without loopback and link-local, IPv4 first.
func TestHostDisksAndAddrs(t *testing.T) {
	dir := t.TempDir()
	writeProc(t, dir, "cpu  100 0 100 700 100 0 0 0 0 0\n", "  eth0: 1 1 0 0 0 0 0 0 1 1 0 0 0 0 0 0\n")
	mounts := "overlay / overlay rw,relatime 0 0\n" +
		"proc /proc proc rw 0 0\n" +
		"tmpfs /dev tmpfs rw 0 0\n" +
		"/dev/vda1 /etc/hosts ext4 rw 0 0\n" +
		"/dev/vda1 /srv/media ext4 rw 0 0\n" +
		"/dev/vdb1 /mnt/big\\040disk xfs rw 0 0\n" +
		"/dev/vda15 /boot/efi vfat rw 0 0\n" +
		"/dev/loop3 /snap/core/1 squashfs ro 0 0\n" +
		"/dev/vdc1 /gone ext4 rw 0 0\n"
	if err := os.WriteFile(filepath.Join(dir, "mounts"), []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
	m := &hostMeter{procDir: dir, diskSync: true,
		usage: func(d string) (uint64, uint64, bool) {
			switch d {
			case "/":
				return 100, 60, true
			case "/etc/hosts", "/gone": // a file; an unreadable mount
				return 0, 0, false
			case "/srv/media":
				return 1000, 250, true
			case "/mnt/big disk":
				return 4000, 4000, true
			}
			t.Errorf("measured %q", d)
			return 0, 0, false
		},
		addrs: func() []string {
			return []string{"127.0.0.1/8", "2001:db8::10/64", "fe80::1/64", "198.51.100.7/24", "10.0.0.5/8", "::1/128", "198.51.100.7/32"}
		}}
	h := m.sample(time.Unix(1000, 0))
	if h == nil {
		t.Fatal("no load")
	}
	want := []uplink.HostDisk{{Mount: "/", Total: 100, Used: 40}, {Mount: "/mnt/big disk", Total: 4000, Used: 0}, {Mount: "/srv/media", Total: 1000, Used: 750}}
	if len(h.Disks) != len(want) {
		t.Fatalf("disks %+v, want %+v", h.Disks, want)
	}
	for i := range want {
		if h.Disks[i] != want[i] {
			t.Errorf("disk %d: %+v, want %+v", i, h.Disks[i], want[i])
		}
	}
	// /dev/vda1: /etc/hosts is its shortest mount but a file; /srv/media stands for it
	if got := strings.Join(h.Addrs, " "); got != "198.51.100.7 2001:db8::10 10.0.0.5" {
		t.Errorf("addresses %q", got)
	}
}

// TestHostDisksApart: the disks are measured apart from the report, at
// most every diskEvery; a mount that hangs holds up neither the report nor
// the other mounts and is left out until it answers again.
func TestHostDisksApart(t *testing.T) {
	dir := t.TempDir()
	writeProc(t, dir, "cpu  100 0 100 700 100 0 0 0 0 0\n", "  eth0: 1 1 0 0 0 0 0 0 1 1 0 0 0 0 0 0\n")
	if err := os.WriteFile(filepath.Join(dir, "mounts"), []byte("/dev/vda1 / ext4 rw 0 0\nnas:/v /mnt/nas nfs4 rw 0 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hang := make(chan struct{})
	var nasCalls atomic.Int32
	m := &hostMeter{procDir: dir, diskWait: 50 * time.Millisecond, addrs: func() []string { return nil },
		usage: func(d string) (uint64, uint64, bool) {
			if d == "/mnt/nas" {
				nasCalls.Add(1)
				<-hang
				return 1000, 100, true
			}
			return 100, 50, true
		}}
	disksAt := func(at time.Time, want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			done := make(chan *uplink.HostLoad, 1)
			go func() { done <- m.sample(at) }()
			var h *uplink.HostLoad
			select {
			case h = <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("a hanging disk held the report up")
			}
			if len(h.Disks) == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("at %v: disks %+v, want %d", at, h.Disks, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	t0 := time.Unix(1000, 0)
	disksAt(t0, 1) // "/" measured, the NAS given up after diskWait
	disksAt(t0.Add(time.Minute), 1)
	if n := nasCalls.Load(); n != 1 {
		t.Errorf("the hanging mount was asked %d times", n)
	}
	close(hang)
	time.Sleep(50 * time.Millisecond)
	disksAt(t0.Add(2*time.Minute), 2)
}
