# Load and soak tests (bench)

The tools that prove plan 21 §12 with numbers and pictures (#79). Everything here uses synthetic test patterns and
test lines only: no real channel, provider, customer or IP address appears in a run's files or charts.

| Part | What it does |
|---|---|
| `tools/bench` (`bench smoke\|ramp\|soak\|chaos\|upgrade`) | The load generator: N fake viewers, MPEG-TS and HLS. Through a panel it opens the Xtream URL `/live/<user>/<pass>/<id>.ts` (or `.m3u8`) and follows the redirects as a player does (the token to a server, then the LB session); every line stays within its connection limit (a slot stays taken 65 s after a play, as the server keeps the session 60 s). Engine only (`-agent`), it plays `/live/<id>.ts` on a random agent. Channels by Zipf popularity; viewers zap after an exponential watch time, a share stays on one channel. Writes one JSON line per play and a tick every 5 s |
| `bench collect` | On every stream server: the agent's `status.json`, and from `/proc` the RSS (anonymous, file, shared), CPU time, descriptors, sockets and threads of every `iptv-agent` and `iptv-worker` process and the interface counters, every 5 s, into a gzip JSON lines file. With `-events` it also records an `iptv-testsrc` event log |
| `bench report` | Reads every generator's and collector's file (from any number of machines) and writes `report.md`, `summary.json` and PNG charts, with pass/fail per §12 row. Exit status 3 when a row fails |
| `bench event` | Notes a scripted action (`upgrade_start`, `upgrade_done`, a kill) with the wall clock, for the report |
| `cmd/iptv-testsrc` | The source farm: `/ch/<n>.ts` steady; chaos routes `/silent/` (the connection goes quiet: a stall), `/restart/` (the connection ends, the clock starts over), `/jump/` (the clock jumps an hour inside the connection), each about every `-chaos-every`; `-tls-listen` serves the same over HTTPS with a throwaway certificate (read by worker processes); `GET /events` lists connects, closes and faults. Damaged and protected sources (no events, no bench row yet): `/torn/` (a packet cut short inside a write), `/flip/` (a packet without its sync byte), `/lose/` (a packet missing whole), `/wide192/`, `/wide204/` (192- and 204-byte packets), `/cookie/` (a cookie set on a redirect, 403 without it), `/empty/` (200 and no data), `/token/<n>/master.m3u8` and `/token/<n>/index.m3u8` (HLS whose addresses run out after `-token-ttl`) |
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

## Where the reports go

Each run is a folder in the internal test archive (`<date>-bench-<what>/`): a
README with what ran where and the results, `report/` (report.md, charts, summary.json), the raw result files and
`run.txt`. The evidence repository is append-only.
