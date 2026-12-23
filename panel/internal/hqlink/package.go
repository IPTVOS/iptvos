package hqlink

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// The package with modules (K-111, plan 22 WP3; docs/modules.md). Paid code
// ships in a second package of each release, built from the same commit with
// the modules laid over it and signed with the same release key. It is not
// published: IPTV OS hands it to a linked panel whose entitlement holds a
// module with "pkg" (its code is in that package). The panel asks for it only
// when the owner switches (Maintenance › Updates) or the host updates a panel
// that runs it; the host command (deploy/panel/iptvos) checks the signature
// again before it installs anything.

// PackageName: the file name of the package with modules.
func PackageName(version, arch string) string {
	return "iptvos-panel-modules-" + version + "-linux-" + arch + ".tar.gz"
}

var (
	pkgVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)
	// ErrNoPackageModule: no module running now needs the package with modules (nothing was asked).
	ErrNoPackageModule = errors.New("hqlink: no module of this panel needs the package with modules")
	// ErrNoPackage: IPTV OS has no package with modules for that version and architecture.
	ErrNoPackage = errors.New("hqlink: IPTV OS has no package with modules for this version")
)

// maxPackage: a package with modules is far smaller; a longer answer is not one.
const maxPackage = 2 << 30

// PackageModules: the keys of the modules running now whose code is in the package with modules.
func (s *Service) PackageModules() []string {
	out := []string{}
	for _, m := range s.Entitlements().Modules {
		if m.Package && !m.Trial { // IPTV OS hands no package to a trial either
			out = append(out, m.Key)
		}
	}
	return out
}

// NeedsModulesPackage: a module running now has its code in the package with modules.
func (s *Service) NeedsModulesPackage() bool { return len(s.PackageModules()) > 0 }

// FetchPackage downloads the package with modules of version for arch
// (amd64, arm64) into dir – SHA256SUMS, SHA256SUMS.sig and the package – and
// checks it with the release key (pubPath) the way the host does. Only a
// linked panel with a module that needs it asks; IPTV OS checks the same again.
func (s *Service) FetchPackage(ctx context.Context, version, arch, dir, pubPath string) (string, error) {
	if !pkgVersionRe.MatchString(version) || (arch != "amd64" && arch != "arm64") {
		return "", fmt.Errorf("hqlink: bad version or architecture: %q %q", version, arch)
	}
	s.mu.Lock()
	tok := s.token()
	s.mu.Unlock()
	if tok == "" {
		return "", ErrNotLinked
	}
	if !s.NeedsModulesPackage() {
		return "", ErrNoPackageModule
	}
	in := map[string]string{"version": version, "arch": arch}
	var meta struct {
		Name    string `json:"name"`
		Sums    string `json:"sha256sums"`
		SumsSig string `json:"sha256sums_sig"` // base64
		Size    int64  `json:"size"`
	}
	if err := s.call(ctx, "/api/panel/v1/package", tok, in, &meta); err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			switch ae.Code {
			case "no_package":
				return "", ErrNoPackage
			case "not_entitled":
				return "", ErrNoPackageModule
			}
		}
		return "", err
	}
	name := PackageName(version, arch) // ours, not the answer's: the file name decides what the host installs
	sig, err := base64.StdEncoding.DecodeString(meta.SumsSig)
	if meta.Name != name || err != nil || meta.Sums == "" || len(meta.Sums) > 64<<10 || meta.Size <= 0 || meta.Size > maxPackage {
		return "", errors.New("hqlink: IPTV OS answered with something that is not the package asked for")
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(meta.Sums), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.sig"), sig, 0o644); err != nil {
		return "", err
	}
	if err := s.download(ctx, tok, in, filepath.Join(dir, name), meta.Size); err != nil {
		return "", err
	}
	if err := updates.VerifyRelease(pubPath, dir, name); err != nil {
		_ = os.Remove(filepath.Join(dir, name))
		return "", err
	}
	return name, nil
}

// download streams the package (POST /api/panel/v1/package/file) to path.
func (s *Service) download(ctx context.Context, tok string, in any, path string, size int64) error {
	b, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.hq+"/api/panel/v1/package/file", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "iptvos-panel/"+s.version)
	req.Header.Set("Authorization", "Bearer "+tok)
	c := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: s.http.CheckRedirect, Transport: s.http.Transport}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &apiError{Status: resp.StatusCode, Code: "download_failed"}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, size+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = fmt.Errorf("hqlink: the package has %d bytes, IPTV OS said %d", n, size)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}
