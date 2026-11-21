<script setup>
import { ref, reactive, watch, onMounted, computed, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { searchSongs, setStar, setSongTags, uploadSong, getSong } from '../api.js'
import { ui, facets, loadFacets, shortKey } from '../ui.js'
import { auth } from '../auth.js'
import { player, usePlayer, playSong, enqueue } from '../player.js'
import Icon from '../components/Icon.vue'
import NewsFeed from '../components/NewsFeed.vue'

const router = useRouter()
const route = useRoute()
const vFocus = { mounted: (el) => el.focus() }

// Starred is the default tab: only an explicit ?starred=0 shows the full search
const starredOnly = computed(() => route.query.starred !== '0')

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

// Tag filter (OR: each selected tag adds its songs). Sent as repeated `tag`
// query params. Kept out of `filters` so it can be an array watched on its own.
const selectedTags = ref([])
const selectedStags = ref([]) // tags shared with me, as "owner:tag"
function toggleStagFilter(key) {
  const i = selectedStags.value.indexOf(key)
  if (i >= 0) selectedStags.value.splice(i, 1)
  else selectedStags.value.push(key)
}
function toggleTagFilter(name) {
  const i = selectedTags.value.indexOf(name)
  if (i >= 0) selectedTags.value.splice(i, 1)
  else selectedTags.value.push(name)
}

// Filters, tags and page live in the URL query, so Back from a song, a reload
// or a shared link restore the same list. Read once here, before the watches.
function readQuery() {
  const q = route.query
  for (const k of Object.keys(filters)) if (typeof q[k] === 'string') filters[k] = q[k]
  selectedTags.value = q.tag == null ? [] : [].concat(q.tag)
  selectedStags.value = q.stag == null ? [] : [].concat(q.stag)
  offset.value = Number(q.offset) || 0
}
readQuery()
// the sidebar's tag links change the query while this page stays mounted
watch(() => route.query.tag, (t) => {
  const next = t == null ? [] : [].concat(t)
  if (next.join('\n') !== selectedTags.value.join('\n')) selectedTags.value = next
})
watch(() => route.query.stag, (t) => {
  const next = t == null ? [] : [].concat(t)
  if (next.join('\n') !== selectedStags.value.join('\n')) selectedStags.value = next
})
// scroll the list had when we left it (vue-router keeps it in history.state)
const savedScroll = window.history.state && window.history.state.scroll

function writeQuery() {
  if (route.name !== 'search') return // debounce fired after leaving the page
  const query = {}
  if (route.query.starred !== undefined) query.starred = route.query.starred
  for (const [k, v] of Object.entries(filters)) {
    if (v !== '' && !(k === 'sort' && v === 'title')) query[k] = String(v)
  }
  if (selectedTags.value.length) query.tag = [...selectedTags.value]
  if (selectedStags.value.length) query.stag = [...selectedStags.value]
  if (offset.value) query.offset = String(offset.value)
  router.replace({ query })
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
  writeQuery()
  try {
    const params = { ...filters, limit, offset: offset.value }
    if (selectedTags.value.length) params.tag = [...selectedTags.value]
    if (selectedStags.value.length) params.stag = [...selectedStags.value]
    if (starredOnly.value) params.starred = 1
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

// --- inline tag editing (personal: every user edits their own tags) ------- //
const editingTagsId = ref(null) // song id whose add-tag input is open

async function saveTags(song, tags) {
  const prev = song.tags || []
  song.tags = tags
  try {
    const res = await setSongTags(song.id, tags)
    song.tags = res.tags // server-normalised
    song.tags_by = res.tags_by
    loadFacets()
  } catch (e) {
    song.tags = prev
    error.value = String(e)
  }
}
let cancelingTag = false
function cancelAddTag() {
  cancelingTag = true
  editingTagsId.value = null
}
function addTag(song, name) {
  // Escape removes the (focused) input, which fires a native blur first --
  // suppress the blur-triggered commit so Escape actually cancels.
  if (cancelingTag) { cancelingTag = false; return }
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

// arrow shown next to the column the list is sorted by
function sortMark(col) {
  if (filters.sort === col) return '\u2191'
  if (filters.sort === col + ' desc') return '\u2193'
  return ''
}
const pb = usePlayer()
const isCurrent = (song) => String(song.id) === String(player.currentSongId)

function setSort(col) {
  filters.sort = filters.sort === col ? col + ' desc' : col
  runSearch()
}

function page(delta) {
  offset.value = Math.max(0, offset.value + delta * limit)
  runSearch()
}

// row actions (hover): play right away, or append to the playlist
const busyId = ref(null)
const queuedId = ref(null)
async function playFromList(song) {
  busyId.value = song.id
  try { playSong(await getSong(song.id), song.id) } catch (e) { error.value = String(e) }
  finally { busyId.value = null }
}
let queuedTimer = null
function queueFromList(song) {
  enqueue(song)
  queuedId.value = song.id
  clearTimeout(queuedTimer)
  queuedTimer = setTimeout(() => { queuedId.value = null }, 1500)
}

watch(() => ({ ...filters }), debouncedSearch, { deep: true })
watch(selectedTags, debouncedSearch, { deep: true })
watch(selectedStags, debouncedSearch, { deep: true })
watch(starredOnly, () => { offset.value = 0; runSearch() })

onMounted(async () => {
  await runSearch()
  if (savedScroll) { await nextTick(); window.scrollTo(savedScroll.left, savedScroll.top) }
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

// --- filter chips ------------------------------------------------------- //
// Active filters show as removable chips; the others as "+ Name" adders. Either
// opens a small popover holding that filter's control.
const openFilter = ref('')
const FILTERS = [
  { k: 'artist', name: 'Artist' },
  { k: 'album', name: 'Album' },
  { k: 'tempo', name: 'Tempo' },
  { k: 'sig', name: 'Time sig.' },
  { k: 'key', name: 'Key' },
]
// the feed stays out of the way once the user is searching or filtering
const browsing = computed(() => Object.keys(filters).every((k) => k === 'sort' || filters[k] === '')
  && !selectedTags.value.length && !selectedStags.value.length)
function isActive(k) {
  if (k === 'tempo') return filters.tempo_min !== '' || filters.tempo_max !== ''
  return filters[k] !== ''
}
function chipLabel(k) {
  if (k === 'tempo') return 'Tempo ' + tlo.value + ' - ' + thi.value
  if (k === 'artist') return 'Artist: ' + filters.artist
  if (k === 'album') return 'Album: ' + filters.album
  return filters[k]
}
function clearFilter(k) {
  if (k === 'tempo') {
    filters.tempo_min = ''; filters.tempo_max = ''
    tlo.value = tempoBounds.value.min; thi.value = tempoBounds.value.max
  } else filters[k] = ''
  if (openFilter.value === k) openFilter.value = ''
}

const pageInfo = () => {
  const from = result.value.total ? offset.value + 1 : 0
  const to = Math.min(offset.value + limit, result.value.total)
  return `${from}–${to} of ${result.value.total}`
}
</script>

<template>
  <div class="lib">
    <div class="lib-head">
      <h1>{{ starredOnly ? 'Starred' : 'Library' }}</h1>
      <span class="muted lib-count" v-if="!loading || result.total">
        {{ result.total.toLocaleString() }} {{ starredOnly ? 'starred' : (result.total === 1 ? 'song' : 'songs') }}</span>
      <label v-if="auth.canWrite" class="upload-btn" :class="{ busy: uploading }">
        {{ uploading ? 'Uploading…' : '+ Upload' }}
        <input type="file" accept=".gp,.gpx,.gp5" @change="onUpload" :disabled="uploading" hidden />
      </label>
    </div>

    <label class="search-bar">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
        <circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" />
      </svg>
      <input type="text" v-model="filters.q" placeholder="Search by title or artist" aria-label="Search songs"
        :autofocus="!player.hasSong" />
      <kbd title="Press / anywhere to search">/</kbd>
    </label>

    <NewsFeed v-if="browsing" />

    <div class="lib-tags" :class="{ always: !ui.sidebarOpen }"
      v-if="(facets.tags && facets.tags.length) || (facets.shared_tags && facets.shared_tags.length)">
      <button v-for="t in facets.tags" :key="t.name" class="tag-pill" :class="{ on: selectedTags.includes(t.name) }"
        @click="toggleTagFilter(t.name)">{{ t.name }} <span class="tp-count">{{ t.count }}</span></button>
      <button v-for="t in facets.shared_tags" :key="t.owner + ':' + t.name" class="tag-pill"
        :class="{ on: selectedStags.includes(t.owner + ':' + t.name) }" :title="'Shared by ' + t.owner"
        @click="toggleStagFilter(t.owner + ':' + t.name)">{{ t.name }} <span class="tp-owner">{{ t.owner }}</span> <span class="tp-count">{{ t.count }}</span></button>
    </div>

    <div class="chips">
      <template v-for="f in FILTERS" :key="f.k">
        <span v-if="isActive(f.k)" class="chip on">
          <button class="chip-main" @click="openFilter = openFilter === f.k ? '' : f.k">{{ chipLabel(f.k) }}</button>
          <button class="chip-x" @click="clearFilter(f.k)" :title="'Clear ' + f.name">&times;</button>
        </span>
        <button v-else class="chip add" @click="openFilter = openFilter === f.k ? '' : f.k">+ {{ f.name }}</button>
      </template>
      <label class="sort">Sort
        <select v-model="filters.sort">
          <option value="title">Title A-Z</option>
          <option value="title desc">Title Z-A</option>
          <option value="artist">Artist A-Z</option>
          <option value="artist desc">Artist Z-A</option>
          <option value="tempo">Tempo, slow first</option>
          <option value="tempo desc">Tempo, fast first</option>
        </select>
      </label>

      <div v-if="openFilter" class="pop-veil" @click="openFilter = ''"></div>
      <div v-if="openFilter" class="pop" @keydown.esc="openFilter = ''">
        <template v-if="openFilter === 'artist'">
          <label>Artist <input type="text" v-model="filters.artist" placeholder="e.g. Bowie" v-focus @keydown.enter="openFilter = ''" /></label>
        </template>
        <template v-else-if="openFilter === 'album'">
          <label>Album <input type="text" v-model="filters.album" v-focus @keydown.enter="openFilter = ''" /></label>
        </template>
        <template v-else-if="openFilter === 'tempo'">
          <label class="tempo-filter">Tempo
            <span class="dual-range" v-if="tempoBounds.max > tempoBounds.min">
              <span class="dr-track"></span>
              <span class="dr-fill" :style="tempoFill"></span>
              <input type="range" :min="tempoBounds.min" :max="tempoBounds.max" :value="tlo" @input="onTempoLo" aria-label="Minimum tempo" />
              <input type="range" :min="tempoBounds.min" :max="tempoBounds.max" :value="thi" @input="onTempoHi" aria-label="Maximum tempo" />
            </span>
            <span class="tempo-val">{{ tlo }} - {{ thi }}</span>
          </label>
        </template>
        <template v-else-if="openFilter === 'sig'">
          <label>Time sig.
            <select v-model="filters.sig" v-focus @change="openFilter = ''">
              <option value="">all</option>
              <option v-for="s in facets.signatures" :key="s" :value="s">{{ s }}</option>
            </select>
          </label>
        </template>
        <template v-else-if="openFilter === 'key'">
          <label>Key
            <select v-model="filters.key" v-focus @change="openFilter = ''">
              <option value="">all</option>
              <option v-for="k in facets.keys" :key="k" :value="k">{{ k }}</option>
            </select>
          </label>
        </template>
      </div>
    </div>

    <div v-if="error" class="state"><Icon name="warn" /> {{ error }}</div>

    <div class="results">
      <div class="lrow head">
        <span class="c-star"></span>
        <span class="c-song sortable" @click="setSort('title')">Song <span class="sort-mark">{{ sortMark('title') }}</span></span>
        <span class="c-key">Key</span>
        <span class="c-bpm sortable" @click="setSort('tempo')"><span class="sort-mark">{{ sortMark('tempo') }}</span> BPM</span>
        <span class="c-time">Time</span>
        <span class="c-back">Backing</span>
        <span class="c-tags">Tags</span>
        <span class="c-act"></span>
      </div>
      <template v-if="loading && !result.songs.length">
        <div v-for="n in 8" :key="n" class="lrow skel" aria-hidden="true">
          <span class="c-star"><i class="sk sk-dot" /></span>
          <span class="ktile"></span>
          <span class="c-song">
            <i class="sk" :style="{ width: 40 + (n * 37) % 45 + '%' }" />
            <i class="sk sk-sub" :style="{ width: 25 + (n * 23) % 30 + '%' }" />
          </span>
          <span class="c-key"><i class="sk" style="width: 70px" /></span>
          <span class="c-bpm"><i class="sk" style="width: 30px; margin-left: auto" /></span>
          <span class="c-time"><i class="sk" style="width: 30px" /></span>
          <span class="c-back"><i class="sk" style="width: 40px" /></span>
          <span class="c-tags"><i class="sk" style="width: 50%" /></span>
          <span class="c-act"></span>
        </div>
      </template>
      <div v-else-if="!result.songs.length && starredOnly && !filters.q && !selectedTags.length && !selectedStags.length" class="empty">
        <Icon class="empty-ico" name="star" />
        <p class="empty-title">No starred songs yet</p>
        <p class="muted">Click the star next to a song, in the library or on its page, to keep it here.</p>
        <RouterLink class="btn" :to="{ path: '/', query: { starred: 0 } }">Browse the library</RouterLink>
      </div>
      <div v-else-if="!result.songs.length" class="state">No results.</div>

      <div v-for="song in result.songs" :key="song.id" class="lrow" :class="{ current: isCurrent(song) }">
        <!-- starred is PERSONAL: every authenticated user (read-only too) keeps their own list -->
        <button class="c-star star" :class="{ on: song.starred }" @click.stop="toggleStar(song)"
          :title="song.starred ? 'Remove from your starred songs' : 'Add to your starred songs'"
          :aria-label="song.starred ? 'Unstar' : 'Star'"><Icon name="star" :filled="song.starred" /></button>
        <span class="ktile" aria-hidden="true">
          <b>{{ shortKey(song.key) }}</b><span>{{ song.tempo_bpm || '' }}</span>
        </span>
        <span class="c-song">
          <RouterLink class="title row-link" :to="{ name: 'song', params: { id: song.id } }">
            <span v-if="isCurrent(song)" class="np-eq" :class="{ on: pb.playing.value }"
              :title="pb.playing.value ? 'Playing' : 'Loaded in the player'"><i></i><i></i><i></i></span>{{ song.title }}</RouterLink>
          <span class="artist">{{ song.artist || '-' }}</span>
        </span>
        <span class="c-key"><span v-if="song.key" class="kbadge">{{ song.key }}</span><span v-else class="muted">-</span></span>
        <span class="c-bpm num">{{ song.tempo_bpm || '-' }}</span>
        <span class="c-time num" :title="song.time_signatures">{{ song.time_signatures || '-' }}</span>
        <span class="c-back" :class="{ 'has-backing': trackCount(song) > 0 }" :title="backingTitle(song)">
          <template v-if="trackCount(song) > 1"><Icon name="note" /> {{ trackCount(song) }} stems</template>
          <template v-else-if="trackCount(song) === 1"><Icon name="check" /> backing</template>
          <span v-else class="muted">-</span>
        </span>
        <span class="c-tags" @click.stop>
          <span v-for="t in song.shared_tags" :key="t.owner + ':' + t.tag" class="stag shared" :title="'Shared by ' + t.owner">{{ t.tag }}</span>
          <span v-for="t in song.tags" :key="t" class="stag">
            {{ t }}<button v-if="!(song.tags_by && song.tags_by[t])" class="stag-x" @click="removeTag(song, t)" title="Remove tag">×</button>
          </span>
          <template v-if="!auth.enabled || auth.user">
            <input v-if="editingTagsId === song.id" class="stag-input" v-focus
              @keydown.enter="addTag(song, $event.target.value)" @keydown.esc="cancelAddTag()"
              @blur="addTag(song, $event.target.value)" placeholder="tag…" />
            <button v-else class="stag-add" @click="editingTagsId = song.id" title="Add tag">+</button>
          </template>
        </span>
        <span class="c-act">
          <button class="act play" @click="playFromList(song)" :disabled="busyId === song.id" :title="'Play ' + song.title" aria-label="Play">
            <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><polygon points="6 4 20 12 6 20" /></svg>
          </button>
          <button class="act" :class="{ done: queuedId === song.id }" @click="queueFromList(song)"
            :title="queuedId === song.id ? 'Added to the playlist' : 'Add to playlist'" aria-label="Add to playlist">
            <svg v-if="queuedId === song.id" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="4 12 10 18 20 6" /></svg>
            <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M3 6h12M3 12h12M3 18h8M18 14v8M14 18h8" /></svg>
          </button>
        </span>
      </div>
    </div>

    <div class="pager" v-if="result.total > limit">
      <button :disabled="offset === 0" @click="page(-1)">Previous</button>
      <span class="muted">{{ pageInfo() }}</span>
      <button :disabled="offset + limit >= result.total" @click="page(1)">Next</button>
    </div>
  </div>
</template>

<style scoped>
.lib { display: flex; flex-direction: column; gap: 16px; }
.lib-head { display: flex; flex-wrap: wrap; align-items: baseline; gap: 14px; }
.lib-head h1 { margin: 0; font-family: var(--display); font-size: 32px; font-weight: 700; letter-spacing: -0.5px; }
.lib-count { font-size: 14px; }
.upload-btn {
  margin-left: auto; align-self: center; padding: 9px 16px; border-radius: 10px; cursor: pointer;
  background: var(--accent); color: var(--on-accent); font-size: 14px; font-weight: 600;
}
.upload-btn:hover { filter: brightness(1.08); }
.upload-btn.busy { opacity: .6; cursor: progress; }

.search-bar {
  display: flex; align-items: center; gap: 12px; height: 50px; padding: 0 14px 0 16px;
  border-radius: 14px; background: var(--card); border: 1px solid var(--border-strong); cursor: text;
}
.search-bar:focus-within { border-color: var(--accent); }
.search-bar svg { width: 20px; height: 20px; color: var(--muted); flex: none; }
.search-bar input { flex: 1; min-width: 0; height: 100%; font-size: 16px; background: none; border: none; padding: 0; outline: none; }
.search-bar kbd {
  font: 12px var(--mono); padding: 2px 8px; border-radius: 6px; color: var(--muted);
  border: 1px solid var(--border-strong); border-bottom-width: 2px;
}

.lib-tags { display: none; flex-wrap: wrap; gap: 6px; }
.lib-tags.always { display: flex; }

.chips { position: relative; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.chip { min-height: 32px; font-size: 13px; border-radius: 999px; }
.chip.add { padding: 6px 12px; background: none; border: 1px dashed var(--border-strong); color: var(--muted); }
.chip.add:hover { color: var(--fg); border-color: var(--accent); }
.chip.on { display: inline-flex; align-items: center; border: 1px solid var(--accent); background: var(--active-bg); }
.chip.on button { background: none; border: none; color: var(--accent); font-size: 13px; }
.chip-main { padding: 6px 4px 6px 12px; border-radius: 999px 0 0 999px; }
.chip-x { padding: 6px 10px 6px 6px; border-radius: 0 999px 999px 0; font-size: 15px !important; line-height: 1; }
.chip-x:hover { color: var(--fg) !important; }
.sort { margin-left: auto; display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--muted); }
.sort select { padding: 6px 8px; font-size: 13px; }
.pop-veil { position: fixed; inset: 0; z-index: 19; }
.pop {
  position: absolute; top: calc(100% + 8px); left: 0; z-index: 20; padding: 14px 16px;
  background: var(--card); border: 1px solid var(--border-strong); border-radius: 12px;
  box-shadow: 0 16px 40px var(--shade-2);
}
.pop label { display: flex; align-items: center; gap: 10px; font-size: 13px; color: var(--muted); }
.tempo-val { font-family: var(--mono); color: var(--fg); min-width: 70px; }

.results { border: 1px solid var(--border); border-radius: 14px; overflow: hidden; }
.lrow {
  position: relative;
  display: grid; grid-template-columns: 40px minmax(0, 2.4fr) 110px 64px 80px 100px minmax(0, 1.4fr) 76px;
  gap: 12px; align-items: center; padding: 9px 16px; border-top: 1px solid var(--border);
}
/* the title link covers the whole row (Ctrl/middle-click, keyboard); the other
   controls sit above it */
.row-link::after { content: ''; position: absolute; inset: 0; border-radius: inherit; }
.row-link:focus-visible { outline: none; }
.row-link:focus-visible::after { outline: 2px solid var(--accent); outline-offset: -2px; }
.c-star, .c-tags, .c-act { position: relative; z-index: 1; }
.c-act { display: flex; justify-content: flex-end; gap: 6px; opacity: 0; transition: opacity .1s; }
.lrow:hover .c-act, .lrow:focus-within .c-act { opacity: 1; }
.act { width: 32px; height: 32px; padding: 0; border-radius: 50%; display: flex; align-items: center; justify-content: center;
  background: none; border: 1px solid var(--border-strong); color: var(--fg); }
.act svg { width: 15px; height: 15px; }
.act.play { background: var(--accent); border-color: var(--accent); color: var(--on-accent); }
.act.play svg { width: 13px; height: 13px; margin-left: 2px; }
.act.done { color: var(--accent); border-color: var(--accent); }
.lrow:hover { background: var(--card); }
.lrow.head {
  border-top: none; padding: 11px 16px; background: var(--sidebar); cursor: default;
  font-size: 11px; font-weight: 600; color: var(--muted);
}
.lrow.head:hover { background: var(--sidebar); }
.sortable { cursor: pointer; }
.sortable:hover { color: var(--fg); }
.sort-mark { color: var(--accent); }
.lrow.current { background: var(--active-bg); box-shadow: inset 3px 0 0 var(--accent); }
.lrow.current .title { color: var(--accent); }

.c-star { width: 32px; height: 32px; padding: 0; display: flex; align-items: center; justify-content: center;
  background: none; border: none; font-size: 18px; }
.c-song { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.lrow.head .c-song { flex-direction: row; gap: 4px; }
.title, .artist { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.title { display: block; font-weight: 600; font-size: 15px; color: var(--fg); }
.artist { font-size: 13px; color: var(--muted); }
.kbadge { font-size: 12px; font-weight: 600; padding: 3px 8px; border-radius: 6px; background: var(--chip-bg); white-space: nowrap; }
.num { font-family: var(--mono); font-size: 13px; color: var(--muted); font-variant-numeric: tabular-nums; }
.c-bpm { text-align: right; color: var(--fg); }
.c-time { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.c-back { font-size: 12px; white-space: nowrap; color: var(--muted); }
.c-back.has-backing { color: var(--accent); }
.ktile { display: none; }

.np-eq { display: inline-flex; align-items: flex-end; gap: 2px; height: 11px; margin-right: 7px; }
.np-eq i { width: 3px; height: 11px; transform: scaleY(.36); transform-origin: bottom; background: var(--accent); border-radius: 1px; }
.np-eq.on i { animation: np-eq .9s ease-in-out infinite alternate; }
.np-eq.on i:nth-child(2) { animation-delay: -.3s; }
.np-eq.on i:nth-child(3) { animation-delay: -.6s; }
@keyframes np-eq { from { transform: scaleY(.27); } to { transform: scaleY(1); } }
@media (prefers-reduced-motion: reduce) { .np-eq.on i { animation: none; transform: scaleY(.73); } }

.lrow.skel { cursor: default; }
.lrow.skel:hover { background: none; }
.sk-sub { height: 8px; margin-top: 4px; }

.empty { display: flex; flex-direction: column; align-items: center; gap: 6px; padding: 44px 20px; text-align: center; }
.empty p { margin: 0; max-width: 360px; }
.empty-ico { width: 34px; height: 34px; color: var(--accent); margin-bottom: 6px; }
.empty-title { font-weight: 600; font-size: 16px; }
.empty .btn { margin-top: 12px; padding: 7px 14px; border-radius: 8px; border: 1px solid var(--accent);
  color: var(--accent); font-size: 14px; }
.empty .btn:hover { background: var(--accent); color: var(--on-accent); }

.pager { display: flex; align-items: center; justify-content: center; gap: 16px; font-size: 13px; }

/* phone: key tile, title/artist, backing (the mobile design) */
@media (max-width: 640px) {
  .lib { gap: 12px; }
  .lib-head h1 { font-size: 26px; }
  .upload-btn { padding: 8px 14px; }
  .search-bar { height: 46px; }
  .search-bar kbd { display: none; }
  .lib-tags { display: flex; flex-wrap: nowrap; overflow-x: auto; scrollbar-width: none; }
  .lib-tags .tag-pill { flex: none; padding: 6px 12px; font-size: 13px; }
  .sort { margin-left: 0; }
  .results { border: none; border-radius: 0; margin: 0 -12px; }
  .lrow { grid-template-columns: 44px minmax(0, 1fr) auto; gap: 12px; padding: 10px 12px; }
  .lrow.head, .c-star, .c-key, .c-bpm, .c-time, .c-tags, .c-act { display: none; }
  .ktile {
    display: flex; flex-direction: column; align-items: center; justify-content: center;
    width: 44px; height: 44px; border-radius: 10px; background: var(--chip-bg);
  }
  .ktile b { font-family: var(--display); font-size: 15px; }
  .ktile span { font: 10px var(--mono); color: var(--muted); }
  .lrow.current .ktile b { color: var(--accent); }
  .c-back { font-size: 11px; }
}
</style>
