// Every page of the manual in every language, and the head tags that tie them
// together for search engines and link previews: canonical, hreflang and Open
// Graph, and the same alternates in the sitemap. The chapter slugs differ per
// language, so the translations come from this one map; a page that is missing
// here fails the build.
import type { HeadConfig } from 'vitepress'

export const SITE = 'https://docs.iptv-os.com'

/** The manual's languages; English is served at the site root, the others under /<lang>/. */
export const LANGS = ['en', 'de', 'tr', 'fr', 'es'] as const
export type Lang = (typeof LANGS)[number]

/**
 * English slug → its slug in each language it is translated into; '' is the
 * start page. German has every chapter; Turkish, French and Spanish have the
 * start page and Getting started, their sidebars link the other chapters in
 * English.
 */
export const pages: Record<string, Partial<Record<Exclude<Lang, 'en'>, string>>> = {
  '': { de: '', tr: '', fr: '', es: '' },
  'getting-started': { de: 'erste-schritte', tr: 'baslarken', fr: 'premiers-pas', es: 'primeros-pasos' },
  'installation': { de: 'installation' },
  'live-streams': { de: 'live-streams' },
  'own-encoder': { de: 'eigener-encoder' },
  'import-and-providers': { de: 'import-und-provider' },
  'xui-migration': { de: 'umzug-von-xui' },
  'epg-and-logos': { de: 'epg-und-logos' },
  'bouquets-and-categories': { de: 'bouquets-und-kategorien' },
  'vod-and-custom-channels': { de: 'vod-und-eigene-kanaele' },
  'library': { de: 'bibliothek' },
  'lines': { de: 'lines' },
  'packages': { de: 'pakete' },
  'resellers-and-credits': { de: 'reseller-und-credits' },
  'shop-and-payments': { de: 'shop-und-zahlungen' },
  'api-and-whmcs': { de: 'api-und-whmcs' },
  'mass-edit-and-tools': { de: 'massenbearbeitung-und-werkzeuge' },
  'dashboard-and-statistics': { de: 'dashboard-und-statistiken' },
  'servers': { de: 'server' },
  'incidents-and-restream': { de: 'vorfaelle-und-restream' },
  'events-and-logs': { de: 'ereignisse-und-logs' },
  'status-page': { de: 'statusseite' },
  'tickets-and-reports': { de: 'tickets-und-meldungen' },
  'settings': { de: 'einstellungen' },
  'security': { de: 'sicherheit' },
  'team-and-account': { de: 'team-und-konto' },
  'backups-and-updates': { de: 'backups-und-updates' },
  'moving-main': { de: 'main-umziehen' },
  'server-commands': { de: 'server-befehle' },
  'reseller-panel': { de: 'reseller-panel' },
}

const toEn: Record<string, Record<string, string>> = {}
for (const [en, t] of Object.entries(pages)) {
  for (const [lang, slug] of Object.entries(t)) (toEn[lang] ??= {})[slug] = en
}

const ogLocale: Record<Lang, string> = { en: 'en_US', de: 'de_DE', tr: 'tr_TR', fr: 'fr_FR', es: 'es_ES' }

/** The page's language and slug; relativePath as VitePress gives it ("lines.md", "en/lines.md", "tr/index.md"). */
export function pageOf(relativePath: string): { lang: Lang; slug: string } {
  const m = relativePath.match(/^([a-z]{2})\//)
  const lang = (m && (LANGS as readonly string[]).includes(m[1]) ? m[1] : 'en') as Lang
  const slug = relativePath.replace(/^[a-z]{2}\//, '').replace(/\.md$/, '').replace(/(^|\/)index$/, '')
  return { lang, slug }
}

// The addresses as the server answers them with 200: clean URLs, the start
// pages with a trailing slash.
const urlOf = (lang: Lang, slug: string) => `${SITE}/${lang === 'en' ? '' : `${lang}/`}${slug}`

/** The page in every language it exists in, English first; relativePath as for pageOf. */
export function versionsOf(relativePath: string): { lang: Lang; en: string; urls: [Lang, string][] } {
  const { lang, slug } = pageOf(relativePath)
  const en = lang === 'en' ? slug : toEn[lang]?.[slug]
  if (en === undefined || !(en in pages)) {
    throw new Error(`${relativePath}: not in the page map of .vitepress/theme/pages.ts`)
  }
  const urls: [Lang, string][] = [['en', urlOf('en', en)]]
  for (const l of LANGS) {
    const s = l === 'en' ? undefined : pages[en][l]
    if (s !== undefined) urls.push([l, urlOf(l, s)])
  }
  return { lang, en, urls }
}

/** The head tags of a page. */
export function seoHead(relativePath: string, title: string, description: string): HeadConfig[] {
  if (pageOf(relativePath).slug === '404') return []
  const { lang, en, urls } = versionsOf(relativePath)
  const url = urls.find(([l]) => l === lang)![1]
  const image = `${SITE}/${lang === 'de' ? 'og-de.png' : 'og.png'}`
  return [
    ['link', { rel: 'canonical', href: url }],
    ...urls.map(([l, href]): HeadConfig => ['link', { rel: 'alternate', hreflang: l, href }]),
    ['link', { rel: 'alternate', hreflang: 'x-default', href: urls[0][1] }],
    ['meta', { property: 'og:type', content: en === '' ? 'website' : 'article' }],
    ['meta', { property: 'og:site_name', content: 'IPTV OS' }],
    ['meta', { property: 'og:locale', content: ogLocale[lang] }],
    ['meta', { property: 'og:title', content: title }],
    ['meta', { property: 'og:description', content: description }],
    ['meta', { property: 'og:url', content: url }],
    ['meta', { property: 'og:image', content: image }],
    ['meta', { property: 'og:image:width', content: '1200' }],
    ['meta', { property: 'og:image:height', content: '630' }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
  ]
}
