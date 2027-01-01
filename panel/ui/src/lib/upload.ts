import { api, ApiError } from './api';

/**
 * Cloudflare in front of the panel refuses a large upload with a page of its own, after the
 * browser has sent it. The panel knows whether this session comes through Cloudflare: a file
 * above its limit is refused here first, with the panel's own words. Anything but that refusal
 * (no right to ask, an old core) lets the upload go on.
 */
export async function fitsProxy(size: number): Promise<void> {
  if (size <= 100 << 20) return;
  try {
    await api('GET', `/api/admin/origin/upload?size=${size}`, undefined, { silent401: true });
  } catch (e) {
    if (e instanceof ApiError && e.status === 413) throw e;
  }
}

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
