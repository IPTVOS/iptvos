package uplink

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// Client is the LB's side of the link: it keeps the control stream open,
// hands Main's messages to OnMessage and sends a report every ReportEvery.
type Client struct {
	ID        *Identity
	OnMessage func(Message)
	// OnStream is called when a control stream is open, before its first
	// message (nil: nothing).
	OnStream    func()
	Report      func() Report
	ReportEvery time.Duration // default 5 s
	// Silence: a control stream without a message for this long is dead
	// and is opened again (default 4 × ReportEvery; Main pings every 5 s).
	Silence time.Duration
	Log     *slog.Logger

	http        *http.Client
	main        atomic.Pointer[string]             // Main's address: ID.MainURL until SetMainURL (#147)
	restream    atomic.Pointer[context.CancelFunc] // ends the control stream now
	lastContact atomic.Pointer[time.Time]          // keeps the monotonic reading: a clock step does not count
	cancelled   atomic.Bool
	once        sync.Once
	soon        chan struct{}             // ReportSoon
	up          atomic.Bool               // the control stream stands
	unheard     atomic.Pointer[time.Time] // when SourceProxy last waited in vain
}

func (c *Client) init() {
	c.once.Do(func() {
		if c.ReportEvery <= 0 {
			c.ReportEvery = 5 * time.Second
		}
		c.soon = make(chan struct{}, 1)
		if c.Silence <= 0 {
			c.Silence = 4 * c.ReportEvery
		}
		if c.Log == nil {
			c.Log = slog.Default()
		}
		tr := &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:   tls.VersionTLS13,
				Certificates: []tls.Certificate{c.ID.TLS},
				RootCAs:      c.ID.CAs, // Main's link CA only
			},
			ForceAttemptHTTP2: true,
		}
		c.http = &http.Client{Transport: tr}
		if c.main.Load() == nil {
			u := c.ID.MainURL
			c.main.Store(&u)
		}
	})
}

// MainURL is the address the link uses now (https://host:port).
func (c *Client) MainURL() string {
	c.init()
	return *c.main.Load()
}

// SetMainURL points the link at another Main (#147: Main moved) and ends
// the control stream, so the next one is opened there at once. The caller
// checked the address (VerifyMoved, ProbeMain) and wrote it to the identity.
func (c *Client) SetMainURL(u string) {
	c.init()
	c.main.Store(&u)
	if f := c.restream.Load(); f != nil {
		(*f)()
	}
}

func (c *Client) contact() { t := time.Now(); c.lastContact.Store(&t) }

// LastContact is the last message on the control stream; zero before the
// first. Only the control stream counts: an LB whose reports get through but
// whose stream does not would miss revocations and "cancel".
func (c *Client) LastContact() time.Time {
	if t := c.lastContact.Load(); t != nil {
		return *t
	}
	return time.Time{}
}

// Cancelled reports that Main cancelled this server.
func (c *Client) Cancelled() bool { return c.cancelled.Load() }

// Run keeps the link until ctx ends.
func (c *Client) Run(ctx context.Context) {
	c.init()
	go c.reports(ctx)
	backoff := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second}
	fails := 0
	for ctx.Err() == nil {
		start := time.Now()
		err := c.stream(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > 30*time.Second {
			fails = 0
		}
		d := backoff[min(fails, len(backoff)-1)]
		fails++
		c.Log.Warn("main link down", "err", err, "retry_in", d)
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
	}
}

func (c *Client) stream(ctx context.Context) error {
	// a silent stream is a dead one: pings come every few seconds
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.restream.Store(&cancel)
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, c.MainURL()+"/lb/v1/control", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("control: HTTP %d", resp.StatusCode)
	}
	c.up.Store(true)
	defer c.up.Store(false)
	if c.OnStream != nil {
		c.OnStream()
	}
	var mu sync.Mutex
	last, busy := time.Now(), false
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				mu.Lock()
				silent := !busy && time.Since(last) > c.Silence
				mu.Unlock()
				if silent {
					cancel()
					return
				}
			}
		}
	}()
	// bytes arriving count as contact: a long line (a channel list) takes a
	// while on a slow link
	sc := bufio.NewScanner(readFunc(func(b []byte) (int, error) {
		n, err := resp.Body.Read(b)
		if n > 0 {
			mu.Lock()
			last = time.Now()
			mu.Unlock()
		}
		return n, err
	}))
	sc.Buffer(make([]byte, 64*1024), 64<<20) // a long message (a channel list) can be large
	for sc.Scan() {
		mu.Lock()
		last, busy = time.Now(), true
		mu.Unlock()
		var m Message
		err := json.Unmarshal(sc.Bytes(), &m)
		if err != nil || m.Type != MsgMainMoved {
			// a Main that moved away (#147) only says where it went: that is
			// no contact, the bridge runs on until the new Main is reached
			c.contact()
		}
		if err == nil {
			if m.Type == MsgCancel {
				c.cancelled.Store(true)
			}
			if m.Type == MsgPing && m.Seq > 0 { // protocol 19: answer at once, Main measures the round trip
				go c.pong(sctx, m.Seq)
			}
			if m.Type != MsgPing && c.OnMessage != nil {
				c.OnMessage(m) // a slow handler (a big cache) does not count as silence
			}
		}
		mu.Lock()
		last, busy = time.Now(), false
		mu.Unlock()
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			c.Log.Error("control message over 64 MiB: Main must send smaller caches")
		}
		return err
	}
	return errors.New("control stream ended")
}

// pong answers Main's numbered ping (protocol 19, #156).
func (c *Client) pong(ctx context.Context, seq uint64) {
	body, _ := json.Marshal(Pong{Seq: seq})
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/pong", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
}

// ReportSoon sends the next report now instead of at the next interval:
// Main waits for an answer that is in it.
func (c *Client) ReportSoon() {
	c.init()
	select {
	case c.soon <- struct{}{}:
	default:
	}
}

func (c *Client) reports(ctx context.Context) {
	t := time.NewTicker(c.ReportEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.soon:
		}
		if c.Report == nil {
			continue
		}
		rep := c.Report()
		rep.LB, rep.At = c.ID.LB, time.Now()
		body, err := json.Marshal(rep)
		if err != nil {
			continue
		}
		// at least 1 s: a test's 100 ms interval timed out a report on a
		// loaded machine, and the next one had to connect anew (#75)
		rctx, cancel := context.WithTimeout(ctx, max(c.ReportEvery, time.Second))
		req, _ := http.NewRequestWithContext(rctx, http.MethodPost, c.MainURL()+"/lb/v1/report", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := c.http.Do(req)
		cancel()
		if err != nil {
			continue
		}
		resp.Body.Close()
	}
}

// readFunc is an io.Reader of a function.
type readFunc func([]byte) (int, error)

func (f readFunc) Read(b []byte) (int, error) { return f(b) }

// Slot asks Main for a provider connection, or gives one back
// (req.Release): protocol 14, #119. ErrSlotFull: every account of the
// provider is in use; another error: Main did not answer (the caller
// tries again later). The grant's URL carries credentials.
func (c *Client) Slot(ctx context.Context, req SlotRequest) (SlotGrant, error) {
	c.init()
	body, err := json.Marshal(req)
	if err != nil {
		return SlotGrant{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/slot", bytes.NewReader(body))
	if err != nil {
		return SlotGrant{}, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hr)
	if err != nil {
		return SlotGrant{}, errors.New("slot: main not reachable") // the error would name Main's URL only, but keep it plain
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case SlotFull:
		return SlotGrant{}, ErrSlotFull
	default:
		return SlotGrant{}, fmt.Errorf("slot: HTTP %d", resp.StatusCode)
	}
	if req.Release {
		return SlotGrant{}, nil
	}
	var g SlotGrant
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&g); err != nil || g.URL == "" {
		return SlotGrant{}, errors.New("slot: bad answer")
	}
	return g, nil
}

// SourceProxy asks Main for one more connection of one of a source's proxies
// with a limit. A start waits for it: Main has two seconds, once. While the
// link is down, and after an answer that did not come until Main is heard
// again, nobody waits.
func (c *Client) SourceProxy(ctx context.Context, ids []int64) (SourceProxyGrant, error) {
	c.init()
	var g SourceProxyGrant
	if t := c.unheard.Load(); !c.up.Load() || t != nil && !c.LastContact().After(*t) {
		return g, errors.New("source proxy: no link to main")
	}
	body, _ := json.Marshal(SourceProxyRequest{IDs: ids})
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/source-proxy", bytes.NewReader(body))
	if err != nil {
		return g, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hr)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			now := time.Now()
			c.unheard.Store(&now)
		}
		return g, errors.New("source proxy: main not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return g, fmt.Errorf("source proxy: HTTP %d", resp.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&g)
	return g, err
}

// VODSource asks Main for a remote title's source (protocol 26). ErrNoTitle:
// Main names none for this viewer; ErrSlotFull: every connection of the
// title's provider is in use. The source carries credentials: never
// logged, never in a report.
func (c *Client) VODSource(ctx context.Context, req VODSourceRequest) (VODSource, error) {
	c.init()
	var src VODSource
	body, err := json.Marshal(req)
	if err != nil {
		return src, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second) // Main waits a moment for a connection to come back
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/vod-source", bytes.NewReader(body))
	if err != nil {
		return src, err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hr)
	if err != nil {
		return src, errors.New("title source: main not reachable")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return src, ErrNoTitle
	case SlotFull:
		return src, ErrSlotFull
	default:
		return src, fmt.Errorf("title source: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&src); err != nil || src.URL == "" {
		return src, errors.New("title source: bad answer")
	}
	return src, nil
}

// ErrPictureRefused: Main did not take a picture (it no longer asks for it).
var ErrPictureRefused = errors.New("picture refused")

// Picture sends Main the newest live picture of a channel (a JPEG), which
// Main asked for (MsgPictures).
func (c *Client) Picture(ctx context.Context, channel string, jpeg []byte) error {
	c.init()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/picture?channel="+url.QueryEscape(channel), bytes.NewReader(jpeg))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "image/jpeg")
	resp, err := c.http.Do(hr)
	if err != nil {
		return errors.New("picture: main not reachable")
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("%w: HTTP %d", ErrPictureRefused, resp.StatusCode)
	}
	return nil
}

// ReachCheck sends Main what this server saw of the play addresses it was
// asked to look at (MsgReachCheck).
func (c *Client) ReachCheck(ctx context.Context, ans ReachCheckAnswer) error {
	c.init()
	body, err := json.Marshal(ans)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/reach-check", bytes.NewReader(body))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hr)
	if err != nil {
		return errors.New("reach check: main not reachable")
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("reach check: HTTP %d", resp.StatusCode)
	}
	return nil
}

// Logs sends Main the log lines it asked for (MsgLogs).
func (c *Client) Logs(ctx context.Context, ans LogsAnswer) error {
	c.init()
	body, err := json.Marshal(ans)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.MainURL()+"/lb/v1/logs", bytes.NewReader(body))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(hr)
	if err != nil {
		return errors.New("logs: main not reachable")
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("logs: HTTP %d", resp.StatusCode)
	}
	return nil
}
