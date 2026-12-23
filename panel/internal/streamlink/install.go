package streamlink

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Adding a load balancer by IP and root password (#65, K-223): the panel logs
// in over SSH, checks the system, has it download the agent's signed release
// from Main (releaseserve.go: the link CA and a download token go over the
// SSH login; lbinstall.sh checks the release as the installer does), writes
// the systemd unit, enrolls the agent with a one-time code and waits until
// it connects.
// The password is used for that SSH login only: it is never written to disk,
// the database, a log, the audit log (its field is "password", which the
// audit log masks) or an error text.
//
// Whose server it is (install_ssh.go): for a server without a record the
// operator may give the SHA256 fingerprint of its SSH host key, read in the
// provider's console (not over the network the panel uses). The panel then
// compares it in the SSH key exchange, before the password or any other
// credential is sent. Without a fingerprint (optional since the owner's
// decision of 19 Dec 2026: "IP and password must be enough") the key the
// server shows is taken on first use. Either way the key is then saved in
// the server's record (ssh_key_first_use says which way it came) and from
// then on the record decides: "Update agent" refuses another key, and no
// request replaces a saved key (a fingerprint sent for such a server must
// name the saved key, or the request is refused). Only the operator's
// "Forget SSH key" (DELETE …/ssh-key) clears it, for a reinstalled server;
// the next update then takes a key as a new server does. A key that did not
// match is not saved, not logged and not shown. One job per host at a time;
// a job can be cancelled; what a stopped panel left half added is removed at
// the next start (dropUnfinishedInstalls).
//
//	POST   /api/admin/engine/install              {name, host, port, password, host_fingerprint?} → {job, server}
//	POST   /api/admin/engine/servers/{id}/install {password, host_fingerprint?}: update (or finish) the agent → {job};
//	                                              host_fingerprint counts only while the server has no saved key
//	DELETE /api/admin/engine/servers/{id}/ssh-key forget the saved SSH host key (a reinstalled server)
//	GET    /api/admin/engine/install/{job}        the job's steps
//	DELETE /api/admin/engine/install/{job}        cancel it
//	PUT    /api/admin/engine/servers/{id}/name    {name}: rename (also Main)

//go:embed lbinstall.sh
var lbInstallScript string

// ReleaseSigningKey is the release signing key (Ed25519); it must equal
// deploy/release-signing.pub (TestReleaseKeyMatchesDeploy).
const ReleaseSigningKey = `-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEA+IeKGXhGwG6yYBZf4kBLrF10csqHoZ0iw4mc7n95O+Y=
-----END PUBLIC KEY-----`

// Install steps, in order.
var installSteps = []string{"connect", "system", "download", "install", "enroll", "start", "online"}

// Job states and error codes (the page words each code).
const (
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// InstallStep is one step of a job.
type InstallStep struct {
	Key    string `json:"key"`
	Status string `json:"status"` // pending | running | done | skipped | failed
	Detail string `json:"detail,omitempty"`
}

// InstallJob is an install or an agent update over SSH.
type InstallJob struct {
	ID       string        `json:"id"`
	ServerID uint32        `json:"server_id"`
	Kind     string        `json:"kind"` // add | update
	Host     string        `json:"host"`
	Port     int           `json:"port"`
	Status   string        `json:"status"`
	Steps    []InstallStep `json:"steps"`
	Error    string        `json:"error,omitempty"`  // a code: wrong_password, unreachable, …
	Detail   string        `json:"detail,omitempty"` // what the server or the network said
	// HostKey is the fingerprint of the host key that matched the record or
	// the operator's fingerprint, or was taken on first use (HostKeyFirstUse);
	// a key that was refused is never here.
	HostKey         string     `json:"host_key,omitempty"`
	HostKeyFirstUse bool       `json:"host_key_first_use,omitempty"`
	Started         time.Time  `json:"started"`
	Finished        *time.Time `json:"finished,omitempty"`

	cancel context.CancelFunc
}

// InstallLockFile is the lock in the panel's data dir that load balancer
// installs share with the host command (deploy/panel/iptvos, `iptvos check
// --wait`). The panel holds it shared (flock) while at least one install runs;
// the host command takes it exclusively, without waiting, before it restarts
// the panel to enroll Main anew – a restart forgets the jobs and leaves a
// half-added server. Taking the lock is the check, so no install can start
// between the check and the restart; while the host command holds it a new
// install is refused (errPanelRestarting). The kernel drops the lock with the
// process, so a stopped panel leaves nothing behind. The file stays empty.
const InstallLockFile = "engine-installs.lock"

// installer keeps the jobs (in memory: a restart forgets them).
type installer struct {
	mu     sync.Mutex
	jobs   map[string]*InstallJob
	byHost map[string]string // host → running job
	// lockFile is InstallLockFile in the panel's data dir ("" without
	// one); lock is open (and holds it shared) while a job runs
	lockFile string
	lock     *os.File
	reserved int // AddLB calls between their check and their job (reserve)
	log      *slog.Logger
	// timing (tests shorten it)
	dialTimeout time.Duration
	onlineWait  time.Duration
}

func (e *Engine) inst() *installer {
	e.instOnce.Do(func() {
		e.installs = &installer{jobs: map[string]*InstallJob{}, byHost: map[string]string{},
			dialTimeout: 15 * time.Second, onlineWait: 2 * time.Minute, log: e.log}
		if e.o.DataDir != "" {
			e.installs.lockFile = filepath.Join(e.o.DataDir, InstallLockFile)
		}
	})
	return e.installs
}

var (
	errInstallBusy = errors.New("streamlink: an install runs on this server")
	// the host command holds InstallLockFile: it restarts the panel now
	errPanelRestarting = errors.New("streamlink: the panel is about to restart")
	errHostTaken       = errors.New("streamlink: the server is already in the list")
	errNoSSH           = errors.New("streamlink: the server was not installed over SSH")
	errBadInstall      = errors.New("streamlink: bad install request")
	// the host identity of a request (the API words each one)
	errBadFingerprint = errors.New("streamlink: not a complete SHA256 host key fingerprint")
	errHostPinned     = errors.New("streamlink: the request's fingerprint is not the server's saved SSH host key")
	// errRecordChanged: the server's row went away or got another key while a
	// job ran. Not a refused host key: the job says what happened, not that
	// the server showed another key.
	errRecordChanged = errors.New("streamlink: the server's record changed during the install")
	hostnameRe       = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}))*\.?$`)
	semverRe         = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)
)

// cleanHost is an IP address or a host name, nothing else (it goes to the
// dialer and into the play address).
func cleanHost(h string) (string, bool) {
	h = strings.TrimSpace(strings.Trim(strings.TrimSpace(h), "[]"))
	if a, err := netip.ParseAddr(h); err == nil && a.Zone() == "" {
		return a.Unmap().String(), true // ::ffff:203.0.113.5 is 203.0.113.5: one server, one row, one job
	}
	if len(h) > 253 || !hostnameRe.MatchString(h) {
		return "", false
	}
	return strings.ToLower(strings.TrimSuffix(h, ".")), true
}

// cleanName keeps a server name printable and short.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 100 {
		s = string(r[:100])
	}
	return s
}

func (in *installer) job(id string) (InstallJob, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	j, ok := in.jobs[id]
	if !ok {
		return InstallJob{}, false
	}
	cp := *j
	cp.Steps = append([]InstallStep(nil), j.Steps...)
	return cp, true
}

// begin registers a job for host; one at a time per host.
func (in *installer) begin(serverID uint32, kind, host string, port int) (*InstallJob, context.Context, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if id, ok := in.byHost[host]; ok && in.jobs[id] != nil && in.jobs[id].Status == JobRunning {
		return nil, nil, errInstallBusy
	}
	if err := in.holdLock(); err != nil {
		return nil, nil, err
	}
	var b [12]byte
	_, _ = rand.Read(b[:])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	j := &InstallJob{ID: hex.EncodeToString(b[:]), ServerID: serverID, Kind: kind, Host: host, Port: port, Status: JobRunning,
		Started: time.Now(), cancel: cancel}
	for _, k := range installSteps {
		j.Steps = append(j.Steps, InstallStep{Key: k, Status: "pending"})
	}
	// forget finished jobs older than a day
	for id, old := range in.jobs {
		if old.Finished != nil && time.Since(*old.Finished) > 24*time.Hour {
			delete(in.jobs, id)
		}
	}
	in.jobs[j.ID] = j
	in.byHost[host] = j.ID
	return j, ctx, nil
}

// holdLock takes InstallLockFile shared for the first running job (the
// later ones share it). Called with in.mu held. errPanelRestarting while the
// host command holds it; any other failure is logged and the install goes on
// without it (as before the lock: only a restart by the host command could drop
// it).
func (in *installer) holdLock() error {
	if in.lockFile == "" || in.lock != nil {
		return nil
	}
	// O_NONBLOCK: a FIFO in its place does not hold in.mu forever; only a
	// regular file is taken
	f, err := os.OpenFile(in.lockFile, os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0o600)
	if err == nil {
		if st, serr := f.Stat(); serr != nil || !st.Mode().IsRegular() {
			_ = f.Close()
			err = errors.New("not a regular file")
		}
	}
	if err != nil {
		if in.log != nil {
			in.log.Warn("the install lock was not opened: a restart by the host command could drop this install", "err", err.Error())
		}
		return nil
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errPanelRestarting
		}
		if in.log != nil {
			in.log.Warn("the install lock was not taken: a restart by the host command could drop this install", "err", err.Error())
		}
		return nil
	}
	in.lock = f
	return nil
}

// releaseLock lets InstallLockFile go with the last running job. Called with
// in.mu held.
func (in *installer) releaseLock() {
	if in.lock == nil {
		return
	}
	if in.reserved > 0 {
		return
	}
	for _, j := range in.jobs {
		if j.Status == JobRunning {
			return
		}
	}
	_ = in.lock.Close() // closing the only descriptor drops the lock
	in.lock = nil
}

// reserve holds InstallLockFile for an install about to begin, before AddLB
// writes its server row: a restart between the row and the job would leave a
// half-added server. unreserve ends it (the job holds the lock by then).
func (in *installer) reserve() error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if err := in.holdLock(); err != nil {
		return err
	}
	in.reserved++
	return nil
}

func (in *installer) unreserve() {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.reserved--
	in.releaseLock()
}

func (in *installer) set(j *InstallJob, f func(j *InstallJob)) {
	in.mu.Lock()
	f(j)
	in.mu.Unlock()
}

func (in *installer) step(j *InstallJob, key, status, detail string) {
	in.set(j, func(j *InstallJob) {
		for i := range j.Steps {
			if j.Steps[i].Key == key {
				j.Steps[i].Status, j.Steps[i].Detail = status, detail
			}
		}
	})
}

// installFailure is a job's end in plain words: a code and what was said.
type installFailure struct {
	code, detail string
}

func (f *installFailure) Error() string { return f.code + ": " + f.detail }

func failure(code, detail string) error { return &installFailure{code: code, detail: detail} }

// classify turns an error into a code the page words.
func classify(ctx context.Context, err error) (code, detail string) {
	var f *installFailure
	var re *remoteError
	switch {
	case errors.As(err, &f):
		return f.code, f.detail
	case ctx.Err() == context.Canceled:
		return "cancelled", ""
	case ctx.Err() == context.DeadlineExceeded:
		return "timeout", ""
	case errors.Is(err, errHostKeyChanged):
		return "host_key_changed", ""
	case errors.Is(err, errRecordChanged), errors.Is(err, errHostPinned):
		return "record_changed", ""
	case errors.Is(err, errHostKeyMismatch):
		// the kind of key the server offered, so the operator reads the
		// fingerprint of that kind; never the key or its fingerprint
		var hr *hostKeyRefused
		if errors.As(err, &hr) {
			return "host_key_mismatch", hr.keyType
		}
		return "host_key_mismatch", ""
	case errors.Is(err, errWrongPassword):
		return "wrong_password", ""
	case errors.Is(err, errUnreachable):
		return "unreachable", strings.TrimPrefix(err.Error(), errUnreachable.Error()+": ")
	case errors.As(err, &re):
		switch re.code {
		case 10:
			return "unsupported_os", re.out
		case 11:
			return "panel_here", re.out
		case 20:
			return "no_internet", re.out
		case 21:
			return "bad_signature", re.out
		case 22:
			return "bad_package", re.out
		case 23:
			return "not_published", re.out
		case 30:
			return "enroll_failed", re.out
		case 40:
			return "not_started", re.out
		}
		return "failed", re.out
	}
	return "failed", "" // database or SSH internals: in the panel's log, not on the page
}

// lbRelease is the release a load balancer of arch gets: the panel's
// version, when Main keeps its files (iptvos release-keep).
func (e *Engine) lbRelease(arch string) (string, error) {
	v := e.releaseVersion()
	if v == "" {
		return "", failure("not_published", "this panel is a development build ("+e.o.Version+"): it has no release to give")
	}
	if !e.hasRelease(v, arch) {
		return "", failure("not_published", "Main keeps no "+arch+" package of "+v+" (on Main: sudo iptvos release-keep)")
	}
	return v, nil
}

func (e *Engine) script() (string, error) {
	key := e.o.ReleaseKey
	if key == "" {
		key = ReleaseSigningKey
	}
	if b, _ := pem.Decode([]byte(key)); b == nil || b.Type != "PUBLIC KEY" || strings.Contains(key, "'") {
		return "", errors.New("streamlink: bad release signing key")
	}
	return strings.Replace(lbInstallScript, "@@RELEASE_KEY@@", strings.TrimSpace(key), 1), nil
}

// hostIdentityFor is what a login to a server must be checked against: its
// saved key when it has one, else the request's fingerprint, else the key
// the server shows on first use. A saved key is never replaced: a
// fingerprint sent along must name it (errHostPinned). A fingerprint that is
// sent must be complete (errBadFingerprint); an empty one is none.
func hostIdentityFor(saved, fingerprint string) (hostIdentity, error) {
	if saved != "" {
		if fingerprint != "" {
			if _, ok := parseHostFingerprint(fingerprint); !ok {
				return hostIdentity{}, errBadFingerprint
			}
			if fingerprint != hostKeyFP(saved) {
				return hostIdentity{}, errHostPinned
			}
		}
		return hostIdentity{pinned: saved}, nil
	}
	if fingerprint == "" {
		return hostIdentity{firstUse: true}, nil
	}
	fp, ok := parseHostFingerprint(fingerprint)
	if !ok {
		return hostIdentity{}, errBadFingerprint
	}
	return hostIdentity{fingerprint: fp}, nil
}

// lbPlayURL is a new load balancer's play address: https only with a play
// domain; added by its IP no certificate names the server, and its agent
// serves the viewers in plain HTTP on port 80.
func (e *Engine) lbPlayURL(ctx context.Context, host string) (string, error) {
	raw, err := e.d.setting(ctx, settingPlayDomains, "")
	if err != nil {
		return "", err
	}
	scheme := "http"
	if strings.TrimSpace(raw) != "" {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: bracket(host)}).String(), nil
}

// pinHostKey saves a server's verified host key (an authorized_keys line)
// where none is saved; firstUse: it was taken on first use, not checked
// against a fingerprint. The same key again is fine (and keeps how it came).
// It never replaces a saved key: errRecordChanged when the row is gone or
// holds another key by now.
func (d db) pinHostKey(ctx context.Context, id uint32, key string, firstUse bool) error {
	if key == "" {
		return errNoHostIdentity
	}
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET ssh_key_first_use = CASE WHEN ssh_host_key = '' THEN $3 ELSE ssh_key_first_use END,
		ssh_host_key = $2 WHERE id = $1 AND (ssh_host_key = '' OR ssh_host_key = $2)`,
		int32(id), key, firstUse)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errRecordChanged
	}
	return nil
}

// dropUnfinishedInstalls removes load balancers whose SSH install never got
// to the enrollment and whose job is gone: a panel that stopped in the middle
// of "Add load balancer" would leave such a row, which nothing finishes (the
// jobs live in memory). Rows younger than an hour are left: an install may
// take 30 minutes. Run when the engine starts.
func (d db) dropUnfinishedInstalls(ctx context.Context) (int64, error) {
	tag, err := d.pool.Exec(ctx, `DELETE FROM engine_servers WHERE role IN ('lb', 'proxy') AND ssh_host <> '' AND cert_fp = ''
		AND status = 'pending' AND created_at < now() - interval '1 hour'`)
	return tag.RowsAffected(), err
}

// goneIsChanged: a server removed while its job ran is a changed record,
// said in those words, not a failure without a reason.
func goneIsChanged(err error) error {
	if errors.Is(err, errNotFound) {
		return errRecordChanged
	}
	return err
}

// forgetHostKey clears a load balancer's saved SSH host key (the operator's
// "Forget SSH key", for a server that was reinstalled): its next update takes
// a key as a new server does. errNoSSH for a server not installed over SSH.
func (d db) forgetHostKey(ctx context.Context, id uint32) error {
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET ssh_host_key = '', ssh_key_first_use = false
		WHERE id = $1 AND role IN ('lb', 'proxy') AND ssh_host <> ''`, int32(id))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if _, err := d.server(ctx, id); err != nil {
			return err
		}
		return errNoSSH
	}
	return nil
}

// AddLB creates a load balancer and installs it over SSH in the background.
// fingerprint is
// the SHA256 fingerprint of the server's SSH host key from the provider's
// console, optional: empty takes the key on first use; one that is sent must
// be complete, or nothing is created and nothing is dialed.
//
// role is RoleLB or RoleProxy (#191: a proxy server is installed the same
// way and carries no channels).
func (e *Engine) AddLB(ctx context.Context, role, name, host string, port int, password, fingerprint string) (InstallJob, Server, error) {
	host, ok := cleanHost(host)
	name = cleanName(name)
	if role == "" {
		role = RoleLB
	}
	if !ok || port < 1 || port > 65535 || password == "" || len(password) > 1024 || (role != RoleLB && role != RoleProxy) {
		return InstallJob{}, Server{}, errBadInstall
	}
	if _, err := hostIdentityFor("", fingerprint); err != nil {
		return InstallJob{}, Server{}, err
	}
	if e.mainURL == "" {
		return InstallJob{}, Server{}, errors.New("streamlink: the control port is not open")
	}
	in := e.inst()
	if err := in.reserve(); err != nil {
		return InstallJob{}, Server{}, err
	}
	defer in.unreserve()
	label := name
	if label == "" {
		label = host
	}
	play, err := e.lbPlayURL(ctx, host)
	if err != nil {
		return InstallJob{}, Server{}, err
	}
	s, err := scanServer(e.o.Pool.QueryRow(ctx, `INSERT INTO engine_servers (name, play_url, role, ssh_host, ssh_port, position)
		VALUES ($1, $2, $5, $3, $4, (SELECT COALESCE(MAX(position), 0) + 1 FROM engine_servers)) RETURNING `+serverCols, label, play, host, port, role))
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return InstallJob{}, Server{}, errHostTaken
		}
		return InstallJob{}, Server{}, err
	}
	j, jctx, err := in.begin(s.ID, "add", host, port)
	if err != nil {
		_, _ = e.o.Pool.Exec(ctx, `DELETE FROM engine_servers WHERE id = $1`, int32(s.ID))
		return InstallJob{}, Server{}, err
	}
	_ = e.refresh(ctx)
	go e.runInstall(jctx, j, s, name == "", password, fingerprint)
	cp, _ := in.job(j.ID)
	return cp, s, nil
}

// UpdateLB logs in to a load balancer installed over SSH again and brings
// its agent to this panel's release (enrolling it when it is not). The login
// is checked against the server's saved host key; fingerprint counts only
// while the server has none (empty: first use), and never replaces one.
func (e *Engine) UpdateLB(ctx context.Context, id uint32, password, fingerprint string) (InstallJob, error) {
	if password == "" || len(password) > 1024 {
		return InstallJob{}, errBadInstall
	}
	s, err := e.d.server(ctx, id)
	if err != nil {
		return InstallJob{}, err
	}
	if (s.Role != RoleLB && s.Role != RoleProxy) || s.SSHHost == "" {
		return InstallJob{}, errNoSSH
	}
	if s.Status == StatusCancelled {
		return InstallJob{}, errCancelled
	}
	// refused here in plain words; the job reads the record again before it dials
	if _, err := hostIdentityFor(s.SSHHostKey, fingerprint); err != nil {
		return InstallJob{}, err
	}
	j, jctx, err := e.inst().begin(s.ID, "update", s.SSHHost, s.SSHPort)
	if err != nil {
		return InstallJob{}, err
	}
	go e.runInstall(jctx, j, s, false, password, fingerprint)
	cp, _ := e.inst().job(j.ID)
	return cp, nil
}

// CancelInstall stops a running job.
func (e *Engine) CancelInstall(id string) bool {
	in := e.inst()
	in.mu.Lock()
	defer in.mu.Unlock()
	j, ok := in.jobs[id]
	if !ok {
		return false
	}
	if j.Status == JobRunning {
		j.cancel()
	}
	return true
}

func bracket(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

// runInstall runs a job to its end. password is dropped after the login.
func (e *Engine) runInstall(ctx context.Context, j *InstallJob, s Server, nameFromHost bool, password, fingerprint string) {
	in := e.inst()
	defer j.cancel()
	err := e.install(ctx, j, s, nameFromHost, &password, fingerprint)
	password = ""
	now := time.Now()
	code, detail := "", ""
	if err != nil {
		code, detail = classify(ctx, err)
	}
	// the row and the servers first: a finished job shows the list as it is
	bg, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err != nil {
		e.log.Warn("load balancer install failed", "lb", s.ID, "host", j.Host, "kind", j.Kind, "error", code, "detail", detail, "err", err.Error())
		// a new server that never enrolled leaves no row behind
		if j.Kind == "add" {
			_, _ = e.o.Pool.Exec(bg, `DELETE FROM engine_servers WHERE id = $1 AND cert_fp = ''`, int32(s.ID))
		}
	} else {
		e.log.Info("load balancer installed", "lb", s.ID, "host", j.Host, "kind", j.Kind)
	}
	_ = e.refresh(bg)
	in.set(j, func(j *InstallJob) {
		j.Finished = &now
		switch {
		case err == nil:
			j.Status = JobDone
		case code == "cancelled":
			j.Status = JobCancelled
		default:
			j.Status = JobFailed
		}
		j.Error, j.Detail = code, detail
		for i := range j.Steps {
			if j.Steps[i].Status == "running" {
				j.Steps[i].Status = "failed"
			}
		}
		in.releaseLock() // the last job: the host command may restart the panel again
	})
}

func (e *Engine) install(ctx context.Context, j *InstallJob, s Server, nameFromHost bool, password *string, fingerprint string) error {
	in := e.inst()
	do := func(key string, f func() (string, error)) error {
		in.step(j, key, "running", "")
		d, err := f()
		if err != nil {
			in.step(j, key, "failed", "")
			return err
		}
		in.step(j, key, "done", d)
		return nil
	}
	script, err := e.script()
	if err != nil {
		return err
	}

	var c *sshClient
	if err := do("connect", func() (string, error) {
		// the record as it is now, not as the request saw it: a key saved
		// meanwhile decides; without one the fingerprint, or first use
		cur, err := e.d.server(ctx, s.ID)
		if err != nil {
			*password = ""
			return "", goneIsChanged(err)
		}
		want, err := hostIdentityFor(cur.SSHHostKey, fingerprint)
		if err != nil {
			*password = ""
			return "", err
		}
		var verified string
		c, verified, err = sshDial(ctx, j.Host, j.Port, *password, want, in.dialTimeout)
		*password = ""                           // the login is done (or failed): the password is not kept
		if fp := hostKeyFP(verified); fp != "" { // only a key that matched
			in.set(j, func(j *InstallJob) { j.HostKey, j.HostKeyFirstUse = fp, want.firstUse })
		}
		if err != nil {
			return "", err
		}
		if cur.SSHHostKey == "" { // checked against the fingerprint, or taken on first use: the record from now on
			if err := e.d.pinHostKey(ctx, s.ID, verified, want.firstUse); err != nil {
				c.Close()
				c = nil
				return "", err
			}
		}
		return "root@" + j.Host, nil
	}); err != nil {
		return err
	}
	defer c.Close()
	const path = "/root/iptvos-lb/lbinstall.sh"
	run := func(args ...string) (string, error) {
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = shellQuote(a)
		}
		return c.run(ctx, "bash "+path+" "+strings.Join(q, " ")+" </dev/null", nil)
	}

	arch := ""
	if err := do("system", func() (string, error) {
		if _, err := c.run(ctx, "install -d -m 700 /root/iptvos-lb && cat > "+path+".new && mv -f "+path+".new "+path,
			strings.NewReader(script)); err != nil {
			return "", err
		}
		out, err := run("check")
		if err != nil {
			return "", err
		}
		f := strings.Fields(out)
		if len(f) < 4 {
			return "", failure("failed", "unexpected answer: "+lastLines(out, 1))
		}
		arch = f[0]
		if nameFromHost {
			if n := cleanName(f[3]); n != "" {
				_ = e.d.rename(ctx, s.ID, n)
			}
		}
		return fmt.Sprintf("Ubuntu %s · %s", f[2], f[0]), nil
	}); err != nil {
		return err
	}

	// the release from Main: the link CA to check Main's certificate with and
	// a download token for this install, both over this SSH login (root
	// only on the server; this job's token is dropped when it ends – only
	// its own: an install command's token for the same server stays)
	var sshTok string
	defer func() {
		if sshTok != "" {
			e.dropDownloadToken(sshTok)
		}
	}()
	if err := do("download", func() (string, error) {
		version, err := e.lbRelease(arch)
		if err != nil {
			return "", err
		}
		if sshTok != "" {
			e.dropDownloadToken(sshTok)
		}
		sshTok = e.newDownloadToken(s.ID, version, sshTokenTTL)
		tok := sshTok
		if _, err := c.run(ctx, "umask 077 && cat > /root/iptvos-lb/main-ca.pem.new && mv -f /root/iptvos-lb/main-ca.pem.new /root/iptvos-lb/main-ca.pem",
			strings.NewReader(e.caPEM())); err != nil {
			return "", err
		}
		if _, err := c.run(ctx, "umask 077 && cat > /root/iptvos-lb/main.header.new && mv -f /root/iptvos-lb/main.header.new /root/iptvos-lb/main.header",
			strings.NewReader("Authorization: Bearer "+tok+"\n")); err != nil {
			return "", err
		}
		out, err := run("download", e.mainURL, version)
		if err != nil {
			return "", err
		}
		return "IPTV OS " + lastLines(out, 1), nil
	}); err != nil {
		return err
	}

	remoteEnrolled, remoteMain, how := false, "", ""
	if err := do("install", func() (string, error) {
		out, err := run("install")
		if err != nil {
			return "", err
		}
		f := strings.Fields(out)
		if len(f) >= 2 {
			how, remoteEnrolled = f[0], f[1] == "enrolled=1"
		}
		// the panel address the server's identity names (lbinstall.sh; only
		// compared, never dialed or stored)
		for _, w := range f[min(2, len(f)):] {
			if v, ok := strings.CutPrefix(w, "main="); ok {
				remoteMain = v
			}
		}
		return how, nil
	}); err != nil {
		return err
	}

	cur, err := e.d.server(ctx, s.ID)
	if err != nil {
		return goneIsChanged(err)
	}
	// moved: the server is enrolled to another address than this panel's of
	// now (`iptvos engine on <address>`, a domain): its agent dials the old
	// one and the link certificate no longer names it, so it never connects
	// again. It is enrolled anew like a new server – over the same login,
	// whose host key was checked above – and its old certificate is replaced.
	moved := remoteEnrolled && remoteMain != "" && remoteMain != e.mainURL
	enrollNow := j.Kind == "add" || cur.CertFP == "" || !remoteEnrolled || moved
	if enrollNow {
		if err := do("enroll", func() (string, error) {
			code, err := e.NewCode(ctx, s.ID)
			if err != nil {
				return "", goneIsChanged(err)
			}
			if _, err := run("enroll", e.mainURL+"/lb/v1/enroll", code); err != nil {
				return "", err
			}
			return "", nil
		}); err != nil {
			return err
		}
	} else {
		in.step(j, "enroll", "skipped", "")
	}

	if err := do("start", func() (string, error) {
		restart := "0"
		if enrollNow {
			restart = "1" // a running agent takes its new identity
		}
		_, err := run("start", restart)
		return "", err
	}); err != nil {
		return err
	}

	return do("online", func() (string, error) {
		deadline := time.NewTimer(in.onlineWait)
		defer deadline.Stop()
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			for _, id := range e.hub.Connected() {
				if id == s.ID {
					return "", nil
				}
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-deadline.C:
				return "", failure("not_connected", e.mainURL)
			case <-tick.C:
			}
		}
	})
}

// ---- API --------------------------------------------------------------------------

func (a api) registerInstall(mux *http.ServeMux, protect func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("POST /api/admin/engine/install", protect(a.unlessMoving(a.addLB)))
	mux.HandleFunc("POST /api/admin/engine/servers/{id}/install", protect(a.unlessMoving(a.updateLB)))
	mux.HandleFunc("GET /api/admin/engine/install/{job}", protect(a.installJob))
	mux.HandleFunc("DELETE /api/admin/engine/install/{job}", protect(a.cancelInstall))
	mux.HandleFunc("PUT /api/admin/engine/servers/{id}/name", protect(a.rename))
	mux.HandleFunc("DELETE /api/admin/engine/servers/{id}/ssh-key", protect(a.forgetHostKey))
}

func (a api) installFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errBadInstall):
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.bad_request")
	case errors.Is(err, errInstallBusy):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_install_busy")
	case errors.Is(err, errPanelRestarting):
		httpx.Error(w, r, a.b, http.StatusServiceUnavailable, "error.engine_panel_restarting")
	case errors.Is(err, errHostTaken):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_host_taken")
	case errors.Is(err, errNoSSH):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_no_ssh")
	case errors.Is(err, errBadFingerprint):
		httpx.Error(w, r, a.b, http.StatusBadRequest, "error.engine_host_fingerprint_invalid")
	case errors.Is(err, errHostPinned):
		httpx.Error(w, r, a.b, http.StatusConflict, "error.engine_host_key_saved")
	default:
		a.fail(w, r, err)
	}
}

func (a api) addLB(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Host     string `json:"host"`
		Port     int    `json:"port"`
		Password string `json:"password"` // masked by the audit log; used for the SSH login only
		// HostFingerprint: the SHA256 fingerprint of the server's SSH host
		// key, read in the provider's console (optional: empty takes the
		// key on first use)
		HostFingerprint string `json:"host_fingerprint"`
		// Role: "lb" (default) or "proxy" (#191)
		Role string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		a.installFail(w, r, errBadInstall)
		return
	}
	if in.Port == 0 {
		in.Port = 22
	}
	j, s, err := a.e.AddLB(r.Context(), in.Role, in.Name, in.Host, in.Port, in.Password, in.HostFingerprint)
	in.Password = ""
	if err != nil {
		a.installFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"job": j, "server": s})
}

func (a api) updateLB(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Password string `json:"password"`
		// HostFingerprint: counts only for a server without a saved host
		// key (optional: empty takes the key on first use)
		HostFingerprint string `json:"host_fingerprint"`
	}
	if err := decode(r, &in); err != nil {
		a.installFail(w, r, errBadInstall)
		return
	}
	j, err := a.e.UpdateLB(r.Context(), id, in.Password, in.HostFingerprint)
	in.Password = ""
	if err != nil {
		a.installFail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]any{"job": j})
}

func (a api) installJob(w http.ResponseWriter, r *http.Request) {
	j, ok := a.e.inst().job(r.PathValue("job"))
	if !ok {
		a.fail(w, r, errNotFound)
		return
	}
	httpx.JSON(w, http.StatusOK, j)
}

func (a api) cancelInstall(w http.ResponseWriter, r *http.Request) {
	if !a.e.CancelInstall(r.PathValue("job")) {
		a.fail(w, r, errNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a api) rename(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	name := cleanName(in.Name)
	if name == "" {
		a.fail(w, r, errBadServer)
		return
	}
	if err := a.e.d.rename(r.Context(), id, name); err != nil {
		a.fail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

// forgetHostKey: DELETE /api/admin/engine/servers/{id}/ssh-key.
func (a api) forgetHostKey(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.d.forgetHostKey(r.Context(), id); err != nil {
		a.installFail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
