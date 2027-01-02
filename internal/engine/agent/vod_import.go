package agent

// Main's VOD imports (uplink.MsgVODImport): a home node downloads a file
// from a URL (an upload is a URL on Main's link port, fetched with the link
// certificate) or takes one from its Watch Folders, and queues it in its
// import (vod/ingest). The report says how far each request is (VODStatus);
// Main forgets a request once its file is ready. Requests are kept in
// <state_dir>/imports.json, so a restart resumes them (a download starts
// over).
//
//	/movie/<user>/<pass>/<n>.<ext>, /series/<user>/<pass>/<n>.<ext>
//	    refused like every line login on a stream server (K-251)

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/vod"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/place"
	"github.com/IPTVOS/iptvos/internal/engine/vod/prepared"
)

// Import request states (uplink.VODImportState).
const (
	impDownloading = "downloading"
	impQueued      = "queued"
	impFailed      = "failed"
)

// downloadStall ends a download that brings no data for this long.
var downloadStall = 2 * time.Minute

// catchupWait is how often a waiting download looks again.
var catchupWait = 5 * time.Second

// Download limits (#71): the largest file without a limit from Main, and
// the room a download needs: the file twice (the download and the imported
// copy) and place.Headroom of the disk left free; while it runs the disk
// is checked every downloadCheck bytes.
var (
	maxDownload   int64 = 500 << 30
	downloadCheck int64 = 1 << 30
	diskUsage           = record.DiskUsage
)

// maxQueue bounds the import jobs one report lists.
const maxQueue = 200

type vodImp struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"`
	URL   string `json:"url,omitempty"`
	Path  string `json:"path,omitempty"`
	Name  string `json:"name,omitempty"`
	State string `json:"state"`
	Job   string `json:"job,omitempty"`
	Error string `json:"error,omitempty"`
	File  string `json:"file,omitempty"` // the downloaded source
	Max   int64  `json:"max,omitempty"`  // Main's size limit (0: maxDownload)
	// Origin: URL is that LB's origin address (a copy for a new home)
	Origin  uint32 `json:"origin,omitempty"`
	Largest bool   `json:"largest,omitempty"` // a folder gives its largest video file only
	// Files: the video files of a folder import (Path a folder), below it;
	// the first is imported, Main asks for the others itself
	Files []string `json:"files,omitempty"`
	// Record: a part of a recording on this node
	Record *uplink.VODRecord `json:"record,omitempty"`

	bytes  int64
	cancel context.CancelFunc
}

type vodImporter struct {
	a    *Agent
	pipe *ingest.Pipeline
	dir  string // <state_dir>/incoming
	file string // <state_dir>/imports.json

	mu sync.Mutex
	m  map[string]*vodImp
	in bool // the requests of the earlier run are in m (load)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// newVODImporter loads the requests of an earlier run and resumes them.
func newVODImporter(a *Agent, pipe *ingest.Pipeline, stateDir string) (*vodImporter, error) {
	v := &vodImporter{a: a, pipe: pipe, dir: filepath.Join(stateDir, "incoming"), file: filepath.Join(stateDir, "imports.json"),
		m: map[string]*vodImp{}}
	if !a.vod.node.Loaded() { // its disk is away: once it is back
		a.vod.node.OnLoad(func() {
			if err := v.load(); err != nil {
				a.log.Error("vod: import requests not loaded", "err", err)
			}
		})
		return v, nil
	}
	return v, v.load()
}

// load reads the requests of an earlier run and resumes them.
func (v *vodImporter) load() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := os.MkdirAll(v.dir, 0o750); err != nil {
		return err
	}
	b, err := os.ReadFile(v.file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(b) > 0 {
		var list []*vodImp
		if err := json.Unmarshal(b, &list); err != nil {
			v.a.log.Warn("vod: import requests unreadable, dropped", "err", err)
		}
		for _, im := range list {
			v.m[im.Ref] = im
		}
	}
	v.in = true
	for _, im := range v.m {
		if im.State == impDownloading { // cut off: start over
			v.start(im)
		}
	}
	return nil
}

// gone is the error of a request while the library's disk is away (nil: it
// is there).
func (v *vodImporter) gone() error {
	if err := v.a.vod.node.LibraryGone(); err != nil {
		return fmt.Errorf("%s: %w", uplink.VODErrGone, err)
	}
	return nil
}

// save writes the requests (v.mu held).
func (v *vodImporter) save() {
	if !v.in { // the library's disk is away since the start: the file has more
		return
	}
	list := make([]*vodImp, 0, len(v.m))
	for _, im := range v.m {
		list = append(list, im)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Ref < list[j].Ref })
	b, _ := json.Marshal(list)
	tmp := v.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err == nil {
		err = os.Rename(tmp, v.file)
		if err != nil {
			v.a.log.Warn("vod: import requests not saved", "err", err)
		}
	}
}

// handle applies Main's requests.
func (v *vodImporter) handle(reqs []uplink.VODImport) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, r := range reqs {
		switch {
		case r.Delete:
			if err := v.pipe.Remove(r.Ref); err != nil {
				v.a.log.Warn("vod: library file not deleted", "file", r.Ref, "err", err)
			} else {
				v.a.log.Info("vod: library file deleted", "file", r.Ref)
			}
		case r.Check:
			v.a.vod.node.CheckFile(r.Ref)
		case r.Forget:
			if im := v.m[r.Ref]; im != nil {
				if im.Job != "" && v.gone() != nil {
					continue // its job cannot be deleted now and would look like a Watch Folder's file; Main asks again
				}
				if im.cancel != nil {
					im.cancel()
				}
				if j, ok := v.pipe.Job(im.Job); im.File != "" && (!ok || j.Stage.Final()) {
					os.Remove(im.File) // a source the import still reads stays
					os.RemoveAll(subsDir(im.File))
				}
				delete(v.m, r.Ref)
			}
		case r.Retry:
			im := v.m[r.Ref]
			if im == nil {
				continue
			}
			v.refresh(im)
			if im.State != impFailed {
				continue
			}
			if j, ok := v.pipe.Job(im.Job); ok && j.Stage == ingest.StageFailed {
				if err := v.pipe.Retry(im.Job); err == nil {
					im.State, im.Error = impQueued, ""
					continue
				}
			}
			im.Job, im.Error = "", ""
			v.start(im)
		default:
			if r.Ref == "" || v.m[r.Ref] != nil {
				continue // known: Main sends its requests again after a reconnect
			}
			im := &vodImp{Ref: r.Ref, Kind: r.Kind, URL: r.URL, Path: r.Path, Name: r.Name, Max: r.MaxBytes, Origin: r.Origin, Largest: r.Largest, Record: r.Record}
			v.m[r.Ref] = im
			v.start(im)
		}
	}
	v.save()
}

// start queues a request: a file of a Watch Folder at once, a URL after its
// download (v.mu held).
func (v *vodImporter) start(im *vodImp) {
	if im.Kind != ingest.KindMovie && im.Kind != ingest.KindSeries {
		im.State, im.Error = impFailed, "kind must be movie or series"
		return
	}
	if err := v.gone(); err != nil {
		im.State, im.Error = impFailed, err.Error()
		return
	}
	if im.Path != "" {
		if err := v.startPath(im); err != nil {
			im.State, im.Error = impFailed, err.Error()
			return
		}
		im.State, im.Error = impQueued, ""
		return
	}
	u, err := url.Parse(im.URL)
	if im.Record != nil {
		u, err = &url.URL{Scheme: "http", Host: "recording", Path: "/recording.ts"}, nil
	}
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		im.State, im.Error = impFailed, "the URL must be http or https"
		return
	}
	name := im.Name
	if name == "" {
		name = path.Base(u.Path)
	}
	name = strings.Trim(unsafeName.ReplaceAllString(name, "_"), "._")
	if name == "" {
		name = "file"
	}
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	im.File = filepath.Join(v.dir, strings.Trim(unsafeName.ReplaceAllString(im.Ref, "_"), "._")+"-"+name)
	im.State, im.Error, im.bytes = impDownloading, "", 0
	ctx, cancel := context.WithCancel(context.Background())
	im.cancel = cancel
	go v.download(ctx, im, im.URL, im.File)
}

// startPath queues a file of the server, or the first video file of a
// folder (Files lists them all: Main asks for the others with requests of
// their own) (v.mu held).
func (v *vodImporter) startPath(im *vodImp) error {
	p, err := v.watched(im.Path)
	if err != nil {
		return err
	}
	im.Job, im.Files = "", nil
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		kind := im.Kind
		if im.Largest {
			kind = ingest.KindMovie // the largest file only
		}
		files, err := ingest.FolderVideos(p, kind)
		if err != nil {
			return err
		}
		for _, f := range files {
			rel, err := filepath.Rel(p, f)
			if err != nil {
				return err
			}
			im.Files = append(im.Files, filepath.ToSlash(rel))
		}
		p = files[0]
	}
	j, added, err := v.pipe.Add(p, im.Kind)
	if err != nil {
		return err
	}
	if !added && j.Stage == ingest.StageFailed && v.pipe.Retry(j.ID) == nil {
		j.Stage = ingest.StageHash // asked again after it failed (a new request for the same file)
	}
	im.Job = j.ID
	return nil
}

// watched checks that p is under one of the Watch Folders.
func (v *vodImporter) watched(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("the path must be absolute")
	}
	p = filepath.Clean(p)
	if real, err := filepath.EvalSymlinks(p); err == nil { // a link may not lead out of the folders
		p = real
	}
	for _, f := range v.a.vod.node.ImportFolders() {
		root := filepath.Clean(f)
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
		if strings.HasPrefix(p, root+string(filepath.Separator)) {
			return p, nil
		}
	}
	return "", errors.New("the path is not in a Watch Folder of this server")
}

func (v *vodImporter) download(ctx context.Context, im *vodImp, src, dst string) {
	v.waitCatchup(ctx, im.Ref)
	var err error
	if im.Record != nil {
		err = v.keep(ctx, im, dst)
	} else {
		err = v.fetch(ctx, im, src, dst)
	}
	if err != nil {
		if gone := v.gone(); gone != nil {
			err = gone
		}
	}
	var subs []ingest.Subtitle
	if err == nil && im.Origin != 0 {
		subs, err = v.fetchSubs(ctx, im, src, subsDir(dst))
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.m[im.Ref] != im || ctx.Err() != nil { // forgotten meanwhile
		os.Remove(dst)
		os.RemoveAll(subsDir(dst))
		return
	}
	im.cancel = nil
	if err == nil {
		var j ingest.Job
		j, _, err = v.pipe.AddWithSubs(dst, im.Kind, subs)
		im.Job = j.ID
	}
	if err != nil {
		os.Remove(dst)
		os.RemoveAll(subsDir(dst))
		im.State, im.Error = impFailed, err.Error()
		v.a.log.Warn("vod: import download failed", "ref", im.Ref, "err", err)
	} else {
		im.State = impQueued
		v.a.log.Info("vod: import downloaded and queued", "ref", im.Ref, "job", im.Job)
	}
	v.save()
}

// waitCatchup holds a download while the disk it goes to is so full that
// catch-up is being deleted (one that runs already ends).
func (v *vodImporter) waitCatchup(ctx context.Context, ref string) {
	for said := false; ctx.Err() == nil && v.a.vod.node.CatchupFirst(); said = true {
		if !said {
			v.a.log.Warn("vod: import download waits: it would push catch-up recordings off the disk", "ref", ref)
		}
		select {
		case <-ctx.Done():
		case <-time.After(catchupWait):
		}
	}
}

// errNothingRecorded: the recording has nothing of the wanted time (any more).
var errNothingRecorded = errors.New("nothing of this time is recorded on the server")

// errPartDeleted: the start of the wanted time went with the oldest recordings.
var errPartDeleted = errors.New("the start of this time has been deleted from the recording")

// wholePart tells whether recs are the wanted part: what is recorded of it
// now still begins with it (the oldest recordings are deleted first, also
// while the copy waits for the disk), and no more than a tenth is missing
// (Main's rule too, keepGap). first is the oldest the recording has.
func wholePart(first int64, recs []record.Rec, from, to int64) error {
	if len(recs) == 0 {
		return errNothingRecorded
	} else if first > from {
		return errPartDeleted
	}
	var have int64
	for _, r := range recs {
		have += max(0, min(r.End(), to)-max(r.Start, from))
	}
	if missing := to - from - have; missing > (to-from)/10 {
		return fmt.Errorf("%d minutes of this time are not recorded", (missing+59_999)/60_000)
	}
	return nil
}

// keep copies a part of a recording to dst. The oldest recordings may be
// deleted meanwhile: then the copy fails rather than begin in the middle.
func (v *vodImporter) keep(ctx context.Context, im *vodImp, dst string) error {
	arch := v.a.recr().kept(im.Record.Channel, im.Record.Num)
	if arch == nil && im.Record.Channel != "" {
		arch = v.a.recr().kept("", im.Record.Num)
	}
	if arch == nil {
		return errNothingRecorded
	}
	recs, err := arch.Range(im.Record.From, im.Record.To)
	if err != nil {
		return err
	}
	first, _, _ := arch.Span() // after Range: deletions go on
	if im.Record.Partial {     // a planned recording: what there is of it
		if len(recs) == 0 {
			return errNothingRecorded
		}
	} else if err := wholePart(first, recs, im.Record.From, im.Record.To); err != nil {
		return err
	}
	var size int64
	for _, r := range recs {
		size += r.Size
	}
	if size == 0 {
		return errNothingRecorded
	}
	limit := im.Max
	if limit <= 0 {
		limit = maxDownload
	}
	if size > limit {
		return tooBig(size, limit)
	}
	if err := v.room(size); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	_, err = arch.Copy(&keepWriter{ctx: ctx, v: v, im: im, f: f}, recs)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case errors.Is(err, os.ErrNotExist):
		return errNothingRecorded
	case errors.Is(err, syscall.ENOSPC):
		return fmt.Errorf("%s: the disk is full", uplink.VODErrNoSpace)
	}
	return err
}

// keepWriter writes a copy, counts it for the report and ends with ctx.
type keepWriter struct {
	ctx     context.Context
	v       *vodImporter
	im      *vodImp
	f       *os.File
	checked int64
}

func (w *keepWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	if w.checked += int64(len(b)); w.checked >= downloadCheck { // the recordings go on filling the disk
		w.checked = 0
		if err := w.v.room(0); err != nil {
			return 0, err
		}
	}
	n, err := w.f.Write(b)
	w.v.mu.Lock()
	w.im.bytes += int64(n)
	w.v.mu.Unlock()
	return n, err
}

// fetch downloads src to dst; a URL on Main's link port goes with the link
// certificate, one on another LB's origin address with the relay's.
func (v *vodImporter) fetch(ctx context.Context, im *vodImp, src, dst string) error {
	c := v.client(src)
	if im.Origin != 0 {
		if c = v.a.vodClient(im.Origin); c == nil {
			return errors.New("no link identity yet for a copy from another server")
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: %s", resp.Status)
	}
	limit := im.Max // Main's setting (the admin's choice, also above the node's own)
	if limit <= 0 {
		limit = maxDownload
	}
	if resp.ContentLength > limit {
		return tooBig(resp.ContentLength, limit)
	}
	if err := v.room(resp.ContentLength); err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	buf := make([]byte, 256<<10)
	var werr error
	var got, checked int64
	stall := time.AfterFunc(downloadStall, func() { resp.Body.Close() }) // no data for a while: give up
	defer stall.Stop()
	for {
		n, rerr := resp.Body.Read(buf)
		stall.Reset(downloadStall)
		if n > 0 {
			if got += int64(n); got > limit {
				werr = tooBig(got, limit)
				break
			}
			if _, werr = f.Write(buf[:n]); werr != nil {
				if errors.Is(werr, syscall.ENOSPC) {
					werr = fmt.Errorf("%s: the disk is full", uplink.VODErrNoSpace)
				}
				break
			}
			if got-checked >= downloadCheck { // no length given, or the disk filled meanwhile
				checked = got
				if werr = v.room(0); werr != nil {
					break
				}
			}
			v.mu.Lock()
			im.bytes += int64(n)
			v.mu.Unlock()
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			werr = rerr
			break
		}
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// subsDir holds the subtitles that came with a downloaded source.
func subsDir(file string) string { return file + ".subs" }

// Subtitles of a copy from another server: at most maxSubs, each at most
// maxSubBytes.
const (
	maxSubs           = 64
	maxSubBytes int64 = 32 << 20
)

// fetchSubs takes the subtitles of a file copied from another server
// (src is its origin URL): vod.mp4 does not carry them (they were
// extracted from the first source), the origin lists them (vod.SubsList).
// An origin without the list (an older server, or a mirror that has not
// cached it) gives none; a listed subtitle that does not come fails the
// copy (it is tried again, from another origin).
func (v *vodImporter) fetchSubs(ctx context.Context, im *vodImp, src, dir string) ([]ingest.Subtitle, error) {
	c := v.a.vodClient(im.Origin)
	if c == nil {
		return nil, errors.New("no link identity yet for a copy from another server")
	}
	get := func(name string, limit int64) (io.ReadCloser, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src+"/"+name, nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, 0, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, resp.StatusCode, fmt.Errorf("%s: %s", name, resp.Status)
		}
		// no data for downloadStall: given up, as the file's download
		stall := time.AfterFunc(downloadStall, func() { resp.Body.Close() })
		return stallBody{r: io.LimitReader(resp.Body, limit+1), c: resp.Body, t: stall}, resp.StatusCode, nil
	}
	body, code, err := get(vod.SubsList, 1<<20)
	if code == http.StatusNotFound {
		v.a.log.Info("vod: the origin lists no subtitles of a copy", "ref", im.Ref)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list vod.SubList
	err = json.NewDecoder(body).Decode(&list)
	body.Close()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", vod.SubsList, err)
	}
	os.RemoveAll(dir) // a download cut off by a restart starts over
	var out []ingest.Subtitle
	for _, s := range list.Subtitles {
		if !s.Valid() {
			continue
		}
		if len(out) >= maxSubs {
			break
		}
		if len(out) == 0 {
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, err
			}
		}
		body, _, err := get(s.Name, maxSubBytes)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(body)
		body.Close()
		if err == nil && int64(len(b)) > maxSubBytes {
			err = fmt.Errorf("%s: larger than %d bytes", s.Name, maxSubBytes)
		}
		if err != nil {
			return nil, err
		}
		if err := v.room(int64(len(b))); err != nil {
			return nil, err
		}
		p := filepath.Join(dir, strconv.Itoa(len(out))+".vtt")
		if err := os.WriteFile(p, b, 0o640); err != nil {
			return nil, err
		}
		out = append(out, ingest.Subtitle{File: p, Language: s.Language, Codec: "webvtt", Forced: s.Forced})
	}
	return out, nil
}

// stallBody closes a response body that brings no data for downloadStall.
type stallBody struct {
	r io.Reader
	c io.Closer
	t *time.Timer
}

func (b stallBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.t.Reset(downloadStall)
	return n, err
}

func (b stallBody) Close() error {
	b.t.Stop()
	return b.c.Close()
}

func tooBig(size, limit int64) error {
	return fmt.Errorf("%s: %d bytes, the limit is %d", uplink.VODErrTooBig, size, limit)
}

// room checks that the download directory's disk has room for a file of
// size bytes (twice, and the headroom; size 0: only the headroom).
func (v *vodImporter) room(size int64) error {
	u, err := diskUsage(v.dir)
	if err != nil {
		return nil // not known here (another system): the write says it
	}
	need := int64(float64(u.Total) * place.Headroom)
	if size > 0 {
		need += 2 * size
	}
	if int64(u.Free) < need {
		return fmt.Errorf("%s: %d bytes free, %d needed", uplink.VODErrNoSpace, u.Free, need)
	}
	return nil
}

var importTransport = &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 15 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second, IdleConnTimeout: 90 * time.Second}

// client is the HTTP client for src: Main's link port with the link
// certificate (and only the link CA), anything else as it is.
func (v *vodImporter) client(src string) *http.Client {
	if l := v.a.lb; l != nil && l.id != nil && l.client.MainURL() != "" && strings.HasPrefix(src, strings.TrimRight(l.client.MainURL(), "/")+"/") {
		return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13,
			Certificates: []tls.Certificate{l.id.TLS}, RootCAs: l.id.CAs}, TLSHandshakeTimeout: 15 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second, DisableKeepAlives: true}}
	}
	return &http.Client{Transport: importTransport}
}

// refresh follows a queued request's job: failed, removed, or a duplicate
// (then the request names the file it duplicates) (v.mu held).
func (v *vodImporter) refresh(im *vodImp) {
	if im.State != impQueued || im.Job == "" {
		return
	}
	for range 8 {
		j, ok := v.pipe.Job(im.Job)
		if !ok {
			im.State, im.Error = impFailed, "the import job is gone"
			return
		}
		switch j.Stage {
		case ingest.StageFailed:
			im.State, im.Error = impFailed, j.Error
		case ingest.StageRemoved:
			im.State, im.Error = impFailed, "the file was deleted"
		case ingest.StageDuplicate:
			if j.DuplicateOf != "" {
				im.Job = j.DuplicateOf
				continue
			}
		}
		return
	}
}

// states is the requests for the report.
func (v *vodImporter) states() []uplink.VODImportState {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make([]uplink.VODImportState, 0, len(v.m))
	for _, im := range v.m {
		v.refresh(im)
		out = append(out, uplink.VODImportState{Ref: im.Ref, State: im.State, Job: im.Job, Bytes: im.bytes, Error: im.Error, Files: im.Files})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Ref < out[j].Ref })
	return out
}

func (v *vodImporter) close() {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, im := range v.m {
		if im.cancel != nil {
			im.cancel()
		}
	}
}

// vodImportMessage applies Main's import requests.
func (l *LB) vodImportMessage(m uplink.Message) {
	a := l.a
	if a.vod == nil || a.vod.imp == nil || len(m.VODImports) == 0 {
		return
	}
	a.vod.imp.handle(m.VODImports)
}

// vodWatchMessage applies what Main asks of the Watch Folders (protocol 28).
func (l *LB) vodWatchMessage(m uplink.Message) {
	if m.VODWatch == nil || l.a.vod == nil {
		return
	}
	if w := l.a.vod.node.Watch(); w != nil {
		w.Order(*m.VODWatch)
	}
}

// vodCopiesMessage takes Main's list of prepared copies (protocol 28).
func (l *LB) vodCopiesMessage(m uplink.Message) {
	if m.VODCopies == nil || l.a.vod == nil || l.a.vod.node.Copies() == nil {
		return
	}
	list := make([]prepared.Spec, 0, len(m.VODCopies.Copies))
	for _, c := range m.VODCopies.Copies {
		list = append(list, prepared.Spec{File: c.File, Key: c.Key, Video: c.Video, Audio: c.Audio, Tracks: c.Tracks, Have: c.Have})
	}
	l.a.vod.node.Copies().Set(list)
}

// maxCopyStates is how many copies that are not ready one report names.
const maxCopyStates = 200

// vodStatus is the VOD part of the report beyond alarms and ready files.
func (a *Agent) vodStatus() *uplink.VODStatus {
	n := a.vod.node
	st := n.Status(maxQueue)
	out := &uplink.VODStatus{Library: st.Library, Cache: st.Cache, NoFFmpeg: st.NoFFmpeg, PinsTooBig: st.PinsTooBig,
		Moves: a.vod.imp != nil, Checks: st.Library, Faults: st.Faults, FaultsMore: st.FaultsMore, LibraryGone: st.LibraryGone, CatchupFirst: n.CatchupFirst(), Checked: st.Checked}
	if dir := n.LibraryDir(); dir != "" && !st.LibraryGone { // else it is the system disk's room
		if u, err := record.DiskUsage(dir); err == nil {
			out.Capacity, out.Free = int64(u.Total), int64(u.Free)
		}
	}
	for _, j := range st.Queue {
		out.Queue = append(out.Queue, uplink.VODJob{ID: j.ID, Name: j.Name, Kind: j.Kind, Stage: string(j.Stage), Running: j.Running,
			Error: j.Error, DuplicateOf: j.DuplicateOf})
	}
	if a.vod.imp != nil {
		out.Imports = a.vod.imp.states()
	}
	if w := n.Watch(); w != nil {
		out.Watch = w.Report()
	}
	if c := n.Copies(); c != nil {
		out.Copies = &uplink.VODCopyReport{}
		out.Copies.Used, out.Copies.Limit = c.Usage()
		for _, s := range c.States(maxCopyStates) {
			out.Copies.States = append(out.Copies.States, uplink.VODCopyState{File: s.File, Key: s.Key, State: s.State, Percent: s.Percent,
				Size: s.Size, DurationMS: s.DurationMS, Error: s.Error})
		}
	}
	return out
}

// serveVODLineLogin: GET /movie/<user>/<pass>/<n>.<ext> and
// /series/<user>/<pass>/<n>.<ext>: refused as every line login (K-251).
func (a *Agent) serveVODLineLogin(w http.ResponseWriter, r *http.Request) {
	if a.lb == nil || a.vod == nil {
		http.NotFound(w, r)
		return
	}
	a.lb.refuseLineLogin(w)
}
