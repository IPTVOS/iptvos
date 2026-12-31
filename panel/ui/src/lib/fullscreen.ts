type AppleVideo = HTMLVideoElement & { webkitEnterFullscreen?: () => void };

/**
 * Full screen for a player, or back out of it. Safari on the iPhone has no full screen for a page's
 * elements, only for the video itself (with the system's own controls).
 */
export function toggleFullscreen(box: HTMLElement | null, video: HTMLVideoElement | null, doc: Pick<Document, 'fullscreenElement' | 'exitFullscreen'> = document): void {
  if (doc.fullscreenElement) { doc.exitFullscreen().catch(() => { /* already out */ }); return; }
  if (box && typeof box.requestFullscreen === 'function') { box.requestFullscreen().catch(() => { /* refused by the browser */ }); return; }
  try { (video as AppleVideo | null)?.webkitEnterFullscreen?.(); } catch { /* nothing loaded yet */ }
}
