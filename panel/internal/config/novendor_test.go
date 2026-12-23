package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoVendorPaths (roadmap İ-20, #46): a self-hosted panel has no way in
// for the vendor and no hosted mode – no vendor client or its settings, no
// routes the vendor app calls (status, enrolment, support sign-in, owner
// access, Main setup over SSH, the Main's logs), no vendor backups or update
// offers, no pool pushed in. Nothing in the panel's Go code may bring them
// back.
func TestNoVendorPaths(t *testing.T) {
	banned := []string{
		"VENDOR_URL", "VENDOR_TOKEN", "VENDOR_PUBLIC_URL", "VendorURL", "VendorToken",
		"internal/licensing", "internal/accountpool",
		"/internal/v1/vendor/", "/internal/v1/backups", "/internal/v1/update", "/internal/v1/main-domain",
		"/internal/v1/node-dns", "/internal/v1/panel-domains", "/internal/v1/sandbox", "/internal/v1/pool",
		"/api/auth/support", "servers/main/setup", "SetHosted(", "HostedMain(", "RegisterVendor",
	}
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "ui" || d.Name() == "docs") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "novendor_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, s := range banned {
			if strings.Contains(string(b), s) {
				t.Errorf("%s: %q – a path from the vendor into the panel (or hosted mode) is back", p, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
