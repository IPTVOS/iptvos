//go:build unix && !linux

package ingest

func openBelow(dfd int, name string) (int, error) { return walkBelow(dfd, name) }
