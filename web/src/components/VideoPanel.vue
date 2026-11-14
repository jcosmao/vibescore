<script setup>
// Per-song recorded video memos (the player playing the song). Upload + name +
// play. Folded by default; hidden entirely when there are no videos and the
// viewer can't add any. Playback is a "cinema" overlay: the clip centred over a
// blurred, dimmed backdrop to focus on it. The cinema bar has a −/+ speed
// control (0.25×–2×, pitch preserved) for practising a passage slowed down.
import { ref, computed, watch } from 'vue'
import { uploadVideo, renameVideo, deleteVideo, videoFileUrl, publicVideoFileUrl } from '../api.js'
import { auth } from '../auth.js'
import { askConfirm } from '../dialog.js'

const props = defineProps({
  songId: { type: [String, Number], default: null },
  videos: { type: Array, default: () => [] },
  publicToken: { type: String, default: '' }, // shared read-only view: play-only via /api/public
  embedded: { type: Boolean, default: false }, // inside a tab: no fold header, always open
})
// ANY authenticated user (read-only included) may add their own memo; only the
// uploader — or an admin — may rename/delete it (mirrors the backend ownsVideo).
const canUpload = computed(() => !props.publicToken)
function canEdit(v) {
  if (props.publicToken) return false
  if (!auth.enabled || auth.admin) return true
  return (v.added_by || '') === auth.user
}
// File URL: public token route in the shared view, authed route otherwise.
function fileUrl(v) {
  return props.publicToken ? publicVideoFileUrl(props.publicToken, v.id) : videoFileUrl(props.songId, v.id)
}

const vFocus = { mounted: (el) => el.focus() }
// focus the cinema <video> so the spacebar toggles ITS playback (not the song's)
const vVfocus = { mounted: (el) => setTimeout(() => el.focus(), 0) }
const list = ref([])
watch(() => props.videos, (v) => { list.value = (v || []).slice() }, { immediate: true })

const open = ref(false)        // panel folded state
const busy = ref(false)
const err = ref('')
const active = ref(null)       // the video shown in the cinema overlay
const editingId = ref(null)

// Playback speed for the cinema clip. Persists across clips so you can keep
// working a passage at the same tempo. Pitch is preserved when slowed.
const rate = ref(1.0)
const videoEl = ref(null)
const rateLabel = computed(() => Number.isInteger(rate.value) ? rate.value + '×' : rate.value.toFixed(2) + '×')
function setRate(r) { rate.value = Math.min(2, Math.max(0.25, Math.round(r * 100) / 100)) }
function applyRate() { const el = videoEl.value; if (el) { el.preservesPitch = true; el.playbackRate = rate.value } }
watch(rate, applyRate)

const visible = computed(() => list.value.length > 0 || canUpload.value)

async function onUpload(e) {
  const f = e.target.files && e.target.files[0]
  e.target.value = ''
  if (!f || props.songId == null) return
  busy.value = true; err.value = ''
  try {
    const name = f.name.replace(/\.[^.]+$/, '')
    const v = await uploadVideo(props.songId, f, name)
    list.value.push(v)
    open.value = true
  } catch (e2) { err.value = String(e2?.message || e2) } finally { busy.value = false }
}
async function onRename(v, name) {
  editingId.value = null
  if (name === v.name) return
  v.name = name
  try { await renameVideo(props.songId, v.id, name) } catch (e2) { err.value = String(e2?.message || e2) }
}
async function onDelete(v) {
  if (!await askConfirm('Delete video “' + (v.name || 'clip') + '”?')) return
  try {
    await deleteVideo(props.songId, v.id)
    list.value = list.value.filter((x) => x.id !== v.id)
    if (active.value && active.value.id === v.id) active.value = null
  } catch (e2) { err.value = String(e2?.message || e2) }
}
function play(v) { active.value = v }
function closeCinema() { active.value = null }
function onKey(e) { if (e.key === 'Escape') closeCinema() }
</script>

<template>
  <div class="vpanel" v-if="visible">
    <button v-if="!embedded" class="vhead" @click="open = !open">
      <span class="caret" :class="{ open }">▸</span> Videos
      <span class="count" v-if="list.length">{{ list.length }}</span>
    </button>
    <div class="vbody" v-if="open || embedded">
      <p v-if="err" class="verr">{{ err }}</p>
      <ul class="vlist" v-if="list.length">
        <li v-for="v in list" :key="v.id">
          <button class="vplay" @click="play(v)" title="Play" aria-label="Play">
            <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true"><path d="M8 5.5v13a1 1 0 0 0 1.5.87l11-6.5a1 1 0 0 0 0-1.74l-11-6.5A1 1 0 0 0 8 5.5z" fill="#f5c518"/></svg>
          </button>
          <input v-if="editingId === v.id" class="vname-edit" :value="v.name"
            v-focus @keydown.enter="onRename(v, $event.target.value)" @blur="onRename(v, $event.target.value)" />
          <span v-else class="vname" @click="play(v)">{{ v.name || 'clip' }}</span>
          <span class="spacer" />
          <span v-if="v.added_by" class="vby muted small" :title="'Uploaded by ' + v.added_by">{{ v.added_by }}</span>
          <button v-if="canEdit(v)" class="vbtn" @click="editingId = v.id" title="Rename"><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /></svg></button>
          <button v-if="canEdit(v)" class="vbtn del" @click="onDelete(v)" title="Delete">×</button>
        </li>
      </ul>
      <p v-else class="muted small">No videos yet.</p>
      <label v-if="canUpload" class="vupload" :class="{ busy }">
        {{ busy ? 'Uploading…' : '+ Add video' }}
        <input type="file" accept="video/*" @change="onUpload" :disabled="busy" hidden />
      </label>
    </div>
  </div>

  <!-- cinema overlay -->
  <Teleport to="body">
    <div v-if="active" class="cinema" @click.self="closeCinema" @keydown="onKey" tabindex="-1">
      <div class="cinema-box">
        <div class="cinema-bar">
          <span class="cinema-title">{{ active.name || 'clip' }}</span>
          <div class="cinema-speed" title="Playback speed (pitch preserved)">
            <button class="spd" @click="setRate(rate - 0.05)" :disabled="rate <= 0.25" aria-label="Slower">−</button>
            <span class="spd-val">{{ rateLabel }}</span>
            <button class="spd" @click="setRate(rate + 0.05)" :disabled="rate >= 2" aria-label="Faster">+</button>
          </div>
          <button class="cinema-close" @click="closeCinema" title="Close (Esc)">×</button>
        </div>
        <video ref="videoEl" :src="fileUrl(active)" controls playsinline v-vfocus @canplay.once="$event.target.play().catch(() => {})"
          @loadedmetadata="applyRate"></video>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.vpanel { margin: 8px 0 0; }
.vpanel:has(> .vbody:first-child) { margin: 0; }
.vhead { display: flex; align-items: center; gap: 8px; background: none; border: none; cursor: pointer;
  color: var(--fg); font-size: 14px; font-weight: 600; padding: 4px 0; }
.caret { display: inline-block; transition: transform .15s; color: var(--muted); }
.caret.open { transform: rotate(90deg); }
.count { font-size: 11px; color: var(--muted); border: 1px solid var(--border); border-radius: 10px; padding: 0 6px; }
.vbody { padding: 4px 0 0; }
.verr { color: var(--danger); font-size: 12px; }
.vlist { list-style: none; padding: 0; margin: 0 0 8px; display: flex; flex-direction: column; gap: 4px; }
.vlist li { display: flex; align-items: center; gap: 8px; }
.vplay { display: inline-flex; align-items: center; justify-content: center; flex: none;
  width: 28px; height: 28px; border: none; border-radius: 50%; background: none;
  cursor: pointer; transition: transform .1s, filter .1s; }
.vplay:hover { transform: scale(1.12); filter: drop-shadow(0 0 3px color-mix(in srgb, var(--accent) 60%, transparent)); }
.vplay:active { transform: scale(0.95); }
.vplay svg { display: block; }
.vname { cursor: pointer; }
.vname:hover { color: var(--accent); }
.vname-edit { font-size: 13px; padding: 2px 5px; }
.vby { flex: none; max-width: 90px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.vbtn { background: none; border: 1px solid var(--border); border-radius: 6px; color: var(--muted); cursor: pointer; padding: 1px 7px; }
.vbtn.del:hover { color: var(--danger); border-color: var(--danger); }
.vupload { display: inline-block; padding: 5px 12px; border: 1px dashed var(--border); border-radius: 6px;
  cursor: pointer; font-size: 13px; color: var(--muted); }
.vupload.busy { opacity: .6; pointer-events: none; }

/* cinema overlay: dim + blur the whole page, focus the clip */
.cinema { position: fixed; inset: 0; z-index: 1000; display: flex; align-items: center; justify-content: center;
  background: var(--scrim-strong); padding: 4vh 4vw; }
.cinema-box { width: min(1100px, 92vw); max-height: 92vh; display: flex; flex-direction: column;
  border-radius: 12px; overflow: hidden; box-shadow: 0 30px 90px var(--shade-4); background: var(--well); }
.cinema-bar { display: flex; align-items: center; gap: 10px; padding: 8px 12px; background: var(--card); }
.cinema-title { color: var(--fg); font-weight: 600; }
.cinema-speed { margin-left: auto; display: flex; align-items: center; gap: 6px; }
.cinema-speed .spd { width: 24px; height: 24px; display: inline-flex; align-items: center; justify-content: center;
  border: 1px solid var(--border); border-radius: 6px; background: none; color: var(--fg); cursor: pointer;
  font-size: 16px; line-height: 1; padding: 0; }
.cinema-speed .spd:hover:not(:disabled) { border-color: var(--accent); color: var(--accent); }
.cinema-speed .spd:disabled { opacity: .4; cursor: not-allowed; }
.cinema-speed .spd-val { min-width: 48px; text-align: center; color: var(--fg); font-variant-numeric: tabular-nums; font-size: 13px; }
.cinema-close { background: none; border: none; color: var(--muted); font-size: 22px; cursor: pointer; line-height: 1; }
.cinema-close:hover { color: var(--fg); }
.cinema video { width: 100%; max-height: calc(92vh - 44px); background: var(--well); display: block; }
</style>
