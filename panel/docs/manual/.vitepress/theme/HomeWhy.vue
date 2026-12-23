<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'
import { homeFor } from './home'

const { lang } = useData()
const h = computed(() => homeFor(lang.value))

// Lucide icons, like the feature cards
const icons: Record<string, string> = {
  cloud: '<path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z"/>',
  database: '<ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5V19A9 3 0 0 0 21 19V5"/><path d="M3 12A9 3 0 0 0 21 12"/>',
  terminal: '<polyline points="4 17 10 11 4 5"/><line x1="12" x2="20" y1="19" y2="19"/>',
  shield: '<path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>',
}
</script>

<template>
  <section class="home-why" :aria-label="h.whyLabel">
    <div class="container">
      <p class="label">{{ h.whyLabel }}</p>
      <ul>
        <li v-for="w in h.why" :key="w.icon">
          <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" v-html="icons[w.icon]" />
          <div>
            <p class="title">{{ w.title }}</p>
            <p class="text">{{ w.text }}</p>
          </div>
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.home-why {
  padding: 0 24px;
  margin: 0 0 48px;
}
@media (min-width: 640px) {
  .home-why { padding: 0 48px; }
}
@media (min-width: 960px) {
  .home-why { padding: 0 64px; }
}
.container {
  max-width: 1152px;
  margin: 0 auto;
  padding: 20px 24px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 12px;
  background: var(--vp-c-bg-soft);
}
.label {
  margin: 0 0 16px;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.06em;
  text-transform: uppercase;
  color: var(--vp-c-brand-1);
}
ul {
  display: grid;
  gap: 20px 32px;
  margin: 0;
  padding: 0;
  list-style: none;
}
@media (min-width: 640px) {
  ul { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (min-width: 1100px) {
  ul { grid-template-columns: repeat(4, minmax(0, 1fr)); }
}
li {
  display: flex;
  gap: 12px;
}
svg {
  flex-shrink: 0;
  width: 20px;
  height: 20px;
  margin-top: 2px;
  color: var(--vp-c-brand-1);
}
.title {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
  line-height: 24px;
  color: var(--vp-c-text-1);
}
.text {
  margin: 4px 0 0;
  font-size: 14px;
  line-height: 22px;
  color: var(--vp-c-text-2);
}
</style>
