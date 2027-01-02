import type Hls from 'hls.js';

// The qualities of a live channel in hls.js, for the quality menu of both
// players (the customers' player and the panel's preview).

/** A quality the viewer can choose; height 0 is "Automatic". */
export type Height = number;

/** The heights a channel has, highest first; [] when there is nothing to choose. */
export function heightsOf(levels: { height: number }[]): Height[] {
  const all = [...new Set(levels.map((l) => l.height).filter((h) => h > 0))].sort((a, b) => b - a);
  return all.length > 1 ? all : [];
}

/** The level for a chosen height: the highest that is not above it, else the lowest; -1: automatic. */
export function levelFor(levels: { height: number }[], height: Height): number {
  if (!height) return -1;
  let best = -1;
  levels.forEach((l, i) => {
    if (l.height <= 0) return;
    if (best < 0) { best = i; return; }
    const b = levels[best].height;
    if (l.height <= height ? b > height || l.height > b : b > height && l.height < b) best = i;
  });
  return best;
}

/** Gives hls the chosen height from the next segment on, without a break in the picture. */
export function choose(hls: Hls, height: Height) {
  const n = levelFor(hls.levels, height);
  // setting it drops what is loaded ahead, so only for a change
  if (n < 0 ? !hls.autoLevelEnabled : hls.autoLevelEnabled || hls.nextLevel !== n) hls.nextLevel = n;
}

// What the line carried last: the next channel begins with the quality that
// fits it, not with the lowest one.
let carried = 0;
export const startEstimate = () => (carried > 0 ? { abrEwmaDefaultEstimate: carried } : {});
export function keepEstimate(hls: Hls) {
  const n = hls.bandwidthEstimate;
  if (Number.isFinite(n) && n > 0) carried = Math.round(n);
}
