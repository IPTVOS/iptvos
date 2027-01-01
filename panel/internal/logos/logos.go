// Package logos hosts a TV logo library for panel operators, built from
// github.com/tv-logo/tv-logos. The index (≈11k logos) is loaded from the
// GitHub tree API; image files are downloaded on first use (or all at once)
// into DATA_DIR/logos and served by the panel at /logos/<path>, so players
// load logos from the operator's own domain.
package logos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	treeURL = "https://api.github.com/repos/tv-logo/tv-logos/git/trees/main?recursive=1"
	rawBase = RawBase
	maxLogo = 4 << 20
)

// RawBase is the GitHub raw URL of the library; playlists often link it directly.
const RawBase = "https://raw.githubusercontent.com/tv-logo/tv-logos/main/"

// URLPrefix is where logos are served; stream logo URLs use it as a relative
// URL and the player APIs turn it into an absolute one.
const URLPrefix = "/logos/"

// URL is the address of a library logo; a name may hold a percent sign.
func URL(p string) string { return URLPrefix + (&url.URL{Path: p}).EscapedPath() }

type Job struct {
	Running   bool      `json:"running"`
	Done      int       `json:"done"`
	Total     int       `json:"total"`
	Failed    int       `json:"failed"`
	StartedAt time.Time `json:"started_at"`
	Error     string    `json:"error,omitempty"`
}

type Library struct {
	st     *store.Store
	dir    string
	log    *i18n.Logger
	client *http.Client

	mu       sync.Mutex
	job      Job
	inflight map[string]*sync.Mutex
	cached   atomic.Int64 // files on disk
	bytes    atomic.Int64
}

func New(st *store.Store, dataDir string, log *i18n.Logger) *Library {
	l := &Library{st: st, dir: filepath.Join(dataDir, "logos"), log: log,
		client: webhooks.SourceClient(60*time.Second, nil), inflight: map[string]*sync.Mutex{}}
	_ = os.MkdirAll(l.dir, 0o755)
	go l.countCache()
	return l
}

func (l *Library) countCache() {
	var n, b int64
	_ = filepath.WalkDir(l.dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == ownDir {
			return fs.SkipDir // not the library's
		}
		if err == nil && !d.IsDir() && !strings.HasSuffix(d.Name(), ".tmp") {
			n++
			if info, err := d.Info(); err == nil {
				b += info.Size()
			}
		}
		return nil
	})
	l.cached.Store(n)
	l.bytes.Store(b)
}

// ---- index -----------------------------------------------------------------------

// entry derives library metadata from a repo path:
// countries/germany/zdf-info-de.png -> country germany, code de, key zdfinfo, name "ZDF Info".
func entry(p string, size int) (store.Logo, bool) {
	ext := strings.ToLower(path.Ext(p))
	if ext != ".png" && ext != ".svg" && ext != ".jpg" && ext != ".webp" {
		return store.Logo{}, false
	}
	dir, file := path.Split(p)
	dir = strings.Trim(dir, "/")
	// countries/germany/hd -> germany; misc/vod -> misc/vod
	country := dir
	if rest, ok := strings.CutPrefix(dir, "countries/"); ok {
		country, _, _ = strings.Cut(rest, "/")
	} else if !strings.HasPrefix(dir, "misc") {
		return store.Logo{}, false
	}
	base := strings.TrimSuffix(file, path.Ext(file))
	code := ""
	if i := strings.LastIndex(base, "-"); i > 0 && strings.HasPrefix(dir, "countries/") {
		if c := base[i+1:]; len(c) >= 2 && len(c) <= 3 {
			code, base = c, base[:i]
		}
	}
	return store.Logo{Path: p, Country: country, Code: code, Key: names.Key(strings.ReplaceAll(base, "-", " ")),
		Name: names.Title(base), Size: size}, true
}

// SyncIndex reloads the list of logos from GitHub (one API request).
func (l *Library) SyncIndex(ctx context.Context) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, treeURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "IPTVOS")
	resp, err := l.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("GitHub: %s", resp.Status)
	}
	var tree struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			Size int    `json:"size"`
		} `json:"tree"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&tree); err != nil {
		return 0, err
	}
	var list []store.Logo
	for _, t := range tree.Tree {
		if t.Type != "blob" {
			continue
		}
		if e, ok := entry(t.Path, t.Size); ok {
			list = append(list, e)
		}
	}
	if len(list) == 0 {
		return 0, errors.New("no logos found in repository")
	}
	if err := l.st.ReplaceLogoIndex(ctx, list); err != nil {
		return 0, err
	}
	l.log.Info("log.logo_index_synced", "count", fmt.Sprint(len(list)))
	return len(list), nil
}

// EnsureIndex loads the index once when the library is still empty; one that
// an earlier version stored gets the name keys of this one.
func (l *Library) EnsureIndex(ctx context.Context) {
	if err := l.rekey(ctx); err != nil {
		l.log.Warn("log.logo_index_failed", "error", err.Error())
	}
	if n, err := l.st.LogoCount(ctx); err == nil && n == 0 {
		if _, err := l.SyncIndex(ctx); err != nil {
			l.log.Warn("log.logo_index_failed", "error", err.Error())
		}
	}
}

// rekey computes the stored name keys again and saves the index when one differs.
func (l *Library) rekey(ctx context.Context) error {
	all, err := l.st.AllLogos(ctx)
	if err != nil {
		return err
	}
	changed := false
	for i := range all {
		if e, ok := entry(all[i].Path, all[i].Size); ok && e.Key != all[i].Key {
			all[i].Key, changed = e.Key, true
		}
	}
	if !changed {
		return nil
	}
	return l.st.ReplaceLogoIndex(ctx, all)
}

// ---- files ---------------------------------------------------------------------------

// localPath maps a library path to the cache file (no traversal possible:
// only indexed paths reach this).
func (l *Library) localPath(p string) string { return filepath.Join(l.dir, filepath.FromSlash(p)) }

// fetch downloads one logo into the cache (once, even when requested in parallel).
func (l *Library) fetch(ctx context.Context, p string) error {
	l.mu.Lock()
	lock := l.inflight[p]
	if lock == nil {
		lock = &sync.Mutex{}
		l.inflight[p] = lock
	}
	l.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	dst := l.localPath(p)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawBase+(&url.URL{Path: p}).EscapedPath(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "IPTVOS")
	resp, err := l.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", p, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxLogo))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	l.cached.Add(1)
	l.bytes.Add(n)
	return nil
}

// ServeHTTP serves GET /logos/<path>, downloading the file on first request.
func (l *Library) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := path.Clean(strings.TrimPrefix(r.URL.Path, URLPrefix))
	if p == "." || strings.HasPrefix(p, "..") || strings.Contains(p, "\\") {
		http.NotFound(w, r)
		return
	}
	dst := l.localPath(p)
	if fi, err := os.Stat(dst); err != nil || fi.IsDir() {
		ok, err := l.st.LogoExists(r.Context(), p)
		if err != nil || !ok {
			http.NotFound(w, r)
			return
		}
		if err := l.fetch(r.Context(), p); err != nil {
			l.log.Warn("log.logo_fetch_failed", "path", p, "error", err.Error())
			http.Error(w, "logo unavailable", http.StatusBadGateway)
			return
		}
	}
	if ct := mime.TypeByExtension(path.Ext(p)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "public, max-age=604800")
	w.Header().Set("Access-Control-Allow-Origin", "*") // web players on reseller domains
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.EqualFold(path.Ext(p), ".svg") {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	http.ServeFile(w, r, dst)
}

// ---- bulk download ------------------------------------------------------------------

// DownloadAll fetches every logo in the background (6 at a time).
func (l *Library) DownloadAll() bool {
	l.mu.Lock()
	if l.job.Running {
		l.mu.Unlock()
		return false
	}
	l.job = Job{Running: true, StartedAt: time.Now()}
	l.mu.Unlock()

	go func() {
		ctx := context.Background()
		list, err := l.st.AllLogos(ctx)
		l.mu.Lock()
		l.job.Total = len(list)
		if err != nil {
			l.job.Running, l.job.Error = false, err.Error()
		}
		l.mu.Unlock()
		if err != nil {
			return
		}
		work := make(chan string)
		var wg sync.WaitGroup
		for range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range work {
					err := l.fetch(ctx, p)
					l.mu.Lock()
					l.job.Done++
					if err != nil {
						l.job.Failed++
					}
					l.mu.Unlock()
				}
			}()
		}
		for _, lg := range list {
			work <- lg.Path
		}
		close(work)
		wg.Wait()
		l.mu.Lock()
		l.job.Running = false
		done, failed := l.job.Done, l.job.Failed
		l.mu.Unlock()
		l.log.Info("log.logos_downloaded", "count", fmt.Sprint(done), "failed", fmt.Sprint(failed))
	}()
	return true
}

type Status struct {
	Indexed     int   `json:"indexed"`
	Cached      int64 `json:"cached"`
	CachedBytes int64 `json:"cached_bytes"`
	Job         Job   `json:"job"`
}

func (l *Library) Status(ctx context.Context) Status {
	n, _ := l.st.LogoCount(ctx)
	l.mu.Lock()
	job := l.job
	l.mu.Unlock()
	return Status{Indexed: n, Cached: l.cached.Load(), CachedBytes: l.bytes.Load(), Job: job}
}

// ---- matching -------------------------------------------------------------------------

// Match finds the best library logo for a channel name ("DE: ZDF HD" ->
// countries/germany/zdf-de.png): exact name key, same country code preferred.
type Matcher struct {
	byKey map[string][]store.Logo
}

func (l *Library) Matcher(ctx context.Context) (*Matcher, error) {
	all, err := l.st.AllLogos(ctx)
	if err != nil {
		return nil, err
	}
	m := &Matcher{byKey: map[string][]store.Logo{}}
	for _, lg := range all {
		m.byKey[lg.Key] = append(m.byKey[lg.Key], lg)
	}
	return m, nil
}

// codeFor maps playlist prefixes to the repo's country codes where they differ.
var codeFor = map[string]string{"en": "uk", "gb": "uk", "ar": "ar", "lt": "", "event": "", "m4": ""}

// Best picks the logo for a channel. Without a country prefix in the name, the
// prefix of its category ("TR | Entertainment") tells the country.
func (m *Matcher) Best(channel, category string) (store.Logo, bool) {
	prefix, key := names.Split(channel)
	cands := m.byKey[key]
	if len(cands) == 0 || key == "" {
		return store.Logo{}, false
	}
	if prefix == "" && category != "" {
		if p, _ := names.Split(category); p != "int" { // "INT | News" names no country
			prefix = p
		}
	}
	code := prefix
	if c, ok := codeFor[prefix]; ok {
		code = c
	}
	for _, c := range cands {
		if code != "" && c.Code == code {
			return c, true
		}
	}
	if prefix == "" && len(cands) == 1 {
		return cands[0], true // no country known and the name is unique
	}
	for _, c := range cands {
		if c.Code == "int" || c.Country == "international" {
			return c, true
		}
	}
	return store.Logo{}, false
}
