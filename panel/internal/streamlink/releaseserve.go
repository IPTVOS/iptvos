package streamlink

// Load balancers get the release from Main, never from the internet (the
// owner's decision of 19 Dec 2026: the release repository is private until
// it goes public, and only Main holds the token that reads it). The host
// command keeps the open package's release files of every kept release in
// RELEASE_DIST_DIR/<version>/ (iptvos release-keep: SHA256SUMS, its
// signature, the amd64 and arm64 packages), and the panel serves them on its
// control port:
//
//	GET /lb/v1/release/<version>/<file>  SHA256SUMS, SHA256SUMS.sig, iptvos-panel-<version>-linux-<arch>.tar.gz
//	GET /lb/v1/release/lbinstall.sh      the installer of the load balancers (the release key in it)
//	GET /lb/v1/install.sh                the install command's first step (below)
//
// Who may read them: an enrolled load balancer with its link certificate
// (mutual TLS, as on the control stream; its updater, lbinstall.sh
// auto-update, #181), or the bearer of a download token. A token is made
// for one install only (an install over SSH: an hour, dropped when the job
// ends; the install command: as long as its enrollment code, dropped when
// the server enrolls), names one server and one version, and lives in
// memory: a restart of the panel voids it.
//
// The install command carries no download token and no enrollment code:
// only a bootstrap token, good for one GET of /lb/v1/install.sh and spent
// by it (the command line can be seen in the process list and the shell's
// history). The script that GET returns holds the download token and the
// code; it writes the token into a header file and gives the code to the
// installer on its standard input, so neither is ever on a command line. The load balancer checks Main's
// certificate against the link CA it got with the install (over the SSH
// login whose host key was checked, or pinned in the install command), and
// it verifies the release's signature with the release key as before: Main
// only hands over the bytes.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base32"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func (e *Engine) registerRelease(mux *http.ServeMux) {
	mux.HandleFunc("GET /lb/v1/release/{version}/{file}", e.serveRelease)
	mux.HandleFunc("GET /lb/v1/release/lbinstall.sh", e.serveLBScript)
	mux.HandleFunc("GET /lb/v1/install.sh", e.serveInstall)
}

// sshTokenTTL is how long a download token of an install over SSH lives
// (the job drops it when it ends).
const sshTokenTTL = time.Hour

// releasePkgRe is a package of the open release, by architecture.
var releasePkgRe = regexp.MustCompile(`^iptvos-panel-([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)-linux-(amd64|arm64)\.tar\.gz$`)

type dlToken struct {
	lb      uint32
	version string
	expires time.Time
	// boot: the install command's bootstrap token, good for one GET of
	// /lb/v1/install.sh only; code is the enrollment code its script carries
	boot bool
	code string
}

func tokenKey(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return string(h[:])
}

// newDownloadToken makes a download token for server lb and version v.
func (e *Engine) newDownloadToken(lb uint32, v string, ttl time.Duration) string {
	return e.addToken(dlToken{lb: lb, version: v, expires: time.Now().Add(ttl)})
}

// addToken keeps t under a new random token and returns the token.
func (e *Engine) addToken(t dlToken) string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	tok := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:]))
	now := time.Now()
	e.relMu.Lock()
	defer e.relMu.Unlock()
	if e.relTokens == nil {
		e.relTokens = map[string]dlToken{}
	}
	for k, t := range e.relTokens {
		if now.After(t.expires) {
			delete(e.relTokens, k)
		}
	}
	e.relTokens[tokenKey(tok)] = t
	return tok
}

// dropDownloadToken voids one token (an install over SSH ended: its own
// token only, not an install command's for the same server).
func (e *Engine) dropDownloadToken(tok string) {
	e.relMu.Lock()
	defer e.relMu.Unlock()
	delete(e.relTokens, tokenKey(tok))
}

// dropDownloadTokens voids every token of server lb (it enrolled).
func (e *Engine) dropDownloadTokens(lb uint32) {
	e.relMu.Lock()
	defer e.relMu.Unlock()
	for k, t := range e.relTokens {
		if t.lb == lb {
			delete(e.relTokens, k)
		}
	}
}

// bearer is the download token a request names (false: none; a bootstrap
// token is no download token).
func (e *Engine) bearer(r *http.Request) (dlToken, bool) {
	t, ok := e.token(r, false)
	return t, ok
}

// token is the token a request names; spend: a bootstrap token, spent now
// (any other token: false).
func (e *Engine) token(r *http.Request, spend bool) (dlToken, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" || len(tok) > 128 {
		return dlToken{}, false
	}
	k := tokenKey(strings.TrimSpace(tok))
	e.relMu.Lock()
	defer e.relMu.Unlock()
	t, ok := e.relTokens[k]
	if !ok || time.Now().After(t.expires) || t.boot != spend {
		return dlToken{}, false
	}
	if spend {
		delete(e.relTokens, k)
	}
	return t, true
}

// enrolledPeer: the request comes with the link certificate of an active
// load balancer.
func (e *Engine) enrolledPeer(r *http.Request) bool {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		return false
	}
	lb, ok := uplink.LBFromCert(r.TLS.PeerCertificates[0])
	return ok && (registry{e}).Allowed(lb, r.TLS.PeerCertificates[0])
}

// releaseVersion is the version Main gives its load balancers: the panel's
// own (a load balancer follows Main) – "" for a development build.
func (e *Engine) releaseVersion() string { return e.releaseTarget() }

// releaseFile is the path of a release file Main keeps ("" when it has none).
func (e *Engine) releaseFile(version, file string) string {
	if e.o.ReleaseDir == "" || !semverRe.MatchString(version) {
		return ""
	}
	switch {
	case file == "SHA256SUMS" || file == "SHA256SUMS.sig":
	case releasePkgRe.MatchString(file) && releasePkgRe.FindStringSubmatch(file)[1] == version:
	default:
		return ""
	}
	p := filepath.Join(e.o.ReleaseDir, version, file)
	if st, err := os.Lstat(p); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return p
}

// hasRelease tells whether Main keeps version's package for arch (with its
// signed list).
func (e *Engine) hasRelease(version, arch string) bool {
	return e.releaseFile(version, "SHA256SUMS") != "" && e.releaseFile(version, "SHA256SUMS.sig") != "" &&
		e.releaseFile(version, "iptvos-panel-"+version+"-linux-"+arch+".tar.gz") != ""
}

// serveRelease answers GET /lb/v1/release/{version}/{file}.
func (e *Engine) serveRelease(w http.ResponseWriter, r *http.Request) {
	version, file := r.PathValue("version"), r.PathValue("file")
	if !e.enrolledPeer(r) {
		t, ok := e.bearer(r)
		if !ok || t.version != version {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	p := e.releaseFile(version, file)
	if p == "" {
		http.Error(w, "Main has no release file "+file+" of "+version, http.StatusNotFound)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// serveLBScript answers GET /lb/v1/release/lbinstall.sh: the installer of
// the load balancers with the release key (no secret in it).
func (e *Engine) serveLBScript(w http.ResponseWriter, r *http.Request) {
	if _, ok := e.bearer(r); !ok && !e.enrolledPeer(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s, err := e.script()
	if err != nil {
		http.Error(w, "no installer", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/x-shellscript")
	_, _ = w.Write([]byte(s))
}

// caPEM is the link CA's certificate: what a load balancer checks Main's
// certificate against.
func (e *Engine) caPEM() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: e.keys.CA.Cert.Raw}))
}

// serverKeyPin is the control port's public key as curl pins it
// (--pinnedpubkey sha256//…): the install command reaches Main before the
// load balancer has the link CA.
func (e *Engine) serverKeyPin() string {
	if len(e.srvCert.Certificate) == 0 {
		return ""
	}
	c, err := x509.ParseCertificate(e.srvCert.Certificate[0])
	if err != nil {
		return ""
	}
	h := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(h[:])
}

// InstallCommand is the install command of server id (Servers › Install
// command): one line for the server's root shell that installs the agent
// from Main and enrolls it with code. It names a bootstrap token only, which
// the shell's printf (a builtin: no process, no command line) hands to curl
// as a header on its standard input; the first GET of install.sh spends it.
// The script brings the download token and the code. Without release files
// of the panel's version (a development build) it is the enrollment alone,
// for a server whose agent is installed.
func (e *Engine) InstallCommand(id uint32, code string) string {
	v := e.releaseVersion()
	pin := e.serverKeyPin()
	if v == "" || pin == "" || e.releaseFile(v, "SHA256SUMS") == "" {
		return fmt.Sprintf("iptv-agent enroll -url %s/lb/v1/enroll -code %s -state /var/lib/iptvos/agent", e.mainURL, code)
	}
	boot := e.addToken(dlToken{lb: id, version: v, expires: time.Now().Add(uplink.CodeTTL), boot: true, code: code})
	return fmt.Sprintf("printf 'Authorization: Bearer %%s\\n' '%s' | curl -fsS -k --pinnedpubkey '%s' -H @- %s/lb/v1/install.sh | sudo bash",
		boot, pin, e.mainURL)
}

// codeRe is what an enrollment code may hold (uplink's codes: base32 and
// hex with a dot); anything else is never written into a script.
var codeRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,200}$`)

// serveInstall answers GET /lb/v1/install.sh (the install command) with
// the command's bootstrap token, which it spends: a short script that keeps
// the link CA and a new download token in /root/iptvos-lb (root only),
// fetches lbinstall.sh from Main with them and runs its bootstrap phase
// (check, download, install, enroll, start) with the enrollment code on its
// standard input.
func (e *Engine) serveInstall(w http.ResponseWriter, r *http.Request) {
	t, ok := e.token(r, true)
	if !ok || !codeRe.MatchString(t.code) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	tok := e.addToken(dlToken{lb: t.lb, version: t.version, expires: t.expires})
	w.Header().Set("Content-Type", "text/x-shellscript")
	fmt.Fprintf(w, `#!/usr/bin/env bash
# IPTV OS: installs the stream agent on this server from the panel at %[1]s
# (Servers › Install command). The release comes from the panel only and is
# checked with the IPTV OS release key; the download token below works for
# this server's install only and ends when it is enrolled. The token goes
# into a file, the enrollment code to the installer's standard input: neither
# is ever on a command line.
set -euo pipefail
[ "$(id -u)" -eq 0 ] || { echo "run as root" >&2; exit 1; }
W=/root/iptvos-lb
umask 077
install -d -m 700 "$W"
cat >"$W/main-ca.pem" <<'IPTVOS_CA'
%[2]sIPTVOS_CA
printf 'Authorization: Bearer %%s\n' '%[3]s' >"$W/main.header"
curl -fsS --proto =https --cacert "$W/main-ca.pem" -H @"$W/main.header" -o "$W/lbinstall.sh.new" '%[1]s/lb/v1/release/lbinstall.sh'
mv -f "$W/lbinstall.sh.new" "$W/lbinstall.sh"
exec bash "$W/lbinstall.sh" bootstrap '%[1]s' '%[4]s' <<'IPTVOS_CODE'
%[5]s
IPTVOS_CODE
`, e.mainURL, e.caPEM(), tok, t.version, t.code)
}
