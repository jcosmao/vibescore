<script setup>
// Global configuration (admin): the default MIDI soundfont and reindexing.
// More settings will land here later.
import { ref, onMounted, onUnmounted } from 'vue'
import { reindex, reindexStatus, clearCache, prefetchSoundfont, soundfontInfo, selectSoundfont, uploadSoundfont, deleteSoundfont, getMidiConfig, setMidiConfig } from '../api.js'
import { auth } from '../auth.js'

// --- MIDI generation defaults ----------------------------------------------
const midiCfg = ref({ engine: 'auto', humanizer: 'v1', musescore: false, gp2midi: false })
async function loadMidiCfg() { try { midiCfg.value = await getMidiConfig() } catch { /* ignore */ } }
onMounted(loadMidiCfg)
async function saveMidiCfg() {
  try { await setMidiConfig({ engine: midiCfg.value.engine, humanizer: midiCfg.value.humanizer }) }
  catch (e) { alert(String(e)) }
}

// --- default soundfont -----------------------------------------------------
const sf = ref({ present: false, selected: '', files: [] })
const sfBusy = ref(false)
async function refreshSf() {
  try { const i = await soundfontInfo(); i.files = i.files || []; sf.value = i } catch { /* ignore */ }
}
onMounted(refreshSf)
async function onSelectSf(e) {
  try { await selectSoundfont(e.target.value); await refreshSf(); prefetchSoundfont() }
  catch (err) { alert(String(err)) }
}
async function onUploadSf(e) {
  const f = e.target.files && e.target.files[0]
  e.target.value = ''
  if (!f) return
  sfBusy.value = true
  try { await uploadSoundfont(f); await refreshSf() }
  catch (err) { alert(String(err)) }
  finally { sfBusy.value = false }
}
async function onDeleteSf() {
  if (!sf.value.selected || !confirm('Delete soundfont ' + sf.value.selected + '?')) return
  try { await deleteSoundfont(sf.value.selected); await refreshSf(); prefetchSoundfont() }
  catch (err) { alert(String(err)) }
}

// --- reindex ---------------------------------------------------------------
const indexing = ref(false)
const idxStats = ref(null)
let poll = null
async function startReindex(full = false) {
  if (indexing.value) return
  if (full && !confirm('Full reindex: re-parse every file and clear caches. Continue?')) return
  try {
    await reindex(full)
    indexing.value = true
    poll = setInterval(checkStatus, 1000)
  } catch (e) { alert(String(e)) }
}
async function checkStatus() {
  try {
    const s = await reindexStatus()
    idxStats.value = s.stats
    if (!s.running) { indexing.value = false; clearInterval(poll); poll = null }
  } catch { /* ignore */ }
}
const clearing = ref(false)
async function doClearCache() {
  if (clearing.value || !confirm('Clear all cached song JSON?')) return
  clearing.value = true
  try { await clearCache() } catch (e) { alert(String(e)) } finally { clearing.value = false }
}
onUnmounted(() => poll && clearInterval(poll))
</script>

<template>
  <div class="config">
    <h2>Configuration</h2>
    <p v-if="!auth.admin" class="muted">Admin access required.</p>

    <template v-else>
      <section>
        <h3>Default MIDI soundfont</h3>
        <p class="muted small">The soundfont used to render MIDI playback (can be overridden per song).</p>
        <div class="row">
          <select v-if="sf.files.length" :value="sf.selected" @change="onSelectSf">
            <option v-for="f in sf.files" :key="f" :value="f">{{ f }}</option>
          </select>
          <span v-else class="muted">no soundfont installed</span>
          <label class="btn" :class="{ busy: sfBusy }">Upload .sf2/.sf3
            <input type="file" accept=".sf2,.sf3" @change="onUploadSf" hidden />
          </label>
          <button v-if="sf.selected" class="btn danger" @click="onDeleteSf">Delete selected</button>
        </div>
      </section>

      <section>
        <h3>MIDI generation defaults</h3>
        <p class="muted small">Engine + humanizer used when generating a song's MIDI (can be overridden per song).</p>
        <div class="row">
          <label>Engine
            <select v-model="midiCfg.engine" @change="saveMidiCfg">
              <option value="auto">Auto (GuitarPro→MIDI for .gp, MuseScore for .mscz)</option>
              <option value="gp2midi" :disabled="!midiCfg.gp2midi">GuitarPro→MIDI{{ midiCfg.gp2midi ? '' : ' (not installed)' }}</option>
              <option value="musescore" :disabled="!midiCfg.musescore">MuseScore{{ midiCfg.musescore ? '' : ' (not installed)' }}</option>
            </select>
          </label>
          <label>Humanizer
            <select v-model="midiCfg.humanizer" @change="saveMidiCfg">
              <option value="off">Off</option>
              <option value="v1">v1 (accents + jitter)</option>
              <option value="v2">v2 (wider dynamics + swell)</option>
            </select>
          </label>
        </div>
      </section>

      <section>
        <h3>Reindex</h3>
        <p class="muted small">Rescan the library. Light = changed files only; Full = re-parse everything and clear caches.</p>
        <div class="row">
          <button class="btn" :disabled="indexing" @click="startReindex(false)">{{ indexing ? 'Indexing…' : 'Reindex (light)' }}</button>
          <button class="btn" :disabled="indexing" @click="startReindex(true)">Reindex (full)</button>
          <button class="btn" :disabled="clearing" @click="doClearCache">Clear JSON cache</button>
          <span class="muted small" v-if="indexing && idxStats">{{ idxStats.Indexed }}/{{ idxStats.Scanned }} · removed {{ idxStats.Removed || 0 }}</span>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.config { max-width: 760px; margin: 0 auto; padding: 16px; }
.config h2 { margin: 0 0 16px; }
.config section { margin: 0 0 26px; }
.config h3 { margin: 0 0 4px; }
.config .row { display: flex; gap: 10px; align-items: center; flex-wrap: wrap; margin-top: 8px; }
.config select { background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 5px 8px; }
.config .btn { padding: 6px 14px; border: 1px solid var(--border); background: var(--bg); color: var(--fg); border-radius: 7px; cursor: pointer; }
.config .btn:hover:not(:disabled) { background: var(--border); }
.config .btn:disabled { opacity: .5; cursor: not-allowed; }
.config .btn.busy { opacity: .6; }
.config .btn.danger:hover { border-color: #e2555a; color: #e2555a; }
</style>
