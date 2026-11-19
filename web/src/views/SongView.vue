<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { getSong, getAnnotations, getFacets, setStar, setSongTags, setSongSharedTag, setTranspose, setNote, putMyPref, deleteMyPref, recacheSong, createShare, revokeShare, acceptPrefRequest, rejectPrefRequest } from '../api.js'
import { auth } from '../auth.js'
import { enqueue, setCurrentTranspose } from '../player.js'
import { addRecent, loadFacets, openShare } from '../ui.js'
import SongSheet from '../components/SongSheet.vue'
import Icon from '../components/Icon.vue'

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
    addRecent(id, song.value.metadata || {})
    starred.value = !!song.value.starred
    tags.value = song.value.tags || []
    tagsBy.value = song.value.tags_by || {}
    sharedTags.value = song.value.shared_tags || []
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

// --- personal tags: each user has their own set; nobody else sees them -------
const tags = ref([])
// own tags another user put on this song (tag -> user): only they take them off
const tagsBy = ref({})
const me = computed(() => auth.user || 'local')
const addingTag = ref(false)
const tagSuggestions = ref([]) // the caller's existing tags, for the datalist
// Tags other users shared with the caller: [{ tag, owner }] on this song, and
// every one the caller can reach (offered in the datalist as "tag (owner)").
const sharedTags = ref([])
const sharedChoices = ref([])
const sharedLabel = (t) => `${t.name || t.tag} (${t.owner})`
async function setShared(t, on) {
  try {
    sharedTags.value = (await setSongSharedTag(props.id, t.owner, t.name || t.tag, on)).shared_tags || []
    loadFacets()
  } catch (e) { error.value = String(e) }
}
let cancelingTag = false
async function openTagInput() {
  addingTag.value = true
  if (!tagSuggestions.value.length) {
    try {
      const f = await getFacets()
      tagSuggestions.value = (f.tags || []).map((t) => t.name)
      sharedChoices.value = f.shared_tags || []
    } catch { /* no suggestions */ }
  }
}
async function saveTags(next) {
  const prev = tags.value
  tags.value = next
  try {
    const r = await setSongTags(props.id, next)
    tags.value = r.tags || []
    tagsBy.value = r.tags_by || {}
  } catch (e) { tags.value = prev; error.value = String(e) }
}
function addTag(name) {
  // Escape removes the focused input, which fires a blur first: skip that commit.
  if (cancelingTag) { cancelingTag = false; return }
  addingTag.value = false
  const t = String(name || '').trim()
  const shared = sharedChoices.value.find((s) => sharedLabel(s) === t)
  if (shared) { setShared(shared, true); return }
  if (!t || tags.value.some((x) => x.toLowerCase() === t.toLowerCase())) return
  saveTags([...tags.value, t])
}
function cancelTag() { cancelingTag = true; addingTag.value = false }
function removeTag(t) { saveTags(tags.value.filter((x) => x !== t)) }

// --- admin actions (JSON, share link, clear cache) behind one "..." menu ------
const adminOpen = ref(false)
function onDocClick(e) {
  if (adminOpen.value && !e.target.closest('.admin-wrap')) adminOpen.value = false
}
onMounted(() => document.addEventListener('click', onDocClick))
onUnmounted(() => document.removeEventListener('click', onDocClick))
function adminAction(fn) { adminOpen.value = false; fn() }

// Transpose applies locally right away and persists as the caller's personal
// overlay — read-only users included (the shared default is admin-promoted).
async function setTransposeLocal(n) {
  if (!song.value) return
  song.value.transpose = n
  setCurrentTranspose(props.id, n)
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
// "Young the Giant ( 2010 )" -> "Young the Giant (2010)"
function tidyAlbum(a) { return a.replace(/\(\s+/g, '(').replace(/\s+\)/g, ')') }
// opened from a direct link or bookmark: no in-app page to go back to
function goBack() {
  if (window.history.state && window.history.state.back) router.back()
  else router.push('/')
}
</script>

<template>
  <a class="back muted" href="#" @click.prevent="goBack">‹ Back</a>
  <div v-if="loading" class="song-skel" aria-busy="true">
    <i class="sk sk-h1" />
    <i class="sk" style="width: 140px" />
    <div class="sk-sheet">
      <i v-for="n in 12" :key="n" class="sk sk-bar" />
    </div>
    <p class="muted small">Converting song…</p>
  </div>
  <div v-else-if="error" class="state"><Icon name="warn" /> {{ error }}</div>
  <template v-else-if="song">
    <!-- admin preview of a requested setup: listen first, then decide -->
    <div v-if="previewAs" class="preview-banner">
      <span class="pb-icon"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 14v-2a8 8 0 0 1 16 0v2" /><rect x="3" y="14" width="4" height="6" rx="1.5" /><rect x="17" y="14" width="4" height="6" rx="1.5" /></svg></span>
      <span>Previewing <b>{{ previewAs }}</b>'s setup: listen to the song, then decide.</span>
      <span class="pb-actions">
        <button class="pb-accept" :disabled="previewBusy" @click="acceptPreview"
          title="Make this user's mix/FX, sync, volumes and transpose the song default">Accept as default</button>
        <button class="pb-reject" :disabled="previewBusy" @click="rejectPreview">Reject</button>
        <button class="pb-quit" :disabled="previewBusy" @click="router.replace({ path: route.path })">Leave preview</button>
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
      ><Icon name="star" :filled="starred" /></span>
      <span class="top-actions">
        <button class="ico" :class="{ on: queued }" @click="addToQueue"
          :title="queued ? 'Added to the playlist' : 'Add to playlist (plays after the current song)'">
          <svg aria-hidden="true" v-if="!queued" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M3 6h12" /><path d="M3 12h12" /><path d="M3 18h8" /><path d="M18 14v8" /><path d="M14 18h8" />
          </svg>
          <svg aria-hidden="true" v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="4 12 10 18 20 6" />
          </svg>
        </button>
        <a class="ico" :href="'/api/songs/' + encodeURIComponent(id) + '/download'" download title="Download source file">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" /><polyline points="7 10 12 15 17 10" /><line x1="12" y1="15" x2="12" y2="3" />
          </svg>
        </a>
        <span v-if="auth.admin" class="admin-wrap">
          <button class="ico" :class="{ on: adminOpen, spin: recaching }" @click="adminOpen = !adminOpen" title="Admin actions" aria-haspopup="menu">
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="currentColor" stroke="none">
              <circle cx="5" cy="12" r="1.8" /><circle cx="12" cy="12" r="1.8" /><circle cx="19" cy="12" r="1.8" />
            </svg>
          </button>
          <div v-if="adminOpen" class="admin-menu" role="menu">
            <div class="admin-label">Admin</div>
            <button role="menuitem" @click="adminAction(showJson)" :disabled="jsonBusy">Show the JSON</button>
            <button role="menuitem" @click="adminAction(createOrCopyShare)">{{ shareToken ? 'Public share link' : 'Create a public link' }}</button>
            <button role="menuitem" @click="adminAction(refreshCache)" :disabled="recaching">Clear the cache (re-parse)</button>
          </div>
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
      </span>
    </div>
    <div class="muted byline" v-if="song.metadata.artist || song.metadata.album">{{ song.metadata.artist }}<span v-if="song.metadata.album" class="album">{{ tidyAlbum(song.metadata.album) }}</span></div>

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
    >
      <template #tags>
        <div class="song-tags">
          <span v-for="t in tags" :key="t" class="stag">{{ t }}<button v-if="auth.canWrite" class="stag-x stag-share" @click="openShare(t)" :title="'Share ' + t + ' with other users'">
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><circle cx="9" cy="8" r="3.2" /><path d="M3 20a6 6 0 0 1 12 0" /><path d="M16 5.2a3.2 3.2 0 0 1 0 5.6" /><path d="M18 14.5a6 6 0 0 1 3 5.5" /></svg>
          </button><button v-if="!tagsBy[t]" class="stag-x" @click="removeTag(t)" :title="'Remove ' + t">×</button><span
            v-else class="stag-owner" :title="'Put here by ' + tagsBy[t] + ': only they can take it off'">{{ tagsBy[t] }}</span></span>
          <span v-for="t in sharedTags" :key="t.owner + ':' + t.tag" class="stag shared" :title="'Shared by ' + t.owner">{{ t.tag }} <span class="stag-owner">{{ t.owner }}</span><button
            v-if="auth.canWrite && t.by === me" class="stag-x" @click="setShared(t, false)" :title="'Take this song off ' + t.tag">×</button></span>
          <input v-if="addingTag" class="stag-input" list="my-tags" v-focus placeholder="tag…"
            @keydown.enter="addTag($event.target.value)" @keydown.esc="cancelTag()" @blur="addTag($event.target.value)" />
          <button v-else class="tag-new" @click="openTagInput" title="Your personal tags (only you see them)">+ tag</button>
          <datalist id="my-tags">
            <option v-for="t in tagSuggestions" :key="t" :value="t" />
            <option v-for="t in sharedChoices" :key="sharedLabel(t)" :value="sharedLabel(t)" />
          </datalist>
        </div>
      </template>
    </SongSheet>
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
  background: var(--scrim); outline: none; }
.json-box { width: min(1000px, 94vw); height: 85vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  box-shadow: 0 20px 60px var(--shade-3); }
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
.pb-accept { border-color: var(--ok) !important; color: var(--ok) !important; }
.pb-accept:hover:not(:disabled) { background: var(--ok) !important; color: var(--ink-on-color) !important; }
.pb-reject { border-color: var(--danger) !important; color: var(--danger) !important; }
.pb-reject:hover:not(:disabled) { background: var(--danger) !important; color: var(--on-fill) !important; }
.song-title { display: flex; align-items: center; gap: 12px; margin: 8px 0 0; }
/* phone: let the title row wrap — overflowing past the viewport would widen
   the page layout and zoom the whole app out */
@media (max-width: 640px) {
  .song-title { flex-wrap: wrap; gap: 8px; }
  }
.song-title h1 { margin: 0; overflow-wrap: break-word; min-width: 0; }
.star { cursor: pointer; color: var(--muted); font-size: 24px; line-height: 1; }
.star:hover, .star.on { color: var(--accent); }

.top-actions { display: flex; gap: 8px; }
.top-actions .ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 6px; background: transparent; border: 1px solid transparent; color: var(--muted);
  text-decoration: none; cursor: pointer;
}
.top-actions .ico:hover { color: var(--fg); background: var(--border); }
.top-actions .ico svg { width: 18px; height: 18px; display: block; }
.top-actions .ico.on { color: var(--accent); }
.admin-wrap { position: relative; display: inline-flex; }
.admin-menu { position: absolute; right: 0; top: 36px; z-index: 20; min-width: 210px; padding: 4px;
  background: var(--card); border: 1px solid var(--border); border-radius: 8px; box-shadow: 0 8px 24px var(--shade-2); }
.admin-menu button { display: block; width: 100%; text-align: left; background: none; border: none; border-radius: 5px;
  padding: 7px 10px; color: var(--fg); cursor: pointer; font-size: 13px; }
.admin-menu button:hover:not(:disabled) { background: var(--bg); }
.admin-label { color: var(--muted); font-size: 10px; padding: 4px 10px 2px; }
.byline .album { margin-left: 10px; padding-left: 10px; border-left: 1px solid var(--border); opacity: .8; }
.song-tags { display: flex; gap: 6px; align-items: center; flex-wrap: wrap; }
.song-tags .stag { padding: 3px 4px 3px 10px; border-radius: 14px; border-color: var(--accent); background: var(--active-bg);
  color: var(--accent); font-size: 12px; }
.song-tags .stag-x { color: var(--accent); }
.song-tags .stag-share { display: inline-flex; align-items: center; opacity: .65; }
.song-tags .stag-share:hover { opacity: 1; }
.song-tags .stag-share svg { width: 12px; height: 12px; }
.song-tags .stag-owner { opacity: .7; font-size: 11px; }
.tag-new { min-height: 32px; margin-block: -5px; font-size: 12px; padding: 3px 10px; border: 1px dashed var(--border-strong); border-radius: 14px; background: none; color: var(--muted); cursor: pointer; }
.tag-new:hover { border-color: var(--accent); color: var(--accent); }
.share-pop { position: absolute; right: 0; top: 36px; z-index: 20; width: 300px; padding: 12px;
  background: var(--card); border: 1px solid var(--border); border-radius: 10px; box-shadow: 0 6px 24px var(--shade-2); }
.share-title { font-size: 12px; color: var(--muted); margin-bottom: 8px; }
.share-url { width: 100%; font-size: 12px; padding: 5px 7px; background: var(--bg); border: 1px solid var(--border); border-radius: 6px; }
.share-actions { display: flex; gap: 8px; margin-top: 10px; }
.share-actions button { padding: 4px 10px; font-size: 13px; cursor: pointer; }
.share-actions .danger { color: var(--danger); }

/* reaches SongNote: its root element is .note-panel */
.note-panel {
  margin: 14px 0 6px;
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 10px 14px;
  background: var(--card);
}
</style>
