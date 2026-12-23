package ffx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// TestLimitsLinux: a run gets the address-space limit and the priority.
func TestLimitsLinux(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "show")
	// wait a moment: the limits are set right after the start
	os.WriteFile(script, []byte("#!/bin/sh\nsleep 0.3\ngrep 'Max address space' /proc/$$/limits\ncut -d' ' -f19 /proc/$$/stat\n"), 0o755)
	r := ffx.NewRunner(ffx.Config{FFprobe: script, RlimitASMB: 1500, Nice: 7}, nil)
	out, err := r.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "1572864000") || strings.TrimSpace(lines[1]) != "7" {
		t.Fatalf("%q", out)
	}
}
