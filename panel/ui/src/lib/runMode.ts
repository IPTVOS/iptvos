import type { ChannelOptions, Stream } from './types';

// A live channel's mode (the panel: store/runmode.go), tested in
// scripts/channelstatus.test.mjs.

export type RunMode = 'live' | 'on_demand' | 'stopped';
export const RUN_MODES: readonly RunMode[] = ['live', 'on_demand', 'stopped'];
/** What a channel does now, where its mode alone does not say it. */
export type RunState = 'running' | 'starting' | 'down' | 'no_connection' | 'agent_old' | 'idle' | 'stopped';

/** Live between two times of the day only. */
export const liveTimes = (o?: Pick<ChannelOptions, 'keep_from' | 'keep_to'>) => (o?.keep_from && o.keep_to ? `${o.keep_from}–${o.keep_to}` : '');

/** Live all day long: it runs now, or something is wrong. */
export const liveNow = (s: Pick<Stream, 'run_mode' | 'run_held' | 'engine_options'>) => s.run_mode === 'live' && (!!s.run_held || !liveTimes(s.engine_options));

/** What the editor's form holds of the mode. */
export interface ModeForm { stopped: boolean; opts: ChannelOptions; /** it records, or is sent to other platforms */ held: boolean }

export function modeOf(f: ModeForm): RunMode {
  if (f.stopped) return 'stopped';
  return f.held || (f.opts.keep_running && !f.opts.direct_stream) ? 'live' : 'on_demand';
}

/** The form after a mode was chosen. A stop keeps the options: starting again finds the mode as it was. */
export function withMode(f: ModeForm, mode: RunMode): { stopped: boolean; opts: ChannelOptions } {
  switch (mode) {
    case 'stopped': return { stopped: true, opts: f.opts };
    case 'live': return { stopped: false, opts: f.held ? f.opts : { ...f.opts, keep_running: true } };
    case 'on_demand': return { stopped: false, opts: { ...f.opts, keep_running: false, keep_from: '', keep_to: '' } };
  }
}
