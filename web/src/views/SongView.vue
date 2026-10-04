<script setup>
import { ref, computed, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { getSong, getAnnotations, setStar, setTranspose, setNote, putMyPref, deleteMyPref, recacheSong, createShare, revokeShare, acceptPrefRequest, rejectPrefRequest } from '../api.js'
import { auth } from '../auth.js'
import { enqueue } from '../player.js'
import SongSheet from '../components/SongSheet.vue'

const props = defineProps({ id: { type: [String, Number], required: true } })
const router = useRouter()
const route = useRoute()
// Admin preview of a requested setup: /song/:id?as=<user> loads THAT user's
// overlays (backend gates it to admins) with an accept/reject banner on top.
const previewAs = computed(() => (auth.admin && String(route.query.as || '')) || '')
const previewBusy = ref(false)

const song = ref(null)
const annotations = ref([])
const starred = ref(false)
const loading = ref(true)
const error = ref('')
const sheet = ref(null)

function addNote() { sheet.value?.startNote() }
function addMyNote() { sheet.value?.startMyNote() }

async function saveNote(text) {
  try {
    await setNote(props.id, text)
    song.value = { ...song.value, note: text }
  } catch (e) {
    error.value = String(e)
  }
}

// The caller's PRIVATE note (per-user pref kind 'note'); empty text deletes it.
const myNote = computed(() => song.value?.prefs?.note?.note || '')
async function saveMyNote(text) {
  try {
    const prefs = { ...(song.value.prefs || {}) }
    if (text.trim() === '') {
      await deleteMyPref(props.id, 'note')
      delete prefs.note
    } else {
      await putMyPref(props.id, 'note', { note: text })
      prefs.note = { note: text }
    }
    song.value = { ...song.value, prefs }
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
    song.value = await getSong(id, previewAs.value)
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

// Transpose applies locally right away and persists as the caller's personal
// overlay — read-only users included (the shared default is admin-promoted).
async function setTransposeLocal(n) {
  if (!song.value) return
  // Mutate in place: SongSheet (prop) and the global player (which holds this same
  // reactive object as its current song) both follow the transpose live.
  song.value.transpose = n
  try {
    await setTranspose(props.id, n)
  } catch (e) {
    error.value = String(e)
  }
}
// The stepper itself lives on the transport now (beside the tempo, where you
// reach for it while playing); this view still owns the value and persists it.

// Re-parse this one song (drop its JSON cache), e.g. to pick up converter changes
// without a full reindex.
// --- public read-only share -------------------------------------------------
const shareOpen = ref(false)
const shareToken = computed(() => (song.value && song.value.share_token) || '')
const shareUrl = computed(() => (shareToken.value ? window.location.origin + '/share/' + shareToken.value : ''))
const copied = ref(false)
async function createOrCopyShare() {
  shareOpen.value = true
  if (!shareToken.value) {
    try {
      const r = await createShare(props.id)
      song.value = { ...song.value, share_token: r.share_token }
    } catch (e) { error.value = String(e) }
  }
}
async function copyShare() {
  try { await navigator.clipboard.writeText(shareUrl.value); copied.value = true; setTimeout(() => { copied.value = false }, 1500) } catch { /* ignore */ }
}
async function revokeShareLink() {
  try { await revokeShare(props.id); song.value = { ...song.value, share_token: '' }; shareOpen.value = false }
  catch (e) { error.value = String(e) }
}

const recaching = ref(false)
async function refreshCache() {
  if (recaching.value) return
  recaching.value = true
  try { await recacheSong(props.id); await load(props.id) }
  catch (e) { error.value = String(e) }
  finally { recaching.value = false }
}

// add to the playlist without touching current playback; brief check as confirmation
const queued = ref(false)
let queuedTimer = null
function addToQueue() {
  enqueue({ ...song.value, id: Number(props.id) })
  queued.value = true
  clearTimeout(queuedTimer)
  queuedTimer = setTimeout(() => { queued.value = false }, 1200)
}

// raw song JSON (fresh from the API, as cached server-side), syntax-highlighted
const jsonHtml = ref('')
const jsonBusy = ref(false)
const vFocus = { mounted: (el) => el.focus() }
const escHtml = (t) => t.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
function highlightJson(text) {
  return escHtml(text).replace(
    /("(?:\\.|[^"\\])*")(\s*:)?|\b(true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g,
    (m, str, colon, lit) => {
      if (str) return colon ? `<span class="j-key">${str}</span>${colon}` : `<span class="j-str">${str}</span>`
      return `<span class="${lit ? 'j-lit' : 'j-num'}">${m}</span>`
    })
}
async function showJson() {
  if (jsonBusy.value) return
  jsonBusy.value = true
  try { jsonHtml.value = highlightJson(JSON.stringify(await getSong(props.id, previewAs.value), null, 2)) }
  catch (e) { error.value = String(e) }
  finally { jsonBusy.value = false }
}

watch(() => [props.id, previewAs.value], () => load(props.id), { immediate: true })

// Accept/reject the previewed setup, then land back on the plain song page.
async function acceptPreview() {
  previewBusy.value = true
  try {
    await acceptPrefRequest(props.id, previewAs.value)
    await router.replace({ path: route.path })
  } catch (e) {
    error.value = String(e)
  } finally {
    previewBusy.value = false
  }
}
async function rejectPreview() {
  previewBusy.value = true
  try {
    await rejectPrefRequest(props.id, previewAs.value)
    await router.replace({ path: route.path })
  } catch (e) {
    error.value = String(e)
  } finally {
    previewBusy.value = false
  }
}
</script>

<template>
  <a class="back muted" href="#" @click.prevent="router.back()">‹ Back</a>
  <div v-if="loading" class="state">Converting song…</div>
  <div v-else-if="error" class="state">⚠ {{ error }}</div>
  <template v-else-if="song">
    <!-- admin preview of a requested setup: listen first, then decide -->
    <div v-if="previewAs" class="preview-banner">
      <span class="pb-icon">🎧</span>
      <span>Préversion du setup de <b>{{ previewAs }}</b> — écoute le morceau, puis décide.</span>
      <span class="pb-actions">
        <button class="pb-accept" :disabled="previewBusy" @click="acceptPreview"
          title="Promeut mix/FX, sync, volumes, transpose de ce user comme défaut du morceau">✓ Accepter comme défaut</button>
        <button class="pb-reject" :disabled="previewBusy" @click="rejectPreview">✕ Refuser</button>
        <button class="pb-quit" :disabled="previewBusy" @click="router.replace({ path: route.path })">Quitter la préversion</button>
      </span>
    </div>
    <div class="song-title">
      <h1>{{ song.metadata.title }}</h1>
      <!-- starred is PERSONAL state: every authenticated user keeps their own list -->
      <span
        class="star"
        :class="{ on: starred }"
        @click="toggleStar()"
        :title="starred ? 'Remove from your starred songs' : 'Add to your starred songs'"
      >{{ starred ? '★' : '☆' }}</span>
      <span class="top-actions">
        <button v-if="!song.note" class="ico" @click="addNote" :disabled="!auth.canWrite" :title="auth.canWrite ? 'Add a shared note' : 'Read-only access'">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z" />
          </svg>
        </button>
        <button v-if="!myNote" class="ico mynote" @click="addMyNote" title="Ajouter ma note privée (visible par toi seul)">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z" />
            <circle cx="19" cy="19" r="4" fill="currentColor" stroke="none" />
            <path d="M17.3 19h3.4M19 17.3v3.4" stroke="var(--card)" stroke-width="1.4" />
          </svg>
        </button>
        <button v-if="auth.canWrite" class="ico" :class="{ spin: recaching }" @click="refreshCache" :disabled="recaching" title="Re-parse this song (clear its cache)">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M3 12a9 9 0 0 1 15-6.7L21 8" /><path d="M21 3v5h-5" /><path d="M21 12a9 9 0 0 1-15 6.7L3 16" /><path d="M3 21v-5h5" />
          </svg>
        </button>
        <button class="ico" :class="{ on: queued }" @click="addToQueue"
          :title="queued ? 'Added to the playlist' : 'Add to playlist (plays after the current song)'">
          <svg v-if="!queued" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M3 6h12" /><path d="M3 12h12" /><path d="M3 18h8" /><path d="M18 14v8" /><path d="M14 18h8" />
          </svg>
          <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="4 12 10 18 20 6" />
          </svg>
        </button>
        <button class="ico" @click="showJson" :disabled="jsonBusy" title="Show this song's JSON">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M8 3H7a2 2 0 0 0-2 2v5a2 2 0 0 1-2 2 2 2 0 0 1 2 2v5a2 2 0 0 0 2 2h1" /><path d="M16 21h1a2 2 0 0 0 2-2v-5a2 2 0 0 1 2-2 2 2 0 0 1-2-2V5a2 2 0 0 0-2-2h-1" />
          </svg>
        </button>
        <span v-if="auth.canWrite" class="share-wrap">
          <button class="ico" :class="{ on: shareToken }" @click="createOrCopyShare" :title="shareToken ? 'Public share link' : 'Create public read-only link'">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <circle cx="18" cy="5" r="3" /><circle cx="6" cy="12" r="3" /><circle cx="18" cy="19" r="3" />
              <line x1="8.6" y1="13.5" x2="15.4" y2="17.5" /><line x1="15.4" y1="6.5" x2="8.6" y2="10.5" />
            </svg>
          </button>
          <div v-if="shareOpen && shareToken" class="share-pop" @click.stop>
            <div class="share-title">Public read-only link</div>
            <input class="share-url" :value="shareUrl" readonly @focus="$event.target.select()" />
            <div class="share-actions">
              <button @click="copyShare">{{ copied ? 'Copied!' : 'Copy' }}</button>
              <button class="danger" @click="revokeShareLink">Revoke</button>
              <button @click="shareOpen = false">Close</button>
            </div>
          </div>
        </span>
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
      :my-note="myNote"
      @changed="load(id)"
      @save-note="saveNote"
      @save-my-note="saveMyNote"
      @transpose="setTransposeLocal"
    />
  </template>
  <Teleport to="body">
    <div v-if="jsonHtml" class="json-back" @click.self="jsonHtml = ''" @keydown.esc="jsonHtml = ''" tabindex="-1" v-focus>
      <div class="json-box">
        <div class="json-head">
          <span>Song JSON</span>
          <button class="json-x" @click="jsonHtml = ''" title="Close">×</button>
        </div>
        <pre class="json-pre" v-html="jsonHtml"></pre>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.json-back { position: fixed; inset: 0; z-index: 1100; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); outline: none; }
.json-box { width: min(1000px, 94vw); height: 85vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); }
.json-head { display: flex; align-items: center; padding: 10px 14px; font-weight: 600; color: var(--fg);
  border-bottom: 1px solid var(--border); }
.json-x { margin-left: auto; background: none; border: none; color: var(--muted); font-size: 20px; line-height: 1; cursor: pointer; }
.json-x:hover { color: var(--fg); }
.json-pre { flex: 1; margin: 0; padding: 12px 14px; overflow: auto; font-size: 12px; line-height: 1.45;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--fg); background: var(--bg); }
.json-pre :deep(.j-key) { color: var(--deg-3); }
.json-pre :deep(.j-str) { color: var(--deg-6); }
.json-pre :deep(.j-num) { color: var(--deg-5); }
.json-pre :deep(.j-lit) { color: var(--deg-4); font-weight: 600; }
.preview-banner { display: flex; align-items: center; gap: 10px; flex-wrap: wrap;
  margin: 10px 0 0; padding: 9px 14px; border-radius: 10px; font-size: 13px;
  border: 1px solid var(--accent); background: color-mix(in srgb, var(--accent) 12%, var(--card)); }
.preview-banner b { color: var(--accent); }
.pb-icon { font-size: 16px; }
.pb-actions { margin-left: auto; display: flex; gap: 8px; }
.pb-actions button { font-size: 12px; padding: 4px 10px; border-radius: 7px; cursor: pointer; border: 1px solid var(--border); background: var(--card); color: var(--fg); }
.pb-accept { border-color: #10b981 !important; color: #10b981 !important; }
.pb-accept:hover:not(:disabled) { background: #10b981 !important; color: #fff !important; }
.pb-reject { border-color: #e2555a !important; color: #e2555a !important; }
.pb-reject:hover:not(:disabled) { background: #e2555a !important; color: #fff !important; }
.song-title { display: flex; align-items: center; gap: 12px; margin: 8px 0 0; }
/* phone: let the title row wrap — overflowing past the viewport would widen
   the page layout and zoom the whole app out */
@media (max-width: 640px) {
  .song-title { flex-wrap: wrap; gap: 8px; }
  }
.song-title h1 { margin: 0; }
.star { cursor: pointer; color: var(--muted); font-size: 24px; line-height: 1; }
.star:hover, .star.on { color: var(--accent); }
.star.disabled { opacity: .4; cursor: not-allowed; }

.top-actions { display: flex; gap: 8px; }
.top-actions .ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 6px; background: transparent; border: 1px solid transparent; color: var(--muted);
  text-decoration: none; cursor: pointer;
}
.top-actions .ico:hover { color: var(--fg); background: var(--border); }
.top-actions .ico svg { width: 18px; height: 18px; display: block; }
.top-actions .ico.on { color: var(--accent); }
.share-wrap { position: relative; display: inline-flex; }
.share-pop { position: absolute; right: 0; top: 36px; z-index: 20; width: 300px; padding: 12px;
  background: var(--card); border: 1px solid var(--border); border-radius: 10px; box-shadow: 0 6px 24px rgba(0,0,0,.25); }
.share-title { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); margin-bottom: 8px; }
.share-url { width: 100%; font-size: 12px; padding: 5px 7px; background: var(--bg); border: 1px solid var(--border); border-radius: 6px; }
.share-actions { display: flex; gap: 8px; margin-top: 10px; }
.share-actions button { padding: 4px 10px; font-size: 13px; cursor: pointer; }
.share-actions .danger { color: #e2555a; }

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
