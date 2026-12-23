package main

import "syscall"

func limitAddressSpace(mb int) error {
	if mb <= 0 {
		return nil
	}
	n := uint64(mb) << 20
	return syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: n, Max: n})
}
