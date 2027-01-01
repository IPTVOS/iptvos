package backup

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Inside the encrypted stream the backup is a list of entries, each a
// name, a mode and its content in pieces (so the database dump streams
// straight from pg_dump without a size known in advance):
//
//	u16 name length, name, u32 mode, then (u32 n, n bytes)… ending with u32 0
//	u16 0 ends the list
//
// The entries: manifest.json first, settings.env (the keys a restore needs),
// database.dump (pg_dump's custom format), data/<path> (DATA_DIR's files).

const (
	entryManifest = "manifest.json"
	entrySettings = "settings.env"
	entryDatabase = "database.dump"
	dataPrefix    = "data/"
)

// SettingKeys are the server's settings a backup carries: the key that
// opens the passwords and 2FA secrets stored in the database (SECRET_KEY),
// the setup and API token, the access code, the internal keys and the
// address. A restore writes them into the new server's .env (only these).
var SettingKeys = []string{
	"SECRET_KEY", "ADMIN_TOKEN", "ADMIN_PATH", "INTERNAL_API_KEY", "STREAM_PUBLISH_PASS",
	"PUBLIC_URL", "DOMAIN", "ACME_EMAIL", "SERVER_NAME", "DEFAULT_LANG", "TIMEZONE", "UPDATE_CHANNEL",
}

// skipDirs are DATA_DIR's folders a backup leaves out: the backups
// themselves, the host's jobs, downloaded releases and passing imports
// (an XUI backup holds the lines' passwords and goes after a day).
var skipDirs = map[string]bool{"backups": true, "jobs": true, "updates": true, "imports": true, "xui-imports": true,
	"hq-link": true, // hq-link: the IPTV OS account link stays with its server – a restore elsewhere links again (internal/hqlink)
	"xmltv":   true, // finished guides for players: made again when asked for (internal/xtream)
	"move":    true} // move: which move of Main this server prepared – the restored copy must never take that move's claim (internal/mainmove)

// Manifest describes a backup.
type Manifest struct {
	Format  int       `json:"format"`
	Version string    `json:"version"` // the panel that made it
	Created time.Time `json:"created"`
}

// Source is what Write backs up.
type Source struct {
	DatabaseURL string
	PgBinDir    string            // pg_dump's folder ("" = PATH)
	Settings    map[string]string // SettingKeys' values
	DataDir     string            // "" = no files
	Version     string
}

type entryWriter struct{ w *bufio.Writer }

func (e entryWriter) begin(name string, mode uint32) error {
	if len(name) == 0 || len(name) > 4096 {
		return fmt.Errorf("bad entry name %q", name)
	}
	var b [6]byte
	binary.BigEndian.PutUint16(b[:2], uint16(len(name)))
	if _, err := e.w.Write(b[:2]); err != nil {
		return err
	}
	if _, err := e.w.WriteString(name); err != nil {
		return err
	}
	binary.BigEndian.PutUint32(b[2:], mode)
	_, err := e.w.Write(b[2:])
	return err
}

// Write implements io.Writer for an entry's content.
func (e entryWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(len(p)))
	if _, err := e.w.Write(b[:]); err != nil {
		return 0, err
	}
	return e.w.Write(p)
}

func (e entryWriter) end() error {
	_, err := e.w.Write([]byte{0, 0, 0, 0})
	return err
}

func (e entryWriter) file(name string, mode uint32, r io.Reader) error {
	if err := e.begin(name, mode); err != nil {
		return err
	}
	buf := make([]byte, 32<<10)
	if _, err := io.CopyBuffer(e, r, buf); err != nil {
		return err
	}
	return e.end()
}

// pgEnv turns a postgres:// URL into libpq's environment, so the password
// is not on pg_dump's command line (visible to every user of the machine).
func pgEnv(dbURL string) ([]string, error) {
	u, err := url.Parse(dbURL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil, errors.New("DATABASE_URL is not a postgres:// URL")
	}
	// Match pgx: a query parameter overrides the authority. A Unix socket
	// directory is normally passed as ?host=/path, sometimes with ?port=.
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, errors.New("invalid DATABASE_URL query")
	}
	host, port := u.Hostname(), u.Port()
	if h := q.Get("host"); h != "" {
		host = h
	}
	if p := q.Get("port"); p != "" {
		port = p
	}
	env := []string{"PGHOST=" + host, "PGDATABASE=" + strings.TrimPrefix(u.Path, "/")}
	if port != "" {
		env = append(env, "PGPORT="+port)
	}
	if u.User != nil {
		env = append(env, "PGUSER="+u.User.Username())
		if pw, ok := u.User.Password(); ok {
			env = append(env, "PGPASSWORD="+pw)
		}
	}
	if m := q.Get("sslmode"); m != "" {
		env = append(env, "PGSSLMODE="+m)
	}
	// libpq reads these too: none of the service's own may leak in
	out := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PG") {
			out = append(out, kv)
		}
	}
	return append(out, env...), nil
}

func pgTool(dir, name string) string {
	if dir != "" {
		return filepath.Join(dir, name)
	}
	return name
}

// Write makes a backup of src into w, encrypted with pass. An *UnreadError
// means a finished backup that lacks files of the data folder.
func Write(ctx context.Context, w io.Writer, pass []byte, src Source) (err error) {
	env, err := pgEnv(src.DatabaseURL)
	if err != nil {
		return err
	}
	enc, err := NewWriter(w, pass)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(enc, 64<<10)
	ew := entryWriter{bw}

	man, _ := json.Marshal(Manifest{Format: formatV1, Version: src.Version, Created: time.Now().UTC()})
	if err := ew.file(entryManifest, 0o644, strings.NewReader(string(man))); err != nil {
		return err
	}
	var set strings.Builder
	for _, k := range SettingKeys {
		if v, ok := src.Settings[k]; ok && v != "" && !strings.ContainsAny(v, "\n\r") { // an empty value never clears the new server's
			set.WriteString(k + "=" + v + "\n")
		}
	}
	if err := ew.file(entrySettings, 0o600, strings.NewReader(set.String())); err != nil {
		return err
	}

	// the database, streamed from pg_dump
	cmd := exec.CommandContext(ctx, pgTool(src.PgBinDir, "pg_dump"), "--format=custom", "--no-owner", "--no-privileges", "--compress=6")
	cmd.Env = env
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 8 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pg_dump: %w", err)
	}
	if err := ew.file(entryDatabase, 0o600, out); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("pg_dump: %v: %s", err, strings.TrimSpace(stderr.String()))
	}

	var unread *UnreadError
	if src.DataDir != "" {
		if err := writeData(ew, src.DataDir); errors.As(err, &unread) {
			// said at the end: what could be read is in the backup
		} else if err != nil {
			return err
		}
	}
	if _, err := bw.Write([]byte{0, 0}); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	if err := enc.Close(); err != nil {
		return err
	}
	if unread != nil {
		return unread
	}
	return nil
}

// UnreadError: the backup is made and whole but for files of the data folder
// that the panel may not read.
type UnreadError struct {
	Files int
	First string // one of them, below the data folder
}

func (e *UnreadError) Error() string {
	return fmt.Sprintf("the backup is made, but without %d file(s) of the data folder that cannot be read, such as %s", e.Files, e.First)
}

func (e *UnreadError) add(path, root string) {
	if e.Files++; e.Files == 1 {
		e.First, _ = filepath.Rel(root, path)
	}
}

func writeData(ew entryWriter, root string) error {
	var files []string
	unread := &UnreadError{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			if errors.Is(err, fs.ErrNotExist) {
				return nil // went away meanwhile
			}
			unread.add(p, root)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if rel != "." && skipDirs[filepath.ToSlash(rel)] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	sort.Strings(files)
	for _, rel := range files {
		f, err := os.Open(filepath.Join(root, rel))
		if errors.Is(err, fs.ErrNotExist) {
			continue // went away
		}
		if err != nil {
			unread.add(filepath.Join(root, rel), root)
			continue
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			f.Close()
			continue
		}
		err = ew.file(dataPrefix+filepath.ToSlash(rel), uint32(fi.Mode().Perm()), f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if unread.Files > 0 {
		return unread
	}
	return nil
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// RestoreOptions say where a restore puts things.
type RestoreOptions struct {
	DatabaseURL string    // an empty database (a superuser's login: the restore makes the schema)
	PgBinDir    string    // pg_restore's folder ("" = PATH)
	SettingsOut string    // the settings as KEY=VALUE lines ("" = not written)
	DataDir     string    // DATA_DIR ("" = the files are skipped)
	Seen        *Contents // filled with what the backup holds (nil = not wanted)
}

// Contents is what a backup holds besides the database.
type Contents struct {
	Keys  map[string]bool // the settings that have a value
	Files int
}

// entryReader reads one entry's content.
type entryReader struct {
	r    *bufio.Reader
	left uint32
	done bool
}

func (e *entryReader) Read(p []byte) (int, error) {
	for e.left == 0 {
		if e.done {
			return 0, io.EOF
		}
		var b [4]byte
		if _, err := io.ReadFull(e.r, b[:]); err != nil {
			return 0, io.ErrUnexpectedEOF
		}
		e.left = binary.BigEndian.Uint32(b[:])
		if e.left == 0 {
			e.done = true
			return 0, io.EOF
		}
	}
	if uint32(len(p)) > e.left {
		p = p[:e.left]
	}
	k, err := e.r.Read(p)
	e.left -= uint32(k)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return k, err
}

// readErr is why a backup cannot be read on: what the decryption says, else
// that it ends too early.
func readErr(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrDamaged
	}
	return err
}

// Restore reads a backup with pass and puts it back: the database into
// opt.DatabaseURL (pg_restore), the settings into opt.SettingsOut, the files
// under opt.DataDir. It returns the backup's manifest.
func Restore(ctx context.Context, r io.Reader, pass []byte, opt RestoreOptions) (*Manifest, error) {
	dec, err := NewReader(r, pass)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(dec, 64<<10)
	var man *Manifest
	sawDB := false
	for {
		var lb [2]byte
		if _, err := io.ReadFull(br, lb[:]); err != nil {
			return man, readErr(err)
		}
		n := binary.BigEndian.Uint16(lb[:])
		if n == 0 {
			break
		}
		name := make([]byte, n)
		var mb [4]byte
		if _, err := io.ReadFull(br, name); err != nil {
			return man, readErr(err)
		}
		if _, err := io.ReadFull(br, mb[:]); err != nil {
			return man, readErr(err)
		}
		mode := fs.FileMode(binary.BigEndian.Uint32(mb[:])) & 0o777
		body := &entryReader{r: br}
		switch nm := string(name); {
		case nm == entryManifest:
			var m Manifest
			if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&m); err != nil {
				return nil, fmt.Errorf("manifest: %w", err)
			}
			if m.Format != formatV1 {
				return nil, fmt.Errorf("%w (format %d)", ErrFormat, m.Format)
			}
			man = &m
		case man == nil:
			return nil, ErrFormat
		case nm == entrySettings:
			if err := restoreSettings(body, opt.SettingsOut, opt.Seen); err != nil {
				return man, err
			}
		case nm == entryDatabase:
			if err := restoreDB(ctx, body, opt); err != nil {
				return man, err
			}
			sawDB = true
		case strings.HasPrefix(nm, dataPrefix):
			if err := restoreFile(body, opt.DataDir, strings.TrimPrefix(nm, dataPrefix), mode); err != nil {
				return man, err
			}
			if opt.Seen != nil {
				opt.Seen.Files++
			}
		}
		if _, err := io.Copy(io.Discard, body); err != nil { // what the case did not read
			return man, err
		}
	}
	if !sawDB {
		return man, errors.New("the backup holds no database")
	}
	return man, nil
}

func restoreSettings(body io.Reader, out string, seen *Contents) error {
	raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return err
	}
	if seen != nil {
		seen.Keys = map[string]bool{}
		for _, l := range strings.Split(string(raw), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok && v != "" {
				seen.Keys[k] = true
			}
		}
	}
	if out == "" {
		return nil
	}
	allowed := map[string]bool{}
	for _, k := range SettingKeys {
		allowed[k] = true
	}
	var b strings.Builder
	for _, l := range strings.Split(string(raw), "\n") {
		if k, _, ok := strings.Cut(l, "="); ok && allowed[k] {
			b.WriteString(l + "\n")
		}
	}
	return os.WriteFile(out, []byte(b.String()), 0o600)
}

// readNoting keeps why reading stopped, apart from why writing did.
type readNoting struct {
	r   io.Reader
	err error
}

func (n *readNoting) Read(p []byte) (int, error) {
	k, err := n.r.Read(p)
	if err != nil && err != io.EOF {
		n.err = err
	}
	return k, err
}

func restoreDB(ctx context.Context, body io.Reader, opt RestoreOptions) error {
	env, err := pgEnv(opt.DatabaseURL)
	if err != nil {
		return err
	}
	u, _ := url.Parse(opt.DatabaseURL)
	// the database by name; the login comes from the environment (PGHOST, PGPASSWORD…)
	cmd := exec.CommandContext(ctx, pgTool(opt.PgBinDir, "pg_restore"), "--no-owner", "--no-privileges", "--exit-on-error", "--single-transaction",
		"--dbname="+strings.TrimPrefix(u.Path, "/"))
	cmd.Env = append(env, "PGOPTIONS=-c client_min_messages=warning")
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, n: 8 << 10}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pg_restore: %w", err)
	}
	from := &readNoting{r: body}
	_, cerr := io.Copy(in, from)
	in.Close()
	werr := cmd.Wait()
	if from.err != nil { // pg_restore only saw that its input ended
		return readErr(from.err)
	}
	if werr != nil {
		return fmt.Errorf("pg_restore: %v: %s", werr, strings.TrimSpace(stderr.String()))
	}
	return cerr
}

// restoreFile writes one of DATA_DIR's files; a name that leaves the
// folder is refused.
func restoreFile(body io.Reader, dataDir, name string, mode fs.FileMode) error {
	if dataDir == "" {
		return nil
	}
	clean := path.Clean("/" + name)[1:]
	if clean == "" || clean != name || strings.HasPrefix(clean, "../") || skipDirs[strings.SplitN(clean, "/", 2)[0]] {
		return fmt.Errorf("bad file name in the backup: %q", name)
	}
	dst := filepath.Join(dataDir, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	// the restore may run as root: a link on the way would lead it elsewhere
	for p := filepath.Dir(dst); len(p) > len(filepath.Clean(dataDir)); p = filepath.Dir(p) {
		if fi, err := os.Lstat(p); err != nil || fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing to write through a link: %s", p)
		}
	}
	if fi, err := os.Lstat(dst); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to replace %s (not a plain file)", dst)
	}
	if mode == 0 {
		mode = 0o600
	}
	tmp := dst + ".restoring"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
