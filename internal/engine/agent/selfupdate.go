package agent

// The agent's own update (protocol 20, #181). The agent runs as a service
// user and cannot replace its program; the panel's installer (lbinstall.sh)
// sets up an updater beside it: a root service that a systemd path unit
// starts when a request appears in the agent's update directory
// (<state_dir>/update, owned by the agent's user). The agent only writes the
// version Main asked for; the updater downloads that release, checks its
// signature, refuses an older one and an update that would make viewers
// reconnect, hands over to the new program (viewers stay) and writes its
// result back, which the agent reports (Report.Update).
//
//	<update dir>/request   one line: the version (written by the agent)
//	<update dir>/result    "<state> <version> [code] [message]" (written by the updater)

import (
	"crypto/x509"
	"errors"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

// maxResult bounds what is read of the updater's result.
const maxResult = 1024

// requestUpdate asks the updater for version: the last result goes (a new
// one follows), then the request is written under a temporary name and
// renamed, so the path unit sees it complete.
func requestUpdate(dir, version string) error {
	if dir == "" {
		return errors.New("agent: no updater on this server")
	}
	if !releaseVersion.MatchString(version) {
		return errors.New("agent: not a release version: " + version)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return errors.New("agent: no updater on this server")
	}
	if _, err := os.Lstat(filepath.Join(dir, "request")); err == nil {
		return errors.New("agent: an update is asked for already")
	}
	_ = os.Remove(filepath.Join(dir, "result"))
	tmp := filepath.Join(dir, ".request.new")
	if err := os.WriteFile(tmp, []byte(version+"\n"), 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "request"))
}

// updateStatus reads the updater's state (nil: no update directory, so no
// updater on this server).
func updateStatus(dir string) *uplink.UpdateStatus {
	if dir == "" {
		return nil
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return nil
	}
	if b, err := os.ReadFile(filepath.Join(dir, "request")); err == nil {
		return &uplink.UpdateStatus{State: uplink.UpdateRequested, Version: firstField(string(b))}
	}
	f, err := os.Open(filepath.Join(dir, "result"))
	if err != nil {
		return &uplink.UpdateStatus{State: uplink.UpdateIdle}
	}
	defer f.Close()
	buf := make([]byte, maxResult)
	n, _ := f.Read(buf)
	st := parseResult(string(buf[:n]))
	if fi, err := f.Stat(); err == nil {
		st.At = fi.ModTime().UTC()
	}
	return st
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// parseResult reads "<state> <version> [code] [message]".
func parseResult(s string) *uplink.UpdateStatus {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	f := strings.Fields(line)
	st := &uplink.UpdateStatus{State: uplink.UpdateIdle}
	if len(f) == 0 {
		return st
	}
	switch f[0] {
	case uplink.UpdateRunning, uplink.UpdateDone, uplink.UpdateFailed:
		st.State = f[0]
	default:
		return st
	}
	if len(f) > 1 && releaseVersion.MatchString(f[1]) {
		st.Version = f[1]
	}
	if st.State == uplink.UpdateFailed && len(f) > 2 {
		if c, err := strconv.Atoi(f[2]); err == nil {
			st.Code = c
			f = f[3:]
		} else {
			f = f[2:]
		}
		msg := strings.Join(f, " ")
		if len(msg) > 300 {
			msg = msg[:300]
		}
		st.Error = msg
	}
	return st
}

// update asks the updater for Main's version (MsgAgentUpdate).
func (l *LB) update(version string) {
	if version == l.version {
		return
	}
	if err := requestUpdate(l.updateDir, version); err != nil {
		l.log.Warn("update from Main not asked for", "version", version, "err", err)
		return
	}
	l.log.Info("Main asked for an update of the agent", "version", version)
}

// maxCertNames bounds CertInfo.Names.
const maxCertNames = 20

// certInfo describes a served certificate (nil: none).
func certInfo(leaf *x509.Certificate) *uplink.CertInfo {
	if leaf == nil {
		return nil
	}
	ci := &uplink.CertInfo{NotBefore: leaf.NotBefore.UTC(), NotAfter: leaf.NotAfter.UTC(), Issuer: leaf.Issuer.CommonName}
	if ci.Issuer == "" && len(leaf.Issuer.Organization) > 0 {
		ci.Issuer = leaf.Issuer.Organization[0]
	}
	for _, n := range leaf.DNSNames {
		ci.Names = append(ci.Names, n)
	}
	for _, ip := range leaf.IPAddresses {
		ci.Names = append(ci.Names, net.IP(ip).String())
	}
	if len(ci.Names) > maxCertNames {
		ci.Names = ci.Names[:maxCertNames]
	}
	return ci
}

// updateReport fills the report's protocol 20 parts.
func (l *LB) updateReport(rep *uplink.Report) {
	rep.Update = updateStatus(l.updateDir)
	rep.Cert = certInfo(l.certs.Leaf())
}
