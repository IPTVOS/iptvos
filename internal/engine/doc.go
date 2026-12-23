// Package engine is the IPTV OS 2.0 stream engine: one stream agent per server that
// reads the sources itself (no FFmpeg on the main path), keeps a continuous
// MPEG-TS timeline across source switches and serves viewers from a small
// buffer that starts at the last keyframe.
//
// Phase 1 builds the core of a single agent:
//
//   - ts: packet, PSI and PES helpers and keyframe detection
//   - norm: the normalizer that turns one or more source sessions into one
//     continuous output (own PAT/PMT, fixed PIDs, constant timestamp offset at
//     a joint, rewritten continuity counters, nothing before the first IDR)
//   - buffer: the channel buffer (last IDR to now plus a margin) and readers
//   - source: the native HTTP MPEG-TS reader with stall detection
//   - channel: source order, retry, breaker, return to the primary source at
//     an IDR, idle stop
//   - admission: whether one more channel fits the server
//   - agent: the HTTP server (MPEG-TS output, metrics, health)
//
// Phase 2a adds worker: HTTPS sources are read in worker processes
// (cmd/iptv-worker) that outlive an agent restart; the agent re-attaches.
// Phase 2 adds hls: the classic HLS output (MPEG-TS segments cut at start
// points, live playlist, slate through a source gap).
package engine
