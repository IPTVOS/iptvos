# Stream engine

IPTV OS 2.0 runs one stream agent per server. The agent reads channel sources itself (no FFmpeg on the main path),
keeps one continuous MPEG-TS output across source changes and serves viewers from a small buffer that starts at
the last keyframe. This page describes what is built.

## Phase 1

| Package | What it does |
|---|---|
| `internal/engine/ts` | MPEG-TS packet, PES and PSI helpers; keyframe detection (H.264, HEVC, MPEG-2, MPEG-4 part 2) |
| `internal/engine/norm` | One continuous output from any number of source sessions: own PAT/PMT on fixed PIDs (PMT 0x1000, streams from 0x100), PMT version up when the streams change, the source's PCR/PTS/DTS kept with one constant offset per joint (chosen so the keyframe comes after the last DTS, the last shown picture's PTS and the last PCR), continuity counters rewritten, nothing before a session's first keyframe. After a joint a stream whose timestamps lag the keyframe (audio muxed ahead) drops its PES packets until it is past what it already sent, so no PID goes back in time. A PCR on a PCR-only PID (or on a stream not passed) goes out as adaptation-field-only packets on 0x1FF. Codecs without keyframe rules (VC-1, AVS) start on the random access indicator; audio-only programs get a start point about every second. A jump of the source clock inside one connection (more than 10 s forward or 1 s back: encoder restart, looped file) is joined like a new session |
| `internal/engine/buffer` | The channel buffer: the newest GOP, the GOP before it for one second after a new keyframe, never more than the cap (32 MB per channel; a GOP longer than that loses its start point); pooled pages, no allocation per packet. A new viewer starts at the newest keyframe; while that is younger than one second, at the one before it (`NewEarlyReader`: the player has a full GOP at once; kept 5 s for it, never across a joint or more than 5 s back; not for relays, recorders and HLS outputs that go on). With a start buffer the viewer begins seconds further back (`Prebuffer`, `NewReaderBehind`; "Zapping" below). A player whose connection pauses keeps its place up to 12 s back (`Lag`, `Reader.Hold`), within the cap and a quarter of the buffer budget for all channels together; this costs memory only while one is behind, and no channel is refused for it. Further behind, or with that memory used up, it jumps to the newest; the report counts the jumps per session (`skips`). Readers are woken for 64 KB of new output or every 20 ms, not for every batch of the source (`Flush`); the first start point wakes at once |
| `internal/engine/source` | Native HTTP(S) MPEG-TS reader (RTSP and RTSPS: phase 2a, below): resync, stall detection (1.5 s with viewers, 2.5 s without; longer by what a source that sends in bursts sent ahead of real time, by its PCR, at most 20 s; before the first data 4 s, 10 s for an only source; an only source that stalled within the last minutes gets 8 s), a source that keeps sending far faster than real time is read at real time; a start whose main source sends nothing for 1.2 s, or no picture for 3 s, opens the first backup beside it and the first picture plays (`channel/race.go`, `Channel.Race`: a free provider slot only, never on a relay, off with the setting `engine_early_backup`), 404/410 = dead, everything else = try again, DNS on every connection with the last good answer kept 30 s. A source with a bad URL, a control character in a header, User-Agent or cookie, or a hop/framing header is a configuration error (refused at config load, dead at run time), not retried. Every packet is checked and what is wrong is counted ([Damaged sources](#damaged-sources-internalenginetsaligngo-sourcecountersgo-channelinputgo)). A session has a cookie jar of its own: a cookie that an answer on the way sets (a login that redirects to the stream) goes with the requests that follow it, to the hosts the jar's rules give it to; the source's own `Cookie` header is sent as before, and the standard library leaves it out when a redirect leads to another domain |
| `internal/engine/channel` | Source order and rules: 404 → next source and breaker; other failures → the same source once more, then the next; three failures in a row that span at least 2 min → breaker (30 min, then 60 min), so a short outage never opens it; when every breaker is open and viewers are attached, the soonest source is tried every 30 s; a channel that is held (recorded, Live) and that nobody watches asks ever more rarely, for ever (`held.go`, "Live channels" below); a round of sources without data pauses 1, 2, 5, 10 s. The primary source is tried 5 min after it was last read and every 5 min from then on, in the background and also when the playing source keeps ending in between, and takes over at its first keyframe while the playing source keeps playing; without a keyframe in 15 s the attempt is given up (a failed source is replaced at once). Idle stop 60 s after the last viewer, never with a viewer. What a channel finds out outlives it (`memory.go`): a source that brought nothing is passed over for 5 min when the channel starts anew, and the primary is due again when they are over; not when every source failed, when Main starts or restarts the channel by hand, when the source is read in another way now, or when only the provider had no free connection. A source that answers 200 and then sends not one byte is tried once more; after the second such answer in a row the next source plays, whatever was tried before. Its breaker follows the rule of every failure (`source.Empty`) |
| `internal/engine/channel/swap.go` | `Config.LeavePoor`: a source whose picture stands still or whose sound is gone (the quality meter, 10 s) for 20 s more is judged against the next one, opened beside it with a free connection only. That one takes over when its picture moved over a whole window and its sound is there; else nothing changes for 10 min. A main source left this way is judged before it takes over again. A source whose packets are damaged all the time is poor as well (`channel/input.go`, [Damaged sources](#damaged-sources-internalenginetsaligngo-sourcecountersgo-channelinputgo)) |
| `internal/engine/admission` | A new channel is refused when less than 20 % of the buffer budget or of the machine's memory would stay free; a channel that started less than 30 s ago counts at least 6 MB, so a burst of new channels is held back, an older one with what its buffer holds and a margin. Live channels leave a part free ("Live channels" below) |
| `internal/engine/agent`, `cmd/iptv-agent` | HTTP: `GET /live/<id>.ts` (MPEG-TS; the connection stays open through a source gap and closes after 30 s without data), `GET /metrics` (Prometheus), `GET /healthz` |
| Status page (`internal/engine/agent/status.go`) | `GET /status` (HTML, refreshes every 5 s, light and dark) and `GET /status.json`: channels, state, viewers, uptime, every source with its active/breaker state and last error, failures, stalls, joints, buffer, the last failure and when; agent totals. Source addresses are shown as scheme and host only, never the path (provider credentials often sit there) |
| `cmd/iptv-testsrc` | Synthetic test channels for local development and load tests (`/ch/<n>.ts`, `/dead`, `/flaky`, `/stall`, `/short`; for bench runs the chaos routes `/silent`, `/restart`, `/jump`, HTTPS and `GET /events`, see [bench.md](bench.md); damaged and protected sources from `tstest.Faults`: `/torn`, `/flip`, `/lose`, `/wide192`, `/wide204`, `/cookie`, `/empty` and, as HLS with addresses that run out, `/token/<n>/master.m3u8` and `/token/<n>/index.m3u8`) |

### Zapping: the start buffer

What a viewer feels after a channel change is the time until the player plays, not the time to the first byte. Most
players on TVs, boxes and phones hold two to three seconds of media before they show a picture. A viewer who gets the
newest GOP and then the live stream has to wait until those seconds have arrived at the speed of the channel.

`Options.StartBuffer` (`start_buffer` in a channel's config and in Main's `channels` message; seconds, `-1` automatic,
`0` off) gives a new viewer of a **running** channel those seconds in one piece:

- **Where a viewer begins** (`buffer.NewReaderBehind`): at the newest start point that is at least the start buffer
  old. With a keyframe every 2 s and 3 s the viewer has 3 to 5 s in hand and stays that far behind live. Never before
  a joint (another source's picture), and never at a start point older than twice the start buffer (5 s at least):
  where keyframes are that rare the viewer begins at the newest one. Where it begins depends only on what the buffer
  holds, so a player that connects twice (a probe, then the play) is as far behind the second time as the first.
- **Memory.** The buffer keeps the start point the next viewer would get and everything after it
  (`buffer.Prebuffer`): the start buffer plus up to one GOP, at 8 Mbit/s and a GOP of 2 s three to five megabytes
  with 3 s and five to seven with Automatic, where it was two to three. It stays within the channel's cap (32 MB), what does not fit is less, and it counts in admission like
  the rest of the buffer. A viewer that takes its seconds slowly keeps its place by the rule of viewers that are
  behind (12 s on top of the start buffer, `Lag`).
- **Cold start.** A channel that is not running starts as before: the source race, the first keyframe to every
  waiting viewer at once. Nothing waits for the buffer to fill; the first viewers get what there is. A channel that
  is Live (`keep_running`, below) is warm for its first viewer.
- **Automatic** (`-1`, the panel's default) is 3 s: the smallest of the panel's choices with which a player that wants
  2.5 s plays at once whatever the GOP length (bench, below). One small table has other players on Automatic
  (`agent/startbuffer.go`, by User-Agent): FFmpeg's reader, which many apps play with, and mpv, which uses it, get 5 s,
  because that reader takes up to five seconds of a stream before it gives the first picture ([bench.md](bench.md),
  "FFmpeg players"); VLC holds one second, which the GOP before the newest gives it already, and gets none. The
  buffer of a channel on Automatic keeps 5 s (`Options.StartKeep`). An unknown player gets the 3 s; a fixed number of
  seconds is for every player.
- **Who gets none.** Relays between servers (`Attach`), recorders (`Tap`), Minute Delay (its viewers read the recording), the
  FFmpeg encode of a visible fingerprint and its viewers (their copy has its own buffer), a viewer that an upgrade
  hands over (it goes on where it was), and a restreamer's line: Main adds `edge=1` to its MPEG-TS address and the
  agent carries it over the redirect to the session. Direct Stream has no buffer.
- **HLS.** A new output of a running channel begins the start buffer back too (`TapEarly`), so its first segments are
  written at once, and the first playlist is answered when the segmenter has read all of it, not after its first
  segment alone. Nothing else changes: no `EXT-X-START` (a start nearer to live than three target durations is what
  RFC 8216 warns against, and an output that runs already lists six segments), no shorter first segment (a player
  would have less than a target duration in hand and stop once).
- **The rest.** The setting follows a running channel without a restart (`SetSources`), also when it is switched off.
  The invisible fingerprint marks what a viewer is sent, whatever it begins with. A source switch, leaving a poor
  source and the return to the main source are joints: the next viewers begin at or after them.

The panel's setting is **Settings › Streaming › Start buffer**, a channel's own is in its **Advanced** card.

Measured with a player that wants 2.5 s ([bench.md](bench.md), "Channel changes"): on a running channel it plays
within milliseconds instead of after 0.3 to 1.4 s, and is 1.5 to 2 s further behind live; a cold start is as before.

**The viewer loop** (`agent.serveLive`, `buffer.Flush`): the buffer wakes its readers when 64 KB are new or 20 ms
after the last wake, not for every piece the source delivered, so a viewer is a few larger writes and not many small
ones (about a third of the processor time per viewer with a source that arrives in small pieces). The first start
point of a channel wakes at once, and a reader that is not waiting reads what is there, so a new viewer's first
bytes are never held back. The write deadline of a viewer is renewed once a second (a viewer that takes nothing is
ended after the write timeout plus at most that second), and a reader keeps one timer for its waits.

Not in phase 1: TLS/RTSP worker processes, HLS output and slate (phase 2, both below); seed tree, tokens, the Main connection
and the link's admission rules (phase 3). HTTPS sources moved to worker processes in phase 2a.

Measured (Apple M-series, one core, `go test -bench Pipeline ./internal/engine/norm/`): one second of an
~8 Mbit/s channel goes through the normalizer into the buffer in about 0.3 ms, with no allocation per packet.

## Phase 2a: source workers (TLS and RTSP)

HTTPS, RTSP and RTSPS sources are read by small worker processes (`cmd/iptv-worker`, a static Go binary,
`CGO_ENABLED=0`), so an agent restart or upgrade drops no source connection (an RTSP session cannot be handed
over to another process). Plain HTTP stays in the agent. The routing is by URL scheme (`worker.Uses`).

| Part | What it does |
|---|---|
| `internal/engine/worker` (`Server`) | The worker's side. It runs `source.Reader` per session, so stall detection, 404/410 dead vs transient, DNS per connection with the 30 s fallback and header validation are the same as in the agent. Up to 50 sessions per worker (`per_worker`) |
| `internal/engine/worker` (`Pool`) | The agent's side: starts workers, places sessions (fullest worker with room first), re-attaches after a restart, stops idle workers (30 s empty), applies quarantine. `Pool.Runner(channel)` is the channel's `channel.Runner`: HTTPS, RTSP and RTSPS to a worker, the rest in-process |
| `internal/engine/source` (`rtsp.go`) | The RTSP reader (see below); the worker turns the RTSP session into MPEG-TS on the session's data socket, so the agent's pipeline is the same as for HTTP |
| `cmd/iptv-worker` | The worker program. Sets its own `RLIMIT_AS` (Linux, default 2048 MB: a static Go binary maps about 1.3 GB of address space at start), `GOGC=50`, ignores SIGPIPE/SIGHUP/SIGINT, ends on SIGTERM |

**RTSP and RTSPS** (`gortsplib/v5` client, `mediacommon/v2` MPEG-TS muxer, both MIT):

- Transport: RTP interleaved over the RTSP TCP connection (no UDP; RTSPS is RTSP over TLS, trusting the system
  roots and the workers' `ca_file`). Credentials come from the URL's user info (basic or digest). DNS goes through
  the same resolver as HTTP (on every connection, the last good answer kept 30 s). The source's User-Agent is sent
  (without one, the client's default `gortsplib`); its cookie and extra headers are added to every request. Headers
  the client sets itself (CSeq, Session, Transport, Require, Proxy-Require, Authorization, Range, Accept) are a
  configuration error on an RTSP source.
- Tracks: the first video track (H.264 or H.265) and the first audio track (AAC as MPEG-4 audio, RFC 3640;
  MPEG-1 audio; AC-3). Other tracks are not set up. A source that offers neither is dead. A source that carries
  MPEG-TS itself (`MP2T/90000`) is passed through unchanged.
- Output: video on PID 0x100 (it carries the PCR), audio on 0x101, PAT/PMT before every keyframe (audio-only:
  audio on 0x100 with the PCR, and PAT/PMT before every audio PES, about two packets per frame). Nothing goes
  out before the first video keyframe (audio waits for it, so the PCR stays on the video PID); SPS/PPS (and VPS)
  from the SDP or the stream are repeated before every keyframe. PTS comes from the RTP timestamps (tracks aligned
  at their first packet by gortsplib), plus 10 s so DTS and PCR start positive; DTS is computed from the slice
  headers (B-frames work). The muxer writes a PCR (100 ms before the frame's DTS) at the start of every third
  video frame; when the last PCR is 50 ms or more behind a frame's, an adaptation-field-only PCR packet with that
  frame's PCR goes on the video PID just before the frame, so PCRs are at most about 90 ms apart at 25 fps (at
  frame rates below 20 fps the gap is one frame). The PTS of a frame is the RTP time of its packets; a camera that
  marks the end of a frame only by the next frame's timestamp (no marker bit) gets each frame with the next one's
  PTS (not handled). A clock jump of the source is left to the
  normalizer (joined like a new session).
- Kinds: RTSP 404/410 dead; 401, 403, 5xx, network and TLS errors transient; no RTP packet of a used track for the
  stall time is a stall; packets that make no MPEG-TS for 15 s (no keyframe, no parameter sets, audio the muxer
  cannot write) end the session as transient. MPEG-2 (LSF) audio is not muxed: the audio track stops and the video goes on.

**Runtime directory** (`workers.runtime_dir`, default `/run/iptvos/workers`, tmpfs in production; mode 0700):

```
<runtime>/<worker id>/pid        pid, written once the control socket listens
<runtime>/<worker id>/ctl.sock   control socket
<runtime>/<worker id>/<sid>.sock data socket of one session (sid: 16 hex digits)
<runtime>/<worker id>/crash      channel id of a session that panicked (quarantine attribution)
<runtime>/<worker id>/log        the worker's stderr
```

**Protocol** (version 1). Control: newline-delimited JSON, at most 64 KB per message. The agent sends `hello`
(answered with pid, worker id, dedicated channel and the running sessions with channel, spec hash, attached and
dropped batches), `open` (session id, channel, source, stall time), `stall` (new stall time: stricter with
viewers) and `close`. The worker answers `opened` and reports `ended` with the kind (`transient`, `dead`, `stall`,
`stopped`), HTTP status and error. Data: after `opened` the agent connects to `<sid>.sock` and reads raw,
packet-aligned MPEG-TS until EOF; the worker connects to the source at the first data connection, closes the data
connection when the session ends and then sends `ended`. A new connection on either socket replaces the old one.

**Survival.** `Agent.Close` (SIGTERM to the agent) detaches: it closes its sockets without `close`, so workers and
source connections stay. A worker without a data connection keeps reading and drops the data (batches queued
for a data connection that went away are dropped too, so the next agent never gets old data ahead of the gap);
while the agent is slow the reader waits up to 250 ms for room in the queue (8 batches of 16 packets) before it
drops, so a keyframe that arrives as one burst larger than the queue is not cut (#32); without a control connection for `orphan_timeout` (default 60 min) it exits,
and a session without a data connection that long ends. At start the new agent (`Agent.Resume`) re-attaches every
worker that answers, closes sessions whose channel and source (spec hash) are not in its configuration, stops
workers left empty, kills a worker that does not answer (Linux: only when `/proc/<pid>/cmdline` shows it is the
worker of that directory) and removes its directory, then starts the channels that still have a session: their
first `Run` of that source claims the session instead of connecting again. Sessions no channel claims in 2 min
are closed. The channel restarts at its first source, so a channel that was on a backup source reconnects to the
primary first; breaker state does not survive a restart. With systemd the agent unit needs `KillMode=process`
(or the workers in a unit of their own), otherwise systemd kills the workers with the agent.

**Supervision.** Each worker runs in its own process group (`Setpgid`); stop is SIGTERM to the group, SIGKILL
after 3 s, then the directory is removed. A control connection that ends without the agent stopping the worker is
a crash: its sessions end as transient (the channel retries as usual). The crash counts against the channel named
in `crash` (a session that panicked), otherwise against every channel on that worker. A channel with 3 crashes in
10 min is quarantined: its sessions go to a worker of its own (`-dedicated`), shown as `quarantined` and with its
worker pids on the status page and as `iptv_channel_quarantined` in the metrics; `iptv_agent_workers` counts the
workers. Quarantine lasts for the agent's lifetime (and across a restart while the dedicated worker still has a session). A slow agent costs dropped batches (the worker's queue is full); an agent that takes nothing for 30 s loses its data connection and the session ends as transient.
`Agent.StopWorkers` stops every worker (uninstall, tests).

**Config** (`"workers"` in the agent config): `disabled` (read HTTPS and RTSP in the agent; development only), `binary`
(default `iptv-worker` next to the agent), `runtime_dir`, `per_worker`, `orphan_timeout` (`"60m"`), `rlimit_as_mb`,
`ca_file` (extra trusted roots, PEM, for HTTPS and RTSPS). The agent refuses to start when a channel has an
HTTPS, RTSP or RTSPS source and the worker program is missing or the runtime directory is unusable.

**Measured memory** (`IPTV_WORKER_RSS=1 go test -run WorkerRSS -v ./internal/engine/worker/`, Linux arm64 in
Docker on an Apple M-series Mac, synthetic HTTPS test pattern, one worker process):

| Sessions | Bitrate each | RSS | anonymous | file-backed (binary, shared between workers) |
|---|---|---|---|---|
| 1 | 8 Mbit/s | 11.0 MB | 5.4 MB | 5.6 MB |
| 10 | 8 Mbit/s | 13.2 MB | 7.5 MB | 5.6 MB |
| 50 | 8 Mbit/s | 20.0 MB | 14.2 MB | 5.8 MB |
| 50 | 2 Mbit/s | 16.8 MB | 11.1 MB | 5.7 MB |

The 8 MB target per worker is **not met** with Go and 50 TLS sessions: the Go runtime with `net/http` and
`crypto/tls` costs about 5 MB of private memory and 6 MB of mapped program before the first session, and a TLS
session about 150–180 KB at 8 Mbit/s (TLS record buffers, read buffers, goroutine stacks, garbage between
collections). A hard Go memory limit of 6 MB brought 50 sessions down to 16.6 MB but keeps the collector running
almost all the time, so it is not used. Not measured on amd64 or on a real server. On macOS `ps` shows about
28 MB for 50 sessions (it counts more shared memory).

**RTSP** (`IPTV_WORKER_RSS=1 IPTV_WORKER_RSS_SRC=rtsp …`, same machine; synthetic H.264 and AAC from an in-process
RTSP server, interleaved TCP; 13 December 2026). The RTSP client and muxer make the program larger: its mapped part
grew from about 5.8 to 7.0–7.4 MB, so the same HTTPS run now measures 21.9 MB (50 × 8 Mbit/s) and 19.1 MB
(50 × 2 Mbit/s).

| Sessions | Bitrate each | RSS | anonymous | file-backed |
|---|---|---|---|---|
| 1 | 8 Mbit/s | 13.2 MB | 6.3 MB | 7.0 MB |
| 10 | 8 Mbit/s | 15.5 MB | 8.5 MB | 7.1 MB |
| 50 | 8 Mbit/s | 23.7 MB | 16.6 MB | 7.0 MB |
| 50 | 2 Mbit/s | 19.8 MB | 12.7 MB | 7.1 MB |

50 RTSP sessions stay under the 24 MB per 50 channels of the 2.0 plan (K-216), at 8 Mbit/s only just. An RTSP
session costs about 210 KB at 8 Mbit/s (RTP reassembly of whole access units, the muxer's copy of each access
unit, goroutines of the RTSP client, garbage between collections). Real cameras and RTSPS were not measured.

## Phase 2b: HLS output and slate

Classic HLS (RFC 8216, MPEG-TS segments; no fMP4, no LL-HLS) is the second output next to MPEG-TS
(`internal/engine/hls`, HTTP in `internal/engine/agent/hls.go`).

| URL | What |
|---|---|
| `GET /live/<id>.m3u8` | Master playlist with one variant; opens a session. `BANDWIDTH` is the highest segment bit rate in the window |
| `GET /live/<id>/index.m3u8?s=<session>` | Live media playlist (`Cache-Control: no-cache`). Without a valid `s` a new session is opened |
| `GET /live/<id>/<seq>.ts?s=<session>` | Segment (`Cache-Control: max-age=…, immutable`, Range requests). A segment that has left the window answers `302` to the live playlist (rejoin); one not written yet `404` |
| `GET /live/<id>/<key>.m3u8`, `/<key>-<seq>.ts` | The same of a lower quality, if the channel has any ("Several qualities of one channel") |

- **Segments.** The segmenter reads the channel buffer like a viewer (it does not count as one) and cuts at the
  channel's start points (PAT, PMT, keyframe), so every segment starts with PAT/PMT and a keyframe
  (`EXT-X-INDEPENDENT-SEGMENTS`). A segment is one GOP, or several whole GOPs while they are shorter than 2 s; a GOP
  longer than 30 s is cut off and the next segment starts at the next keyframe. `EXT-X-TARGETDURATION` is the
  longest segment so far rounded up; it never goes down while the output runs, but a longer segment than any
  before raises it (RFC 8216 asks for a fixed value). The real segment duration
  (mean of the source segments in the playlist) is in `/metrics` (`iptv_channel_hls_segment_seconds`), in
  `/status.json` and on the status page.
- **Window and files.** 6 segments in the playlist (config `hls.window`, at least 6). Segment files are written to
  `hls.dir` (default `/dev/shm/iptv-hls` on Linux, a tmpfs), one directory per running output, never held in the
  Go heap. A file stays one window longer after it leaves the playlist (RFC 8216 6.2.2), then it is deleted; the
  directory is removed when the channel stops.
- **Discontinuities.** A joint (new source session or clock jump; the channel marks it in the buffer), a jump of
  the segmenter's reader, the start of a slate and its end get `EXT-X-DISCONTINUITY`. The media sequence never
  goes back, `EXT-X-DISCONTINUITY-SEQUENCE` goes up as discontinuities leave the window, and when a channel
  starts again the numbering continues with a discontinuity. Media sequence numbers start at the agent's start
  time in seconds, so they also go up across agent restarts and a cached segment URL never names other content.
- **Slate.** 2 s without output data starts slate segments, written in real time until the channel has a start
  point again. No encoder is involved: the slate repeats the channel's last keyframe access unit (same codec,
  resolution and parameter sets: a frozen picture) with advancing timestamps on the channel's frame grid, two
  pictures a second, a PCR every 40 ms on the channel's PCR PID, and silent audio frames in the source's format: AAC-LC in
  ADTS (any of the 13 sample rates, channel configurations 1–7: elements without spectral data) and MPEG-1/2
  audio layers I–III (the source's header, zero bits after it). AC-3, E-AC-3, DTS, LATM, AAC other than LC and
  AAC with an in-band program config get no audio in the slate (the slate then has video only, an audio-only
  channel PCR-only segments). Limits: the picture rate of the slate is lower than the channel's; consecutive
  H.264 IDR pictures share their `idr_pic_id` and an I picture that is not an IDR (recovery point, HEVC CRA) is
  repeated as it is; HE-AAC (signalled as LC in ADTS) gets LC silence. None of this is verified on real
  players yet.
- **Timeline across a slate.** The slate continues the channel's timeline (its first picture one frame after the
  last one; each audio stream's silence from where that stream's audio ended; its PCR leads its DTS as the
  channel's last PCR did). The live output after it goes on after the slate: the HLS output adds one constant
  shift to every PCR, PTS and DTS from then on, the slate's length or more, so that every stream's next PES and
  the PCR come after what the slate wrote (the normalizer already put them after the live output's own last
  timestamps). So the HLS timeline never goes back at a slate's end, even behind its `EXT-X-DISCONTINUITY`, and no
  slate audio frame overlaps live audio (#97). Shifts add up over slates and ride along with the window at an
  agent upgrade; the MPEG-TS output has no slate and no shift.
- **Sessions.** The session id rides in the URIs (no cookie, no token yet); a media playlist requested without
  one counts as one session per client address, and at most 20,000 sessions are counted. A session counts as a viewer of the
  channel until 60 s without a request, so a channel with only HLS viewers does not idle-stop; idle stop follows
  the session's end. `iptv_channel_hls_sessions`, `iptv_channel_hls_slate`, `iptv_channel_hls_target_duration_seconds`
  and `iptv_channel_hls_disk_bytes` are in `/metrics`.

## Phase 3 groundwork: who may watch (`internal/engine/access`)

Libraries; the agent uses them in LB mode (below):

| Part | Rule |
|---|---|
| Viewer token | Signed by Main with Ed25519, so an LB can check a token but never make one (token and cache signatures carry different contexts). Names the line, the channel, the LB and the viewer's IP; lives 30 s; used once (used nonces are kept in memory: an LB that restarts within a token's 32 s could accept it once more); 2 s clock tolerance; a token issued before its line was revoked is refused |
| LB session | After the token the LB gives its own session id; 60 s without a request ends it; bound to the channel and the address. Used for HLS segments, Range requests and reconnects. The LB's own session count is the one that counts; the share check and the open are one locked step |
| No admission without Main (K-251) | An LB admits a viewer only with Main's token or a session opened by one; there is no line login on an LB. The line cache that let an LB check lines itself while Main was away (K-158: by share for 60 min, a backup LB one over) was removed on 19 Dec 2026. An agent before protocol 21 still has it, so the panel gives such an agent no channel list, no routes and no viewers (`ViewerProtocol`, the planner's and the token's eligibility); its server shows the critical issue "Update needed" (`too_old`) until it is updated |
| Reconcile | When Main is back, the newest sessions over a line's limit close softly, each at a random moment 30–90 s later (`access.Reconcile`) |

## Phase 3: the link to Main (`internal/engine/uplink`)

Library for both ends; the agent uses it in LB mode (below), the panel is wired to it later.

| Part | Rule |
|---|---|
| Main's link CA | Ed25519, made once per Main. It signs the LBs' client certificates and the control port's server certificate. The LB trusts only this CA, Main accepts only certificates it issued and still allows |
| Enrollment | Main makes a one-time code (valid 24 h) for an LB id: a secret plus the first 32 hex digits (128 bits) of the CA fingerprint. The LB makes its own key, sends the code and its public key; it accepts Main only with a server certificate for Main's host that verifies against a CA with that fingerprint (an LB's client certificate from the same CA does not pass), and it checks the answer: the pinned CA, a client certificate for its own key and LB id. Main answers with the LB's certificate, the CA, Main's token key, a fresh HMAC key (it keyed the line cache; unused since K-251) and the control URL. The LB writes them 0600, all files first under temporary names and then renamed, so key and certificate stay a pair; no root password or SSH is involved; redirects are not followed. A code is used once, also when the enrollment fails |
| Control stream | The LB connects out (TLS 1.3, its client certificate) to `GET /lb/v1/control`: newline-delimited JSON from Main, starting with the revocations and the bridge (`Hub.Hello`): `revoke`, `policy`, `close`, `cancel`, and a `ping` every 5 s (`cache`, the line cache of K-158, is retired: protocol 21 ignores it and Main sends none). One stream per LB; a newer one replaces the older. The LB drops a stream that is silent for four report intervals and reconnects after 1, 2, 5, 10, 15 s |
| Reports | Every 5 s `POST /lb/v1/report` (at most 8 MB): open sessions, channels and viewers (overshares only from agents before 21), agent version, protocol version and drain (phase 4). Main takes the LB id from the certificate, not from the body. Without a registry of allowed LBs Main admits none |
| Without Main (K-251, 19 Dec 2026, replaces K-158) | Contact means a message on the control stream (reports alone do not count), measured on the monotonic clock so a clock step changes nothing. Main counts as gone after 15 s without contact. From then on the LB admits nobody new (`503`, also with a token Main issued just before) and its running viewers play on for the bridge, then every viewer ends and every channel stops. The bridge is the operator's setting (Settings › Streaming, 0–10 min, default 5; 0 ends them as soon as Main counts as gone), sent with `policy` (protocol 21); it exists only so a restart or an update of the panel does not drop viewers. An agent that has no `policy` yet uses 5 min; an upgrade hands the bridge in force over. On a new control stream Main's revocations come before anything else (`Hub.Hello`), so lines banned or disabled meanwhile end first; while Main is connected a ban or a disable ends the line's sessions at once (`revoke`). "Cancel server" stops at once. An agent that never reached Main since its start admits nobody |

## Phase 3: the play domain's certificate (`internal/engine/certs`)

| Part | Rule |
|---|---|
| Obtain | Main runs ACME (Let's Encrypt) with HTTP-01. Before asking the CA to validate, it pushes the challenge answer to every LB over the control stream (`acme` message) and checks with a request to each LB's port 80 that all of them serve it, so whichever LB round-robin DNS gives the CA can answer; the answer is removed afterwards and expires on its own after 10 min. No DNS record is needed |
| Store on Main | The private key is kept encrypted (AES-256-GCM with a 32-byte master key outside the database) |
| Distribute | The chain and key go to the LBs over the mutual-TLS link (`cert` message). An LB checks the pair, that it is valid now and names the play domain, writes key and chain into one file `play.pem` 0600 (a temporary file, synced, then renamed: no half-replaced pair) and serves the new certificate at once; `Reload` (SIGHUP) reads it again. A broken file does not stop the LB; it starts without a certificate until Main sends one. Main re-sends the stored pair to an LB that connects |
| Renew | 30 days before expiry, checked at most hourly, each attempt limited to 5 min; when renewing fails with 21 days or less left (or no certificate), an alarm goes out. A certificate obtained but not saved is saved on the next try instead of asking the CA again |
| Serve | TLS 1.2 and up, HTTP/1.1 only (no h2 on the play domain) |

Tested against Let's Encrypt's test CA (Pebble) running in the test, with real HTTP-01 validation against an LB's challenge handler; no request goes to Let's Encrypt itself.

**Certificates for IP addresses (#182, `panel/internal/streamlink/ipcert.go`).** Without a play domain, every load
balancer whose play address is a public IP gets a certificate for that address: an ACME order with an `ip`
identifier and Let's Encrypt's `shortlived` profile (the only one that names IP addresses, about 160 hours; the
issuer's `Profile`), HTTP-01 through that server alone (the answer goes only to it, the panel checks it on its
port 80), the address in the CSR and never as the common name. Stored per server in `settings`
(`engine_ip_cert_<id>`, the key sealed), renewed with 80 hours left, sent with `cert` to that server only (it
gets no play certificate then); `engine_ip_certs` = `off` turns it off. With a play domain every server gets the
play certificate as before (round-robin DNS). The panel's own server keeps Caddy's certificate; an IP-only panel
gets one for its public IP address from Caddy itself (#192: `CADDY_PANEL_IP` from `panel_ip_cert`, ENGINE_LINK_HOST
when it is a public address; `issuer acme { profile shortlived }`, Caddy 2.10; `PANEL_IP_CERT=off` in `.env` turns
it off), so `https://<ip>` works next to `http://<ip>`; `iptvos render` writes that address as `PANEL_HTTPS_IP` into `core.env`, and Main then hands a browser on `https://<ip>` HTTPS stream addresses (no mixed content) while Caddy holds a valid certificate for it (#198, `CADDY_CERT_DIR`, above). Both tested with Pebble and the short-lived profile.

**HTTPS by itself, never forced (#192).** Every server serves its viewer routes over HTTPS (when it has a
certificate for the address) and over plain HTTP on port 80; Caddy on the panel's server makes no HTTP-to-HTTPS
redirects (`auto_https disable_redirects`; the play names' HTTP block forwards to the agent instead of redirecting).
Which one a viewer gets is `panel/internal/playscheme`: HTTPS for a browser (Sec-Fetch headers, the HTML portal's
player), our apps (user agent `IPTVOS-App`) and any client that reached the panel over HTTPS; HTTP for MAG and other
old boxes (their user agent by token: `MAG<model>`, `stbapp`, `Infomir`; every portal session, box or app, also on an
HTTPS portal, except the HTML portal's player) and unknown players; a line's **Playback address**
(`users.play_scheme`: auto, https, http, migration 0220) overrides it. The engine hands out HTTPS only where the
certificate the server reports (`Report.Cert`, protocol 20) names the address and is valid, or on Main where the
address is the panel's HTTPS one; an address with its own port stays as it is. The panel's pages are redirected to
HTTPS by the panel (`web.Panels`), and its sign-ins and panel APIs (`/api/auth/`, `/api/admin/`, `/api/reseller/`,
`/api/account/`), the billing API the WHMCS module calls (`/api/v1/`) and the shop (`/api/shop/`) refuse plain HTTP from the proxy (403) once `PUBLIC_URL` is HTTPS; the player API, the stream paths
and the portal stay on HTTP. An IP-only panel is not redirected (its certificate lives six days; a failed renewal
must not lock the admin out). An "HTTPS only" switch is on the roadmap.

## Phase 3: play addresses and proxy servers (#190, #191)

**Play addresses (`panel/internal/streamlink/addresses.go`, `addrhealth.go`, `addrapi.go`, migration 0217).** A load
balancer or proxy server has an ordered list of addresses (`engine_play_addresses`: `scheme://host[:port]`, enabled,
a scope: everyone, one reseller (`reseller_id`, an address the operator gave it) or countries (ISO codes),
its health and, for a domain, its own certificate). `engine_servers.play_url` stays the first enabled general address
(for everyone; relays, the play port check and the IP certificate read it), kept in step whenever the
list changes; the server form's play address replaces the first general address (never a reseller's or a country's);
a server made with a play address gets it as its first entry. The list (`PUT …/addresses`) is the
operator's alone (resellers add none, migration 0223); `DELETE …/addresses/{addr}` removes one. Every address has `tls` (migration 0222,
default on): off means HTTP only (an `https://` address becomes `http://`), no ACME attempt, and a stored certificate
leaves the server. A bare name is taken as `https://name`.

**Main's own names (`maindomains.go`, migration 0222; owner, 19 Dec 2026).** Main has the same list (the entry 0221
removed is back as its first one); without one its address is the panel's own (`withDefaults`), and emptying the list
gives that back. Its rows are stored as `http://name` (HTTP always works there; the scheme a viewer gets is chosen per
player, #192) and may be marked `panel`: only those of Main's names serve the admin and reseller panels (`MainHost`,
the host rules in `server.Public`; IP addresses and the panel's own address always do, a Settings domain with the
panel role keeps it). On a name without the mark the panels' API and sign-in (`/api/admin/`, `/api/reseller/`,
`/api/auth/`) and their pages answer 404, over HTTP and HTTPS (`mainViewerOnly`). Caddy answers for every name, so:

| Part | Rule |
|---|---|
| Check | `dns` (A/AAAA at the panel's server: its link host and PUBLIC_URL's host, also resolved, its interfaces, its control address) and `port` (80, from the panel; a server behind NAT that cannot reach its own public address passes when Caddy listens on its port 80, `Options.MainLocalHTTP`, with a remark in `last_error`); no `cert`/`tls` step: a missing certificate does not fail the address (viewers get HTTP) |
| HTTPS sites | The panel writes the names with `tls` on whose DNS check passed (a name that has its site keeps it through a failing DNS check for an hour, with or without a certificate; its since time survives a flap and a restart; a name of the play certificate is no site: Caddy serves it with that certificate, its view says `play`) to `main-sites` in its data dir, only when they change. `iptvos-playcert.path` watches it; `iptvos caddy-sync` renders (`read_main_sites`: a regular file only, 64 KiB, given up after 5 s; `main_sites`: valid host names only, no IP, without the panel's domain and the play certificate's names, at most 200) and reloads Caddy. Each name is an `https://` site with Caddy's own ACME certificate; its HTTP is the catch-all on port 80. A name that does not point here never becomes a site, so Caddy asks a CA for nothing else |
| Why Caddy's ACME | Caddy terminates TLS there and already holds the panel's and the IP certificate; it issues, renews, retries with backoff (against the CA's staging endpoint after failures), staples OCSP and works while the engine or Main's agent is down (the panel's ACME answers HTTP-01 through an agent); no key passes the database |
| Certificates seen | `CADDY_CERT_DIR` (core.env: Caddy's storage, read only, every 30 s and with each check; `<issuer>/<name>/<name>.crt`; a staging issuer, `acme-staging…`, is left out): Main hands out HTTPS for a name only while a valid certificate for it is there and the name is a site; the same for `PANEL_HTTPS_IP` (#198: an IP certificate configured but not obtained, or expired, is HTTP). Without `CADDY_CERT_DIR` (development) Main's names stay HTTP and `PANEL_HTTPS_IP` is taken as it is |
| Issues | A site or the IP-only panel's address without a valid certificate 15 min after it was listed (`cert_failed`), or one close to its end (`cert_expiring`): warnings with an incident (HTTP keeps working) |
| Resellers | A reseller's own domain (its DNS) is a CNAME to one of Main's names, or an A record to Main's address when Main has no name (owner, 20 Dec 2026; `MainTargets`, `GET /api/admin/my-domain`, `panel/internal/server/resellerdomain.go`). It is no row of this list: Caddy's catch-all on port 80 answers it, HTTPS comes on demand (`/api/tls/allowed`) |
| Reserved names | `reserved.go`: no play address (any server) takes the panel's address (PUBLIC_URL's host, `DOMAIN`), a shop's or storefront's domain or a reseller's brand domain; a name of the play certificate is refused on Main (`error.engine_address_reserved`) |

**Old set-top boxes (owner, 19 Dec 2026).** No Caddy site sends `Strict-Transport-Security` (the panel and the agent
never did): a MAG box's browser that saw it once over HTTPS would turn every later `http://` request of that name into
HTTPS. Every HTTPS site keeps TLS 1.2 beside 1.3 (one `(tls)` snippet). The player API, the portal and the stream
paths answer over HTTP on every name and are never redirected (the panel redirects only its own pages, `web.Panels`).
A portal session's stream links (`create_link`, channels, VOD, series, catch-up) use HTTP also when the portal came
over HTTPS (`stbBase`), unless the line is set to HTTPS or the request is a browser's; logos stay on the page's
scheme.

| Part | Rule |
|---|---|
| Choice | Per redirect (live, catch-up, VOD, preview): the line's owner, then each account above it, with usable addresses on the server; else the viewer's country (`Options.Country`, GeoIP) with usable addresses; else the general addresses by the server's `address_distribution`: `failover` (the first usable in order) or `round_robin` (a cursor per server and rule). Usable: enabled and checked `ok`, or not checked yet. Nothing usable: `play_url` (the first enabled general address), as before the list. Nothing rotates by itself (K-252) |
| Scheme | `playScheme` (`playscheme.go`) decides HTTP or HTTPS per viewer and address; today it keeps the address's own. #192 plugs in there and only there |
| Check | Every 2 min and at once after a change (`POST …/addresses/check`), for each enabled address of a connected server: `dns` (a domain resolves to one of the server's addresses: its control stream's source, its interfaces' public addresses (not private, loopback, link-local or container networks), its SSH host), `cert` (a domain the play certificate does not name gets its own: ACME HTTP-01 through that server alone, the key sealed in the row, renewed 30 days before its end; required for an https address; not tried for a private address; after a failure the name waits 30 min, kept by the name in `engine_addr_cert_failures` so removing and adding the domain does not start over), `port` (TCP from the panel), `tls` (an https address serves a valid certificate for its name). The first failing step marks the address `failed` with the error and since when: the server issue `address_failed` (warning, incident) |
| Named certificates | Protocol 23: `cert` with `cert_name` installs a certificate for one name, kept in `<state>/play/names/<name>.pem` (0600) and served by TLS SNI beside the play certificate; an empty one removes it. The report lists them (`named_certs`); Main sends what a server lacks and removes what it no longer has, at most every 30 s per name |
| Resellers | Resellers add no addresses (owner, 20 Dec 2026: their domain is a CNAME to Main and never names a stream server; resellers never see a server's address). The operator may give a reseller addresses (scope `reseller_id`); migration 0223 turned the former resellers' own domains (#190's `play_domains`) into such rows and dropped `added_by` and the rate limit log |

**Proxy servers (`panel/internal/streamlink/proxies.go`, `internal/engine/agent/proxyserver.go`, migration 0218).**
A server of the role `proxy` is installed, enrolled and updated like a load balancer (the same agent, `lbinstall.sh`,
the release from Main) and takes no part in the plans (`takesPart`): no channels, recordings or VOD. Per stream server
(`engine_server_proxies`): its proxies in order, each for everyone or for some countries, and `proxy_direct` (off by default, migration 0221: K-252,
viewers never learn a stream server's address).

| Part | Rule |
|---|---|
| Choice | Proxies for the viewer's country first, then those for everyone, each in order; the first usable one (active, connected, a fresh report, protocol 23, not draining, its play port reachable from the panel, a usable play address of its own, fewer than 3 failed forwards in a row to this server as its last report says). The redirect names that proxy's play address (its own list, the rules above) and `/x/<server>`; a proxy with no usable address for the viewer: the next one. No proxy meant for the viewer: directly. Proxies meant for it but none usable: directly only with `proxy_direct`, else the server takes no new viewer from there (the planner's choice skips it). A stream server before protocol 23 with proxies: the same (no proxied viewers; directly only with `proxy_direct`), and the issue `update_needed` (reason `proxy_too_old`; also for a proxy server before protocol 23) |
| Link | Main's `proxy` message (protocol 23): a stream server the proxies it trusts, a proxy the stream servers it forwards to with their relay addresses |
| Forward | The proxy forwards `GET /x/<lb>/<path>` for the viewer routes only (`/live/`, `/vod/`, `/movie/`, `/series/`, `/timeshift/`, `/streaming/timeshift.php`, with their HLS parts; never relays or VOD origin) to the server's relay address over mutual TLS with its link certificate (server name `lb-<id>.relay.iptv-os.invalid`, the server checked by its certificate); streams back without buffering or caching; the server's redirects to its sessions get the `/x/<lb>` prefix. Without Main it admits nobody new and stops with the policy (K-251). Its report counts the forwards, failures and bytes, and per server the failures in a row (`proxy_unreachable`, warning, incident, at 3). That is temporary: the proxy probes each failing server every 15 s (a mutual-TLS handshake over the link) and a success resets the count; a failure older than 2 min no longer counts. The forwarded path must be clean (`path.Clean`, no `..`, also escaped). A draining proxy takes no new viewers on `/x/` and its forwards in flight count as viewers (`WaitDrained`). A new link certificate gives the forwarding a new transport |
| Viewer address | The proxy sends the viewer's TCP address in `X-Iptvos-Viewer`; a server takes it only on a request over mutual TLS from a proxy Main named for it, and refuses the header (403) on any other request. So tokens bound to the viewer's address, the limits, GeoIP and bans work as for a direct viewer |

Not built: the VOD pull-through cache on a proxy, proxies in front of proxies.

Tested end to end (database tests): `TestPlayAddresses` (the first entry from the play address, input checks, the
reseller rule for a line of an account below, the country rule, failover and round robin, a switched-off address, a
failing DNS check skipped and raised as an issue, play through a second address, the server form, Main's rows as `http://name` with the panel mark, an address without a certificate),
`TestMainNamesAndMAGOverCaddy` (the real Caddyfile with a local Caddy and its own CA in front of the panel and Main's
agent: a name gets its site after its DNS check, one without a certificate never does, HTTPS only once Caddy holds
the certificate; a MAG box over HTTP and with an `https://` portal URL: handshake, `create_link`, the redirects and
the stream with no `https://` link, no HSTS and no redirect to HTTPS; a browser on HTTPS gets HTTPS),
`TestPlaySchemeIPPanelCertificate` (#198), `TestAddressCertificate` (Pebble as the CA: a domain's certificate
through its server, stored sealed, served by its name, reported, removed with the address), `TestProxyServers` (Main,
a stream server and two proxies: a viewer at ::1 plays through the proxy while the server sees the proxy at 127.0.0.1;
a direct request with a forged header refused; the first proxy away → the second; both away → no viewer, then
directly with `proxy_direct`; a proxy for one country). In the agent: `TestProxyServer` (untrusted proxy refused,
the redirect prefix, the token for another address refused, relays not forwarded, a server not reached → 502 and the
report, Main away → 503) and `TestNamedCertificates`.

## Phase 3: seed tree and relay (`internal/engine/seed`, `internal/engine/agent/relay.go`)

Per channel the operator assigns an ordered list of servers; the order is the priority (owner decision, #24; no
score in v1). In single source mode only the source node reads the provider and every other server reads it from
another server, so a channel has one provider connection however many LBs deliver it.

| Part | Rule |
|---|---|
| Planner (`seed.Compute`) | Pure and deterministic (no clock, network or randomness; the servers in any order give the same plan). Input: the channel's ordered server list, the is_source flag, source mode, the provider's max_conn, every server's online state, NIC use and viewers of the channel, parent and role pins, broken hops. Nothing outside the list is ever used |
| Source node | The server flagged is_source, then the list in order: the first online one holds the source (`SeedBy`: `is-source`, `order`, `takeover`). It goes offline → the next one takes over at once; an earlier one comes back → the source moves back to it. No score, no hysteresis, no NIC penalty, no borrowing; `Region` is for display and filters only. Nobody online → no source, the channel does not start. Above 90 % NIC the plan carries a hint (`SourceNICHigh`), the choice stays |
| Source mode | `single` (default): one provider connection (`ProviderConns` 1). `multi`: every assigned server reads the provider itself once it needs the channel (the source node always), so idle servers open nothing, nobody relays, parent pins are ignored; the plan warns that up to one connection per online server opens (or only when that exceeds a known max_conn) |
| Tree (single) | The source node is level 1; without a pin every server that needs the channel (viewers or timeshift) pulls from it (level 2). Levels 3 and 4 come only from parent pins (in order; an offline, broken, too deep or unassigned pin is skipped, then the source node). A pinned parent without viewers joins as a relay. No self-pull; a pin cycle is broken by attaching its first server (by id) to the source node. A server whose hop to the source node is broken is detached |
| Roles | Timeshift: the first online pinned server in the list, else the one with the least NIC use; independent of the source node. Pinned to the is_source server it warns "bandwidth conflict". The thumbnail server is no role of the planner: it makes the live picture where the channel runs anyway (below: "Live pictures") |
| Viewers (`seed.Pick`) | A new viewer goes to one of the channel's healthy servers with room: `weighted` (default) is a smooth weighted round-robin by free capacity (capacity − viewers), `strict_rr` takes them in turn. The caller keeps a `Cursor` per channel |
| Region hint (`seed.SuggestRegion`) | For the panel: suggest a server in another region when the hint is on, the channel is watched from two or more regions and the last hint is 7 days old or older |
| Hop health (`seed.HopHealth`) | Per hop: 3 failures in a row break it, one success heals it. A broken hop is not used: the subtree under it is rebuilt (`seed.Changed` lists the servers to tell) |
| Lease (`seed.Lease`) | One source node per channel in single mode: TTL 30 s, a fencing token that goes up with every new holder; an expired or released token fails `Check`. `MemLease` is in memory; the panel's is `RedisLease` (below) |
| Relay endpoint | `GET /relay/v1/<id>.ts`: the channel's normalized TS for another LB. Mutual TLS with the LBs' link certificates from Main's link CA (TLS 1.3): both sides verify the peer's certificate against the CA with the client-auth usage, and the puller checks that it reached the LB it meant (server name `lb-<id>.relay.iptv-os.invalid`, so one listener can serve the play domain and relays: `RelayTLSConfig(base)`). Refused: no or foreign certificate (403), the LB itself, the LB's own parent (cycle), a channel this LB has no route for (409: it would open a second provider connection) |
| Routes in the agent | `AssignSeed` (the source node; in multi mode every server of the channel), `AssignParent(id, {LB, Addr})`, `Unassign`; `RelayStatus` shows per channel the parent, connected, failures in a row, last error, RTT (TCP connect time) and relays served. A child reads its parent like a source: the existing normalizer keeps timestamps and continuity counters continuous across a new parent or a hand-over (a joint). Relay attempts without data are retried inside one source session (250 ms doubling to 2 s), so a parent that is away never counts against the provider sources' breakers |
| Fallback (#188, protocol 21) | A relay route may carry `fallback` (Main sets it in single mode when the provider has a connection to spare: no known limit, or the plan's connections below it). After 3 attempts in a row that did not reach the parent (as many as break the hop on Main's side), and only while Main is connected, the relay reads the channel's provider sources itself (`AssignParentFallback`; a pooled provider asks Main for a slot as always, and without one it keeps waiting for the parent). It stays so until the route changes (the next plan); `RelayStatus` and the report's hop carry `fallback`. Without the permission, or with Main away, it waits for the parent as before |

Chosen over an HMAC relay token: the LBs already hold link certificates from enrollment, so mutual TLS needs no
new secret. Main's side (the panel's planner, the Redis lease, the `routes` message) is described under "the panel
as Main" below. Known limits: routes live in the agent's memory, so an agent without a route (fresh start or an
upgrade before Main's routes arrive) reads the provider itself; a source node cut off from Main keeps reading the
provider for its own viewers until it gets new routes (it cannot be told; Main's bridge ends them, K-251); an LB that is in the tree serves any LB
of the same Main, not only its planned children (cycles longer than two LBs are prevented by the planner only).
Not built yet: relay lines in `/metrics` and on the status page, NIC use in the reports (the 90 % hint).

## Phase 3: LB mode (`internal/engine/agent/lbmode.go`, `viewer_auth.go`)

The agent runs as one of Main's stream servers when it has a state directory (`-state <dir>` or `"main":
{"state_dir": …}` in the config); without one it stays in the standalone mode above (a `"main"` block without a
state directory is refused). Channels without a `num` are not served in LB mode.

```sh
iptv-agent enroll -url https://<main>/lb/v1/enroll -code <code> -state /var/lib/iptvos/agent
iptv-agent -config agent.json -state /var/lib/iptvos/agent
```

| Part | Rule |
|---|---|
| Identity | `enroll` writes key, certificate, CA and bundle into the state directory (uplink.Enroll); the agent refuses to start in LB mode without them. The play certificate lives in `<state>/play/play.pem` |
| Channels | Tokens name channels by number: `"num"` in a channel's config (unique; a channel id may not be another channel's num). Play URLs take the num or the config id |
| Channels from Main | The `channels` control message (protocol 3) carries Main's list of live channels (id, num, sources with user agent, cookie and headers). It replaces the config file's channels as a whole (entries that break the config file's rules are left out and logged); a removed channel stops, new ones start on demand. A running channel takes a new source list over while it plays (`channel.SetSources`): the source it reads is found in the new list by what it reads (URL, playout list, highest HLS bandwidth; `channel.SameSource`) and plays on, the next failover and the return to the main source use the new list, and another user agent, cookie, header or proxy of it is used from its next connect on. When the new list only leaves sources out, the one being read among them, the channel goes on with the first that is left (a joint, no failure). A relay reads its parent, none of the sources, so it takes every list over. Otherwise (the source being read was replaced, the num changed, another setting changed with Restart on Edit) it stops and starts with the new config on its next viewer. The list is carried over an upgrade, and the first list the new process gets is taken over the same way. An agent that never got a list serves the config file's. Protocol 5 adds the recording settings (`record`, `timeshift_days`, `minute_delay`, `delay_fallback`; Main sets them only for the channel's timeshift server): the recorder follows every new list (starts, stops, takes a new retention or delay) without restarting the channel; a channel no longer recorded keeps its archive (still served; it expires by the retention it had, or for space). Without `record.dir` Main's channels are not recorded (the state says why, Main raises the alarm); the agent still starts |
| Admission | `GET /live/<num>.ts?t=<token>`: Main's token, checked once (signature, this LB, the TCP peer address, 30 s, revocations), opens an LB session and answers `302` to `/live/<num>.ts?s=<session>`; that URL serves reconnects (one connection per session: a new one replaces the old). A session serves one format: MPEG-TS or HLS, not both. `/live/<num>.m3u8?t=…` (or `?s=…`) serves the master playlist whose variant carries the session; media playlist and segments need `?s=`. A session ends 60 s after its last request; an open MPEG-TS connection keeps it alive. No token, an unknown session or a refused token: `403`. The address is the TCP peer; only a proxy server Main named for this server may pass the viewer's address, inside its mutual-TLS link (below, #191) |
| Main away | uplink.Policy, applied every second (K-251, above): nobody new (`503`), running sessions until the bridge ends, then every session and viewer ends and every channel stops; on `cancel` at once. A line login (`/live/<user>/<pass>/…`, `/movie/…`, `/series/…`, `/timeshift/<user>/<pass>/…` without `?t=` or `?s=`) is never admitted on an LB: `403` while Main is connected (its links carry tokens), `503` without it. An agent that never reached Main since its start admits nobody |
| Control messages | `revoke` → Verifier, and the line's sessions opened before the revocation time plus a token's life (32 s) close, so a late message still catches a token issued just before it and a repeated entry does not close sessions from newer tokens; `close` → each session ends at its time; `cancel` → everything stops; `policy` → the bridge (protocol 21) and Main's release (`main_version`, an optional field from #186: status.json's `link.main_version`, what `iptvos update` on the server asks the updater for); `acme` → challenge answer added (empty key authorization: removed); `cert` → certs.Store.Set; `routes` → the channels' seed tree roles (`ApplyRoutes`; a stale fencing token is ignored); `control` (protocol 7, #82) → start a channel now (it stops after the idle time with nobody watching), stop it (its viewers end with its buffer), or restart it: the playing source session ends without counting as a failure, every breaker closes and the primary is read again, joined to the output like a reconnect, so the viewers stay |
| Reports | Every 5 s: open sessions, channels running, viewers (MPEG-TS and HLS), agent version (`-ldflags "-X main.version=…"`), relay hops (protocol 4), the recording (protocol 5: the disk level, used share, free bytes, each recorded or delayed channel's state with its start and its delay fallbacks), and (protocol 6, #73) each started channel's state (`running`, `starting`, `down` with `source_failed` or `breaker_open`), viewers, source in use, uptime, source failures of the last 24 h, in/out bits per second and worker process, the agent's and workers' resident memory (`/proc`, none elsewhere) and the totals in/out; (protocol 7, #82) each session's bytes sent (live, titles, catch-up and Minute Delay; from zero again after an agent update) and user agent, each started channel's source failures since its start, the failed source, and its output's tracks (`internal/engine/probe`: codecs by FFmpeg's names, size, profile and frame rate of the video, channels, sample rate and language of the audio, subtitle streams; read from the normalized output with `channel.Peek`, again when the PMT version or the joints change, every 30 s while incomplete, every 10 min anyway) |
| Listeners | Play domain over TLS on `main.play_listen` (default `:443`, HTTP/1.1, only the viewer routes, the relays and `/healthz`); optional `main.proxy_listen` (loopback only: plain HTTP for a reverse proxy on the same server, the viewer's address from its `X-Forwarded-For`; Caddy on the panel's server, #69); `main.http_listen` (default `:80`) answers ACME HTTP-01 and serves the viewer routes in plain HTTP as TLS does (an LB added by its IP has no play domain: the panel gives it `http://<ip>`, with a play domain `https://<ip>`; also for players without working TLS), the relays and VOD origin refused there (no link certificate); status, metrics and the standalone routes stay on `listen` (default `127.0.0.1:8090`). SIGHUP reloads the play certificate |
| Status | `/status` and `/status.json` show the link: state (connected, away since, never connected, cancelled), the current admission rule, the bridge, sessions, the certificate's expiry |

Tested in process (`lbmode_test.go`): enrollment with a Main made of uplink.CA, Enroller and Hub; TS and HLS with
tokens, replayed and wrong-address tokens, revoke, soft close; Main away (K-251: a valid token and every line login
refused with `503`, the running viewer plays on until the bridge ends, then everything stops; a bridge of 0 ends it as
soon as Main counts as gone), never reached; cancel; the certificate on the TLS listener; ACME on the port-80 handler. Against the real panel: below.

## Phase 3: the panel as Main (`panel/internal/streamlink`, #45)

The panel's module requires the root module (`replace github.com/IPTVOS/iptvos => ../` in `panel/go.mod`); Go's
internal rule lets `github.com/IPTVOS/iptvos/panel/...` import `internal/engine/...`, so no engine package moved.

| Part | Rule |
|---|---|
| Control port | `ENGINE_LINK_ADDR` (default `:8444`; `off`: no engine), certificate from the link CA for `ENGINE_LINK_HOST` (default the host of `PUBLIC_URL`). One TLS 1.3 listener: `POST /lb/v1/enroll` without a client certificate, control and reports with one |
| Keys | Link CA and token key made once, sealed with `SECRET_KEY` (AES-GCM) in `<data>/engine-link.key` 0600; another `SECRET_KEY` is an error, never new keys. Each server's enrollment HMAC key sealed in `engine_servers.hmac_key_enc` (uplink.Enroll still issues one; nothing uses it since the line cache went, K-251) |
| Servers | Table `engine_servers` (migrations 0160, 0163); one "Servers" page (#65, K-223): Main (the panel's own server, role `main`: while its agent is not enrolled the panel writes `engine-main.enroll` (0600) into its data dir, the enrollment URL on 127.0.0.1 and a one-time code, and the host enrolls the agent with it and switches it to LB mode next to Caddy (#172: `iptvos-main-enroll.path` runs `iptvos main-enroll` when the file appears, so also when the engine is switched on after the install with `iptvos engine on <address>`; `iptvos agent-sync` and `iptvos check` remain for a look by hand); Main serves viewers like a load balancer, below) and the load balancers. "Add load balancer" takes IP, SSH port and root password, and optionally (under "Advanced") the SHA256 fingerprint of the server's SSH host key, which the operator reads in the provider's console (`host_fingerprint`: the complete canonical OpenSSH form, `SHA256:` and 43 base64 characters; anything else but empty is refused before a row is made or a connection opened): the panel logs in over SSH (the password is used for that login only, never stored or logged); in that same connection's key exchange (`HostKeyCallback`, `install_ssh.go`) it compares the host key with the fingerprint, or with the key in the server's record once there is one, before the password or a keyboard-interactive answer is sent, and saves the key that matched. Without a fingerprint and without a record (owner's decision of 19 Dec 2026) the key the server shows first is taken on first use (ED25519 preferred; a later key exchange on the same connection must show the same key), saved the same way and marked `ssh_key_first_use` (migration 0215; the job and the server page say so and offer to compare it with the console); from then on it is the record like any other. "Forget SSH key" (`DELETE …/servers/{id}/ssh-key`) clears a record for a reinstalled server. A key that did not match is not saved, logged or shown (the job names only its kind); no request replaces a saved key (a fingerprint sent for a server with one must name it, else `409`; the job reads the record again before it dials); a failed first install leaves no row (one a stopped panel left is removed at the next start, once it is an hour old); a saved key is asked for by its own kind (`HostKeyAlgorithms`), so one more host key on the server is not a changed server; keys saved on sight by earlier builds are cleared by migration 0204. It then checks Ubuntu 24.04/26.04 (amd64/arm64), downloads the agent's signed release of the panel's own version **from Main** (below: "Release from Main"; a development build has none to give) and checks it as the installer does, writes the systemd unit, enrolls with a one-time code and waits until the server connects (`install.go`, `lbinstall.sh`); "Update agent" does the same again with the saved key (a running agent hands over); while the server has none it takes the key on first use or checks the fingerprint it is given. The install command stays for servers without SSH: add (name, play address, capacity) → one line with a one-time code that installs the agent from Main and enrolls it (`printf 'Authorization: Bearer %s\n' '<bootstrap token>' | curl -k --pinnedpubkey sha256//<control port key> -H @- https://<main>:8444/lb/v1/install.sh | sudo bash`: the line holds neither the download token nor the code, and `printf` is a shell builtin, so the bootstrap token is on no process's command line; the first GET of `install.sh` spends it; a development build: the `iptv-agent enroll` line alone); list with connected/away, agent version and protocol, viewers, sessions, last report; new code, edit, cancel, delete. The registry allows an active server's current certificate only; cancel and delete send `cancel` at once and drop the stream |
| Main as a stream server (#69, #188, `mainserver.go`, `deploy/panel/iptvos`) | The XUI model (#188, as the owner corrected it on 19 Dec 2026): Main is one of the stream servers a channel's server list can name, like any load balancer; there is no switch that takes Main out (migration 0213 drops 0210's `serves_viewers` column and the "Add load balancer" question's pending switch-off `engine_main_off_on_enroll`) and no default servers (0214 drops `engine_default_servers`). `takesPart` is "an active server" for both roles. A server carries a channel exactly when its list names it (the first holds the source); a live channel without a server is "No server" (`noserver.go`): the planner gives it to nobody, `NoServerChannels` lists it for the dashboard, the health page (an incident), `GET /api/admin/engine/channels/no-server` and the Live Streams filter; `PUT /api/admin/engine/channels/{id}` with no server is refused (`error.channel_no_server`), the bulk `add` gives a channel without one its servers, `remove` never empties a list; the panel's create paths need `server_ids` (`admin/noserver.go`); `GET /api/admin/engine/servers/{id}/sole-channels` names the channels a removal would leave without one. `Options.ListlessEverywhere` keeps the old fallback for the older test rigs only. Nothing moves files by itself. Caddy owns 80 and 443 on the panel's server, so the agent listens next to it: `proxy_listen` `127.0.0.1:8447` (plain HTTP, loopback peers only, the viewer's address from the last `X-Forwarded-For` entry, which Caddy sets), `http_listen` `127.0.0.1:8446` (ACME answers) and `play_listen` `:8445` (the relays and VOD origin requests from the load balancers: mutual TLS, which Caddy cannot pass on; the installer opens 8444 and 8445). Caddy forwards, on the panel's address (and on port 80), `/live/*`, `/timeshift/*`, `/streaming/timeshift.php`, `/vod/*`, `/movie/*`, `/series/*` when they carry `?t=` or `?s=` (the panel's own paths never do), `/.well-known/acme-challenge/*` to the agent, and on the play certificate's names everything. TLS for the play domain: Caddy serves the certificate the panel issued and sent the agent (a copy in Caddy's data dir; `iptvos-playcert.path` re-renders the Caddyfile and reloads Caddy when it changes), not one of its own: with round-robin DNS over Main and the load balancers only the panel's ACME, which answers on every server, gets one. Main's play address defaults to the panel's (`PUBLIC_URL`, else `http://` and the link host) once its agent's report says a proxy forwards to it (`proxied`, additive) and while the panel is not behind a CDN (edge mode: the token would name the visitor, the agent see the CDN; set a play address the CDN does not proxy); without a play address Main takes no viewers. Its relay address defaults to the link host and port 8445; both can be set on the Servers page. The play certificate's challenge check includes Main only when its play address is a play domain name or no load balancer is connected, so a Main outside the play domain's DNS never holds back the load balancers' certificate; every connected server gets the certificate. `iptvos agent-sync` moves an agent enrolled before (#67) to these listeners and, where the installer set up ufw, opens 8444 and 8445; Caddy's copy of the certificate is taken only when its key fits and is removed when the agent's has gone or names nothing. Tested in process (`main_e2e_test.go`): the panel and Main only (live MPEG-TS and HLS, catch-up and a VOD movie through the Caddy routes), Main and one load balancer (viewers on both, the LB relays from Main's play port, Main left out of the list); `maincaddy_test.go`: every Caddyfile form passes `caddy validate` (no HSTS, TLS 1.2 on every HTTPS site) and the routes are checked with a local Caddy (`IPTVOS_CADDY_BIN`, or the release archive in the local CI's third-party cache) or else Caddy in a container. Not verified on a real server |
| Channels | Every enabled, not stopped live channel (`c<id>`, num = stream id, the main source and its backups; `sources.go`), to each server only the channels it carries (below), after its routes, on connect and when the list changes. A server that is connected but not usable (no fresh report, draining) keeps its channel list, so its running viewers keep their channels, but its routes follow the plans (a source node that lost the source relays from the new one). A channel that leaves a server keeps its route until the list without it was sent. Each source is read with its own provider's user agent (the channel's own one wins for its main source) and the sources of a disabled provider are left out. Agents before protocol 26 stop a channel when anything in its list changes, so they get the list by the rules they always had it by until they are updated: the channel's user agent and referer with every source, no provider's user agent, disabled providers' sources too, ten sources at most |
| Channel servers (#52, K-219/K-220) | Tables `engine_channels` and `engine_channel_servers` (migration 0161): per channel an ordered server list (the priority), `is_source` (at most one; before the order), `source_mode` single or multi, `distribution` (empty: the engine setting), a parent pin per server (levels 3–4, single mode) and the timeshift and thumbnail servers. A channel without a list runs on the default group (Settings › Streaming, `engine_default_servers`; #188), else on every active load balancer, else (a one-server install) on Main while it serves viewers, by id; the first of them holds the source. Admin API `GET /api/admin/engine/channels` (the plans in force), `GET`/`PUT /api/admin/engine/channels/{id}`; the channel editor's "Stream servers (2.0)" card, the channel list's "Source server" column |
| Planner | Every tick (1 s) and at once after a change: `seed.Compute` per channel over the usable servers of its list (active, control stream up, a report of the last 15 s, not draining, protocol 4). Every usable server of the list is in the plan (a channel starts on demand, so a route opens nothing), so it carries the channel and has its route before a viewer comes. Agents before protocol 4 take no routes: they carry the channels they are listed for (or every channel) and read the provider themselves, as before |
| Source lease | `seed.Lease` on the panel's Redis (`RedisLease`: one key per channel with the holder and a TTL of 30 s, a counter per channel for the fencing tokens, so a token never goes back, also not over a panel restart). The panel takes the lease for the plan's source node and renews it every 10 s. When the source moves (the source node offline, an earlier one back, the list changed) the panel releases the old grant first and takes a new one: the takeover and the move back happen at once (K-220), each with a higher token. A grant the panel does not know (another Main, or this panel before a restart with another source node) is waited out (its TTL); meanwhile the channel keeps its previous plan, or, after a restart, every server keeps the channel and route it has. A lease that cannot be released (Redis away) is tried again on the next tick; while Redis is away no source moves |
| Routes | Control message `routes` (protocol 4): this server's whole route list, per channel role `seed` or `relay` with the parent's id and relay address (`engine_servers.relay_addr`, else host and port of the play address; the agent serves relays on its play port) and the lease's fencing token. The agent applies it (`AssignSeed`, `AssignParent`, `Unassign` for a channel no longer listed) and ignores a route whose token is lower than the highest it applied for the channel. Sent when it changes and again on every reconnect; the agent forgets the tokens on a new control stream (Main's counter may have started over) |
| Hop health | Reports (protocol 4) carry each relay hop: parent, connected, failures in a row, attempts in a row that did not reach the parent (TCP or TLS), RTT. Only the unreachable attempts count (`seed.HopHealth`, 3 in a row break the hop): a parent that is reached but has nothing to send (its source is down) does not break it. A broken hop is out of the plan (a pinned child pulls from the source node; a child whose hop to the source node is broken is detached) and is tried again after 1 min. A detached server keeps the channel and reads the provider itself (route `seed`, the plan's `fallback` list; #188) while the provider has a connection to spare, so its viewers play on; otherwise it no longer carries the channel and its viewers end |
| Bridge (K-251) | Settings › Streaming, "Viewers without the panel": `engine_bridge_minutes` (0–10, default 5; `PUT /api/admin/engine/settings` {`bridge_minutes`}). Every new control stream gets it with `policy` right after the revocations (`Hub.Hello`), every connected server when it changes. There is no line cache any more: a server checks no line itself |
| Revocations | A trigger on `users` (status, expiry, password, connections, delete) notifies `engine_lines`; the panel revokes the line on every connected server at once when it may no longer watch or its password changed, and a lower limit schedules a reconcile. The revocations of the last 60 min go again, first of all, to every server whose control stream (re)connects (`Hub.Hello`, before its first ping; K-251), which then gets its bridge, channel list and routes anew. They are kept in the database too (`engine_revocations`, the newest time per line, pruned after 60 min): after a restart of the panel the engine loads them before its control port takes the first stream, so a server that reconnects gets the lines revoked before the restart as it would without one. This changes no normal behaviour: a restart of the panel never stops the load balancers (the bridge, 5 min by default, covers it); the stored revocations only make sure that those made just before a restart still reach a server that was briefly disconnected Changes of bouquets or the adult setting reach new tokens; the build closes the sessions on channels a line lost (`chanaccess.go`). Each build also revokes lines that left the list (expiry). After the panel's start, the first reconcile revokes lines in the reports that may no longer watch |
| Viewers | Live channels of `/live/…`, `/u/p/id`, `/play/<token>` and the M3U and player API links (which lead there) answer `302` to `<play address>/live/<num>.ts` (or `.m3u8` when the delivery format is HLS) `?t=<token>`: the line, the channel, the server, the viewer's address, 30 s. Server choice: `seed.Pick` with the channel's distribution (else the setting `weighted` or `strict_rr`) over the servers that carry the channel, connected, not draining and with a fresh report, in the channel's order. A server's viewers (`viewers.go`: its Max viewers, the pages) are the sessions in its report that are read, live, catch-up and Minute Delay, a title or a channel's catch-up once per address, without staff previews and other servers' pulls, plus the tokens on their way, each viewer once; the asking viewer's own session on the channel or title, or the one it takes the place of, does not count (an agent before protocol 26: its own count, without catch-up). Limit: sessions in the fresh reports plus tokens not yet seen as a session, except those of the same channel from the viewer's own address (a reconnect is not refused); agents before protocol 3 get no viewers; over it the "too many devices" clip or `403` |
| Path | Viewers always go to the stream servers; there is no mode setting (the 1.x path was removed in #61). A MAG portal's `create_link` gets the server's URL with a token directly (a portal app asking from its vendor's servers keeps the panel's URL). Movies and series with a file on the stream servers play there (VOD below) |
| Staff preview (`PreviewURL`, `panel/internal/admin/preview.go`) | The channel editor's and the list's preview of a live channel gets the channel's HLS address on one of its stream servers, as a viewer would, with a token of the preview line 0 (`streamlink.PreviewLine`: no line has id 0) for the browser's address. No limit applies, and its sessions are not viewers of a line (connections, statistics, limits) |
| Cross-origin reads (`viewerCORS`, `internal/engine/agent/agent.go`) | The agent's viewer routes (`/live/`, `/vod/`, `/movie/`, `/series/`, `/timeshift/`, `/streaming/timeshift.php`) answer `Access-Control-Allow-Origin: *`, so hls.js on the panel's origin (the web player and the preview) can read them; tokens and sessions are in the URL and no cookie is read. The relay, VOD origin (and `/vod/queue.json`), status and admin routes get no such header |
| Recording (#31, `recording.go`) | The channel's catch-up days (`streams.archive_days`, 1–30 in the editor) and Minute Delay (`engine_channel_delay`: minutes, shorter than the catch-up, and the fallback `live` or `stop`; `GET`/`PUT /api/admin/engine/channels/{id}/delay`; the Catch-up card of the channel editor) go only to the channel's timeshift server, in its channel list (protocol 5; Main too, #69). The timeshift server: the pinned one, else the source server (`is_source` or the first of the list) while it can record (usable, protocol 5), else the server that records the channel now, else the first of the list that can record (without a list: the one that records now, else the first by id), so the recording does not wander with the servers' load; with none, the planner's own rule. When it moves, the other server records from then on. The archive does not move (copying it over mutual TLS was the other option; it was left out as the larger and less robust one): the first server keeps what it recorded, serves it until it expires by the channel's catch-up days and reports its ranges (`RecordReport.Archives`, additive: each archive's span split at holes of a minute or more, the newest 16). A catch-up goes to the server whose archive holds its start, the timeshift server first; when none does (the start lies in a hole or before every archive), to the one holding most of the span, else to the timeshift server. That server need not carry the channel any more (it must not be full, draining or away): its token comes after the line's limit as usual; the agent looks the archive up by the channel's number only after admission. While the old server is away its range has no server (the timeshift server answers what it has). Catch-up (`/timeshift/<user>/<pass>/<min>/<start>/<id>.ts` or `.m3u8`, `/streaming/timeshift.php`, the portal's catch-up links) answers `302` to `<play address>/timeshift/-/-/<min>/<Unix start>/<id>.ts?t=<token>` on the server whose archive holds the span (above), after the line's limit as for live; no server (offline, before protocol 5): `503`. A stopped channel's recording plays on: the panel knows a catch-up session by the token it issued (protocol 25, and `ReportSession.Archive`), and only the channel's live sessions close; a disabled channel answers `404` and its catch-up sessions close too. Viewers of a delayed channel go only to the timeshift server; without it (or when it is full) they play live on any server (`live`) or get `503` (`stop`). Alarms (notify, health), each once per state change that lasted 30 s (the all-clear too, so nothing flaps): the recording disk at 85 % (warning), 92 % (warning: the oldest catch-up is deleted), 97 % or below the floor, or not measurable (critical: recording stopped); a recorder that does not record (waiting, error, stopped); a recorded channel without a server that can record it (offline, an agent before protocol 5) and, for a delayed one, the fallback in force; a server that played a delayed channel's fallback (at most hourly). An alarm whose subject is gone (server cancelled or removed, channel no longer recorded) gets its all-clear at once |
| VOD (#34, `vod.go`, `vodplay.go`, `vod_api.go`) | Table `engine_vod_files` (migration 0170). **Import**: the "Movies and series" card (admin API `GET`/`POST /api/admin/engine/vod`, `POST …/upload`, `POST …/{id}/retry`, `DELETE …/{id}`) adds a file from a URL, from a path in a server's Watch Folder, or as an upload (kept in `<data>/engine-vod/` and fetched by the home node from the control port, `GET /lb/v1/vod-upload/{id}` with its link certificate and a MAC; removed once imported), into a library with the source "URLs" (remote). The home node is the server asked for, else the connected server with a library and the most free space (`place.Place`). The panel sends `vod_import` and follows the report (`vod`: the request, then its import job): queued (also "downloading"), importing (the stage), ready, failed (the error; retry), duplicate (the same content as another file: not imported again). **Limits (#71)**: the largest file is a setting (`engine_vod_max_gb`, default 100 GB, `PUT …/vod/settings`); an upload over it, or one the panel's disk (the file and 2 GB) or the home server (twice the file and the 5 % headroom: the download and the imported copy) has no room for, is refused before it comes in (413 or 507, in words); with no server asked for, the home is one with room. Downloads get the limit as `max_bytes`; the home node stops at it (`too_big`) or when its disk has no room (`no_space`), and the card words both. An upload row is `uploading` until the file is in (it is never sent to its home before); one a panel restart cut off fails (`upload_cut`) and its retry asks for the file again. The card lists each connected server's VOD part in words (`state`: ok, low_space below 10 GB beyond the headroom, no_library: a cache only or an agent without VOD, which gets one with its next update, no_ffmpeg, error: VOD could not start, with why) and never names the agent config. Pinned files too big for a server's cache (`pins_too_big` in its report) raise a warning (`notify.vod_pins_too_big`) with an all-clear. **Ready**: a file in the home node's `vod_ready` gets one mirror (a connected server with a cache, the fewest mirrored files first) and becomes a title of its library: a remote `vod_files` row `engine://<id>` (movie: title and year from the file name; series: the show, season and episode, `vodparse`), so it is listed only now and its metadata comes from TMDB as for every remote title. A ready file the panel did not ask for (a Watch Folder) is added the same way, to the first remote library of its kind. **Catalog**: every server with VOD gets all ready files (`vod`, full: num = the Xtream stream id of the movie or episode for the newest file of a title, origins home first then mirrors, pinned on the file's mirrors and for the 20 most played titles of the last 7 days on every cache, which fetch them ahead), the lines on `variant` (MAG lines) and the 50 most played files; sent when it changes and on every reconnect. **Viewers**: `/movie/…` and `/series/…` (and the player API links to them) of a title with a ready file answer `302` to `<play address>/vod/<num>.mp4?t=<token>` (`uplink.VODChannel(num)`), the limit counted as for live (a reconnect from the viewer's own address on the same title passes); the server: the home node (when it has a library) or any server with a cache (Main too, #69), by the distribution setting. **Delete**: the title goes at once; the home node gets `vod_import` delete when it is connected, and again while its report still has the file (the job becomes `removed`, also one still importing, its directory deleted); the row stays as `deleted`, so the file is never taken in again. A title is made once: one deleted in its library is not made again. A title whose only file is on the stream servers answers `503` while they cannot play it (engine off, its file not listed yet). **HLS**: a player asking for `.m3u8` gets `<play address>/vod/<num>/hls/master.m3u8?t=<token>` when the file has HLS VOD (with its subtitle renditions). **Portal**: a MAG portal's `create_link` of a movie or an episode gets the stream server's URL with a VOD token as for live (box sessions; an app session keeps the panel's URL); the play is counted there. **Line mode** (migration 0191, `users.vod_mode`, the line form, staff only): `auto` (default: `variant` for MAG lines, `direct` for the rest), `direct`, `variant`; sent as the catalog's `lines`. **New home** (`vod_move.go`, migration 0190): a ready file moves to another server with a library that takes copies (`VODStatus.Moves`) by the admin's "Move" (`POST …/vod/{id}/move` {server_id, 0: chosen}, `DELETE …/move` stops it), by itself once its home has been away `engine_vod_move_days` (default 3, 0: never; `PUT …/vod/settings` {move_days}), and at once when its home server was deleted. The new home: the one asked for, else a mirror with a library, else the most free space (twice the file and the headroom). It imports the file from a server that holds it (`vod_import` with `origin`: the home while it is there, else a mirror's cache, over the LBs' mutual TLS; another origin after a failed copy) through its own import (HLS, poster, variant made again there). Its subtitles come along (#94): the origin lists them (`<id>/subs.json`, origin requests only) and the new home takes each `subs/*.vtt` with the copy as its own (also as HLS renditions); a mirror fetches a pinned file's list and subtitles ahead with the file, so a copy from its cache has them too (an origin without the list: no subtitles). Viewers keep playing from the mirrors meanwhile (`move_to` and the step on the card). Once ready the new server is the home (the mirror list without it, a new mirror chosen), the old copy is listed in `left_copies` and deleted on its server once that is back (never taken in as a Watch Folder file; not while the file moves back there: it may be the file again); move requests no file needs any more are forgotten and their copies deleted. A move the admin stopped or one given up after 4 failed copies (`move_stopped`), and whether a move started by itself (`move_auto`: dropped when the home is back before the copy is ready), are on the file's row (migration 0192), so a panel restart keeps them. A file still importing (queued, downloading, in the import) when its home is lost the same way starts its import again on another server with a library, from its source (a URL, or an upload the panel holds until the file is ready; a Watch Folder file waits for its server); the request and its job on the old home are dropped there once it is back (`left_copies` `<server>/import:<ref>`; not in the middle of a download). **Watch Folders** (`watch.go`, `watch_api.go`, table `engine_watch_folders`, migration 0319; `/api/admin/vod/watch-folders`, by the right for movies and series, never a Viewer or a reseller): per server a path, a kind, a library and optional defaults (category, the bouquets that category is kept in, language). Each tick compares what the node reports with what the panel wants and sends the whole list when they differ; a file the node found in a folder (`vod_ready.folder`) goes to that folder's library and its title gets the defaults. Removing a folder deletes its row only (`engine_vod_files.watch_folder` becomes NULL); no file and no title is touched. The node's own config folders are listed read-only; a panel folder with the same path takes one over |
| Play certificate (#51, `playcert.go`) | Names (one or more, no wildcard, no IP) and CA (Let's Encrypt, the default, or its staging CA; `ENGINE_ACME_DIRECTORY` overrides both, for another RFC 8555 CA without external account binding) on the "Stream servers (2.0)" page, settings `engine_play_domains` and `engine_acme_ca`. `certs.Renewer` checks at the start, every hour, after a change of the settings and when a server connects while none was; nothing is tried while no server is connected or no name is set. A certificate from another CA or without every name counts as missing. Each HTTP-01 answer goes as `acme` to every connected server, and the panel waits (at most 60 s) until `certs.SelfCheck` passes on each server's port 80: the host of its play address, or, when that is a play domain name (round-robin DNS), the address its control stream comes from; afterwards an `acme` with an empty key authorization removes it. Account key and certificate key sealed with `SECRET_KEY` (`engine_acme_account`, `engine_play_key`), the chain and its CA in `engine_play_cert` and `engine_play_cert_dir`; after saving, `cert` to every connected server, and to every server whose stream (re)connects, together with the answers still pending. Renewing fails with 21 days or less left (or none): a health alarm (`notify.play_cert_failed`, once a day) and the error on the page; the next success sends the all-clear. Port 80 of every server must be reachable from the panel and the CA; a server that DNS names but that is away is not checked and may fail a validation. Behind NAT, a proxy, or with an outgoing address other than the one serving port 80, give each server a play address with its own name or IP (the control stream's address is then not used). A failed attempt takes its answers back from every server. Not shown yet: whether a server refused the certificate (its own `play_names` not covered; only in its log) |
| Servers table and Restart agent (#143, K-227) | Protocol 17: `Report.Host` carries the server's own load from `/proc` (CPU since the last report, memory used and total, uptime, network in/out over all interfaces but loopback; `agent/hostload.go`), shown on the Servers page (older agents: "–"). `agent_restart` makes the agent hand over to a new process of the binary on disk, as an upgrade does (`POST /api/admin/engine/servers/{id}/restart`, 409 for a server away or an agent before 17). `POST /api/admin/engine/channels/servers` sets, adds or removes servers on many channels at once (Mass Edit; a channel whose list would be empty stays as it is, `bulk.go`). The distribution and the play certificate are set in Settings › Streaming |
| Server page (#145, K-228) | Protocol 18: `HostLoad.Disks` (data file systems from `/proc/mounts`, one per device, its shortest mount that can be measured) and `HostLoad.Addrs` (the interfaces' addresses without loopback and link-local); `Hub.Addr` is where a server's control stream comes from. The panel lists a server's addresses public first, with the country from its GeoIP database (`serverpage.go`), averages each server's load per minute into `engine_server_load` (kept 25 h, `serverload.go`; `GET /api/admin/engine/servers/{id}/load`) and serves one server with its storage and pinned host key fingerprint (`GET /api/admin/engine/servers/{id}`). `engine_servers.max_mbps` (no new viewers, live, catch-up or titles, while the server sends that much; a viewer who has a session on the title or the channel's catch-up there may seek: its network's rate, else its viewers' data), `nic_mbps` (the card speed typed by the operator; 0: the speed the agent detects, `HostLoad.NICMbps`, protocol 22, #189: the default route's interface, a bond's own speed (else its members summed), a bridge's fastest physical port, a VLAN's card, through a bridge on a VLAN on a bond; a speed file of `-1` or none = unknown; `HostLoad.NICVirtual` marks a virtual card (no device, tun/tap, a hypervisor's driver such as virtio_net, vmxnet3, e1000, hv_netvsc), whose speed is not used; `nic_mbps` `-1` ignores the detected speed. `HostLoad.NICIf`, `NICInBps`, `NICOutBps` are the bytes of the interface the speed belongs to (the bond, the bridge's port, the VLAN's parent): the network bar and the busy-card warning use them, not `NetIn/OutBps`, which sum every interface and count a bond and its members twice. The effective speed feeds the 90 % hint of plan §3.4 and, at 95 % of the card's own rate, the `nic_busy` warning (owner, 20 Dec 2026: a busy card no longer keeps new viewers away, only `max_mbps` does); an agent that names no card interface gets no such warning) and `drain` (the operator's drain, `PUT …/servers/{id}/drain`: no new viewers, also no catch-up, and no source node: the planner treats it like an agent that drains; it keeps carrying its channels for its viewers; the dashboard shows it as draining) |
| Channel servers as a tree (#146, K-228) | The channel editor and Mass Edit show a channel's servers as a tree (`panel/ui/src/lib/serverTree.ts`): it is a view of the same ordered list with parent pins and source mode. Single: the first server is the root (source server), a server without a pin hangs under it, a pinned one under its parent; the list is the tree read top to bottom (the takeover order); pins the planner would not use (to the source server, unlisted, a loop, deeper than `MaxDepth` 4) become "pulls from the source server". Multi: every server a root, pins kept but unused. Mass Edit's set may carry `parents` (server → parent, all in `servers`) and `source_mode`; with either, each channel gets exactly that tree |
| Release from Main (owner's decision of 19 Dec 2026, `releaseserve.go`) | A load balancer gets the release from Main only, never from the internet (the release repository is private until it goes public, and only Main holds the token that reads it, `docs/release.md`). The host keeps the open package's files of each kept release in `/opt/iptvos/dist/<version>/` (`iptvos release-keep`, at every install and update: `SHA256SUMS`, its signature, the amd64 and arm64 packages, each checked against the signed list; `RELEASE_DIST_DIR`), and the control port serves them: `GET /lb/v1/release/<version>/<file>` (only those names, regular files, no other path), `GET /lb/v1/release/lbinstall.sh` (with the release key, no secret) and `GET /lb/v1/install.sh` (the install command's script). Allowed: an active load balancer with its current link certificate (mutual TLS; its updater), or the bearer of a download token: made for one server and one version, kept as a hash in memory (a restart voids it), dropped when its SSH install ends (an hour at most; that install's own token only, not an install command's for the same server) or when the server enrolls (the install command's token lives as long as its code, 24 h). An install over SSH writes the link CA and the token into `/root/iptvos-lb` (root only, over the login whose host key was checked; never on a command line) and runs `lbinstall.sh download <Main> <version>`, which checks Main's certificate against that CA (curl `--cacert`), deletes the token after use and verifies the signature with the release key; the updater uses the agent's link certificate, CA and `main_url` (`bundle.json`). The install command pins the control port's public key (it is made anew at each start, like the codes and tokens) and carries a single-use bootstrap token only; the script its first GET returns brings the CA, a download token (written into `main.header` by `printf`) and the enrollment code, which it hands to `lbinstall.sh bootstrap` on standard input; `lbinstall.sh` gives the code to `iptv-agent enroll -code -` on standard input as well. A version or architecture Main does not keep: exit 23 (`not_published`, "sudo iptvos release-keep"); Main unreachable or the download refused: exit 20 |
| Self update (#181, protocol 20, `agentupdate.go`, `agent/selfupdate.go`, `lbinstall.sh auto-update`) | After the panel started on a release version it asks every load balancer behind that version, one after the other (45 s after the start, then every minute for servers that came back), with `agent_update` {version}. The agent cannot replace its program (service user, `ProtectSystem=strict`): it writes the version into `<state_dir>/update/request`; the updater the installer set up (`iptvos-agent-update.path` → `lbinstall.sh auto-update` as root) reads it as the agent's user, refuses an older release, downloads the signed release from Main with the agent's link certificate (above) and checks it as an install does and installs it with `AUTO=1`: the running agent hands over; before anything that would restart the agent (new storage paths, a stopped agent) it stops with exit 50. Its result (`running`, `done`, `failed <code> <message>`) is written as the agent's user and reported (`Report.Update`; nil without an updater). The panel waits up to 15 minutes for the new version in the report; a refusal (`would_interrupt`), a failure or a timeout is not tried again for that version; away, no updater (an agent before 20 or installed before the updater) and the setting `auto_update_agents` off are skipped and looked at again every round. The state is in memory; `GET /api/admin/updates` returns it with every server's version (`servers`) and adds its steps to the finished update job's log (`==> Load balancer <name>: …`). Main is never touched by it (its agent follows the host's update) |
| Link health and carried channels (#188, `linkhealth.go`) | The server page (`GET /api/admin/engine/servers/{id}`, `detail.link`) shows the link to the panel: drops of the control stream in the last hour (flaps), since when the current stream is up, the last report, the last drop, the slowest relay connect time to its parents; the ping is the Servers page's. Three drops or more in an hour are a server issue (`link_flaps`, warning, alarmed: an incident with notifications that resolves itself). `detail.channels` lists the channels the server carries in the plans in force with its role: `source` (it reads the provider; every server in multi mode), `relay` (and of whom), `fallback` (cut off from the tree, it reads the provider), and whether it records the channel. The channel editor shows the plan in force as a chart under the server list |
| Server issues (#183, `serverissues.go`) | Every error the panel sees of a server is a `ServerIssue` on the list and page (`issues`): away (30 s), update needed (with the rollout's reason) or failed (also an Update agent over SSH, 24 h), certificate failed (within 21 days of its end) or running out (a quarter of its life left), a disk 95 % full (or the recording disk stopped, the VOD disk 97 %), channels down there, relays to a parent that did not reach it three times, its play port not reachable from the panel (a TCP check every two minutes, two failures; the host of a play domain is the address its control stream comes from), its network card 95 % busy (`nic_busy`, a warning without an alarm: the dashboard and the server page only; viewers are not limited). Those that raise an alarm go into `admin.HealthIssues` (`admin.issue_srv_<kind>`, the changing figure as `value`, the detail as `error`), so the health watcher opens an incident with notifications and resolves it when the issue is gone; channels down and the play domain's certificate keep their own alarms. The dashboard adds what its problems did not show yet (`withIssues`). Protocol 20 also reports the certificate the agent serves (`Report.Cert`), shown on the server page with the panel's view of it |
| Reach watch: a drop (#193, `reach.go`) | Every 10 s, in a goroutine of its own (`reachLoop`), the viewers of each server's fresh report by country and network (the panel's GeoIP country and ASN databases; `Options.ASN`), kept 75 minutes in memory. Once a minute: when one group's mean of the last 5 minutes is `drop_pct` below its mean of 65 to 10 minutes ago (at least `min_viewers`, the server seen in 30 of those minutes) while the server's other viewers keep 70 % of theirs, a health warning `notify.reach_drop` (the numbers, no cause), incident `reach:<server>:<group>`. Not raised for a network that has an open finding (below) while the threshold `reach` tells the findings; a country's drop always is. A server whose reports are stale is not judged. Settings `engine_reach` (JSON; on, 20 viewers, 90 %, 10 lines, 50 %, 5 lines missing; `min_starts` and `min_ips` of before 2.1.0 are converted), `GET`/`PUT /api/admin/engine/reach`, Settings › Streaming › Reach watch |
| Arrivals (`reachstats.go`, `reachdb.go`, migration 0335) | A start is a viewer token Main handed out; it arrived when the server's report names the token's id, as a session or in `arrivals` (the tokens shown to the server in the last seconds, the same one in several reports; an agent from before 2.1.0 does not send it and its server is not counted, `tells_arrivals`). A token nobody came with while it lived and 15 s after did not arrive; one whose server was not reporting all the while does not count, nor do HEAD requests, requests without an address and the staff preview. Counted are lines, once per quarter of an hour, network (ASN and country) and server: sent, arrived, time to arrival. Nothing is added to a channel start but a flag on the token; the tokens are read every 10 s. At most 20,000 pairs and 250,000 lines in memory, 200 networks per server and quarter of an hour in the database (the rest, and networks with fewer than 3 lines, in one row "others"), 30 days and 3 million rows (15 servers with 200 networks each: about 10 days). The watch's lock is never taken under the engine's: a channel start does not wait for a check or a page. No viewer address is stored; an open finding holds the ids of its lines |
| Findings (`reachfinding.go`) | Once a minute, per network and server over the last ten minutes: at least `min_sent` lines sent, `fail_pct` of them and `min_lines` missing, more than chance explains (`chance`: the usual share, at least 5 %, plus five standard deviations and two lines), and the usual share (the network's last seven days) under half of `fail_pct`. Compared with are the networks that arrive, at least `min_sent` lines of them, not those that fail as well: several of a country often stop together. That it is not the server shows in the starts since the last check (`reachDoubt`): the networks that were well before them arrive, this one does not, in three rounds. An outage for everybody gives one round at most. Two checks in a row open it, five good ones or an hour without a start end it (an hour in which the server reported). `gone`: at most a tenth arrives. The alert is the threshold `reach` of `internal/events/rules.go` (on by default: it replaces `notify.reach_fail`), once per finding. Simulated evenings: `reachevening_test.go`; days with outages for everybody and with a country that stops: `reachdays_test.go` |
| The addresses (`reachdiag.go`) | For a new finding, every 15 minutes while it is open, and by hand: the panel and up to 10 connected servers (`reach_check`, additive) look at the play addresses viewers are sent to now (the other enabled ones are named as `unused`), one server after another: resolve (A and AAAA, compared with the server's known ones), connect, TLS, `GET /healthz`. The name is resolved once and the connection goes to what was found; to an internal address only when it is known as the server's own (`own` in the request). One verdict for the finding (`no_name`, `elsewhere`, `down` (none of them takes a connection), `address_down`, `cert_expired`, `cert_name`, `cert_untrusted`, `no_answer`, `part`, `fine`, `unknown`). Nothing is changed by it |
| The page | `GET /api/admin/engine/reach/overview`, `/networks`, `/history`, `POST /servers/{id}/check`; `GET /api/admin/lines?reach=<finding>` (team only). Notes on the status page: `/api/admin/status-page/notes`, public `GET /api/status/notes?lang=` (never cached, since it depends on the visitor's network) |
| Dashboard and process view (#73, `dashboard.go`) | The dashboard shows the stream servers' health, with the panel host's load and disks, the EPG sources and the providers: servers up of those enrolled, channels running / starting / down, viewers, traffic in/out, the play certificate's days, and the problems with a link each (a server away, channels down by reason: source failed, breaker open, no server that can take viewers; disk at 85 % or full; the certificate under 30 days, critical under 21; agents older than the panel). A channel's state over its servers: running anywhere wins, then starting, then down; not started is idle, or down when it has catch-up (it runs all the time) or no server can take its viewers; unknown while only agents before protocol 6 could tell and until the servers have reported after the panel's start. `GET /api/admin/engine/dashboard`, `GET /api/admin/engine/states` (the channel list's status column: every channel that is not idle, the unknown ones with that state), `GET /api/admin/engine/servers/{id}/processes` (Servers › a server: channels with state, source, uptime, restarts in 24 h, viewers, bitrate and process; the processes with memory; the VOD import queue). Agents before protocol 6 show "–" |
| Admin views (#82, `views.go`, `starts.go`, `statmeter.go`) | The admin views take their data from the reports and controls: Live connections (the fresh reports' sessions: line, channel or VOD title, address, server, start, bytes, user agent; kick = `close` at now on its server, the session left out of the list for 15 s), the channel states of `/api/admin/stats` and the channel editor's live data and Streams card (the agents' probe; the source node's first), Start (`control` start on the channel's source node, else its first server that can take viewers; with wait the outcome from the reports, at most 30 s), Restart (`control` restart on every server that runs it; not running anywhere: started), Stop (marked stopped, the list built and sent at once, `control` stop on its servers, the live sessions closed; catch-up goes on), the start history (table `engine_start_attempts`, migration 0175: per channel and server a start that played or went down with the agent's words, sorted into the panel's reasons; the same outcome in a row counts as a repeat; 30 kept per channel) and the stream health's failed starts, the stream health (running channels marked working, the reported source failures counted as failed starts), the statistics (every 5 s the reports are sampled into a minute: peak sessions and lines, per server peak viewers and average rates, per channel viewers averaged, peak and new sessions; the statistics service stores the minutes in its usual rows: `main` with every viewer and line and the panel host's traffic, `engine-<id>` per other server), and the lines' connection counts (tickets, the customer area, the lines list). Agents before protocol 7 show their sessions without bytes and their channels without tracks or start history |
| Reconcile | When a server is back after its stream dropped, after an overshare in a report (an agent before protocol 21), and 25 s after the panel's start: the newest sessions over a line's limit close softly (`close`), once all servers that report have their stream back |

Tested end to end (`panel/internal/streamlink/e2e_test.go`, database tests): the panel with its database, cache and
Xtream routes in process and two agents in LB mode: enrollment from the admin API, the channel list on both, an
Xtream URL redirected with a token and played, the limit across both servers (a reconnect from the same address
passes), a password change that closes both viewers, the bridge setting (0–10, refused outside) on the servers,
the panel away (K-251: a line login on either server `503`, no token; the viewers play on; a line disabled meanwhile
ends first thing when the panel is back, the other plays on; with a 2 s bridge the viewer ends after it and the
channel stops), cancel server. The play certificate
(`playcert_test.go`): Pebble in process as the CA, two servers whose port-80 handlers both serve each answer
before the CA validates on one of them, the certificate stored with its key sealed and served on both servers' TLS
listeners, a third server that connects later and one whose stream dropped while a new certificate was saved get it
on connecting; a CA that cannot be reached raises the alarm (none while no server is connected).

Tested end to end (`panel/internal/streamlink/plan_e2e_test.go`, database tests): three agents in LB mode with
relay listeners: a channel without a list (the first server by id holds the source, the others relay), an ordered
list (the source on #1, the others relay from it, one provider connection while viewers play on all three), #1
killed (#2 takes over with a higher token, viewers on the others play on, one provider connection), #1 back (the
source moves back at once), a route with a stale token ignored, a parent pin (level 3), a list of one server
(the others lose the channel, every viewer goes to it) and multi mode (one provider connection per server with a
viewer). `TestRelayFallbackToProvider` (#188): the parent's relay port gone while it stays connected: the relay reads
the provider, the next plan keeps it so (`fallback`), its viewer plays on; `relay_test.go`
(`TestRelayFallsBackToProvider`): with Main away or without the permission a relay waits for its parent.

The image is built from the repository's root (`docker build -f panel/Dockerfile .`, `Dockerfile.dockerignore`
keeps the context to the two modules); `docker compose` publishes the control port (`ENGINE_LINK_PORT`, default
8444).

Tested end to end (`panel/internal/streamlink/record_e2e_test.go`, database tests): two agents in LB mode that
record (fake disk, a "minute" of 100 ms): the settings reach only the pinned timeshift server; a catch-up URL (path
and PHP form) is redirected there with a token and plays from the archive; a Minute Delay above the catch-up is
refused, then every delayed viewer goes there and plays delayed; a new retention applies while the recording and
the delayed viewer go on; the recording disk at 93 % and 98 % raises one alarm each and the recorder's failure, 50 %
the all-clear; the timeshift server killed: the other server records and takes the delayed viewers. The timeshift
role moved while the first server stays up (`TestCatchupFollowsTheArchive`): a catch-up whose start lies in the first
server's range goes there and plays its kept archive to the end, one in the new range goes to the new server; the
first server gone, its range goes to the timeshift server.

Tested end to end (`panel/internal/streamlink/vod_e2e_test.go`, database tests): three agents (a home node with a library and a Watch Folder, two with a cache; the media work faked): a URL import queued, importing, not listed until ready, then a title; the mirror pinned and filled ahead; the movie URL redirected with a token to each server in turn and Range requests served (the others pull through from the home); the limit (another address refused, the own reconnect not); an upload over the control port; a Watch Folder file made a title and deleted on the home node; a failing URL failed and retried; the home node gone and a new server pulling the file from the mirror; the panel away and a line login refused (`503`, K-251).

Not built yet: the agent's installer (#46). Note on portal links: the panel's Stalker protocol sessions are all app sessions (`stbStartSession(…, app=true)`), so a `create_link` there keeps the panel's URL (which then sends the TV on with a token for its own address); the stream server's URL goes out directly only for a box session.

## Phase 3: moving Main to another server (`panel/internal/mainmove`, `streamlink/move.go`, `uplink/moved.go`, #147)

Main's identity is its link CA and its token key (`engine-link.key` in the panel's data folder, sealed with
`SECRET_KEY`). A backup carries both (the data folder and `SECRET_KEY` in its settings), so a Main restored from it
has the same identity: every load balancer's certificate stays valid and nothing enrolls again. What changes is the
address the load balancers dial (`main_url` in their `bundle.json`).

| Part | Rule |
|---|---|
| Prepare (old Main) | `POST /api/admin/move` (owner, Maintenance › Move Main; `iptvos move start`): the backup passphrase must match the stored one, the new server's address is an IP or a DNS name (no loopback, "any", link-local or multicast address; a private one is the owner's choice). A record (`settings.main_move`: move id, the code's salted SHA-256, 24 h, the new address, this Main's link URL, the servers' fingerprint – id, role, state and certificate of each, `ServersFingerprint`) is written first, then the backup starts, so the backup carries the record. The code (120 random bits, base32 in groups of four) is in that answer only (`no-store`). `DATA_DIR/move/source` names the move this server prepared; `move/` is one of the backup's skipped folders and a restore refuses it, so the restored copy never takes a claim. A new prepare replaces the old record and its code. Until the claim or a cancel the servers are locked (`mainmove.Pending`): adding, installing, cancelling and removing a server, its enrollment code and an enrollment answer 409 `error.move_servers_locked` |
| Claim (new Main) | `POST /api/admin/move/claim` (`iptvos move finish`; the code from the terminal into iptv-core's environment, never an argument). The new Main issues itself a 10-minute client certificate from the shared link CA named `iptv-os main move` (`CA.IssueMover`) and posts `{id, code, new_url, new_panel}` to the old Main's `POST /lb/v1/move/claim`, TLS 1.3, the old Main's certificate checked against the same CA, no redirects. `new_url` is its own link URL: the install with `--ip <new IP>` gives it an address of its own (the domain still points to the old server); one equal to the old Main's is refused. When the answer is lost and the claim repeated, the old Main's 409 carries the move's id and its new URL; one equal to the claimant's own counts as done (`MarkArrived` is idempotent) |
| Hand-over (old Main) | Refused without a verified client certificate of the CA named for moves (403). The record must be this server's (`move/source`), prepared, not expired, not void; a wrong code counts, five void the move. `new_url`'s host must be the address entered at Prepare, or a name and an address of which one resolves to the other; an internal host (loopback, "any", link-local, private, CGNAT, or a name resolving to one) only when exactly that address was entered. The servers' fingerprint must still be the one of Prepare (409 otherwise). Then the old Main checks the new link URL itself (`ProbeMain`: a TLS handshake whose certificate chains to its CA and names the host). Only then: state `moved` (the code's hash is dropped: used once), `main_moved` signed for each connected load balancer (not Main's own server), the streams dropped after 3 s |
| `main_moved` (protocol 24) | `Message.Moved`: the LB id, the new URL (`https://host:port`), an expiry (7 days) and an Ed25519 signature by Main's token key over a context of its own (`iptv-os main moved v1`), so a viewer token or another signature can never pass as one. The agent checks the signature with the token key from its enrollment, its own id and the expiry (Main's clock may run up to 10 minutes ahead), that the URL is not loopback, "any" or `localhost`, then `ProbeMain` with its link certificate against the CA it trusts, then rewrites `bundle.json` (0600, temporary file and rename) and points the client at the new URL (`Client.SetMainURL`, the control stream reconnects at once). Anything that fails leaves the link as it was. A `main_moved` is no contact (K-251): the bridge runs on until the new Main answers |
| Moved mode | The old panel: every write to `/api/` answers 409 `error.move_moved_to` (with `moved_to`, the new panel's address) except signing in and out, keeping a session (`touch`) and the move's routes (`/api/admin/move` and below); the customer area (`/api/account/`) answers 410 with the same notice for everything but signing in and out and `touch`; viewer tokens are refused (`issue`, `VODPlayURL`: `ErrMovedAway`); every background runner of iptv-core stops (`mainmove.Workers`: started through it, their context is cancelled at the move, none starts on a moved panel; the web server, the link port, the settings reload, the update check and the host's metrics stay); the link port answers a load balancer of protocol 24 or later with one signed `main_moved` and ends it, an older agent (which would count any answer as contact, K-251), Main's own server and every other link route with 410. `iptvos restore` refuses a moved panel without `--force-moved` and drops `DATA_DIR/move` on every restore. A load balancer that was away learns the address when it reconnects, as long as the old server runs. `GET /api/admin/move/state` feeds the banner on every page |
| By hand | Old Main: `POST /api/admin/move/finish` (`iptvos move mark-moved <url>`) when the new one cannot reach it: moved, the load balancers told `https://<new address>:8444`, each checks it as above. A load balancer: `iptv-agent main-address -state <dir> -url <host[:port]>` (`iptvos main-address`) – the same probe against its CA, then `bundle.json`; the operator command restarts the agent by handover. An address of another CA is refused and nothing changes |
| The new Main | Its own stream agent enrolls anew (the restore's database knows the old one's certificate: `main_reset`). `GET /api/admin/move` lists the load balancers with whether each reported since the hand-over (`MoveServers`); the record stays `arrived` until **Close the move** |

Covered by `streamlink/move_e2e_test.go` (Main A with a load balancer and a viewer, a real backup restored as Main B on
another database, a wrong code, a claim without the certificate, the claim, the viewer playing on, B issuing tokens
and A not, the spent code, a forged and a misleading `main_moved`, the re-point with the right and a wrong CA),
`uplink/moved_test.go`, `mainmove` and `panel/deploy/test/cli-host.sh`.

## Phase 4: upgrade without dropping viewers, drain, chaos tests (`internal/engine/upgrade`, `internal/engine/agent/handover.go`, `drain.go`)

Owner decisions: #32 ("Ajan güncellemesinde kaynak kopması 0"). Panel and database updates never touch the agent;
an agent update hands its sockets to the new program, once, also when the release has new workers.

**Upgrade by handover.** `iptv-agent upgrade -config <file>` (or SIGUSR2, or `POST /admin/upgrade`) makes the
running agent start the program now at its own path (the package manager has replaced the file) with the same
arguments and one end of a Unix socket pair as descriptor 3. Over that socket (`internal/engine/upgrade`,
SCM_RIGHTS, Linux and macOS) the exchange is:

| Step | Who | What |
|---|---|---|
| Prepare | new | Loads and checks its config, the worker program, the LB identity; says `hello` (protocol, version, pid, and in `caps` what it can take over). Nothing has changed in the old process yet: a new process that does not say hello in 30 s (bad binary, bad config, crash) is killed and the old one goes on |
| Commit | old | Closes its listeners after duplicating them (connections waiting in the kernel queue go to the new process), refuses new viewers and channel starts, stops its link to Main, recording and VOD, lets go of the workers without closing their sessions, halts each channel (the source stops and its connection is taken out, the buffer stays) and lets every MPEG-TS viewer over plain TCP send what its channel still holds, then takes the viewer's connection out of its HTTP server. It keeps the HLS segment files, also the one being written, and records each channel's output timeline. Answers that cannot go (TLS, films, catch-up, Minute Delay) stay, listed for the new process |
| Handoff | old → new | The listening sockets, the viewer connections, the sources' connections and the local sockets to the process that stays (64 descriptors per frame) and a JSON state: where each source stands, held provider slots, routes, timelines, HLS windows, sessions and sequence numbers, in LB mode the LB sessions, the revocations, used token nonces, the bridge and the last contact with Main, and whether the node drains |
| Resume | new | Starts each channel on its old timeline (continuity counters, timestamps and the PMT version go on), reads each handed source on, re-attaches the workers (`Resume`: the same source sessions, no reconnect), adopts the HLS windows (the files move into its own directory, the playlist keeps its segments and numbering, the segment that was being written goes on when the source did, else the next one carries a discontinuity) and the HLS sessions, holds a stand-in for each answer that stays, and writes on to each handed connection from its channel's first packet (an HTTP/1.1 response goes on in chunks). Then it listens on the handed sockets, says `ready` and tells systemd it is the main process |
| Exit | old | On `ready` it serves the answers that stay until they end, at most `upgrade_keep_seconds`, gives any other request 60 s, and exits. When the new process fails after the commit (no `ready` in 60 s, or it gives up), it is killed and the old one serves again: a new worker pool re-attaches the workers, recording and VOD start, it listens on the copies it kept, its channels open their sources again (the handed connection is closed first) and feed the viewers that stayed. Viewer connections over plain TCP handed in that moment are lost (they reconnect) |

What a viewer sees: nothing, whether it comes over HTTP or HTTPS, as MPEG-TS or HLS, and whether the source is read in
the agent or by a worker. What the provider sees: nothing. The exceptions are listed below. Each of these ways is used
only when the new program says in `caps` that it knows it; without that the old process does what it did before, and
an update from an older agent is decided by that older agent.

- **Plain HTTP sources: the connection goes** (`sources`). The session stops between two reads; the socket travels
  with the bytes that were read and not used (the HTTP buffer, a packet cut in two), where the body's framing stands (a
  chunk, a length, until the end) and the packet grid. The channel's normalizer travels whole, so the output goes on
  with the very next packet: no joint, no wait for a keyframe. The held provider slots and the routes go too, so nobody
  asks Main first.
- **HLS sources read in the agent: the position goes.** The old process plays what it began to download and passes it
  to the new one over a local socket; the new one reads the playlist from the segment after that, and only once the old
  one has downloaded everything, so there are never two requests at once and no segment is read twice.
- **Sources read by a worker stay there** (`workers`, `worker/handoff.go`). The local socket the worker sends a session
  on goes to the new process, which reads on where the old one stopped: the worker notices nothing, and there is no
  joint. Without the socket (an agent that crashed, a failed update) the agent attaches to the session anew, with a
  joint at the next keyframe.
- **What the channels held follows** (`past`, `buffer/past.go`, `agent/past.go`). A new viewer begins at a keyframe that
  came already, so the new process needs those of before the update. The channels start at once and do not wait for it;
  it is fetched over a local socket right after, first for the channels somebody waits for, and put before the first
  packet. A viewer who comes meanwhile waits for it, at most 3 s, and then for the next keyframe. The old process keeps
  the memory until it is fetched. A recorder goes on with it too: the old process leaves the group of pictures it was
  writing to the new one, which records it from its start, so a recording has neither a gap nor a repeat.
- **The ports of the own encoders go** (`ingest`, `ingest/handoff.go`). An encoder's connection (RTMP, SRT) has state
  that cannot move: the old process ends it at the handover and the encoder connects again to the same port, which is
  open all the time. Its viewers keep their connections and wait for that.
- **Answers that cannot move stay, and their data comes** (`viewers`, `kept.go`). The TLS state of a connection cannot
  leave its process. The old process keeps the connections and its channels' buffers; the new one writes each such
  channel's output into them over one local socket per channel, however many viewers and relay children read it
  (`channel/feed.go`). Films, catch-up and the Minute Delay are read on from the disk. A second socket carries the
  accounts: for every kept answer the new process holds a stand-in with its session, channel viewer and provider slot,
  so limits, kicks, expired lines, revocations, the bridge and the reports work as if it sent the answer itself. When a
  stand-in ends it tells the old process whom to end; the old one tells who left and what was sent, each second. Main
  hears of one process only.

**How long the old process stays.** Until its last viewer has left, at most one hour (`upgrade_keep_seconds` in the
agent's config, 3600 at most; `-1`: these viewers reconnect, as before). It then ends them spread over 30 s. Every 10 s
it looks at the machine's memory: when new channels would be refused for it, it ends its viewers within 5 s.
Should an answer not end when it is told to, the process exits 10 s after its time all the same. Without answers that
stay it still passes on the HLS segments it was downloading, for 3 minutes at most. There are
never more than two processes that last: when the next update's process serves, the one before the last ends its
viewers, who come back to the newest; so a viewer that stays through many updates reconnects at every second one. When
either process dies the other sees the socket close: the old one ends its viewers and exits within seconds, the new one
forgets them. After a failed update the old process feeds the viewers that stayed from its own new channel; after three
failed ones in a row they reconnect, because each leaves one more buffer in memory. `iptv-agent status` shows
`Old process` (fields `previous.pid`, `previous.viewers`), `/status.json` `previous_process`, `/metrics`
`iptv_agent_previous_process_viewers`.

**New workers.** Each worker notes the program it was started from (`worker/program.go`). When another one is installed
in its place, the agent gives new sessions to workers of the new one only, and an old worker ends with its last
session. So the update scripts (`agent_bins_sync` in the host command, `update_programs` in `lbinstall.sh`) put both
programs in place and hand over once; nothing is drained. A channel moves to a new worker when its source is opened
again. One that plays on without an end is moved by `agent/workers.go`, one channel every 5 s: at once while nobody
watches it, else after 24 hours; its source is read again then, as after a short fault, and its viewers keep their
connections. `iptv-agent status -field workers.follow` says `true` for an agent that can do this; any other one (the
way back to 2.0) is drained and restarted by the scripts as before. When the handover fails both programs are put back.

Not handed over, by design or as a limit. Nothing here opens a source before the old connection to it is closed:

- Sources over TLS after a redirect, radio streams with title data, sources of converted channels and HTTP sources
  through one of the operator's proxies (each process counts a proxy's connections itself) reconnect once. An HLS
  source with a separate audio rendition or in fMP4 goes on after a joint; a DASH source is opened as at a channel's
  start once the old process has stopped asking it, so some seconds may play twice. HTTPS, RTSP and RTSPS are read by
  workers and keep their connection.
- A film from a provider that the old process reads through one of the operator's proxies is not in the new process's
  count of that proxy's connections until it ends.
- Over TLS, viewers of a Direct Stream channel and of a channel or line with a visible fingerprint reconnect with their
  session. Turning the invisible mark on or off, or a new key, ends the viewers in the old process, which does not
  learn of it.
- A Minute Delay viewer in the old process (over HTTP too) goes on for the length of its delay (what was recorded before
  the update), then it reconnects.
- A viewer over plain HTTP whose player does not read when the update comes (paused, its buffers full) is not waited for
  longer than half a second, which the other viewers of the server wait too: it reconnects when it goes on.
- A push to another platform connects there again, and Main names it to the new process first.
- A film goes on; what the old process was copying into the cache in the background stops (`vod.Node.Close`) and starts
  in the new one. Import and variants are treated as on an agent restart (not tested across an upgrade).
- Soft closes Main scheduled (`close` with a time) are not handed over; Main's next list repeats them.
- Direct Stream viewers (#114) over plain TCP are handed over like a channel's MPEG-TS viewers, but there is no buffer
  to go on from: the old process writes whole TS packets only and stops between two; the new process opens the
  source again for each one, or takes over the worker session the old one left (HTTPS: the same provider
  connection), and writes on from the next whole packet (three packets in a row). The player keeps its connection
  and sees one discontinuity (the source's own counters and timestamps, nothing rewritten).
- The new process's link to Main starts again (the last contact is carried, so the rule for Main being away holds).

Measured (chaos tests with real processes in the Linux CI image; one channel over plain HTTP from a source that allows
one connection, in chunks or until the connection ends, and one HLS channel, each with a viewer over HTTP and one over
HTTPS; the version before and this one in turn, four runs each):

| | Before | Now |
|---|---|---|
| Upgrade call | 32 to 62 ms | 32 to 49 ms |
| Longest wait for data, source over plain HTTP | 0.09 to 3.0 s, mostly over 1 s | 45 to 79 ms |
| Longest wait for data, HLS source | 45 to 300 ms | 42 to 77 ms |
| Longest wait for data, source read by a worker (`TestChaosRelease`, development Mac) | 1.4 to 1.7 s | 42 to 65 ms |
| Connections of a viewer over HTTPS | 2 | 1 |
| Connections to the source; refused ones | 2; up to 2 | 1; 0 |
| HLS segments fetched twice | 2 or 3 | 0 |
| Memory before the update, then old and new process | 22 MB, then 22 to 24 MB (one) | 22 to 25 MB, then 21 to 22 and 22 to 25 MB |

On the development Mac the upgrade call takes 250 to 470 ms, before and now. The evidence run (below) with FFmpeg's
H.264/AAC pattern was made before this change: 0 decode errors in the TS and the HLS recording, both clients on one
connection, source served one connection.

Further measurements (development Mac, where not said otherwise):

| What | Measured |
|---|---|
| Change to a running channel in the first 10 s after an update, keyframes 2, 4, 10 and 12 s apart (`TestChaosZap`) | MPEG-TS 1 to 3 ms (before the update 0 to 2), over TLS 9 to 13 ms (7 to 14), HLS 12 to 25 ms (12 to 21); the first HLS viewer of a channel at most 2 ms later than before |
| Own encoder, RTMP and SRT, until its viewers have data again (Linux CI image) | 1.2 to 1.3 s |
| 500 channels, 1,000 viewers (Linux CI image) | upgrade call 100 ms, longest wait 137 ms, nobody ended; 384 MB before, then 269 and 231 MB |
| 2,000 viewers over HTTPS on one channel (Linux CI image) | upgrade call 29 ms, longest wait 64 ms, nobody ended; 310 MB before, then 313 MB in the old process and 49 MB in the new one |
| A player that does not read when the update comes | the others wait 0.54 s |
| DASH source; source through an operator's proxy | opened again: 87 ms; 1.8 s |
| A push to another platform | sends again after 5 s |

A second upgrade call while the first one finishes is refused. A viewer still writing when the handoff was sent is not handed late: its response
ends and it reconnects. Directories `<id>.p<pid>.<n>.hls` of a pid that a new process got after a reboot are kept
until the next start without that pid (tmpfs is empty after a reboot anyway).

**systemd.** `Type=notify`, `NotifyAccess=all` (after an upgrade the main process is the new one: it sends
`MAINPID` and `READY`), `KillMode=process` (workers outlive the agent, phase 2a), so `systemctl stop` reaches the
main process only: it closes its socket to the old one, which exits, and waits for that up to 5 s (`TimeoutStopSec` is
30 s). After an update the main process is no child of systemd, which then does not wait for its end and sends SIGKILL
right after SIGTERM. So the unit has an `ExecStop` that sends SIGTERM and waits until the process is gone. A reboot
signals both processes. When systemd starts a main process that died again, the old one has already seen it go.
`ExecReload=/bin/kill -HUP
$MAINPID` stays the certificate reload; upgrades go through `iptv-agent upgrade` or `kill -USR2 $MAINPID`.

**Drain** (by hand, when a handover is not possible, and for new workers under an agent that cannot take them in
itself). The node takes no new viewers: in LB mode the
report says `draining` (Main sends new viewers to other LBs, one LB at a time); standalone, new viewers get `503`
with `Retry-After: 30` and `/healthz` answers `503 draining`, so a balancer or a client goes elsewhere. Viewers
already watching go on: HLS segments and playlists of a known session, LB sessions, VOD Range requests that do
not start at 0. `iptv-agent drain -then restart` waits until nobody watches (channels, catch-up, Minute Delay, Direct Stream, titles) or 2 min, then hands over to a new
process with the workers stopped (the new process starts new workers from the program on disk; their sources
reconnect once) and the drain ends with it. A drain without a restart is kept across an upgrade.

| Admin call (admin socket only, #129) | CLI |
|---|---|
| `GET /admin/drain`: draining, since, viewers | `iptv-agent drain -status` |
| `POST /admin/drain?then=none\|restart&wait=2m` | `iptv-agent drain [-then restart] [-wait 2m]` |
| `DELETE /admin/drain` | `iptv-agent drain -off` |
| `POST /admin/upgrade` | `iptv-agent upgrade` |

The admin calls are served only on a Unix socket, `admin.sock` in the workers' runtime directory
(`/run/iptvos-agent/workers/admin.sock` as installed; `admin_socket` in the config overrides it): mode 0600, owned by
the agent's user, and the caller's credentials (`SO_PEERCRED`) must be root or the agent's user, so another user on
the machine cannot drain or restart the agent. The status listener has no admin
routes. The socket is handed to the new process with the other listeners on an upgrade. The CLI (`-config`, or
`-socket`) calls the socket; only when nobody listens there (an agent from before #129, the one an update replaces)
it calls the old routes on the status listener. The upgrade always starts the agent's own path. `/status.json`
shows `draining`, `/metrics` has `iptv_agent_draining`.

**Protocol N-1** (`uplink.ProtocolVersion`, now 4; 3 added the `channels` message and the viewer's address in reported sessions, #45; 4 the `routes` message and the relay hops in reports, #52). Main and agents may differ by one version during an update. The
link only grows: message types and fields are added, never removed, renamed or given another meaning or type, and a
new field's zero value means what the older version did; receivers ignore message types and fields they do not
know (the LB skips unknown control messages, JSON decoding drops unknown fields); a feature that needs both sides
waits until every agent reports a protocol that has it. Reports carry `agent_version` and `protocol` (absent: 1).
The handover state between two agent processes follows the same rule (`HandoverProto`, `upgrade.Proto`). Tested:
an unknown message type and unknown fields on the control stream, reports of an older and a newer agent.

**Chaos tests** (in `scripts/ci.sh` and GitHub Actions; Linux, no Docker; a red run blocks a release).
`internal/engine/chaos` runs the real `iptv-agent` and `iptv-worker` against an HTTPS test pattern;
`internal/engine/agent/chaos_test.go` runs in process. Numbers from the development Mac:

| Test | Asserts | Measured |
|---|---|---|
| `TestChaosAgentUpgrade` | one source connection, same worker, TS viewer connected with continuity counters and timestamps intact, longest wait ≤ 3 s, HLS session's playlist goes on, an old segment still served | 243 ms upgrade, 238 ms longest wait |
| `TestChaosSwitch` | sources over plain HTTP (chunked, and until the connection ends; one connection allowed) and HLS, viewers over HTTP and HTTPS: one source connection, no segment twice, one connection per viewer, every picture once, wait under 1 s; Main sees each viewer once with its session and growing bytes; the old process ends with its last viewer | table above |
| `TestChaosSwitchKick` | a kick, a revoked line and the same session opened again end the viewer in the old process | |
| `TestChaosSwitchChain` | three updates with viewers over HTTPS: never more than two processes stay, one source connection, the plain viewer without a joint | |
| `TestChaosSwitchBroken` | a broken program and two failures after the handoff: the viewer over HTTPS keeps its connection, the next update works | |
| `TestChaosSwitchStop` | SIGTERM or SIGKILL to the main process: the old one ends too | |
| `TestChaosSwitchTime` | the time is over, or keeping is off: the viewer comes back with its session | |
| `TestChaosZap`, `TestChaosZapWorker` | a change to a running channel after an update, and after one that failed, is as fast as before it | above |
| `TestChaosSwitchPaused`, `TestChaosSwitchSegments` | a player that does not read holds up nobody for long; a source with 20 s segments loses and repeats nothing | above |
| `TestChaosEncoder` | own encoders (RTMP, SRT; FFmpeg) connect again after an update and after one that failed, their viewers stay connected | above |
| `TestChaosRelease` | the update steps of both scripts with two builds of different versions: one handover, one connection per viewer, a failure puts both programs back | above |
| `TestChaosSwitchReopened`, `TestChaosSwitchRecording`, `TestChaosSwitchPush`, `TestChaosSwitchCertificate` | DASH and a source through a proxy are opened again, one connection at a time; a recording has no gap and no repeat; a push goes on; a new certificate is used during the handover | above |
| `TestChaosSwitchMany`, `TestChaosSwitchMemory`, `TestChaosIdle` | many channels and viewers (`IPTVOS_LOAD_CHANNELS`, `IPTVOS_LOAD_VIEWERS`, `IPTVOS_LOAD_IDLE`) | above |
| `TestChaosRandomKill` | one of the two processes is killed at a random moment during or after an update (`IPTVOS_KILL_ROUNDS`): all viewers play again, no processes pile up, never two connections to the source | 60 rounds: 5.5 s at most |
| `TestChaosService` | with `IPTVOS_SYSTEMD=1` only (run by hand in a systemd container): stop and restart of both units before and after an update end every process and leave no files | 125 to 264 ms |
| `TestChaosReleaseOld`, `TestChaosSwitchOldVersion` | with `IPTVOS_OLD_AGENT` only (run by hand with 2.0.7): an update from a released agent and back to it works as before | |
| `TestChaosUpgradeToBrokenBinary` | a program that does not start: the old agent goes on, viewer unaffected | 22 ms longest wait |
| `TestChaosUpgradeFailsAfterHandoff` | the new process takes the handoff and fails (its status address is taken): the old agent takes everything back, one source connection, a new viewer has data ≤ 5 s | 1.0 s |
| `TestChaosAgentKill` | SIGKILL and start again: the worker keeps the source (one connection), the viewer has data ≤ 5 s after the start | 0.7 s |
| `TestChaosWorkerCrash` | SIGKILL the worker: the viewer's connection stays, data again ≤ 5 s (one source reconnect) | 1.0 s |
| `TestChaosSourceLoss` | source silent 5 s: viewer connected, data ≤ 3 s after it is back, HLS moves on during the gap | 0.2 s |
| `TestChaosMainAwayAndBack` | Main away 2 s (policy shortened, within the bridge): viewers play on, a new viewer is refused (`503`), link back and tokens and reports work again | link back 0.6 s after Main |
| `TestChaosRecordingDiskFull` | the disk check says full: recording stops, the live viewer plays on, recording starts again when there is room | stop and restart within one check (50 ms in the test; 10 s in production) |

In-process tests: `TestHandoverKeepsSourceAndViewers` (freeze one agent, resume a second from its handoff:
source, TS continuity through Go's chunked decoder, HLS window and session), `TestFreezeThenThaw` (rollback),
`TestDrain`, `upgrade` (descriptor passing with a re-executed test binary: listener and connection, no hello,
refused hello, rollback after commit, 150 descriptors and a 1 MB state), timeline, HLS window and access state round
trips, and the worker fixes found by the evidence run (a keyframe burst larger than the queue, stale batches after
a re-attach). For the viewers that stay, `kept_test.go` (accounts, rollbacks, memory, films, a handover without the
new fields), `channel/feed_test.go` and `channel/carry_test.go`. Not tested: a real disk filling up (ENOSPC on write),
TLS viewers on a real play domain, Main's side of draining (not built).

## Phase 5: recording, catch-up and Minute Delay (`internal/engine/record`, `internal/engine/agent/timeshift.go`)

The recorder is one more reader of the channel buffer (`Channel.Tap`), never a second connection to the source. It
holds the channel running (`Channel.Hold`: no idle stop, not counted as a viewer) and writes the normalized output to
disk. Owner decisions: #26.

| Part | Rule |
|---|---|
| Where | Per channel `record` and `timeshift_days` (1–365) in the channel config; `record_node` names the node that records it (empty: every agent that has the channel). The node's name is `record.node`, in LB mode by default the LB id. The recording directory `record.dir` (meant to be its own disk) is required when a channel is recorded on the node; the agent refuses to start without it. The installers set it (Default layout below) |
| Files | Per channel `<dir>/<channel>/<id>.ts` and `<id>.idx`, a new pair (chunk) every 10 min, and `archive.json` (the archive's retention and channel number). The TS file holds whole GOPs back to back, each from a start point (PAT, PMT, keyframe). The index has a 16-byte header (`IPTVRIDX`, version 2) and one 56-byte record per GOP: wall time (ms), offset, size, wall and media (DTS) duration, HLS segment number, discontinuity sequence, flags, CRC-32C of the GOP's TS data, CRC-32 of the record. An index without the header (the 48-byte records before #31) is not read: its chunk is dropped |
| Crash safety | The index is append-only and each record is written after its GOP's data. A chunk that closes is fsynced (TS file, then index) and then sealed: a last record that says its data reached the disk. At start every chunk is checked: the index is cut after the last record that is whole, passes its CRC, is contiguous and lies inside the TS file. A chunk that is not sealed (it was open at a crash or power loss) has its data read once and checked against each GOP's CRC-32C: it is cut before the first GOP whose data is zeroed, torn or short, then fsynced and sealed, so the next start reads nothing; a sealed chunk is not read again. The TS file is cut after the last kept record's data (the GOP being written is lost, nothing else). A chunk without a valid record, a TS file without an index and an index without a TS file are removed. Segment numbers a player or cache may already hold never name other bytes: a process crash loses only the GOP being written, which had no number yet, so numbering goes on; the numbers of records dropped by the data check are skipped; when records may be lost unread (a torn or damaged index record, data lost: a machine crash or power loss) 1000 more are skipped. Chunks are fsynced when they close, not per GOP: after a power loss the newest GOPs of an open chunk can be lost (up to a chunk, 10 min; the file system usually wrote most of it), never served as zeros. The check reads at most one open chunk per channel |
| Clock | Start times are the wall clock but only go up: when the clock steps back (NTP, a resumed VM) the next GOPs get the last start + 1 ms, so nothing is lost or reordered; time order is not checked at recovery |
| Holes | A pause in the data longer than 3 s (source gap, recorder or agent down, a jump of the buffer reader) is a hole; the GOP after it, a joint and the first GOP after a recorder start carry a discontinuity. Once the data has paused that long the open GOP is committed and its segment closed (the data that resumes waits for the next keyframe), so the playlists can list it. A hole of H ms takes ceil(H / 6 s) segment numbers before the next segment's: they are its gap entries in the playlists. Holes are kept in memory (newest 1000) and rebuilt from the index at start |
| Segments | GOPs are grouped into HLS segments while recording: a segment is one GOP or several whole GOPs while they are shorter than 4 s (media time); a discontinuity and a new chunk start a new segment. Segment numbers only go up, also across restarts, so a segment URL always names the same bytes; the numbers of a hole's gap entries are never a segment's. The 1000 numbers skipped after a power loss are listed as further gap entries of the hole that follows, sharing its last 6 s (each a few ms long); after a process crash there are none |
| Retention | Whole chunks are deleted once they ended more than `timeshift_days` ago (checked every 10 s). The retention is kept in `archive.json`. A channel no longer recorded on the node (its recording moved to another server, catch-up turned off, the channel removed) keeps its archive: it is still served (catch-up of the range it holds; Main sends viewers there) and its chunks expire by the retention it had (365 days when `archive.json` is missing), or earlier for space like any other; once empty the archive and its directory are removed. Catch-up turned off therefore does not delete the recordings at once. A directory under `record.dir` that is not a channel's (a dot or space in its name) is left alone with a warning |
| Planned recordings (protocol 28) | A channel Main sends with `record` and `record_minutes` is recorded for a plan only: started without a viewer like any recorded channel, its chunks kept for that many minutes instead of `timeshift_days`, and no catch-up is offered from it (that follows the channel's own catch-up days on Main). A planned recording never lowers the time an archive that holds something is kept for (a longer plan before it, or the channel's catch-up from before it was switched off). With `record_yields` the recorder gives its provider connection away when Main asks for it (`yield`) and records on afterwards; without, it keeps it. When the plan ends Main imports the part with `VODRecord.Partial`: what there is of the time is copied even when its start or end is missing, and Main counts the missing seconds from the archives of the report. An agent before 28 ignores the fields; Main does not send such a channel to it and the plan says to update the server |
| Disk | Checked every 10 s on the file system of `record.dir`: at 85 % used a warning (status, metrics, log); at 92 %, or with less than 5 GB free, the oldest chunks of any channel are deleted, whatever their age, until it is below again (if a deletion frees nothing, the check logs an `ALARM` and deletes nothing for 10 minutes, then twice as long each time up to 6 hours, or until free space grows, so files held open or data outside the directory never wipe the archives). From then on `Store.CatchupFirst` holds until 2 % more are free or nothing closed is left to delete: imports, downloads and variants on the same file system wait; at 97 %, or below 5 GB free with nothing left to delete, recording stops (`Store.Writable` is false: imports must check it too) and starts again when there is room. A disk that cannot be measured counts as full. Only the recording directory is touched: VOD lives elsewhere. Thresholds: `record.warn_pct`, `prune_pct`, `stop_pct`, `floor_gb` (0 < warn ≤ prune < stop ≤ 100, else the agent refuses to start) |

**Catch-up URLs** (Xtream-compatible; the start time is in `record.timezone`, default UTC):

| URL | What |
|---|---|
| `GET /timeshift/<user>/<pass>/<min>/<YYYY-MM-DD:HH-MM>/<ch>.ts` | One MPEG-TS stream from the GOP whose keyframe is the nearest at or before the start, holes skipped (concatenated). While the programme runs it follows the recording until its end |
| `GET /timeshift/<user>/<pass>/<min>/<YYYY-MM-DD:HH-MM>/<ch>.m3u8` | HLS media playlist: `EVENT` (no `ENDLIST`) until the span has ended and its last segment is complete, then `VOD` with `ENDLIST` (an `ENDLIST` is never taken back). A segment still being written is never listed. A hole between two segments is listed as gap entries (`EXT-X-GAP`, 6 s each, the last one shorter), so the playlist's timeline is the wall clock's; the segment after it gets `EXT-X-DISCONTINUITY` with `EXT-X-PROGRAM-DATE-TIME`; the first entry carries the date too. `EXT-X-TARGETDURATION` is the archive's: at least 8 s (twice the joining length), raised only when a segment longer than any before is recorded (rebuilt from the index at start), so a running playlist keeps its target |
| `GET /timeshift/…/<ch>/<seq>.ts` | One complete segment (`Content-Length`, `Cache-Control: max-age=3600`); unknown, still open or a gap entry: `404` (a player that does not know `EXT-X-GAP` asks for it and goes on) |

In LB mode a token request (TS and HLS) is answered with `302` to the same URL with `?s=<session>`, so playlist reloads use the session. A span with no recording: `404` when it lies before the archive (or after it), `503` when it falls into a hole.
`<min>` is 1 to 1440. Admission is the same as for live: standalone without a check (user and password are not checked,
as for `/live/`); in LB mode Main's token (`?t=`, then `302` to `?s=<session>` for the TS form) or an LB session; a
line login without either is refused (K-251: `403`, `503` while Main is away). The HLS
playlist's segment URLs carry the session.

**Minute Delay.** Per channel `minute_delay` (minutes; it needs `record` and must be shorter than the timeshift).
`/live/<ch>.ts` then plays from the recording: it starts at the GOP whose keyframe is the nearest at or before
now − N min and sends each GOP 1 s before it is due, so the viewer stays N minutes behind; nothing but a read buffer
is held in memory and channel admission is not asked (the disk is the only cost). `/live/<ch>.m3u8` answers a master
playlist whose variant is `/live/<ch>/delay.m3u8`, a sliding window of the 6 newest entries that started
at or before now − N min (segments `/live/<ch>/d<seq>.ts`). A hole is in the window as gap entries, also while it
still lasts and a recorder waits for the data (6 s each from its start; without a recorder the window stays as it is; an entry keeps its number and start once the hole has ended, only the last
one's length is then known), so a viewer plays through a hole of any length; the window is never empty while the
archive reaches back to now − N min. The live HLS playlist and segments of a delayed channel (`/live/<ch>/index.m3u8`, `/live/<ch>/<seq>.ts`) answer `403` unless
the fallback to live is in effect, so the delay is not bypassed by editing the URL. When the recording cannot serve the delay (not recorded
on this node, no data reached the archive for 30 s, or the archive does not reach back N minutes yet; a recorder restart or a chunk change does not count) the request falls back:
`delay_fallback: live` (default) plays live, `stop` answers `503`; either way the log gets an `ALARM` line and
`iptv_record_delay_fallbacks_total` goes up. A delayed MPEG-TS viewer whose recording stops ends after 30 s without
data, its reconnect falls back.

**Status and metrics.** `/status.json` has `recording`: node, the disk check (size, free, used %, level `ok`, `warn`,
`prune`, `stop`, thresholds, chunks deleted for space and by age) and per channel the state (`recording`, `starting`,
`waiting: …`, `stopped: disk full`, `stopped: Main away or server cancelled`, `elsewhere`), the archive span, bytes,
chunks, holes (count, seconds, the newest 20), delay viewers and fallbacks. `/metrics`: `iptv_record_recording`,
`iptv_record_archive_seconds`, `iptv_record_archive_bytes`, `iptv_record_holes`, `iptv_record_hole_seconds`,
`iptv_record_delay_viewers`, `iptv_record_delay_fallbacks_total`, `iptv_record_timeshift_requests_total` per
channel; `iptv_record_disk_used_ratio`, `iptv_record_disk_free_bytes`, `iptv_record_disk_level` (0–3),
`iptv_record_pruned_chunks_total`, `iptv_record_expired_chunks_total`. `kept` lists the archives of channels no
longer recorded here (span, bytes, retention). The HTML status page (`/status`) has a Recording section: the disk
(used share, level, free space, thresholds, chunks deleted), per channel the recorder's state, catch-up days, the
archive's span and size, holes, Minute Delay with its viewers and fallbacks, catch-up requests, and the kept archives.

```json
{"record": {"dir": "/srv/iptv-record", "timezone": "Europe/Berlin"},
 "channels": [{"id": "news", "num": 7, "sources": [{"url": "http://…"}],
               "record": true, "timeshift_days": 7, "minute_delay": 60, "delay_fallback": "live"}]}
```

Tested: index round trip, recovery from a torn and a damaged index record and from TS data after the last record,
lost chunk files, numbering and a hole across a restart, seeking (keyframe at or before the start, holes), TS over a
hole, playlists (EVENT vs VOD, the open segment left out, discontinuity at a hole), the disk levels and the floor with
a fake disk, retention, Minute Delay (plays N behind, sends nothing early, not ready without a recorder) with a
manual clock; in the agent with the test pattern at ten times real time and a 100 ms "minute": catch-up TS and HLS,
the delayed channel about 9 s of media behind live, delayed HLS, both fallbacks, metrics and status, admission in LB
mode (token, session, replayed token, line login refused while Main is there, segments need the session).
`IPTV_FFMPEG=1 go test -run RecordingDecodesWithFFmpeg ./internal/engine/agent/` records 20 s of FFmpeg's H.264/AAC
test pattern (B-frames) and decodes the catch-up as HLS segments and as one TS stream with FFmpeg: 500 of 500 video
frames, no decoder warning (13 Dec 2026, development Mac).

Review fixes covered by tests: token-opened HLS catch-up survives a playlist reload, an ended span with an open last segment stays EVENT, a clock step back loses nothing, segment numbers skip after a cut, a stray directory and bad thresholds, the live playlist of a delayed channel refused.

Rest of #31, tested: a power loss simulated on an open chunk (its tail zeroed, a zeroed page in the middle, the
file shorter, one bit flipped): every damaged GOP and those after it are cut, nothing zeroed is served, the chunk is
sealed and the next start reads nothing; a sealed chunk is not read again. Catch-up over a 20 s hole: four gap
entries (6, 6, 6, 2.5 s), the playlist's length the span's, each URI's number its media sequence number, the same
playlist after a restart. A delayed HLS window walking through a 10 minute hole while it lasts and after it ended:
always 6 entries, no entry changes its number, kind or length (but the last of a running hole), one target
duration. An 11 s segment raises the target to 11, kept after a restart. An archive whose channel is released
expires chunk by chunk and its directory goes; an archive in use is kept empty; one without `archive.json` gets
365 days. In the agent: the HTML page, a channel dropped from Main's list whose archive is still served by number
(TS, HLS, a segment) and reported. Evidence with FFmpeg (`TestCatchupHoleWithFFmpeg`, real time, Linux container,
internal test archive `2026-12-13-catchup-gaps`).

Main's side (settings, the timeshift server, routing catch-up and delayed viewers to it, alarms) is under "the panel
as Main" above. The agent also takes the start as Unix seconds (Main's links) and redirects
`/streaming/timeshift.php?username=&password=&stream=&start=&duration=` to the path form. The archive does not move
with the timeshift role: each server keeps and serves what it recorded (see Retention) and reports its ranges; Main
sends a catch-up to the server that holds its start (below). A gap entry has no slate: players that know `EXT-X-GAP`
(hls.js, AVPlayer, ExoPlayer) skip it, others get `404` for it. Not built yet: imports (they must stop with
recording). Not tested on real players or a real disk filling up.

## Phase 6: VOD (`internal/engine/vod`, `internal/engine/agent/vod.go`)

Files, not channels. A server with a library imports files and is their **home node**; mirrors and LBs serve them
through a pull-through cache. FFmpeg is used only here (import and variants), never on the live path and never on
play: delivery is the file itself with HTTP Range requests.

| Part | Rule |
|---|---|
| VOD node (`vod.node`) | Serves files only: the agent refuses a config with channels, so it never opens a live source, holds a live buffer or seeds a channel |
| Default layout (#71, #104, #105) | Nobody edits the config: both installers (`install-panel.sh`/`iptvos render` and `iptvos agent-sync` on Main, `lbinstall.sh` on an LB, also on **Update agent**) run `iptv-agent storage-setup` of the release (`vod-setup` is the same command under its first name). It gives the config, key by key, what it lacks of the default storage and keeps every key it has: `library`, `state_dir` and a `cache` on the file system with the most free space (`vod.DefaultRoot`): the candidates are the mounted writable ext2/3/4, xfs, btrfs, zfs, f2fs and bcachefs file systems outside `/boot`, `/home`, `/root`, `/tmp`, `/usr`, `/var/log`, `/run`, `/snap`, `/media` and the container tools' directories; the most free space wins, and when that is the state directory's own file system the root is `<state dir>/vod` (`/var/lib/iptvos/agent/vod`), else `<mount point>/iptvos-vod`. The cache is 10 % of that file system (at most 500 GB; none below 5 GB). Without a `derivatives` key: HLS, subtitles and poster (trickplay stays off: an encode per title). Without a `watch_folders` key: `<root>/watch/movies` (movie) and `<root>/watch/series` (series), where `<root>` is the library's own root (`library/` and `state/` side by side), else the new default root. Without `record.dir` (not on a VOD node): the recording directory beside a default root (`<state dir>/record`, or `<mount point>/iptvos-record`), inside a root set by hand (`<root>/record`), so catch-up and Minute Delay record; the disk rules of the recording guard that disk. A key set on purpose stays (`"derivatives": {}`, `"watch_folders": []`, a `record.dir`); a library that is set stays (an update never moves files). Only the edited block is rewritten (`confedit`); the rest of the file stays byte for byte. Directories are made by a walk from `/` one directory handle at a time: missing parents are root's (0755), the new directory goes to the service user (0750, by its handle); a link is followed only in a directory root owns and nobody else may write to, anywhere else the command refuses and the config stays. The installers add the directories outside the state directory to the unit's `ReadWritePaths`; a running agent takes the new settings by handover, or with one restart when the service may write to a new directory only then (a handover keeps the old sandbox). The LB install also installs FFmpeg. VOD that cannot start (its config or directories) leaves the agent running and the report says why (`vod.error`); a library without FFmpeg reports `no_ffmpeg` |
| Import queue (`vod/ingest`) | Uploaded (`Pipeline.Add`) or found (Watch Folder) → `hash` (SHA-256 over the size and the first and last 4 MB) → `verify` only for a candidate duplicate (same quick hash): full SHA-256 of both files in its own background worker; equal full hashes make the file a `duplicate` of the other → `probe` (FFprobe, then the conformance decision) → `conform` → `derive` → `ready`. A file that is not ready is not listed. Workers per stage (hash 2, verify 1, probe 2, conform and derive bounded by the FFmpeg slots). Every job is a JSON file in `state_dir/jobs/`, written when it enters a stage; after a restart each job resumes at the stage it was in (a cut-off conform or derive starts that stage over, earlier stages are not repeated). `GET /vod/queue.json` (admin listener) shows the queue: stage per file, running or waiting, the decision, errors, the FFmpeg slots. A failed job is retried with `Pipeline.Retry`; when a job fails, the oldest file deduplicated against it is imported instead and the other duplicates point to it. With recording on the node, conform, derive and variants pause while `record.Store.Writable` says the disk is full, or `CatchupFirst` that recordings on the same disk are being deleted (`paused` in the queue; `vod.catchup_first` in the report, and Main places new files elsewhere) |
| Conformance (`ffx.Decide`) | Output is always MP4 with the index at the front (`-movflags +faststart`). Every stream fits (video H.264 8-bit 4:2:0 up to High, or HEVC Main/Main 10; audio AAC, MP3, AC-3, E-AC-3): **remux** only. Otherwise **encode once**, only the streams that do not fit (video to H.264 High, CRF 20; audio to AAC, at most 5.1). An MP4 track has one audio configuration: AAC in a transport stream whose channels or sample rate change on the way (`Runner.AACVaries`, read from the ADTS headers) is encoded too, with the channel count most of it has. The resolution never changes without an explicit profile (`profile.max_height`: e.g. 4K → 1080p); without one a 4K file stays 4K, also when it is encoded. Subtitles and data streams stay out of the MP4; cover art is not taken for the video |
| Derivatives | `vod.mp4`; optional (`derivatives`): HLS VOD (`hls/master.m3u8`, `hls/index.m3u8` with `EXT-X-PLAYLIST-TYPE:VOD`, MPEG-TS segments, fMP4 for HEVC; stream copy), trickplay (sprite sheets of 10×10 thumbnails every 10 s, an image playlist with `EXT-X-IMAGES-ONLY`/`EXT-X-TILES` in the master as `EXT-X-IMAGE-STREAM-INF`, and `trick.vtt` with `#xywh`), `poster.jpg` (at 10 % of the duration, at most 5 min in, at most 720 lines), text subtitles as WebVTT (`subs/<n>-<lang>.vtt`; picture subtitles are noted as skipped), extracted once at import, and after them the `.srt` and `.vtt` files next to the source (`ingest/sidecar.go`: its name plus a language and `forced`, or a folder `Subs` beside the only video of a folder; at most 32, 2 MB each, opened the way the source is, `Config.Pin`; one that cannot be read is noted as skipped; not for a copy from another server, which brings its subtitles itself); with HLS also as subtitle renditions (`hls/sub<n>.m3u8`, one segment `hls/sub<n>.vtt`: the WebVTT with `X-TIMESTAMP-MAP` on the segments' clock, read from the first segment's and `vod.mp4`'s start times; `EXT-X-MEDIA:TYPE=SUBTITLES` in the master, the variant with `SUBTITLES="subs"`). `meta.json` next to them: size, ETag (the quick hash of `vod.mp4`: a file under an id never changes), whether old devices need a variant |
| Watch Folder (`ingest.Watcher`) | Per server, `watch_folders` with kind `movie` or `series`, scanned every `watch_interval` (default 5 min). A file is queued once it has the same size and time in two looks at least `Settle` apart (10 s, or the interval when that is shorter; a copy still running waits), or at the first look when nobody wrote to it for as long as the two looks of that kind of scan are apart (the interval; 10 s for a scan that was asked for); hidden files and directories and partial downloads (`.part`, `.tmp`, `.crdownload`, `.!qb`) are skipped; links are not followed; a file the import already has (path, size, time) is not queued again, also after a restart, and is not opened (`Pipeline.Index`: one pass over the jobs per scan). A scan rests after every 256 entries for as long as they took (at most 50 ms), and after every file it queues for as long as that took (one synced job file each); one pass queues at most 500 files, the rest is reported as `later` and queued by the next passes, 2 s apart, without another walk. A found file is opened with `O_NOFOLLOW|O_NONBLOCK` and must be a regular file, when it is queued and when it is hashed (`Job.Found`); a found file with the quick hash and size of a job that was removed is not imported again (an import by its path is). `Pipeline.add` finds a path's jobs in a map, not in a pass over all jobs. Main can add folders of its own (`vod_watch`, see Main ↔ LB): kept in `watch-folders.json` beside the agent's state so that they go on while Main is away, each checked by the node itself before every scan (`watchpath.go`: absolute and clean, below one of `watch_roots` with every link resolved, not a system directory, not one of the node's own directories, not in or around another folder; directories are compared by name and by `os.SameFile`, a path that is not below a root as written is `outside` before the disk is asked, and so is one a link leads out of, whether it exists or not). The node's own directories include the agent's state (`KeepDir`), but for `<root>/watch` of a default layout inside it. `watch_roots` absent: `<root>/watch` of a default layout, else none, and none when the config says `"watch_folders": []`; `[]`: none. Each folder of Main has a random key beside its number (`engine_watch_folders.key`): the node keeps it in the job (`Job.FolderKey`), forgets what it saw when a number comes with another key, path or kind, and names a ready file's folder (`VODReady.Folder`, `FolderKey`) only while it has that folder under that key and the file's path is in it; Main takes the folder only when number and key are its own, so a number that meets another folder (a restored panel) gives it no file. A new folder, or one switched on, is scanned at once. A folder of Main with the path of a config folder replaces it while Main lists it and is walked as the config wrote the path. Each folder keeps its last result (when, duration, found, new, known, skipped by reason, up to 200 names, `error` such as `missing` or `denied`, `emptied`, for a day, when a folder that had files has none) and that of the last dry run; the report goes by the last look at the folders and never reads the disk itself (a drive that hangs does not hold the reports; a look older than 30 s, or a new list from Main, starts one in the background), and carries at most 2,000 file names and 256 KB of them over all results, the newest first, and only for 20 s after a scan: then a result is `held` (Main keeps the names and asks with `names` when it has none, e.g. after its restart); directory listings are answered one at a time, each kept under its ref for 30 s (`listings`), opened with `O_DIRECTORY|O_NONBLOCK`; at most 200 folders of Main per node; a folder that is gone or empty removes nothing: sources are never compared with the library. Never deletes or writes in a folder. Metadata matching (TMDB) is not built: `ingest.Matcher` is the hook, called once a file is ready |
| FFmpeg (`vod/ffx`) | `ffmpeg.ffmpeg` and `ffmpeg.ffprobe` are config paths (default from `PATH`). Each run is a child process in its own process group, nice 10, `RLIMIT_AS` 4096 MB on Linux (`rlimit_as_mb`, -1 none); both are set right after the start (Go cannot set them between fork and exec), before FFmpeg has opened its input. Stop: SIGTERM to the group, SIGKILL after 3 s. Inputs are passed as `file:` with `-protocol_whitelist file`, so neither a name nor a file's content (a playlist disguised as `.mkv`) makes FFmpeg read another file or a URL; files FFprobe sees as HLS, concat, image sequences or pipes are refused. At most `ffmpeg_slots` runs (default 2) |
| Delivery | `GET /vod/<n>.mp4`: 200 or 206 with `Accept-Ranges`, `Content-Length`, `Content-Range`, a strong `ETag`; a seek is a Range request; `If-Range` with the same ETag resumes an interrupted download, with another one the whole new file comes; 416, `If-None-Match`, HEAD. `GET /vod/<n>/<derivative>` serves the HLS playlists and segments, trickplay, poster, subtitles; playlists and `trick.vtt` get the session in every link. A response whose viewer takes nothing for 30 s ends |
| Sessions and counting | In LB mode exactly as live: Main's token (`?t=`, once) opens an LB session and answers `302` to `?s=<session>`; Range requests, seeks and resumes use the session, never a token. A VOD token names `uplink.VODChannel(num)` (the number with the top bit set), so a channel's token never opens a file and the other way round. Several Range connections of one session are one viewer; the session counts against the line's connections like a live one and is in the reports. A revoke, a soft close or "cancel server" ends running downloads at once, and the bridge ends them as live (K-251). `/movie/<user>/<pass>/<num>.<ext>` and `/series/…` on a server are refused like a live line login |
| Home node and mirrors (`vod/place`) | Main places a ready file (pure planner): the home node in the requested region when a node there has room, else anywhere, the most free space wins, 5 % of a node's capacity stays free; mirrors first one per other region, then more by free space. `place.Origins` orders a node's tries: home, mirrors in its own region, the other mirrors |
| Pull-through cache (`vod/cache`) | Mirrors and LBs: a hit is served from disk; a miss is passed through to the first origin that has the file while a background download (2 at once, ended after 30 s without data) fills the cache; the next request comes from disk. Small files read whole (playlists) are downloaded first. Origins: `GET /vod-origin/v1/<id>[/<name>]` with the LBs' mutual TLS (link certificates, like `/relay/v1/`) on the play port, chosen by the relay server name; answered from the library or the cache only (never pulled further). The client is picked per request, so a renewed link certificate is used at once. A revoke, close or cancel also stops a download served from disk (the next write fails). Background downloads end on shutdown; an origin that sends no headers for 15 s is given up. **Failover**: 404, a network error, a 5xx or a copy with another ETag → the next origin; none can serve → `503` with `Retry-After` (30 s) and an alarm (log, `iptv_vod_unavailable_total`, `vod_alarms` in the next report) |
| Tiers, LRU, pins | Its own pool, apart from the live buffers and the live HLS directory: `cache.hot` (SSD) and optional `cache.cold` (HDD), each with a size. New files go to hot; over its size the least recently used go to cold (copied in the background, served from where they were until then), cold over its size deletes its least recently used; a cold hit moves back to hot. Pinned titles (`pinned` in Main's list; a pinned file id pins its derivatives) are never evicted or moved to cold; a tier full of pinned files goes over its size and says so. The cache survives a restart (partial downloads are removed; the LRU order after a restart is that of the last writes) |
| Old MAG / HEVC (`vod/variant`) | Per line `direct` (default) or `variant` (Main's `lines`: the line's VOD mode, by default `variant` for MAG lines). Direct first: a line on `variant` gets the original when it already plays on old devices (H.264 ≤ 1080p, AAC/MP3/AC-3 stereo: `ffx.CompatProfile`). Otherwise the compatibility variant `compat.mp4`, made once per file on its home node in the variant class of the FFmpeg slots: a free slot goes to a waiting variant before any import, at most `variant_slots` (default 1) at once. Until it is ready the device gets `503` with `X-VOD-State: preparing` and `Retry-After` (no alarm); LBs pass it on and cache the variant once it is there. The first `variant_prebuild` (default 20) of Main's `popular` list get their variant in advance. A failed variant is tried again on a request after 10 min |
| Main ↔ LB | Additive: the `vod` control message (files with num, size, ETag, origins, pinned, needs-variant; removed ids; line modes; popular ids), the `vod_import` message (download a URL, Main's own link address with the link certificate, or take a file of a Watch Folder; a file on another LB's origin address with `origin` set, fetched with the relay's link certificate, for a new home; retry, forget a request, delete a library file: its job becomes `removed`, so a Watch Folder does not take the source again, while an import asked for by path takes it anew; `max_bytes`: the largest file Main takes, else the node's own 500 GB), and in the report `vod_alarms`, `vod_ready` (imported files Main has not listed yet, up to 500 per report, until Main lists them) and `vod` (library, cache, the library disk's size and free space, the import queue's files that are not ready, at most 200, and the state of Main's import requests, kept in `state_dir/imports.json`; `error`, `no_ffmpeg`, `pins_too_big`, `moves`: the library takes copies from other LBs). A download needs twice its size and 5 % of the disk free (checked at the start, and every GB when no length is given) and stops at the size limit. A mirror fetches its pinned files ahead (one at a time; a failed one waits 1 min, then twice as long each time, at most an hour); a pinned file larger than the hot tier is never fetched (it would stay over the tier's size for good): one alarm and `pins_too_big` in the report. The `vod_watch` message (protocol 28, additive): `set` with the whole list of Main's Watch Folders for this node (id, path, kind, off), `scan` (a folder, `dry` or not, a `ref` the result carries) and `list` (the directories below a path inside the allowed roots: names only, at most 200, answered in the report's `vod.watch.listing`); the report's `vod.watch` has the allowed roots, every folder with its state (`refused` and why, `scanning`, `last`, `dry`) and the interval, and `vod_ready` names the folder a file came from. An agent without `vod.watch` in its report is an older one: Main sends it no `vod_watch` (it would ignore the unknown message) |
| File check (`vod/check.go`) | A file has no second source, so the home node looks for broken ones and names them in its report (`vod.checks`, `vod.faults`, at most 500: `id`, `reason`, `detail`, `since`). Every hour: is each `vod.mp4` there with its size (`missing`, `changed`). Once a week per file, at most one a second: the quick hash against the ETag (`changed`, `unreadable`), and from the import's probes `no_video` and `short` (more than 5 % and a minute less than a Matroska or MP4 source stated; a transport stream's length is a guess and does not count; the length is that of picture and sound, not of subtitles). Once per file: 8 parts of 5 s decoded (`ffx.Damaged`, in an import slot, at most half the time; two parts with broken data, or three messages in one, make it `damaged`; messages about missing references, normal after an open GOP, do not count). Every hour again: a file that could not be read. At once: a file that could not be opened for a viewer, and one Main asks about (`vod_import` with `check`). State in `state_dir/checks.json`. The library's disk away (`vod/library.go`): `vod.library_gone`, looked at every minute, and no file is marked. `<library>/.iptvos-library` holds a random id, `vod-library.json` in the agent's state directory the same one: both agree, it is there; the marker missing, unreadable or not there, it is away, unless more than half of the files are there (the marker is written again). A library without a known id (from before) is judged by its files and gets a marker only when most are there. Another library's marker is taken over unless all files are missing; an empty marker made by hand says "this is the library now". While away nothing is imported, deleted or created in its place, by `storage-setup` neither; once it is back the queue goes on and every flagged file is checked at once. A faulty file's source may be imported again (it is no duplicate of it). Nothing is deleted or refused by a check; the panel keeps the fault on the file (`engine_vod_files.fault`), and a file imported with `replaces` takes the title over once it is ready |
| Metrics | `iptv_vod_import_jobs{stage}`, `iptv_vod_ffmpeg_running{class}`, `iptv_vod_cache_bytes{tier}`, `iptv_vod_cache_hits_total`, `iptv_vod_cache_misses_total`, `iptv_vod_unavailable_total` |

```json
"vod": {"node": true, "library": "/srv/vod/library", "state_dir": "/var/lib/iptvos/vod",
        "ffmpeg": {"ffmpeg": "/usr/bin/ffmpeg", "ffprobe": "/usr/bin/ffprobe"},
        "derivatives": {"hls": true, "trickplay": true, "poster": true, "subtitles": true},
        "watch_folders": [{"path": "/srv/vod/in/movies", "kind": "movie"}, {"path": "/srv/vod/in/series", "kind": "series"}],
        "watch_roots": ["/srv/media"],
        "cache": {"hot": {"dir": "/srv/ssd/vod-cache", "max_mb": 400000}, "cold": {"dir": "/srv/hdd/vod-cache", "max_mb": 4000000}}}
```

Tested: the decision table (remux vs encode, the resolution never reduced without a profile), the FFmpeg runner
(group stop with the grace, limits on Linux), the slots (variants first, their cap), the pipeline with fakes (resume
after a restart at the stage it was in, dedupe on a quick-hash candidate decided by the full hash, two equal files at
once, a duplicate of a failed job), the Watch Folder, Range/206/ETag/If-Range/416, the cache (pull-through, LRU over two
tiers, pins, restart), failover and 503, "preparing", placement, and in the agent: VOD tokens, sessions, counting,
revoke of a running download, a second LB pulling over the LBs' mutual TLS, the alarm in the report. With FFmpeg
(tests skip without it; CI installs it): files made with `testsrc2` are probed, remuxed and encoded, get HLS VOD,
trickplay, poster and WebVTT subtitles, an HEVC file gets an H.264 variant, and a Watch Folder file is imported and
served by a standalone agent. Main's side is in "Phase 3: the panel as Main" (VOD, #34). Not built or not verified: real players and old MAG boxes, real disks (SSD/HDD across file systems), the cache's LRU order across a
restart.

### Titles of playlists (protocol 26, `internal/engine/vodremote`, `agent/vodremote.go`, `streamlink/vodremote.go`)

A movie or an episode imported from a playlist has an address, not a file. It plays from the stream servers chosen for
it (`vod_files.server_ids`):

- Main redirects the viewer to `/vod/remote/<num>.<ext>` on one of them with a VOD token, picked by the distribution
  among the servers that take viewers. No server chosen, `0`, or none that can take a viewer now: Main passes the title
  on itself (`/vodrelay/`). Both use the same code, so a title plays the same way from either.
- The server asks Main for the source once per session (`POST /lb/v1/vod-source`). Main answers only for a session or a
  token of that server and that title. The answer has the address, the provider's user agent, referer, headers and
  proxy. It is kept in memory, never logged, and never reaches the viewer. When the source refuses (401, 403, 404, 410)
  the server asks Main once more, as a new import may have changed the address.
- Range requests pass through. A source that breaks off is asked for the rest (at most four tries in a row without a
  byte); the rest must be of the same size and ETag, else the answer ends. HLS titles have every address in their
  playlists replaced by a sealed link that is good for that title only.
- Refused: addresses in private networks (unless `ALLOW_PRIVATE_SOURCES`), redirects with a login, and answers that are
  pages or JSON.
- The line's limit counts the sessions of all servers and the titles Main passes on from other addresses. A title of
  a provider with an enforced limit takes a slot of its account pool while it is read (`streamlink/pooltitles.go`):
  the slot comes with the answer to `vod-source` (holder `vod/<provider>/<session>`), is in the server's report, and goes
  back 10 seconds after the last request. When the provider is full, up to three requests of a viewer for one title share
  a connection. No free connection: 503, as for a channel.
- A viewer (a line at an address) who goes to the next title, or between titles and channels, stays one connection: when
  the line has no connection left, a session of the address that nobody reads any more ends, the one started last first
  (`makeRoom`). The servers report which sessions are idle (a file's after 3 s without a request, an HLS session after
  30 s, as its player pauses between two segments; of a server before protocol 26 only the newest session of a title
  counts as read); the play address waits up to 9 s for that report while it can still help, four requests of an address
  at once. On a line with a single connection the session before ends
  at once.
- Changing channels never waits for a report (`streamlink/zap.go`). On a line with one connection the next channel ends
  the last one at once, over MPEG-TS and HLS, and a channel that was only asked for so far (its token is taken back, a
  session of it ends with the next report). A channel that was ended four times within a minute waits as a title does:
  two players behind one address that open their channels again by themselves would end each other for ever; the one that
  came last stays. On a line with more connections, any device at the address may be the one that went on: the new
  channel plays beside the others, up to two sessions over the limit until 40 s after the last change, until the reports show what was left (the
  report's `quiet_ms`, protocol 27, is the time since a live HLS player's last request: after 20 s it was left). When nobody left a channel the newest of the address ends then, and it gets no such place for 2 minutes. A
  server before protocol 26 does not say what was left: there the limit holds as it is.
- When the provider has no connection left for the next channel (`untilProvider`), Main ends the viewer's last channel
  and asks its server to stop it, or another channel that nobody watches (`yield`, a channel control of protocol 27: the
  server stops the channel only when nobody watches, records or relays it), instead of refusing until its idle time of
  60 s is over. The play address waits until the slot is back.
- When the server's Max viewers is reached with the channel the viewer had before, the play address waits for the next
  report (`untilPlace`, about 6 s at most). A HEAD request ends nothing. The sessions of one title from one address count as one connection of the line, up
  to three that are read at once. When a line is over its limit all the same, the title an address started last stays and
  the ones before go (`reconcile`).
- A slot nobody reads is reported as idle (never an HLS title's): Main gives it to the viewer's next title, and the server
  asks Main before it uses the slot again. A slot Main lost sight of (the server
  was away) counts again when its session is known (`adoptTitle`). A title keeps its account, and the sealed links of an
  HLS title carry no login: they are opened with the account the title has now.
- A source that sends nothing for 30 s is asked for the rest; one with another ETag by then ends the answer.

A session of a file that had no request for a minute (the film is paused) is no connection of the line any more, but the
server takes it up again for 4 hours (`access.ParkFor`) when the player goes on; Main then counts the line again.

A provider's proxy (`Source.Proxy`) is used for channels too: HTTP(S) sources are read through it, natively and by
FFmpeg. RTSP, RTMP, SRT and UDP sources are not.

### Films at about watching speed (protocol 28, `internal/engine/pace`, `agent/vodpace.go`, `streamlink/vodpace.go`)

A player that reads as fast as it can gets a whole film in minutes: that fills a server's network line and makes a
library easy to copy. With the setting `engine_vod_pace` (**Settings › Streaming**, 0 or 3–10, off on every panel until
the operator turns it on) a film goes out at that multiple of its own bitrate after a fast start. Main sends the multiple
and the lines that are never paced (restream lines) in the `policy` message (`Message.VODPace`), a file's length in
`VODFile.DurationMS` and a playlist title's in `VODSource.DurationMS`; an agent that does not know the fields sends as
before. The panel paces the titles it passes on itself (`/vodrelay/`) with the same package and setting.

**The rule above all others: a viewer never notices; in doubt a title is not paced.**

- **Only a bitrate known for certain** (`pace.Title.Rate`): the file's size by a length measured on the file itself,
  and between 1 and 150 Mbit/s. That is a file of the library, which its home node measured. A playlist's title has a
  length Main was told by a provider or by metadata, which can be far from the file's, and a film sent by half its
  bitrate stalls: Main sends a length for it only when it has the file's own header analysis
  (`store.PlayFile.MeasuredMS`), which nothing writes today, so playlist titles are not paced. Also not paced: the
  variant for older players (another file than the one measured), the HLS pieces of a file that needs such a variant,
  the pieces of a provider's HLS title.
- **One budget per viewer and title** (`pace.Set`, keyed by line, title and address, an IPv6 address by its /64, as
  Main counts a viewer): a token bucket that holds 180 s of film (at least 32 MiB) and fills at the film's bitrate
  times the multiple. Every connection and Range request of the player draws on it, and so does a title asked for again
  on a new session. Two sessions on one budget (two viewers behind one address on the same film) fill it twice as fast.
  A budget that is full again and that nobody reads on is dropped; a new one is the same.
- **Skips:** every request's first bytes go out at once, and a new request on a budget below 6 s of film (at least
  2 MiB) is topped up to that, sixty times in a row and once a second after. A skip is as fast as without a pace
  (`TestVODPaceSkips`); a file asked for in pieces comes six times its bitrate faster at most.
- **Short answers** (up to 1 MiB: an index at the end of a file) are never held back, but draw on the budget and may
  overdraw it by two seconds of its rate only. Playlists, subtitles, posters and trickplay pictures are not paced at all.
- **Never paced:** a staff preview (line 0), a line Main names free, `/vod-origin/` (another server fills its cache or
  copies a file), uploads to a home node, an agent without Main.
- **The setting reaches answers on their way:** the multiple is asked with every write, and a waiting answer looks
  again within a second. Bytes drawn for a write that failed, or that was given up, go back to the budget.
- **Cost:** the answer's writes ask the budget; while it has bytes that is a mutex and a clock reading per write. An
  answer that is over its rate sleeps on a timer until a quarter second of its rate has come together, so a paced
  viewer wakes four times a second, not once per packet. Nothing runs for viewers that read more slowly than their
  rate. Files were not sent with `sendfile` before either: the answer goes through the write-timeout writer that
  counts the session's bytes, and viewers on TLS cannot use it.
- A wait ends with the request, so a kick, a revoke and the write timeout of a viewer that takes nothing work as
  before. `pace/player_test.go` plays films with loud stretches, at double speed and for two viewers against the budget
  at every multiple the setting offers: no player may stall. `agent/vodpace_measure_test.go`
  (`IPTV_VODPACE_MEASURE=1`) prints throughput, CPU time and start and skip times on the machine it runs on.

`ReportSession.Size` (protocol 28) is the size of a playlist's title as its source said it, `ReportSession.Parts` the
64 equal parts of a title's file that went out to the session (`uplink.FileParts`; none for HLS). With `Bytes`, Main
sees how much of a title a line fetched and that a part read twice is one part: the restream check lists a line that
copies the library, as a hint (`panel/internal/restream/fetch.go`).

### Automatic downloads (removed, K-262)

The automatic downloads of #109, #113 and #122 (indexers, a download client on a stream server, `download_folders`,
the `download_call` message and `POST /lb/v1/download-reply`, `Report.DownloadClient`) were removed with Usenet
(K-262, 20 December 2026). The protocol numbers 13 and 15 stay as they are; a newer side ignores the old fields.
Files reach a library only through the import (Watch Folders, a URL, an upload).

## UDP, FFmpeg sources and 24/7 channels (`internal/engine/source/udp.go`, `internal/engine/ffsrc`, #81)

Which part reads a source is decided by its URL (`source.ViaFFmpeg`, `worker.Uses`):

| Source | Read by |
|---|---|
| `http://…` MPEG-TS or HLS (`.m3u8`), `udp://…`, `rtp://…` | the agent itself |
| `https://…` MPEG-TS or HLS (`.m3u8`), `rtsp://`, `rtsps://` | a worker process (phase 2a) |
| `rtmp://`, `rtmps://`, `srt://host:port`, `http(s)://…` ending in `.mp4`, `.m4v`, `.mov` or `.flv`, `playout:` | FFmpeg (`ffsrc`) |

The panel's source editor and importers use the same rule (`source.Spec.Validate` through `store.SourceURLError`),
so they take exactly what the engine reads and say why they refuse the rest. HLS sources: next section.

**UDP** (`udp.go`): MPEG-TS in UDP datagrams, multicast or unicast, plain or in RTP (payload type 33: the RTP
header is removed). `rtp://` is the same reader; the panel sends it to the servers as `udp://`, which older agents read
too. `udp://239.1.1.1:5000` joins the group on the system's interface, `udp://@239.1.1.1:5000?iface=eth1`
on eth1 ('@' is optional); `udp://:5000` or `udp://0.0.0.0:5000` listens on every local address, `udp://10.0.0.5:5000`
on that one. The host must be an IP address. Options: `iface` or `localaddr` (the interface by its address, FFmpeg's
name), both for a multicast group only; FFmpeg's socket options that imported playlists carry (`pkt_size`,
`fifo_size`, `overrun_nonfatal`, `buffer_size`, `timeout`, `reuse`, `reuse_socket`, `ttl`) are accepted and ignored;
anything else is a configuration error. A multicast socket is bound to the group's address, not to 0.0.0.0 (on
Linux a socket on the any address gets every group joined on its port, and headends put many groups on one port;
`IP_MULTICAST_ALL` is off as well), so channels on several groups of one port each get only their own. Packets are aligned and checked as on HTTP and handed over in batches of up to 64 (at least every 20 ms);
no packet for the stall time is a stall; a socket that cannot be opened (port in use, no such interface) is
transient. The receive buffer asks for 4 MB (the kernel may give less: `net.core.rmem_max`).

**FFmpeg as a process** (2.0 plan §2): FFmpeg is called as an external program (never linked) and only remuxes
(`-c copy`) into MPEG-TS on a pipe; the agent's normal path takes it from there (normalizer, buffer, breaker, backup
sources). Each FFmpeg runs in its own process group with an address-space limit (`RLIMIT_AS`, Linux, default
2048 MB, `ffmpeg.rlimit_as_mb`) and is stopped with SIGTERM to the group, SIGKILL 3 s later. Each has a pid file in
the runtime directory (`ffmpeg.runtime_dir`, default `/run/iptvos/ffmpeg`) with the agent's pid and the command line;
at start (`CollectFFmpeg`) the agent stops the FFmpeg processes whose agent is gone and whose command line is still
the recorded one (a reused pid is left alone; an old agent during a handover stops its own). `iptv_agent_ffmpeg_processes`
in `/metrics` counts the running ones. The agent refuses to start when a config-file channel needs FFmpeg and it is
missing (`ffmpeg.ffmpeg`, default from `PATH`; `ffmpeg.ffprobe` for playout files).

**Pull** (RTMP, RTMPS, SRT, MP4/MOV/FLV over HTTP(S)): only the protocols of the scheme are allowed
(`-protocol_whitelist`), a network timeout of 10 s (`-rw_timeout`), every video and audio stream copied (the
normalizer picks what it passes). HTTP(S) sends the source's User-Agent, cookie and headers; the other schemes ignore
them, SRT takes its options in the URL (`?streamid=…&latency=…&passphrase=…`). The URL (with an RTMP stream key or
an SRT passphrase) and the HTTP headers are on FFmpeg's command line, which other local users can read in
`/proc/<pid>/cmdline` (the servers run nothing else); the pid file is 0600. FFmpeg's error message is reported with
every URL in it cut to scheme and host. Files over HTTP(S) come out of FFmpeg
faster than real time, so they are paced by their PCR (up to 1 s ahead); live inputs are not paced. Kinds as for the
native readers: HTTP 404/410 dead; another status, a refused connection, a crash (a signal: "ffmpeg crashed:
segmentation fault") or an ended input transient (the same source once more, then the next, breaker after the
streak); no output for the stall time a stall (before the first output FFmpeg has its timeout plus 5 s to connect
and probe). Not done: `rtmpt`. A stream that is sent to the agent is an own encoder (below).

**Playout lists** (24/7 channels, 2.0 plan §13): a source `{"url": "playout:", "playout": {"epoch": …, "files":
[…]}}`, at most 5,000 files, each a file id of this server's VOD library (`"vod"`, its `vod.mp4`) or a path under
`ffmpeg.playout_root` (`"path"`: relative, no `..`, and after resolving symlinks still under the root; without a root
every path is refused), with its length in the schedule (`duration_ms`, else probed). The files play in order and
loop for ever. With an epoch a start begins where the loop is since the epoch (input seek to the keyframe before the
position; under 2 s from a file's start it starts at the start), so an on-demand channel matches its guide; without
one it starts at the first file.

- **The end of a file is not a failure** and the loop is seamless: the next file's FFmpeg starts when the previous
  one's output is read, while the output still runs up to 1 s ahead (the pacer keeps real time across the joint:
  the next file's first PCR is due 40 ms after the last one). The source hands an empty batch to the channel before
  the next file's first packets; the channel joins it like a new session (`norm.NewSession`): one constant offset per
  file, so PTS, DTS and PCR never step back and continuity counters and PAT/PMT stay the channel's own; the video
  timeline steps by up to about 0.16 s at a joint (the next file starts 40 ms after the last timestamp of either
  stream, and the audio of a file runs a little past its last picture). Audio is written one frame per PES (`-pes_payload_size 0`), so the joint also lands after the last audio frame
  of the previous file (with several frames per PES the next file's audio overlapped the previous one's end).
- **Copy only, nothing encoded live:** every file must have the video codec and the first audio codec of the list's
  first readable file; another file is skipped with the reason ("codecs mpeg4/aac, the list's first file has
  h264/aac: not played (conform it at import)"). The VOD import's default profile keeps H.264 and HEVC and AAC, MP3,
  AC-3 and E-AC-3 as they are, so a list that mixes them plays only the files like its first one; the others need
  an import profile that encodes them (conform happens at import, never live). A file that cannot be found, read or played (an FFmpeg
  error or crash, nothing for the stall time) is skipped and logged; only a whole round of files without data ends
  the session. With an epoch the list keeps to its schedule: the files after a broken one fill its time (the last of them
  cut with `-t` at the end of it), the broken one is not tried again in that time, and then the file whose turn it is
  plays, joined like any other; a rest of up to a quarter of a file, at most 30 s, is not filled, the next file starts
  early. The session is dead when every file was refused (not found, other codecs), else transient. Then the channel's rules
  apply (backup sources, breaker).
- A restart (idle stop and a new viewer, an agent restart) starts again at the schedule's position.

**From the panel** (`panel/internal/streamlink/sources.go`, uplink protocol 8): a 24/7 channel (`streams.source_url`
`playout:<slug>`, `panel/internal/playout`) goes to the servers as a playout list of its programmes in the editor's
order, each with the newest ready file of its movie or episode in the 2.0 VOD library (`engine_vod_files`), the
loop's epoch and the files' durations; programmes without such a file (not imported into the 2.0 library) are left out, a channel without any is not sent. An agent of protocol 7 or older gets every
channel without its udp, rtmp(s), srt, HTTP file and playout sources (a channel left with none is not sent to it).
The channel's seed goes to the server most of its files are on (their home), unless the operator chose a source
server; a channel whose sources are all new ones (a playout list, udp, rtmp(s), srt, HTTP files) is planned only on
servers of protocol 8, so an older agent is never its seed or a parent. Not done: a file of another server than the
seed is skipped there; the guide is still computed from the library files' durations
(`playout.Schedule`), so a 2.0 list whose files are shorter or longer drifts from it until the next start; the
editor's "transcode" mode and audio language are not used (copy only, the first audio track).

**Mixed lists** (protocol 28, `panel/internal/store/playoutmix.go`, `internal/engine/vod/prepared`): a list joins
its files by copying them into one MPEG-TS, each file with one constant timestamp offset. At a joint the picture
size, the frame rate, the bit rate, the H.264/HEVC profile and level and the audio sample rate and channel count may
change (parameter sets and ADTS headers are in the stream); the video codec, the audio codec and the number of audio
tracks may not (the PMT stays). A channel with a format (`playout_channels.format`, e.g. `h264/aac`) therefore plays a
title with other codecs as a **prepared copy**: `vod_copies` names every copy a server should keep (the whole list;
what is not on it is deleted), the server makes them one at a time in the slot class `prepare` (below every other
conversion) as `<library>/<id>/playout.<key>.mp4`, and reports queued, building with percent, ready with length and
size, no room or failed in `vod.copies`. The copies take at most a fifth of the disk (`place.CopiesShare`), in the order
of the list, which is the order the titles play in; one that is on the list no more is kept for a day and goes first when
the room is needed. A copy whose length differs from its source by more than 2 s and 2 % is a failed one. Video is copied or encoded to H.264 (size and frame rate untouched, a key frame every
2 s), audio copied or encoded to AAC, AC-3 or E-AC-3; no audio filter runs. HDR becomes
BT.709 (zscale, tonemap), an interlaced picture is deinterlaced (bwdif). `PlayoutFile.copy` plays a copy,
`PlayoutFile.audio` names the audio tracks of the file that play (the channel's language, and the second one; a
title without the second carries its first twice). Both go only to agents of protocol 28; an older agent gets the titles that have the format as they
are and the others are left out. A channel without a format is sent exactly the list it was sent before. What
plays is one line (`store.PlayoutLine`), from which the servers' lists and the guide are made: when the list changes, the
title on air becomes the line's lead (`Playout.lead`), to its end or to a fixed time, and the list begins after it
(`epoch`, with fixed times `from`); `store.AnchorPlayout` notes it with the settings in force. A changed format or
language takes effect once as many titles can play so as play now, or no copy is left to make; another source server
takes over by the same rule. An agent of protocol 28 takes a changed list of the same channel (`Playout.key`) at the next
joint instead of restarting. The lists are kept (`Engine.playoutLists`) until `store.PlayoutRevision` changes.
A shuffled channel is sent several rounds of its list in orders that follow from its seed; sets (a Watch Folder, a
series, a category) are rows of the list the panel refreshes once a minute. Verified in CI's image with FFmpeg 7.1
(`TestPlayoutMixedFiftyJoints`): four files that differ in size, frame rate, sample rate and channels, one of them a
prepared copy, through 58 joints: no decode error, video DTS and audio PTS always forward and no step over 0.25 s,
sound minus picture at each file's start within 0.1 s and the same from round to round within 5 ms. Not measured:
players other than FFmpeg's decoder.

**Verified** (`go test ./internal/engine/ffsrc/ ./internal/engine/source/`, Linux with FFmpeg 7.1 in Docker and on
CI): UDP unicast plain and in RTP from a Go sender, multicast on Linux; RTMP from an FFmpeg RTMP listener; SRT from
an FFmpeg SRT listener; an MP4 over HTTP paced to real time and a missing one dead; a loop of three 2 s files
(H.264 with B-frames, AAC) through the channel for two rounds: 0 decode errors (`ffmpeg -v error … -f null -`),
video DTS never back and no step over 0.2 s, real time; a file with another codec refused with its reason; a crashing
FFmpeg goes to the backup source; SIGTERM to the group and SIGKILL after the grace time (a child FFmpeg and one
ignoring SIGTERM both end); orphans of a gone agent collected, a running agent's left alone; `RLIMIT_AS` set. The
evidence scenario `playout` (`SCENARIOS=playout scripts/evidence/run.sh`, run folder `2026-12-13-playout-loop` in
the internal test archive) records MPEG-TS and HLS of a loop of three 7 s 720p files for 45 s with FFmpeg clients:
0 decode errors, no DTS step back, the largest video DTS step 0.157 s, 6 joints, no failure, one FFmpeg when
sampled at the end and no pid file left after the agent stopped. The agent's `Close` waits for its FFmpeg processes
and starts no new one. Not measured: whether wall time and media time drift apart over many joints of a long loop
(the pacer steps 40 ms past the last PCR, the normalizer 40 ms past the last timestamp of either stream). Not verified: real multicast networks and interfaces, real RTMP/SRT providers, long runs.

## Live channels (protocol 28, `agent/keep.go`, `panel/internal/streamlink/keeprun.go`, `runstate.go`)

A channel is **on demand** (it starts with its first viewer and stops when idle), **Live** (`keep_running`: it runs
without viewers, all day or between two times of the panel's clock; outside them it is on demand) or **stopped** (it is
in no server's list, so nothing starts it, also after a restart of the panel or a server). On every tick Main orders the
channel's source server to keep its Live channels running (`Channel.KeepRunning`), as it does with recorded channels.

| Part | Rule |
|---|---|
| On the server | The channel is started and held like a recorded one: no idle stop, and no yield takes its provider connection. It is started again 5 s after any end: its sources, a stop or restart of Main's, a changed setting or source, its restart time. While Main has been away for longer than the bridge nothing runs; it goes on 5 s after the link is back (a new try at least every 15 s) |
| A source that refuses | While nobody watches, the pauses between two rounds of its sources grow to half a minute within the first two minutes (1, 2, 5, 10, 20, 30 s). After that every source rests, and each gets one try per round: a round every 30 to 36 s, and every 48 to 60 s when nothing has played for 10 minutes. The pauses are random within these limits, so that many channels one provider refuses do not come back at the same moment. A session that ends before it has played for 30 s counts as a refusal (a provider that ends the older of two connections), so two channels do not take one connection from each other every few seconds. A round goes on to its last source even when it takes longer than the rest. The first viewer ends a pause, and with viewers the pace is that of a channel on demand |
| Room on the server | The buffers' budget (`buffer_budget_mb`) is half of the machine's memory when it is not set, at least 1 GB; what viewers that fall behind may hold stays a quarter of 1 GB then. A channel counts with its buffer, a quarter more and 1 MB, one without data with 0.5 MB, and for its first 30 s with at least 6 MB, so that many new ones at once are held back. 20 % of the budget and of the machine's memory stay free; Live channels fill at most 85 % of the rest (and of `max_channels`), so a viewer's channel still starts. One that ran before is started again without that limit, and one taken over in an update without any. A server without room asks itself again after 5, 10, 20 and then every 30 s and reports the channel as `down` with `server_full` |
| A full server | The agent reports `full` (no room for a viewer's channel) and `kept_full` (none for a Live one). Main passes a full server over for a viewer whose channel does not run there, and plans the channels that do not run there on the other servers of their lists while one has room, until 10 minutes after the last such report (`room.go`). Channels from an encoder, custom channels and recorded ones stay where they belong |
| Turns | Kept channels start one after the other, five a second, so 1,000 of them need 200 s after a restart of their server. A channel that runs takes no turn, nor does one the server has no room for; one let go while it waits leaves no gap. Viewers do not go through the turns: a viewer starts a Live channel whose turn is far away at once |
| Provider connections | The provider's limit does not hold a Live channel up: with every account full, and before Main knows what the servers hold, Main grants it a connection all the same, of the account that is the least over its limit, and a server cut off from its parent reads the provider whatever `max_connections` says. What the provider does then is its matter: a refusal is an ordinary source failure (`down` with its reason, tried again as above). The connection counts: a channel on demand may be refused (`error.provider_connections_full`) and never ends a Live one. Only the return to the main source beside a playing backup of the same provider still needs a free connection: it would be the channel's second one, and the backup plays meanwhile |
| Its server is away | The next server of its list reads the source and keeps it running (at once when the control stream ends, else after 15 s without a report); it goes back when that server is back |
| States (`Engine.RunStates`) | `running`, `starting` (also: it waits for its turn), `down` with the dashboard's reasons (`server_full`: no room, above; `update_agent`: the source server's agent is older than protocol 28 and cannot keep a channel running; a viewer who starts it there makes it `running`), `idle`, `stopped`. A source that plays on any server wins, then the source server's word, then the relays'. 50,000 channels take about 18 ms, without the engine's lock. A disabled channel, and one no server has told of just after the panel's start, has none |

## Transcoding (`internal/engine/ffsrc/transcode.go`, `profile.go`, `hardware.go`, `agent/sources.go`)

A channel with a transcoding profile (`Channel.Transcode`) is read as always; what the source sends goes through one
FFmpeg process (MPEG-TS in on stdin, MPEG-TS out on stdout) and its output goes into the channel like a source's
bytes. Only the server that reads the source converts (never a relay), so recording, catch-up, HLS and every server
below get the converted channel.

**Profiles** (`ffsrc.Profile`). Three are built in (`1080p`, `720p`, `480p`: H.264, AAC stereo, deinterlaced,
encoder automatic). The operator's own (panel table `transcode_profiles`, migration 0320, key `p<id>`) are typed
values only: codec `h264`/`hevc`, height 144–2160 or the source's, frame rate 10–60 or the source's, quality 16–35,
highest bit rate 200–50000 kbit/s, keyframe distance 1–10 s, deinterlace, sound `aac`/`mp2`/`ac3` with 1, 2 or 6
channels and 32–640 kbit/s (AC-3 5.1 from 192: its encoder refuses less; `TestAudioPairs` runs every pair), loudness
evened out (`dynaudnorm` over half a second: what it holds the sound back is less than the muxer's
`max_interleave_delta`, so the first picture is not late, `TestLoudnessStart`), encoder `auto`/`card`/`cpu`, and a logo (PNG, corner,
size, margin, opacity). There is no field that carries text to FFmpeg: every argument is built in Go from these
values (`Profile.transcodeArgs`), and both sides check the ranges (`store.TranscodeSpec.Clean` in the panel,
`Profile.Check` in the agent; `TestOwnProfilesToServers` holds them together). An operator who could type FFmpeg
arguments could read files of the stream server with them (`-i /etc/…`, `movie=` in a filter, `-f tee`), and the
panel's account would reach every server's disk.

**To the servers** (protocol 28, additive). The `channels` message carries `transcoding`: the own profiles the
server's channels name (with the logo's bytes) and the server's limits (`max_channels`, `max_cpu`); both are part of
the list's hash, so a changed profile is sent again. The agent (`ApplyTranscoding`) checks each profile, keeps them
by key and restarts the running channels whose profile changed or is new to this agent (they ran passed on), one
after another with 2 s between (`Channel.Restart`: the source is read again, the viewers stay). What Main sent last
goes to the process that takes over in an upgrade with the channel list (`handoverState.Transcoding`); an older
process hands none over, and Main's next list converts the channels that run. An agent that does not know a channel's profile
(an older one, or a profile that failed its check) passes the channel on as it is and logs it.

**Graphics cards** (`hardware.go`). FFmpeg is the distribution's package (Ubuntu's `ffmpeg`, installed by both
installers), not a build of ours; which encoders it has is read from `ffmpeg -encoders`, and that alone says
nothing about the server. So the agent finds out by doing it, once in the background with its first report to
Main (`Runner.Detect`; a conversion that starts before it is done waits for it, 8 s at most and only where a card's device
file is, `awaitCards`; its source is opened after that, so it is not taken for one that stalls; the cards that can
be used are kept in the runtime directory, `cards.json`, under a key of FFmpeg's file, the kernel, the device files
and the drivers, so an agent that starts again knows them at once; what could not be used is looked at again beside
that, and a card that rested too; on a server without a device file the look starts when one appears): where a device is there at all (`/dev/nvidia[0-9]*` for NVENC,
`/dev/dri/renderD*` for Quick Sync and VA-API) it encodes a second of a test picture per card kind and codec with
the arguments a channel gets (`Profile.testArgs`, 15 s timeout). What encoded is what the card can do (`Card.Codecs`);
what failed is kept with its reason (`Card.Why`: the build has no such encoder, or FFmpeg's last line, for example a
driver library that is missing). For NVENC ten encodes are started at once: the number that run is the driver's
session limit (`Card.Max`; consumer cards allow few). Card name, driver version, all programs' sessions and the
card's load come from `nvidia-smi` (at most every 10 s); for the others the vendor and driver of the render node
from `/sys/class/drm`. NVENC also decodes on the card where it can (`-hwaccel cuda`, FFmpeg decodes itself what the
card does not take); Quick Sync and VA-API decode on the processor: their hardware decoders fail on streams the
software decoder plays, and a decoder that fails is a black channel. Those two also keep to a bit rate (three
quarters of the highest as the target): what "constant quality" means differs from driver to driver.

**The ladder** (`Runner.Transcode`). Each session of the source decides anew: a card that can make the codec and
has a session free (unless the profile says processor); else the processor, if the server's limits leave room;
else the channel is passed on as its source sends it. When the encoder ends by itself (out of memory, the card gone,
an encoder that is missing) the session goes one step down and goes on with the same source connection: a card's
failure to the processor (that channel leaves the card alone for 5 min; the card itself rests for 5 min only when
channels of two different profiles fail on it within 2 min or the test encode that follows a failure fails too: one
profile or source that a card cannot take is not the card), the processor's to passing on (an encode that ran a
minute is started once more first). An encoder that takes packets and sends nothing counts as failed after 10 s at its
start, before the channel gives a source without a picture up (15 s), and after 20 s later. **FFmpeg's failure is never the source's**: `Transcode` returns only what the
source's reader returns, so the channel's breaker and its backups see the source alone
(`TestEncoderFailureIsNotTheSource`). Each step is reported in the channel's state (`ChannelState.Transcode`:
encoder, note `no_card`/`card_full`/`card_failed`/`limit`/`failed`, FFmpeg's last line, processor share), so a
channel is never black or unconverted without a reason the panel shows.

**Load and limits.** FFmpeg runs at nice 5 and with the address-space limit of the other FFmpeg processes (none for
a card's encoder: the driver maps the card's memory). The agent reads each conversion's processor time from
`/proc/<pid>/stat` (Linux) and reports its share of all cores, per channel and in sum, with the cards' sessions
(`Report.Transcode`); the cores are those the process may use (`GOMAXPROCS`, which follows a container's quota).
A channel counts once, whatever sessions it has (the one that ends beside the one that takes its place), for
`max_channels` and for a card's sessions. Until a conversion was measured after its FFmpeg ran 5 s it counts as an estimate
(`Profile.estimate`: height² × frame rate × codec, or what conversions of the same kind were measured to take), so
twenty channels that start together are admitted as if they were already running. A conversion on the processor
starts only while the others' sum plus its own estimate is within the server's limit (`max_cpu`, default 80 %; one
that would be alone always starts) and fewer than `max_channels` run (0: no limit); over it the channel is passed
on (note `limit`). When the measured sum stays over the limit for 30 s, the conversion admitted last (one on the
processor first) is passed on with the same note, one each 30 s, and stays so until its source's next session. The panel stores the limits per server (`engine_servers.transcode_max`, `transcode_cpu`; `PUT
/api/admin/engine/servers/{id}/transcoding`) and shows report and limits on the server's page.

**Logo.** The panel takes a PNG or JPEG by the rules of the channel logos (16–4000 px a side, at most 4 MB),
decodes it and writes it anew as a PNG of at most 512 px; only that reaches a server. The agent writes it into
FFmpeg's runtime directory under a name made of its hash and gives FFmpeg the path as a second input; size and
margin are computed in Go from the source's picture (16:9 when it is not known yet). A radio channel gets none.
FFmpeg is told the file's format (`-f image2 -c:v png`); the files of logos no profile has any more are removed when
Main's profiles arrive (`Runner.KeepLogos`), and a conversion that starts writes its own again.

**Loops.** A source that plays a file in a loop shows in its timestamps, which FFmpeg's output no longer has. The
packets are therefore measured before the conversion (`channel.LoopMeter` on the normalized input), and the
channel's quality report takes the count from there (`TestTranscodeLoop`).

**Start of a viewer.** The converted stream enters the channel's hub like any other, so a viewer who joins a
running channel gets the bytes from the last keyframe at once; the profile's keyframe distance (2 s unless changed)
is what the source's is for a channel passed on. `TestTranscodeJoinTime` measures both against the same source
(median and worst of the joins) and fails when the converted channel is slower by more than 50 ms in the median.
The channel's own start takes longer than a passed-on one's, as before: FFmpeg looks at the input for 0.5 s.

**Verified** on macOS without FFmpeg, with a stand-in `ffmpeg` script (`hardware_test.go`): detection (no card,
NVIDIA, a driver limit of three sessions, a build without the encoder, a missing driver, one codec only, no
FFmpeg), the ladder (card, HEVC on the card, processor as the profile says, no card, a card that cannot make the
codec, a card that goes away, a full card, everything failing, the limit of channels, the processor's share), the
arguments, FFmpeg's failure not ending the source's session, loops, own profiles through the agent
(`TestOwnProfiles`) and from the panel to a server (`TestOwnProfilesToServers`). **Not verified here, they need
FFmpeg**: `TestTranscode*` with real codecs (`TestTranscodeProfileReal`: HEVC, 30 frames, AC-3 5.1 and MP2 with a
logo; `TestTranscodeJoinTime`); they run in the CI image. **Not verified anywhere: a real graphics card.** The
arguments for NVENC, Quick Sync and VA-API, `-hwaccel cuda`, the session probe and the `nvidia-smi` fields are
written from FFmpeg's and the drivers' documentation; only a server with a card shows whether they hold. Until
then the test encode decides: what does not encode there is "not available, because …", and the processor
converts.

## Several qualities of one channel (`internal/engine/ladder`, `hls/follow.go`, `hls/variant.go`, `agent/ladder.go`)

A channel can offer up to three lower qualities beside itself (`channel.Options.Qualities`, protocol 28: profile
keys). A player on a weak line then goes down to a smaller picture by itself. Off unless set; a channel without the
option takes the same path as before and its master playlist is the same byte for byte.

**One source, one sound, the pictures exchanged.** The ladder follows the channel's HLS output
(`hls.Output.Follow`): the packets of every segment as they are written, slate included. The picture alone goes to
one FFmpeg per quality (`-copyts`, `-fps_mode passthrough`, `-force_key_frames source`), and every picture comes back
with its timestamp and every keyframe at its place. Segment *n* of a quality is segment *n* of the channel with the
pictures exchanged (`hls.Remuxer`): the same number, duration, discontinuity and clock, and the sound, subtitles and
everything else are the same packets. Each variant carries its sound: a player that changes hears the identical frames
go on, no second list has to be fetched, and a player that knows no separate sound plays as before. FFmpeg gets
timestamps that begin at 10 s, so it never meets the 33-bit wrap; another one goes on at a discontinuity (what
the old one still held then comes at once), when the codec or the size of the picture changes, and after 20 hours.

**The list is read once, and nobody waits.** hls.js, Safari and ExoPlayer read a live master playlist once: it
cannot grow. It names the channel first (players begin there) and every quality a player can begin with as well as
with the channel (`ladder.State.Listed`); without one it is the list of a channel without the option, byte for byte.
What a quality's list (`<key>.m3u8`) names for a number is its own segment (`<key>-<seq>.ts`) or a **stand-in**: the
same segment of the next lower quality, a higher one or the channel. A segment is left out until 3 s after the
channel's own one, a request is never held. What was named once for a number stays (`hls.Variant`). Which way a list
goes on depends on the channel's codec (`hls.Segment.Picture`), because a quality is always H.264:

- **H.264**: the channel can stand in. So every quality that has room is named at once, before its first segment is
  there, and a list never stops because a conversion does. One that was out before is named again only when it runs.
- **HEVC, MPEG-2**: the channel cannot stand in. A quality is named once its list has three segments of its own up
  to the channel's newest or the one before. The player that started the channel therefore has only the original; it
  gets the qualities when it opens the channel again, and with `QualitiesReady` everybody finds them from a few
  segments after the channel's start on. A quality that ends (limit, failure, too slow, switched off) has its list
  refused (404) as soon as a segment is missing: players then take another one of the list while they still have some
  seconds to play. With three new segments it is back, and its list begins after the hole. Waiting for the first segment instead would delay the channel change of every player that opens
  all qualities first (FFmpeg and what is built on it), and HEVC qualities would cost several times the processor.

FFmpeg's reader, under whatever name (it asks even for a playlist with `Icy-MetaData`), gets the list without
qualities and starts none: it would open each of them before its first picture and then stay with one. The first
FFmpeg of a quality starts a second after it was asked for, so that it does not compete with the first viewer's
picture. After a minute without any running quality the lists are refused for an H.264 channel too, to players known to
go on with another one (browsers, ExoPlayer, Apple's): what they get under a quality's name has the channel's bit rate
by then. Any other player keeps the stand-ins.

**Start and end.** The qualities start with the first master playlist that is asked for and end when no HLS
playlist of the channel was asked for during 20 s (at least two and a half segments). `QualitiesReady` keeps them as
long as the channel runs; it does not start the channel. Each is one conversion for the server's limits
(`ffsrc.Rung`) on every server that has HLS viewers of the channel, relays included: a relay would otherwise have
to carry all of them. They are the first to go: a conversion that a channel needs takes their room, and over the
processor's limit they end before it. The smallest gets room first. What has none, fails, comes more than 6 s late
five times in a row or is not smaller than the channel's picture is left out of new lists and tried again after
two minutes. So is one whose FFmpeg makes no keyframe where the channel's segments begin (a picture that is refreshed
bit by bit, without whole ones): a segment without its keyframe, and the one before it, are dropped, and three in a
row end the quality (`keyframes`). Changed settings and profiles reach a running channel within 2 s
without touching it.

**What a profile gives.** Its height, highest bit rate, quality and graphics card. The codec is always H.264;
the sound, the frame rate, the keyframes and the logo are the channel's. The bit rate is held to three quarters of
what the quality above it takes. For the first one that is the channel's own rate: the highest mean of 12 s in the last
five minutes of the playing source, without the slate. When the limit changes by three tenths or more, another FFmpeg
goes on at the next segment, at most every 30 s.

**Room for the segments.** The files of the qualities are beside the channel's in the work directory (usually
`/dev/shm`), up to three quarters of its size for the first one and less for each further one. A quality starts only
if the directory has room for all its segments beside what the channel may still need and a twentieth of the
directory. When it runs short, every quality ends and its files go at once (`space`); the channel's own segments are
never the ones that find no room because of them.

**The master playlist.** `BANDWIDTH` and `AVERAGE-BANDWIDTH` are measured from the segments; until a quality has
one, they are what its encoder is held to plus the channel's sound. `RESOLUTION`, `FRAME-RATE`, and `CODECS` when the
picture is H.264 or HEVC and the sound AAC or none: with a sound the browser does not know, a list that names it
would lose qualities that played without it.

| With | |
|---|---|
| MPEG-TS viewers | The channel as it comes. No address for one fixed quality: it would need the whole conversion for one viewer who cannot change back, and a channel converted by a profile does the same with everything the channel list offers |
| Relay, upgrade | Each server makes its own from its output. After an upgrade the channel's list goes on as before; a quality's addresses stay and stand-ins fill them until it runs again (of an HEVC channel: players take the original) |
| Minute Delay, catch-up, recording, pushes, 24/7, own encoders | They read the channel, never a quality. A delayed channel's own list has one quality, and nothing is kept ready for it |
| Converted channel | The qualities are made from the converted picture: one more conversion each |
| Fingerprint | The invisible mark goes into every quality's segment as it is served. A line with the visible one gets the one picture it is in: its list has no qualities |
| Radio, Direct Source, Direct Stream | No qualities |
| Connection limit | A session is one viewer, whichever quality he fetches; the report says which one (`ReportSession.Quality`) |

**Open GOPs.** Pictures of an open GOP that are shown before its keyframe belong to the segment of the keyframe in
the channel and to the one before it in a quality. A change from the channel to a quality at such a place leaves
out up to three pictures; between two qualities nothing is missing.

## HLS sources (`internal/engine/source/hls.go`, #89)

An `http(s)://` source whose path ends in `.m3u8` (or one that answers with an `mpegurl` Content-Type) is read as
HLS, natively in Go (no FFmpeg), by the same `source.Reader`: in the agent over HTTP, in a worker over HTTPS. A
playlist over HTTP that leads to HTTPS (a variant, an audio rendition, a key or segment URI, a redirect) moves to a
worker too (#92): the agent's reader stops before the first HTTPS request (`source.ErrNeedsWorker`), the same
session goes on in a worker (after a joint when packets went out already), and the source's later sessions start
there (remembered for an hour). Without workers (`workers.disabled`) the agent reads it itself.

- **Variant:** a master playlist's variant with the highest `BANDWIDTH`; with `hls_max_bandwidth` (bits/s, per
  source) the highest at or below it, the lowest when every one is above. I-frame playlists, video and subtitle
  renditions are not read.
- **Audio renditions (#92):** when the chosen variant names an `AUDIO` group whose rendition has its own URI
  (`EXT-X-MEDIA:TYPE=AUDIO`), the group's `DEFAULT=YES` rendition (else its first) is read as a second track with
  the same rules (start, reloads, stall, keys, joints) and merged with the video (`hls_mux.go`): the packets are
  interleaved by the DTS of their PES and no timestamp is changed (renditions share one timeline, RFC 8216
  4.3.4.2.1), so the sync is the packager's. The video's PAT and PMT go out with the audio's streams added to the
  PMT (an audio PID the video program uses is moved to 0x1F00 and up; the rendition's 3-letter `LANGUAGE` becomes
  an ISO 639 descriptor when the audio has none); nothing of the video goes out before the audio's PMT is known.
  Audio from before the video's first PES is dropped at the start and after a joint (the audio track starts a
  segment early), and audio more than 5 s behind the video too (a rendition on another timeline must not hold the
  picture up). A joint on one track waits for the other's (a restarted packager cuts both): the channel gets one
  joint when both reached theirs, or when the other ran a target duration past the point where the first
  stopped. When the audio playlist ends the video goes on alone. A rendition in the variant's own segments (no
  URI) needs nothing. Video and audio may have different segment formats (below). The audio's own PCR is
  left out. Language choice is not offered: the default rendition plays.
- **Start and reloads:** three segments before the live edge (an ended playlist from its start). The media
  playlist is reloaded after the target duration when it changed; after an unchanged reload, after half
  the target duration with viewers (the channel's stall time below 2 s), after all of it without. Relative URIs
  resolve against the address that answered (after redirects); reloads go to the configured URL again.
- **Segments:** one after another over keep-alive connections (a transport of its own, at most eight idle per host).
  `EXT-X-BYTERANGE` is sent as a Range request. AES-128 (`EXT-X-KEY`, the IV from the tag or the media
  sequence number) is decrypted as the data comes; keys are fetched with the source's headers and kept per URI.
  MPEG-TS goes on as it is; fMP4/CMAF and packed audio are written as MPEG-TS first. The format is told by a
  segment's first bytes, not by its extension or Content-Type. `SAMPLE-AES` and common encryption (DRM) are refused
  as dead, with the reason in the status page's error.
- **fMP4/CMAF** (`hls_remux.go`; the parser is `internal/engine/fmp4`, the muxer the RTSP reader's): H.264
  (`avc1`, `avc3`) and HEVC (`hvc1`, `hev1`), AAC, AC-3, E-AC-3 and MP3, one video and up to eight audio tracks per
  file, no FFmpeg. Every access unit gets a delimiter, a keyframe the parameter sets of the sample entry unless it
  has its own; AAC gets ADTS headers, one frame per PES. Times are `tfdt` (without one, on from the last fragment)
  plus the composition offset and the edit list (the empty edits at its start and the first edit with media), modulo
  2^33 at 90 kHz, so video and audio renditions stay as far apart as the packager put them, also with times since
  1970. With signed composition offsets (`trun` version 1) the DTS of the video go back by the most a picture is
  shown before its decode time; the first segment is read whole to know it. The tracks of a file are interleaved by
  DTS, also over several `moof` of a segment. `EXT-X-MAP` may be a byte range and may change; a joint reads it again.
  With AES-128 it is decrypted only when it is no MP4 as it is (FFmpeg leaves it in the clear). A segment with its
  own `moov` needs no `EXT-X-MAP`. Another codec, or AAC that ADTS cannot express, is dead with the reason, also when
  only the sound is concerned: a channel never goes silent without a word. Subtitle and metadata tracks are left out.
  Damaged or cut segments are asked for once more, as any segment.
- **Packed audio** (RFC 8216 3.4): ADTS AAC, MP3, AC-3 and E-AC-3, as the only track or as an audio rendition. A
  segment's time is its ID3 timestamp (`com.apple.streaming.transportStreamTimestamp`); less than a frame beside the
  end of the last segment it counts as rounded and the audio goes on without a seam. Without a timestamp a segment
  goes on from the last one. The first one of a rendition then starts at the video's first picture, moved by how far
  the two playlists put their first segments apart (from the playlists' starts when both are ended or begin at the
  same media sequence number, else from their live edges): in sync only as far as the playlists are. After a
  discontinuity it starts with the video's first picture after it.
- **Limits of untrusted input:** `moov` 4 MB, `moof` 8 MB, 64 MB from a `moof` to the end of its samples, 20,000
  samples per `moof` that may not share bytes, 32 tracks, 16 kB of parameter sets, ID3 tags 1 MB. Memory is
  allocated as bytes arrive, never by a size a file names.
- **Output pacing:** the packets go out in real time by the PCR (at most 1 s ahead; a PCR jump or a stream that
  fell more than a second behind starts the timing again), so a segment is not one burst (the HLS output would
  otherwise start slate between segments); up to 2 MB are read ahead, which bridges the next segment's request.
  The packet-gap stall rule of TS sources is not used. An fMP4 or packed audio session whose first PCR would lie
  within 10 s before the 33-bit wrap (a timeline that starts at 0) goes out 10 s later as a whole.
- **Joints:** `EXT-X-DISCONTINUITY`, segments that left the playlist before they were read (the reader fell
  behind) and a media sequence that went back (a restarted packager: the playlist starts before the last one's
  start or ends before its end) hand the channel an empty batch, which it joins like a new session (normalizer
  joint). A playlist that went back but whose segments are the ones of the last playlist at the same numbers (same
  URI and duration: an older copy from a cache or a second server) is skipped once; the second such reload in a
  row is a restart too (a packager that names and cuts its segments as before), so a small reset never ends in a
  stall (#92). A worker sends it on its data socket as a null packet with a fixed
  payload (`source.JoinMark`), which the agent turns back into an empty batch.
- **Kinds (plan 21 §3.2, §12):** a stall is two reloads in a row without a new segment, or a segment that cannot be
  downloaded (asked twice; no data for the target duration, at least 2 s, counts as not downloaded). A 404 or 410
  of the playlist or of a key is dead; another failed reload counts as a reload without a new segment (two in a row
  end the session as transient, with the status). A playlist or key request is bounded as a whole (the target
  duration, at least 2 s, plus 5 s), so a body that stops after its headers cannot hold the rule up.
  `EXT-X-ENDLIST` plays to the end, then the session ends as transient. A session of the same media playlist that
  starts within three target durations of the last one (a retry) continues after the last segment that began to
  play, but never further from the live edge than a fresh start (no segment twice; a playlist that stopped
  advancing then stalls again without data), so the channel's usual rule (the same source once more, then the next)
  moves to the backup. A reload whose window lies wholly past what was seen starts before its live edge again.
- **Addresses that run out** (a token in them): where the session would end otherwise (a media playlist
  answered 404 or 410, or 401 or 403 twice in a row; a segment, its key or its `EXT-X-MAP` answered 401, 403, 404
  or 410 twice in a row), the session asks the source's address again (the master
  playlist, through the same redirects) and the track goes on with the addresses it gets for the same media
  sequence numbers: the segments that were queued are read by their new addresses, the one that was refused
  first, so there is no joint and nothing is missing or played twice. When the new playlist no longer has a
  segment, the next one is a joint, as with any segment that left the window. The picture and an audio rendition
  each ask for themselves, when their own address is refused. The variant that plays stays (the one at the same
  place apart from the query, else the one with the same bandwidth), also when the master playlist now has a
  better one. A reload that is refused once goes on by itself as before, without any request more: a provider
  with one connection may take a second request amiss. A track asks at most once in 10 s (or three target
  durations, when that is longer): a refusal sooner after it ends the session as before, so a source that means
  it gets one playlist request more than it used to, and then the channel's usual pauses. The requests are the
  session's own (its client, cookies, proxy and worker rule); no second session and no second provider
  connection is opened.
- **Headers:** the source's User-Agent, cookie and headers go with every playlist, key and segment request;
  cookies the server sets are kept for the session; redirects are followed.
- **From the panel** (uplink protocol 9): `.m3u8` sources and `hls_max_bandwidth` go only to agents of protocol 9; a
  channel whose sources are all HLS is planned only on such servers (`streamlink/sources.go`). `hls_max_bandwidth`
  is set per source in the channel editor (#92): an HLS row (or one with a value) has "Max. HLS bandwidth" in
  kbit/s under its URL, empty for the highest variant; it is stored in bits/s (`streams.source_hls_max_bandwidth`
  for the main source, `stream_sources.hls_max_bandwidth` for a backup), moves with its row and goes out on its
  source in the channels message.

**Verified** (`go test ./internal/engine/source/ ./internal/engine/channel/ ./internal/engine/worker/`, FFmpeg 7.1
in Docker and on CI): playlist parsing (variants, keys with IV, byte ranges, refusals); live window read in real
time from three segments before the edge, with the source's headers, a redirect and a cookie the server set; the
stall rule (with viewers after about 1.5 target durations, without about 2) and the retry without repeated data;
segment 404 a stall after two requests, key 404 dead; a discontinuity and a reader that fell behind each
one joint; an HTTPS HLS source in a worker with its joint carried to the agent. With FFmpeg-made HLS (H.264 with
B-frames, AAC, 1 s segments) through a channel, every viewer output decoded with `ffmpeg -xerror`: AES-128
encrypted by FFmpeg, a discontinuity to another timeline, the variant choice (highest, and `hls_max_bandwidth`), a
playlist that stops advancing (stall, retry, backup) and a 404 (dead, breaker). The evidence scenario `hls-source`
(`SCENARIOS=hls-source scripts/evidence/run.sh`, run folder `2026-12-13-hls-source` in the internal test archive):
two live HLS sources written by FFmpeg (A a master of two variants with AES-128, B one playlist, each restarting
every 20 s, so an `EXT-X-DISCONTINUITY`), MPEG-TS and HLS recorded for 75 s: 0 decode errors, no DTS step back, the
highest variant and the key fetched, two joints and no failure before A was frozen, B playing 6.9 s after the
freeze, the MPEG-TS viewer on one connection. Its first run found audio PES overlapping at a joint (fixed in the
normalizer: after a joint a PES that starts before its PID's last one ended is dropped; the key stream is left out of
that rule, since its keyframe is placed only the 40 ms guard after the last DTS; since #92 the rule ends at a PID's
first PES that goes out after the joint, as the new session's own PES vary in length). Not verified: real
providers' HLS, LL-HLS playlists (read as plain HLS), long runs, key rotation by a real DRM-free provider.

**Verified for #92:** FFmpeg-made HLS with the audio in a separate rendition (`-var_stream_map` with an audio group,
FFmpeg's own master playlist) served live through a channel: 0 decode errors, every white flash of the picture with
its beep within one frame (measured 0 ms), and again with a restart in both renditions (one joint); rendition choice
(DEFAULT, first, in-band, none); a small sequence reset (back onto numbers
seen before, or a few numbers behind the last) joined without a stall, an older playlist copy not joined, a longer
DVR window not taken for a restart; `ErrNeedsWorker` for a variant, a segment and a redirect to HTTPS, and the worker
runner reading a mixed playlist; `hls_max_bandwidth` per source through the store into the channels message
(database test) and in a local panel (saved, read back, moved with its row). The evidence scenario `hls-audio`
(run folder `2026-12-13-hls-audio`): audio rendition read and in sync (62 flashes, 0 ms), 3 restarts three numbers
back each one joint with no stall, the backup's HTTPS segments read by a worker 5.9 s after the freeze, the MPEG-TS
recording clean; the HLS recording had 3 audio decode errors where the HLS output's slate ends (its timeline goes
back behind a discontinuity at the slate's end; not an HLS source problem, not fixed here).

**Verified for fMP4/CMAF and packed audio** (`hls_cmaf_ffmpeg_test.go`, FFmpeg 4.4 natively on macOS): clips with
one white flash and one beep a second, cut from FFmpeg's fragmented MP4 and served live through a channel; every
viewer output decoded with `ffmpeg -xerror` without an error and, unless noted, 0 ms between flash and beep: H.264
with B-frames and AAC in one file; the same with negative composition offsets; AES-128; a discontinuity to another
picture size and initialization section; video and audio as separate fMP4 renditions, also with a restart in both
(one joint; the one beep at the joint 19 ms off) and with decode times since 1970; an fMP4 video with a packed AAC
rendition, with ID3 timestamps and without (21 ms, the encoder's priming frame, which nothing names then); HEVC as
`hvc1` and `hev1`; AC-3, E-AC-3 and MP3; packed AAC alone over a discontinuity. What FFmpeg's own HLS muxer writes
as fMP4 decodes without an error; 4.4 leaves out the audio's edit list, and the 59 ms that puts between picture and
sound are in the file. Two fuzz tests (`FuzzParse` in `fmp4`, `FuzzRemux` in `source`). Not verified: real providers'
CMAF, other packagers, Dolby Vision entries (`dvh1`, refused), long runs.

## DASH sources (`internal/engine/source/dash.go`, `dash_mpd.go`)

An `http(s)://` source whose path ends in `.mpd` (or one that answers with `application/dash+xml`) is read as
MPEG-DASH without encryption (agent protocol 28), written from ISO/IEC 23009-1 and the DASH-IF interoperability
guidelines. The manifest is turned into what the HLS reader works with: per track (the picture, and the sound when
it has segments of its own) a list of numbered segments with an initialization section. Everything behind that is
the HLS reader's own code, not a copy: the queue, the reloads and the stall rule, fMP4 to MPEG-TS (`hls_remux.go`),
the merge of picture and sound by DTS (`hls_mux.go`), pacing, joints, the retry key, cookies, headers, user agent,
proxy and the worker rule (HTTPS in a worker). The panel sends such a source only to agents of protocol 28
(`sourceProtocol`); a channel whose connected server is older says so (`update_agent`).

- **Manifest:** `type="dynamic"` and `static`. Addressing by `SegmentTemplate` with `$Number$` or `$Time$` (also
  `$RepresentationID$`, `$Bandwidth$`, `%0Nd` widths, `$$`), with a `SegmentTimeline` (`r` and `r="-1"`) or a
  `duration`; `SegmentList` (with `mediaRange`); a representation that is one file (`BaseURL`, `SegmentBase`) only
  in a static manifest, read as one segment without its index. `BaseURL` at every level (the first of several),
  attributes inherited from Period to AdaptationSet to Representation, `Location` (the next reload goes there),
  redirects, `minimumUpdatePeriod`, `availabilityStartTime`, `timeShiftBufferDepth`,
  `suggestedPresentationDelay`, `presentationTimeOffset`, several periods. A document type declaration (and with
  it every entity of its own) is refused, nothing outside the document is ever fetched for the parser.
- **Limits**, so that no manifest costs a session or the source check more than some tens of megabytes: 8 MB, 32
  levels, 200 000 elements, 4096 attributes in one element, 1024 periods, 4096 AdaptationSets and as many
  representations, ids of 256 bytes, 2 KB for a `BaseURL`, 8 KB for one segment's address (after its template is
  filled in) and 8 MB for the addresses of one list (`TestDASHMemory` measures them: 55 MB at most). A live list is
  the newest 64 segments, built from the last period back; a static one has at most 50 000 segments over all its
  periods. The manifest's own words in a reason are cut to 80 bytes. A live manifest is read again after its
  `minimumUpdatePeriod`, but not more often than 0.8 segment durations or one second for every 512 KB of its size.
- **Representation:** one per track, chosen at the start and kept for the session: the video with the highest
  `bandwidth`, or with `hls_max_bandwidth` (the source's existing field, bits/s) the highest at or below it, the
  lowest when every one is above; the audio with the highest bandwidth of the first AdaptationSet whose `Role` is
  `main`, else of the first one without a role, else of the first. A later period gives the representation with
  the same `id` and bandwidth, else one with the same bandwidth and language, else the choice is made anew.
  Trick-mode sets, subtitles, thumbnails and further audio are not read.
- **Clock:** a `SegmentTemplate` with a duration only lists nothing, so the segments are the ones whose end has
  passed by the source's clock: `UTCTiming` (`direct`, `http-head`, `http-iso`, `http-xsdate`), else the `Date` of
  the manifest's answer when it is more than 2 s from ours. The time servers are asked once a session: the first
  three entries, all within 3 s, with the user agent and nothing else of the source's; the start waits for them
  only when the list depends on the clock. A manifest without `minimumUpdatePeriod` that is counted by the clock
  is asked again only when a segment it counted is not there (the presentation may have ended) or answers 401 or
  403.
- **Cookie and headers:** the source's cookie, its `Authorization` and the operator's other headers go to the host
  of the channel's address, its subdomains and the hosts a redirect from there leads to. Any other host the
  manifest names (`BaseURL`, `Location`, absolute segment addresses) gets the user agent and the referer only. A
  provider whose segments need the cookie on another host is not read.
- **Connections:** a session of a playlist (HLS and DASH) keeps its connections to itself and closes them when it
  ends, so none stays open at the source after a stop (a provider counts them).
- **Start and delay behind live:** the session starts three segments before the newest one (`hlsLiveSegments`, as
  HLS), or `suggestedPresentationDelay` back when that is more, at most 30 s; a channel with **live edge** set one
  segment back. So the picture is three segment durations behind the source's newest segment (6 s with 2 s
  segments), plus the second of lead the pacer keeps. A stream that has just begun and has fewer segments than
  that is waited for until it has them (at most 12 s), so the session does not run at the edge without a reserve.
- **Times:** each representation's `presentationTimeOffset` and its period's `start` are applied to the times of
  its samples, so picture and sound meet whatever timeline each one counts on. A period with an `id` keeps the
  start it was first seen with (a packager that moves the start of its one period along with the window, while
  its samples' times go on, does not move the times). A new period is a joint, and the program map after it is
  made anew from both tracks, so a period with other codecs never shares a map with the one before; a period with
  other kinds of tracks than the session started with ends the session (the next one reads what is there).
- **End:** a live presentation whose manifest becomes `static` has ended. The session plays what was queued and
  really written and ends with the kind `ended`, which the channel counts as a failure of the source and answers
  with the next source at once. Until the manifest is live again, or nobody asked for 12 hours, further sessions of
  the source end the same way without sending anything (what the manifest names then is a recording). A manifest that
  is `static` from the first session on is played from its beginning to its end, each time; one that names only the
  end of a presentation (its first segment does not start at 0) is played once and then counts as ended.
- **Going on:** a session that takes up a source again continues after the segment that played last for as long as
  sessions keep asking (10 minutes after the last one), so a source that stood still sends nothing twice. A list
  that ends before the last one (an older copy of the manifest, a clock that was put back) never plays anything
  again; only a new `availabilityStartTime` (by 2 s or more) or a timeline more than 64 segments back is a packager
  that began again. What a source's sessions learned (the segment, the end, the clock's distance) is kept by the
  reader, and by the agent between two worker processes (`Msg.Memory`); it is gone when the agent starts anew.
- **Errors:** a live segment is read whole before any of it goes on. No byte for half a segment's duration (1 to 4
  s): the request is replaced, twice at most. 404 or 410 at the live edge: the segment is not written yet and is
  asked again for a segment's duration (at least 2 s); then it is left out (a joint), and the third one in a row
  ends the session as a stall with the status. Where the clock counts the segments the wait becomes the clock's
  distance (at most 30 s; kept for the next sessions of the source for 30 minutes, and it shrinks again by a
  hundredth of a segment with every segment that was there at once). When the first segment of a session is not
  there, or the third one in a row, the segments are looked for: single requests back from the newest one the clock
  counts, every fourth of 64, within 5 s; the newest that is there sets the distance, and the session ends so that
  the next one starts there (a packager that stood still, or one that caught up). 401 or 403 on a segment: the
  manifest is asked again at the channel's own address, once per segment and at most every 10 s, and the segment is
  found again by what names it (period and time or index), as HLS finds its by number. A manifest with a timeline or
  list that names no new segment in two reloads is a stall; a session of any playlist (HLS too) in which nothing was
  asked of the source, came from it or was sent on for 25 s, or twice the stall time, ends as a stall; a list that
  says the source ended always ends the session, whatever it adds; a hole in a timeline is a joint; an older copy of
  the manifest keeps the numbers its segments had.
- **Refused, with the reason in the channel's status and the source check:** any `ContentProtection` (CENC,
  ClearKey, every DRM; no key is ever asked for); WebM and codecs other than H.264, HEVC, AAC, MP3, AC-3, E-AC-3;
  a live stream that names one file per quality (`SegmentBase`); a static presentation of more than 50 000
  segments. Not built: the `sidx` index of a single file (a static one is read from its start as one segment),
  failover to a second `BaseURL`, remote periods (`xlink`), low-latency chunks (`availabilityTimeOffset` is not
  used), switching the representation while playing, a choice of audio language, NTP `UTCTiming`.
- **Source check:** `panel/internal/probe` reads the manifest with the same code (`source.DescribeDASH`), shows
  the codecs, the resolution and the bandwidth the manifest names and asks for one segment.

**Test source:** `tstest.DASH` (`internal/engine/tstest/dash.go`) makes a live stream from the test picture: two
video qualities and two audio sets, each representation with a timeline of its own. `iptv-testsrc` serves it
under `/dash/<mode>/<n>/manifest.mpd`: `number` (counted by the clock), `time` (a timeline), `periods` (a new
period every five segments), `edge` (segments 1.5 s later than the manifest says), `token` (a redirect to
addresses that run out), `drm` (names an encryption) and `static`.

**Verified** (`dash_test.go`, `dash_mpd_test.go`, with a player model that checks every picture's and audio
frame's time against the time the test source wrote into it): the three live modes without a missing or repeated
frame and picture and sound within 50 ms; the choice of representation and `hls_max_bandwidth`; 404 at the edge
waited for without a joint; addresses that run out every 4 s (the manifest asked again, no frame lost); a source
clock an hour off with and without `UTCTiming`; a stuck download replaced; a missing segment left out as one
joint and three as a stall; a manifest that stops; refusals; a static presentation to its end; the first picture
against HLS playlists over the same segments; a DASH source over HTTPS in a worker and behind a channel with a
backup. Ten minutes of each live mode (`IPTVOS_DASH_RUN=10m IPTVOS_DASH_MODE=number|time|periods go test -run
TestDASHLong ./internal/engine/source`): 15 026 to 15 050 pictures and 28 172 to 28 234 audio frames, none missing or
repeated, no stop, picture and sound within 50 ms throughout, 60 joints in the periods mode and none in the others,
the picture 4 to 5 s behind the source's clock at the end (2 s segments). First picture on the same machine, best
of five: 2.0 to 2.4 ms after the session's start for DASH, 2.0 ms for an HLS master playlist with an audio rendition
over the same segments (`TestDASHFirstPicture` fails above 100 ms more). `FuzzMPD` runs the parser, the segment
lists and the numbering, `FuzzMPDSession` the list of a session over all periods. `dash_hard_test.go`: the end of a
live presentation and the sessions after it, a source that stands still, manifests made to cost memory, the time
servers' and another host's headers, segments 9, 13 and 45 s late, the program maps of periods with other codecs, connections left after a stop (HLS and DASH), a
period whose start moves, the reload floor.

**Not tested:**

- manifests of real providers and of packagers other than the test source's;
- HEVC, AC-3 and E-AC-3 in DASH by a test in this repository (the remux code is the HLS reader's, tested there);
- a period with other codecs than the one before with real pictures (the program maps are tested);
- `SegmentList` and single-file presentations beyond unit tests;
- manifests of several megabytes against a real source;
- a presentation that ends and begins again under the same address within 12 hours with a `static` manifest.

## Damaged sources (`internal/engine/ts/align.go`, `source/counters.go`, `channel/input.go`)

What a source gets wrong in its MPEG-TS is found before it is passed on, counted, told to the panel and, when it
does not stop, a reason to leave the source.

**Every packet is checked** (`ts.Aligner`, used by the readers of MPEG-TS over HTTP(S), of UDP, of HLS segments
that are MPEG-TS and of FFmpeg's output):

- A packet without its sync byte between two good ones is left out; the packets after it stay where they are.
- When the grid is lost (a packet that is too short or too long, bytes between two packets), the packet it was
  lost at is left out and the grid is found again at three sync bytes in a row, a packet apart. Three are asked
  for at the start of a stream as well.
- 192-byte packets (four bytes before each) and 204-byte packets (sixteen bytes after each) are reduced to 188.
- Packets may be split over reads in any way. A packet is handed on as soon as it is whole, so nothing is later
  than before; the price is that a packet cut short exactly where a read ends is filled up from the next read
  and passed on before the grid is found again.
- Nothing is allocated per packet. `go test -bench Align ./internal/engine/ts` compares it with a loop
  that looks at the first packet of a read only, per megabyte of input read in 64 KB pieces (the copy into the
  read buffer included), on the development machine (Apple M-series): a stream without a program map 18 µs before
  and 31 µs after; a program whose picture and sound are followed (tables, counters, PES lengths) 20 µs before and
  58 µs after, which is about 6 ns more per packet (a channel of 8 Mbit/s has 5 300 packets a second); 192- and
  204-byte packets about 50 µs. 0 allocations in all of them.

**What is counted per session** (`ts.Faults`, `source.Counters` in the session's context): packets dropped (no
sync byte, or the bytes passed over until the grid was found again), realignments, packets the source itself
marked as broken (`transport_error_indicator`; the normalizer drops them as before), continuity losses and broken
PES packets. A worker process sends its counts on the data socket as a null packet with a fixed start
(`source.InputMark`, like the joint packet), with what was counted since the last one, and only to an agent whose
hello says that it reads them (`Msg.Counts`): an older agent after a rollback would pass them on to viewers. A null
packet of the source that looks like one is emptied in the worker. Sources that are written as MPEG-TS here
(RTSP, HLS segments in other formats, everything FFmpeg reads) have nothing to count.

**Continuity counters are believed only with care** (`ts/continuity.go`). They are wrong in many ways that harm
nobody, and a reader that believed every gap would call a fine picture damaged:

| A source does this | What the reader makes of it |
|---|---|
| Data, teletext, ECM or any PID the program map does not name as picture or sound | Not looked at. Without a program map nothing is |
| A counter that never moves; packets sent twice, three times or more | Repeats: a packet with the counter of the one before is never a gap |
| Packets without payload that count on | The next packet goes on from the counter they carry |
| A discontinuity the source announces | None |
| The stream is put together anew (a remultiplexer, a joint): the tables come first and their own counter jumps | Every stream begins again. On other PIDs a new program map does the same |
| In an HLS source, counters that begin again with every segment | Every segment is followed on its own |
| A gap inside a PES packet whose header says how long it is (sound, mostly) | Weighed against the length: the PES is whole, so the counter was wrong and nothing is counted; bytes are missing, so the gap counts and the PES is a **broken** one, the proof that a counter alone never is. A PES whose start is missing is one too |
| A gap nothing can confirm (a picture's PES has no length; between two PES packets) | Kept back while the PID is new: 8 windows of 64 PES packets, about 20 s of a picture. A PID with gaps in half of them, or with a gap for every eighth packet in one, follows a rule of its own and is not counted in that session; neither is one with four such windows in a row later. The others' gaps count from then on |

What stays undecided is not counted. The price: a source that loses packets of its picture in every few seconds
from its very first moment looks like a counter with a rule of its own, and only its dropped, marked and broken
packets tell of it; and packets that are missing in whole PES packets only cannot be proven.

**The measure is the errored second** (`channel/input.go`): a second in which at least one packet was dropped,
lost or marked, counted over the last 60 seconds of the playing source. A count of packets would not do: one
hiccup in the source's own network loses a packet on each of its streams at once, and a source that is damaged
all the time may lose few each time.

| Errored seconds of the last 60 | What happens |
|---|---|
| 0 | Nothing. A healthy source has none |
| 1 or 2 | Nothing. One hiccup is one errored second, two when it falls on the turn of a second |
| 3 or more | The input counts as damaged: `ChannelState.Input` (protocol 28, additive: the errored seconds and the counts of the last minute) goes with the report, and the panel shows **Damaged input** at the channel with the numbers. An agent that does not count sends none. The agent's own status page and `status.json` (`input`) show the meter from the first errored second |
| 10 or more (one second in six), for 20 s | With `Config.LeavePoor` the source is poor like one with a frozen picture, and the next source is opened beside it with a free provider connection only. But only when 3 of the errored seconds have proof beside a counter (a dropped, marked or broken packet), when the damage still goes on (3 errored seconds in the last 20), and when it is not the server's own loss |

A source is never left for one that is no better, and two sources never take turns: the one beside a damaged
source is read for 20 s, and takes over only when the playing one had at least 3 errored seconds in that time (a
burst that is over is no reason to change) and it had at most half as many itself (and its picture moves and its
sound is there, as always). The source that was left is not looked at again for 10 min. A main source that was
left for its input is read for 20 s when its turn comes and takes over when its input is not poor, or no worse
than that of the source that plays: it needs no perfection to return. Any other judged source (one beside a
frozen picture) is held to the same.

**The server's own loss** (`inputGuard` in `channel/input.go`): packets lost in the server's socket buffers or for
want of processor time look the same on every channel at once, and no other source would be better. While at
least 3 channels and half of those that play have poor input, none of them opens another source for that reason,
and the agent's status page says "on most channels at once: check this server" (`input_server` in `status.json`;
Main is told of damaged input as for any channel). And however many channels have a poor source, only a few read
a second source beside it at the same time (2, and one more for every 25 channels that play): each takes a
provider connection and the server's own capacity.

Tests: `ts/align_test.go` (every case above at several read sizes, random damage, no allocation),
`source/faults_test.go` (the readers against `tstest.Faults`, the routes `cmd/iptv-testsrc` serves),
`ts/continuity_test.go` (every row of the table above for a minute of a program, restarts every ten seconds, real
loss), `channel/input_test.go` (the meter, what makes a source poor, the verdict beside another source, the
server's guard, leaving, staying, coming back), `worker/pool_test.go` and `worker/server_test.go` (the counts and
the empty answer across a worker process; an agent that does not read counts; a source that fakes them).

## Fingerprint (`internal/engine/fpmark`, `agent/fingerprint.go`, `agent/overlay.go`, #108)

Owner decision K-224: two parts. Both need LB mode (a viewer's line comes from its session).

**Invisible mark** (a channel's option, Main's `Channel.Fingerprint`, protocol 11). Every viewer's output of
the channel carries an H.264/H.265 SEI message of type `user_data_unregistered` (payloadType 5; ITU-T H.264
D.1.6, H.265 D.2.6) with our own UUID (`6a9f2cd1-4e83-47b5-9a16-e27c583bf0a4`, no zero byte) and a 37-byte
record: version, server, line, channel, unix seconds and a 96-bit HMAC-SHA256 tag. The picture is not touched
and nothing is transcoded.

- **Where:** in the first packet of a video PES, after its access unit delimiter (before its first NAL unit
  when it has none), at every keyframe and at least every 5 s of PTS. The bytes that no longer fit go into one
  new packet of the same PID right after it (adaptation-field stuffing); the video PID's continuity counters
  move on by one per mark and a set `PES_packet_length` grows. Everything else passes unchanged.
- **Per viewer, not shared:** the channel, its buffer and its HLS segment files are the same for everyone; the
  mark is added by each viewer's writer. Cost (`BenchmarkMarker`, Apple M6): 1.8 ns per packet more than the
  plain copy on a 4 Mbit/s stream, about 13 ns on a low-rate sample where per-frame work weighs most; no
  allocation per packet. A channel without the option costs nothing.
- **HLS:** a segment is marked once, at its start, with the segment file's time, so every request of it
  (Range requests too) gets the same bytes; its counters start at its media sequence number, so they go on
  from segment to segment.
- Marked too: Minute Delay (MPEG-TS) and viewers handed over by an upgrade (their counters start over there).
  Not marked: Direct Stream channels (#102: the source's bytes pass untouched), relays between servers,
  catch-up and the Minute Delay's HLS (archive files).
- **Keys:** Main's mark key is derived from its token key's seed (nothing new stored); each server gets only
  `LBKey(panel key, server)` in the `fingerprint` message over the mutual-TLS link. The record names the
  server, and the detector derives the key the tag must have: a server can sign only in its own name, and
  nobody without a key can make a valid record. A record proves whose stream it is, not who passed it on.
- **What survives:** any copy of the stream (`ffmpeg -c copy` into MPEG-TS, MP4, MKV, FLV, an HLS restream).
  A re-encode drops the SEI, and so does a restreamer who knows to strip SEI units (`-bsf filter_units`):
  then only the visible fingerprint helps. A record is not bound to the picture: it can be copied into another
  stream, so a found mark proves that someone had that line's stream, never that a missing mark means
  innocence. Our SEI goes right after the AUD, before a source's own SEI messages (a strict analyser may want a
  buffering-period message first; players do not mind).
- **Detector:** `fpmark.Scanner` reads MPEG-TS per PID (a mark split across packets is found) and any other
  container as bytes; `fpmark.Fetch` reads a URL (a stream for 20 s, or an HLS playlist's newest segments).
  The panel's **Restream suspects › Find the line** takes a recording (up to 512 MB) or a public address and
  checks every tag with the panel's key; `iptv-fingerprint [-key FILE] <file or URL>` does the same on the
  command line (without `-key` it lists the records unverified).

**Visible fingerprint** (`fingerprint` message's overlays; the admin turns it on for a line on a channel
until a time, at most 10 in force per panel). While that line watches that channel on a server, one FFmpeg
encodes the channel with the text (drawtext, read from a file with expansion off; size, position, opacity, 3–7 s
in every 12 s) and the line's MPEG-TS and HLS viewers get that copy; it stops 15 s after the line's last
viewer. At most `fingerprint.max_overlays` (default 4) run per server; a line beyond it gets the channel
without the text. A failed encode is not started again for a minute. The encodes run under the FFmpeg rules of
§2 (`ffsrc.Runner.StartFilter`). When a line's overlay starts, changes or ends, its sessions on that channel
end, so its players reconnect to the right picture. The servers report what runs, waits at the limit or
failed (`Report.Overlays`); the panel's fingerprint dialog shows it.

## Cards: messages over the picture (`internal/engine/card`, `agent/cards.go`, `hls_cards.go`, `card_clips.go`, `panel/internal/cards`, `streamlink/cards.go`)

A card is a text a viewer sees for 5 to 30 seconds over a live channel: an
announcement, or the reminder that the line ends (Customers & sales › On-screen messages,
everything off). The panel decides who sees which card (`panel/internal/cards`)
and makes a PNG of the text itself; what an operator writes never reaches an
FFmpeg argument, only the number of the file the agent wrote. Nothing in a card
is personal, so one picture serves everybody.

- **Players that draw it themselves** (web player, box portal, apps) ask
  `GET /api/line/cards`; the line is then left alone by the stream servers.
- **All others.** Every five seconds Main looks at who watches what
  (`Report.Sessions`) and sends each server the shows that are due (`cards`:
  picture, channel, lines, position, seconds). The agent runs one FFmpeg per
  show, reading the channel's own buffer, so no connection to the source is
  opened. It encodes the picture with the PNG drawn in, with the channel's
  codec, size and keyframe distance; the sound is not touched. `card.Merger`
  puts these pictures into the channel's packets in place of its own. Only the
  picture waits for FFmpeg: sound, subtitles, teletext, tables and clock pass on
  the moment the channel has them, before, during and after the card. A viewer
  changes from the channel's buffer to that one at a keyframe both have
  (`agent/card_view.go`), and back at the next keyframe after the card's seconds;
  a count of the packets that are not the picture tells which of them he has, so
  each comes once. His own reader keeps its place in the channel, so a viewer
  behind live (the start buffer) sees the whole card and stays as far behind.
  HLS: the segments of a viewer's playlist that lie in the card are served from
  the copy; a file needs the sound beside its pictures, so the merger writes the
  parts of the files from a second reader at the picture's pace.
  A lower quality (`ladder`) has no copy: its viewers are not asked for, and keep it.
- **Never more than the card.** The merger measures how late the copy's pictures
  are, against the channel's own worst delay of the last seconds (`card/pace.go`).
  Viewers are let in only after the copy was less than 0.35 s behind for 0.6 s. If
  it falls 0.45 s behind, makes no picture for 0.32 s while the channel goes on,
  ends, or the channel's source changes (the next pictures may have another codec
  or size), the card is over: everybody reads the channel again. The next
  keyframe can be two seconds away, so a viewer gets the channel from the last one
  on; the pictures he has seen come again, which his decoder needs, with their
  timestamps pressed into the time between two pictures. Nothing is missing, no
  timestamp goes back. A line that carries 1.3
  times the channel's rate needs up to 1.4 s for them (twice: 0.9 s, four times:
  0.5 s; `TestCardViewSlowLine`), and the sound behind them waits with the new
  pictures. That is why a channel with keyframes more than 2.1 s apart gets no
  card (`keys`). A server that was too slow
  (`slow`) is not asked for this channel again for 15 minutes. An agent that is
  replaced (upgrade) takes its viewers back to the channel first.
  Measured with FFmpeg 7.1 (`TestCardFaults`, `TestCardTracks`, `TestCardsAtTheLimit`;
  the source sends every 0.11 s): the picture pauses for 0.23 to 0.31 s where a
  card begins (H.265 with 25 pictures a second 0.38 s), for up to 0.39 s with a fault on a busy computer, and the sound never
  longer than without a card. Most of it is the decoder: with B-frames a
  keyframe comes out when the fourth picture after it begins (`TestVariantDelay`).
- **Who goes first.** A copy is no channel: it needs a free place among
  `max` copies and room in the limits of transcoding (`hardware.admitVariant`),
  and it is the first to stop when the processor has more to do. A show that is
  not possible now is answered `busy` and comes later; one that is not possible
  at all `unfit` with a reason (`radio`, `codec`, `weak`, `size`, `ffmpeg`, `direct`, `keys`),
  and that channel is left alone for 15 minutes.
- **Before the channel.** For `codec` and `weak` Main asks for a clip if the
  operator allows it (`Cards.Clips`): seven seconds of the card on a dark
  picture with silence, in the channel's format, made once with the lowest
  priority while the channel runs. When a line starts that channel again and
  the server has reported the clip, its address gets `card=<picture>`, and the
  agent sends the clip in front of the channel's first keyframe with timestamps
  that lead into it. A name the agent has no clip for, a channel whose format
  has changed, or HLS: the channel starts as always.
- **Counting.** The result of a show names the lines that saw three seconds of it,
  or half (`CardReport.Results`); Main counts them once per show and keeps which line
  saw which card for two days ("once per day"), and sums per day for 90 days. An announcement that is deleted or switched off ends
  where it shows (`Cards.Stop`).

An agent without `Report.Cards` is never sent a show. Measured with FFmpeg's
test picture (720p25, a keyframe every 2 s, the computer busy with other work;
`TestCardOverTheChannel`): a pause without a picture of 0.3 to 0.5 s where the
card begins (0.7 s with HEVC on a very busy computer) and below 0.1 s where it ends,
no gap in the sound beyond the usual distance between its packets but for HEVC
(0.6 to 0.8 s where 0.4 s is usual), 2.5 to 3.5 s (H.264), 6 to 7 s (H.264 1080p)
and 8 to 10 s (HEVC) of processor time for a card of 5 s, and a channel start
during a card as fast as without one. With open GOPs one or two pictures are missing where
the card begins.

## Live pictures (`internal/engine/picture`, `agent/pictures.go`, `panel/internal/streamlink/pictures.go`)

A small still picture of every running live channel for the panel's channel list and editor. It is made from the
channel's own output and is never a reason to start a channel, to keep one running or to open a connection.

| Part | Rule |
|---|---|
| Keyframe | `Channel.Keyframe` copies the newest complete keyframe out of the channel's buffer, in chunks, from the newest start point or, while that one is still coming in, the one before it. Like `Peek` it is no viewer and holds nothing; what the writer drops meanwhile is given up. `picture.Cutter` passes over the frames between the tables and the keyframe (Direct Source) and returns the keyframe's packets behind a PAT and a PMT that name the video alone. Scrambled packets, no video stream and a keyframe over 6 MB are errors |
| Decoding | One FFmpeg (`ffsrc.Runner.Convert`: the FFmpeg, process group, memory limit and cleanup of the other FFmpeg sources) reads that one frame from stdin and writes a JPEG of at most 320×180 in the display shape; one thread, priority 19, no input but the pipe, 5 s, 64 KB |
| Scheduler | One loop per agent, one picture at a time, the channel that waits longest first. After a picture it pauses so that pictures use at most a sixteenth of the cores over time. It makes none while the host's CPU is at 80 % or more, while Main is away or while the agent hands over. A channel that gave none is tried again after 10 s, then twice as long each time up to 15 min; a new run of the channel starts over. The same keyframe is not decoded twice. Without FFmpeg the report does not offer pictures (looked for once a minute) |
| Which server | Main asks one server per channel: the channel's thumbnail server while it runs the channel, else the server that made the last one, else the one with the fewest. Only servers whose fresh report shows the channel running and offers pictures. Never for adult channels (nothing in the admin UI hides their content, so none are made) and not for Direct Stream channels, whose servers have no output of their own |
| Link | Additive, no protocol version: the report's `pictures`, the message `pictures` (the whole list, `every_s` 45; sent when it changes and after a reconnect) and `POST /lb/v1/picture?channel=<id>` with the JPEG. An agent sends nothing it was not asked for, an older panel asks for nothing |
| Panel | Takes a picture only from the server it asked for that channel, as a whole JPEG of at most 64 KB and 320×180. It keeps the newest one per channel in memory (64 MB together, the oldest go first) and drops it 5 min after the channel last ran, when no new one came for an hour, and at once for a channel that is deleted, stopped, disabled or now for adults |
| Admin API | `GET /api/admin/streams/pictures` (which channels have one and its age in seconds), `GET /api/admin/streams/{id}/picture` (the JPEG, `Cache-Control: private, no-store`, its time in `Last-Modified`): the rights of the channel list, staff only |
| Setting | `engine_live_pictures`, on by default (Settings › Streaming); off: every server gets an empty list and the panel forgets its pictures |

## Provider connection limit and Direct Stream (#114)

A channel reads its provider once however many viewers and servers it has (the seed tree); a **Direct Stream**
channel (plan §8) opens one provider connection per viewer. Those count against the provider's `max_connections`
(providers with `enforce_limit`), together with every channel source connection of the same provider.

| Part | Rule |
|---|---|
| Messages (protocol 12) | `Source.Provider` names each source's provider in the channels message (main source: `streams.provider_id`, backups: `stream_sources.provider_id`); the report's `providers` lists per provider the connections the server holds (`conns`) and how many of them are Direct Stream viewers (`direct`); Main's `providers` message gives the server its share per limited provider (the whole list; a provider not in it has no limit there) |
| Counting (agent, `providers.go`) | A source connection counts from the moment the agent opens it until it ends: a channel reading its source (the seed, or a server without a route; a relay from another server opens none), Direct Source included, and every Direct Stream viewer. A channel's connection is counted, never refused |
| Shares (Main, `streamlink/providers.go`) | Per limited provider: free = `max_connections` minus what the servers of protocol 12 report; each server may hold what it holds now plus a part of the free ones; the free ones go to the servers that carry a Direct Stream channel of the provider, the remainder first to those with the most Direct Stream viewers of it, then by id. Recomputed every tick, sent when changed |
| Refusal | Main refuses a viewer of a Direct Stream channel whose provider is full on every server (reports plus viewer tokens on their way to a Direct Stream channel of it; a reconnect of the same line from the same address is left to the server): HTTP 503, `error.provider_connections_full` in the panel's language. The server refuses a viewer over its share after waiting up to 2 s for a connection to come back (a reconnecting player's old connection): 503, "All connections of this channel's provider are in use. Try again later." |
| Edits | A change of a Direct Stream channel's source other than its user agent, cookie, headers or proxy (or of its delivery, a setting with Restart on Edit, its removal) ends its viewers at once, as a running channel restarts: they reconnect to what the channel is now. The editor asks before such a save while viewers watch |
| Dashboard | A Direct Stream channel with viewers is in the report's channel states: running while one of them plays (source 0, uptime since the first of them, rates), starting while they wait for the source; the dashboard, the channel list and the editor's viewer count read it like any channel |

Limits: servers before protocol 12 report nothing and get no shares (they open what they open, as before); a server
that just connected has no share until its first report reaches Main (a few seconds: no limit there meanwhile); the
shares follow the reports, so two servers admitting at the same moment can go over by what they admitted between two
reports (the account pool below closes that for servers of protocol 14); after an upgrade a worker session of a Direct Stream viewer that did not come back (over TLS) stays
open, uncounted, until the worker's adoption grace closes it.

## Provider account pool (#119)

The panel never opens more provider connections than the provider allows, for every channel (plan 21 §3.1, §13).
A provider with an enforced limit (`enforce_limit`, `max_connections` > 0) has a pool of accounts: its own line
(the login in its playlist URL, `max_connections` less what its account check saw open elsewhere) and its extra
accounts (`provider_accounts`, Providers › a provider › Accounts: user name, password, connections). Each
connection to the provider is a slot of one account, taken from Main before the server opens the source.

| Part | Rule |
|---|---|
| Messages (protocol 14) | `Source.Pool`: the source's connection comes from Main's pool. `POST /lb/v1/slot` (`SlotRequest`: holder, channel, provider, the source URL as sent; `release`): `SlotGrant` with the account and the source URL in its login, 409 when every account is full, 503 when Main cannot answer yet. The report's `slots` lists the slots the server holds |
| Holders (agent, `slots.go`) | A channel holds one slot per provider while it reads that provider here (`<channel>/<provider>`): its sessions, reconnects and joints use it without asking again (a running channel goes on while Main is away); it goes back at once when the channel stops, 30 s after its last session when only the source changed (a backup of another provider plays, the route made it a relay). A channel on a backup that tries its main source beside it needs a second connection of that provider and asks for it under a second holder (`<channel>/<provider>/return`); refused, the main source is not tried and the backup plays on. When the main source has taken over, the channel holds the second one only and the first goes back at once; its later sessions use the one it holds. After an agent upgrade the new process asks for the first holder: Main moves the slot of the same server and channel to it, so the channel keeps its connection when every account is full. Each Direct Stream viewer holds its own (`<channel>/<provider>/<session>`). Relays read the source node and hold none. A request Main does not answer is tried again for up to 6 s |
| Starts | Every start goes through it: a viewer (TS or HLS: a channel that is not running here and whose provider this server reads must get a slot for one of its sources first, else 503 with the provider's words), a recording, a relay request to the source node, Main's start control, whatever the source is (TS, HLS, a file over HTTP, RTSP, read by the agent, a worker or FFmpeg). A source whose slot is refused fails like a source (transient): the channel tries its backups, a backup of another provider takes a slot of that provider |
| Picking (Main, `streamlink/pool.go`) | Under the engine's lock, so two starts never get the last connection twice: a holder Main knows gets its account again; a new one gets the channel's last account of that provider when it has room, else the first with room in order (the line, then the accounts by id) whose login can be put in the URL: the line's own login (read from the provider's playlist URL) is replaced where it stands, in the query (`username`, `password`) or as two path segments (`/live/<user>/<pass>/…`, `/<user>/<pass>/<id>`). A URL without the line's login can only use the line. Servers before protocol 14 count on the line by their reported connections |
| Refusal | Main refuses a viewer of a channel that runs nowhere (no server reports it, no slot held for it) when none of its sources can get a slot: 503, `error.provider_connections_full`. Viewers of a running channel are always let in: one connection serves them all |
| Reports | A slot the server's report does not list is free 15 s after it was granted; a slot given back is not taken from a report for 20 s (one built before the release); a slot a report lists that Main does not know (Main restarted) counts; the slots of a server without a report for 2 min are free. After its start Main grants nothing until every connected server has reported once |
| Elsewhere | As on 1.x: when the provider's account check (Xtream Codes `user_info`, every 5 min) is newer than Main's start and seen within 20 s of it, the line's connections beyond the slots Main counts on it then are taken off the line's limit until the next check. Extra accounts are not checked |
| Credentials | The extra accounts' passwords are sealed with `SECRET_KEY`; the channels message carries the URLs as stored (the line's login); a granted URL travels only in the slot answer over the mutual-TLS link and is opened, never logged or reported: in a source error of an account's URL the parts of its login become the line's and URLs keep only scheme and host (a redirect's or segment's URL too); the worker's log keeps scheme and host of every URL. An agent restart keeps a worker's source session of an account (the channel asks for the same slot again and gets the same URL) |

Limits: while Main is away no new channel can start on a pooled provider (running ones go on); the provider's own
connections elsewhere are known only for its line, every 5 min; an account removed or disabled keeps its running
channels until they stop; an account change reaches the pool with the next channel build (5 s); while a backup of the
same provider plays, the channel's look at its primary (up to 15 s) opens a second connection on the same slot.

## Source proxies (`internal/engine/srcproxy`, `agent/sourceproxies.go`, `panel/internal/streamlink/sourceproxies.go`, migration 0334)

The operator's own proxies that sources go out through: HTTP, HTTPS (TLS to the proxy) and SOCKS5 with the name
resolved by the proxy. A provider uses none, one proxy or a group (ordered, or shared by open connections).

| Part | What it does |
|---|---|
| One place | `srcproxy.Dialer` opens the way through a proxy (its own CONNECT and SOCKS5; a plain `http://` target through an HTTP or HTTPS proxy is sent in forward form, as before) and `Dialer.Transport` makes an `http.Transport` of it. `srcproxy.Session` is the `http.RoundTripper` of one source session: its first request chooses the proxy and everything after it (playlist, segments, keys, redirects, a reconnect) goes the same way. MPEG-TS over HTTP, HLS (`source`), the worker processes (`worker`: the agent chooses, the worker gets `via`), titles of playlists (`vodremote`) and the panel's own requests to a provider use it. A reader that makes its own HTTP client takes `Session` as its transport |
| Whose fault | The session's verdict (`srcproxy.Judge`): the proxy's fault is no connection to it, its TLS, 407, a SOCKS5 refusal of the login; it is set aside and the next one is tried at once. A second proxy is always tried, more inside the start's budget (5 s). The target's: a proxy that answers and refuses to go there (CONNECT with another status, SOCKS5 "not allowed") is passed over for this host and port for 5 minutes, and carries everything else. A status of the source (403, 404, 5xx through a tunnel) is never the proxy's. Unclear (no answer through a tunnel, 502/503/504 from the proxy, SOCKS5 "host unreachable"): the next proxy is tried once, and the first is passed over for the source when the next one gets an answer; two unclear ends in one start end it |
| Silence | A request without an answer after 1 s (`SilentAfter`) asks the proxy for a sign of life on a second connection (`Dialer.Alive`: the SOCKS5 greeting and login, or any answer of an HTTP proxy), which has 2 s. None: the proxy failed. Only silence or no connection counts there: a proxy whose login allows one connection turns the second away and is healthy. A healthy proxy in front of a slow source leaves the source its full time |
| Set aside | 5 minutes (`AsideFor`), then `Alive` checks it beside the starts (`Pool.Check`); no viewer's start tries it. All set aside: the one set aside the longest is tried, or the source is read directly when the group says so (`Route.Direct`, off by default) and every proxy of the route is known here and down. Down means seen failing in this very start or looked at again before it goes directly (`Pool.confirm`, at most 2 s), so that a break of the server's own network does not lead past the proxies afterwards; while the direct way gets answers a look of the last 30 s will do, renewed beside the starts. A proxy missing from the table (`ErrNoProxy`), one passed over, a full one and one in a private network the panel does not enter (`WhyPrivate`) are not down. What was set aside goes along in an agent upgrade. A break in the middle of a running session never moves it; a clear proxy fault in the middle sets the proxy aside and the session's reconnect chooses again |
| Sticky | Per group and key (the channel's id, `title/<id>`, `provider/<id>`): the proxy used last is preferred while it works and has room |
| Limit | A proxy's connection limit counts open source sessions. Every server holds what it uses and at most 4 more of a limit with plenty left (`sourceProxyTick`); a start that needs one beyond that asks Main (`POST /lb/v1/source-proxy`, 2 s; not while the link is down, and after one wait in vain not before Main is heard again), and so does the panel's own pool, which holds nothing in reserve. After its own start Main gives nothing out until every server has reported (at most 15 s). A report names the part a server goes by (`State.Conns`); it counts until the next report, also when Main gave it before its own start. What a server no longer uses can be given to another one after 4 to 9 s: Main takes the part back with the next list and waits for a report from after it. Titles leave no idle connection at a proxy with a limit. A server that is cut off counts with its last report for 2 minutes (`slotGone`), an agent without routes with its running channels. A full proxy is skipped, all full: `ErrFull`, never directly |
| Link | Additive in protocol 28: `Source.Via` (the route by proxy ids), the `source_proxies` message (the table of the proxies this server's channels and asked titles need, with logins and its shares; nothing of other proxies) and `Report.SourceProxies` (each proxy's state on that server; its presence says the agent reads routes). An agent without it gets the single HTTP proxy in `Source.Proxy` when the route's first proxy is one, and is not sent a source that needs more (`srcProto`, `sourceProtocol`); a title's answer is fitted the same way (`titleRoute`). The table goes out before the channel lists, and is carried over an upgrade |
| Not proxied | UDP, RTP, SRT, RTMP and RTSP sources are read directly. A file address FFmpeg reads uses the HTTP proxies of the route only (FFmpeg's `http_proxy` in its environment, without a `no_proxy` of the agent's), one after the other (`ffsrc.pullRouted` asks the proxy itself whose fault a failure was), and is not read without one |
| Panel | `provider.Gate` has the panel's own pool: playlist download, `player_api`, the source check, the titles the panel passes on and the guides of a provider (`GuideClient`: on its host, or named by its playlist, `providers.guide_hashes`). `providers.proxy_enc` (the single proxy of before) is turned into an entry at the panel's start (`AdoptLegacyProxies`); until then, and for one that cannot be read, the old path is used unchanged. The check asks the panel's own address through the proxy for a one-time path (`/api/proxy-echo/<nonce>`) and reads the exit address from that request |

Tested with local stand-ins (`srcproxy/proxytest`: HTTP, HTTPS and SOCKS5, one that never answers, one that breaks
after n bytes, 407, a refusal, 502): `srcproxy` (pool, failover, limits), `source/route_test.go` (every kind
against `http://` and `https://` sources with the round trips counted, HLS on one proxy, silence with the real time
limits), `ffsrc/route_test.go` (needs FFmpeg), `agent/sourceproxies_test.go`, `worker/route_test.go`,
`vodremote/route_test.go`, `streamlink/sourceproxies_e2e_test.go` (Main, a stream server and a group whose first
proxy refuses the login), `admin/sourceproxies_db_test.go`. Not verified on a real server or against a real proxy
service.

## Own encoders: SRT and RTMP ingest (`internal/engine/ingest`, `agent/ingest.go`, `panel/internal/streamlink/ingest.go`)

Until here the engine fetches every source. A channel whose first source is `ingest:srt` or `ingest:rtmp` is sent
to the agent instead, by the operator's encoder (OBS, a hardware encoder, FFmpeg). The source names no address and
carries no secret; what the encoder must show is the channel's `ingest` setting (`source.Ingest`: key, SRT
passphrase, SRT latency, allowed addresses), so a new key is not another stream and restarts nothing.

**Why its own listeners.** Both protocols are implemented in `internal/engine/ingest` on the standard library and
the MPEG-TS writer the engine already has (`mediacommon`): no new dependency. An FFmpeg listener per channel was
the alternative and was not taken: it needs a port and a process per channel, cannot tell channels apart by their
stream id, cannot say who was refused and why, and would take the passphrase on its command line.

**Ports.** One per protocol and server, `ingest.srt_listen` (UDP, default `:8890`) and `ingest.rtmp_listen` (TCP,
default `:1935`) in the agent's config. A port is open only while a channel of this server takes an encoder of
that protocol; a port that cannot be opened is tried again every 2 s and reported. The channels share the port and
are told apart by the key: SRT's stream id (plain, or `r=` of the `#!::` form, never with `m=request`), RTMP's
stream name (or the application, for an address without a name).

**SRT** is the listener's side of the live mode, version 5 handshake: induction with a cookie that is an HMAC of
the sender's address and the minute (no state is kept and nothing is answered to a wrong cookie), conclusion with
the stream id and, for an encrypted stream, the key material (PBKDF2 of the passphrase, AES key wrap, AES-CTR;
128, 192 or 256 bit as the encoder chooses; the key's refresh during the stream is followed). Data is reordered in
a ring of 8192 packets, lost packets are asked for at once and again periodically, and a packet that has not come
after the latency (the channel's setting or 120 ms, at least what the encoder asks for, at most 8 s) is given up.
Acknowledgements carry the round trip, which the report shows with the packets lost and given up. The payload is
MPEG-TS and takes the normal path: aligner, counters, probe, normaliser. Not done: the rendezvous and caller
modes, file mode, FEC, bonding.

**RTMP** is a publish server: the simple handshake, chunk streams with all header forms and extended timestamps,
AMF0 commands (`connect`, `createStream`, `publish`), then FLV tags with H.264 and AAC, or HEVC in the enhanced
form (`hvc1`). They are written as MPEG-TS without encoding again, starting at a keyframe. The messages since the
last keyframe are kept (at most 4 MB and 4096 messages; a longer run is not kept), so a reader that attaches
starts with that keyframe at once instead of waiting for the next one, however long the encoder's keyframe
interval is; media that comes in counts as data whether it can be written yet or not, so a long interval is no
stall. A reader that gets nothing out of it for 15 s is told so (a codec that is not taken, no keyframe at all), and
the backups have their turn. The tracks have fixed PIDs (256 picture, 257 sound). When a track joins later (a picture after sound alone,
sound after a picture) or the AAC settings change, the writer is opened again with the new streams and the
reader's session is ended (`publisher.retune`): the channel reads the source again and gets a stream whose tables
say what is in it. Not done: RTMPS, RTMPE, the digest handshake's verification, audio other than AAC, HEVC under a
vendor's own codec id, AMF3.

**Limits before the key is accepted.** Ten seconds from the connection, the first RTMP byte within 2 s; at most
256 senders without an accepted key per protocol and 8 of one address (IPv6 by its /64). When an RTMP pool or an
address is full, the oldest waiting connection gives way to the new one, and addresses that showed a good key in
the last hour have 32 places of their own, so silent connections do not keep encoders out. RTMP before the key: 8
chunk streams, 64 KB in all, buffers that grow with the bytes that came, and no media at all. SRT handshakes are
answered beside the data path, from a queue of 256 and with token buckets (5000 inductions a second in all, 20 per
address): packets of running sessions are always read first, and an answer is never larger than the request (no
amplification). The address table holds 8192 entries; a full one drops the entry that matters least (none with a
waiting connection), never the newcomer. Every refusal looks the same to the sender (SRT
rejection 1002, RTMP `NetStream.Publish.Denied`) whatever was wrong; the agent keeps the last one per channel and
the last one with a key that is no channel's (time, address, reason: `key`, `passphrase`, `address`, `busy`,
`stream`) for the editor. After 20 refusals in a minute an address is not answered for the rest of it; `busy`
(the right key while another encoder sends) does not count. The log takes at most 30 refusals a minute and then one
line with how many it left out. The key and the passphrase are never logged. After the key: an RTMP message of at
most 4 MB, 6 MB in assembly over 16 chunk streams, and a buffer above 256 KB is given back after its message. A
fault in one connection (a panic) ends that connection and is logged with its stack; the agent goes on.

**One encoder per channel.** While one sends, a second with the same key is refused (`busy`). One that has sent
nothing for 2 s gives way to a new one, so an encoder whose connection broke is let in again at once. A new key,
passphrase or address list cuts the sending encoder off with the next channel list.

**The channel.** Without an encoder the source fails at once and the next source plays (`waiting for the
encoder`); when the encoder begins, the agent forgets the channel's failures and tells a running channel
(`channel.PrimaryNow`), which returns to its main source at the next keyframe instead of at its next look. While
nobody reads the channel, the encoder's stream is counted, acknowledged and probed once (up to 3 MB, to know its
streams), and nothing of it is kept: the report says `receiving` with codec, resolution, bit rate and since when
for a channel that does not run.

**Main** (`streamlink/ingest.go`, table `engine_channel_ingest`, the key and the passphrase sealed like the other
secrets) gives the `ingest` setting to one server only: the channel's home, the source server of its list or else
the first one, which is also pinned as the channel's source node (single source mode; the others relay). It is
sent only to an agent whose report has `ingest` (protocol 28, additive): an older agent gets the channel without
the encoder's source, plays its backups, and the editor says "Update the agent" instead of a channel that never
starts. On another server than the home the source fails as dead and the backups play. The editor reads the state
from the home server's report (`GET /api/admin/engine/channels/{id}/ingest`); the key is given out only by a POST
(`…/ingest/secrets`, `…/ingest/new-key`), which the Viewer role cannot send. These paths go with the Channels
right (`adminauth.channelEncoder`), not the Servers right of the rest of `/api/admin/engine`: read shows the state,
write the key. A playlist import leaves such a channel's source and servers (`store/import.go`), and `ingest:` is
refused for a movie whether the change names the type or not.

**Firewall.** Nothing opens 8890/udp and 1935/tcp by itself: the agent runs without the rights to, and a port for
senders from anywhere is the operator's decision. `iptvos firewall encoders on|off` (Main: `deploy/panel/iptvos`,
stream servers: `lbinstall.sh`) adds or deletes the two ufw rules; the installers, updates and the agent's
enrollment do not touch them (`deploy/test/cli-host.sh`, `engine-host.sh`). The card names the command while it
waits for the encoder.

## Running it locally

```sh
go run ./cmd/iptv-testsrc -channels 20 &
cat > /tmp/agent.json <<'JSON'
{"listen": "127.0.0.1:8090",
 "channels": [
   {"id": "one", "sources": [{"url": "http://127.0.0.1:9100/dead/1.ts"}, {"url": "http://127.0.0.1:9100/ch/1.ts"}]},
   {"id": "two", "sources": [{"url": "http://127.0.0.1:9100/short/2.ts"}, {"url": "http://127.0.0.1:9100/ch/2.ts"}]}
 ]}
JSON
go run ./cmd/iptv-agent -config /tmp/agent.json &
ffprobe http://127.0.0.1:8090/live/one.ts   # or any player
ffprobe http://127.0.0.1:8090/live/one.m3u8 # HLS
curl -s http://127.0.0.1:8090/metrics | grep iptv_channel
```

Load, soak and chaos runs with pictured reports against plan 21 §12: [bench.md](bench.md) (`tools/bench`,
`scripts/bench/local.sh`).

## Verified with real codecs

13 Dec 2026, on the development Mac: an FFmpeg test pattern (1280×720 H.264, 25 fps, GOP 2 s, B-frames; AAC
stereo 48 kHz) served over HTTP as the only source of a channel; one FFmpeg client recording the MPEG-TS output
and one the HLS output for 45 s; the source paused for 8 s after 15 s. Result after the fixes of #17: both
recordings 45 s long and decoded by FFmpeg without a single error; the TS viewer stayed connected through the gap
(1 127 video packets in 45 s); HLS carried 5 slate segments (frozen picture, silent AAC) and continued live; one
joint, the breaker stayed closed. Before #17 the breaker opened for 30 min after the 8 s pause and the channel did
not come back.

The run is reproducible with one command (#28): `scripts/evidence/run.sh <out-dir>` starts the FFmpeg sources in
Docker (`linuxserver/ffmpeg`), builds and runs the agent, goes through five scenarios (steady, source pause,
backup source and back to the primary, agent restart, agent upgrade by handover: phase 4), records MPEG-TS and HLS for each and writes `report.md`
with pass/fail checks, frame mosaics (PNG) and timelines (SVG). It takes about ten minutes, most of it waiting
for the 5-minute primary retry. Each run is kept in the internal test archive.
The upgrade scenario (`SCENARIOS=upgrade`, 13 Dec 2026, run folder `2026-12-13-agent-upgrade-handover`) passed: an
HTTPS source read by a worker, the program replaced by another build and `iptv-agent upgrade` while an FFmpeg client
recorded MPEG-TS and one HLS: one source connection, both clients on one connection, 0 decode errors, no DTS step
back. Its first run found the worker bug fixed in #32 (every keyframe larger than the worker's queue lost packets).
