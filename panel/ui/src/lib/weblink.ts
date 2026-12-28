// webLink returns url when it is an http(s) address (payment links come from
// a payment server: never navigate to javascript: or data: URLs), else ''.
export function webLink(url?: string | null): string {
  if (!url) return '';
  try {
    const u = new URL(url);
    return u.protocol === 'https:' || u.protocol === 'http:' ? u.href : '';
  } catch {
    return '';
  }
}
