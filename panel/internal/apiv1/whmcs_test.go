package apiv1

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestWHMCSModuleKnowsVersion: the WHMCS module a release ships (and the
// panel offers for download) knows this panel's api_version. Otherwise the
// module from the panel would warn that the panel is newer than it knows.
// deploy/whmcs-module.lock pins the release of github.com/IPTVOS/whmcs-module
// and its api_version; the panel release checks the zip has it.

func TestWHMCSModuleKnowsVersion(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/whmcs-module.lock")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) != 4 || f[0] != "iptvos-whmcs" {
			continue
		}
		v, _ := strconv.Atoi(f[2])
		if v != Version {
			t.Fatalf("the WHMCS module %s knows api_version %d, the panel speaks %d: release a module that knows it (github.com/IPTVOS/whmcs-module) and pin it in deploy/whmcs-module.lock", f[1], v, Version)
		}
		return
	}
	t.Fatal("no iptvos-whmcs line in deploy/whmcs-module.lock")
}
