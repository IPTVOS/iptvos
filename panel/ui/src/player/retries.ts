/** How often a live channel is picked up again before the player gives up. */
export const MAX_RECONNECTS = 4;
export const MAX_RECOVERIES = 2;
/** Seconds a channel has to play before its earlier interruptions are forgotten. */
export const STEADY = 30;

/**
 * Counts the interruptions of a live channel. Only steady playback forgets
 * them: a channel that starts and breaks again and again ends as an error.
 */
export class Retries {
  private reconnects = 0;
  private recoveries = 0;
  private played = 0;
  private last = -1;

  /** The playback position moved to pos (seconds); jumps are no playback. */
  at(pos: number) {
    const d = pos - this.last;
    this.last = pos;
    if (d <= 0 || d > 2) return;
    this.played += d;
    if (this.played >= STEADY) this.reconnects = this.recoveries = 0;
  }

  /** The stream broke: seconds to wait before the next try, null = give up. */
  reconnect(): number | null {
    this.broke();
    return this.reconnects < MAX_RECONNECTS ? 1.5 * ++this.reconnects : null;
  }

  /** The decoder failed: whether to try to recover it. */
  recover(): boolean {
    this.broke();
    return this.recoveries++ < MAX_RECOVERIES;
  }

  private broke() {
    this.played = 0;
    this.last = -1;
  }
}
