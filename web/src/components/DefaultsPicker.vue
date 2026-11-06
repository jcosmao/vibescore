<script setup>
// Admin modal: per-user practice overlays for one song, kind by kind. Lists
// every user's saved version next to the current shared default and lets the
// admin promote one version as the new default (the value every user without
// an override of their own gets).
import { ref, watch, onMounted } from 'vue'
import { allUserPrefs, setPrefDefault, deleteMyPref } from '../api.js'
import { auth } from '../auth.js'

const props = defineProps({ songId: { type: [String, Number], required: true } })
const emit = defineEmits(['close', 'changed'])

const KINDS = [
  { key: 'midi_mix', label: 'MIDI mix + FX' },
  { key: 'sync', label: 'Backing sync' },
  { key: 'backing', label: 'Stem volumes' },
  { key: 'transpose', label: 'Transpose' },
  { key: 'note', label: 'Note' },
]
const kind = ref('midi_mix')
const loading = ref(false)
const err = ref('')
const versions = ref([])
const current = ref(null) // the shared default, for comparison
const busy = ref('') // user whose promote is in flight

async function load() {
  loading.value = true
  err.value = ''
  try {
    const r = await allUserPrefs(props.songId, kind.value)
    versions.value = r.versions || []
    current.value = r.default ?? null
  } catch (e) {
    err.value = String(e?.message || e)
    versions.value = []
    current.value = null
  } finally {
    loading.value = false
  }
}
onMounted(load)
watch(kind, load)

async function promote(user) {
  busy.value = user
  err.value = ''
  try {
    await setPrefDefault(props.songId, kind.value, user)
    await load()
    emit('changed')
  } catch (e) {
    err.value = String(e?.message || e)
  } finally {
    busy.value = ''
  }
}
async function resetMine() {
  err.value = ''
  try {
    await deleteMyPref(props.songId, kind.value)
    await load()
    emit('changed')
  } catch (e) {
    err.value = String(e?.message || e)
  }
}
function pretty(v) {
  if (v == null || v === '') return '—'
  try { return JSON.stringify(typeof v === 'string' ? JSON.parse(v) : v, null, 1) } catch { return String(v) }
}
function hasMine() { return versions.value.some((v) => v.user === auth.user) }
</script>

<template>
  <Teleport to="body">
    <div class="dp-veil" @mousedown.self="emit('close')" @keydown.esc="emit('close')">
      <div class="dp-modal">
        <div class="dp-head">
          <strong>Song defaults</strong>
          <span class="muted small">promote one user's settings as the shared default</span>
          <button class="dp-close" @click="emit('close')" title="Close">×</button>
        </div>
        <div class="dp-tabs">
          <button v-for="k in KINDS" :key="k.key" :class="{ on: kind === k.key }" @click="kind = k.key">
            {{ k.label }}</button>
        </div>
        <div v-if="err" class="dp-err">{{ err }}</div>
        <div v-if="loading" class="muted small dp-pad">loading…</div>
        <template v-else>
          <div class="dp-row dp-default">
            <span class="dp-user">shared default</span>
            <pre class="dp-json">{{ pretty(current) }}</pre>
          </div>
          <div v-if="!versions.length" class="muted small dp-pad">
            No user has saved a personal version of this yet.
          </div>
          <div class="dp-row" v-for="v in versions" :key="v.user">
            <span class="dp-user">{{ v.user }}<b v-if="v.user === auth.user"> (you)</b></span>
            <pre class="dp-json">{{ pretty(v.json) }}</pre>
            <button class="dp-apply" :disabled="busy === v.user" @click="promote(v.user)"
              title="Every user without their own override will get this">
              {{ busy === v.user ? '…' : 'set as default' }}</button>
          </div>
          <div class="dp-foot" v-if="hasMine()">
            <button class="dp-reset" @click="resetMine" title="Drop your personal override — back to the shared default">
              reset my override</button>
          </div>
        </template>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.dp-veil { position: fixed; inset: 0; z-index: 90; background: rgba(0,0,0,.45);
  display: flex; align-items: center; justify-content: center; }
.dp-modal { width: min(680px, 94vw); max-height: 78vh; overflow-y: auto;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px;
  box-shadow: 0 12px 40px rgba(0,0,0,.5); padding: 14px; font-size: 13px; color: var(--fg); }
.dp-head { display: flex; align-items: baseline; gap: 10px; margin-bottom: 10px; }
.dp-close { margin-left: auto; background: none; border: none; color: var(--muted); font-size: 20px; cursor: pointer; }
.dp-close:hover { color: var(--fg); }
.dp-tabs { display: flex; gap: 6px; flex-wrap: wrap; margin-bottom: 10px; }
.dp-tabs button { font-size: 12px; padding: 4px 12px; border-radius: 999px; cursor: pointer;
  border: 1px solid var(--border); background: var(--bg); color: var(--muted); }
.dp-tabs button.on { background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 600; }
.dp-err { color: var(--danger); margin-bottom: 8px; }
.dp-pad { padding: 6px 2px; }
.dp-row { display: flex; align-items: flex-start; gap: 10px; padding: 7px 4px;
  border-top: 1px solid var(--border); }
.dp-default .dp-user { color: var(--accent); }
.dp-user { flex: none; width: 130px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; }
.dp-user b { color: var(--accent); font-weight: 600; }
.dp-json { flex: 1; min-width: 0; max-height: 130px; overflow: auto; margin: 0;
  background: var(--bg); border: 1px solid var(--border); border-radius: 6px;
  padding: 6px 8px; font-size: 11px; line-height: 1.35; white-space: pre-wrap; word-break: break-all; }
.dp-apply { flex: none; font-size: 12px; padding: 4px 10px; border-radius: 7px; cursor: pointer;
  border: 1px solid var(--accent); background: none; color: var(--accent); }
.dp-apply:hover:not(:disabled) { background: var(--accent); color: var(--on-accent); }
.dp-foot { border-top: 1px solid var(--border); padding-top: 8px; margin-top: 4px; }
.dp-reset { font-size: 12px; padding: 4px 10px; border-radius: 7px; cursor: pointer;
  border: 1px solid var(--border); background: none; color: var(--muted); }
.dp-reset:hover { color: var(--danger); border-color: var(--danger); }
</style>
