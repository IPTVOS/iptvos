import type Hls from 'hls.js';

/**
 * Measures the real stream bitrate: bytes of the loaded segments / parts
 * divided by their media duration, per track type (video + audio), over the
 * last 30 pieces. hls.bandwidthEstimate is the download speed of the network
 * instead (on a LAN often hundreds of Mbit/s) and says nothing about the stream.
 */
export function trackBitrate(hls: Hls, HlsCtor: typeof Hls): () => number {
  const win: Record<string, { bytes: number; dur: number }[]> = {};
  hls.on(HlsCtor.Events.FRAG_LOADED, (_, data) => {
    const piece = data.part ?? data.frag;
    const bytes = piece.stats.loaded;
    if (!bytes || !piece.duration) return;
    const list = (win[data.frag.type] ??= []);
    list.push({ bytes, dur: piece.duration });
    if (list.length > 30) list.shift();
  });
  return () => {
    let bps = 0;
    for (const list of Object.values(win)) {
      const dur = list.reduce((a, x) => a + x.dur, 0);
      if (dur > 0) bps += (list.reduce((a, x) => a + x.bytes, 0) * 8) / dur;
    }
    return Math.round(bps / 1000);
  };
}
