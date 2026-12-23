<script setup lang="ts">
// "iptv-os.com" in the nav: the website, its changelog and the Discord, as
// one menu so the bar keeps its width from 768px. A nav component, not a
// config link, so the links carry the page's campaign tags.
import { computed } from 'vue'
import { useData } from 'vitepress'
import VPNavBarMenuGroup from 'vitepress/dist/client/theme-default/components/VPNavBarMenuGroup.vue'
import VPNavScreenMenuGroup from 'vitepress/dist/client/theme-default/components/VPNavScreenMenuGroup.vue'
import { ctaFor } from './cta'
import { slotOf, tagged } from './utm'

defineProps<{ screenMenu?: boolean }>()
const { lang, page } = useData()
const item = computed(() => {
  const c = ctaFor(lang.value)
  const slot = slotOf(page.value.relativePath)
  return {
    text: 'iptv-os.com',
    items: [
      { text: c.siteLabel, link: tagged(c.site, slot, 'nav') },
      { text: c.changelogLabel, link: tagged(c.changelog, slot, 'nav') },
      { text: c.discordLabel, link: tagged(c.discord, slot, 'nav') },
    ],
  }
})
</script>

<template>
  <VPNavScreenMenuGroup v-if="screenMenu" :text="item.text" :items="item.items" />
  <VPNavBarMenuGroup v-else :item="item" />
</template>
