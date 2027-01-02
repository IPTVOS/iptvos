import { useEffect, useState } from 'react';
import type { ExtSub } from './api';

const sameOrigin = (u: string) => { try { return new URL(u, location.href).origin === location.origin; } catch { return false; } };

/** A subtitle added to the title with the address a <track> can read it from. */
export type ExtTrack = ExtSub & { src: string };

/**
 * The addresses the film's <track> elements read the title's added subtitles
 * from. A browser reads a track from another origin only when the video
 * itself is asked for in CORS mode, which a stream server need not allow. So
 * a subtitle at another origin (the player on one address, the panel's API on
 * another) is fetched here, which the API allows every origin, and handed to
 * the track as a blob: the video request stays as it is.
 */
export function useExtTracks(list: ExtSub[] | undefined, on: boolean): ExtTrack[] {
  const [blobs, setBlobs] = useState<Record<number, string>>({});
  const key = on ? (list ?? []).map((x) => `${x.id} ${x.url}`).join('\n') : '';
  useEffect(() => {
    const far = on ? (list ?? []).filter((x) => x.url && !sameOrigin(x.url)) : [];
    if (far.length === 0) { setBlobs({}); return; }
    const made: string[] = [];
    const stop = new AbortController();
    setBlobs({});
    for (const x of far) {
      fetch(x.url!, { signal: stop.signal })
        .then((r) => (r.ok ? r.text() : Promise.reject(new Error(String(r.status)))))
        .then((text) => {
          if (stop.signal.aborted) return;
          const u = URL.createObjectURL(new Blob([text], { type: 'text/vtt' }));
          made.push(u);
          setBlobs((b) => ({ ...b, [x.id]: u }));
        })
        .catch(() => { /* the film plays without this one */ });
    }
    return () => { stop.abort(); for (const u of made) URL.revokeObjectURL(u); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  if (!on) return [];
  return (list ?? []).flatMap((x) => {
    const src = x.url && sameOrigin(x.url) ? x.url : blobs[x.id];
    return src ? [{ ...x, src }] : [];
  });
}
