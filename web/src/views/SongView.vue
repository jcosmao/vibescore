<script setup>
import { ref, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { getSong, getAnnotations, setStar, setTranspose, setNote } from '../api.js'
import { auth } from '../auth.js'
import SongSheet from '../components/SongSheet.vue'

const props = defineProps({ id: { type: [String, Number], required: true } })
const router = useRouter()

const song = ref(null)
const annotations = ref([])
const starred = ref(false)
const loading = ref(true)
const error = ref('')
const sheet = ref(null)

const transpose = computed(() => (song.value && song.value.transpose) || 0)

function doPrint() { window.print() }
function addNote() { sheet.value?.startNote() }

async function saveNote(text) {
  try {
    await setNote(props.id, text)
    song.value = { ...song.value, note: text }
  } catch (e) {
    error.value = String(e)
  }
}

async function load(id) {
  loading.value = true
  error.value = ''
  song.value = null
  annotations.value = []
  try {
    song.value = await getSong(id)
    starred.value = !!song.value.starred
    annotations.value = await getAnnotations(id)
  } catch (e) {
    error.value = String(e)
  } finally {
    loading.value = false
  }
}

async function toggleStar() {
  const next = !starred.value
  try {
    await setStar(props.id, next)
    starred.value = next
  } catch (e) {
    error.value = String(e)
  }
}

async function shift(delta) {
  if (!song.value) return
  const n = Math.max(-11, Math.min(11, transpose.value + delta))
  try {
    await setTranspose(props.id, n)
    song.value = { ...song.value, transpose: n }
  } catch (e) {
    error.value = String(e)
  }
}
async function resetTranspose() {
  if (!song.value) return
  try {
    await setTranspose(props.id, 0)
    song.value = { ...song.value, transpose: 0 }
  } catch (e) {
    error.value = String(e)
  }
}

watch(() => props.id, (id) => load(id), { immediate: true })
</script>

<template>
  <a class="back muted" href="#" @click.prevent="router.back()">‹ Back</a>
  <div v-if="loading" class="state">Converting song…</div>
  <div v-else-if="error" class="state">⚠ {{ error }}</div>
  <template v-else-if="song">
    <div class="song-title">
      <h1>{{ song.metadata.title }}</h1>
      <span
        class="star"
        :class="{ on: starred, disabled: !auth.canWrite }"
        @click="auth.canWrite && toggleStar()"
        :title="!auth.canWrite ? 'Read-only access' : starred ? 'Remove from worked-on songs' : 'Mark as worked on'"
      >{{ starred ? '★' : '☆' }}</span>
      <span class="transpose">
        <button @click="shift(-1)" :disabled="!auth.canWrite" :title="auth.canWrite ? 'Transpose down' : 'Read-only access'">−</button>
        <span class="amt" :class="{ on: transpose !== 0, disabled: !auth.canWrite }" @click="auth.canWrite && resetTranspose()" title="Reset">
          {{ transpose > 0 ? '+' + transpose : transpose }}
        </span>
        <button @click="shift(1)" :disabled="!auth.canWrite" :title="auth.canWrite ? 'Transpose up' : 'Read-only access'">+</button>
      </span>
      <span class="top-actions">
        <button v-if="!song.note" class="ico" @click="addNote" :disabled="!auth.canWrite" :title="auth.canWrite ? 'Add a note' : 'Read-only access'">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
        </button>
        <button class="ico" @click="doPrint" title="Print / PDF">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M6 9V3h12v6" /><path d="M6 18H4a2 2 0 0 1-2-2v-4a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2v4a2 2 0 0 1-2 2h-2" /><rect x="6" y="14" width="12" height="7" rx="1" />
          </svg>
        </button>
        <a class="ico" :href="'/api/songs/' + encodeURIComponent(id) + '/download'" download title="Download source file">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" y1="15" x2="12" y2="3" />
          </svg>
        </a>
      </span>
    </div>
    <div class="muted" v-if="song.metadata.artist">{{ song.metadata.artist }}</div>

    <SongSheet
      ref="sheet"
      :song="song"
      :song-id="id"
      :annotations="annotations"
      :note="song.note || ''"
      @changed="load(id)"
      @save-note="saveNote"
    />
  </template>
</template>

<style scoped>
.song-title { display: flex; align-items: center; gap: 12px; margin: 8px 0 0; }
.song-title h1 { margin: 0; }
.star { cursor: pointer; color: var(--muted); font-size: 24px; line-height: 1; }
.star:hover, .star.on { color: var(--accent); }
.star.disabled, .transpose .amt.disabled { opacity: .4; cursor: not-allowed; }
.transpose button:disabled, .top-actions .ico:disabled { opacity: .4; cursor: not-allowed; }
.transpose { display: flex; align-items: center; gap: 6px; margin-left: auto; }
.transpose button {
  width: 28px; height: 28px; padding: 0; font-size: 16px; line-height: 1;
}
.transpose .amt {
  min-width: 28px; text-align: center; font-variant-numeric: tabular-nums;
  color: var(--muted); cursor: pointer; font-weight: 600;
}
.transpose .amt.on { color: var(--accent); }

.transpose { margin-left: auto; }
.top-actions { display: flex; gap: 8px; }
.top-actions .ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 6px; background: transparent; border: 1px solid transparent; color: var(--muted);
  text-decoration: none; cursor: pointer;
}
.top-actions .ico:hover { color: var(--fg); background: var(--border); }
.top-actions .ico svg { width: 18px; height: 18px; display: block; }

.note-panel {
  margin: 14px 0 6px;
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 10px 14px;
  background: var(--card);
}
.note-head { display: flex; align-items: center; gap: 10px; }
.note-title { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); }
.note-edit { margin-left: auto; font-size: 12px; padding: 3px 8px; }
.note-panel textarea { width: 100%; margin-top: 8px; font-family: inherit; font-size: 14px; }
.note-actions { display: flex; gap: 8px; margin-top: 8px; }
.note-empty { font-size: 13px; padding: 2px 0; }
.md { font-size: 14px; line-height: 1.5; }
.md :first-child { margin-top: 4px; }
.md :last-child { margin-bottom: 0; }
.md h1, .md h2, .md h3 { font-size: 1.05em; margin: 10px 0 4px; }
.md code { background: var(--bg); padding: 1px 4px; border-radius: 4px; }
.md pre { background: var(--bg); padding: 8px; border-radius: 6px; overflow-x: auto; }
.md a { color: var(--accent); text-decoration: underline; }
.md ul, .md ol { padding-left: 20px; margin: 4px 0; }
.md blockquote { border-left: 3px solid var(--border); margin: 4px 0; padding-left: 10px; color: var(--muted); }
</style>
