//go:build !linux

package ffsrc

// procTicks: the processor time of a process is read on Linux only (the
// servers); elsewhere a conversion's share is not known.
func procTicks(int) (uint64, bool) { return 0, false }
