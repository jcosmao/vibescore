<script setup>
import { ref, reactive, watch, onMounted, computed } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { searchSongs, getFacets, setStar } from '../api.js'
import { auth } from '../auth.js'

const router = useRouter()
const route = useRoute()

const starredOnly = computed(() => route.query.starred === '1')

const filters = reactive({
  q: '',
  artist: '',
  album: '',
  tempo_min: '',
  tempo_max: '',
  sig: '',
  key: '',
  sort: 'title',
})

const limit = 50
const offset = ref(0)
const result = ref({ songs: [], total: 0 })
const loading = ref(false)
const error = ref('')
const facets = ref({ signatures: [], keys: [], tempo_min: 0, tempo_max: 0, count: 0 })

let timer = null
function debouncedSearch() {
  offset.value = 0
  clearTimeout(timer)
  timer = setTimeout(runSearch, 250)
}

async function runSearch() {
  loading.value = true
  error.value = ''
  try {
    const params = { ...filters, limit, offset: offset.value }
    if (starredOnly.value) params.starred = 1
    result.value = await searchSongs(params)
  } catch (e) {
    error.value = String(e)
  } finally {
    loading.value = false
  }
}

async function toggleStar(song) {
  const next = !song.starred
  try {
    await setStar(song.id, next)
    song.starred = next
    // In the "Mes morceaux" tab, an unstarred song drops out of the list.
    if (starredOnly.value && !next) {
      result.value.songs = result.value.songs.filter((s) => s.id !== song.id)
      result.value.total = Math.max(0, result.value.total - 1)
    }
  } catch (e) {
    error.value = String(e)
  }
}

function setSort(col) {
  filters.sort = filters.sort === col ? col + ' desc' : col
  runSearch()
}

function page(delta) {
  offset.value = Math.max(0, offset.value + delta * limit)
  runSearch()
}

function open(song) {
  router.push({ name: 'song', params: { id: song.id } })
}

watch(() => ({ ...filters }), debouncedSearch, { deep: true })
watch(starredOnly, () => { offset.value = 0; runSearch() })

onMounted(async () => {
  try { facets.value = await getFacets() } catch { /* ignore */ }
  runSearch()
})

// File type label from the source filename extension (e.g. "GP", "GPX", "MSCZ").
function fileType(song) {
  const name = song.filename || song.rel_path || ''
  const dot = name.lastIndexOf('.')
  return dot >= 0 ? name.slice(dot + 1).toUpperCase() : '—'
}

const pageInfo = () => {
  const from = result.value.total ? offset.value + 1 : 0
  const to = Math.min(offset.value + limit, result.value.total)
  return `${from}–${to} of ${result.value.total}`
}
</script>

<template>
  <div class="search-bar">
    <input
      class="grow"
      type="text"
      v-model="filters.q"
      placeholder="Search by title or artist…"
      autofocus
    />
    <span class="pill" v-if="facets.count">{{ facets.count.toLocaleString() }} songs indexed</span>
  </div>

  <div class="filters">
    <label>Artist <input type="text" v-model="filters.artist" placeholder="e.g. Bowie" /></label>
    <label>Album <input type="text" v-model="filters.album" /></label>
    <label class="range-inputs">
      Tempo
      <input type="number" v-model="filters.tempo_min" :placeholder="facets.tempo_min || 'min'" />
      –
      <input type="number" v-model="filters.tempo_max" :placeholder="facets.tempo_max || 'max'" />
    </label>
    <label>
      Time sig.
      <select v-model="filters.sig">
        <option value="">all</option>
        <option v-for="s in facets.signatures" :key="s" :value="s">{{ s }}</option>
      </select>
    </label>
    <label>
      Key
      <select v-model="filters.key">
        <option value="">all</option>
        <option v-for="k in facets.keys" :key="k" :value="k">{{ k }}</option>
      </select>
    </label>
  </div>

  <div v-if="error" class="state">⚠ {{ error }}</div>

  <div class="results">
    <div class="row head">
      <span class="star-col"></span>
      <span class="col-title" @click="setSort('title')" style="cursor:pointer">Title</span>
      <span class="col-artist" @click="setSort('artist')" style="cursor:pointer">Artist</span>
      <span class="col-backing" title="Backing track">Backing</span>
      <span class="col-type">Type</span>
      <span class="col-key">Key</span>
      <span class="num col-tempo" @click="setSort('tempo')" style="cursor:pointer">Tempo</span>
      <span class="num col-time">Time</span>
      <span class="num col-bars" @click="setSort('bars')" style="cursor:pointer">Bars</span>
    </div>
    <div v-if="loading && !result.songs.length" class="state">Loading…</div>
    <div v-else-if="!result.songs.length" class="state">
      {{ starredOnly ? 'No starred songs yet.' : 'No results.' }}
    </div>
    <div v-for="song in result.songs" :key="song.id" class="row" @click="open(song)">
      <span
        class="star-col star"
        :class="{ on: song.starred, disabled: !auth.canWrite }"
        @click.stop="auth.canWrite && toggleStar(song)"
        :title="!auth.canWrite ? 'Read-only access' : song.starred ? 'Remove from worked-on songs' : 'Mark as worked on'"
      >{{ song.starred ? '★' : '☆' }}</span>
      <span class="title ellipsis col-title">{{ song.title }}</span>
      <span class="ellipsis muted col-artist">{{ song.artist || '—' }}</span>
      <span
        class="col-backing"
        :class="song.backing ? 'has-backing' : 'muted'"
        :title="song.backing ? 'Has backing track' : 'No backing track'"
      >{{ song.backing ? '✓' : '—' }}</span>
      <span class="col-type muted">{{ fileType(song) }}</span>
      <span class="muted col-key">{{ song.key || '—' }}</span>
      <span class="num col-tempo">{{ song.tempo_bpm || '—' }}</span>
      <span class="num col-time">{{ song.time_signatures || '—' }}</span>
      <span class="num col-bars">{{ song.bars }}</span>
    </div>
  </div>

  <div class="pager" v-if="result.total > limit">
    <button :disabled="offset === 0" @click="page(-1)">‹ Previous</button>
    <span class="muted">{{ pageInfo() }}</span>
    <button :disabled="offset + limit >= result.total" @click="page(1)">Next ›</button>
  </div>
</template>
