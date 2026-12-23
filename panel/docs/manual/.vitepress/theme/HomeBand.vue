<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'
import { ctaFor } from './cta'
import { homeFor } from './home'
import { tagged } from './utm'

// The closing call to action of the start pages, under the chapter list
// (placed in index.md: the home layout has no slot after the content).
const { lang } = useData()
const c = computed(() => ctaFor(lang.value))
const h = computed(() => homeFor(lang.value))
</script>

<template>
  <aside class="home-band vp-raw" :aria-label="h.bandTitle">
    <p class="title">{{ h.bandTitle }}</p>
    <p class="text">{{ c.text }}</p>
    <p class="actions">
      <a class="primary" :href="tagged(c.signup, 'home', 'home-band')">{{ c.tryLong }}</a>
      <a class="plain" :href="tagged(c.plans, 'home', 'home-band')">{{ c.seePlans }} →</a>
    </p>
  </aside>
</template>

<style scoped>
.home-band {
  position: relative;
  overflow: hidden;
  margin-top: 64px;
  padding: 32px 24px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 16px;
  text-align: center;
  background:
    radial-gradient(40rem 16rem at 50% -20%, var(--vp-c-brand-soft), transparent),
    var(--vp-c-bg-soft);
}
@media (min-width: 640px) {
  .home-band { padding: 48px 32px; }
}
.title {
  margin: 0;
  font-size: 24px;
  font-weight: 600;
  line-height: 32px;
  letter-spacing: -0.02em;
  color: var(--vp-c-text-1);
}
.text {
  max-width: 560px;
  margin: 12px auto 0;
  font-size: 15px;
  line-height: 1.6;
  color: var(--vp-c-text-2);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  align-items: center;
  gap: 12px 24px;
  margin: 24px 0 0;
}
.actions a {
  display: inline-flex;
  align-items: center;
  min-height: 44px;
  font-size: 15px;
  font-weight: 600;
  text-decoration: none;
}
.primary {
  padding: 0 24px;
  border-radius: 999px;
  background: var(--vp-button-brand-bg);
  color: var(--vp-button-brand-text);
  transition: background-color 0.25s;
}
.primary:hover {
  background: var(--vp-button-brand-hover-bg);
}
.plain {
  color: var(--vp-c-brand-1);
}
.plain:hover {
  color: var(--vp-c-brand-2);
}
</style>
