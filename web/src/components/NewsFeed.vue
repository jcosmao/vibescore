<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { fetchNews } from '../api.js'

const SHOW = 5 // groups shown until "More"
const KIND = {
  song: ['score', 'scores'],
  backing: ['track', 'tracks'],
  video: ['video', 'videos'],
  attachment: ['file', 'files'],
}

const route = useRoute()
const items = ref([])
const loaded = ref(false)
const expanded = ref(false)
let fetchedAt = 0

async function load() {
  if (Date.now() - fetchedAt < 60000) return
  fetchedAt = Date.now()
  try { items.value = await fetchNews(); loaded.value = true } catch { /* keep the last list */ }
}
onMounted(load)
// refresh while moving around the app, at most once a minute
watch(() => route.fullPath, load)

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
  return g.labels.length === 1 ? '+ ' + one : '+ ' + g.labels.length + ' ' + many
}
function tip(g) {
  const song = (g.artist ? g.artist + ' - ' : '') + g.title
  const items = g.kind === 'song' ? '' : ': ' + g.labels.join(', ')
  return g.user + ' added ' + what(g).slice(2) + items + ' to ' + song + ', ' + new Date(g.ts * 1000).toLocaleString()
}

function ago(ts) {
  const s = Math.max(0, Date.now() / 1000 - ts)
  if (s < 60) return 'now'
  if (s < 3600) return Math.floor(s / 60) + 'm'
  if (s < 86400) return Math.floor(s / 3600) + 'h'
  if (s < 86400 * 30) return Math.floor(s / 86400) + 'd'
  return new Date(ts * 1000).toLocaleDateString()
}
</script>

<template>
  <div v-if="loaded" class="sb-news">
    <span class="sb-title">What's new
      <button v-if="groups.length > SHOW" class="sb-clear" @click="expanded = !expanded">{{ expanded ? 'Less' : 'More' }}</button>
    </span>
    <span v-if="!groups.length" class="nw-empty">Nothing yet</span>
    <RouterLink v-for="g in shown" :key="g.id" :to="{ name: 'song', params: { id: g.song_id } }" class="nw" :title="tip(g)">
      <span class="nw-title">{{ g.title }}</span>
      <span class="nw-meta">{{ g.user }} {{ what(g) }} <span class="nw-ago">{{ ago(g.ts) }}</span></span>
    </RouterLink>
  </div>
</template>

<style scoped>
.sb-news { display: flex; flex-direction: column; gap: 2px; }
.sb-title { display: flex; align-items: center; margin-bottom: 4px; padding: 0 12px; font-size: 11px; font-weight: 600; color: var(--muted); }
.sb-clear { min-height: 32px; margin-block: -10px; margin-left: auto; padding: 0; background: none; border: none; font-size: 11px; color: var(--muted); font-weight: 400; }
.sb-clear:hover { color: var(--fg); }
.nw-empty { padding: 0 12px; font-size: 12px; color: var(--muted); }
.nw { display: flex; flex-direction: column; min-width: 0; padding: 5px 12px; border-radius: 8px; }
.nw:hover { background: var(--card); }
.nw-title { font-size: 13px; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.nw-meta { font-size: 11px; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.nw-ago { opacity: .75; }
</style>
