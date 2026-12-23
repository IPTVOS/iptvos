package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// modulePackage: the host command's way to the package with modules
// (deploy/panel/iptvos, docs/modules.md). It runs as the panel's user with the
// panel's settings (systemd-run with its EnvironmentFiles), reads the panel's
// account link and signed entitlement, and never changes them:
//
//	iptv-core module-package status
//	    prints "modules" when a module running now has its code in the package
//	    with modules, else "open" (no request)
//	iptv-core module-package fetch -version <v> -arch <amd64|arm64> -out <dir>
//	    downloads that package from IPTV OS into dir (SHA256SUMS, its .sig and
//	    the package) and checks it with the release key (RELEASE_PUBKEY);
//	    prints the package's file name
//
// Exit codes: 0 done, 3 no module needs the package with modules (or IPTV OS
// says so), 4 IPTV OS has no such package, 1 another error, 2 usage.
func modulePackage(args []string) int {
	usage := func() int {
		fmt.Fprintln(os.Stderr, "usage: iptv-core module-package status | fetch -version <v> -arch <amd64|arm64> -out <dir>")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "module-package:", err)
		return 1
	}
	box, err := secure.NewBox(cfg.SecretKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "module-package:", err)
		return 1
	}
	link := hqlink.New(cfg.HQURL, cfg.HQAllowHTTP, cfg.DataDir, box, version, nil)
	if err := link.SetEntitlementKey(cfg.HQEntitlementKey); err != nil {
		fmt.Fprintln(os.Stderr, "module-package:", err)
		return 1
	}
	switch args[0] {
	case "status":
		if link.NeedsModulesPackage() {
			fmt.Println("modules")
		} else {
			fmt.Println("open")
		}
		return 0
	case "fetch":
		fs := flag.NewFlagSet("module-package fetch", flag.ContinueOnError)
		v := fs.String("version", "", "the version")
		arch := fs.String("arch", "", "amd64 or arm64")
		out := fs.String("out", "", "the directory to write to")
		if err := fs.Parse(args[1:]); err != nil || *v == "" || *arch == "" || *out == "" {
			return usage()
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		name, err := link.FetchPackage(ctx, *v, *arch, *out, cfg.ReleasePubKey)
		switch {
		case errors.Is(err, hqlink.ErrNoPackageModule):
			fmt.Fprintln(os.Stderr, "module-package: no module of this panel needs the package with modules")
			return 3
		case errors.Is(err, hqlink.ErrNoPackage):
			fmt.Fprintf(os.Stderr, "module-package: IPTV OS has no package with modules for %s (%s)\n", *v, *arch)
			return 4
		case errors.Is(err, hqlink.ErrNotLinked):
			fmt.Fprintln(os.Stderr, "module-package: the panel is not linked to an IPTV OS account")
			return 3
		case err != nil:
			fmt.Fprintln(os.Stderr, "module-package:", err)
			return 1
		}
		fmt.Println(name)
		return 0
	}
	return usage()
}
