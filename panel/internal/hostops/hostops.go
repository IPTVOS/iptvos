// Package hostops queues maintenance jobs for the panel's host: its updates,
// fetched and verified first.
//
// The core runs as a service user without rights on the host. It writes a
// job file into DATA_DIR/jobs/queue; a systemd path unit on the host
// (installed by install.sh) starts `iptvos jobs`, which runs it as root and
// writes the status and log next to it:
//
//	jobs/queue/<id>.job     key=value lines written by the core
//	jobs/<id>.status        running | done | failed (written by the host)
//	jobs/<id>.log           output of the command
//
// DATA_DIR belongs to the service user, so root never trusts it: the host
// moves, reads and writes the files here as that user (a planted link gains
// nothing), accepts only the job kinds below and plain file names, and
// installs only vendor-signed releases (updates/ holds the archive with its
// SHA256SUMS and SHA256SUMS.sig).
//
// DATA_DIR/agent.json tells whether the host side is installed (written by
// install.sh and `iptvos update`).
package hostops

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// KindUpdate is the job kind the host accepts: file=<signed release in
// updates/>, or none: the newest release of the channel (channel=stable|beta,
// version=the one the panel offered, edition=open|modules: the package to
// install, docs/modules.md; the panel's own server, deploy/panel/iptvos).
const KindUpdate = "update"

var (
	ErrNoAgent   = errors.New("the host service is not installed (run the installer or iptvos update)")
	ErrBusy      = errors.New("another job is running")
	ErrBadParams = errors.New("invalid job parameters")
	fileRe       = regexp.MustCompile(`^[A-Za-z0-9._-]{1,120}$`)
	updateURLRe  = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?/t/[a-z0-9_-]+\.[0-9a-f]{24}$`) // same check as deploy/iptvos
)

// Job is a queued or finished job.
type Job struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Params  map[string]string `json:"params,omitempty"`
	By      string            `json:"by,omitempty"`
	Created time.Time         `json:"created"`
	Status  string            `json:"status"` // queued | running | done | failed
	// Ended: when a done or failed job finished (the host's last write of its status).
	Ended *time.Time `json:"ended,omitempty"`
	Log   string     `json:"log,omitempty"`
}

// Agent describes the host side.
type Agent struct {
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
}

type Service struct {
	dir string // DATA_DIR
}

func New(dataDir string) *Service { return &Service{dir: dataDir} }

func (s *Service) jobs() string  { return filepath.Join(s.dir, "jobs") }
func (s *Service) queue() string { return filepath.Join(s.jobs(), "queue") }

// UpdatesDir holds uploaded release archives.
func (s *Service) UpdatesDir() string { return filepath.Join(s.dir, "updates") }

// AgentInfo reads DATA_DIR/agent.json.
func (s *Service) AgentInfo() Agent {
	b, err := os.ReadFile(filepath.Join(s.dir, "agent.json"))
	if err != nil {
		return Agent{}
	}
	var a Agent
	if json.Unmarshal(b, &a) != nil {
		return Agent{}
	}
	a.Installed = true
	return a
}

// Submit queues a job; only one job may wait or run at a time.
func (s *Service) Submit(kind string, params map[string]string, by string) (*Job, error) {
	if !s.AgentInfo().Installed {
		return nil, ErrNoAgent
	}
	switch kind {
	case KindUpdate:
		if params["file"] == "" { // newest release of the channel; version = what the panel offered
			v, ch, ed := params["version"], params["channel"], params["edition"]
			if v != "" && !fileRe.MatchString(v) || ch != "" && ch != "stable" && ch != "beta" || ed != "" && ed != "open" && ed != "modules" {
				return nil, ErrBadParams
			}
			params = map[string]string{"version": v}
			if ch != "" { // the panel's release channel (Maintenance › Updates): the host keeps it as UPDATE_CHANNEL
				params["channel"] = ch
			}
			if ed != "" { // the package: open, or with modules (K-111; the host fetches it through the panel's link)
				params["edition"] = ed
			}
			break
		}
		if !fileRe.MatchString(params["file"]) {
			return nil, ErrBadParams
		}
		file, url := params["file"], params["url"]
		params = map[string]string{"file": file}
		// the panel's release address (with its key): the host keeps it as
		// UPDATE_URL, so `iptvos update` on the server finds the releases too
		if updateURLRe.MatchString(url) {
			params["url"] = url
		}
	default:
		return nil, ErrBadParams
	}
	if j := s.Active(); j != nil {
		return nil, ErrBusy
	}
	if err := os.MkdirAll(s.queue(), 0o755); err != nil {
		return nil, err
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	j := &Job{ID: time.Now().UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), Kind: kind, Params: params, By: by,
		Created: time.Now().UTC(), Status: "queued"}
	var sb strings.Builder
	fmt.Fprintf(&sb, "type=%s\nby=%s\ncreated=%s\n", kind, sanitize(by), j.Created.Format(time.RFC3339))
	for k, v := range params {
		fmt.Fprintf(&sb, "%s=%s\n", k, v)
	}
	// Written under a temporary name: the host only picks up complete files.
	tmp := filepath.Join(s.queue(), "."+j.ID+".tmp")
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, filepath.Join(s.queue(), j.ID+".job")); err != nil {
		return nil, err
	}
	return j, nil
}

func sanitize(v string) string { return strings.NewReplacer("\n", " ", "\r", " ", "=", "-").Replace(v) }

// Active returns the queued or running job, if any.
func (s *Service) Active() *Job {
	for _, j := range s.List(5) {
		if j.Status == "queued" || j.Status == "running" {
			// A job that never started within 10 minutes is stale (host off).
			if j.Status == "queued" && time.Since(j.Created) > 10*time.Minute {
				continue
			}
			return &j
		}
	}
	return nil
}

// List returns the newest jobs (queued ones first), with their log tail.
func (s *Service) List(limit int) []Job {
	out := []Job{}
	seen := map[string]bool{}
	if files, err := filepath.Glob(filepath.Join(s.queue(), "*.job")); err == nil {
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".job")
			j := readJob(f, id)
			j.Status = "queued"
			out = append(out, j)
			seen[id] = true
		}
	}
	if files, err := filepath.Glob(filepath.Join(s.jobs(), "*.job")); err == nil {
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".job")
			if seen[id] {
				continue
			}
			j := readJob(f, id)
			stPath := filepath.Join(s.jobs(), id+".status")
			st, _ := os.ReadFile(stPath)
			j.Status = strings.TrimSpace(string(st))
			if j.Status == "" {
				j.Status = "running"
			}
			logPath := filepath.Join(s.jobs(), id+".log")
			cut := false // its host went away in the middle: nobody writes its last status
			if j.Status == "running" {
				if last := newest(f, stPath, logPath); time.Since(last) > interruptedAfter {
					last = last.UTC()
					j.Status, j.Ended, cut = "failed", &last, true
				}
			} else if j.Status == "done" || j.Status == "failed" {
				if fi, err := os.Stat(stPath); err == nil {
					t := fi.ModTime().UTC()
					j.Ended = &t
				}
			}
			if b, err := os.ReadFile(logPath); err == nil {
				if len(b) > 16<<10 {
					b = b[len(b)-16<<10:]
				}
				j.Log = stripANSI(string(b))
			}
			if cut {
				j.Log += "xx The job was interrupted (did the server restart?). Start it again.\n"
			}
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID > out[b].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// interruptedAfter: a running job without a sign of life (its status or its
// log) for this long was cut off. The host runs one job after the other, so a
// job wrongly taken for one only means that the next one waits for it there.
const interruptedAfter = time.Hour

// newest is the latest change of the files that exist.
func newest(paths ...string) (t time.Time) {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().After(t) {
			t = fi.ModTime()
		}
	}
	return t
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

func readJob(path, id string) Job {
	j := Job{ID: id, Params: map[string]string{}}
	f, err := os.Open(path)
	if err != nil {
		return j
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "type":
			j.Kind = v
		case "by":
			j.By = v
		case "created":
			j.Created, _ = time.Parse(time.RFC3339, v)
		default:
			j.Params[k] = v
		}
	}
	return j
}
