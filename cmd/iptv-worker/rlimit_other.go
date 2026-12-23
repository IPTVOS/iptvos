//go:build !linux

package main

// limitAddressSpace is Linux only: other systems count address space in ways
// (shared caches, large reservations) that make RLIMIT_AS useless.
func limitAddressSpace(int) error { return nil }
