package main

import (
	"testing"

	"github.com/IPTVOS/iptvos/tools/bench/report"
)

func TestParseProc(t *testing.T) {
	var p report.ProcSample
	parseProcStatus("Name:\tiptv-agent\nVmRSS:\t   20480 kB\nRssAnon:\t   12288 kB\nRssFile:\t    8192 kB\nRssShmem:\t       0 kB\nThreads:\t12\n", &p)
	if p.RSS != 20<<20 || p.Anon != 12<<20 || p.File != 8<<20 || p.Threads != 12 {
		t.Fatalf("%+v", p)
	}
	stat := "1234 (iptv agent) x) S 1 1234 1234 0 -1 4194560 100 0 0 0 250 150 0 0 20 0 12 0 100 0 0"
	if cpu := parseProcCPU(stat, 100); cpu != 4 {
		t.Fatalf("cpu %v", cpu)
	}
	dev := "Inter-|   Receive |  Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes packets\n    lo: 100 1 0 0 0 0 0 0 100 1 0 0 0 0 0 0\n  eth0: 5000 10 0 0 0 0 0 0 7000 12 0 0 0 0 0 0\n"
	n := parseNetDev(dev, "lb1", 1)
	if len(n) != 1 || n[0].Iface != "eth0" || n[0].RX != 5000 || n[0].TX != 7000 {
		t.Fatalf("%+v", n)
	}
}
