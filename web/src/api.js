// Thin wrappers over the Go API.

function qs(params) {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== '' && v !== null && v !== undefined) q.set(k, v)
  }
  return q.toString()
}

export async function searchSongs(params) {
  const r = await fetch('/api/songs?' + qs(params))
  if (!r.ok) throw new Error('search failed: ' + r.status)
  return r.json()
}

export async function getMe() {
  const r = await fetch('/api/me')
  if (!r.ok) throw new Error('me failed: ' + r.status)
  return r.json()
}

export async function getSong(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id))
  if (!r.ok) throw new Error('song not found: ' + r.status)
  return r.json()
}

// --- public read-only sharing ------------------------------------------------
// Owner side: create/rotate or revoke a song's public share token.
export async function createShare(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/share', { method: 'POST' })
  if (!r.ok) throw new Error('share failed: ' + r.status)
  return r.json() // { share_token, url }
}
export async function revokeShare(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/share', { method: 'DELETE' })
  if (!r.ok) throw new Error('revoke failed: ' + r.status)
}
// Visitor side (anonymous): fetch the shared song + its assets by token.
export async function getPublicSong(token) {
  const r = await fetch('/api/public/song/' + encodeURIComponent(token))
  if (!r.ok) throw new Error('shared song not found: ' + r.status)
  return r.json()
}
export async function getPublicTab(token) {
  const r = await fetch('/api/public/song/' + encodeURIComponent(token) + '/tab')
  if (!r.ok) throw new Error('tab fetch failed: ' + r.status)
  return r.json()
}
export function publicMidiUrl(token) { return '/api/public/song/' + encodeURIComponent(token) + '/midi' }
export function publicVideoFileUrl(token, vid) {
  return '/api/public/song/' + encodeURIComponent(token) + '/videos/' + encodeURIComponent(vid) + '/file'
}
export function publicBackingAudioUrl(token, tid) {
  return '/api/public/song/' + encodeURIComponent(token) + '/backing/' + encodeURIComponent(tid) + '/audio'
}
export function publicSoundfontFileUrl(name) { return '/api/public/soundfont/file/' + encodeURIComponent(name) }
export async function publicSoundfontInfo() {
  const r = await fetch('/api/public/soundfont')
  if (!r.ok) throw new Error('soundfont info failed: ' + r.status)
  return r.json() // { present, selected }
}
let pubSfCache = { name: null, promise: null }
export async function fetchPublicSoundfont() {
  const info = await publicSoundfontInfo()
  const name = info.selected
  if (!name) throw new Error('no soundfont installed')
  if (pubSfCache.name !== name) {
    pubSfCache = {
      name,
      promise: fetch(publicSoundfontFileUrl(name)).then((r) => {
        if (!r.ok) { pubSfCache = { name: null, promise: null }; throw new Error('soundfont fetch failed: ' + r.status) }
        return r.arrayBuffer()
      }),
    }
  }
  return pubSfCache.promise
}

export async function getFacets() {
  const r = await fetch('/api/facets')
  if (!r.ok) throw new Error('facets failed: ' + r.status)
  return r.json()
}

export async function setStar(id, starred) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/star', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ starred }),
  })
  if (!r.ok) throw new Error('star failed: ' + r.status)
  return r.json()
}

export async function setTranspose(id, semitones) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/transpose', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ semitones }),
  })
  if (!r.ok) throw new Error('transpose failed: ' + r.status)
  return r.json()
}

export async function setNote(id, note) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/note', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ note }),
  })
  if (!r.ok) throw new Error('save note failed: ' + r.status)
  return r.json()
}

export async function getAnnotations(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/annotations')
  if (!r.ok) throw new Error('annotations failed: ' + r.status)
  return r.json()
}

export async function putAnnotation(id, bar, ann) {
  const r = await fetch(`/api/songs/${encodeURIComponent(id)}/annotations/${bar}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(ann),
  })
  if (!r.ok) throw new Error('save annotation failed: ' + r.status)
  return r.json()
}

export async function deleteAnnotation(id, bar) {
  const r = await fetch(`/api/songs/${encodeURIComponent(id)}/annotations/${bar}`, {
    method: 'DELETE',
  })
  if (!r.ok && r.status !== 204) throw new Error('delete annotation failed: ' + r.status)
}

export async function putChordOverride(id, name, diagram) {
  const r = await fetch(`/api/songs/${encodeURIComponent(id)}/chords/${encodeURIComponent(name)}`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(diagram),
  })
  if (!r.ok) throw new Error('save chord failed: ' + r.status)
  return r.json()
}

export async function deleteChordOverride(id, name) {
  const r = await fetch(`/api/songs/${encodeURIComponent(id)}/chords/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  })
  if (!r.ok && r.status !== 204) throw new Error('reset chord failed: ' + r.status)
}

export function backingTrackAudioUrl(id, tid) {
  return '/api/songs/' + encodeURIComponent(id) + '/backing/tracks/' + encodeURIComponent(tid) + '/audio'
}

// --- per-song video memos ----------------------------------------------------
export function videoFileUrl(id, vid) {
  return '/api/songs/' + encodeURIComponent(id) + '/videos/' + encodeURIComponent(vid) + '/file'
}
export async function uploadVideo(id, file, name) {
  const fd = new FormData()
  fd.append('file', file)
  if (name) fd.append('name', name)
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/videos', { method: 'POST', body: fd })
  if (!r.ok) throw new Error('video upload failed: ' + r.status)
  return r.json() // { id, name, ... }
}
export async function renameVideo(id, vid, name) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/videos/' + encodeURIComponent(vid), {
    method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name }),
  })
  if (!r.ok && r.status !== 204) throw new Error('video rename failed: ' + r.status)
}
export async function deleteVideo(id, vid) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/videos/' + encodeURIComponent(vid), { method: 'DELETE' })
  if (!r.ok && r.status !== 204) throw new Error('video delete failed: ' + r.status)
}

export async function addBackingTrack(id, file, name) {
  const fd = new FormData()
  fd.append('file', file)
  if (name) fd.append('name', name)
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/tracks', { method: 'POST', body: fd })
  if (!r.ok) throw new Error('upload failed: ' + r.status)
  return r.json()
}

export async function updateBackingTrack(id, tid, patch) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/tracks/' + encodeURIComponent(tid), {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  })
  if (!r.ok && r.status !== 204) throw new Error('update failed: ' + r.status)
}

export async function reorderBackingTracks(id, order) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/tracks/reorder', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ order }),
  })
  if (!r.ok && r.status !== 204) throw new Error('reorder failed: ' + r.status)
}

export async function deleteBackingTrack(id, tid) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/tracks/' + encodeURIComponent(tid), { method: 'DELETE' })
  if (!r.ok && r.status !== 204) throw new Error('remove failed: ' + r.status)
}

export async function setBackingSync(id, data) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/sync', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  if (!r.ok && r.status !== 204) throw new Error('sync save failed: ' + r.status)
}

// Upload a score file (.gp/.gpx/.mscz…); returns { id } of the indexed song.
export async function uploadSong(file) {
  const fd = new FormData()
  fd.append('file', file)
  const r = await fetch('/api/songs/upload', { method: 'POST', body: fd })
  if (!r.ok) throw new Error('upload failed: ' + r.status)
  return r.json()
}

// Drop one song's cached JSON so it's re-parsed on the next load.
export async function recacheSong(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/recache', { method: 'POST' })
  if (!r.ok && r.status !== 204) throw new Error('recache failed: ' + r.status)
}

// Persist the per-song MIDI mixer state (master + per-channel).
export async function setMidiMix(id, data) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/midi/mix', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  if (!r.ok && r.status !== 204) throw new Error('midi mix save failed: ' + r.status)
}

// --- per-song MIDI backing + global soundfont ---------------------------- //
export function songMidiUrl(id) {
  return '/api/songs/' + encodeURIComponent(id) + '/midi'
}
export async function uploadMidi(id, file) {
  const fd = new FormData()
  fd.append('file', file)
  const r = await fetch(songMidiUrl(id), { method: 'POST', body: fd })
  if (!r.ok) throw new Error('midi upload failed: ' + r.status)
  return r.json()
}
export async function deleteMidi(id) {
  const r = await fetch(songMidiUrl(id), { method: 'DELETE' })
  if (!r.ok && r.status !== 204) throw new Error('midi delete failed: ' + r.status)
}
export async function generateMidi(id, opts = {}) {
  const r = await fetch(songMidiUrl(id) + '/generate?' + qs(opts), { method: 'POST' })
  if (!r.ok) throw new Error('midi generate failed: ' + r.status + ' ' + (await r.text().catch(() => '')))
  return r.json()
}

// Global MIDI generation defaults (engine, humanizer) + which engines exist.
export async function getMidiConfig() {
  const r = await fetch('/api/config')
  if (!r.ok) throw new Error('config fetch failed: ' + r.status)
  return r.json()
}
export async function setMidiConfig(cfg) {
  const r = await fetch('/api/config', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(cfg),
  })
  if (!r.ok && r.status !== 204) throw new Error('config save failed: ' + r.status)
}
// Tablature for a song (per stringed track), parsed lazily server-side from the
// Guitar Pro source. Returns { tracks: [{ name, instrument, tuning, capo, beats }] }.
export async function fetchTab(id) {
  const r = await fetch('/api/songs/' + id + '/tab')
  if (!r.ok) throw new Error('tab fetch failed: ' + r.status)
  return r.json()
}

// Soundfonts: a server-side library (uploaded via the UI, stored on the data
// PVC); one is the global default used for MIDI playback.
export function soundfontFileUrl(name) {
  return '/api/soundfont/file/' + encodeURIComponent(name)
}
export async function soundfontInfo() {
  const r = await fetch('/api/soundfont/info')
  if (!r.ok) throw new Error('soundfont info failed: ' + r.status)
  return r.json() // { present, selected, files, tags: { name: [..] } }
}
export async function renameSoundfont(from, to) {
  const r = await fetch('/api/soundfont/rename', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ from, to }),
  })
  if (!r.ok) throw new Error('soundfont rename failed: ' + r.status)
  return r.json() // { files, selected, tags }
}
// Admin: audit trail of mutating actions (user / ip / path / status).
export async function fetchAuditLog(limit = 100, offset = 0) {
  const r = await fetch(`/api/admin/audit?limit=${limit}&offset=${offset}`)
  if (!r.ok) throw new Error('audit log failed: ' + r.status)
  return r.json() // { entries: [{ id, ts, user, ip, method, path, status }], total }
}

// Global channel presets: named instrument+fx bundles reusable on any song.
export async function listChannelPresets() {
  const r = await fetch('/api/presets/channel')
  if (!r.ok) throw new Error('presets list failed: ' + r.status)
  return r.json() // { presets: [{ id, name, data, updated }] }
}
export async function saveChannelPreset(name, data, id = '') {
  const r = await fetch('/api/presets/channel', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id, name, data }),
  })
  if (!r.ok) throw new Error('preset save failed: ' + r.status)
  return r.json()
}
export async function deleteChannelPreset(id) {
  const r = await fetch('/api/presets/channel/' + encodeURIComponent(id), { method: 'DELETE' })
  if (!r.ok) throw new Error('preset delete failed: ' + r.status)
  return r.json()
}
export async function setSoundfontTags(name, tags) {
  const r = await fetch('/api/soundfont/tags', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name, tags }),
  })
  if (!r.ok) throw new Error('soundfont tags failed: ' + r.status)
  return r.json() // { tags }
}
export async function selectSoundfont(name) {
  const r = await fetch('/api/soundfont/select', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name }),
  })
  if (!r.ok) throw new Error('soundfont select failed: ' + r.status)
  return r.json()
}
export async function uploadSoundfont(file, convert = true) {
  const fd = new FormData()
  fd.append('file', file)
  fd.append('convert', convert ? '1' : '0') // compress .sf2 -> .sf3 in the background
  const r = await fetch('/api/soundfont/upload', { method: 'POST', body: fd })
  if (!r.ok) throw new Error('soundfont upload failed: ' + r.status)
  return r.json() // { files, selected, converting }
}
export async function soundfontJobs() {
  const r = await fetch('/api/soundfont/jobs')
  if (!r.ok) throw new Error('soundfont jobs failed: ' + r.status)
  return r.json() // { jobs: [{ name, state, error, started, done }] }
}
export async function deleteSoundfont(name) {
  const r = await fetch(soundfontFileUrl(name), { method: 'DELETE' })
  if (!r.ok) throw new Error('soundfont delete failed: ' + r.status)
  return r.json()
}
// Fetch the SELECTED soundfont's bytes, cached by name (the browser HTTP cache —
// immutable, name-keyed — also keeps it across reloads). Refetches if the default
// changes. Call prefetchSoundfont() at app start to warm it in the background.
let sf2Cache = { name: null, promise: null }
export async function fetchSoundfont() {
  const info = await soundfontInfo()
  const name = info.selected
  if (!name) throw new Error('no soundfont installed')
  if (sf2Cache.name !== name) {
    sf2Cache = {
      name,
      promise: fetch(soundfontFileUrl(name)).then((r) => {
        if (!r.ok) { sf2Cache = { name: null, promise: null }; throw new Error('soundfont fetch failed: ' + r.status) }
        return r.arrayBuffer()
      }),
    }
  }
  return sf2Cache.promise
}
export function prefetchSoundfont() { fetchSoundfont().catch(() => { /* none yet */ }) }

// Preset list of one soundfont (name, program, bank), parsed server-side from the
// PHDR chunk. Cached in-memory (the response is immutable, also HTTP-cached).
const presetCache = new Map()
export async function soundfontPresets(name) {
  if (presetCache.has(name)) return presetCache.get(name)
  const p = fetch('/api/soundfont/presets/' + encodeURIComponent(name)).then((r) => {
    if (!r.ok) { presetCache.delete(name); throw new Error('soundfont presets failed: ' + r.status) }
    return r.json() // { name, presets: [{ name, program, bank, drum }] }
  })
  presetCache.set(name, p)
  return p
}
// Fetch ANY soundfont's bytes by name (for loading it as a secondary bank), cached
// by name like fetchSoundfont(). Buffers are big — keep one promise per name.
const sfByName = new Map()
export async function fetchSoundfontByName(name) {
  if (!sfByName.has(name)) {
    sfByName.set(name, fetch(soundfontFileUrl(name)).then((r) => {
      if (!r.ok) { sfByName.delete(name); throw new Error('soundfont fetch failed: ' + r.status) }
      return r.arrayBuffer()
    }))
  }
  return sfByName.get(name)
}

export async function reindex(full = false) {
  const r = await fetch('/api/reindex' + (full ? '?full=true' : ''), { method: 'POST' })
  if (!r.ok) throw new Error('reindex failed: ' + r.status)
  return r.json()
}

export async function clearCache() {
  const r = await fetch('/api/clearcache', { method: 'POST' })
  if (!r.ok) throw new Error('clear cache failed: ' + r.status)
  return r.json()
}

export async function reindexStatus() {
  const r = await fetch('/api/reindex/status')
  if (!r.ok) throw new Error('status failed: ' + r.status)
  return r.json()
}
