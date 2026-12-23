// The default theme in the iptv-os.com colours (custom.css), with a sign-up
// button in the nav bar and a short call to action under every chapter. The
// start pages get a "why IPTV OS" strip under the hero, a panel tour under the
// chapter cards and a closing band (HomeBand, placed in index.md).
import { h } from 'vue'
import DefaultTheme from 'vitepress/theme'
import type { Theme } from 'vitepress'
import NavCta from './NavCta.vue'
import DocCta from './DocCta.vue'
import NavSite from './NavSite.vue'
import HomeWhy from './HomeWhy.vue'
import HomeTour from './HomeTour.vue'
import HomeBand from './HomeBand.vue'
import './custom.css'

export default {
  extends: DefaultTheme,
  enhanceApp({ app }) {
    app.component('NavSite', NavSite)
    app.component('HomeBand', HomeBand)
  },
  Layout: () =>
    h(DefaultTheme.Layout, null, {
      'nav-bar-content-after': () => h(NavCta),
      'nav-screen-content-after': () => h(NavCta, { screen: true }),
      'doc-after': () => h(DocCta),
      'home-hero-after': () => h(HomeWhy),
      'home-features-after': () => h(HomeTour),
    }),
} satisfies Theme
