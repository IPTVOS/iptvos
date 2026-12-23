package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// scenarioInfo is the fixed text of a scenario; run.sh decides the timing.
type scenarioInfo struct {
	Title string
	What  string
}

var scenarioText = map[string]scenarioInfo{
	"steady": {"1. Steady", "One source, 30 s without events."},
	"pause": {"2. Source pause", "One source. 15 s in, the source container is frozen for 8 s (`docker pause`, then " +
		"`docker unpause`). Expected: the MPEG-TS viewer stays connected and gets no data during the gap, HLS " +
		"goes on with slate segments (frozen picture, silent audio), both come back live."},
	"switch": {"3. Backup source and back", "Two sources: A (primary, `testsrc2`, 1 kHz tone) and B (backup, " +
		"`testsrc`, 440 Hz tone). 15 s in, the primary's container is killed; 30 s later it is started again. " +
		"Expected: the channel moves to B, then back to A at A's first keyframe when the background primary " +
		"retry (every 5 min, built-in default) finds it; viewers stay connected throughout."},
	"upgrade": {"5. Agent upgrade (handover)", "One source over HTTPS (FFmpeg as a TLS server), so a worker process " +
		"reads it. 15 s in, a new agent binary (another version string) replaces the program on disk and " +
		"`iptv-agent upgrade` hands the listening socket, the MPEG-TS viewer's connection and the HLS state to it; " +
		"the old process exits. Expected: the source keeps its one connection, the MPEG-TS viewer keeps its " +
		"connection (one joint, no reconnect), the HLS client keeps its session and the playlist keeps moving."},
	"playout": {"6. 24/7 channel (playout loop)", "A channel made of three generated 7 s files (`testsrc2`, " +
		"`smptebars`, `testsrc`, each labelled FILE a/b/c with its own clock; H.264 High with B-frames, AAC), " +
		"looped by the agent through FFmpeg (copy) for 45 s, about two rounds; the agent runs in the FFmpeg image. " +
		"Expected: every file change is a seamless joint (0 decode errors, DTS never back, no video gap), no source " +
		"failure, the MPEG-TS viewer on one connection, the HLS playlist moving, one FFmpeg running when sampled " +
		"at the end and its pid file removed when the agent stopped."},
	"hls-source": {"7. HLS sources (stall, backup)", "Two live HLS sources that FFmpeg writes (2 s TS segments, " +
		"six in the playlist, H.264 High with B-frames and AAC), served over HTTP: A (primary) a master playlist " +
		"of two variants (1280x720 at 2.5 Mbit/s, 640x360 at 0.6 Mbit/s) encrypted with AES-128, B (backup) one " +
		"media playlist. Each FFmpeg is restarted every 20 s and appends to its playlist, which writes an " +
		"EXT-X-DISCONTINUITY (its timestamps start again). 50 s in, A's FFmpeg is frozen while its server keeps " +
		"answering, so A's playlist stops advancing. Expected: the highest variant of A is read and decrypted, " +
		"every discontinuity is a seamless joint (0 decode errors, DTS never back), no failure before the freeze; " +
		"after it a stall (two reloads without a new segment), the retry, then B; viewers stay connected."},
	"hls-audio": {"8. HLS audio rendition, sequence reset, HTTPS segments", "A (primary) is a live master playlist " +
		"that FFmpeg writes with its audio in a separate rendition (`-var_stream_map` with an audio group: " +
		"EXT-X-MEDIA TYPE=AUDIO with a URI; 2 s TS segments, H.264 High with B-frames, AAC): a black picture with a " +
		"white flash and a 1 kHz beep at every whole second of the source's clock. A's FFmpeg is restarted every " +
		"20 s three media sequence numbers before its last segment, with new segment names and no discontinuity " +
		"tag (a small sequence reset). B (backup) is an HTTP media playlist whose segment URLs are HTTPS, so the " +
		"agent moves it to a worker. 60 s in, A's FFmpeg is frozen. Expected: the audio rendition is read and " +
		"merged (every flash has its beep within one frame, 40 ms), every reset is a joint (no stall, no failure " +
		"before the freeze), 0 decode errors, DTS never back; after the freeze B plays from a worker over HTTPS; " +
		"viewers stay connected."},
	"restart": {"4. Agent restart", "One source. 15 s in, the agent gets SIGTERM; it is started again 2 s later. " +
		"The recording clients reconnect on their own (the MPEG-TS client in a loop, as a player would). " +
		"Expected: both viewers get the channel back within seconds."},
}

var eventTags = map[string]string{
	"pause":            "source paused",
	"unpause":          "source unpaused",
	"primary_kill":     "primary killed",
	"primary_start":    "primary started",
	"agent_kill":       "agent stopped",
	"agent_start":      "agent started",
	"upgrade_start":    "upgrade started",
	"upgrade_done":     "upgrade done",
	"ffmpeg_processes": "FFmpeg processes",
	"ffmpeg_left":      "FFmpeg pid files left",
	"primary_freeze":   "primary playlist frozen",
	"requests_a":       "requests to A",
	"source_starts":    "A's FFmpeg starts",
	"requests_b":       "requests to B",
	"workers":          "worker sessions",
}

// Stretches without data drawn in the timeline: an MPEG-TS viewer gets data
// all the time; an HLS client gets a whole segment every few seconds.
const (
	tsSilence  = 3000 // ms
	hlsSilence = 9000
)

// errFailed: the report is written, a scenario failed (exit status 3).
var errFailed = errors.New("a scenario failed")

type check struct {
	Name   string
	OK     bool
	Detail string
}

type scenarioResult struct {
	Name     string
	Info     scenarioInfo
	Start    int64
	Stop     int64
	Events   []event
	TS, HLS  recStats
	TSC, HLC clientStats
	Samples  []Sample
	Checks   []check
}

func (r scenarioResult) pass() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return len(r.Checks) > 0
}

func report(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	work := fs.String("work", "", "run work directory")
	out := fs.String("out", "", "evidence folder (report.md and SVGs)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	meta, err := readMeta(filepath.Join(*work, "meta.txt"))
	if err != nil {
		return err
	}
	var results []scenarioResult
	for _, name := range strings.Fields(meta["scenarios"]) {
		r, err := analyzeScenario(filepath.Join(*work, name), name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		tl := timeline{Title: r.Info.Title, Start: r.Start, Stop: r.Stop, Events: r.Events,
			TS: r.TSC, HLS: r.HLC, Samples: r.Samples, EventTag: eventTags}
		if err := os.WriteFile(filepath.Join(*out, name+"-timeline.svg"), []byte(tl.SVG()), 0o644); err != nil {
			return err
		}
		results = append(results, r)
	}
	md := renderReport(meta, results, *out)
	if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(md), 0o644); err != nil {
		return err
	}
	verdict := "pass"
	for _, r := range results {
		if !r.pass() {
			verdict = "fail"
		}
		fmt.Printf("%s: %s\n", r.Name, passText(r.pass()))
	}
	fmt.Printf("verdict: %s\n", verdict)
	if verdict != "pass" {
		return errFailed
	}
	return nil
}

func readMeta(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			m[k] = v
		}
	}
	return m, sc.Err()
}

func analyzeScenario(dir, name string) (scenarioResult, error) {
	r := scenarioResult{Name: name, Info: scenarioText[name]}
	if r.Info.Title == "" {
		r.Info.Title = name
	}
	var err error
	if r.Events, err = readEvents(filepath.Join(dir, "events.log")); err != nil {
		return r, err
	}
	var ok1, ok2 bool
	r.Start, ok1 = firstEvent(r.Events, "start")
	r.Stop, ok2 = firstEvent(r.Events, "stop")
	if !ok1 || !ok2 {
		return r, fmt.Errorf("events.log needs start and stop")
	}
	if r.TS, err = readRecording(dir, "ts"); err != nil {
		return r, err
	}
	if r.HLS, err = readRecording(dir, "hls"); err != nil {
		return r, err
	}
	if r.TSC, err = readClient(filepath.Join(dir, "ts.progress"), r.Start, r.Stop, tsSilence); err != nil {
		return r, err
	}
	if r.HLC, err = readClient(filepath.Join(dir, "hls.progress"), r.Start, r.Stop, hlsSilence); err != nil {
		return r, err
	}
	if r.Samples, err = readSamples(filepath.Join(dir, "status.jsonl")); err != nil {
		return r, err
	}
	r.Checks = criteria(r)
	return r, nil
}

// criteria are the pass/fail rules: docs/stream-engine.md "Verified with real
// codecs" and the 2.0 plan targets (no decode errors, the MPEG-TS viewer stays
// connected through a gap, the HLS playlist keeps moving).
func criteria(r scenarioResult) []check {
	var cs []check
	add := func(name string, ok bool, detail string) { cs = append(cs, check{name, ok, detail}) }
	add("No decode errors (MPEG-TS and HLS recordings)", r.TS.Errors == 0 && r.HLS.Errors == 0 && r.TS.Parts > 0 && r.HLS.Parts > 0,
		fmt.Sprintf("TS %d, HLS %d errors; %d and %d recorded parts", r.TS.Errors, r.HLS.Errors, r.TS.Parts, r.HLS.Parts))
	firstSeq := r.Start
	if s, ok := firstSample(r.Samples, r.Start, func(s Sample) bool { return s.PlSeq >= 0 }); ok {
		firstSeq = s.T
	}
	stuck := playlistStuck(r.Samples, firstSeq, r.Stop)
	limit := 6.0 // seconds without a new segment; at least twice the target duration
	for _, s := range r.Samples {
		limit = max(limit, 2*float64(s.PlTarget))
	}
	switch r.Name {
	case "steady", "pause", "switch", "upgrade", "playout", "hls-source", "hls-audio":
		add("DTS never goes back (per stream)", r.TS.Backwards == 0 && r.HLS.Backwards == 0,
			fmt.Sprintf("TS %d, HLS %d backward steps", r.TS.Backwards, r.HLS.Backwards))
		add("MPEG-TS viewer stays connected", r.TSC.Connects == 1 && len(r.TSC.Exits) == 0,
			fmt.Sprintf("%d connection(s), %d ended early", r.TSC.Connects, len(r.TSC.Exits)))
		add(fmt.Sprintf("HLS playlist keeps moving (a new segment at least every %.0f s, twice the target duration)", limit), stuck <= limit,
			fmt.Sprintf("longest without a new segment: %.1f s", stuck))
	}
	switch r.Name {
	case "steady":
		wall := float64(r.Stop-r.Start) / 1000
		add("Both recordings cover the run", r.TS.Duration >= wall-5 && r.HLS.Duration >= wall-8,
			fmt.Sprintf("run %.0f s; TS %.1f s, HLS %.1f s", wall, r.TS.Duration, r.HLS.Duration))
		add("No video DTS gap over 1 s", r.TS.MaxVideoGap <= 1 && r.HLS.MaxVideoGap <= 1,
			fmt.Sprintf("largest: TS %.3f s, HLS %.3f s", r.TS.MaxVideoGap, r.HLS.MaxVideoGap))
	case "playout":
		wall := float64(r.Stop-r.Start) / 1000
		add("Both recordings cover the run", r.TS.Duration >= wall-5 && r.HLS.Duration >= wall-8,
			fmt.Sprintf("run %.0f s; TS %.1f s, HLS %.1f s", wall, r.TS.Duration, r.HLS.Duration))
		add("No video DTS gap over 1 s (the file changes included)", r.TS.MaxVideoGap <= 1 && r.HLS.MaxVideoGap <= 1,
			fmt.Sprintf("largest: TS %.3f s, HLS %.3f s", r.TS.MaxVideoGap, r.HLS.MaxVideoGap))
		end := lastSample(r.Samples)
		minJoints := uint64(wall/7) - 1 // one per file change (7 s files)
		add("Every file change joined, no source failure", end.Joints >= minJoints && end.Failures == 0 && end.Stalls == 0,
			fmt.Sprintf("%d joints (at least %d expected), %d failures, %d stalls", end.Joints, minJoints, end.Failures, end.Stalls))
		procs, _ := eventDetail(r.Events, "ffmpeg_processes")
		left, _ := eventDetail(r.Events, "ffmpeg_left")
		add("One FFmpeg running (sampled at the end), no pid file left after the agent stopped", procs == "1" && left == "0",
			fmt.Sprintf("FFmpeg processes at the end: %s; pid files left: %s", orNone(procs), orNone(left)))
	case "hls-source":
		freeze, _ := firstEvent(r.Events, "primary_freeze")
		before, _ := lastBefore(r.Samples, freeze)
		starts, _ := eventDetail(r.Events, "source_starts")
		add("Discontinuities joined, no failure before the freeze", before.Active == "A" && before.Failures == 0 && before.Joints >= 2,
			fmt.Sprintf("before the freeze: source %q, %d joints (A's FFmpeg started %s times), %d failures", before.Active, before.Joints, orNone(starts), before.Failures))
		reqs, _ := eventDetail(r.Events, "requests_a")
		var master, v0, v1, key int
		fmt.Sscanf(reqs, "master %d v0 %d v1 %d key %d", &master, &v0, &v1, &key)
		add("Highest variant read, AES-128 key fetched", master >= 1 && v0 > 0 && v1 == 0 && key >= 1,
			"requests to A: "+orNone(reqs))
		b, okB := firstSample(r.Samples, freeze, func(s Sample) bool { return s.Active == "B" })
		end := lastSample(r.Samples)
		add("Stall detected and backup B takes over within 15 s", okB && b.T-freeze <= 15000 && end.Stalls >= 1 && end.Active == "B",
			fmt.Sprintf("B active %s after the freeze; %d stalls; at the end: source %q", afterText(float64(b.T-freeze)/1000, okB), end.Stalls, end.Active))
		ls := r.TSC.longestSilence(r.Stop)
		add("MPEG-TS gap at most 10 s", ls <= 10, "longest without data: "+fmtSec(ls))
	case "hls-audio":
		freeze, _ := firstEvent(r.Events, "primary_freeze")
		before, _ := lastBefore(r.Samples, freeze)
		starts, _ := eventDetail(r.Events, "source_starts")
		add("Sequence resets joined, no failure before the freeze", before.Active == "A" && before.Failures == 0 && before.Stalls == 0 && before.Joints >= 2,
			fmt.Sprintf("before the freeze: source %q, %d joints (A's FFmpeg started %s times), %d failures, %d stalls",
				before.Active, before.Joints, orNone(starts), before.Failures, before.Stalls))
		reqs, _ := eventDetail(r.Events, "requests_a")
		var master, video, audio, audioSegs int
		fmt.Sscanf(reqs, "master %d video %d audio %d audio_segments %d", &master, &video, &audio, &audioSegs)
		add("Audio rendition read (its playlist and segments)", master >= 1 && video > 0 && audio > 0 && audioSegs > 0,
			"requests to A: "+orNone(reqs))
		add("A/V in sync: every flash with its beep within one frame (40 ms)", r.TS.AVMatched >= 30 && r.TS.AVMaxOff <= 0.040 && r.HLS.AVMatched >= 20 && r.HLS.AVMaxOff <= 0.040,
			fmt.Sprintf("TS %d flashes, largest offset %.0f ms, %d without a beep; HLS %d flashes, largest %.0f ms, %d without a beep",
				r.TS.AVMatched, r.TS.AVMaxOff*1000, r.TS.AVMissing, r.HLS.AVMatched, r.HLS.AVMaxOff*1000, r.HLS.AVMissing))
		b, okB := firstSample(r.Samples, freeze, func(s Sample) bool { return s.Active == "B" })
		end := lastSample(r.Samples)
		reqB, _ := eventDetail(r.Events, "requests_b")
		var plB, segB int
		fmt.Sscanf(reqB, "playlist %d https_segments %d", &plB, &segB)
		workers, _ := eventDetail(r.Events, "workers")
		add("Backup B (HTTP playlist, HTTPS segments) plays from a worker within 15 s", okB && b.T-freeze <= 15000 && end.Active == "B" && segB > 0 && workers != "" && workers != "0",
			fmt.Sprintf("B active %s after the freeze; requests to B: %s; worker sessions at the end: %s", afterText(float64(b.T-freeze)/1000, okB), orNone(reqB), orNone(workers)))
		ls := r.TSC.longestSilence(r.Stop)
		add("MPEG-TS gap at most 10 s", ls <= 10, "longest without data: "+fmtSec(ls))
	case "pause":
		pause, _ := firstEvent(r.Events, "pause")
		unpause, _ := firstEvent(r.Events, "unpause")
		_, slate := firstSample(r.Samples, pause, func(s Sample) bool { return s.Slate && s.T <= unpause+5000 })
		end := lastSample(r.Samples)
		add("HLS carries slate during the gap", slate && end.SlateSegments > 0,
			fmt.Sprintf("slate seen: %v; slate segments: %d", slate, end.SlateSegments))
		dTS, okTS := r.TSC.dataAfter(unpause)
		dHLS, okHLS := r.HLC.dataAfter(unpause + 2000)
		add("Live again after the gap (TS data within 10 s, HLS within 15 s of unpause)", okTS && dTS <= 10 && okHLS && dHLS <= 15,
			fmt.Sprintf("TS %s, HLS %s after unpause", afterText(dTS, okTS), afterText(dHLS+2, okHLS)))
		add("Channel on its source, slate ended", end.Active == "A" && !end.Slate,
			fmt.Sprintf("at the end: source %q, slate %v", end.Active, end.Slate))
	case "switch":
		kill, _ := firstEvent(r.Events, "primary_kill")
		start, _ := firstEvent(r.Events, "primary_start")
		b, okB := firstSample(r.Samples, kill, func(s Sample) bool { return s.Active == "B" })
		add("Backup B takes over within 10 s", okB && b.T-kill <= 10000,
			fmt.Sprintf("B active %s after the kill", afterText(float64(b.T-kill)/1000, okB)))
		a, okA := firstSample(r.Samples, start, func(s Sample) bool { return s.Active == "A" })
		add("Primary A back once it is up (retry every 5 min)", okA,
			fmt.Sprintf("A active %s after it was started", afterText(float64(a.T-start)/1000, okA)))
		ls := r.TSC.longestSilence(r.Stop)
		add("MPEG-TS gap at most 10 s", ls <= 10, "longest without data: "+fmtSec(ls))
	case "upgrade":
		done, okDone := eventDetail(r.Events, "upgrade_done")
		f := strings.Fields(done) // "old <pid> new <pid> <version>"
		_, perr := strconv.Atoi(f[min(3, len(f)-1)])
		okProc := okDone && len(f) >= 4 && f[0] == "old" && f[2] == "new" && perr == nil && f[1] != f[3]
		add("A new agent process took over", okProc, "upgrade: "+orNone(done))
		listens, _ := eventDetail(r.Events, "source_listens")
		add("Source connection kept (no reconnect to the HTTPS source)", listens == "1",
			fmt.Sprintf("the source served %s connection(s)", orNone(listens)))
		add("HLS client keeps its session (no new connection)", r.HLC.Connects == 1 && len(r.HLC.Exits) == 0,
			fmt.Sprintf("%d connection(s), %d ended early", r.HLC.Connects, len(r.HLC.Exits)))
		ls := r.TSC.longestSilence(r.Stop)
		add("MPEG-TS gap at most 3 s (progress is sampled once a second)", ls <= 3, "longest without data: "+fmtSec(ls))
	case "restart":
		start, _ := firstEvent(r.Events, "agent_start")
		kill, _ := firstEvent(r.Events, "agent_kill")
		dTS, okTS := r.TSC.dataAfter(start)
		add("MPEG-TS viewer reconnects and gets data within 10 s", okTS && dTS <= 10,
			fmt.Sprintf("%s after the agent started; %d connection(s)", afterText(dTS, okTS), r.TSC.Connects))
		dHLS, okHLS := r.HLC.dataAfter(start)
		add("HLS viewer gets data within 20 s", okHLS && dHLS <= 20,
			fmt.Sprintf("%s after the agent started; %d connection(s)", afterText(dHLS, okHLS), r.HLC.Connects))
		before, _ := lastBefore(r.Samples, kill)
		after, okAfter := firstSample(r.Samples, start, func(s Sample) bool { return s.PlSeq >= 0 })
		end := lastSample(r.Samples)
		add("HLS media sequence never goes back across the restart",
			okAfter && after.head() > before.head() && end.head() > after.head(),
			fmt.Sprintf("newest segment before %d, first after %d, at the end %d", before.head(), after.head(), end.head()))
		stuckAfter := playlistStuck(r.Samples, after.T, r.Stop)
		add(fmt.Sprintf("HLS playlist moving after the restart (a new segment at least every %.0f s)", limit), okAfter && stuckAfter <= limit,
			fmt.Sprintf("longest without a new segment after the restart: %.1f s", stuckAfter))
	}
	return cs
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func lastBefore(ss []Sample, t int64) (Sample, bool) {
	var out Sample
	ok := false
	for _, s := range ss {
		if s.T >= t {
			break
		}
		if s.PlSeq >= 0 {
			out, ok = s, true
		}
	}
	return out, ok
}

func afterText(v float64, ok bool) string {
	if !ok {
		return "never"
	}
	return fmt.Sprintf("%.1f s", v)
}

func passText(ok bool) string {
	if ok {
		return "pass"
	}
	return "FAIL"
}

func renderReport(meta map[string]string, rs []scenarioResult, out string) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	overall := true
	for _, r := range rs {
		overall = overall && r.pass()
	}
	w("# Stream engine with real codecs: %s\n\n", meta["date"])
	w("Verdict: **%s** (%d scenarios). Produced by `scripts/evidence/run.sh` of IPTVOS/iptvos (#28) in one run; "+
		"nothing in this folder was edited by hand.\n\n", passText(overall), len(rs))
	w("| Scenario | Verdict |\n|---|---|\n")
	for _, r := range rs {
		w("| [%s](#%s) | %s |\n", r.Info.Title, anchor(r.Info.Title), passText(r.pass()))
	}
	w("\n## What ran\n\n")
	w("- Code: IPTVOS/iptvos `%s` (%s), `iptv-agent` built with %s, standalone mode, on %s.\n", meta["commit"], meta["branch"], meta["go"], meta["os"])
	w("- Sources and clients: Docker image `%s` (%s), Docker %s.\n", meta["image"], meta["ffmpeg"], meta["docker"])
	w("- Sources: FFmpeg test patterns, 1280×720, 25 fps, H.264 (libx264, High, 2 B-frames, GOP 50 = 2 s, " +
		"no scene cut, 2.5 Mbit/s) and AAC-LC stereo 48 kHz 128 kbit/s, MPEG-TS over HTTP (`-listen 1` in a " +
		"restart loop, one container per source; over HTTPS with a self-signed test certificate in the upgrade " +
		"scenario, so an `iptv-worker` reads it). A: `testsrc2` with a 1 kHz tone, labelled `A PRIMARY`; " +
		"B: `testsrc` with a 440 Hz tone, labelled `B BACKUP`.\n")
	w("- Viewers: per scenario one FFmpeg client records `/live/<id>.ts` and one `/live/<id>.m3u8` " +
		"(`-c copy` to MPEG-TS, `-progress` every second, stamped with the wall clock). A poller reads " +
		"`/status.json` and the HLS media playlist every second.\n")
	w("- Analysis: `ffmpeg -v error -i <rec> -f null -` for decode errors; `ffprobe` packets for counts, " +
		"keyframes and DTS steps; frame mosaics with one frame every few seconds (FFmpeg `fps`, `tile`, " +
		"recording time in the corner). Every scenario starts a fresh agent and fresh sources.\n")
	w("- Not covered: RTSP sources, real players, real channels (by design: synthetic patterns only).\n\n")
	w("Timelines: x is wall time since the clients started; the top chart is what each client received per " +
		"second; lanes show the source the agent plays (from `/status.json`), HLS slate, and stretches of 3 s " +
		"or more in which a client received nothing (black dot: a connection ended). The HLS client reads whole " +
		"segments, so its line is bursty.\n\n")
	for _, r := range rs {
		w("## %s\n\n%s Run length %.0f s.\n\n", r.Info.Title, r.Info.What, float64(r.Stop-r.Start)/1000)
		w("Verdict: **%s**\n\n", passText(r.pass()))
		for _, c := range r.Checks {
			mark := "pass"
			if !c.OK {
				mark = "**FAIL**"
			}
			w("- %s: %s (%s)\n", mark, c.Name, c.Detail)
		}
		w("\n![%s timeline](%s-timeline.svg)\n\n", r.Name, r.Name)
		w("| | MPEG-TS | HLS |\n|---|---|---|\n")
		w("| Connections | %d | %d |\n", r.TSC.Connects, r.HLC.Connects)
		w("| Recorded parts with data | %d | %d |\n", r.TS.Parts, r.HLS.Parts)
		w("| Recorded duration | %.1f s | %.1f s |\n", r.TS.Duration, r.HLS.Duration)
		w("| Video / audio packets | %d / %d | %d / %d |\n", r.TS.Video, r.TS.Audio, r.HLS.Video, r.HLS.Audio)
		w("| Keyframes | %d | %d |\n", r.TS.Keyframes, r.HLS.Keyframes)
		w("| Decode errors | %d | %d |\n", r.TS.Errors, r.HLS.Errors)
		w("| Largest DTS step video / audio | %.3f / %.3f s | %.3f / %.3f s |\n", r.TS.MaxVideoGap, r.TS.MaxAudioGap, r.HLS.MaxVideoGap, r.HLS.MaxAudioGap)
		w("| DTS steps back or repeated | %d | %d |\n", r.TS.Backwards, r.HLS.Backwards)
		w("| Longest wall time without data | %s | %s |\n\n", fmtSec(r.TSC.longestSilence(r.Stop)), fmtSec(r.HLC.longestSilence(r.Stop)))
		end := lastSample(r.Samples)
		w("Agent at the end (`/status.json`): source %q, joints %d, source switches %d, stalls %d, source failures %d, "+
			"HLS slate segments %d, media sequence %d, %d segments in the playlist, %d discontinuities in it.\n\n",
			end.Active, end.Joints, end.Switches, end.Stalls, end.Failures, end.SlateSegments, end.PlSeq, end.PlSegments, end.PlDisc)
		if errs := append(append([]string{}, r.TS.ErrorLines...), r.HLS.ErrorLines...); len(errs) > 0 {
			w("First decode errors:\n\n")
			for _, e := range errs {
				w("    %s\n", e)
			}
			w("\n")
		}
		for _, k := range []string{"ts", "hls"} {
			img := r.Name + "-" + k + ".png"
			if _, err := os.Stat(filepath.Join(out, img)); err == nil {
				w("%s recording, one frame every %s s:\n\n![%s %s frames](%s)\n\n", strings.ToUpper(k), meta[r.Name+"_mosaic_every"], r.Name, k, img)
			}
		}
	}
	return b.String()
}

// anchor is GitHub's heading anchor for simple ASCII headings.
func anchor(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(h) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}
