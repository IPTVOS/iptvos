// Fetch wrapper for the admin API. Authentication is an HttpOnly session
// cookie set by the server (never readable from JavaScript). Every request
// carries X-Requested-With, which the server requires on writes (CSRF).

export class ApiError extends Error {
  status: number;
  code: string;
  /** what else the answer's error carries (a failed server check's points: "checks") */
  detail?: Record<string, unknown>;
  constructor(status: number, code: string, message: string, detail?: Record<string, unknown>) {
    super(message);
    this.status = status;
    this.code = code;
    this.detail = detail;
  }
}

/**
 * The panel did not answer: the connection dropped, or a proxy in front of it gave up (a 5xx without
 * the panel's error). What was asked for may have been done or not.
 */
export const noAnswer = (e: unknown) => !(e instanceof ApiError) || (e.status >= 500 && e.code === 'error');

let currentLang = 'en';
let onUnauthorized: () => void = () => {};

export function configureApi(opts: { lang?: string; onUnauthorized?: () => void }) {
  if (opts.lang) currentLang = opts.lang;
  if (opts.onUnauthorized) onUnauthorized = opts.onUnauthorized;
}

/** Fired after a successful change (POST, PUT, PATCH, DELETE). */
export const ACTIVITY_EVENT = 'iptvos:activity';

export async function api<T>(method: string, path: string, body?: unknown, opts: { silent401?: boolean; altcha?: string | null } = {}): Promise<T> {
  const sep = path.includes('?') ? '&' : '?';
  const res = await fetch(`${path}${sep}lang=${encodeURIComponent(currentLang)}`, {
    method,
    credentials: 'same-origin',
    headers: {
      'X-Requested-With': 'iptvos',
      ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      ...(opts.altcha ? { 'X-Altcha': opts.altcha } : {}), // public forms (components/Altcha)
    },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  // a change made by the person counts as activity for the idle sign-out (lib/idle); the ping itself does not
  if (res.ok && method !== 'GET' && method !== 'HEAD' && !path.endsWith('/touch')) window.dispatchEvent(new Event(ACTIVITY_EVENT));
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    if (res.status === 401 && !opts.silent401) onUnauthorized();
    throw new ApiError(res.status, data?.error?.code ?? 'error', data?.error?.message || res.statusText || `HTTP ${res.status}`, data?.error && typeof data.error === 'object' ? data.error : undefined); // HTTP/2 has no status text
  }
  return data as T;
}

/** Opens the customer area as a customer or line in a new tab ("view as customer", view only). */
export async function openCustomerArea(path: string) {
  const tab = window.open('', '_blank'); // opened now: after the request a pop-up blocker would stop it
  try {
    const r = await api<{ url: string }>('POST', path);
    if (tab) tab.location.href = r.url; else window.location.assign(r.url);
  } catch (e) {
    tab?.close();
    throw e;
  }
}
