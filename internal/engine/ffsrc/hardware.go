package ffsrc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	failedAt time.Time // it rests for cardRest from then on
	// fails: the channels whose encode on it failed. Each of them leaves it
	// alone for cardRest.
	fails   map[string]cardFail
	testing bool // the test encode after a failure runs
}

// cardFail is a channel's failure on a card.
type cardFail struct {
	at      time.Time
	profile Profile // without its logo: two channels of one profile may fail for the profile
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
	// cardRest: a card that rests is tried again after this.
	cardRest = 5 * time.Minute
	// failWindow: two channels of different profiles that fail on a card
	// within this time show that it is the card.
	failWindow = 2 * time.Minute
	// measuredAfter: FFmpeg ran so long: what it takes of the processor is
	// what was measured, not the estimate. learnAfter: and it is what the
	// next conversion of this kind is estimated as.
	measuredAfter = 5 * time.Second
	learnAfter    = 10 * time.Second
	// DefaultOverFor: the conversions take more than the limit for so long:
	// one of them is passed on.
	DefaultOverFor = 30 * time.Second
	// DefaultCardWait: a conversion that starts while the cards are looked
	// for waits so long for the answer at most.
	DefaultCardWait = 8 * time.Second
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
	none     bool // the look found no card's device file
	cards    []*card
	ffmpeg   string // "" it runs; else why no card can be used at all
	jobs     map[*conv]struct{}
	limits   Limits
	sampled  time.Time
	cpu      float64   // percent of the processor the conversions took at the last sample
	statAt   time.Time // the driver was last asked
	statBusy bool
	seq      uint64
	// learnt: what a conversion was measured to take, by Profile.learntKey.
	learnt map[string]float64
	overAt time.Time // the conversions take more than the limit since then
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
	codec   string
	seq     uint64    // the order the conversions were admitted in
	began   time.Time // pid started
	stop    func()    // ends pid
	key     string    // of hardware.learnt
	est     float64   // percent of the processor it counts as until it is measured
	// measured: cpu is of a time after measuredAfter, not of none or of the
	// quiet beginning
	measured bool
	// variant: a card's short copy of the channel (StartVariant), no channel's
	// own conversion. It gives way to those.
	variant bool
	// extra: a lower quality beside a channel (rung.go). It gives way to the
	// conversion a channel needs to be as its profile says.
	extra bool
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

// Detect finds the cards once, in the background; again when a card's device
// file comes up later (a driver that loads after the agent started). A
// conversion that starts meanwhile waits for the answer (awaitCards).
//
// The cards that can be used are kept in the runtime directory: an agent that
// starts again (an update) on the same FFmpeg, cards and drivers knows them at
// once and delays no channel. What could not be used is looked at again
// beside that, and a card that rested too.
func (r *Runner) Detect() {
	h := &r.hw
	h.mu.Lock()
	if h.started && (!h.none || !r.cardDevice()) {
		h.mu.Unlock()
		return
	}
	done := make(chan struct{})
	h.started, h.none, h.done = true, false, done
	h.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		none := !r.cardDevice()
		key := r.cardsKey()
		kept := r.knownCards(key)
		if len(kept) > 0 {
			h.mu.Lock()
			h.cards = kept
			h.mu.Unlock()
			close(done)
		}
		found, why := r.detect(ctx, kept)
		cards := append(slices.Clone(kept), found...)
		order := []string{EncNVENC, EncQSV, EncVAAPI}
		slices.SortStableFunc(cards, func(a, b *card) int { return slices.Index(order, a.Kind) - slices.Index(order, b.Kind) })
		r.keepCards(key, cards)
		for _, c := range cards {
			r.Log.Info("graphics card", "kind", c.Kind, "card", c.Name, "driver", c.Driver, "codecs", strings.Join(c.Codecs, ","), "sessions", c.Max, "unusable", c.Why, "known", slices.Contains(kept, c))
		}
		h.mu.Lock()
		h.cards, h.ffmpeg, h.none = cards, why, none && len(cards) == 0
		h.mu.Unlock()
		if len(kept) == 0 {
			close(done)
		}
	}()
}

// cardDevice tells whether the server has a graphics card's device file.
func (r *Runner) cardDevice() bool {
	return len(r.glob("dev/nvidia[0-9]*")) > 0 || len(r.glob("dev/dri/renderD*")) > 0
}

// looked is closed when the look that runs, or ran last, is done.
func (r *Runner) looked() chan struct{} {
	r.Detect()
	r.hw.mu.Lock()
	defer r.hw.mu.Unlock()
	return r.hw.done
}

// awaitCards waits until the cards are known, on a server that has a card's
// device file and for DefaultCardWait at most: a channel that started on the
// processor meanwhile would stay there.
func (r *Runner) awaitCards(ctx context.Context, p Profile) {
	if p.Hardware == HardwareCPU {
		return
	}
	done := r.looked()
	select {
	case <-done:
		return
	default:
	}
	if !r.cardDevice() {
		return
	}
	wait := time.NewTimer(r.cardWait)
	defer wait.Stop()
	select {
	case <-done:
	case <-wait.C:
		r.Log.Warn("the graphics cards are still looked for: the channel starts without waiting longer", "waited", r.cardWait.String())
	case <-ctx.Done():
	}
}

// cardsFile is where the answer of Detect is kept ("": nowhere).
func (r *Runner) cardsFile() string {
	if r.Dir == "" {
		return ""
	}
	return filepath.Join(r.Dir, "cards.json")
}

// cardsKey says what the answer of Detect depends on: FFmpeg's file, the
// kernel, the cards' device files and their drivers.
func (r *Runner) cardsKey() string {
	var b strings.Builder
	if path, err := exec.LookPath(r.FFmpeg); err == nil {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if st, err := os.Stat(path); err == nil {
			fmt.Fprintln(&b, path, st.Size(), st.ModTime().UnixNano())
		}
	}
	for _, f := range []string{"proc/sys/kernel/osrelease", "proc/driver/nvidia/version", "sys/module/i915/srcversion", "sys/module/xe/srcversion", "sys/module/amdgpu/srcversion"} {
		c, _ := os.ReadFile(filepath.Join(r.devRoot, f))
		fmt.Fprintln(&b, f, string(c))
	}
	fmt.Fprintln(&b, r.glob("dev/nvidia[0-9]*"))
	for _, node := range r.glob("dev/dri/renderD*") {
		vendor, driver := r.driInfo(node)
		fmt.Fprintln(&b, node, vendor, driver)
	}
	for _, dir := range r.glob("usr/lib/*/dri") { // VA-API's drivers: installing one changes the directory's time
		if st, err := os.Stat(dir); err == nil {
			fmt.Fprintln(&b, dir, st.ModTime().UnixNano())
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// keptCards is the file's content.
type keptCards struct {
	Key   string     `json:"key"`
	Cards []keptCard `json:"cards"`
}

type keptCard struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Driver string   `json:"driver"`
	Codecs []string `json:"codecs"`
	Max    int      `json:"max"`
	Device string   `json:"device"`
}

// knownCards reads the kept cards, if they were found under key (else none).
func (r *Runner) knownCards(key string) []*card {
	f := r.cardsFile()
	if f == "" {
		return nil
	}
	b, err := os.ReadFile(f)
	var k keptCards
	if err != nil || json.Unmarshal(b, &k) != nil || k.Key != key {
		return nil
	}
	var cards []*card
	for _, c := range k.Cards {
		if !slices.Contains([]string{EncNVENC, EncQSV, EncVAAPI}, c.Kind) || len(c.Codecs) == 0 {
			return nil
		}
		cards = append(cards, &card{Card: Card{Kind: c.Kind, Name: c.Name, Driver: c.Driver, Codecs: c.Codecs, Max: c.Max, Sessions: -1, Load: -1}, device: c.Device})
	}
	return cards
}

// keepCards writes down the cards that can be used.
func (r *Runner) keepCards(key string, cards []*card) {
	f := r.cardsFile()
	if f == "" {
		return
	}
	k := keptCards{Key: key}
	for _, c := range cards {
		if len(c.Codecs) > 0 {
			k.Cards = append(k.Cards, keptCard{Kind: c.Kind, Name: c.Name, Driver: c.Driver, Codecs: c.Codecs, Max: c.Max, Device: c.device})
		}
	}
	if len(k.Cards) == 0 {
		_ = os.Remove(f)
		return
	}
	b, err := json.Marshal(k)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return
	}
	tmp := f + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, f)
	}
}

// forgetCards removes the kept answer.
func (r *Runner) forgetCards() {
	if f := r.cardsFile(); f != "" {
		_ = os.Remove(f)
	}
}

// Detected waits for Detect's end (tests).
func (r *Runner) Detected(ctx context.Context) {
	select {
	case <-r.looked():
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

// detect looks for the cards of other kinds than those known. A server
// without a device file of a card has none of that kind and nothing is said
// about it.
func (r *Runner) detect(ctx context.Context, known []*card) ([]*card, string) {
	nvidia, dri := r.glob("dev/nvidia[0-9]*"), r.glob("dev/dri/renderD*")
	skip := map[string]bool{}
	for _, c := range known {
		skip[c.Kind] = true
	}
	if skip[EncNVENC] {
		nvidia = nil
	}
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
		if skip[kind] {
			continue
		}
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

// coreCount is how many processors the agent and its FFmpeg may use: the
// server's, or fewer when its container has a quota (Go reads the cgroup).
func (r *Runner) coreCount() float64 {
	if r.cores > 0 {
		return r.cores
	}
	return float64(min(runtime.NumCPU(), runtime.GOMAXPROCS(0)))
}

// estimate is the share of the processor (percent of cores) a conversion of
// p on enc is taken to need until it is measured: from the size of the
// picture, its frames and the codec. 1080p25 H.264 is taken as one and a half
// cores; a card leaves the processor the decoding and the filters.
func (p Profile) estimate(enc string, cores float64) float64 {
	h, fps := orDefault(p.Height, 1080), orDefault(p.FPS, 25)
	c := float64(h*h*fps) / (1080 * 1080 * 25)
	switch {
	case enc != EncCPU:
		c *= 0.4
	case p.codec() == "hevc":
		c *= 4
	default:
		c *= 1.5
	}
	return min(100, max(c, 0.1)/cores*100)
}

// learntKey names what a measurement is good for: the same picture made the
// same way.
func (p Profile) learntKey(enc string) string {
	return fmt.Sprint(enc, " ", p.codec(), " ", p.Height, " ", p.FPS, " ", p.Quality, " ", p.Deinterlace)
}

// reserve sets what j is counted as until it is measured (h.mu is held).
func (h *hardware) reserve(j *conv, p Profile, cores float64) {
	j.key = p.learntKey(j.enc)
	if v, ok := h.learnt[j.key]; ok {
		j.est = v
	} else {
		j.est = p.estimate(j.enc, cores)
	}
}

// load is what j counts for in the processor's share: what it was measured
// to take once that was measured after measuredAfter, its estimate before (a
// conversion that starts takes little at first).
func (j *conv) load() float64 {
	switch {
	case j.enc == "":
		return 0
	case j.measured:
		return j.cpu
	}
	return max(j.est, j.cpu)
}

// others is the load of every channel but channel and how many of them are
// converted (h.mu is held). A channel counts once: the session that ends and
// the one that takes its place are one conversion. A lower quality has a name
// of its own and counts as another one; not without extras. The variants of
// cards do not count: they end within seconds, and go first when there is too
// much.
func (h *hardware) others(channel string, extras bool) (load float64, n int) {
	by := map[string]float64{}
	for o := range h.jobs {
		if o.channel == channel || o.enc == "" || o.variant || o.extra && !extras {
			continue
		}
		by[o.channel] = max(by[o.channel], o.load())
	}
	for _, v := range by {
		load += v
	}
	return load, len(by)
}

// admitVariant takes j, a card's variant of a channel, when it fits into the
// limits beside every conversion and every other variant; unlike a channel's
// conversion it does not start alone when its estimate is above the limit.
func (r *Runner) admitVariant(j *conv, p Profile) bool {
	r.sample(time.Now(), false)
	cores := r.coreCount()
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	load, n := h.others("", true)
	for o := range h.jobs {
		if o.variant {
			load, n = load+o.load(), n+1
		}
	}
	limit := float64(h.limits.CPU)
	if limit <= 0 {
		limit = DefaultCPULimit
	}
	j.enc, j.variant = EncCPU, true
	j.key = "variant " + p.learntKey(EncCPU) // its encoder is set for speed: measured on its own
	var known bool
	if j.est, known = h.learnt[j.key]; !known {
		j.est = p.estimate(EncCPU, cores)
	}
	if h.limits.Channels > 0 && n >= h.limits.Channels || load+j.est > limit {
		return false
	}
	if h.jobs == nil {
		h.jobs = map[*conv]struct{}{}
	}
	h.seq++
	j.seq, j.codec = h.seq, p.codec()
	h.jobs[j] = struct{}{}
	return true
}

// sessions is how many other channels encode on c (h.mu is held).
func (h *hardware) sessions(c *card, channel string, extras bool) int {
	seen := map[string]bool{}
	for o := range h.jobs {
		if o.card == c && o.channel != channel && (extras || !o.extra) {
			seen[o.channel] = true
		}
	}
	return len(seen)
}

// admit decides how j starts: on a card, on the processor, or not at all
// (passed on as it is). It sets j's encoder and note.
func (r *Runner) admit(j *conv, p Profile) {
	now := time.Now()
	r.sample(now, false)
	cores := r.coreCount()
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.jobs == nil {
		h.jobs = map[*conv]struct{}{}
	}
	h.seq++
	j.seq, j.codec = h.seq, p.codec()
	h.jobs[j] = struct{}{}
	enc, c, note := h.place(j, p, now, cores, true)
	if !j.extra && note != "" {
		// lower qualities of other channels make room, but only if that helps
		if e, k, n := h.place(j, p, now, cores, false); n == "" || enc == "" && e != "" {
			for (enc != e || c != k || note != n) && (k != nil && h.dropExtra(k) || h.dropExtra(nil)) {
				enc, c, note = h.place(j, p, now, cores, true)
			}
		}
	}
	j.enc, j.card, j.note, j.est = enc, c, note, 0
	if c != nil {
		c.InUse++
	}
	if enc != "" {
		h.reserve(j, p, cores)
	}
}

// place finds where j can run: on a card, on the processor or, with enc "",
// not at all; note says why it is not what the profile asks for. Without
// extras the lower qualities that run are left out of the count (h.mu is held).
func (h *hardware) place(j *conv, p Profile, now time.Time, cores float64, extras bool) (enc string, on *card, note string) {
	if _, running := h.others(j.channel, extras); h.limits.Channels > 0 && running >= h.limits.Channels {
		return "", nil, NoteLimit
	}
	if p.Hardware != HardwareCPU {
		if p.Hardware == HardwareCard {
			note = NoteNoCard
		}
		for _, c := range h.cards {
			if !slices.Contains(c.Codecs, j.codec) {
				continue
			}
			switch {
			case now.Sub(c.failedAt) < cardRest || now.Sub(c.fails[j.channel].at) < cardRest:
				note = NoteCardFailed
			case c.Max > 0 && h.sessions(c, j.channel, extras) >= c.Max:
				note = NoteCardFull
			default:
				return c.Kind, c, ""
			}
		}
	}
	if !h.fits(j, p, cores, extras) {
		return "", nil, NoteLimit
	}
	return EncCPU, nil, note
}

// fits tells whether the processor has room for j beside the conversions that
// run (h.mu is held). A conversion that would be alone starts: only measuring
// shows what it takes.
func (h *hardware) fits(j *conv, p Profile, cores float64, extras bool) bool {
	was := j.enc
	j.enc = EncCPU
	h.reserve(j, p, cores)
	j.enc = was
	load, _ := h.others(j.channel, extras)
	limit := h.cpuLimit()
	return load < limit && (load == 0 || load+j.est <= limit)
}

func (h *hardware) cpuLimit() float64 {
	if h.limits.CPU <= 0 {
		return DefaultCPULimit
	}
	return float64(h.limits.CPU)
}

// dropExtra ends the lower quality that started last, on card c if one is
// given; false: there is none (h.mu is held).
func (h *hardware) dropExtra(c *card) bool {
	var last *conv
	for j := range h.jobs {
		if j.extra && j.enc != "" && (c == nil || j.card == c) && (last == nil || j.seq > last.seq) {
			last = j
		}
	}
	if last == nil {
		return false
	}
	h.drop(last)
	return true
}

// drop ends the conversion j for the server's limit (h.mu is held).
func (h *hardware) drop(j *conv) {
	if j.card != nil {
		j.card.InUse--
		j.card = nil
	}
	j.enc, j.note, j.detail, j.est = "", NoteLimit, "", 0
	if j.stop != nil {
		go j.stop()
	}
}

// onCPU puts j on the processor if the server has room for it (h.mu is held).
func (h *hardware) onCPU(j *conv, p Profile, cores float64) {
	if !h.fits(j, p, cores, true) {
		j.enc, j.note, j.est = "", NoteLimit, 0
		return
	}
	j.enc = EncCPU
}

// failed takes j one step down after its FFmpeg failed with why, having run
// for ran.
func (r *Runner) failed(j *conv, p Profile, why string, ran time.Duration) {
	now := time.Now()
	cores := r.coreCount()
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	j.pid, j.cpu = 0, 0
	switch {
	case j.card != nil:
		c := j.card
		c.InUse--
		r.Log.Warn("the graphics card's encoder failed: the processor converts the channel", "channel", j.channel, "card", c.Kind, "err", why)
		// One channel's failure may be its source's, several of one profile the
		// profile's: the card rests when channels of two profiles fail on it, or
		// when it cannot make the test picture any more. This channel leaves it
		// alone meanwhile.
		if c.fails == nil {
			c.fails = map[string]cardFail{}
		}
		p.Logo = nil
		c.fails[j.channel] = cardFail{now, p}
		theCard := false
		for ch, f := range c.fails {
			if now.Sub(f.at) >= cardRest {
				delete(c.fails, ch)
			} else if ch != j.channel && f.profile != p && now.Sub(f.at) < failWindow {
				theCard = true
			}
		}
		if theCard {
			r.rest(c, now, "channels of different profiles failed on it one after another")
		} else if !c.testing {
			c.testing = true
			go r.retest(c, j.codec)
		}
		j.card, j.note, j.detail = nil, NoteCardFailed, why
		h.onCPU(j, p, cores)
	case ran >= triedLong:
		r.Log.Warn("the conversion failed and starts again", "channel", j.channel, "err", why)
	default:
		if j.extra {
			r.Log.Warn("the conversion of a lower quality failed: the channel is offered without it", "quality", j.channel, "err", why)
		} else {
			r.Log.Warn("the conversion failed: the channel is passed on as it is", "channel", j.channel, "err", why)
		}
		j.enc, j.note, j.detail = "", NoteFailed, why
	}
}

// rest leaves c alone for cardRest (h.mu is held). What was found of the
// cards is looked for again when the agent starts next.
func (r *Runner) rest(c *card, now time.Time, why string) {
	c.failedAt = now
	r.Log.Warn("the graphics card rests: the processor converts meanwhile", "card", c.Kind, "why", why, "for", cardRest.String())
	r.forgetCards()
}

// retest makes the test picture on c once more after a channel failed on it.
func (r *Runner) retest(c *card, codec string) {
	p := Profile{Codec: codec, MaxKbps: 2000}
	_, why, err := r.run(context.Background(), testTimeout, r.FFmpeg, p.testArgs(c.Kind, c.device)...)
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	c.testing = false
	if err != nil {
		r.rest(c, time.Now(), "the test encode failed: "+short(redact(why)))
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

// how is the way j is converted now: its encoder ("": passed on as it is)
// and the card's device.
func (r *Runner) how(j *conv) (enc, device string, onCard bool) {
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if j.card != nil {
		return j.enc, j.card.device, true
	}
	return j.enc, "", false
}

// runs notes j's FFmpeg (0: none runs) and how it is stopped.
func (r *Runner) runs(j *conv, pid int, stop func()) {
	h := &r.hw
	h.mu.Lock()
	j.pid, j.ticks, j.at, j.began, j.stop, j.measured = pid, 0, time.Time{}, time.Now(), stop, false
	h.mu.Unlock()
}

// sample measures what the conversions take of the processor; not more often
// than once a second unless force says so. When they take more than the
// server's limit for overFor, the conversion that started last is passed on
// as it is: one at a time, and it stays so until its channel starts again.
// Lower qualities end first.
func (r *Runner) sample(now time.Time, force bool) {
	cores := r.coreCount()
	h := &r.hw
	h.mu.Lock()
	defer h.mu.Unlock()
	if !force && now.Sub(h.sampled) < time.Second {
		return
	}
	h.sampled = now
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
				j.measured = now.Sub(j.began) >= measuredAfter
				if now.Sub(j.began) >= learnAfter && j.enc != "" {
					if h.learnt == nil {
						h.learnt = map[string]float64{}
					}
					if old, ok := h.learnt[j.key]; ok {
						h.learnt[j.key] = 0.8*old + 0.2*j.cpu
					} else {
						h.learnt[j.key] = j.cpu
					}
				}
			}
			j.ticks, j.at = t, now
		}
		total += j.cpu
	}
	h.cpu = total
	limit := h.cpuLimit()
	switch {
	case total <= limit:
		h.overAt = time.Time{}
	case h.overAt.IsZero():
		h.overAt = now
	case now.Sub(h.overAt) >= r.overFor:
		var last *conv
		for j := range h.jobs {
			if j.pid == 0 || j.enc == "" {
				continue
			}
			if last == nil || goesBefore(j, last) {
				last = j
			}
		}
		if last != nil && last.variant {
			h.overAt = time.Time{}
			r.Log.Warn("the conversions take more of the processor than the server's limit: a card over the picture ends early", "channel", last.channel, "percent", int(total), "limit", int(limit))
			if last.stop != nil {
				go last.stop()
			}
		} else if last != nil {
			h.overAt = time.Time{}
			r.Log.Warn("the conversions take more of the processor than the server's limit: the one that started last ends", "channel", last.channel, "percent", int(total), "limit", int(limit))
			h.drop(last)
		}
	}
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

// goesBefore tells whether a ends before b when the conversions take too much:
// a card's variant first (it is over in seconds), then a lower quality, then
// one the processor encodes (a graphics card's frees little), then the one
// that started last.
func goesBefore(a, b *conv) bool {
	switch {
	case a.variant != b.variant:
		return a.variant
	case a.extra != b.extra:
		return a.extra
	case (a.enc == EncCPU) != (b.enc == EncCPU):
		return a.enc == EncCPU
	}
	return a.seq > b.seq
}

// ticksPerSecond is the unit of /proc/<pid>/stat's times (USER_HZ).
const ticksPerSecond = 100

// State is what the report says about conversion on this server.
type State struct {
	Cards    []Card
	Jobs     map[string]JobState // by channel
	Running  int                 // channels that are converted (not those passed on)
	Extras   int                 // lower qualities that are made beside channels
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
		if j.variant { // says nothing about its channel; its time is in CPU
			continue
		}
		js, seen := s.Jobs[j.channel]
		if !seen || js.Encoder == "" { // a session beside the playing one: the one that converts counts
			js.Encoder, js.Note, js.Detail = j.enc, j.note, j.detail
		}
		js.CPU += j.cpu
		s.Jobs[j.channel] = js
		if j.extra && j.enc != "" {
			s.Extras++
		}
	}
	for _, js := range s.Jobs {
		if js.Encoder != "" {
			s.Running++
		}
	}
	s.Running -= s.Extras // each has a name of its own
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
	path := filepath.Join(dir, logoName(png))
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

func logoName(png []byte) string {
	sum := sha256.Sum256(png)
	return "logo-" + hex.EncodeToString(sum[:8]) + ".png"
}

// KeepLogos removes the logo files of the runtime directory that are none of
// logos: those of profiles that changed or are gone. An FFmpeg that runs has
// read its file; one that starts writes it again.
func (r *Runner) KeepLogos(logos [][]byte) {
	if r.Dir == "" {
		return
	}
	keep := map[string]bool{}
	for _, png := range logos {
		keep[logoName(png)] = true
	}
	files, _ := filepath.Glob(filepath.Join(r.Dir, "logo-*.png"))
	for _, f := range files {
		if !keep[filepath.Base(f)] {
			_ = os.Remove(f)
		}
	}
}
