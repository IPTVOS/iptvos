// Campaign tags on every link from the manual to iptv-os.com. The site keeps
// utm_* of the first page for the session (ui/src/lib/track.ts) and
// sends them with the sign-up, so the vendor statistics count sign-ups and
// orders that came from the manual. utm_campaign is the page (chapter slug,
// "home" for the start pages), utm_term the place on it.
import { pageOf } from './pages'

export type Placement = 'nav' | 'hero' | 'chapter-cta' | 'home-band' | 'footer' | 'content'

const SITE_HOST = /^https:\/\/(www\.)?iptv-os\.com(\/|$|[?#])/

/** The page's slot: "lines.md", "en/lines.md" and "de/lines.md" give "lines", the start pages "home". */
export function slotOf(relativePath: string): string {
  return pageOf(relativePath).slug || 'home'
}

/** The link with the manual's tags when it goes to iptv-os.com, any other link as it is. */
export function tagged(href: string, campaign: string, term: Placement): string {
  if (!SITE_HOST.test(href)) return href
  const url = new URL(href)
  url.searchParams.set('utm_source', 'docs')
  url.searchParams.set('utm_medium', 'manual')
  url.searchParams.set('utm_campaign', campaign)
  url.searchParams.set('utm_term', term)
  return url.toString()
}
