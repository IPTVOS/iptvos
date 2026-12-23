/** The channel preview's two ways of playing a live channel (pages/StreamPreview). */
export type PreviewMode = 'stable' | 'low';

/**
 * The hls.js options of a mode (the playlist's own retry policy is added by the player). Both keep
 * lowLatencyMode: without it hls.js stops loading after the gap segments a just-started on-demand channel
 * begins with. stable moves the target from the server's part hold-back (~1 s) to liveSyncDuration.
 */
export function hlsOptions(mode: PreviewMode) {
  return mode === 'low'
    ? { lowLatencyMode: true }
    : { lowLatencyMode: true, liveSyncDuration: 6, liveMaxLatencyDuration: 20, maxBufferLength: 30, backBufferLength: 30 };
}

/**
 * Seconds playable from where playback is or will start: the range holding currentTime, else the first
 * range after it (a live start sits inside a range, not at 0). A hole ends it: later ranges do not count.
 */
export function bufferedAhead(v: Pick<HTMLMediaElement, 'buffered' | 'currentTime'>): number {
  const t = v.currentTime;
  for (let i = 0; i < v.buffered.length; i++) {
    const end = v.buffered.end(i);
    if (end <= t) continue;
    return end - Math.max(t, v.buffered.start(i));
  }
  return 0;
}
