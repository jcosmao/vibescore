<script setup>
import { ref, computed, onMounted } from 'vue'
import { fetchNews } from '../api.js'

const SHOW = 5 // groups shown while collapsed
const KEY = 'vibescore.news.open'
const KIND = {
  song: ['score', 'scores'],
  backing: ['backing track', 'backing tracks'],
  video: ['video', 'videos'],
  attachment: ['file', 'files'],
}

const items = ref([])
const loaded = ref(false)
const expanded = ref(false)
let stored = null
try { stored = localStorage.getItem(KEY) } catch { /* storage blocked */ }
const open = ref(stored !== '0')

function toggle() {
  open.value = !open.value
  try { localStorage.setItem(KEY, open.value ? '1' : '0') } catch { /* storage blocked */ }
}

// One upload can create several rows (stems from one file, an archive): rows
// in a run with the same user, song and kind, less than 10 min apart, merge.
const groups = computed(() => {
  const out = []
  for (const n of items.value) {
    const g = out[out.length - 1]
    if (g && g.user === n.user && g.song_id === n.song_id && g.kind === n.kind && g.ts - n.ts < 600) {
      g.labels.push(n.label)
    } else {
      out.push({ ...n, labels: [n.label] })
    }
  }
  return out
})
const shown = computed(() => (expanded.value ? groups.value : groups.value.slice(0, SHOW)))

function what(g) {
  const [one, many] = KIND[g.kind] || [g.kind, g.kind]
  if (g.kind === 'song') return 'added a score'
  return g.labels.length === 1 ? 'added a ' + one + ' "' + g.labels[0] + '" to'
    : 'added ' + g.labels.length + ' ' + many + ' (' + g.labels.join(', ') + ') to'
}

function ago(ts) {
  const s = Math.max(0, Date.now() / 1000 - ts)
  if (s < 60) return 'just now'
  if (s < 3600) return Math.floor(s / 60) + ' min ago'
  if (s < 86400) return Math.floor(s / 3600) + ' h ago'
  if (s < 86400 * 30) return Math.floor(s / 86400) + ' d ago'
  return new Date(ts * 1000).toLocaleDateString()
}

onMounted(async () => {
  try { items.value = await fetchNews(); loaded.value = true } catch { items.value = [] }
})
</script>

<template>
  <section v-if="loaded" class="news">
    <button class="news-head" @click="toggle" :aria-expanded="open">
      <span class="news-title">What's new</span>
      <span class="muted news-caret">{{ open ? 'hide' : 'show' }}</span>
    </button>
    <p v-if="open && !groups.length" class="muted news-empty">Nothing yet. New scores, backing tracks, videos and files will show here.</p>
    <ul v-else-if="open">
      <li v-for="g in shown" :key="g.id">
        <span class="news-user">{{ g.user }}</span>
        {{ what(g) }}
        <router-link :to="{ name: 'song', params: { id: g.song_id } }" class="news-song">
          {{ g.artist ? g.artist + ' - ' : '' }}{{ g.title }}</router-link>
        <span class="muted news-ago" :title="new Date(g.ts * 1000).toLocaleString()">{{ ago(g.ts) }}</span>
      </li>
    </ul>
    <button v-if="open && groups.length > SHOW" class="news-more" @click="expanded = !expanded">
      {{ expanded ? 'Show less' : 'Show ' + (groups.length - SHOW) + ' more' }}</button>
  </section>
</template>

<style scoped>
.news { border: 1px solid var(--border); border-radius: 12px; padding: 10px 14px; }
.news-head { display: flex; align-items: baseline; gap: 10px; width: 100%; padding: 0; background: none; border: none; color: inherit; cursor: pointer; text-align: left; }
.news-title { font-weight: 600; font-size: 14px; }
.news-caret { font-size: 12px; }
.news ul { list-style: none; margin: 8px 0 0; padding: 0; display: flex; flex-direction: column; gap: 6px; font-size: 13px; }
.news li { line-height: 1.4; overflow-wrap: anywhere; }
.news-user { font-weight: 600; }
.news-song { color: var(--accent); text-decoration: none; }
.news-song:hover { text-decoration: underline; }
.news-ago { margin-left: 6px; font-size: 12px; white-space: nowrap; }
.news-empty { margin: 8px 0 0; font-size: 13px; }
.news-more { margin-top: 8px; padding: 0; background: none; border: none; color: var(--muted); font-size: 12px; cursor: pointer; }
.news-more:hover { color: var(--fg); }
</style>
