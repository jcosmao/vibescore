<script setup>
// Global configuration (admin): the default MIDI soundfont and reindexing.
// More settings will land here later.
import { ref, computed, onMounted, onUnmounted } from 'vue'
import UploadChip from '../components/UploadChip.vue'
import { useUploads } from '../useUploads.js'
import { reindex, reindexStatus, clearCache, prefetchSoundfont, soundfontInfo, selectSoundfont, setSoundfontKind, uploadSoundfont, deleteSoundfont, soundfontJobs, getMidiConfig, setMidiConfig, fetchAuditLog, auditDownloadUrl, listPrefRequests, rejectPrefRequest } from '../api.js'
import { auth } from '../auth.js'
import { showAlert, askConfirm } from '../dialog.js'

// --- MIDI generation defaults ----------------------------------------------
const midiCfg = ref({ engine: 'auto', humanizer: 'on', musescore: false })
async function loadMidiCfg() { try { midiCfg.value = await getMidiConfig() } catch { /* ignore */ } }
onMounted(loadMidiCfg)
async function saveMidiCfg() {
  try { await setMidiConfig({ engine: midiCfg.value.engine, humanizer: midiCfg.value.humanizer }) }
  catch (e) { showAlert(String(e)) }
}

// --- "promote my setup" requests (accept happens on the song page, after
// LISTENING to the requester's setup via its 🎧 preview link) ----------------
const prefReqs = ref([])
async function loadPrefReqs() { try { prefReqs.value = (await listPrefRequests()).requests || [] } catch { /* not admin */ } }
onMounted(loadPrefReqs)
async function rejectReq(r) {
  try {
    await rejectPrefRequest(r.song_id, r.user)
    prefReqs.value = prefReqs.value.filter((x) => !(x.song_id === r.song_id && x.user === r.user))
  } catch (e) { showAlert(String(e)) }
}
const reqDate = (ts) => new Date(ts * 1000).toLocaleString()

// --- activity log (admin audit trail) ---------------------------------------
const audit = ref([])
const auditTotal = ref(0)
const auditUsers = ref([]) // distinct users, for the filter dropdown
const auditUser = ref('')  // active user filter ('' = all)
async function loadAudit(reset) {
  try {
    const r = await fetchAuditLog(100, reset ? 0 : audit.value.length, auditUser.value)
    audit.value = reset ? (r.entries || []) : audit.value.concat(r.entries || [])
    auditTotal.value = r.total || 0
    if (r.users) auditUsers.value = r.users
  } catch (e) { showAlert(String(e)) }
}
// changing the user filter reloads from the top.
function onAuditUser() { loadAudit(true) }
function downloadAudit() { window.open(auditDownloadUrl(auditUser.value), '_blank') }
function fmtTs(ts) {
  const d = new Date(ts * 1000)
  return d.toLocaleDateString() + ' ' + d.toLocaleTimeString()
}

// --- default soundfont -----------------------------------------------------
const sf = ref({ present: false, selected: '', files: [] })
const { uploads: sfUploads, busy: sfBusy, run: runSfUploads } = useUploads()
const convertSf2 = ref(true) // compress uploaded .sf2 -> .sf3 (background)
const sfJobs = ref([])       // background conversion jobs
let jobPoll = null
async function refreshSf() {
  try { const i = await soundfontInfo(); i.files = i.files || []; sf.value = i } catch { /* ignore */ }
}
async function pollJobs() {
  try {
    const { jobs } = await soundfontJobs()
    sfJobs.value = jobs || []
    const active = sfJobs.value.some((j) => j.state === 'converting')
    if (active && !jobPoll) jobPoll = setInterval(pollJobs, 1000)
    if (!active && jobPoll) { clearInterval(jobPoll); jobPoll = null }
    if (sfJobs.value.some((j) => j.state === 'done')) refreshSf() // sf3 now listed
  } catch { /* ignore */ }
}
onMounted(() => { refreshSf(); pollJobs() })
onUnmounted(() => jobPoll && clearInterval(jobPoll))
async function onSelectSf(e) {
  try { await selectSoundfont(e.target.value); await refreshSf(); prefetchSoundfont() }
  catch (err) { showAlert(String(err)) }
}
// every picked file uploads at once, one progress chip each
async function onUploadSf(e) {
  const files = e.target.files ? Array.from(e.target.files) : []
  e.target.value = ''
  const { results, errors } = await runSfUploads(files, (f, onProgress) => uploadSoundfont(f, convertSf2.value, undefined, onProgress))
  await refreshSf()
  if (results.some((r) => r && r.converting)) pollJobs() // background jobs started — show their progress
  if (errors.length) showAlert(errors.join('\n'))
}
async function onDeleteSf(name) {
  const target = name || sf.value.selected
  if (!target || !await askConfirm('Delete soundfont ' + target + '?')) return
  try { await deleteSoundfont(target); await refreshSf(); prefetchSoundfont() }
  catch (err) { showAlert(String(err)) }
}
// a font's effective kind: 'gm' (full set, default-eligible) or 'specific'
// (subset, override-only). Only GM fonts appear in the default selector.
const kindOf = (f) => (sf.value.kinds && sf.value.kinds[f]) || 'gm'
const gmFiles = computed(() => (sf.value.files || []).filter((f) => kindOf(f) === 'gm'))
async function onSetKind(name, kind) {
  try { await setSoundfontKind(name, kind); await refreshSf(); prefetchSoundfont() }
  catch (err) { showAlert(String(err)) }
}

// --- reindex ---------------------------------------------------------------
const indexing = ref(false)
const idxStats = ref(null)
let poll = null
async function startReindex(full = false) {
  if (indexing.value) return
  if (full && !await askConfirm('Full reindex: re-parse every file and clear caches. Continue?')) return
  try {
    await reindex(full)
    indexing.value = true
    poll = setInterval(checkStatus, 1000)
  } catch (e) { showAlert(String(e)) }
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
  if (clearing.value || !await askConfirm('Clear all cached song JSON?')) return
  clearing.value = true
  try { await clearCache() } catch (e) { showAlert(String(e)) } finally { clearing.value = false }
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
        <p class="muted small">The GM soundfont used to render every song's MIDI. Subset fonts
          (a voice, one instrument…) are <b>override-only</b> — pick them per channel in a song's mixer.</p>
        <div class="row">
          <select v-if="gmFiles.length" :value="sf.selected" @change="onSelectSf">
            <option v-for="f in gmFiles" :key="f" :value="f">{{ f }}</option>
          </select>
          <span v-else class="muted">no GM soundfont installed</span>
          <label class="btn" :class="{ busy: sfBusy }">Upload .sf2/.sf3/.dls
            <input type="file" accept=".sf2,.sf3,.dls" multiple :disabled="sfBusy" @change="onUploadSf" hidden />
          </label>
        </div>
        <div class="row upchips" v-if="sfUploads.length">
          <UploadChip v-for="u in sfUploads" :key="u.id" :name="u.name" :pct="u.pct" :phase="u.phase" />
        </div>
        <label class="chk"><input type="checkbox" v-model="convertSf2" />
          Compress uploaded .sf2 to .sf3 (Ogg Vorbis — much smaller; runs in the background)</label>
        <ul class="jobs" v-if="sfJobs.length">
          <li v-for="j in sfJobs" :key="j.name + j.started" :class="j.state">
            <span class="spin" v-if="j.state === 'converting'">⟳</span>
            <span v-else-if="j.state === 'done'">✓</span>
            <span v-else>⚠︎</span>
            <b>{{ j.name }}</b>
            <span class="st">{{ j.state === 'converting' ? 'compressing to .sf3…' : (j.state === 'done' ? 'compressed' : ('failed: ' + (j.error || ''))) }}</span>
          </li>
        </ul>
        <!-- font library: classify each font (GM = default-eligible, Specific =
             override-only) and delete unused ones. Kind auto-detects from the
             preset coverage; the selector forces it. -->
        <table class="sflist" v-if="sf.files.length">
          <thead><tr><th>soundfont</th><th>type</th><th></th></tr></thead>
          <tbody>
            <tr v-for="f in sf.files" :key="f" :class="{ sel: f === sf.selected }">
              <td class="nowrap">{{ f }}<span v-if="f === sf.selected" class="pill">default</span></td>
              <td>
                <select :value="kindOf(f)" @change="onSetKind(f, $event.target.value)" title="GM = full set (default-eligible); Specific = subset (override-only)">
                  <option value="gm">GM (full)</option>
                  <option value="specific">Specific (override-only)</option>
                </select>
              </td>
              <td><button class="btn danger sm" @click="onDeleteSf(f)">Delete</button></td>
            </tr>
          </tbody>
        </table>
      </section>

      <section>
        <h3>MIDI generation defaults</h3>
        <p class="muted small">Humanizer used when generating a song's MIDI (can be overridden per song).</p>
        <div class="row">
          <label>Humanizer
            <select v-model="midiCfg.humanizer" @change="saveMidiCfg">
              <option value="off">Off</option>
              <option value="on">On (velocity + legato)</option>
            </select>
          </label>
        </div>
      </section>

      <section>
        <h3>Setup requests</h3>
        <p class="muted small">Users asking their personal setup (mix/FX, sync, volumes, transpose) to become a song's
          default. Listen first — 🎧 opens the song WITH the requester's settings and an accept/reject banner.</p>
        <p v-if="!prefReqs.length" class="muted small">No pending request.</p>
        <table v-else class="reqtable">
          <tbody>
            <tr v-for="r in prefReqs" :key="r.song_id + '-' + r.user">
              <td class="rq-user">{{ r.user }}</td>
              <td class="rq-song">{{ r.title || ('#' + r.song_id) }}<span class="muted" v-if="r.artist"> — {{ r.artist }}</span></td>
              <td class="muted small">{{ reqDate(r.ts) }}</td>
              <td><RouterLink class="btn rq-listen" :to="{ path: '/song/' + r.song_id, query: { as: r.user } }">🎧 écouter</RouterLink></td>
              <td><button class="btn rq-reject" @click="rejectReq(r)">✕ refuser</button></td>
            </tr>
          </tbody>
        </table>
      </section>

      <section>
        <h3>Activity log</h3>
        <p class="muted small">Mutating API actions, newest first (user · IP · action · result). Kept to the last 20 000 entries.</p>
        <div class="row">
          <button class="btn" @click="loadAudit(true)">{{ audit.length ? 'Refresh' : 'Load' }}</button>
          <select v-if="auditUsers.length" v-model="auditUser" @change="onAuditUser" title="Filter by user">
            <option value="">All users</option>
            <option v-for="u in auditUsers" :key="u" :value="u">{{ u }}</option>
          </select>
          <button class="btn" v-if="audit.length" @click="downloadAudit">Download JSON</button>
          <span class="muted small" v-if="auditTotal">{{ audit.length }} / {{ auditTotal }}</span>
        </div>
        <table class="audit" v-if="audit.length">
          <thead><tr><th>when</th><th>user</th><th>ip</th><th>action</th><th>st</th></tr></thead>
          <tbody>
            <tr v-for="e in audit" :key="e.id" :class="{ err: e.status >= 400 }">
              <td class="nowrap">{{ fmtTs(e.ts) }}</td>
              <td>{{ e.user }}</td>
              <td class="nowrap">{{ e.ip }}</td>
              <td class="pathcell">{{ e.method }} {{ e.path }}</td>
              <td>{{ e.status }}</td>
            </tr>
          </tbody>
        </table>
        <div class="row" v-if="audit.length && audit.length < auditTotal">
          <button class="btn" @click="loadAudit(false)">Load more</button>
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
/* audit table */
.audit { width: 100%; margin-top: 10px; border-collapse: collapse; font-size: 12px; }
.audit th { text-align: left; color: var(--muted); font-weight: 600; padding: 3px 8px 3px 0; border-bottom: 1px solid var(--border); }
.audit td { padding: 3px 8px 3px 0; border-bottom: 1px solid color-mix(in srgb, var(--border) 45%, transparent); vertical-align: top; }
.audit .nowrap { white-space: nowrap; }
.audit .pathcell { font-family: ui-monospace, monospace; word-break: break-all; }
.audit tr.err td { color: var(--danger); }
.config .btn.danger:hover { border-color: var(--danger); color: var(--danger); }
.config .btn.sm { padding: 3px 10px; font-size: 12px; }
/* soundfont library list */
.sflist { width: 100%; margin-top: 12px; border-collapse: collapse; font-size: 13px; }
.sflist th { text-align: left; color: var(--muted); font-weight: 600; padding: 4px 8px 4px 0; border-bottom: 1px solid var(--border); }
.sflist td { padding: 5px 8px 5px 0; border-bottom: 1px solid color-mix(in srgb, var(--border) 45%, transparent); vertical-align: middle; }
.sflist .nowrap { white-space: nowrap; }
.sflist tr.sel td { font-weight: 600; }
.sflist .pill { margin-left: 8px; font-size: 10px; font-weight: 600; text-transform: uppercase; letter-spacing: .04em; color: var(--accent); border: 1px solid var(--accent); border-radius: 999px; padding: 1px 7px; }
.config .chk { display: flex; align-items: center; gap: 7px; margin-top: 10px; font-size: 13px; color: var(--muted); cursor: pointer; }
.config .jobs { list-style: none; padding: 0; margin: 10px 0 0; display: flex; flex-direction: column; gap: 4px; }
.config .jobs li { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.config .jobs li.error { color: var(--danger); }
.config .jobs .st { color: var(--muted); }
.reqtable { border-collapse: collapse; font-size: 13px; }
.reqtable td { padding: 5px 14px 5px 0; border-bottom: 1px solid var(--border); }
.rq-user { font-weight: 600; color: var(--accent); }
.rq-listen { text-decoration: none; display: inline-block; }
.rq-reject { color: var(--danger); }
</style>
