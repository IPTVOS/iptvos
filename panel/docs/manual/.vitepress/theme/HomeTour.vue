<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'
import { homeFor } from './home'

const { lang } = useData()
const h = computed(() => homeFor(lang.value))
const code = computed(() => (lang.value.startsWith('de') ? 'de' : 'en'))

// one picture per theme; the hidden one is not loaded (loading="lazy")
const src = (name: string, theme: string, w: number) => withBase(`/tour/${name}-${code.value}-${theme}-${w}.webp`)
const srcset = (name: string, theme: string) => `${src(name, theme, 640)} 640w, ${src(name, theme, 1280)} 1280w`
const sizes = '(min-width: 1152px) 528px, (min-width: 768px) calc(50vw - 72px), calc(100vw - 48px)'
</script>

<template>
  <section class="home-tour" aria-labelledby="home-tour-title">
    <div class="container">
      <h2 id="home-tour-title" class="title">{{ h.tourTitle }}</h2>
      <p class="lead">{{ h.tourText }}</p>
      <ul>
        <li v-for="s in h.tour" :key="s.name">
          <figure>
            <div class="frame">
              <img v-for="theme in ['light', 'dark']" :key="theme" :class="theme" :src="src(s.name, theme, 1280)"
                :srcset="srcset(s.name, theme)" :sizes="sizes" width="1280" height="800" :alt="s.alt" loading="lazy" decoding="async" />
            </div>
            <figcaption><a :href="withBase(s.link)">{{ s.title }}</a>: {{ s.text }}</figcaption>
          </figure>
        </li>
      </ul>
    </div>
  </section>
</template>

<style scoped>
.home-tour {
  padding: 0 24px;
  margin: 64px 0 0;
}
@media (min-width: 640px) {
  .home-tour { padding: 0 48px; }
}
@media (min-width: 960px) {
  .home-tour { padding: 0 64px; }
}
.container {
  max-width: 1152px;
  margin: 0 auto;
}
.title {
  margin: 0;
  font-size: 24px;
  font-weight: 600;
  line-height: 32px;
  letter-spacing: -0.02em;
  color: var(--vp-c-text-1);
}
.lead {
  margin: 8px 0 0;
  font-size: 15px;
  color: var(--vp-c-text-2);
}
ul {
  display: grid;
  gap: 24px;
  margin: 24px 0 0;
  padding: 0;
  list-style: none;
}
@media (min-width: 768px) {
  ul { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
figure {
  margin: 0;
}
.frame {
  overflow: hidden;
  border: 1px solid var(--vp-c-divider);
  border-radius: 12px;
  background: var(--vp-c-bg-soft);
  box-shadow: 0 16px 40px -24px rgb(15 23 42 / 0.35);
}
img {
  display: block;
  width: 100%;
  height: auto;
  aspect-ratio: 16 / 10;
}
.dark img.light,
html:not(.dark) img.dark {
  display: none;
}
figcaption {
  margin-top: 12px;
  font-size: 14px;
  line-height: 22px;
  color: var(--vp-c-text-2);
}
figcaption a {
  font-weight: 600;
  color: var(--vp-c-brand-1);
}
figcaption a:hover {
  color: var(--vp-c-brand-2);
  text-decoration: underline;
}
</style>
