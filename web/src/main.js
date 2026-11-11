import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import SearchView from './views/SearchView.vue'
import SongView from './views/SongView.vue'
import PublicSongView from './views/PublicSongView.vue'
import ConfigView from './views/ConfigView.vue'
import '@fontsource-variable/inter'
import '@fontsource-variable/space-grotesk'
import '@fontsource-variable/jetbrains-mono'
import '@fontsource-variable/roboto-condensed'
import './style.css'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'search', component: SearchView },
    { path: '/song/:id', name: 'song', component: SongView, props: true },
    { path: '/share/:token', name: 'share', component: PublicSongView, props: true },
    { path: '/midi', redirect: { path: '/config', query: { tab: 'midi' } } },
    { path: '/config', name: 'config', component: ConfigView },
  ],
  // new page: top; Back/Forward: where it was (SearchView re-applies it once its
  // list has loaded); query-only changes (search filters): stay put
  scrollBehavior(to, from, saved) {
    if (saved) return saved
    if (to.path === from.path) return false
    return { top: 0 }
  },
})

createApp(App).use(router).mount('#app')

// Slider fill painter: style.css renders range inputs with a custom track
// whose golden fill stops at --p percent. Keep --p in sync with the value:
// instantly on user input, and via a light periodic sweep for programmatic
// changes (initial mount, mute toggles, live seek fallback).
function paintRange(el) {
  const min = parseFloat(el.min) || 0
  const max = el.max === '' ? 100 : parseFloat(el.max) || 0
  const v = parseFloat(el.value) || 0
  const p = max > min ? Math.max(0, Math.min(100, ((v - min) / (max - min)) * 100)) : 0
  const next = p.toFixed(1) + '%'
  if (el.style.getPropertyValue('--p') !== next) el.style.setProperty('--p', next)
}
document.addEventListener('input', (e) => {
  const t = e.target
  if (t && t.type === 'range') paintRange(t)
}, true)
setInterval(() => {
  for (const el of document.querySelectorAll('input[type=range]')) paintRange(el)
}, 150)
