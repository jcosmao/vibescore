<script setup>
// Configuration, in tabs (?tab=): soundfont defaults, the MIDI library and
// instrument tester (every user), setup requests, activity log, reindex, plus a
// link to the API docs. Everything but the MIDI and Sharing tabs is admin-only.
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import MidiTest from './MidiTest.vue'
import UploadChip from '../components/UploadChip.vue'
import { useUploads } from '../useUploads.js'
import { getUsers, getGroups, getTagShares, putTagShares, reindex, reindexStatus, clearCache, prefetchSoundfont, soundfontInfo, selectSoundfont, setSoundfontKind, uploadSoundfont, deleteSoundfont, soundfontJobs, getMidiConfig, setMidiConfig, fetchAuditLog, auditDownloadUrl, listPrefRequests, rejectPrefRequest } from '../api.js'
import { auth } from '../auth.js'
import { facets, loadFacets, shareDlg, openShare } from '../ui.js'
import { showAlert, askConfirm } from '../dialog.js'

const route = useRoute()
const router = useRouter()
const tabs = computed(() => [
  ...(auth.admin ? [{ id: 'soundfont', label: 'Soundfont' }] : []),
  { id: 'midi', label: 'MIDI' },
  ...(auth.canWrite ? [{ id: 'sharing', label: 'Sharing' }] : []),
  ...(auth.admin ? [
    { id: 'requests', label: 'Setup requests', count: prefReqs.value.length },
    { id: 'activity', label: 'Activity log' },
    { id: 'index', label: 'Reindex' },
  ] : []),
])
const tab = computed(() => tabs.value.some((t) => t.id === route.query.tab) ? route.query.tab : tabs.value[0].id)
function setTab(id) { router.replace({ query: { tab: id } }) }

// --- shared tags: the caller's tags shared with users/groups. Editing goes
// through TagShareDialog (mounted in App.vue); the list reloads when it closes.
const sharedRows = ref([]) // [{ tag, count, targets: ['name', ...] }]
async function loadSharedRows() {
  if (!auth.canWrite) return
  try {
    const [u, g] = await Promise.all([getUsers(), getGroups()])
    const userName = (id) => ((u.users || []).find((x) => x.user === id) || {}).name || id
    const groupName = (id) => ((g.groups || []).find((x) => String(x.id) === id) || {}).name || ('group #' + id)
    const mine = (facets.value.tags || []).filter((t) => t.shared)
    sharedRows.value = await Promise.all(mine.map(async (t) => {
      const shares = (await getTagShares(t.name)).shares || []
      return { tag: t.name, count: t.count, targets: shares.map((x) => x.kind === 'group' ? groupName(x.target) + ' (group)' : userName(x.target)) }
    }))
  } catch (e) { showAlert(String(e)) }
}
onMounted(() => loadFacets().then(loadSharedRows))
watch(() => shareDlg.open, (open) => { if (!open) loadFacets().then(loadSharedRows) })
async function stopSharing(tag) {
  if (!(await askConfirm(`Stop sharing "${tag}"? The others no longer see it.`))) return
  try { await putTagShares(tag, []); await loadFacets(); await loadSharedRows() } catch (e) { showAlert(String(e)) }
}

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
    <h1>Configuration</h1>
    <div class="ctabs" role="tablist">
      <button v-for="t in tabs" :key="t.id" role="tab" class="ctab" :class="{ on: tab === t.id }"
        :aria-selected="tab === t.id" @click="setTab(t.id)">{{ t.label }}<span v-if="t.count" class="ccount">{{ t.count }}</span></button>
      <a v-if="auth.admin" class="ctab ext" href="/api/docs" target="_blank" rel="noopener" title="OpenAPI / Redoc, new tab">API docs
        <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M15 3h6v6M10 14 21 3M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6" />
        </svg></a>
    </div>

    <MidiTest v-if="tab === 'midi'" />

    <section v-if="tab === 'sharing'">
      <h3>Shared tags</h3>
      <p class="muted small">Your tags other users or groups can see, and put songs under. A song comes off only by whoever put it there.</p>
      <p v-if="!sharedRows.length" class="muted small">None of your tags is shared.</p>
      <table v-else class="reqtable">
        <tbody>
          <tr v-for="r in sharedRows" :key="r.tag">
            <td class="rq-user">{{ r.tag }}</td>
            <td class="muted small">{{ r.count }} song{{ r.count === 1 ? '' : 's' }}</td>
            <td>{{ r.targets.join(', ') }}</td>
            <td><button class="btn sm" @click="openShare(r.tag)">Edit</button></td>
            <td><button class="btn sm danger" @click="stopSharing(r.tag)">Stop sharing</button></td>
          </tr>
        </tbody>
      </table>
      <div class="row"><button class="btn" @click="openShare()">Share a tag</button></div>
    </section>

    <template v-if="auth.admin">
      <section v-show="tab === 'soundfont'">
        <h3>Default MIDI soundfont</h3>
        <p class="muted small">The GM soundfont used to render every song's MIDI. Subset fonts
          (a voice, one instrument…) are <b>override-only</b>: pick them per channel in a song's mixer.</p>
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
            <span v-else><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 4 2.5 20h19Z" /><path d="M12 10v4.5" /><path d="M12 17.5h.01" /></svg></span>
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

      <section v-show="tab === 'soundfont'">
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

      <section v-show="tab === 'requests'">
        <h3>Setup requests</h3>
        <p class="muted small">Users asking their personal setup (mix/FX, sync, volumes, transpose) to become a song's
          default. Listen first — 🎧 opens the song WITH the requester's settings and an accept/reject banner.</p>
        <p v-if="!prefReqs.length" class="muted small">No pending request.</p>
        <table v-else class="reqtable">
          <tbody>
            <tr v-for="r in prefReqs" :key="r.song_id + '-' + r.user">
              <td class="rq-user">{{ r.user }}</td>
              <td class="rq-song">{{ r.title || ('#' + r.song_id) }}<span class="muted" v-if="r.artist">, {{ r.artist }}</span></td>
              <td class="muted small">{{ reqDate(r.ts) }}</td>
              <td><RouterLink class="btn rq-listen" :to="{ path: '/song/' + r.song_id, query: { as: r.user } }"><svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M4 14v-2a8 8 0 0 1 16 0v2" /><rect x="3" y="14" width="4" height="6" rx="1.5" /><rect x="17" y="14" width="4" height="6" rx="1.5" /></svg> listen</RouterLink></td>
              <td><button class="btn rq-reject" @click="rejectReq(r)">✕ reject</button></td>
            </tr>
          </tbody>
        </table>
      </section>

      <section v-show="tab === 'activity'">
        <h3>Activity log</h3>
        <p class="muted small">Every API request, newest first (user, IP, action, result, error, uploaded files). Kept to the last 20 000 entries.</p>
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
              <td class="pathcell">{{ e.method }} {{ e.path }}
                <div v-if="e.detail" class="muted">{{ e.detail }}</div>
                <div v-if="e.error" class="errmsg">{{ e.error }}</div>
              </td>
              <td>{{ e.status }}</td>
            </tr>
          </tbody>
        </table>
        <div class="row" v-if="audit.length && audit.length < auditTotal">
          <button class="btn" @click="loadAudit(false)">Load more</button>
        </div>
      </section>

      <section v-show="tab === 'index'">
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
.config { max-width: 960px; }
.config h1 { text-wrap: balance; margin: 0 0 14px; font-size: 32px; font-weight: 700; letter-spacing: -0.5px; }
.ctabs { display: flex; flex-wrap: wrap; gap: 4px; margin-bottom: 22px; border-bottom: 1px solid var(--border); }
.ctab { display: inline-flex; align-items: center; gap: 6px; padding: 9px 14px; margin-bottom: -1px;
  background: none; border: none; border-bottom: 2px solid transparent; border-radius: 0; color: var(--muted); font-size: 14px; }
.ctab:hover:not(:disabled) { color: var(--fg); border-color: transparent; border-bottom-color: var(--border-strong); }
.ctab.on { color: var(--fg); font-weight: 600; border-bottom-color: var(--accent); }
.ctab.ext { margin-left: auto; }
.ctab.ext svg { width: 13px; height: 13px; }
.ccount { font-size: 11px; font-weight: 700; padding: 0 6px; border-radius: 8px; background: var(--accent); color: var(--on-accent); }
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
.audit .errmsg { font-family: inherit; }
.config .btn.danger:hover { border-color: var(--danger); color: var(--danger); }
.config .btn.sm { padding: 3px 10px; font-size: 12px; }
/* soundfont library list */
.sflist { width: 100%; margin-top: 12px; border-collapse: collapse; font-size: 13px; }
.sflist th { text-align: left; color: var(--muted); font-weight: 600; padding: 4px 8px 4px 0; border-bottom: 1px solid var(--border); }
.sflist td { padding: 5px 8px 5px 0; border-bottom: 1px solid color-mix(in srgb, var(--border) 45%, transparent); vertical-align: middle; }
.sflist .nowrap { white-space: nowrap; }
.sflist tr.sel td { font-weight: 600; }
.sflist .pill { margin-left: 8px; font-size: 10px; font-weight: 600; color: var(--accent); border: 1px solid var(--accent); border-radius: 999px; padding: 1px 7px; }
.config .chk { display: flex; align-items: center; gap: 7px; margin-top: 10px; font-size: 13px; color: var(--muted); cursor: pointer; }
.config .jobs { list-style: none; padding: 0; margin: 10px 0 0; display: flex; flex-direction: column; gap: 4px; }
.config .jobs li { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.config .jobs li.error { color: var(--danger); }
.config .jobs .st { color: var(--muted); }
.reqtable { border-collapse: collapse; font-size: 13px; }
.reqtable td { padding: 5px 14px 5px 0; border-bottom: 1px solid var(--border); }
.rq-user { font-weight: 600; color: var(--accent); }
.rq-listen { text-decoration: none; display: inline-flex; align-items: center; gap: 6px; }
.rq-reject { color: var(--danger); }
</style>
