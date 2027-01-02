import type { EngineChannelView } from './engineStatus';
import type { ChannelState, DamagedInput, HealthData, Stream } from './types';

// One status per channel, for the channel list, its filters and counters and
// the channel editor (tested in scripts/channelstatus.test.mjs).

/** online: runs on a server. starting: coming up. down: should play and does not. problem: waits for a viewer, but its source
 *  failed lately. ready: waits for its first viewer. stopped: by the team, until Start. */
export type ChannelStatus = 'online' | 'starting' | 'down' | 'problem' | 'ready' | 'stopped' | 'disabled';

/** What the panel knows about one channel. */
export interface ChannelFacts {
  engine?: EngineChannelView; // its state on the stream servers (undefined: idle; one with catch-up that does not run is down)
  known: boolean; // the servers' states are loaded
  live?: ChannelState;
  health?: HealthData;
  starting?: boolean; // told to start a moment ago
}

export type HealthStatus = 'ok' | 'backup' | 'failing' | 'dead' | 'unstable' | 'unknown';

/** A channel's health: unstable with as many failures in the window as the settings say, else its record. */
export function healthOf(d: HealthData | undefined, id: number): HealthStatus {
  if (!d) return 'unknown';
  if ((d.recent.get(id) ?? 0) >= d.threshold) return 'unstable';
  return d.records.get(id)?.status ?? 'unknown';
}

/** A channel with catch-up runs all the time (not when its settings do not allow recording). */
export const runsAlways = (s: Pick<Stream, 'archive_days' | 'engine_options'>) => s.archive_days > 0
  && s.engine_options?.allow_recording !== false && !s.engine_options?.direct_source && !s.engine_options?.direct_stream;

export function channelStatus(s: Pick<Stream, 'id' | 'enabled' | 'stopped_at' | 'stream_type'>, x: ChannelFacts): ChannelStatus {
  if (!s.enabled) return 'disabled';
  if (s.stopped_at) return 'stopped';
  const known = x.known && x.engine?.state !== 'unknown';
  if (x.engine?.state === 'running' || (!known && x.live?.online)) return 'online';
  // a VOD stream is a file: it plays per viewer, or it is ready
  if (s.stream_type === 'vod') return x.live?.online ? 'online' : 'ready';
  if (x.starting || x.engine?.state === 'starting') return 'starting';
  if (x.engine?.state === 'down') return 'down';
  if (!known) return 'ready';
  return ['failing', 'dead', 'unstable'].includes(healthOf(x.health, s.id)) ? 'problem' : 'ready';
}

/** Its viewers: the servers' count, or the sessions counted by the panel until that is there. */
export const viewersOf = (x: Pick<ChannelFacts, 'engine' | 'live'>) => x.engine?.viewers ?? x.live?.viewers ?? 0;

/** Its source does not work. */
export const sourceFailing = (st: ChannelStatus) => st === 'down' || st === 'problem';

/** Restart can help a channel that is down: not one without a server or whose provider is disabled. */
export const canRestartDown = (engine?: EngineChannelView) => engine?.reason !== 'no_server' && engine?.reason !== 'update_agent' && engine?.reason !== 'provider_disabled';

/** Quality problems of a running channel as the stream servers see them. */
export interface QualityFlags { frozen: boolean; noAudio: boolean; loops: number; lowBitrate: boolean; slow: boolean; input?: DamagedInput }

/** The live state (every few seconds) first, the health records as a fallback. */
export function qualityOf(live?: ChannelState, health?: HealthData, id?: number): QualityFlags {
  const q = id !== undefined ? health?.quality.get(id) : undefined;
  if (!live?.online) return { frozen: false, noAudio: false, loops: 0, lowBitrate: false, slow: false };
  return {
    frozen: !!(live.frozen ?? q?.frozen),
    noAudio: !!(live.no_audio ?? q?.no_audio),
    loops: live.loops ?? q?.loops ?? 0,
    lowBitrate: !!(live.low_bitrate ?? q?.low_bitrate),
    slow: !!live.transcode_slow,
    input: live.input,
  };
}

/** Frozen, looping, silent, converted too slowly or read from damaged data: listed under "Problems" (low bitrate is only a hint). */
export const hasQualityProblem = (f: QualityFlags) => f.frozen || f.noAudio || f.loops > 0 || f.slow || !!f.input;

export type IssueFilter = '' | 'any' | 'frozen' | 'no_audio' | 'looping' | 'damaged_input' | 'low_bitrate' | 'failing' | 'no_epg' | 'no_server';
export const ISSUES: readonly IssueFilter[] = ['', 'any', 'frozen', 'no_audio', 'looping', 'damaged_input', 'low_bitrate', 'failing', 'no_epg', 'no_server'];

/** The issue filter; any: a failing source, a frozen, silent or looping picture, or no stream server. */
export function matchesIssue(f: IssueFilter, x: { status: ChannelStatus; quality: QualityFlags; noServer: boolean; noEPG: boolean }): boolean {
  switch (f) {
    case '': return true;
    case 'any': return sourceFailing(x.status) || hasQualityProblem(x.quality) || x.noServer;
    case 'frozen': return x.quality.frozen;
    case 'no_audio': return x.quality.noAudio;
    case 'looping': return x.quality.loops > 0;
    case 'damaged_input': return !!x.quality.input;
    case 'low_bitrate': return x.quality.lowBitrate;
    case 'failing': return sourceFailing(x.status);
    case 'no_epg': return x.noEPG;
    case 'no_server': return x.noServer;
  }
}
