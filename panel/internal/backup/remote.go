package backup

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A second place for the backups: every backup is copied, encrypted as it is,
// to an SFTP server or an S3 storage of the owner's. The panel deletes there
// only files it copied itself, and its own code is in their names, so several
// panels (or anything else) can use the same place. What it copied is kept in a file beside the backups, not in
// the database: a panel restored from a backup, for a test say, never deletes
// the copies of the one it came from.

// Remote is the second place (stored as backup_remote, the secret sealed).
type Remote struct {
	Kind string `json:"kind"` // off | sftp | s3
	Keep int    `json:"keep"` // automatic backups kept there, 1–365

	// SFTP
	Host    string `json:"host,omitempty"`
	Port    int    `json:"port,omitempty"`
	User    string `json:"user,omitempty"`
	HostKey string `json:"host_key,omitempty"` // "ssh-ed25519 AAAA…", accepted by the owner
	WithKey bool   `json:"with_key,omitempty"` // Secret is a private key (told from it)

	// S3
	Endpoint  string `json:"endpoint,omitempty"` // https://s3.example.com
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	AccessKey string `json:"access_key,omitempty"`

	Path string `json:"path,omitempty"` // the folder, in S3 the prefix
	// Secret: the SFTP password or private key, the S3 secret key
	Secret string `json:"secret,omitempty"`
}

// account is whom the secret is for: it is never sent to another one.
func (r Remote) account() string {
	if r.Kind == "s3" {
		return strings.Join([]string{r.Kind, r.Endpoint, r.AccessKey}, "\n")
	}
	return strings.Join([]string{r.Kind, r.Host, fmt.Sprint(r.Port), r.User}, "\n")
}

// place is where the files are.
func (r Remote) place() string {
	account := r.account()
	if r.Kind == "s3" { // a renewed access key opens the same bucket
		account = r.Kind + "\n" + r.Endpoint
	}
	return strings.Join([]string{account, r.Bucket, r.Path}, "\n")
}

// RemoteState is what the panel copied, and how the last copy went.
type RemoteState struct {
	// ID is the panel's code in the names of its copies
	ID    string    `json:"id"`
	Place string    `json:"place"`
	Files []File    `json:"files"`
	At    time.Time `json:"at,omitzero"`
	Name  string    `json:"name,omitempty"`
	Error string    `json:"error,omitempty"`
	// Since is when the copies began to fail (zero: they do not)
	Since time.Time `json:"since,omitzero"`
}

// remoteTarget is an open connection to the place.
type remoteTarget interface {
	put(ctx context.Context, name string, f io.ReaderAt, size int64) error
	remove(ctx context.Context, name string) error
	close()
}

// ErrSecretNeeded: the secret has to be entered (none yet, or for another account).
var ErrSecretNeeded = errors.New("enter the password or key")

// HostKeyError: the SFTP server's key is not the accepted one (Was "" = none accepted yet).
type HostKeyError struct{ Key, Fingerprint, Was string }

func (e *HostKeyError) Error() string {
	if e.Was == "" {
		return "the server's key is not accepted yet: " + e.Fingerprint
	}
	return "the server shows another key than the accepted one: " + e.Fingerprint
}

const (
	remoteKey     = "backup_remote"
	remoteFile    = ".remote.json"
	remoteKeep    = 14
	remoteTimeout = 6 * time.Hour
)

// Remote returns the second place (the secret stays sealed).
func (s *Service) Remote(ctx context.Context) (Remote, error) {
	raw, err := s.st.Setting(ctx, remoteKey, "")
	if err != nil {
		return Remote{}, err
	}
	v := Remote{Kind: "off", Keep: remoteKeep}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return Remote{}, err
		}
	}
	return v, nil
}

// SetRemote checks a place by writing a small file there and deleting it, and
// stores it. in.Secret is plain; "" keeps the stored one of the same account.
func (s *Service) SetRemote(ctx context.Context, in Remote) (Remote, error) {
	old, err := s.Remote(ctx)
	if err != nil {
		return old, err
	}
	if in.Kind == "off" { // the place is kept, so it can be switched on again
		old.Kind = "off"
		return old, s.saveRemote(ctx, old)
	}
	if err := in.clean(); err != nil {
		return old, err
	}
	if in.Secret == "" {
		was := old
		was.Kind = in.Kind // switched off in between
		if old.Secret == "" || was.account() != in.account() {
			return old, ErrSecretNeeded
		}
		if in.Secret, err = s.box.Open(old.Secret); err != nil {
			return old, ErrSecretNeeded
		}
	}
	in.WithKey = in.Kind == "sftp" && isKey(in.Secret)
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	t, err := s.dial(cctx, in)
	if err != nil {
		return old, err
	}
	defer t.close()
	name := "iptvos-write-test-" + s.now().UTC().Format("20060102-150405")
	if err := t.put(cctx, name, strings.NewReader("IPTV OS"), 7); err != nil {
		return old, err
	}
	if err := t.remove(cctx, name); err != nil {
		return old, fmt.Errorf("a file can be written there but not deleted: %w", err)
	}
	in.Secret = s.box.Seal(in.Secret)
	if err := s.saveRemote(ctx, in); err != nil {
		return old, err
	}
	s.kickRemote()
	return in, nil
}

func (s *Service) saveRemote(ctx context.Context, v Remote) error {
	b, _ := json.Marshal(v)
	return s.st.SetSetting(ctx, remoteKey, string(b))
}

// clean trims and checks the fields.
func (r *Remote) clean() error {
	for _, p := range []*string{&r.Host, &r.User, &r.Endpoint, &r.Region, &r.Bucket, &r.AccessKey, &r.Path, &r.HostKey} {
		if *p = strings.TrimSpace(*p); strings.ContainsAny(*p, "\r\n\x00") || len(*p) > 2000 {
			return errors.New("a field holds characters that are not allowed")
		}
	}
	if r.Keep < 1 || r.Keep > 365 {
		return errors.New("keep: 1 to 365")
	}
	for _, seg := range strings.Split(r.Path, "/") {
		if seg == ".." {
			return errors.New("the folder must not contain ..")
		}
	}
	switch r.Kind {
	case "sftp":
		r.Endpoint, r.Region, r.Bucket, r.AccessKey = "", "", "", ""
		r.Host = strings.Trim(r.Host, "[]")
		if r.Port == 0 {
			r.Port = 22
		}
		if r.Host == "" || r.User == "" || strings.ContainsAny(r.Host, "/@ ") || r.Port < 1 || r.Port > 65535 {
			return errors.New("enter the server, the port and the user name")
		}
		if len(r.Path) > 1 {
			r.Path = strings.TrimRight(r.Path, "/")
		}
	case "s3":
		r.Host, r.Port, r.User, r.HostKey = "", 0, "", ""
		r.Path = strings.Trim(r.Path, "/")
		if r.Region == "" {
			r.Region = "us-east-1"
		}
		return r.cleanEndpoint()
	default:
		return errors.New("kind: off, sftp or s3")
	}
	return nil
}

func dialRemote(ctx context.Context, r Remote) (remoteTarget, error) {
	if r.Kind == "s3" {
		return newS3(r)
	}
	return dialSFTP(ctx, r)
}

// RemoteState returns what was copied to the place in use.
func (s *Service) RemoteState(ctx context.Context) RemoteState {
	v, err := s.Remote(ctx)
	if err != nil {
		return RemoteState{}
	}
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	return s.readState(v)
}

func (s *Service) readState(v Remote) RemoteState { // s.remoteMu held
	st := RemoteState{}
	b, err := os.ReadFile(filepath.Join(s.dir, remoteFile))
	if err != nil || json.Unmarshal(b, &st) != nil {
		st = RemoteState{}
	}
	if st.Place != v.place() {
		st = RemoteState{ID: st.ID, Place: v.place()}
	}
	return st
}

// remoteName is a backup's name at the second place: two panels that make a
// backup in the same second do not overwrite each other's copy there.
func remoteName(id, name string) string { return strings.TrimSuffix(name, ext) + "-" + id + ext }

func (s *Service) writeState(st RemoteState) error { // s.remoteMu held
	b, _ := json.Marshal(st)
	p := filepath.Join(s.dir, remoteFile)
	if err := os.WriteFile(p+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".new", p)
}

// RemoteProblem is why the backups do not reach the second place ("" = they do).
func (s *Service) RemoteProblem(ctx context.Context) string {
	if v, err := s.Remote(ctx); err != nil || v.Kind == "off" {
		return ""
	}
	return s.RemoteState(ctx).Error
}

// RemoteRunning tells whether a copy is on its way.
func (s *Service) RemoteRunning() bool { return s.copying.Load() }

// RetryRemote copies what is missing now instead of at the next try.
func (s *Service) RetryRemote() { s.kickRemote() }

func (s *Service) kickRemote() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// missing are the backups to copy, oldest first: those newer than the newest
// copied one; at the start only the newest there is. A name of the future (the
// clock was wrong once) does not count, or nothing would be copied until then.
func missing(local, copied []File, now time.Time) []File {
	until := "iptvos-" + now.UTC().Format("20060102-150405") + "~" // after every name of that second
	last, have := "", map[string]bool{}
	for _, f := range copied {
		have[f.Name] = true
		if f.Name < until {
			last = max(last, f.Name)
		}
	}
	var out []File
	for _, f := range local { // newest first
		if f.Name >= until || have[f.Name] || f.Name <= last {
			continue
		}
		out = append(out, f)
		if last == "" {
			break
		}
	}
	slices.Reverse(out)
	return out
}

// runRemote copies new backups: after each one, and again after a failure.
func (s *Service) runRemote(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var tried time.Time
	for {
		now := false
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
			now = true
		case <-t.C:
		}
		if v, err := s.Remote(ctx); err != nil || v.Kind == "off" {
			continue
		}
		if st := s.RemoteState(ctx); !now && st.Error != "" {
			wait := retryAfter
			if s.now().Sub(st.Since) >= time.Hour {
				wait = retryLater
			}
			if ago := s.now().Sub(tried); ago >= 0 && ago < wait {
				continue
			}
		}
		tried = s.now()
		s.copyNew(ctx)
	}
}

// copyNew copies the missing backups and deletes the oldest automatic copies.
func (s *Service) copyNew(ctx context.Context) {
	v, err := s.Remote(ctx)
	if err != nil || v.Kind == "off" {
		return
	}
	local, err := s.List()
	if err != nil {
		return
	}
	st := s.RemoteState(ctx)
	todo := missing(local, st.Files, s.now())
	surplus := surplusOf(st.Files, v.Keep)
	if len(todo) == 0 && len(surplus) == 0 {
		if st.Error != "" { // the file that failed is gone, and nothing is missing
			s.keepState(v, func(st *RemoteState) { st.Error, st.Since = "", time.Time{} })
		}
		return
	}
	s.copying.Store(true)
	defer s.copying.Store(false)
	cctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	name, err := s.copyAll(cctx, v, todo)
	if ctx.Err() != nil { // the panel stops: the next start goes on
		return
	}
	s.keepState(v, func(st *RemoteState) {
		st.At, st.Name = s.now().UTC(), name
		if err == nil {
			st.Error, st.Since = "", time.Time{}
			return
		}
		st.Error = err.Error()
		if st.Since.IsZero() {
			st.Since = st.At
		}
	})
	if err != nil {
		s.log.Error("log.backup_remote_failed", "name", name, "error", err.Error())
	}
}

func (s *Service) copyAll(ctx context.Context, v Remote, todo []File) (name string, err error) {
	if len(todo) > 0 {
		name = todo[0].Name
	}
	if v.Secret, err = s.box.Open(v.Secret); err != nil {
		return name, errors.New("the stored password or key cannot be read (SECRET_KEY changed?): enter it again")
	}
	t, err := s.dial(ctx, v)
	if err != nil {
		return name, err
	}
	defer t.close()
	id := s.stateOf(v).ID
	if id == "" {
		id = rand.Text()[:8]
		if err := s.keepState(v, func(st *RemoteState) { st.ID = id }); err != nil {
			return name, err
		}
	}
	for _, f := range todo {
		name = f.Name
		if err := s.copyOne(ctx, t, f, remoteName(id, f.Name)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // deleted here meanwhile
			}
			return name, err
		}
		f.Created = s.now().UTC()
		if err := s.keepState(v, func(st *RemoteState) { st.Files = append(st.Files, f) }); err != nil {
			return name, err
		}
		s.log.Info("log.backup_remote_copied", "name", f.Name)
	}
	for _, f := range surplusOf(s.stateOf(v).Files, v.Keep) {
		if err := t.remove(ctx, remoteName(id, f.Name)); err != nil {
			return f.Name, fmt.Errorf("an old copy could not be deleted: %w", err)
		}
		if err := s.keepState(v, func(st *RemoteState) {
			for i := range st.Files {
				if st.Files[i].Name == f.Name {
					st.Files = append(st.Files[:i], st.Files[i+1:]...)
					return
				}
			}
		}); err != nil {
			return f.Name, err
		}
		s.log.Info("log.backup_remote_pruned", "name", f.Name)
	}
	return name, nil
}

func (s *Service) copyOne(ctx context.Context, t remoteTarget, f File, as string) error {
	h, err := s.Open(f.Name)
	if err != nil {
		return err
	}
	defer h.Close()
	return t.put(ctx, as, h, f.Size)
}

func (s *Service) stateOf(v Remote) RemoteState {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	return s.readState(v)
}

func (s *Service) keepState(v Remote, change func(*RemoteState)) error {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	st := s.readState(v)
	change(&st)
	return s.writeState(st)
}

// surplusOf are the automatic copies beyond the newest keep.
func surplusOf(files []File, keep int) []File {
	var auto []File
	for _, f := range files { // in the order they were copied: oldest first
		if f.Auto {
			auto = append(auto, f)
		}
	}
	if len(auto) <= keep {
		return nil
	}
	return auto[:len(auto)-keep]
}
