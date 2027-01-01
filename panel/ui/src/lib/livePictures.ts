// Live pictures (GET /api/admin/streams/pictures): which running channels have a small still picture, and how
// old it was when the panel answered. Pure, so scripts/livepictures.test.mjs runs it as is.

export interface LivePictures { on: boolean; pictures: Record<string, { v: number; age: number }> }

/** The picture's address; it changes with the picture. */
export const pictureURL = (id: number, v: number) => `/api/admin/streams/${id}/picture?v=${v}`;

/** A short age for a narrow place: seconds below a minute, then minutes. */
export function shortAge(seconds: number): { key: 'admin.n_seconds' | 'admin.runtime_min'; n: number } {
  const s = Math.max(0, Math.floor(seconds));
  return s < 60 ? { key: 'admin.n_seconds', n: s } : { key: 'admin.runtime_min', n: Math.floor(s / 60) };
}
