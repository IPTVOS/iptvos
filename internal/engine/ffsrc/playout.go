package ffsrc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/timetable"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
)

// Playout (2.0 plan §13): the files of a list play one after the other in
// a loop. The end of a file is not a failure, and the loop is seamless:
// the next file's FFmpeg starts while the output still has Lead of the
// previous one, the pacer keeps real time across the joint, and the empty
// batch before the next file makes the normalizer join it (one constant
// offset, so PTS/DTS/PCR go on without a gap or a step back).
//
// Files are only copied, never encoded on the live path: a file whose
// video or audio codec differs from the list's first file is refused with
// the reason (conform it at import). A file that cannot be found, read or
// played is skipped; only a whole round of files without data ends the
// session (then the channel's rules apply: retry, backup source, breaker).
// With a schedule the skipped file's time is filled with the files after it,
// and at its end the list goes on where the schedule is.
//
// What may differ from file to file: the picture's size, its frame rate,
// the bit rate and the H.264 or HEVC profile and level. Every file starts
// with a keyframe that carries its own parameter sets, and the joint is a
// new session for the normalizer, so a player sets its decoder up anew
// there. Every audio frame says how many channels and which sample rate it
// has, so these may differ too. What must be the same is what the channel's
// PMT names once: the video codec, the audio codec and the number of audio
// tracks. A file with another one of these plays as its prepared copy
// (PlayoutFile.Copy, internal/engine/vod/prepared), made before and never
// here.
//
// A list with a key (Playout.Key) is followed while it plays: when the
// agent has another list under that key (SetPlayouts), the file that plays
// goes on to its end, or to a fixed time the new list has before that, and
// the next one comes from the new list. What was on air when the list changed
// comes with it (Playout.Lead), so a start in between finds it there too.

// mediaInfo is what a playout file was probed to be.
type mediaInfo struct {
	size     int64
	mod      time.Time
	video    string   // codec name, "" for none
	audio    []string // the audio tracks' codec names, in order
	duration time.Duration
}

// codecs is what f brings into the channel's stream from a file that is m:
// the video codec and the codec of each audio track that plays.
func (m mediaInfo) codecs(f source.PlayoutFile) (string, error) {
	var a []string
	if len(f.Audio) == 0 {
		if len(m.audio) > 0 {
			a = m.audio[:1]
		}
	}
	for _, i := range f.Audio {
		if i < 0 || i >= len(m.audio) {
			return "", fmt.Errorf("it has no audio track %d", i+1)
		}
		a = append(a, m.audio[i])
	}
	if len(a) == 0 {
		return m.video + "/no audio", nil
	}
	return m.video + "/" + strings.Join(a, "+"), nil
}

// resolve finds a playout file on disk.
func (r *Runner) resolve(f source.PlayoutFile) (string, error) {
	if f.VOD != "" && f.Copy != "" {
		if r.Prepared == nil {
			return "", errors.New("this server has no VOD library")
		}
		p, ok := r.Prepared(f.VOD, f.Copy)
		if !ok {
			return "", fmt.Errorf("the prepared copy %s of library file %s is not ready on this server", f.Copy, f.VOD)
		}
		return p, nil
	}
	if f.VOD != "" {
		if r.Library == nil {
			return "", errors.New("this server has no VOD library")
		}
		p, ok := r.Library(f.VOD)
		if !ok {
			return "", fmt.Errorf("library file %s is not ready on this server", f.VOD)
		}
		return p, nil
	}
	if r.Root == "" {
		return "", errors.New("no playout root configured (ffmpeg.playout_root)")
	}
	if !source.CleanRelPath(f.Path) {
		return "", fmt.Errorf("path %q leaves the playout root", f.Path)
	}
	root, err := filepath.EvalSymlinks(r.Root)
	if err != nil {
		return "", fmt.Errorf("playout root: %w", err)
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(f.Path)))
	if err != nil {
		return "", fmt.Errorf("file %q: %w", f.Path, errors.Unwrap(err))
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q leaves the playout root", f.Path)
	}
	return real, nil
}

// mediaOf probes a file (cached by path, size and modification time).
func (r *Runner) mediaOf(ctx context.Context, path string) (mediaInfo, error) {
	st, err := os.Stat(path)
	if err != nil {
		return mediaInfo{}, err
	}
	if !st.Mode().IsRegular() {
		return mediaInfo{}, errors.New("not a regular file")
	}
	r.mu.Lock()
	m, ok := r.media[path]
	r.mu.Unlock()
	if ok && m.size == st.Size() && m.mod.Equal(st.ModTime()) {
		return m, nil
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pr, err := r.probe.ProbeSource(pctx, path)
	if err != nil {
		return mediaInfo{}, fmt.Errorf("probe: %w", err)
	}
	if err := pr.CheckFormat(); err != nil {
		return mediaInfo{}, err
	}
	v, ok := pr.Video()
	if !ok {
		return mediaInfo{}, errors.New("no video stream")
	}
	m = mediaInfo{size: st.Size(), mod: st.ModTime(), video: v.Codec,
		duration: time.Duration(pr.Duration * float64(time.Second))}
	for _, a := range pr.Of("audio") {
		m.audio = append(m.audio, a.Codec)
	}
	r.mu.Lock()
	if len(r.media) > 20000 {
		r.media = map[string]mediaInfo{}
	}
	r.media[path] = m
	r.mu.Unlock()
	return m, nil
}

// schedule is when each file of a list plays: the loop since the epoch.
type schedule struct {
	epoch time.Time
	durs  []time.Duration
	cycle time.Duration     // 0: no schedule
	bad   map[int]time.Time // files that failed → the end of the slot they failed in
	table *timetable.Table  // of a list with fixed times; else nil
	fixed []bool            // with a table: the files that have one
	// airing is, with a table, the end of the slot of the file that plays.
	airing time.Time
	// lead is the file that goes on before the list (Playout.Lead), from
	// leadFrom until leadEnd: its number is the one after the list's last.
	lead              bool
	leadFrom, leadEnd time.Time
}

// files are the list's files and, as the last one, its lead.
func files(pl *source.Playout) []source.PlayoutFile {
	if pl.Lead == nil || pl.Epoch.IsZero() {
		return pl.Files
	}
	return append(pl.Files[:len(pl.Files):len(pl.Files)], pl.Lead.PlayoutFile)
}

// n is how many files the list has, without its lead.
func (s *schedule) n() int {
	if s.lead {
		return len(s.durs) - 1
	}
	return len(s.durs)
}

// after is the file of the list that follows file last.
func (s *schedule) after(last, k int) int {
	if last >= s.n() { // the lead: what the schedule has then
		if i, _, _, ok := s.at(s.leadEnd); ok {
			last = i - 1 + s.n()
		}
	}
	return (last + k) % s.n()
}

// scheduleOf reads the list's schedule; without an epoch it has none.
func (r *Runner) scheduleOf(ctx context.Context, pl *source.Playout) *schedule {
	all := files(pl)
	s := &schedule{epoch: pl.Epoch, durs: make([]time.Duration, len(all)), bad: map[int]time.Time{}}
	if pl.Epoch.IsZero() {
		return s
	}
	if len(all) > len(pl.Files) {
		s.lead, s.leadFrom, s.leadEnd = true, pl.Lead.Start, pl.Lead.Until
	}
	for i, f := range all {
		d := time.Duration(f.DurationMS) * time.Millisecond
		if d == 0 {
			if p, err := r.resolve(f); err == nil {
				if m, err := r.mediaOf(ctx, p); err == nil {
					d = m.duration
				}
			}
		}
		s.durs[i] = d
		if i < len(pl.Files) {
			s.cycle += d
		}
	}
	if pl.Zone != "" {
		zone, err := time.LoadLocation(pl.Zone)
		if err != nil {
			r.Log.Warn("playout: the fixed times are left out, unknown time zone", "zone", pl.Zone, "err", err)
			return s
		}
		titles := make([]timetable.Title, len(pl.Files))
		for i, f := range pl.Files {
			titles[i] = timetable.Title{Dur: s.durs[i], At: f.At, Days: f.Days, Next: f.Next}
		}
		s.table = timetable.NewFrom(pl.Epoch, zone, titles, pl.From)
		s.fixed = make([]bool, len(all))
		for i, f := range pl.Files {
			s.fixed[i] = f.At != ""
		}
	}
	return s
}

// room is how long file i may play from off on when its slot ends at end, as
// a fixed time may cut it off; 0: to its end.
func (s *schedule) room(i int, off time.Duration, t, end time.Time) time.Duration {
	if left := end.Sub(t); (s.table != nil || s.leads(i)) && left > 0 && s.durs[i]-off > left+time.Second {
		return left
	}
	return 0
}

// leads tells whether file i is the lead.
func (s *schedule) leads(i int) bool { return s.lead && i == len(s.durs)-1 }

// at is the file whose turn it is at t, the offset into it and the end of
// its slot; false: the list has no schedule.
func (s *schedule) at(t time.Time) (i int, off time.Duration, end time.Time, ok bool) {
	if s.lead && t.Before(s.leadEnd) {
		if off = t.Sub(s.leadFrom); off < 2*time.Second {
			off = 0
		}
		return len(s.durs) - 1, off, s.leadEnd, true
	}
	if s.table != nil {
		sl, ok := s.table.At(t)
		if !ok { // before the epoch: this server's clock is behind the panel's
			return 0, 0, time.Time{}, false
		}
		if off = t.Sub(sl.Start); off < 2*time.Second {
			off = 0
		}
		return sl.Title, off, sl.End, ok
	}
	el := t.Sub(s.epoch)
	if s.cycle <= 0 || el < 0 {
		return 0, 0, time.Time{}, false
	}
	off = el % s.cycle
	for i, d := range s.durs[:s.n()] {
		if off < d {
			end = t.Add(d - off)
			if off < 2*time.Second { // not worth a seek
				off = 0
			}
			return i, off, end, true
		}
		off -= d
	}
	return 0, 0, time.Time{}, false
}

// slot is at for a list that is playing: the last bit of a slot (a quarter,
// at most 30 s) is not worth a file of its own, there it is the next one's
// turn already. With fixed times a short slot is one of its own, in the guide
// too: only what a joint may be off is passed over.
func (s *schedule) slot(t time.Time) (i int, off time.Duration, end time.Time, ok bool) {
	i, off, end, ok = s.at(t)
	rest := 30 * time.Second
	if s.table != nil {
		rest = 2 * time.Second
	}
	if ok && end.Sub(t) <= min(rest, s.durs[i]/4) {
		i, _, end, ok = s.at(end)
		off = 0
	}
	return i, off, end, ok
}

// failed notes that file i did not play (to its end) at t: it is not tried
// again in this slot.
func (s *schedule) failed(i int, t time.Time) {
	if _, _, end, ok := s.slot(t); ok {
		s.bad[i] = end
	}
}

// next is what plays from t on, after file last, once a file failed: the
// file whose turn it is, or while that one is broken the next one that is
// not, for at most limit. back: the list is on its schedule again.
func (s *schedule) next(t time.Time, last int) (i int, off, limit time.Duration, back bool) {
	n := s.n()
	i, off, end, ok := s.slot(t)
	if !ok {
		return s.after(last, 1), 0, 0, true
	}
	broken := func(i int) bool { b, ok := s.bad[i]; return ok && b.Equal(end) }
	if !broken(i) {
		s.airing = end
		return i, off, s.room(i, off, t, end), true
	}
	for _, fixed := range []bool{false, true} { // one with a fixed time of its own only when there is no other
		for k := 1; k <= n; k++ {
			if j := s.after(last, k); !broken(j) && (s.fixed != nil && s.fixed[j]) == fixed {
				return j, 0, end.Sub(t), false
			}
		}
	}
	return s.after(last, 1), 0, end.Sub(t), false
}

// maxLag is how far a list may fall behind its schedule (and the guide)
// before a joint catches up: every joint and every hold-up of the disk adds
// a little.
const maxLag = 10 * time.Second

// follow is what plays from t on, after file last played to its end: the
// next one, and when the list fell behind, what the schedule has now. back:
// as in next.
func (s *schedule) follow(t time.Time, last int) (i int, off, limit time.Duration, back bool) {
	if s.table != nil || s.lead && (s.leads(last) || t.Before(s.leadEnd)) {
		i, _, end, ok := s.slot(t)
		if ok && i == last && end.Equal(s.airing) { // it is shorter than the list says
			if end.Sub(t) > 10*time.Second { // others fill its time
				s.bad[i] = end
				return s.next(t, last)
			}
			t = end // hardly: the next one begins a little early
		}
		return s.next(t, last)
	}
	i, off = s.loop(t, last)
	return i, off, 0, true
}

// loop is follow for a list without fixed times.
func (s *schedule) loop(t time.Time, last int) (i int, off time.Duration) {
	i = (last + 1) % s.n()
	el := t.Sub(s.epoch)
	if s.cycle <= 0 || el < 0 {
		return i, 0
	}
	lag := el % s.cycle
	for _, d := range s.durs[:i] {
		lag -= d
	}
	if lag < 0 {
		lag += s.cycle
	}
	if lag <= maxLag || s.cycle-lag <= min(s.cycle/2, 10*time.Minute) { // on time, or ahead of it
		return i, 0
	}
	// well into the file that just ended: it is shorter than the list says
	if j, off, _, ok := s.slot(t); ok && (j != last || off < min(s.durs[j]/2, 10*time.Minute)) {
		return j, off
	}
	return i, 0
}

// SetPlayouts is every keyed list the agent has now (Playout.Key): a list
// that plays follows the one under its key.
func (r *Runner) SetPlayouts(lists map[string]*source.Playout) {
	r.mu.Lock()
	r.lists = lists
	r.mu.Unlock()
}

// listNow is the list that plays under pl's key now: pl itself, or the one
// that took its place.
func (r *Runner) listNow(pl *source.Playout) *source.Playout {
	if pl.Key == "" {
		return pl
	}
	r.mu.Lock()
	now := r.lists[pl.Key]
	r.mu.Unlock()
	if now == nil || now == pl || len(now.Files) == 0 || reflect.DeepEqual(now, pl) {
		return pl
	}
	return now
}

// listOf is the list under pl's key as it came last, changed or not.
func (r *Runner) listOf(pl *source.Playout) *source.Playout {
	if pl.Key == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lists[pl.Key]
}

// fixedIn is the first fixed time after t in list next, when that took the
// place of pl while a file plays: the file ends there. Zero: none.
func (r *Runner) fixedIn(next, pl *source.Playout, t time.Time) time.Time {
	if next == pl || next.Zone == "" || next.Epoch.IsZero() {
		return time.Time{}
	}
	zone, err := time.LoadLocation(next.Zone)
	if err != nil {
		return time.Time{}
	}
	titles := make([]timetable.Title, len(next.Files))
	for i, f := range next.Files { // the lengths do not matter here
		titles[i] = timetable.Title{Dur: time.Hour, At: f.At, Days: f.Days}
	}
	at, _ := timetable.Fixed(t, zone, titles)
	return at
}

// reference is what the files of a list must bring (mediaInfo.codecs): what
// the list's first file that can be read has.
func (r *Runner) reference(ctx context.Context, pl *source.Playout) (string, error) {
	var firstErr error
	for i, f := range pl.Files {
		p, err := r.resolve(f)
		if err == nil {
			var m mediaInfo
			if m, err = r.mediaOf(ctx, p); err == nil {
				var ref string
				if ref, err = m.codecs(f); err == nil {
					return ref, nil
				}
			}
		}
		if firstErr == nil {
			firstErr = fmt.Errorf("file %d: %w", i+1, err)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	return "", fmt.Errorf("no playable file: %w", firstErr)
}

// placeIn finds the file that played as number was of the list before in pl:
// its lead when that is the file, else the same file nearest to that place;
// -1: it is not in it.
func placeIn(pl *source.Playout, f source.PlayoutFile, was int) int {
	same := func(x source.PlayoutFile) bool { return x.VOD == f.VOD && x.Path == f.Path && x.Copy == f.Copy }
	if all := files(pl); len(all) > len(pl.Files) && same(pl.Lead.PlayoutFile) {
		return len(pl.Files)
	}
	at := -1
	for i, x := range pl.Files {
		if same(x) && (at < 0 || abs(i-was) < abs(at-was)) {
			at = i
		}
	}
	return at
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// runPlayout plays the list until ctx ends or a whole round of files
// brought no data.
func (r *Runner) runPlayout(ctx context.Context, pl *source.Playout, stall func() time.Duration, sink func([]byte)) error {
	seen := r.listOf(pl) // the list last looked at while a file plays
	pl = r.listNow(pl)
	all, n := files(pl), len(pl.Files)
	ref, err := r.reference(ctx, pl)
	if ctx.Err() != nil {
		return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
	}
	if err != nil {
		return &source.Error{Kind: source.KindDead, Err: err}
	}
	refusedAll := true
	sched := r.scheduleOf(ctx, pl)
	now := time.Now()
	idx, inpoint, end, _ := sched.at(now)
	sched.airing = end
	limit := sched.room(idx, inpoint, now, end) // of a file a fixed time cuts off, or one that fills a broken one's time
	onTime := true                              // false: a file failed, the list left its schedule
	pace := &pacer{lead: r.Lead, sleep: sleepCtx}
	played := false // a file of this session sent data: the next one is a joint
	empty := 0      // files in a row without data
	var lastErr error
	var cut time.Time // a fixed time of a list that came meanwhile: it ends the file
	pace.until = func() time.Time {
		if now := r.listOf(pl); now != seen {
			seen, cut = now, r.fixedIn(r.listNow(pl), pl, pace.due())
		}
		return cut
	}
	for {
		f, has := all[idx], ref
		if sched.leads(idx) {
			has = "" // it goes on as what it was, also where the list is in another format
		}
		began, stops := pace.due(), limit
		cut = time.Time{}
		o, err := r.playFile(ctx, f, has, inpoint, limit, stall, pace, func() {
			if played {
				pace.next()
				sink(source.GetBatch(1)[:0]) // the joint marker (package source)
			}
			played = true
		}, sink)
		inpoint, limit = 0, 0
		if o.stopped || ctx.Err() != nil { // the channel or the agent stops: not the file's fault
			return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
		}
		var rf errRefused
		if err != nil {
			r.Log.Warn("playout file not played", "file", idx+1, "err", err)
			lastErr = fmt.Errorf("file %d: %w", idx+1, err)
			sched.failed(idx, pace.due())
			onTime = false
		}
		if o.data {
			empty, refusedAll = 0, true // a new round starts
		} else {
			if !errors.As(err, &rf) {
				refusedAll = false
			}
			empty++
			if empty >= n { // a whole round without data
				if refusedAll {
					return &source.Error{Kind: source.KindDead, Err: lastErr}
				}
				return &source.Error{Kind: source.KindTransient, Err: lastErr}
			}
		}
		if next := r.listNow(pl); next != pl { // the list changed while this file played: on with the new one
			nref, err := r.reference(ctx, next)
			if ctx.Err() != nil {
				return &source.Error{Kind: source.KindStopped, Err: ctx.Err()}
			}
			if err != nil {
				return &source.Error{Kind: source.KindDead, Err: err}
			}
			last := placeIn(next, f, idx)
			pl, all, n, ref, sched = next, files(next), len(next.Files), nref, r.scheduleOf(ctx, next)
			empty, refusedAll = 0, true
			if sched.leads(last) {
				sched.airing = sched.leadEnd
			}
			// the file that played is not in it, or the list before ended it at a
			// fixed time this one may not have: what the schedule has now
			if last < 0 || err == nil && stops > 0 && !pace.due().Before(began.Add(stops-3*time.Second)) {
				if last < 0 {
					last = n - 1
				}
				idx, inpoint, limit, onTime = sched.next(pace.due(), last)
				continue
			}
			idx = last
		}
		if onTime {
			idx, inpoint, limit, onTime = sched.follow(pace.due(), idx)
		} else {
			idx, inpoint, limit, onTime = sched.next(pace.due(), idx)
		}
	}
}

// errRefused marks a file that was not started (not found, unreadable,
// other codecs): a configuration problem, not a failure of FFmpeg.
type errRefused struct{ error }

// playFile plays one file to its end, or for limit (0: none), or until the
// pacer says so. ref is what it must bring (mediaInfo.codecs; "": anything).
// err says why it did not play (or ended badly); a clean end is nil.
func (r *Runner) playFile(ctx context.Context, f source.PlayoutFile, ref string, inpoint, limit time.Duration,
	stall func() time.Duration, pace *pacer, first func(), sink func([]byte)) (outcome, error) {
	path, err := r.resolve(f)
	if err != nil {
		return outcome{}, errRefused{err}
	}
	m, err := r.mediaOf(ctx, path)
	if err != nil {
		if ctx.Err() != nil {
			return outcome{stopped: true}, nil
		}
		return outcome{}, errRefused{err}
	}
	has, err := m.codecs(f)
	if err != nil {
		return outcome{}, errRefused{err}
	}
	if has != ref && ref != "" {
		return outcome{}, errRefused{fmt.Errorf("codecs %s, the list's first file has %s: not played (conform it at import)", has, ref)}
	}
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	if inpoint > 0 {
		args = append(args, "-ss", strconv.FormatFloat(inpoint.Seconds(), 'f', 3, 64))
	}
	args = append(args, ffx.SourceInput(path)...)
	if limit > 0 {
		args = append(args, "-t", strconv.FormatFloat(limit.Seconds(), 'f', 3, 64))
	}
	args = append(args, "-map", "0:v:0")
	if len(f.Audio) == 0 {
		args = append(args, "-map", "0:a:0?")
	}
	for _, a := range f.Audio {
		args = append(args, "-map", "0:a:"+strconv.Itoa(a))
	}
	args = append(args, "-dn", "-sn", "-c", "copy",
		// one audio frame per PES: the normalizer then knows where the file's
		// audio ends, and the next file joins after it (no audio overlap)
		"-pes_payload_size", "0", "-f", "mpegts", "pipe:1")
	if ctx.Err() != nil {
		return outcome{stopped: true}, nil
	}
	p, err := r.start(args)
	if err != nil {
		return outcome{}, fmt.Errorf("ffmpeg: %w", err)
	}
	o := pump(ctx, p, stall, 10*time.Second, pace, first, sink)
	switch {
	case o.stopped:
		return o, nil
	case o.stalled:
		return o, errors.New("ffmpeg sent nothing for the stall time")
	case o.exitErr != nil:
		return o, classify(o.exitErr, p.stderr.all()).Err
	case !o.data:
		return o, errors.New("no packets")
	}
	return o, nil
}
