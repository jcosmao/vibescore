<script setup>
// MIDI tab of the configuration page: manage the soundfont library (upload / select default /
// delete) and audition instruments — pick any preset from any font and play test
// notes on a mini keyboard before assigning it to a track in the song view.
import { ref, computed, onMounted, onUnmounted } from 'vue'
import UploadChip from '../components/UploadChip.vue'
import { useUploads } from '../useUploads.js'
import {
  soundfontInfo, selectSoundfont, uploadSoundfont, deleteSoundfont, soundfontJobs,
  soundfontPresets, fetchSoundfontByName, prefetchSoundfont,
  renameSoundfont, setSoundfontTags,
} from '../api.js'
import { createAuditioner } from '../midiPlayer.js'
import { showAlert, askConfirm, askPrompt } from '../dialog.js'

// --- soundfont library -----------------------------------------------------
const sf = ref({ present: false, selected: '', files: [] })
const { uploads: sfUploads, busy: sfBusy, run: runSfUploads } = useUploads()
const convertSf2 = ref(true)
// libvorbis -q:a for the .sf2 -> .sf3 pass. Higher is cleaner and bigger; the
// jump from 5 to 7 roughly doubles the file for a difference most people will
// not hear over a phone, which is the point of compressing at all.
const sfQuality = ref(5)
const SF_QUALITIES = [
  { q: 2, label: '2 — smallest' },
  { q: 5, label: '5 — balanced' },
  { q: 7, label: '7 — high' },
  { q: 10, label: '10 — near-lossless' },
]
function fmtSize(bytes) {
  if (!bytes) return ''
  return bytes >= 1e6 ? (bytes / 1e6).toFixed(1) + ' MB' : Math.round(bytes / 1e3) + ' kB'
}
// How a font is being used: the global default renders every song; an override
// count is the number of saved mixes that pin it to a channel.
function usageOf(f) {
  const n = (sf.value.used || {})[f] || 0
  const out = []
  if (f === sf.value.selected) out.push('default')
  if (n) out.push(n + (n > 1 ? ' overrides' : ' override'))
  return out
}
const sfJobs = ref([])
let jobPoll = null
async function refreshSf() {
  try { const i = await soundfontInfo(true); i.files = i.files || []; sf.value = i } catch { /* ignore */ }
}
async function pollJobs() {
  try {
    const { jobs } = await soundfontJobs()
    sfJobs.value = jobs || []
    const active = sfJobs.value.some((j) => j.state === 'converting')
    if (active && !jobPoll) jobPoll = setInterval(pollJobs, 1000)
    if (!active && jobPoll) { clearInterval(jobPoll); jobPoll = null }
    if (sfJobs.value.some((j) => j.state === 'done')) refreshSf()
  } catch { /* ignore */ }
}
async function onSelectDefault(e) {
  try { await selectSoundfont(e.target.value); await refreshSf(); prefetchSoundfont() }
  catch (err) { showAlert(String(err)) }
}
// every picked file uploads at once, one progress chip each
async function onUpload(e) {
  const files = e.target.files ? Array.from(e.target.files) : []
  e.target.value = ''
  const { results, errors } = await runSfUploads(files, (f, onProgress) => uploadSoundfont(f, convertSf2.value, sfQuality.value, onProgress))
  await refreshSf()
  if (results.some((r) => r && r.converting)) pollJobs() // background jobs started — show their progress
  if (errors.length) showAlert(errors.join('\n'))
}
async function onDelete(name) {
  if (!await askConfirm('Delete soundfont ' + name + '?')) return
  try { await deleteSoundfont(name); await refreshSf(); if (testFont.value === name) testFont.value = '' }
  catch (err) { showAlert(String(err)) }
}
// rename (keeps the extension) — per-song patches referencing the old name
// fall back to the main font until re-picked.
async function onRename(name) {
  const base = name.replace(/\.(sf2|sf3|dls)$/i, '')
  const to = await askPrompt('Rename soundfont (extension is kept):', base)
  if (to == null || !to.trim() || to.trim() === base) return
  try {
    await renameSoundfont(name, to.trim())
    await refreshSf()
    if (testFont.value === name) testFont.value = ''
  } catch (err) { showAlert(String(err)) }
}
// tags: shown as a comma-separated field, committed on Enter/blur. They feed
// the fuzzy instrument search in the song mixer.
const tagsOf = (f) => ((sf.value.tags || {})[f] || []).join(', ')
async function onTags(name, val) {
  const tags = String(val).split(',').map((t) => t.trim()).filter(Boolean)
  if (tags.join(',') === ((sf.value.tags || {})[name] || []).join(',')) return
  try { await setSoundfontTags(name, tags); await refreshSf() }
  catch (err) { showAlert(String(err)) }
}

// --- instrument tester -----------------------------------------------------
const testFont = ref('')        // font being auditioned
const presets = ref([])         // its presets (melodic only)
const presetIdx = ref(0)        // index into presets
const loadingPresets = ref(false)
const audioErr = ref('')
let ctx = null
let aud = null

const curPreset = computed(() => presets.value[presetIdx.value] || null)

async function onPickFont() {
  presets.value = []
  presetIdx.value = 0
  if (!testFont.value) return
  loadingPresets.value = true
  try {
    const d = await soundfontPresets(testFont.value)
    presets.value = (d.presets || []).filter((p) => !p.drum)
  } catch (e) { audioErr.value = String(e?.message || e) } finally { loadingPresets.value = false }
}

async function ensureAudio() {
  if (!ctx) ctx = new (window.AudioContext || window.webkitAudioContext)()
  await ctx.resume()
  if (!aud) aud = await createAuditioner(ctx)
}

// Ensure the current font+preset is loaded and selected, then return ready.
async function armPreset() {
  await ensureAudio()
  const p = curPreset.value
  if (!p) return false
  const buf = await fetchSoundfontByName(testFont.value)
  const offset = await aud.useFont(testFont.value, buf)
  aud.selectPatch(p.bank || 0, p.program || 0, offset)
  return true
}

let armed = ''
async function play(note) {
  audioErr.value = ''
  try {
    const key = testFont.value + ':' + presetIdx.value
    if (armed !== key) { if (!(await armPreset())) return; armed = key }
    aud.noteOn(note, 100)
    setTimeout(() => aud && aud.noteOff(note), 1100)
  } catch (e) { audioErr.value = String(e?.message || e) }
}
async function playChord() {
  audioErr.value = ''
  try {
    const key = testFont.value + ':' + presetIdx.value
    if (armed !== key) { if (!(await armPreset())) return; armed = key }
    for (const n of [60, 64, 67]) aud.noteOn(n, 100) // C major
    setTimeout(() => { if (aud) for (const n of [60, 64, 67]) aud.noteOff(n) }, 1400)
  } catch (e) { audioErr.value = String(e?.message || e) }
}

// one-octave mini keyboard around middle C (C4 = 60)
const keys = [
  { n: 60, label: 'C', black: false }, { n: 61, label: 'C♯', black: true },
  { n: 62, label: 'D', black: false }, { n: 63, label: 'D♯', black: true },
  { n: 64, label: 'E', black: false }, { n: 65, label: 'F', black: false },
  { n: 66, label: 'F♯', black: true }, { n: 67, label: 'G', black: false },
  { n: 68, label: 'G♯', black: true }, { n: 69, label: 'A', black: false },
  { n: 70, label: 'A♯', black: true }, { n: 71, label: 'B', black: false },
  { n: 72, label: 'C', black: false },
]

onMounted(() => { refreshSf(); pollJobs() })
onUnmounted(() => { if (jobPoll) clearInterval(jobPoll); if (aud) aud.destroy(); if (ctx) ctx.close() })
</script>

<template>
  <div class="midi-view">

    <section class="card">
      <h3>Soundfont library</h3>
      <p class="muted small">The default font renders MIDI playback. Any font here can also be borrowed per-track (Font: Instrument) in the song mixer.</p>
      <div class="sf-list" v-if="sf.files.length">
        <div class="sf-row" v-for="f in sf.files" :key="f">
          <label class="rad">
            <input type="radio" name="defsf" :value="f" :checked="f === sf.selected" @change="onSelectDefault" />
            <span>{{ f }}</span>
            <span class="sf-size">{{ fmtSize((sf.sizes || {})[f]) }}</span>
            <span v-for="u in usageOf(f)" :key="u" class="badge" :class="{ dim: u !== 'default' }">{{ u }}</span>
            <span v-if="!usageOf(f).length" class="badge unused" title="Not the default and not pinned by any saved mixer setup">unused</span>
          </label>
          <input class="sf-tags" type="text" :value="tagsOf(f)" placeholder="tags (comma-separated)…"
            title="Tags — searchable in the song mixer's instrument picker"
            @keydown.enter="$event.target.blur()" @blur="onTags(f, $event.target.value)" />
          <button class="link" @click="onRename(f)" title="Rename">
            <svg aria-hidden="true" style="width:13px;height:13px;vertical-align:-2px" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
            </svg></button>
          <button class="link danger" @click="onDelete(f)" title="Delete">
            <svg aria-hidden="true" style="width:13px;height:13px;vertical-align:-2px" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <polyline points="3 6 5 6 21 6" /><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
            </svg></button>
        </div>
      </div>
      <p v-else class="muted">No soundfont installed.</p>
      <div class="row">
        <label class="btn" :class="{ busy: sfBusy }">Upload .sf2/.sf3/.dls
          <input type="file" accept=".sf2,.sf3,.dls" multiple :disabled="sfBusy" @change="onUpload" hidden /></label>
        <label class="chk"><input type="checkbox" v-model="convertSf2" /> Compress .sf2 → .sf3 (background)</label>
        <label class="chk" v-if="convertSf2">Quality
          <select v-model.number="sfQuality" title="libvorbis quality for the .sf3 samples">
            <option v-for="o in SF_QUALITIES" :key="o.q" :value="o.q">{{ o.label }}</option>
          </select>
        </label>
      </div>
      <div class="row upchips" v-if="sfUploads.length">
        <UploadChip v-for="u in sfUploads" :key="u.id" :name="u.name" :pct="u.pct" :phase="u.phase" />
      </div>
      <ul class="jobs" v-if="sfJobs.length">
        <li v-for="j in sfJobs" :key="j.name + j.started" :class="j.state">
          <span v-if="j.state === 'converting'">converting</span><span v-else-if="j.state === 'done'">✓</span><span v-else>✕</span>
          <span>{{ j.name }}</span>
          <span class="st">{{ j.state === 'converting' ? 'compressing…' : (j.state === 'done' ? 'compressed' : ('failed: ' + (j.error || ''))) }}</span>
        </li>
      </ul>
    </section>

    <section class="card">
      <h3>Instrument tester</h3>
      <div class="row">
        <label>Font
          <select v-model="testFont" @change="onPickFont">
            <option value="">Select</option>
            <option v-for="f in sf.files" :key="f" :value="f">{{ f }}</option>
          </select>
        </label>
        <label>Instrument
          <select v-model.number="presetIdx" :disabled="!presets.length">
            <option v-if="loadingPresets" :value="0">loading…</option>
            <option v-for="(p, i) in presets" :key="i" :value="i">{{ p.name }} (bank {{ p.bank }}, prog {{ p.program }})</option>
          </select>
        </label>
        <button @click="playChord" :disabled="!curPreset">▶ Chord</button>
      </div>
      <pre v-if="audioErr" class="err">{{ audioErr }}</pre>
      <div class="kbd" v-if="curPreset">
        <button v-for="k in keys" :key="k.n" class="key" :class="{ black: k.black }"
          @mousedown="play(k.n)" :title="k.label">{{ k.label }}</button>
      </div>
    </section>
  </div>
</template>

<style scoped>
.midi-view { max-width: 760px; }
.card { background: var(--card); border: 1px solid var(--border); border-radius: 8px; padding: 14px 16px; margin: 14px 0; }
.card h3 { margin: 0 0 4px; }
.small { font-size: 12px; }
.row { display: flex; gap: 14px; align-items: center; flex-wrap: wrap; margin: 12px 0; }
.row label { display: flex; gap: 6px; align-items: center; }
.row select { padding: 4px 6px; }
.sf-list { display: flex; flex-direction: column; gap: 4px; margin: 8px 0; }
.sf-row { display: flex; align-items: center; gap: 10px; }
.sf-row .rad { flex: 1 1 auto; min-width: 0; }
.sf-row .sf-tags { flex: 0 1 260px; min-width: 120px; padding: 3px 8px; font-size: 12px;
  background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px; }
.sf-row .sf-tags:focus { border-color: var(--accent); outline: none; }
.rad { display: flex; gap: 8px; align-items: center; cursor: pointer; }
.badge { font-size: 11px; color: var(--accent); border: 1px solid var(--border); border-radius: 4px; padding: 0 5px; }
/* override count: real information, but the default is the one that matters */
.badge.dim { color: var(--fg); opacity: .75; }
/* a font nothing points at — the candidate for deletion, so say it quietly */
.badge.unused { color: var(--muted); opacity: .6; }
.sf-size { font-size: 11px; color: var(--muted); font-variant-numeric: tabular-nums; white-space: nowrap; }
.btn { padding: 6px 12px; border: 1px solid var(--border); border-radius: 6px; cursor: pointer; }
.btn.busy { opacity: 0.6; pointer-events: none; }
.chk { font-size: 13px; }
.link { background: none; border: none; cursor: pointer; }
.link.danger { color: var(--danger); }
.jobs { list-style: none; padding: 0; margin: 8px 0 0; display: flex; flex-direction: column; gap: 4px; font-size: 13px; }
.jobs li { display: flex; align-items: center; gap: 8px; }
.jobs li.error { color: var(--danger); }
.jobs .st { color: var(--muted); }
.err { color: var(--danger); background: var(--bg); border: 1px solid var(--border); padding: 8px; white-space: pre-wrap; font-size: 12px; }
.kbd { display: flex; gap: 2px; margin-top: 12px; }
.key { width: 42px; height: 90px; border: 1px solid var(--border); background: var(--key-white); color: var(--key-white-ink);
  border-radius: 0 0 5px 5px; cursor: pointer; display: flex; align-items: flex-end; justify-content: center; padding-bottom: 6px; font-size: 11px; }
.key.black { background: var(--key-black); color: var(--key-black-ink); }
.key:active { background: var(--accent); color: var(--on-fill); }
</style>
