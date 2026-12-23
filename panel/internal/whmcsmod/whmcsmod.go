// Package whmcsmod finds the WHMCS module a panel release ships (the
// release of github.com/IPTVOS/whmcs-module that deploy/whmcs-module.lock
// pins; the panel release puts it into the release directory) and tells what a WHMCS installation needs to know about it:
// version, size, SHA-256, the changelog of that version, the lowest panel
// api_version it works with, and the release key's signature of its
// checksum. The panel offers it under Account › API keys and to the module
// itself (GET /api/v1/ping, /api/v1/whmcs-module/download).
package whmcsmod

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

// Offered: the module is offered at all. On since panel 1.1.0, the release
// that ships the module's first public version 1.0.0 (IPT-369); off, the
// panel answers as if its build had none.
var Offered = true

// The files of the release directory: the zip and, signed with the release
// key (deploy/release-signing.pub), the sha256sum line of the zip.
const (
	SumsFile = "WHMCS-SHA256SUMS"
	SigFile  = "WHMCS-SHA256SUMS.sig"
)

// Module is the WHMCS module of a release directory.
type Module struct {
	Path    string // the zip
	File    string // its name, iptvos-whmcs-<version>.zip
	Version string
	Size    int64
	ModTime time.Time
	SHA256  string // hex
	// Changelog: the entries of this version in the zip's CHANGELOG.md.
	Changelog []string
	// MinAPIVersion: the lowest panel api_version the module works with
	// (lib/Service.php MIN_API_VERSION, else API_VERSION; 1 without either).
	MinAPIVersion int
	// Sums and Sig: SumsFile and SigFile (nil when the release has none,
	// e.g. a build from before they were made).
	Sums []byte
	Sig  []byte
}

var zipName = regexp.MustCompile(`^iptvos-whmcs-([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)\.zip$`)

// cache is the zip read last (cached).
var cache struct {
	sync.Mutex
	key string
	m   *Module
}

// Find returns the module in dir, the newest version should there be
// several; os.ErrNotExist when there is none or it is not offered.
func Find(dir string) (*Module, error) {
	if !Offered || dir == "" {
		return nil, os.ErrNotExist
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	name, version := "", ""
	for _, e := range entries {
		if m := zipName.FindStringSubmatch(e.Name()); m != nil && e.Type().IsRegular() && (name == "" || updates.Newer(m[1], version)) {
			name, version = e.Name(), m[1]
		}
	}
	if name == "" {
		return nil, os.ErrNotExist
	}
	path := filepath.Join(dir, name)
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	m, err := cached(path, version, st)
	if err != nil {
		return nil, err
	}
	out := *m
	// a pair that is not there or not whole is left out: the module then
	// sees an unsigned release and does not update itself by one click
	if sums, err := os.ReadFile(filepath.Join(dir, SumsFile)); err == nil {
		if sig, err := os.ReadFile(filepath.Join(dir, SigFile)); err == nil && len(sig) == 64 {
			out.Sums, out.Sig = sums, sig
		}
	}
	return &out, nil
}

// cached reads the zip only when it changed.
func cached(path, version string, st os.FileInfo) (*Module, error) {
	key := path + "|" + strconv.FormatInt(st.Size(), 10) + "|" + st.ModTime().String()
	cache.Lock()
	defer cache.Unlock()
	if cache.key == key {
		return cache.m, nil
	}
	m, err := read(path, version, st)
	if err != nil {
		return nil, err
	}
	cache.key, cache.m = key, m
	return m, nil
}

func read(path, version string, st os.FileInfo) (*Module, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return nil, err
	}
	m := &Module{Path: path, File: st.Name(), Version: version, Size: st.Size(), ModTime: st.ModTime(),
		SHA256: hex.EncodeToString(sum.Sum(nil)), Changelog: []string{}, MinAPIVersion: 1}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return m, nil // offered as it is: what WHMCS checks is the hash
	}
	for _, name := range []string{"modules/addons/iptvos/CHANGELOG.md", "modules/servers/iptvos/CHANGELOG.md"} {
		if raw, err := fileIn(z, name); err == nil {
			m.Changelog = Changelog(raw, version)
			break
		}
	}
	if raw, err := fileIn(z, "modules/servers/iptvos/lib/Service.php"); err == nil {
		m.MinAPIVersion = minAPIVersion(raw)
	}
	return m, nil
}

// Open opens the zip; the caller closes it.
func (m *Module) Open() (*os.File, error) { return os.Open(m.Path) }

func fileIn(z *zip.Reader, name string) ([]byte, error) {
	f, err := z.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

var (
	minAPI = regexp.MustCompile(`const MIN_API_VERSION = (\d+);`)
	api    = regexp.MustCompile(`const API_VERSION = (\d+);`)
)

func minAPIVersion(php []byte) int {
	for _, re := range []*regexp.Regexp{minAPI, api} {
		if m := re.FindSubmatch(php); m != nil {
			if n, err := strconv.Atoi(string(m[1])); err == nil && n > 0 {
				return n
			}
		}
	}
	return 1
}

// Changelog returns the entries of version in a CHANGELOG.md, at most 50:
// under its "## " heading ("## 1.0.0", "## [1.0.0] – 2026-12-01" …) up to
// the next one, each list item and each paragraph is one entry, its wrapped
// lines joined, as plain text: the module escapes what it shows, so
// **bold**, `code` and [links](url) lose their markdown.
func Changelog(md []byte, version string) []string {
	out := []string{}
	in := false
	var cur []string
	flush := func() bool {
		if len(cur) > 0 {
			out = append(out, plainText(strings.Join(cur, " ")))
			cur = nil
		}
		return len(out) == 50
	}
	sc := bufio.NewScanner(strings.NewReader(string(md)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if h, ok := strings.CutPrefix(line, "## "); ok {
			if in {
				break
			}
			in = headingVersion(h) == version
			continue
		}
		if !in {
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			if flush() {
				return out
			}
			continue
		}
		if item, ok := listItem(line); ok {
			if flush() {
				return out
			}
			line = item
		}
		cur = append(cur, line)
	}
	flush()
	return out
}

var ordered = regexp.MustCompile(`^\d+[.)] `)

// listItem: the text of a "- ", "* ", "+ " or "1. " item.
func listItem(line string) (string, bool) {
	for _, m := range []string{"- ", "* ", "+ "} {
		if t, ok := strings.CutPrefix(line, m); ok {
			return strings.TrimSpace(t), true
		}
	}
	if m := ordered.FindString(line); m != "" {
		return strings.TrimSpace(line[len(m):]), true
	}
	return line, false
}

var (
	mdLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdStrong = regexp.MustCompile(`\*\*(\S(?:.*?\S)?)\*\*`)
	mdUnder  = regexp.MustCompile(`(^|[^\w])__(\S(?:.*?\S)?)__([^\w]|$)`)
	mdEm     = regexp.MustCompile(`\*(\S(?:[^*]*?\S)?)\*`)
)

// plainText drops the inline markdown of a line; a code span keeps its
// text as written (`public_url_missing`, `**`).
func plainText(s string) string {
	parts := strings.Split(s, "`")
	if len(parts)%2 == 0 { // an unmatched backtick is text
		parts[len(parts)-2] += "`" + parts[len(parts)-1]
		parts = parts[:len(parts)-1]
	}
	for i := 0; i < len(parts); i += 2 {
		t := mdLink.ReplaceAllString(parts[i], "$1")
		t = mdStrong.ReplaceAllString(t, "$1")
		t = mdUnder.ReplaceAllString(t, "$1$2$3")
		parts[i] = mdEm.ReplaceAllString(t, "$1")
	}
	return strings.Join(strings.Fields(strings.Join(parts, "")), " ")
}

func headingVersion(h string) string {
	h = strings.TrimSpace(h)
	if i := strings.IndexAny(h, " \t("); i >= 0 {
		h = h[:i]
	}
	return strings.TrimPrefix(strings.Trim(h, "[]"), "v")
}

// Serve sends the module of dir as a download; false: there is none and
// nothing was written.
func Serve(w http.ResponseWriter, r *http.Request, dir string) bool {
	m, err := Find(dir)
	if err != nil {
		return false
	}
	f, err := m.Open()
	if err != nil {
		return false
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+m.File+`"`)
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, m.File, m.ModTime, f)
	return true
}
