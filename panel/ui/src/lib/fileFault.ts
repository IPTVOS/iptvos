import type { FileFault, VODFile } from './types';

/** Seconds as h:mm:ss. */
function clock(s: number): string {
  const n = Math.max(0, Math.round(s));
  return `${Math.floor(n / 3600)}:${String(Math.floor(n / 60) % 60).padStart(2, '0')}:${String(n % 60).padStart(2, '0')}`;
}

/** What is wrong with a file, in words. A short file's detail is "<seconds it plays>/<seconds its source stated>". */
export function faultText(fault: FileFault, detail: string | undefined, t: (k: string, a?: Record<string, string | number>) => string): string {
  const [got, want] = (detail ?? '').split('/').map(Number);
  if (fault === 'short') return t('admin.vf_short', { got: got ? clock(got) : '?', want: want ? clock(want) : '?' });
  return t(`admin.vf_${fault}`);
}

/** A file its server checks again: `was` what it said before, `until` when to stop looking for another answer. */
export interface FaultWatch { id: number; was: string; until: number }

type Checked = Pick<VODFile, 'engine_id' | 'fault' | 'fault_detail' | 'fault_at'>;
const verdict = (f: Checked) => [f.fault, f.fault_detail, f.fault_at].join('|');

/** Two minutes: the check, the server's next report and the panel's next look at it. */
export const faultWatch = (f: Checked, now = Date.now()): FaultWatch => ({ id: f.engine_id ?? 0, was: verdict(f), until: now + 120_000 });

/** The checks whose file still says what it said before; a deleted file has no answer to wait for. */
export const unanswered = (watch: FaultWatch[], files: Checked[]) =>
  watch.filter((w) => { const f = files.find((x) => x.engine_id === w.id); return !!f && verdict(f) === w.was; });
