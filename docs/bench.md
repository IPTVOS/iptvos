# Load and soak tests (bench)

The tools that prove plan 21 §12 with numbers and pictures (#79). Everything here uses synthetic test patterns and
test lines only: no real channel, provider, customer or IP address appears in a run's files or charts.

| Part | What it does |
|---|---|
| `tools/bench` (`bench smoke\|ramp\|soak\|chaos\|upgrade`) | The load generator: N fake viewers, MPEG-TS and HLS. Through a panel it opens the Xtream URL `/live/<user>/<pass>/<id>.ts` (or `.m3u8`) and follows the redirects as a player does (the token to a server, then the LB session); every line stays within its connection limit (a slot stays taken 65 s after a play, as the server keeps the session 60 s). Engine only (`-agent`), it plays `/live/<id>.ts` on a random agent. Channels by Zipf popularity; viewers zap after an exponential watch time, a share stays on one channel. Writes one JSON line per play and a tick every 5 s |
| `bench zap` | Channel changes against one agent, with a player model: a player that shows nothing until it holds `-need` of media (2.5 s) and then plays at real time. Per row: time to the first byte, to the first keyframe and until it plays, stops in the first `-watch` (30 s) and how far the picture is behind a reader at the live edge. `-warm` (the channels run before the viewers come; 0: cold), `-hls`, `-viewers`, `-channels`, `-spread`, `-user-agent`. Numbers: "Channel changes" below |
| `bench collect` | On every stream server: the agent's `status.json`, and from `/proc` the RSS (anonymous, file, shared), CPU time, descriptors, sockets and threads of every `iptv-agent` and `iptv-worker` process and the interface counters, every 5 s, into a gzip JSON lines file. With `-events` it also records an `iptv-testsrc` event log |
| `bench report` | Reads every generator's and collector's file (from any number of machines) and writes `report.md`, `summary.json` and PNG charts, with pass/fail per §12 row. Exit status 3 when a row fails |
| `bench event` | Notes a scripted action (`upgrade_start`, `upgrade_done`, a kill) with the wall clock, for the report |
| `cmd/iptv-testsrc` | The source farm: `/ch/<n>.ts` steady; chaos routes `/silent/` (the connection goes quiet: a stall), `/restart/` (the connection ends, the clock starts over), `/jump/` (the clock jumps an hour inside the connection), each about every `-chaos-every`; `-gop` (frames between keyframes) and `-pieces` (a frame is sent in that many pieces over its 40 ms, as a source over a long line arrives); `-tls-listen` serves the same over HTTPS with a throwaway certificate (read by worker processes); `GET /events` lists connects, closes and faults. Damaged and protected sources (no events, no bench row yet): `/torn/` (a packet cut short inside a write), `/flip/` (a packet without its sync byte), `/lose/` (a packet missing whole), `/wide192/`, `/wide204/` (192- and 204-byte packets), `/cookie/` (a cookie set on a redirect, 403 without it), `/empty/` (200 and no data), `/token/<n>/master.m3u8` and `/token/<n>/index.m3u8` (HLS whose addresses run out after `-token-ttl`) |
| `scripts/bench/netem.sh` | Network chaos with `tc netem`: `wan`, `lossy`, `far`, `cap100`, `custom`, `clear` |
| `scripts/bench/local.sh` | The whole thing scaled down on one machine in Docker (below) |

## What is measured

| §12 row | How |
|---|---|
| Availability ≥ 99.9 % | Collector: of the time a channel had viewers on a node, the share in which its input bytes grew; while the agent does not answer, the channels it had with viewers are down; 10 s after a scripted source fault are left out. A run shorter than a month is "scaled" |
| Zapping p95 ≤ 1.2 s hot / ≤ 4 s cold | Generator: request to the first H.264 keyframe the viewer receives (HLS: master, media playlist and the first segment's keyframe). Hot: this generator had a viewer with a picture of that channel, in that format, on that server in the last 55 s. A play without a picture counts as infinite. Hot and cold are this generator's view: with several generators a play called cold may have found the channel running for another generator's viewers, so the cold p95 is a lower bound there (run cold probes from one generator, or watch the per-generator files) |
| Rebuffer ≤ 0.5 % | Player model: playback starts at the first keyframe and runs at real time after a 500 ms jitter buffer (`-jitter`); a stall is media running out. Stalled / watched time, channels with scripted faults left out |
| Detection 1.5 s / 2.5 s | The agent's failure time (`last_failed_at` of a stall) minus the test source's last data before its silence on that node's connection (peers matched to nodes by the collectors' addresses); 0.2 s allowed for timers |
| Recovery ≤ 1 s | From that failure time to the next data at the TS viewers of that channel whose data gap spans it (median per detection; viewers are not matched to nodes, so with several nodes a coinciding fault elsewhere can mix in) |
| Pause ≤ 3.5 s | The longest stall any viewer saw |
| Upgrade: 0 source drops | Source connections that ended between `upgrade_start` and 90 s after `upgrade_done` (test source events); viewer reconnects shown too |
| RSS ≤ 4 MB / channel; worker ≤ ~24 MB / 50 | The agent's anonymous RSS less the channel buffers (`buffer_bytes`), divided by the channels running, at the sample with the most channels (at least 10; the runtime's fixed cost is included, so small runs read high); the largest worker RSS with its session count |
| 72 h: 0 restarts | Agent uptime going back or its process gone between two samples, outside an upgrade window; worker processes that disappeared with sessions |
| HLS 30 min: 0 fatal | HLS plays that gave up (playlist failing 3 times or no new segment for 15 s, media sequence going back). Steady HLS viewers make the long plays |
| Chaos tests in CI | Not a bench row: `scripts/ci.sh` |

Not measured by bench: the buffer rule itself (engine tests), Main outages (test round 3 of §16: stop the panel and
note it with `bench event`), VOD (round 6).

## Local run (scaled down)

```sh
scripts/bench/local.sh smoke /tmp/bench-smoke             # 300 viewers, 5 min
VIEWERS=200 DURATION=10m scripts/bench/local.sh chaos /tmp/bench-chaos
LEVELS=100,200,300,400 STEP=90s scripts/bench/local.sh ramp /tmp/bench-ramp
scripts/bench/local.sh upgrade /tmp/bench-upgrade         # every agent upgraded 90 s in
```

It builds the Linux binaries, starts `iptv-testsrc`, three agents (standalone, `AGENTS`) each with a collector
in its container, and the generator, all on a private Docker network (no published ports), and writes
`gen1.jsonl`, `collect-lb*.jsonl.gz`, `events.jsonl`, `logs/` and `report/` into the directory. Containers and
network are removed at the end. Variables: `AGENTS`, `CHANNELS`, `KBPS`, `VIEWERS`, `DURATION`, `LEVELS`,
`STEP`, `HLS`, `WATCH`, `CHAOS_EVERY`, `UPGRADE_AT`, `NETEM` (see the script's head).

Limits of the local run: one machine carries sources, agents and viewers, so CPU and network numbers describe
the Mac, not a server; the agents run standalone (no panel, no tokens: the panel path is covered by the unit
test with a fake panel and LB, and needs the test servers); the 72 h, 30 min and month rows are "scaled".

## On the test servers

Each round is written down first (what runs where, how long) and connecting to a server needs the owner's go
for that round (§16). Synthetic sources and test lines only.

**Install** (Ubuntu 24.04/26.04, amd64): build on the Mac with `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`:

- Main: the panel release under test, with load balancers added on the Servers page. Test lines: a bouquet of
  the test channels, lines with the connection limit each viewer pattern needs (`lines.txt`:
  `user password max-connections` per line; with zapping a line needs about one slot per viewer plus the 65 s
  after each play).
- Source server: `iptv-testsrc -listen :9100 -tls-listen :9443 -tls-dir /root/tls -tls-hosts <its name> -channels 500 -kbps 4000`
  (plus `-chaos-every 60s` for chaos rounds). The channels in the panel point at `/ch/<n>.ts` (some at
  `https://…:9443/` so workers are loaded, and for chaos rounds some at `/silent/`, `/restart/`, `/jump/`);
  the source's `cert.pem` goes into the agents' `workers.ca_file`.
- Every stream server (Main too when it serves viewers): `bench collect -name lb1 -out /root/collect-lb1.jsonl.gz`
  (one collector also with `-events http://<source>:9100/events`), started before the run, stopped (SIGTERM)
  after it. It reads the agent's status on 127.0.0.1:8090.
- Load generators (4–6 VPS in other regions): `bench` and the lines file; `ulimit -n 1048576`; each generator
  gets its own `-name` and its own lines.

**1 h smoke** (one LB, then all): on each generator
`bench smoke -panel https://<panel> -lines lines-g1.txt -viewers 2000 -duration 1h -name g1`.

**Ramp to the NIC** (round 1):
`bench ramp -panel https://<panel> -lines lines-g1.txt -levels 500,1000,2000,4000,8000,10000 -step 10m -name g1`
on each generator (the levels are per generator). Watch the panel's server page; stop at 98 % of the NIC.

**72 h soak** (round 5): `bench soak -panel … -viewers 1000 -duration 72h -name g1` in `tmux` or a systemd unit;
collectors run for the whole time (a 72 h file at 5 s is a few hundred MB uncompressed, much less as `.gz`).

**Chaos**: `bench chaos …` with chaos routes on some channels, and on generators or servers
`scripts/bench/netem.sh eth0 wan` (then `clear`).

**Upgrade under load** (round 4): `bench upgrade -panel … -viewers 2000 -duration 15m -exec-at 5m -exec 'ssh lb1 iptv-agent upgrade -config /etc/iptvos/agent.json'`
on one generator (it writes `upgrade_start`/`upgrade_done`), the others with the same scenario and no `-exec`. Or
start the upgrade by hand (or the panel's "Update agent") and note it with `bench event -out events.jsonl upgrade_start lb1`
and `… upgrade_done lb1`. Sources must be HTTPS (workers) for zero drops; plain HTTP sources reconnect once by design.

**Report**: copy every generator's `bench-*.jsonl`, every `collect-*.jsonl.gz` and `events.jsonl` into one
directory and run `bench report -title "<round>" -out report/ <dir>`. Clocks must be in sync (NTP) on all machines.
Every run writes a new file (`-out`; an existing one is refused). Source faults, availability and detection are
matched by channel number: the agents' `c<id>` becomes the stream id, and when the panel's stream ids are not
the test sources' numbers, `-chmap map.txt` (`<stream id> <testsrc number>` per line) maps them. `-exec` is run
with `sh -c`; neither the command nor its output goes into the result file (only whether it worked).

## Channel changes (`bench zap`)

What the start buffer ([stream-engine.md](stream-engine.md), "Zapping") and the viewer loop were measured with. One
Mac (12 cores, shared with other work), source farm, agent and generator on loopback, 2 Mbit/s channels, a keyframe
every 2 s, a player that needs 2.5 s before it plays. Base and branch were run in turns, two rounds each; a row
during which a source connection ended was run again. p50 / p95 in ms; "behind" is the picture against a reader at
the live edge and includes the player's own 2.5 s. No player stopped in its first 30 s in any of these rows.

| Row | Before: first byte | plays | behind | Start buffer Automatic: first byte | plays | behind |
|---|---|---|---|---|---|---|
| MPEG-TS, running channel, 20 channels with one viewer each | 0 / 1 | 270 / 1,270 | 2,510 / 2,960 | 0 / 1 | 1 / 2 | 4,240 / 4,960 |
| MPEG-TS, running channel, 200 viewers | 0 / 1 | 370 / 1,420 | 2,510 / 2,880 | 0 / 1 | 1 / 2 | 4,130 / 4,880 |
| MPEG-TS, running channel, 1,000 viewers | 1 / 6 | 530 / 1,430 | 2,510 / 2,880 | 0 / 4 | 1 / 5 | 3,970 / 4,880 |
| MPEG-TS, cold channel, 20 channels | 2 / 3 | 2,520 / 2,520 | 2,480 | 3 / 4 | 2,520 / 2,520 | 2,480 |
| MPEG-TS, cold channel, 200 and 1,000 viewers at once | 2–15 / 5–44 | 2,510 / 2,530 | 2,480 / 2,520 | 4–33 / 7–52 | 2,520 / 2,530 | 2,480 / 2,520 |
| HLS, running channel, its first HLS viewer (20 channels) | 3 / 750–1,000 | 2,010 / 2,760–4,010 | 4,240–4,480 / 4,990 | 2 / 5 | 3 / 1,000–2,000 | 4,480–4,720 / 4,960 |
| HLS, running channel, 200 viewers over 5 s | 0 / 2 | 2 / 2,000 | 4,800 / 6,720 | 0 / 2 | 1 / 2–11 | 6,240 / 7,760 |
| HLS, running channel, 1,000 viewers over 10 s | 0 / 1 | 1 / 2,000 | 6,320 / 7,800 | 0 / 1 | 1 / 1 | 6,720 / 7,840 |
| HLS, cold channel (20 channels; 200; 1,000 viewers) | 2,010–2,090 / 2,010–2,170 | 4,010–4,160 / 4,020–4,400 | 3,980–4,150 | 2,010–2,080 / 2,010–2,280 | 4,010–4,170 / 4,010–4,800 | 3,970–4,160 |

How to read it:

- **Running channel, MPEG-TS:** the wait for the player's own buffer (0.3 to 1.4 s, by where in the GOP the viewer
  came) is gone; the viewer is 1.5 to 2 s further behind live for it.
- **Cold channel:** unchanged, as meant. The source delivers at real time, so a player that wants 2.5 s has them
  2.5 s after the first keyframe, and HLS after its second segment. A start buffer cannot give what the source has
  not sent yet.
- **HLS:** a running output already answers at once and a player begins three segments from the end, 6 to 8 s
  behind. The gain is for the viewers that come while the output is young: the first playlist lists the start
  buffer's segments. With 3 s and 2 s segments that is one segment for about half of the starts, so a player that
  wants 2.5 s waits for its next playlist there. Those viewers then are as far behind as the viewers of an output
  that has run for a while, not nearer to live as before.
- **Which value** (running channel, first viewer per channel, "plays" p50 / p95):

| Keyframe every | Off | 2 s | 3 s | 5 s | 8 s |
|---|---|---|---|---|---|
| 1 s, MPEG-TS | 1,020 / 1,270 | 20 / 520 | 1 / 32 | 1 / 1 | 1 / 1 |
| 2 s, MPEG-TS | 270 / 1,270 | 1 / 275 | 1 / 17 | 1 / 4 | 1 / 3 |
| 4 s, MPEG-TS | 1 / 1,520 | 1 / 1,270 | 1 / 280 | 1 / 28 | 1 / 1 |
| 2 s, HLS (first HLS viewer) | 2,010 / 2,760 | 2,000 / 2,010 | 3 / 1,000 | 3 / 5 | 3 / 3 |
| behind live, 2 s, MPEG-TS | 2,510 / 2,960 | 2,960 / 3,960 | 4,240 / 4,960 | 6,240 / 6,960 | 8,960 / 9,960 |

  3 s is the smallest value with which the 2.5 s player plays at once at 1 and 2 s GOPs; it is what Automatic uses.
  A channel with a keyframe every 4 s needs 5 s for the same (with 3 s a viewer is not put back more than 6 s, so
  some starts get 2 to 3 s).

**Processor time per viewer** (the agent's CPU seconds over a row: one running channel, every viewer watches 30 s;
three rounds in turns). The test source sent each frame in 8 pieces, 5 ms apart, as a source over a real line
arrives; before, every piece woke every viewer.

| Viewers | Before | With the start buffer only | With readers woken for 64 KB or 20 ms |
|---|---|---|---|
| 200 | 13.6, 12.8, 14.1 s | 10.7, 11.2, 10.4 s | 4.3, 6.1, 4.1 s |
| 1,000 | 71.3, 72.2, 59.9 s | 60.8, 63.1, 54.8 s | 19.8, 29.4, 23.1 s |

That is about 2.3 ms of processor time per viewer and second before and about 0.8 ms after. With a source that
delivers whole frames every 40 ms (`-pieces 1`) there is nothing to save and nothing is lost: 15.1 and 17.4 s
before, 15.3 and 17.1 s after, at 1,000 viewers. The times to the first byte and to "plays" are the same in all
three columns.

**FFmpeg players** (ffplay and ffmpeg 7.1 with their defaults against a running channel, 2.5 Mbit/s, MPEG-TS, six
starts each at any phase of the GOP; time until ffplay's clock runs, median / worst in ms):

| Picture, keyframe every | Off | 2 s | 3 s | 5 s | 8 s |
|---|---|---|---|---|---|
| H.264, 1 s | 3,852 / 4,320 | 2,859 / 3,170 | 2,010 / 2,639 | 235 / 280 | 181 / 259 |
| H.264, 2 s | 3,327 / 4,282 | 2,399 / 3,047 | 1,791 / 2,264 | 200 / 261 | 180 / 251 |
| H.264, 4 s | 2,204 / 4,697 | 2,000 / 3,976 | 756 / 2,452 | 224 / 367 | 204 / 276 |
| H.264, 8 s | 3,581 / 4,964 | 1,793 / 3,304 | 3,091 / 4,498 | 369 / 2,179 | 190 / 230 |
| HEVC, 1 s | 3,732 / 4,207 | 2,833 / 3,162 | 1,735 / 2,175 | 202 / 1,421 | |
| HEVC, 2 s | 3,722 / 5,343 | 2,536 / 3,272 | 1,743 / 3,385 | 174 / 213 | |
| HEVC, 4 s | 1,715 / 3,458 | 2,428 / 4,028 | 1,392 / 2,500 | 170 / 513 | |
| HEVC, 8 s | 1,688 / 2,536 | 2,677 / 4,858 | 550 / 4,078 | 161 / 1,379 | |

FFmpeg's reader learns what is in a stream from up to five seconds of it; a player that sets a shorter analysis needs
less. This is why it gets 5 s on Automatic.

Not measured: other real players and devices (the model is one player with one rule) and a network between agent and
viewer. VLC's place in the list of players follows its documented default, mpv's that it reads with FFmpeg.

## Where the reports go

Each run is a folder in the internal test archive (`<date>-bench-<what>/`): a
README with what ran where and the results, `report/` (report.md, charts, summary.json), the raw result files and
`run.txt`. The evidence repository is append-only.
