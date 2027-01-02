// Turkish, French and Spanish: the start page and Getting started are
// translated, the sidebar links the other chapters in English (marked "EN").
// Menu and button names follow the panel (internal/i18n/locales).
import type { DefaultTheme, LocaleConfig } from 'vitepress'
import { pages } from './theme/pages'

type Lang = 'tr' | 'fr' | 'es'

// the sidebar groups of the English manual and their chapters (English slugs)
const groups: { key: string; items: string[] }[] = [
  { key: 'streams', items: ['live-streams', 'own-encoder', 'import-and-providers', 'xui-migration', 'epg-and-logos', 'bouquets-and-categories', 'vod-and-custom-channels'] },
  { key: 'library', items: ['library'] },
  { key: 'sales', items: ['lines', 'packages', 'resellers-and-credits', 'shop-and-payments', 'api-and-whmcs', 'mass-edit-and-tools'] },
  { key: 'monitor', items: ['dashboard-and-statistics', 'servers', 'incidents-and-restream'] },
  { key: 'support', items: ['tickets-and-reports'] },
  { key: 'settings', items: ['settings', 'security', 'team-and-account', 'backups-and-updates', 'moving-main'] },
  { key: 'resellers', items: ['reseller-panel'] },
]

const t = {
  tr: {
    label: 'Türkçe',
    description: 'IPTV OS paneli için kullanım kılavuzu',
    manual: 'Kılavuz',
    gettingStarted: 'Başlarken',
    groups: {
      streams: 'Yayınlar',
      library: 'Kütüphane (BETA)',
      sales: 'Müşteriler ve satış',
      monitor: 'İzleme',
      support: 'Destek',
      settings: 'Ayarlar',
      resellers: 'Bayiler için',
    },
    chapters: {
      'installation': 'Kurulum',
      'live-streams': 'Canlı yayınlar',
      'own-encoder': 'Kendi kodlayıcım',
      'import-and-providers': 'M3U içe aktarma ve sağlayıcılar',
      'xui-migration': "XUI.one'dan geçiş (BETA)",
      'epg-and-logos': 'EPG ve logolar',
      'bouquets-and-categories': "Bouquet'ler ve kategoriler",
      'vod-and-custom-channels': 'VOD ve oluşturulan kanallar',
      'library': 'Filmler ve diziler',
      'lines': 'Hatlar',
      'packages': 'Paketler',
      'resellers-and-credits': 'Bayiler ve krediler',
      'shop-and-payments': 'Mağaza, ödemeler ve bülten',
      'api-and-whmcs': 'API ve WHMCS',
      'mass-edit-and-tools': 'Toplu düzenleme ve araçlar',
      'dashboard-and-statistics': 'Genel bakış ve istatistikler',
      'servers': 'Sunucular',
      'incidents-and-restream': 'Olaylar ve restream',
      'tickets-and-reports': 'Destek talepleri ve sorun bildirimleri',
      'settings': 'Ayarlar',
      'security': 'Güvenlik',
      'team-and-account': 'Ekip ve hesap',
      'backups-and-updates': 'Yedekler ve güncellemeler',
      'moving-main': "Main'i başka sunucuya taşıma",
      'reseller-panel': 'Bayi paneli',
    },
    inEnglish: 'İngilizce',
    theme: {
      outline: { level: [2, 3], label: 'Bu sayfada' },
      docFooter: { prev: 'Önceki', next: 'Sonraki' },
      langMenuLabel: 'Dil',
      returnToTopLabel: 'Başa dön',
      sidebarMenuLabel: 'Menü',
      darkModeSwitchLabel: 'Görünüm',
      lightModeSwitchTitle: 'Açık temaya geç',
      darkModeSwitchTitle: 'Koyu temaya geç',
      notFound: {
        title: 'Sayfa bulunamadı',
        quote: 'Bu sayfa yok (artık).',
        linkText: 'Ana sayfaya',
      },
    },
    search: {
      button: { buttonText: 'Ara', buttonAriaLabel: 'Ara' },
      modal: {
        displayDetails: 'Ayrıntıları göster',
        resetButtonTitle: 'Aramayı sıfırla',
        backButtonTitle: 'Aramayı kapat',
        noResultsText: 'Sonuç bulunamadı:',
        footer: { selectText: 'seç', navigateText: 'gezin', closeText: 'kapat' },
      },
    },
  },
  fr: {
    label: 'Français',
    description: 'Le manuel du panel IPTV OS',
    manual: 'Manuel',
    gettingStarted: 'Premiers pas',
    groups: {
      streams: 'Flux',
      library: 'Bibliothèque (BETA)',
      sales: 'Clients et ventes',
      monitor: 'Supervision',
      support: 'Support',
      settings: 'Paramètres',
      resellers: 'Pour les revendeurs',
    },
    chapters: {
      'installation': 'Installation',
      'live-streams': 'Flux en direct',
      'own-encoder': 'Encodeur propre',
      'import-and-providers': 'Import M3U et fournisseurs',
      'xui-migration': 'Migrer depuis XUI.one (BETA)',
      'epg-and-logos': 'EPG et logos',
      'bouquets-and-categories': 'Bouquets et catégories',
      'vod-and-custom-channels': 'VOD et chaînes créées',
      'library': 'Films et séries',
      'lines': 'Lignes',
      'packages': 'Forfaits',
      'resellers-and-credits': 'Revendeurs et crédits',
      'shop-and-payments': 'Boutique, paiements et newsletter',
      'api-and-whmcs': 'API et WHMCS',
      'mass-edit-and-tools': 'Modification en masse et outils',
      'dashboard-and-statistics': 'Tableau de bord et statistiques',
      'servers': 'Serveurs',
      'incidents-and-restream': 'Incidents et restream',
      'tickets-and-reports': 'Tickets et signalements',
      'settings': 'Paramètres',
      'security': 'Sécurité',
      'team-and-account': 'Équipe et compte',
      'backups-and-updates': 'Sauvegardes et mises à jour',
      'moving-main': 'Déménager Main sur un autre serveur',
      'reseller-panel': 'Le panel revendeur',
    },
    inEnglish: 'en anglais',
    theme: {
      outline: { level: [2, 3], label: 'Sur cette page' },
      docFooter: { prev: 'Précédent', next: 'Suivant' },
      langMenuLabel: 'Langue',
      returnToTopLabel: 'Retour en haut',
      sidebarMenuLabel: 'Menu',
      darkModeSwitchLabel: 'Apparence',
      lightModeSwitchTitle: 'Thème clair',
      darkModeSwitchTitle: 'Thème sombre',
      notFound: {
        title: 'Page introuvable',
        quote: "Cette page n'existe pas (ou plus).",
        linkText: "Vers l'accueil",
      },
    },
    search: {
      button: { buttonText: 'Rechercher', buttonAriaLabel: 'Rechercher' },
      modal: {
        displayDetails: 'Afficher les détails',
        resetButtonTitle: 'Effacer la recherche',
        backButtonTitle: 'Fermer la recherche',
        noResultsText: 'Aucun résultat pour',
        footer: { selectText: 'choisir', navigateText: 'naviguer', closeText: 'fermer' },
      },
    },
  },
  es: {
    label: 'Español',
    description: 'El manual del panel IPTV OS',
    manual: 'Manual',
    gettingStarted: 'Primeros pasos',
    groups: {
      streams: 'Streams',
      library: 'Biblioteca (BETA)',
      sales: 'Clientes y ventas',
      monitor: 'Supervisión',
      support: 'Soporte',
      settings: 'Ajustes',
      resellers: 'Para revendedores',
    },
    chapters: {
      'installation': 'Instalación',
      'live-streams': 'Streams en directo',
      'own-encoder': 'Codificador propio',
      'import-and-providers': 'Importación M3U y proveedores',
      'xui-migration': 'Migrar desde XUI.one (BETA)',
      'epg-and-logos': 'EPG y logotipos',
      'bouquets-and-categories': 'Bouquets y categorías',
      'vod-and-custom-channels': 'VOD y canales creados',
      'library': 'Películas y series',
      'lines': 'Líneas',
      'packages': 'Paquetes',
      'resellers-and-credits': 'Revendedores y créditos',
      'shop-and-payments': 'Tienda, pagos y boletín',
      'api-and-whmcs': 'API y WHMCS',
      'mass-edit-and-tools': 'Edición masiva y herramientas',
      'dashboard-and-statistics': 'Panel y estadísticas',
      'servers': 'Servidores',
      'incidents-and-restream': 'Incidentes y restream',
      'tickets-and-reports': 'Tickets e informes de problemas',
      'settings': 'Ajustes',
      'security': 'Seguridad',
      'team-and-account': 'Equipo y cuenta',
      'backups-and-updates': 'Copias y actualizaciones',
      'moving-main': 'Trasladar Main a otro servidor',
      'reseller-panel': 'El panel de revendedores',
    },
    inEnglish: 'en inglés',
    theme: {
      outline: { level: [2, 3], label: 'En esta página' },
      docFooter: { prev: 'Anterior', next: 'Siguiente' },
      langMenuLabel: 'Idioma',
      returnToTopLabel: 'Volver arriba',
      sidebarMenuLabel: 'Menú',
      darkModeSwitchLabel: 'Apariencia',
      lightModeSwitchTitle: 'Tema claro',
      darkModeSwitchTitle: 'Tema oscuro',
      notFound: {
        title: 'Página no encontrada',
        quote: 'Esta página no existe (o ya no existe).',
        linkText: 'Ir al inicio',
      },
    },
    search: {
      button: { buttonText: 'Buscar', buttonAriaLabel: 'Buscar' },
      modal: {
        displayDetails: 'Mostrar detalles',
        resetButtonTitle: 'Borrar la búsqueda',
        backButtonTitle: 'Cerrar la búsqueda',
        noResultsText: 'Sin resultados para',
        footer: { selectText: 'elegir', navigateText: 'navegar', closeText: 'cerrar' },
      },
    },
  },
} satisfies Record<Lang, unknown>

/** The chapters in English, with the language's title and an "EN" mark. */
function sidebar(lang: Lang): DefaultTheme.SidebarItem[] {
  const l = t[lang]
  return [
    {
      text: l.gettingStarted,
      items: [
        { text: `${l.chapters.installation} <span class="lang-en" title="${l.inEnglish}">EN</span>`, link: '/installation' },
        { text: l.gettingStarted, link: `/${lang}/${pages['getting-started'][lang]}` },
      ],
    },
    ...groups.map((g) => ({
      text: l.groups[g.key as keyof typeof l.groups],
      items: g.items.map((slug) => ({
        text: `${l.chapters[slug as keyof typeof l.chapters]} <span class="lang-en" title="${l.inEnglish}">EN</span>`,
        link: `/${slug}`,
      })),
    })),
  ]
}

/** The locale entries for config.mts; footer is the start pages' footer of the language. */
export function locales(footer: (lang: Lang) => string): LocaleConfig<DefaultTheme.Config> {
  const out: LocaleConfig<DefaultTheme.Config> = {}
  for (const lang of Object.keys(t) as Lang[]) {
    const l = t[lang]
    out[lang] = {
      label: l.label,
      lang,
      link: `/${lang}/`,
      description: l.description,
      themeConfig: {
        nav: [
          { text: l.manual, link: `/${lang}/` },
          { component: 'NavSite' },
        ],
        sidebar: sidebar(lang),
        footer: { message: footer(lang) },
        ...l.theme,
      } as DefaultTheme.Config,
    }
  }
  return out
}

/** The local search's texts per language. */
export const searchLocales = Object.fromEntries(
  (Object.keys(t) as Lang[]).map((lang) => [lang, { translations: t[lang].search }]),
)
