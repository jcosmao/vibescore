<script setup>
import { ref, reactive, watch, onMounted, computed } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { searchSongs, getFacets, setStar, setSongTags, uploadSong } from '../api.js'
import { auth } from '../auth.js'
import { enqueue } from '../player.js'

const router = useRouter()
const route = useRoute()
const vFocus = { mounted: (el) => el.focus() }

const starredOnly = computed(() => route.query.starred === '1')
const patternsOnly = computed(() => route.query.category === 'pattern')
const patternType = ref('') // '' | 'bass' | 'drum' — sub-filter on the patterns view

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
const uploading = ref(false)
const error = ref('')
const facets = ref({ signatures: [], keys: [], pattern_types: [], tags: [], tempo_min: 0, tempo_max: 0, count: 0 })

// Tag filter (AND: a song must carry every selected tag). Sent as repeated `tag`
// query params. Kept out of `filters` so it can be an array watched on its own.
const selectedTags = ref([])
function toggleTagFilter(name) {
  const i = selectedTags.value.indexOf(name)
  if (i >= 0) selectedTags.value.splice(i, 1)
  else selectedTags.value.push(name)
}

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
    if (selectedTags.value.length) params.tag = [...selectedTags.value]
    if (starredOnly.value) params.starred = 1
    if (patternsOnly.value) {
      params.category = 'pattern'
      if (patternType.value) params.pattern_type = patternType.value
    }
    result.value = await searchSongs(params)
  } catch (e) {
    error.value = String(e)
  } finally {
    loading.value = false
  }
}

async function onUpload(e) {
  const f = e.target.files && e.target.files[0]
  e.target.value = ''
  if (!f) return
  uploading.value = true
  error.value = ''
  try {
    const { id } = await uploadSong(f)
    router.push({ name: 'song', params: { id } })
  } catch (err) { error.value = String(err) }
  finally { uploading.value = false }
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

// --- inline tag editing (writers) ---------------------------------------- //
const editingTagsId = ref(null) // song id whose add-tag input is open

// "+ playlist": enqueue without interrupting playback; brief ✓ as confirmation.
const justQueued = ref(null)
let queuedTimer = null
function addToQueue(song) {
  enqueue(song)
  justQueued.value = song.id
  clearTimeout(queuedTimer)
  queuedTimer = setTimeout(() => { justQueued.value = null }, 1200)
}
async function saveTags(song, tags) {
  const prev = song.tags || []
  song.tags = tags
  try {
    const res = await setSongTags(song.id, tags)
    song.tags = res.tags // server-normalised
    getFacets().then((f) => { facets.value = f }).catch(() => {})
  } catch (e) {
    song.tags = prev
    error.value = String(e)
  }
}
function addTag(song, name) {
  editingTagsId.value = null
  const t = String(name || '').trim()
  if (!t) return
  const cur = song.tags || []
  if (cur.some((x) => x.toLowerCase() === t.toLowerCase())) return
  saveTags(song, [...cur, t])
}
function removeTag(song, tag) {
  saveTags(song, (song.tags || []).filter((t) => t !== tag))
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
watch(selectedTags, debouncedSearch, { deep: true })
watch(starredOnly, () => { offset.value = 0; runSearch() })
watch(patternsOnly, () => { if (!patternsOnly.value) patternType.value = ''; offset.value = 0; runSearch() })
watch(patternType, () => { offset.value = 0; runSearch() })

onMounted(async () => {
  try { facets.value = await getFacets() } catch { /* ignore */ }
  runSearch()
})

// --- tempo dual-range slider --------------------------------------------- //
// Bounds come from the facets; the two handles drive filters.tempo_min/max. A
// handle sitting on its bound clears that side so songs with no tempo aren't
// filtered out until the user actually narrows the range.
const tempoBounds = computed(() => ({
  min: facets.value.tempo_min || 0,
  max: facets.value.tempo_max || 0,
}))
const tlo = ref(0)
const thi = ref(0)

watch(tempoBounds, (b) => {
  if (b.max <= b.min) return
  tlo.value = filters.tempo_min === '' ? b.min : Number(filters.tempo_min)
  thi.value = filters.tempo_max === '' ? b.max : Number(filters.tempo_max)
})

function applyTempo() {
  const b = tempoBounds.value
  filters.tempo_min = tlo.value <= b.min ? '' : tlo.value
  filters.tempo_max = thi.value >= b.max ? '' : thi.value
}
function onTempoLo(e) {
  tlo.value = Math.min(Number(e.target.value), thi.value)
  applyTempo()
}
function onTempoHi(e) {
  thi.value = Math.max(Number(e.target.value), tlo.value)
  applyTempo()
}
const tempoFill = computed(() => {
  const b = tempoBounds.value
  const span = (b.max - b.min) || 1
  return {
    left: ((tlo.value - b.min) / span) * 100 + '%',
    right: ((b.max - thi.value) / span) * 100 + '%',
  }
})

// File type label from the source filename extension (e.g. "GP", "GPX", "MSCZ").
function fileType(song) {
  const name = song.filename || song.rel_path || ''
  const dot = name.lastIndexOf('.')
  return dot >= 0 ? name.slice(dot + 1).toUpperCase() : '—'
}
// number of backing stems (falls back to the legacy single-backing flag)
function trackCount(song) {
  if (typeof song.backing_count === 'number') return song.backing_count
  return song.backing ? 1 : 0
}
function backingTitle(song) {
  const n = trackCount(song)
  if (n > 1) return `Multitrack — ${n} stems`
  if (n === 1) return 'Has backing track'
  return 'No backing track'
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
    <label v-if="auth.canWrite" class="upload-btn" :class="{ busy: uploading }">
      {{ uploading ? 'Uploading…' : '+ Upload' }}
      <input type="file" accept=".gp,.gpx,.gp5,.mscz,.mscx" @change="onUpload" :disabled="uploading" hidden />
    </label>
  </div>

  <div class="ptype-bar" v-if="patternsOnly">
    <button :class="{ on: patternType === '' }" @click="patternType = ''">All</button>
    <button v-for="t in facets.pattern_types" :key="t" :class="{ on: patternType === t }" @click="patternType = t">{{ t }}</button>
  </div>

  <div class="filters">
    <label>Artist <input type="text" v-model="filters.artist" placeholder="e.g. Bowie" /></label>
    <label>Album <input type="text" v-model="filters.album" /></label>
    <label class="tempo-filter">
      Tempo
      <span class="dual-range" v-if="tempoBounds.max > tempoBounds.min">
        <span class="dr-track"></span>
        <span class="dr-fill" :style="tempoFill"></span>
        <input type="range" :min="tempoBounds.min" :max="tempoBounds.max" :value="tlo" @input="onTempoLo" />
        <input type="range" :min="tempoBounds.min" :max="tempoBounds.max" :value="thi" @input="onTempoHi" />
      </span>
      <span class="tempo-val">{{ tlo }}–{{ thi }}</span>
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

  <div class="tag-filter" v-if="facets.tags && facets.tags.length">
    <button
      v-for="t in facets.tags"
      :key="t.name"
      class="tag-pill"
      :class="{ on: selectedTags.includes(t.name) }"
      @click="toggleTagFilter(t.name)"
    >{{ t.name }} <span class="tp-count">{{ t.count }}</span></button>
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
      <span class="col-tags">Tags</span>
      <span class="col-enqueue"></span>
    </div>
    <div v-if="loading && !result.songs.length" class="state">Loading…</div>
    <div v-else-if="!result.songs.length" class="state">
      {{ patternsOnly ? 'No patterns indexed yet.' : starredOnly ? 'No starred songs yet.' : 'No results.' }}
    </div>
    <div v-for="song in result.songs" :key="song.id" class="row" @click="open(song)">
      <span
        class="star-col star"
        :class="{ on: song.starred, disabled: !auth.canWrite }"
        @click.stop="auth.canWrite && toggleStar(song)"
        :title="!auth.canWrite ? 'Read-only access' : song.starred ? 'Remove from worked-on songs' : 'Mark as worked on'"
      >{{ song.starred ? '★' : '☆' }}</span>
      <span class="title ellipsis col-title"><span v-if="patternsOnly && song.pattern_type" class="ptag">{{ song.pattern_type }}</span>{{ song.title }}</span>
      <span class="ellipsis muted col-artist">{{ song.artist || '—' }}</span>
      <span
        class="col-backing"
        :class="{ 'has-backing': trackCount(song) > 0, multi: trackCount(song) > 1, muted: trackCount(song) === 0 }"
        :title="backingTitle(song)"
      >{{ trackCount(song) > 1 ? '♪ ' + trackCount(song) : trackCount(song) === 1 ? '✓' : '—' }}</span>
      <span class="col-type muted">{{ fileType(song) }}</span>
      <span class="muted col-key">{{ song.key || '—' }}</span>
      <span class="num col-tempo">{{ song.tempo_bpm || '—' }}</span>
      <span class="num col-time">{{ song.time_signatures || '—' }}</span>
      <span class="col-tags" @click.stop>
        <span v-for="t in song.tags" :key="t" class="stag">
          {{ t }}<button v-if="auth.canWrite" class="stag-x" @click="removeTag(song, t)" title="Remove tag">×</button>
        </span>
        <template v-if="auth.canWrite">
          <input
            v-if="editingTagsId === song.id"
            class="stag-input"
            v-focus
            @keydown.enter="addTag(song, $event.target.value)"
            @keydown.esc="editingTagsId = null"
            @blur="addTag(song, $event.target.value)"
            placeholder="tag…"
          />
          <button v-else class="stag-add" @click="editingTagsId = song.id" title="Add tag">+</button>
        </template>
      </span>
      <span class="col-enqueue" @click.stop>
        <button class="enq" :class="{ done: justQueued === song.id }" @click="addToQueue(song)"
          :title="justQueued === song.id ? 'Added to the playlist' : 'Add to playlist (plays after the current song)'">
          {{ justQueued === song.id ? '✓' : '+♪' }}
        </button>
      </span>
    </div>
  </div>

  <div class="pager" v-if="result.total > limit">
    <button :disabled="offset === 0" @click="page(-1)">‹ Previous</button>
    <span class="muted">{{ pageInfo() }}</span>
    <button :disabled="offset + limit >= result.total" @click="page(1)">Next ›</button>
  </div>
</template>
