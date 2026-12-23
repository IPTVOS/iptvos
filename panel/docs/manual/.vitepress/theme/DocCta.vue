<script setup lang="ts">
import { computed } from 'vue'
import { useData } from 'vitepress'
import { ctaFor } from './cta'
import { slotOf, tagged } from './utm'

const { lang, page } = useData()
const c = computed(() => ctaFor(lang.value))
const slot = computed(() => slotOf(page.value.relativePath))
</script>

<template>
  <aside class="doc-cta" :aria-label="c.title">
    <p class="title">{{ c.title }}</p>
    <p class="text">{{ c.text }}</p>
    <p class="actions">
      <a class="primary" :href="tagged(c.signup, slot, 'chapter-cta')">{{ c.tryLong }}</a>
      <a class="plain" :href="tagged(c.plans, slot, 'chapter-cta')">{{ c.seePlans }} →</a>
    </p>
  </aside>
</template>

<style scoped>
.doc-cta {
  position: relative;
  overflow: hidden;
  margin-top: 48px;
  padding: 24px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 12px;
  background: linear-gradient(180deg, var(--vp-c-brand-soft), transparent 80%), var(--vp-c-bg-soft);
}
.title {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  color: var(--vp-c-text-1);
}
.text {
  margin: 8px 0 0;
  font-size: 15px;
  line-height: 1.6;
  color: var(--vp-c-text-2);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 24px;
  margin: 16px 0 0;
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
  padding: 0 20px;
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
