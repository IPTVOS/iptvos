package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// event is one line of a scenario's events.log: "<unix ms> <name> [detail]".
type event struct {
	T      int64
	Name   string
	Detail string
}

func readEvents(path string) ([]event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var evs []event
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.SplitN(strings.TrimSpace(sc.Text()), " ", 3)
		if len(fields) < 2 {
			continue
		}
		t, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			continue
		}
		e := event{T: t, Name: fields[1]}
		if len(fields) == 3 {
			e.Detail = fields[2]
		}
		evs = append(evs, e)
	}
	return evs, sc.Err()
}

func firstEvent(evs []event, name string) (int64, bool) {
	for _, e := range evs {
		if e.Name == name {
			return e.T, true
		}
	}
	return 0, false
}

func eventDetail(evs []event, name string) (string, bool) {
	for _, e := range evs {
		if e.Name == name {
			return e.Detail, true
		}
	}
	return "", false
}

// recStats sums up the recorded parts of one client (one part per connection).
type recStats struct {
	Parts       int     // parts that hold packets
	Duration    float64 // seconds, sum over parts
	Video       int
	Audio       int
	Keyframes   int
	Errors      int
	ErrorLines  []string
	MaxVideoGap float64 // largest DTS step between video packets, seconds
	MaxAudioGap float64
	Backwards   int // DTS steps that go back or repeat, per stream
	// A/V sync (the hls-audio scenario: a white flash and a beep at every
	// whole second of the source): flashes with a beep within 200 ms,
	// the largest offset among them, and flashes without one.
	AVMatched int
	AVMaxOff  float64 // seconds, absolute
	AVMissing int
}

// readRecording reads <prefix>-<i>.pkt.csv (ffprobe packets: codec_type,
// dts_time,flags), <prefix>-<i>.err.txt (ffmpeg -v error decode) and
// <prefix>-<i>.dur.txt (ffprobe format duration) for every part.
func readRecording(dir, prefix string) (recStats, error) {
	var r recStats
	parts, err := filepath.Glob(filepath.Join(dir, prefix+"-*.pkt.csv"))
	if err != nil {
		return r, err
	}
	sort.Slice(parts, func(i, j int) bool { return partNum(parts[i]) < partNum(parts[j]) })
	for _, p := range parts {
		base := strings.TrimSuffix(p, ".pkt.csv")
		ps, err := packetStats(p)
		if err != nil {
			return r, err
		}
		if ps.Video+ps.Audio == 0 {
			continue
		}
		r.Parts++
		r.Video += ps.Video
		r.Audio += ps.Audio
		r.Keyframes += ps.Keyframes
		r.Backwards += ps.Backwards
		r.MaxVideoGap = math.Max(r.MaxVideoGap, ps.MaxVideoGap)
		r.MaxAudioGap = math.Max(r.MaxAudioGap, ps.MaxAudioGap)
		if m, off, miss, ok := avSync(base); ok {
			r.AVMatched += m
			r.AVMaxOff = math.Max(r.AVMaxOff, off)
			r.AVMissing += miss
		}
		if b, err := os.ReadFile(base + ".dur.txt"); err == nil {
			if d, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
				r.Duration += d
			}
		}
		if b, err := os.ReadFile(base + ".err.txt"); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				r.Errors++
				if len(r.ErrorLines) < 5 {
					r.ErrorLines = append(r.ErrorLines, filepath.Base(base)+": "+strings.TrimSpace(line))
				}
			}
		}
	}
	return r, nil
}

// avSync reads <base>.flash.txt (blackdetect's black_start and black_end
// tags, ffprobe -of compact) and <base>.beep.txt (the times a
// beep starts) and pairs every flash with the nearest beep: matched within
// 200 ms (a beep lasts 100 ms, the next is a second away), the largest
// offset among them, and flashes without one. A flash is a black_end
// followed by a black_start within 100 ms (the picture is black again
// after one frame): the end of black at a switch to another source is
// not one.
func avSync(base string) (matched int, maxOff float64, missing int, ok bool) {
	b, err := os.ReadFile(base + ".flash.txt")
	if err != nil {
		return 0, 0, 0, false
	}
	var ends, starts []float64
	for _, l := range strings.Fields(string(b)) { // "tag:lavfi.black_end=2.48"
		k, v, _ := strings.Cut(l, "=")
		f, err := strconv.ParseFloat(v, 64)
		switch {
		case err != nil:
		case strings.HasSuffix(k, "black_start"):
			starts = append(starts, f)
		case strings.HasSuffix(k, "black_end"):
			ends = append(ends, f)
		}
	}
	var flashes []float64
	for _, e := range ends {
		for _, s := range starts {
			if s > e && s-e <= 0.1 {
				flashes = append(flashes, e)
				break
			}
		}
	}
	bb, err := os.ReadFile(base + ".beep.txt")
	if err != nil {
		return 0, 0, 0, false
	}
	var beeps []float64
	for _, l := range strings.Fields(string(bb)) {
		if f, err := strconv.ParseFloat(strings.Trim(l, ","), 64); err == nil {
			beeps = append(beeps, f)
		}
	}
	for _, f := range flashes {
		best := math.Inf(1)
		for _, b := range beeps {
			if math.Abs(b-f) < math.Abs(best) {
				best = b - f
			}
		}
		if math.Abs(best) <= 0.2 {
			matched++
			maxOff = math.Max(maxOff, math.Abs(best))
		} else {
			missing++
		}
	}
	return matched, maxOff, missing, true
}

func partNum(p string) int {
	s := strings.TrimSuffix(filepath.Base(p), ".pkt.csv")
	n, _ := strconv.Atoi(s[strings.LastIndexByte(s, '-')+1:])
	return n
}

func packetStats(path string) (recStats, error) {
	var r recStats
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	last := map[string]float64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Split(strings.TrimSpace(sc.Text()), ",")
		if len(fields) < 2 {
			continue
		}
		kind := fields[0]
		switch kind {
		case "video":
			r.Video++
			if len(fields) > 2 && strings.HasPrefix(fields[2], "K") {
				r.Keyframes++
			}
		case "audio":
			r.Audio++
		default:
			continue
		}
		dts, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue // N/A
		}
		if prev, ok := last[kind]; ok {
			step := dts - prev
			if step <= 0 {
				r.Backwards++
			}
			if kind == "video" {
				r.MaxVideoGap = math.Max(r.MaxVideoGap, step)
			} else {
				r.MaxAudioGap = math.Max(r.MaxAudioGap, step)
			}
		}
		last[kind] = dts
	}
	return r, sc.Err()
}

// span is a stretch of wall time in Unix ms.
type span struct {
	From, To int64
	Label    string
}

// clientStats is what one recording client received, from ffmpeg -progress
// lines stamped with the wall clock and the loop's "EVENT connect|exit" lines.
type clientStats struct {
	Connects  int
	Exits     []int64 // connection ends before the scenario stopped
	DataTimes []int64 // samples at which the byte count grew
	Bytes     map[int64]int64
	Silences  []span // stretches longer than silenceMin without new data
}

// readClient reads a client's stamped progress; stretches longer than
// silenceMin ms without new data are kept as Silences.
func readClient(path string, start, stop, silenceMin int64) (clientStats, error) {
	c := clientStats{Bytes: map[int64]int64{}}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	var size int64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		t, rest, ok := strings.Cut(sc.Text(), " ")
		if !ok {
			continue
		}
		ms, err := strconv.ParseInt(t, 10, 64)
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(rest, "EVENT connect"):
			c.Connects++
			size = 0
		case strings.HasPrefix(rest, "EVENT exit"):
			if ms < stop-500 {
				c.Exits = append(c.Exits, ms)
			}
		case strings.HasPrefix(rest, "total_size="):
			n, err := strconv.ParseInt(strings.TrimPrefix(rest, "total_size="), 10, 64)
			if err != nil {
				continue
			}
			if n > size {
				c.DataTimes = append(c.DataTimes, ms)
				c.Bytes[(ms-start)/1000] += n - size
			}
			size = n
		}
	}
	prev := start
	for _, t := range append(append([]int64{}, c.DataTimes...), stop) {
		if t > stop {
			t = stop
		}
		if t-prev > silenceMin {
			c.Silences = append(c.Silences, span{From: prev, To: t})
		}
		if t > prev {
			prev = t
		}
	}
	return c, sc.Err()
}

// longestSilence is the longest stretch without data after the first data.
func (c clientStats) longestSilence(stop int64) float64 {
	if len(c.DataTimes) == 0 {
		return math.Inf(1)
	}
	longest := int64(0)
	prev := c.DataTimes[0]
	for _, t := range append(append([]int64{}, c.DataTimes[1:]...), stop) {
		if t-prev > longest {
			longest = t - prev
		}
		prev = t
	}
	return float64(longest) / 1000
}

// dataAfter is the time from t to the first data received after it.
func (c clientStats) dataAfter(t int64) (float64, bool) {
	for _, d := range c.DataTimes {
		if d > t {
			return float64(d-t) / 1000, true
		}
	}
	return 0, false
}

func readSamples(path string) ([]Sample, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Sample
	dec := json.NewDecoder(f)
	for dec.More() {
		var s Sample
		if err := dec.Decode(&s); err != nil {
			return out, err
		}
		out = append(out, s)
	}
	return out, nil
}

// stateSpans turns samples into spans of equal state (label() of a sample).
func stateSpans(ss []Sample, stop int64, label func(Sample) string) []span {
	var out []span
	for i, s := range ss {
		to := stop
		if i+1 < len(ss) {
			to = ss[i+1].T
		}
		l := label(s)
		if n := len(out); n > 0 && out[n-1].Label == l {
			out[n-1].To = to
			continue
		}
		out = append(out, span{From: s.T, To: to, Label: l})
	}
	return out
}

func sourceLabel(s Sample) string {
	switch {
	case !s.Up:
		return "agent down"
	case s.Active == "":
		return "no source"
	default:
		return s.Active
	}
}

// head is the media sequence number of the newest segment in the playlist.
func (s Sample) head() int64 {
	if s.PlSeq < 0 {
		return -1
	}
	return s.PlSeq + int64(s.PlSegments) - 1
}

// playlistStuck is the longest wall time in [from, to] during which no new
// segment appeared in the playlist (an unreadable playlist counts as none).
func playlistStuck(ss []Sample, from, to int64) float64 {
	last, lastHead, longest := int64(-1), int64(-1), int64(0)
	for _, s := range ss {
		if s.T < from || s.T > to {
			continue
		}
		if last < 0 {
			last, lastHead = s.T, s.head()
			continue
		}
		if h := s.head(); h >= 0 && h != lastHead {
			last, lastHead = s.T, h
			continue
		}
		if d := s.T - last; d > longest {
			longest = d
		}
	}
	return float64(longest) / 1000
}

// firstSample returns the first sample at or after t that matches.
func firstSample(ss []Sample, t int64, ok func(Sample) bool) (Sample, bool) {
	for _, s := range ss {
		if s.T >= t && ok(s) {
			return s, true
		}
	}
	return Sample{}, false
}

func lastSample(ss []Sample) Sample {
	if len(ss) == 0 {
		return Sample{}
	}
	return ss[len(ss)-1]
}

func fmtSec(v float64) string {
	if math.IsInf(v, 1) {
		return "no data"
	}
	return fmt.Sprintf("%.1f s", v)
}
