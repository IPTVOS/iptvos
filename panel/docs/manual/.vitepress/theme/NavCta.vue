<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'
import { ctaFor } from './cta'
import { slotOf, tagged } from './utm'

defineProps<{ screen?: boolean }>()
const { lang, page } = useData()
const c = computed(() => ctaFor(lang.value))
const href = computed(() => tagged(c.value.signup, slotOf(page.value.relativePath), 'nav'))
</script>

<template>
  <a :class="['nav-cta', { screen }]" :href="href">{{ c.tryFree }}</a>
</template>

<style scoped>
.nav-cta {
  display: none;
  align-items: center;
  margin-left: 16px;
  padding: 0 16px;
  height: 36px;
  border-radius: 999px;
  background: var(--vp-button-brand-bg);
  color: var(--vp-button-brand-text);
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  transition: background-color 0.25s;
}
.nav-cta:hover {
  background: var(--vp-button-brand-hover-bg);
}
/* the bar has room from 768px; below it the button sits in the menu */
@media (min-width: 768px) {
  .nav-cta:not(.screen) {
    display: inline-flex;
  }
}
.nav-cta.screen {
  display: flex;
  justify-content: center;
  margin: 24px 0 0;
  height: 44px;
}
</style>
