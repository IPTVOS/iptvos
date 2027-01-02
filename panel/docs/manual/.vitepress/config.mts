import { defineConfig } from 'vitepress'
import { cta } from './theme/cta'
import { slotOf, tagged } from './theme/utm'
import { seoHead, versionsOf } from './theme/pages'
import { locales, searchLocales } from './locales'

// The footer shows on the start pages (the chapters have the sidebar instead).
const footer = (c: typeof cta.en) =>
  c.footer.replace('{site}', `<a href="${tagged(c.site, 'home', 'footer')}">IPTV OS</a>`) +
  ` · <a href="${tagged(c.changelog, 'home', 'footer')}">${c.changelogLabel}</a>` +
  ` · <a href="${tagged(c.discord, 'home', 'footer')}">${c.discordLabel}</a>`

// The manual lives in en/ and de/, with the start page and Getting started also
// in tr/, fr/ and es/ (locales.ts). English is served at the site root, the
// others under /<lang>/. Chapter slugs differ per language, so the language
// switcher goes to the other language's start page instead of guessing a path.

export default defineConfig({
  title: 'IPTV OS 2.0',
  cleanUrls: true,
  lastUpdated: false,
  srcExclude: ['README.md', 'node_modules/**'],
  sitemap: {
    hostname: 'https://docs.iptv-os.com',
    // every address with its other languages, from the same map as hreflang
    transformItems: (items) =>
      items.map((item) => {
        const { urls } = versionsOf(item.url.replace(/\/$/, '/index').replace(/^$/, 'index') + '.md')
        return { url: item.url, lastmod: item.lastmod, links: [...urls, ['x-default', urls[0][1]]].map(([lang, url]) => ({ lang, url })) }
      }),
  },
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/favicon.svg' }],
    ['meta', { name: 'theme-color', content: '#0b1220' }],
  ],
  rewrites: {
    'en/:rest*': ':rest*',
  },

  // links to iptv-os.com get the manual's campaign tags (theme/utm.ts): the
  // hero buttons of the start pages here, links in the chapters' text below
  transformPageData(pageData) {
    for (const action of pageData.frontmatter.hero?.actions ?? []) {
      action.link = tagged(action.link, slotOf(pageData.relativePath), 'hero')
    }
  },
  // canonical, hreflang between the languages and the link preview
  // (theme/pages.ts); the description comes from the page's frontmatter
  transformHead({ pageData, title, description }) {
    return seoHead(pageData.relativePath, title, description)
  },
  markdown: {
    config(md) {
      md.core.ruler.push('site-utm', (state) => {
        const slot = slotOf(state.env.relativePath ?? '')
        for (const block of state.tokens) {
          for (const token of block.children ?? []) {
            const href = token.type === 'link_open' && token.attrGet('href')
            if (href) token.attrSet('href', tagged(href, slot, 'content'))
          }
        }
      })
    },
  },

  locales: {
    root: {
      label: 'English',
      lang: 'en',
      description: 'Manual for the IPTV OS panel',
      themeConfig: {
        nav: [
          { text: 'Manual', link: '/' },
          { component: 'NavSite' },
        ],
        sidebar: [
          {
            text: 'Getting started',
            items: [
              { text: 'Installation', link: '/installation' },
              { text: 'Getting started', link: '/getting-started' },
            ],
          },
          {
            text: 'Streams',
            items: [
              { text: 'Live Streams', link: '/live-streams' },
              { text: 'Own encoder', link: '/own-encoder' },
              { text: 'M3U import & providers', link: '/import-and-providers' },
              { text: 'Moving from XUI.one (BETA)', link: '/xui-migration' },
              { text: 'EPG & logos', link: '/epg-and-logos' },
              { text: 'Bouquets & Categories', link: '/bouquets-and-categories' },
              { text: 'VOD & custom channels', link: '/vod-and-custom-channels' },
            ],
          },
          {
            text: 'Library (BETA)',
            items: [
              { text: 'Movies & series', link: '/library' },
            ],
          },
          {
            text: 'Customers & sales',
            items: [
              { text: 'Lines', link: '/lines' },
              { text: 'Packages', link: '/packages' },
              { text: 'Resellers & credits', link: '/resellers-and-credits' },
              { text: 'Shop, payments & newsletter', link: '/shop-and-payments' },
              { text: 'API & WHMCS', link: '/api-and-whmcs' },
              { text: 'Mass edit & tools', link: '/mass-edit-and-tools' },
            ],
          },
          {
            text: 'Monitor',
            items: [
              { text: 'Dashboard & statistics', link: '/dashboard-and-statistics' },
              { text: 'Servers', link: '/servers' },
              { text: 'Incidents & restream', link: '/incidents-and-restream' },
              { text: 'Events, alerts & logs', link: '/events-and-logs' },
              { text: 'Status page & maintenance', link: '/status-page' },
            ],
          },
          {
            text: 'Support',
            items: [
              { text: 'Tickets & problem reports', link: '/tickets-and-reports' },
            ],
          },
          {
            text: 'Settings',
            items: [
              { text: 'Settings', link: '/settings' },
              { text: 'Security', link: '/security' },
              { text: 'Team & account', link: '/team-and-account' },
              { text: 'Backups & updates', link: '/backups-and-updates' },
              { text: 'Moving Main to another server', link: '/moving-main' },
              { text: 'The iptvos command', link: '/server-commands' },
            ],
          },
          {
            text: 'For resellers',
            items: [
              { text: 'The reseller panel', link: '/reseller-panel' },
            ],
          },
        ],
        outline: { level: [2, 3], label: 'On this page' },
        footer: {
          message: footer(cta.en),
        },
      },
    },
    de: {
      label: 'Deutsch',
      lang: 'de',
      link: '/de/',
      description: 'Handbuch für das IPTV OS Panel',
      themeConfig: {
        nav: [
          { text: 'Handbuch', link: '/de/' },
          { component: 'NavSite' },
        ],
        sidebar: [
          {
            text: 'Erste Schritte',
            items: [
              { text: 'Installation', link: '/de/installation' },
              { text: 'Erste Schritte', link: '/de/erste-schritte' },
            ],
          },
          {
            text: 'Streams',
            items: [
              { text: 'Live-Streams', link: '/de/live-streams' },
              { text: 'Eigener Encoder', link: '/de/eigener-encoder' },
              { text: 'M3U-Import & Provider', link: '/de/import-und-provider' },
              { text: 'Umzug von XUI.one (BETA)', link: '/de/umzug-von-xui' },
              { text: 'EPG & Logos', link: '/de/epg-und-logos' },
              { text: 'Bouquets & Kategorien', link: '/de/bouquets-und-kategorien' },
              { text: 'VOD & eigene Kanäle', link: '/de/vod-und-eigene-kanaele' },
            ],
          },
          {
            text: 'Bibliothek (BETA)',
            items: [
              { text: 'Filme & Serien', link: '/de/bibliothek' },
            ],
          },
          {
            text: 'Kunden & Verkauf',
            items: [
              { text: 'Lines', link: '/de/lines' },
              { text: 'Pakete', link: '/de/pakete' },
              { text: 'Reseller & Credits', link: '/de/reseller-und-credits' },
              { text: 'Shop, Zahlungen & Newsletter', link: '/de/shop-und-zahlungen' },
              { text: 'API & WHMCS', link: '/de/api-und-whmcs' },
              { text: 'Massenbearbeitung & Werkzeuge', link: '/de/massenbearbeitung-und-werkzeuge' },
            ],
          },
          {
            text: 'Überwachung',
            items: [
              { text: 'Dashboard & Statistiken', link: '/de/dashboard-und-statistiken' },
              { text: 'Server', link: '/de/server' },
              { text: 'Vorfälle & Restream', link: '/de/vorfaelle-und-restream' },
              { text: 'Ereignisse, Alarme & Logs', link: '/de/ereignisse-und-logs' },
              { text: 'Statusseite & Wartung', link: '/de/statusseite' },
            ],
          },
          {
            text: 'Support',
            items: [
              { text: 'Tickets & Problemmeldungen', link: '/de/tickets-und-meldungen' },
            ],
          },
          {
            text: 'Einstellungen',
            items: [
              { text: 'Einstellungen', link: '/de/einstellungen' },
              { text: 'Sicherheit', link: '/de/sicherheit' },
              { text: 'Team & Konto', link: '/de/team-und-konto' },
              { text: 'Backups & Updates', link: '/de/backups-und-updates' },
              { text: 'Main umziehen', link: '/de/main-umziehen' },
              { text: 'Der Befehl iptvos', link: '/de/server-befehle' },
            ],
          },
          {
            text: 'Für Reseller',
            items: [
              { text: 'Das Reseller-Panel', link: '/de/reseller-panel' },
            ],
          },
        ],
        outline: { level: [2, 3], label: 'Auf dieser Seite' },
        footer: {
          message: footer(cta.de),
        },
        docFooter: { prev: 'Zurück', next: 'Weiter' },
        langMenuLabel: 'Sprache',
        returnToTopLabel: 'Nach oben',
        sidebarMenuLabel: 'Menü',
        darkModeSwitchLabel: 'Darstellung',
        lightModeSwitchTitle: 'Helles Design',
        darkModeSwitchTitle: 'Dunkles Design',
        notFound: {
          title: 'Seite nicht gefunden',
          quote: 'Diese Seite gibt es nicht (mehr).',
          linkText: 'Zur Startseite',
        },
      },
    },
    ...locales((lang) => footer(cta[lang])),
  },

  themeConfig: {
    i18nRouting: false,
    logo: { light: '/logo.svg', dark: '/logo-dark.svg', alt: '' },
    search: {
      provider: 'local',
      options: {
        locales: {
          de: {
            translations: {
              button: { buttonText: 'Suchen', buttonAriaLabel: 'Suchen' },
              modal: {
                displayDetails: 'Details anzeigen',
                resetButtonTitle: 'Suche zurücksetzen',
                backButtonTitle: 'Suche schließen',
                noResultsText: 'Keine Treffer für',
                footer: {
                  selectText: 'auswählen',
                  navigateText: 'navigieren',
                  closeText: 'schließen',
                },
              },
            },
          },
          ...searchLocales,
        },
      },
    },
  },
})
