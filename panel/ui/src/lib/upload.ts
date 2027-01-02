import { api } from './api';

/** What the panel says about a file of some size behind Cloudflare. */
export interface ProxyLimit { warn: boolean; limit_mb?: number; known?: boolean }

type Asker = (limit: ProxyLimit, size: number) => Promise<boolean>;
let asker: Asker | null = null;
/** The dialog that asks before a file Cloudflare is likely to refuse is sent (UploadGuard). */
export function setUploadAsker(a: Asker | null) { asker = a; }

/** Thrown when the person decides not to send the file. */
export class UploadCancelled extends Error {}

/**
 * Cloudflare in front of the panel refuses a large upload with a page of its own, after the
 * browser has sent it. The panel knows whether this session comes through Cloudflare and, with
 * the API token, the zone's limit: above it the person is warned first and may send anyway.
 * Anything but that answer (no right to ask, an old core) lets the upload go on.
 */
export async function fitsProxy(size: number): Promise<void> {
  if (size <= 100 << 20) return; // Cloudflare's smallest limit
  let limit: ProxyLimit;
  try {
    limit = await api<ProxyLimit>('GET', `/api/admin/origin/upload?size=${size}`, undefined, { silent401: true });
  } catch { return; }
  if (!limit?.warn || !asker) return;
  if (!(await asker(limit, size))) throw new UploadCancelled(cancelled);
}
let cancelled = '';
/** The words shown where an upload's error would be, when the person did not send the file. */
export function setUploadCancelledText(text: string) { cancelled = text; }

/** Sends a file as the request body with progress (fetch has no upload progress). */
export async function uploadFile<T = unknown>(path: string, file: File, onProgress?: (sent: number) => void): Promise<T> {
  await fitsProxy(file.size);
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', path);
    xhr.withCredentials = true;
    xhr.setRequestHeader('X-Requested-With', 'iptvos');
    xhr.upload.onprogress = (e) => onProgress?.(e.loaded);
    xhr.onload = () => {
      let body = null;
      try { body = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
      if (xhr.status >= 200 && xhr.status < 300) { resolve(body as T); return; }
      reject(new Error(body?.error?.message || xhr.statusText || `HTTP ${xhr.status}`));
    };
    xhr.onerror = () => reject(new Error('network error'));
    xhr.send(file);
  });
}
