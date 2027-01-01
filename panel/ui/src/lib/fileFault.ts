import type { FileFault } from './types';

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
