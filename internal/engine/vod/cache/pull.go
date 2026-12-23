package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Serve answers a viewer's request from an open file: Range requests
// (206, multiple ranges, 416), Accept-Ranges, Content-Length, a strong
// ETag, If-Range (a resumed download with the same ETag continues where it
// stopped; with another ETag it gets the whole new file), If-None-Match,
// HEAD. Nothing is transcoded.
func Serve(w http.ResponseWriter, r *http.Request, f io.ReadSeeker, m Meta) {
	h := w.Header()
	if m.ETag != "" {
		h.Set("ETag", m.ETag)
	}
	if m.ContentType != "" {
		h.Set("Content-Type", m.ContentType)
	}
	h.Set("Accept-Ranges", "bytes")
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "private, no-transform")
	}
	http.ServeContent(w, r, "", m.ModTime, f)
}

// Origin is a node that holds a file: its home node first, then mirrors.
type Origin struct {
	Name   string       // for logs and alarms (the node's id)
	URL    string       // base URL; the key is appended
	Client *http.Client // nil: ClientFor, else the Puller's
	ID     uint32       // the node's link id (for ClientFor)
}

func (p *Puller) client(o Origin) *http.Client {
	if o.Client != nil {
		return o.Client
	}
	if p.ClientFor != nil {
		if c := p.ClientFor(o); c != nil {
			return c
		}
	}
	return p.Client
}

// Headers for the "preparing" answer (a variant being made).
const (
	StateHeader = "X-VOD-State"
	Preparing   = "preparing"
)

// Alarm is raised when no origin can serve a file.
type Alarm struct {
	Key     string    `json:"key"`
	At      time.Time `json:"at"`
	Error   string    `json:"error"`
	Origins int       `json:"origins"`
}

// Puller serves files through the cache: a hit from disk; a miss is
// passed through to the first origin that has the file (404 or an error:
// the next one) while a background download fills the cache. When no
// origin can serve it the viewer gets 503 with Retry-After and an alarm
// goes out.
type Puller struct {
	Store  *Store
	Client *http.Client
	Log    *slog.Logger
	// RetryAfter is the Retry-After of a 503 in seconds (default 30).
	RetryAfter int
	// ClientFor picks the client per origin at request time (mutual TLS
	// with the current link certificate); nil or a nil answer: Client.
	ClientFor func(Origin) *http.Client
	// OnAlarm is called for every request no origin could serve.
	OnAlarm func(Alarm)
	// Fills is how many downloads run at once (default 2); Stall ends a
	// download that gets no data this long (default 30 s).
	Fills int
	Stall time.Duration

	once    sync.Once
	ctx     context.Context // ends the downloads (Close)
	stop    context.CancelFunc
	sem     chan struct{}
	mu      sync.Mutex
	filling map[string]bool
	wg      sync.WaitGroup
	alarms  atomic.Uint64
}

func (p *Puller) init() {
	p.once.Do(func() {
		n := p.Fills
		if n <= 0 {
			n = 2
		}
		p.sem = make(chan struct{}, n)
		p.filling = map[string]bool{}
		if p.Client == nil { // an origin that never answers must not hold a download slot
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.ResponseHeaderTimeout = 15 * time.Second
			p.Client = &http.Client{Transport: tr}
		}
		p.ctx, p.stop = context.WithCancel(context.Background())
		if p.Log == nil {
			p.Log = slog.Default()
		}
		if p.Stall <= 0 {
			p.Stall = 30 * time.Second
		}
	})
}

// Alarms counts the requests no origin could serve.
func (p *Puller) Alarms() uint64 { return p.alarms.Load() }

// Wait waits for running downloads (tests).
func (p *Puller) Wait() { p.init(); p.wg.Wait() }

// Close ends the running downloads (their partial files are removed) and
// waits for them.
func (p *Puller) Close() {
	p.init()
	p.mu.Lock()
	p.stop()
	p.mu.Unlock()
	p.wg.Wait()
}

// Want is what is known of a file before it is fetched (from Main): an
// ETag (a copy with another one is stale) and its content type.
type Want struct {
	ETag        string
	ContentType string
	// Quiet: Get raises no alarm when no origin has it (a fetch ahead of
	// something that may not exist, tried again later)
	Quiet bool
}

// ServeHTTP serves key: from the cache, or through the origins.
func (p *Puller) ServeHTTP(w http.ResponseWriter, r *http.Request, key string, origins []Origin, want Want) {
	p.init()
	if f, m, ok := p.Store.Open(key); ok {
		if want.ETag == "" || m.ETag == want.ETag {
			defer f.Close()
			Serve(w, r, f, m)
			return
		}
		f.Close()
		p.Store.Remove(key) // the file changed at the origin
	}
	if r.Method == http.MethodGet {
		p.fill(key, origins, want)
	}
	p.pass(w, r, key, origins, want)
}

// passHeaders are copied from an origin's answer.
var passHeaders = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "ETag", "Last-Modified", "Retry-After", StateHeader}

// pass forwards the viewer's request to the origins in order.
func (p *Puller) pass(w http.ResponseWriter, r *http.Request, key string, origins []Origin, want Want) {
	var errs []error
	for _, o := range origins {
		req, err := http.NewRequestWithContext(r.Context(), r.Method, o.URL+key, nil)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, h := range []string{"Range", "If-Range", "If-None-Match", "If-Modified-Since"} {
			if v := r.Header.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}
		resp, err := p.client(o).Do(req)
		if err != nil {
			if r.Context().Err() != nil {
				return // the viewer left
			}
			errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
			continue
		}
		et := resp.Header.Get("ETag")
		switch {
		case resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get(StateHeader) == Preparing:
			// a variant is being made at the home node: the device waits
		case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
			resp.Body.Close()
			errs = append(errs, fmt.Errorf("%s: %s", o.Name, resp.Status))
			continue
		case resp.StatusCode >= 500:
			resp.Body.Close()
			errs = append(errs, fmt.Errorf("%s: %s", o.Name, resp.Status))
			continue
		case want.ETag != "" && et != "" && et != want.ETag && resp.StatusCode < 300:
			resp.Body.Close()
			errs = append(errs, fmt.Errorf("%s: stale copy (ETag %s)", o.Name, et))
			continue
		}
		for _, h := range passHeaders {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		if want.ContentType != "" && w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", want.ContentType)
		}
		w.Header().Set("Cache-Control", "private, no-transform")
		w.WriteHeader(resp.StatusCode)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, resp.Body)
		}
		resp.Body.Close()
		return
	}
	p.unavailable(w, key, len(origins), errors.Join(errs...))
}

func (p *Puller) unavailable(w http.ResponseWriter, key string, n int, err error) {
	if err == nil {
		err = errors.New("no origin")
	}
	p.alarms.Add(1)
	p.Log.Error("vod: no node can serve the file", "key", key, "origins", n, "err", err)
	if p.OnAlarm != nil {
		p.OnAlarm(Alarm{Key: key, At: time.Now().UTC(), Error: err.Error(), Origins: n})
	}
	ra := p.RetryAfter
	if ra <= 0 {
		ra = 30
	}
	w.Header().Set("Retry-After", strconv.Itoa(ra))
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "file unavailable", http.StatusServiceUnavailable)
}

// fill downloads key into the cache in the background (once at a time per
// key).
func (p *Puller) fill(key string, origins []Origin, want Want) {
	p.mu.Lock()
	if p.ctx.Err() != nil || p.filling[key] || len(p.filling) >= cap(p.sem)*2 {
		p.mu.Unlock()
		return
	}
	p.filling[key] = true
	p.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.wg.Done()
		defer func() {
			p.mu.Lock()
			delete(p.filling, key)
			p.mu.Unlock()
		}()
		select {
		case p.sem <- struct{}{}:
		case <-p.ctx.Done():
			return
		}
		defer func() { <-p.sem }()
		if _, ok := p.Store.Has(key); ok {
			return
		}
		var errs []error
		for _, o := range origins {
			err := p.download(key, o, want)
			if err == nil || errors.Is(err, errPreparing) {
				return
			}
			errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
		}
		p.Log.Warn("vod cache: not filled", "key", key, "err", errors.Join(errs...))
	}()
}

var (
	errNotHere   = errors.New("not on this origin")
	errPreparing = errors.New("preparing")
)

// UnavailableError is a file Get could not bring from any origin.
type UnavailableError struct {
	Preparing bool // a variant is being made at the home node
	Err       error
}

func (e *UnavailableError) Error() string {
	if e.Preparing {
		return "preparing"
	}
	return "no origin has the file: " + e.Err.Error()
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// NotOnAnyOrigin reports whether err is Get's error when every origin
// answered that it does not have the key (none was away or failing).
func NotOnAnyOrigin(err error) bool {
	var ue *UnavailableError
	if !errors.As(err, &ue) || ue.Preparing {
		return false
	}
	j, ok := ue.Err.(interface{ Unwrap() []error })
	if !ok || len(j.Unwrap()) == 0 {
		return false
	}
	for _, e := range j.Unwrap() {
		if !errors.Is(e, errNotHere) {
			return false
		}
	}
	return true
}

// Get returns key from the cache, downloading it first when it is not
// there (for small files that are read whole, such as playlists). When no
// origin has it, the alarm goes out as in ServeHTTP.
func (p *Puller) Get(ctx context.Context, key string, origins []Origin, want Want) (*os.File, Meta, error) {
	p.init()
	if f, m, ok := p.Store.Open(key); ok {
		if want.ETag == "" || m.ETag == want.ETag {
			return f, m, nil
		}
		f.Close()
		p.Store.Remove(key)
	}
	var errs []error
	for _, o := range origins {
		if ctx.Err() != nil {
			return nil, Meta{}, ctx.Err()
		}
		err := p.download(key, o, want)
		if err == nil {
			if f, m, ok := p.Store.Open(key); ok {
				return f, m, nil
			}
			err = errors.New("evicted at once")
		}
		if errors.Is(err, errPreparing) {
			return nil, Meta{}, &UnavailableError{Preparing: true, Err: err}
		}
		errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
	}
	err := errors.Join(errs...)
	if err == nil {
		err = errors.New("no origin")
	}
	if want.Quiet {
		return nil, Meta{}, &UnavailableError{Err: err}
	}
	p.alarms.Add(1)
	if p.OnAlarm != nil {
		p.OnAlarm(Alarm{Key: key, At: time.Now().UTC(), Error: err.Error(), Origins: len(origins)})
	}
	return nil, Meta{}, &UnavailableError{Err: err}
}

func (p *Puller) download(key string, o Origin, want Want) error {
	ctx, cancel := context.WithCancel(p.ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL+key, nil)
	if err != nil {
		return err
	}
	resp, err := p.client(o).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		switch {
		case resp.StatusCode == http.StatusNotFound:
			return errNotHere
		case resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get(StateHeader) == Preparing:
			return errPreparing
		}
		return errors.New(resp.Status)
	}
	et := resp.Header.Get("ETag")
	if want.ETag != "" && et != want.ETag {
		return fmt.Errorf("stale copy (ETag %s)", et)
	}
	if resp.ContentLength < 0 {
		return errors.New("no Content-Length")
	}
	tmp, err := p.Store.TempFile()
	if err != nil {
		return err
	}
	// a download that gets no data for Stall ends
	timer := time.AfterFunc(p.Stall, cancel)
	n, err := io.Copy(tmp, &stallReader{r: resp.Body, t: timer, d: p.Stall})
	timer.Stop()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != resp.ContentLength {
		err = fmt.Errorf("got %d of %d bytes", n, resp.ContentLength)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return err
	}
	mod, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = want.ContentType
	}
	return p.Store.Put(tmp.Name(), Meta{Key: key, Size: n, ETag: et, ContentType: ct, ModTime: mod})
}

type stallReader struct {
	r io.Reader
	t *time.Timer
	d time.Duration
}

func (s *stallReader) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	if n > 0 {
		s.t.Reset(s.d)
	}
	return n, err
}
