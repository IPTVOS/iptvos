package ffsrc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Graphics cards. The agent finds out what the server can do by doing it: a
// short real encode per card and codec with the arguments a channel gets
// (Profile.testArgs). What FFmpeg lists is not enough: the encoder is in the
// build on every server, the card and its driver are not.
//
// A conversion goes down a ladder and never ends its source: the card, then
// the processor if the server has room, then the channel is passed on as it
// is. Each step down is told (Job notes), so a channel is never black
// without a reason.

// A Card is one way of encoding on the server's graphics card.
type Card struct {
	Kind   string   // EncNVENC, EncQSV or EncVAAPI
	Name   string   // the card ("": not known)
	Driver string   // its driver and version
	Codecs []string // "h264", "hevc": what the test encode made
	// Max is how many encodes the driver takes at once (0: no limit found).
	Max int
	// Why: it cannot be used, because … ("": it can).
	Why string
	// InUse: this agent's encodes on it now. Sessions and Load: what the
	// driver says of all programs (-1: it does not say).
	InUse, Sessions, Load int
}

// card is a Card with what the runner needs to use it.
type card struct {
	Card
	device   string    // VA-API: the render node
	failedAt time.Time // an encode on it failed: left alone for cardRest
}

// Limits keep conversion from harming the channels that are only passed on.
type Limits struct {
	Channels int // conversions at once (0: as many as the rest allows)
	CPU      int // percent of the processor all conversions may take (0: DefaultCPULimit)
}

// DefaultCPULimit: above this share no further conversion starts on the
// processor.
const DefaultCPULimit = 80

const (
	testTimeout = 15 * time.Second
	// sessionTries: so many encodes are started at once to find the driver's
	// limit (consumer cards of NVIDIA allow fewer).
	sessionTries = 10
	// cardRest: a card whose encode failed is tried again after this.
	cardRest = 5 * time.Minute
	// triedLong: an encode that ran this long before it failed is started
	// once more; one that fails sooner would fail again.
	triedLong = time.Minute
	statEvery = 10 * time.Second
)

// Notes of a conversion: why it does not run as its profile says.
const (
	NoteNoCard     = "no_card"     // the profile wants a card, the server has none that can: the processor converts
	NoteCardFull   = "card_full"   // every session of the card is taken: the processor converts
	NoteCardFailed = "card_failed" // the card's encoder failed: the processor converts
	NoteLimit      = "limit"       // the server's limit is reached: passed on as it is
	NoteFailed     = "failed"      // the conversion failed: passed on as it is
)

// hardware is the runner's knowledge of the server's cards and of the
// conversions that run.
type hardware struct {
	mu       sync.Mutex
	started  bool
	done     chan struct{}
	cards    []*card
	ffmpeg   string // "" it runs; else why no card can be used at all
	jobs     map[*conv]struct{}
	limits   Limits
	sampled  time.Time
	cpu      float64   // percent of the processor the conversions took at the last sample
	statAt   time.Time // the driver was last asked
	statBusy bool
}

// conv is one running conversion.
type conv struct {
	channel string
	enc     string // "" passed on as it is
	card    *card
	note    string
	detail  string
	pid     int
	ticks   uint64 // processor time of pid at the last sample
	at      time.Time
	cpu     float64 // percent of the processor (all cores)
}

// JobState is a channel's conversion as the report shows it.
type JobState struct {
	Encoder string  // EncCPU, a card's kind, or "" (passed on as it is)
	Note    string  // why it is not what the profile says ("": it is)
	Detail  string  // FFmpeg's last line, for NoteCardFailed and NoteFailed
	CPU     float64 // percent of the processor (all cores)
}

// SetLimits takes the server's limits.
func (r *Runner) SetLimits(l Limits) {
	r.hw.mu.Lock()
	r.hw.limits = l
	r.hw.mu.Unlock()
}

// Detect finds the cards once, in the background; a conversion that starts
// before it is done runs on the processor.
func (r *Runner) Detect() {
	h := &r.hw
	h.mu.Lock()
	if h.started {
		h.mu.Unlock()
		return
	}
	h.started, h.done = true, make(chan struct{})
	h.mu.Unlock()
	go func() {
		defer close(h.done)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cards, why := r.detect(ctx)
		h.mu.Lock()
		h.cards, h.ffmpeg = cards, why
		h.mu.Unlock()
		for _, c := range cards {
			r.Log.Info("graphics card", "kind", c.Kind, "card", c.Name, "driver", c.Driver, "codecs", strings.Join(c.Codecs, ","), "sessions", c.Max, "unusable", c.Why)
		}
	}()
}

// Detected waits for Detect's end (tests).
func (r *Runner) Detected(ctx context.Context) {
	r.Detect()
	select {
	case <-r.hw.done:
	case <-ctx.Done():
	}
}

// glob lists the device files of pattern under the runner's device root.
func (r *Runner) glob(pattern string) []string {
	m, _ := filepath.Glob(filepath.Join(r.devRoot, pattern))
	slices.Sort(m)
	return m
}

// run runs a short program and returns its output and the last line of its
// error output.
func (r *Runner) run(ctx context.Context, d time.Duration, name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var errs tail
	cmd.Stderr = &errs
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		return "", "it took longer than " + d.String(), err
	}
	return string(out), errs.String(), err
}

// detect looks for the cards. A server without a device file of a card has
// none of that kind and nothing is said about it.
func (r *Runner) detect(ctx context.Context) ([]*card, string) {
	nvidia, dri := r.glob("dev/nvidia[0-9]*"), r.glob("dev/dri/renderD*")
	if len(nvidia) == 0 && len(dri) == 0 {
		return nil, ""
	}
	list, _, err := r.run(ctx, testTimeout, r.FFmpeg, "-hide_banner", "-encoders")
	noFFmpeg := ""
	if err != nil {
		noFFmpeg = "FFmpeg does not run on this server"
	}
	has := func(name string) bool {
		for _, f := range strings.Fields(list) {
			if f == name {
				return true
			}
		}
		return false
	}
	var cards []*card
	try := func(kind, device string) *card {
		c := &card{Card: Card{Kind: kind, Sessions: -1, Load: -1}, device: device}
		if noFFmpeg != "" {
			c.Why = noFFmpeg
			return c
		}
		missing := 0
		for _, codec := range []string{"h264", "hevc"} {
			name := encoderName(kind, codec)
			if !has(name) {
				missing++
				if c.Why == "" {
					c.Why = "this server's FFmpeg is built without the encoder " + name
				}
				continue
			}
			p := Profile{Codec: codec, MaxKbps: 2000}
			if _, why, err := r.run(ctx, testTimeout, r.FFmpeg, p.testArgs(kind, device)...); err != nil {
				if why == "" {
					why = err.Error()
				}
				if c.Why == "" || missing > 0 {
					c.Why = "the test encode failed: " + short(redact(why))
				}
				continue
			}
			c.Codecs = append(c.Codecs, codec)
		}
		if len(c.Codecs) > 0 {
			c.Why = ""
		}
		return c
	}
	if len(nvidia) > 0 {
		c := try(EncNVENC, "")
		c.Name, c.Driver = r.nvidiaInfo(ctx)
		if len(c.Codecs) > 0 {
			c.Max = r.sessionLimit(ctx, c.Codecs[0])
		}
		cards = append(cards, c)
	}
	for _, kind := range []string{EncQSV, EncVAAPI} {
		var best *card
		for _, node := range dri {
			vendor, driver := r.driInfo(node)
			if driver == "nvidia" || kind == EncQSV && vendor != "8086" {
				continue // NVIDIA's own encoder above; Quick Sync is Intel's
			}
			c := try(kind, node)
			c.Name, c.Driver = vendorName(vendor), driver
			if best == nil || len(c.Codecs) > len(best.Codecs) {
				best = c
			}
			if len(c.Codecs) == 2 {
				break
			}
		}
		if best != nil {
			cards = append(cards, best)
		}
	}
	return cards, noFFmpeg
}

// short keeps an error line to what a table cell shows.
func short(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return strings.ToValidUTF8(s, "")
}

// sessionLimit starts sessionTries encodes at once, each two seconds long,
// and counts those the driver took. All of them: no limit was found.
func (r *Runner) sessionLimit(ctx context.Context, codec string) int {
	p := Profile{Codec: codec, MaxKbps: 500}
	args := append([]string{"-hide_banner", "-nostats", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=10", "-t", "2"}, p.videoArgs(EncNVENC)...)
	args = append(args, "-an", "-f", "null", "-")
	var wg sync.WaitGroup
	var mu sync.Mutex
	good := 0
	for range sessionTries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := r.run(ctx, testTimeout, r.FFmpeg, args...); err == nil {
				mu.Lock()
				good++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if good == sessionTries || good == 0 {
		return 0
	}
	return good
}

// nvidiaInfo asks the driver's own tool for the card and the driver.
func (r *Runner) nvidiaInfo(ctx context.Context) (name, driver string) {
	out, _, err := r.run(ctx, 5*time.Second, r.nvidiaSMI, "--query-gpu=name,driver_version", "--format=csv,noheader")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err != nil || lines[0] == "" {
		return "NVIDIA", ""
	}
	name, driver, _ = strings.Cut(lines[0], ",")
	name = short(name)
	if len(lines) > 1 {
		name = strconv.Itoa(len(lines)) + " × " + name
	}
	return name, "nvidia " + short(driver)
}

// nvidiaStat asks the driver how busy the card is: the highest load of its
// cards and all their encoder sessions.
func (r *Runner) nvidiaStat(ctx context.Context) (sessions, load int) {
	out, _, err := r.run(ctx, 5*time.Second, r.nvidiaSMI, "--query-gpu=encoder.stats.sessionCount,utilization.gpu", "--format=csv,noheader,nounits")
	if err != nil {
		return -1, -1
	}
	sessions, load = 0, 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		s, l, _ := strings.Cut(line, ",")
		n, err1 := strconv.Atoi(strings.TrimSpace(s))
		u, err2 := strconv.Atoi(strings.TrimSpace(l))
		if err1 != nil || err2 != nil {
			return -1, -1
		}
		sessions += n
		load = max(load, u)
	}
	return sessions, load
}

// driInfo reads a render node's vendor (PCI id, hex) and driver.
func (r *Runner) driInfo(node string) (vendor, driver string) {
	dev := filepath.Join(r.devRoot, "sys/class/drm", filepath.Base(node), "device")
	if b, err := os.ReadFile(filepath.Join(dev, "vendor")); err == nil {
		vendor = strings.TrimPrefix(strings.TrimSpace(string(b)), "0x")
	}
	if l, err := os.Readlink(filepath.Join(dev, "driver")); err == nil {
		driver = filepath.Base(l)
	}
	return vendor, driver
}

func vendorName(pci string) string {
	switch pci {
	case "8086":
		return "Intel"
	case "1002":
		return "AMD"
	case "10de":
		return "NVIDIA"
	}
	return ""
}

// admit decides how j starts: on a card, on the processor, or not at all
// (passed on as it is). It sets j's encoder and note.
func (r *Runner) admit(j *conv, p Profile) {
	r.sample(time.Now(), false)
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.jobs == nil {
		h.jobs = map[*conv]struct{}{}
	}
	h.jobs[j] = struct{}{}
	running := 0
	for o := range h.jobs {
		if o != j && o.enc != "" {
			running++
		}
	}
	if h.limits.Channels > 0 && running >= h.limits.Channels {
		j.enc, j.note = "", NoteLimit
		return
	}
	if p.Hardware != HardwareCPU {
		note := ""
		if p.Hardware == HardwareCard {
			note = NoteNoCard
		}
		for _, c := range h.cards {
			if !slices.Contains(c.Codecs, p.codec()) {
				continue
			}
			switch {
			case time.Since(c.failedAt) < cardRest:
				note = NoteCardFailed
			case c.Max > 0 && c.InUse >= c.Max:
				note = NoteCardFull
			default:
				c.InUse++
				j.enc, j.card, j.note = c.Kind, c, ""
				return
			}
		}
		j.note = note
	}
	h.onCPU(j)
}

// onCPU puts j on the processor if the server has room (h.mu is held).
func (h *hardware) onCPU(j *conv) {
	limit := h.limits.CPU
	if limit <= 0 {
		limit = DefaultCPULimit
	}
	if h.cpu >= float64(limit) {
		j.enc, j.note = "", NoteLimit
		return
	}
	j.enc = EncCPU
}

// failed takes j one step down after its FFmpeg failed with why, having run
// for ran.
func (r *Runner) failed(j *conv, why string, ran time.Duration) {
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	j.pid, j.cpu = 0, 0
	switch {
	case j.card != nil:
		j.card.InUse--
		j.card.failedAt = time.Now()
		r.Log.Warn("the graphics card failed: the processor converts the channel", "channel", j.channel, "card", j.card.Kind, "err", why)
		j.card, j.note, j.detail = nil, NoteCardFailed, why
		h.onCPU(j)
	case ran >= triedLong:
		r.Log.Warn("the conversion failed and starts again", "channel", j.channel, "err", why)
	default:
		r.Log.Warn("the conversion failed: the channel is passed on as it is", "channel", j.channel, "err", why)
		j.enc, j.note, j.detail = "", NoteFailed, why
	}
}

// leave ends j.
func (r *Runner) leave(j *conv) {
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if j.card != nil {
		j.card.InUse--
		j.card = nil
	}
	delete(h.jobs, j)
}

// runs notes j's FFmpeg (0: none runs).
func (r *Runner) runs(j *conv, pid int) {
	h := &r.hw
	h.mu.Lock()
	j.pid, j.ticks, j.at = pid, 0, time.Time{}
	h.mu.Unlock()
}

// sample measures what the conversions take of the processor; not more often
// than once a second unless force says so.
func (r *Runner) sample(now time.Time, force bool) {
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if !force && now.Sub(h.sampled) < time.Second {
		return
	}
	h.sampled = now
	cores := float64(runtime.NumCPU())
	total := 0.0
	for j := range h.jobs {
		if j.pid == 0 {
			j.cpu = 0
			continue
		}
		// a tick is 10 ms: a shorter time than this measures nothing
		if t, ok := r.cpuTicks(j.pid); ok && (j.at.IsZero() || now.Sub(j.at) >= 500*time.Millisecond) {
			if !j.at.IsZero() && t >= j.ticks {
				j.cpu = float64(t-j.ticks) / ticksPerSecond / now.Sub(j.at).Seconds() * 100 / cores
			}
			j.ticks, j.at = t, now
		}
		total += j.cpu
	}
	h.cpu = total
	for _, c := range h.cards {
		if c.Kind == EncNVENC && c.Why == "" && !h.statBusy && now.Sub(h.statAt) >= statEvery {
			h.statBusy, h.statAt = true, now
			go func() {
				s, l := r.nvidiaStat(context.Background())
				h.mu.Lock()
				c.Sessions, c.Load, h.statBusy = s, l, false
				h.mu.Unlock()
			}()
		}
	}
}

// ticksPerSecond is the unit of /proc/<pid>/stat's times (USER_HZ).
const ticksPerSecond = 100

// State is what the report says about conversion on this server.
type State struct {
	Cards    []Card
	Jobs     map[string]JobState // by channel
	Running  int                 // conversions that run (not those passed on)
	CPU      float64             // percent of the processor they take
	Limits   Limits
	Detected bool   // Detect is done
	FFmpeg   string // why no card can be used at all ("": nothing to say)
}

// State measures and returns it.
func (r *Runner) State(now time.Time) State {
	r.sample(now, true)
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	s := State{Jobs: map[string]JobState{}, CPU: h.cpu, Limits: h.limits, FFmpeg: h.ffmpeg}
	if h.done != nil {
		select {
		case <-h.done:
			s.Detected = true
		default:
		}
	}
	for _, c := range h.cards {
		s.Cards = append(s.Cards, c.Card)
	}
	for j := range h.jobs {
		if j.enc != "" {
			s.Running++
		}
		js, seen := s.Jobs[j.channel]
		if !seen || js.Encoder == "" { // a session beside the playing one: the one that converts counts
			js.Encoder, js.Note, js.Detail = j.enc, j.note, j.detail
		}
		js.CPU += j.cpu
		s.Jobs[j.channel] = js
	}
	return s
}

// logoFile writes a logo into the runtime directory, named by its content,
// and returns its path ("": it could not be written; the channel goes
// without).
func (r *Runner) logoFile(png []byte) string {
	dir := r.Dir
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256(png)
	path := filepath.Join(dir, "logo-"+hex.EncodeToString(sum[:8])+".png")
	if st, err := os.Stat(path); err == nil && st.Size() == int64(len(png)) {
		return path
	}
	tmp := path + ".new"
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(tmp, png, 0o600) != nil || os.Rename(tmp, path) != nil {
		r.Log.Warn("ffmpeg: the logo could not be written", "dir", dir)
		return ""
	}
	return path
}
