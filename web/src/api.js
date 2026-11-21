// Thin wrappers over the Go API.
import { reactive } from 'vue'

// Live download progress of the big soundfont fetches, one entry per font in
// flight ({ id, name, loaded, total }): several download in parallel (the main
// font + the song's per-channel fonts). On a phone a 50MB+ file takes long
// enough that Play looked dead — the transport shows these.
export const sfLoads = reactive([])
let sfLoadSeq = 0
async function readWithProgress(r, name) {
  const total = Number(r.headers.get('Content-Length')) || 0
  if (!r.body || !r.body.getReader) return r.arrayBuffer()
  const id = ++sfLoadSeq
  sfLoads.push({ id, name, loaded: 0, total })
  const entry = sfLoads[sfLoads.length - 1] // the reactive proxy, so updates render
  try {
    const reader = r.body.getReader()
    const chunks = []
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      chunks.push(value)
      entry.loaded += value.byteLength
    }
    const out = new Uint8Array(entry.loaded)
    let off = 0
    for (const c of chunks) { out.set(c, off); off += c.byteLength }
    return out.buffer
  } finally {
    const i = sfLoads.findIndex((e) => e.id === id)
    if (i >= 0) sfLoads.splice(i, 1)
  }
}

function qs(params) {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (Array.isArray(v)) {
      for (const item of v) if (item !== '' && item != null) q.append(k, item)
    } else if (v !== '' && v !== null && v !== undefined) {
      q.set(k, v)
    }
  }
  return q.toString()
}

// --- shared fetch helpers ------------------------------------------------- //
// Every endpoint throws `<msg>: <status>` on a non-2xx response (a 204 is OK).
async function call(url, msg, opts) {
  const r = await fetch(url, opts)
  if (!r.ok) throw new Error(msg + ': ' + r.status)
  return r
}
// GET (or any verb) returning a JSON body.
const getJSON = (url, msg, opts) => call(url, msg, opts).then((r) => r.json())
// fetch options for a JSON-body request.
const jsonOpts = (body, method = 'POST') => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})
// POST a FormData (uploads), returning the JSON body.
function postForm(url, msg, fields) {
  const fd = new FormData()
  for (const [k, v] of Object.entries(fields)) if (v != null) fd.append(k, v)
  return getJSON(url, msg, { method: 'POST', body: fd })
}
// Same as postForm, over XHR because fetch reports no upload progress.
// onProgress(fraction) runs while the body is sent; at 1 the server is still
// working (storing, splitting a multitrack). Errors carry the server's message.
function xhrUpload(url, msg, fields, onProgress) {
  const fd = new FormData()
  for (const [k, v] of Object.entries(fields)) if (v != null) fd.append(k, v)
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest()
    x.open('POST', url)
    if (onProgress) x.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total) }
    x.onload = () => {
      let body = null
      try { body = JSON.parse(x.responseText) } catch { /* non-JSON error page */ }
      if (x.status >= 200 && x.status < 300) resolve(body)
      else reject(new Error(msg + ': ' + x.status + (body && body.message ? ' - ' + body.message : '')))
    }
    x.onerror = () => reject(new Error(msg + ': network error'))
    x.send(fd)
  })
}
const songUrl = (id) => '/api/songs/' + encodeURIComponent(id)

export function searchSongs(params) {
  return getJSON('/api/songs?' + qs(params), 'search failed')
}

export function getMe() {
  return getJSON('/api/me', 'me failed')
}

export function getSong(id, asUser = '') {
  // asUser (admin only): preview the song with another user's saved overlays
  return getJSON(songUrl(id) + (asUser ? '?as=' + encodeURIComponent(asUser) : ''), 'song not found')
}

// --- public read-only sharing ------------------------------------------------
// Owner side: create/rotate or revoke a song's public share token.
export function createShare(id) {
  return getJSON(songUrl(id) + '/share', 'share failed', { method: 'POST' }) // { share_token, url }
}
export async function revokeShare(id) {
  await call(songUrl(id) + '/share', 'revoke failed', { method: 'DELETE' })
}
// Visitor side (anonymous): fetch the shared song + its assets by token.
export function getPublicSong(token) {
  return getJSON('/api/public/song/' + encodeURIComponent(token), 'shared song not found')
}
export function getPublicTab(token) {
  return getJSON('/api/public/song/' + encodeURIComponent(token) + '/tab', 'tab fetch failed')
}
export function publicMidiUrl(token) { return '/api/public/song/' + encodeURIComponent(token) + '/midi' }
export function publicVideoFileUrl(token, vid) {
  return '/api/public/song/' + encodeURIComponent(token) + '/videos/' + encodeURIComponent(vid) + '/file'
}
export function publicAttachmentFileUrl(token, aid) {
  return '/api/public/song/' + encodeURIComponent(token) + '/attachments/' + encodeURIComponent(aid) + '/file'
}
export function publicBackingAudioUrl(token, tid) {
  return '/api/public/song/' + encodeURIComponent(token) + '/backing/' + encodeURIComponent(tid) + '/audio'
}
export function publicSoundfontFileUrl(name) { return '/api/public/soundfont/file/' + encodeURIComponent(name) }
export function publicSoundfontInfo() {
  return getJSON('/api/public/soundfont', 'soundfont info failed') // { present, selected }
}

// --- soundfont disk cache -------------------------------------------------- //
// The bytes are marked immutable and name-keyed, so in principle the browser's
// HTTP cache keeps them across reloads. In practice it does not: a soundfont
// runs to tens of megabytes, past the per-entry ceiling browsers apply to the
// HTTP cache, so it gets refused or evicted and re-downloaded on every reload.
// Cache Storage has no such ceiling (it draws on the origin's storage quota),
// which turns the second load from a ~50 MB download into a disk read.
//
// Needs a secure context, so it is absent over plain HTTP on a LAN address —
// every call degrades to the network instead of failing.
const SF_CACHE = 'vibescore-soundfonts-v1'
const sfCacheable = () => typeof caches !== 'undefined' && typeof window !== 'undefined' && window.isSecureContext

// Cache Storage has no eviction order of its own, so keep a small LRU list of
// the paths we stored. A bound is needed in both directions: superseded
// defaults would otherwise pile up tens of megabytes each, while keeping only
// the newest would thrash — a song can legitimately pull several fonts at once
// through the cross-font instrument picker, and they would evict each other on
// every load.
const SF_LRU_KEY = 'vibescore.sfcache'
const SF_LRU_MAX = 4

function sfLruRead() {
  try { return JSON.parse(localStorage.getItem(SF_LRU_KEY) || '[]') } catch { return [] }
}
function sfLruTouch(path) {
  try {
    const next = [path, ...sfLruRead().filter((p) => p !== path)]
    localStorage.setItem(SF_LRU_KEY, JSON.stringify(next.slice(0, SF_LRU_MAX)))
    return next.slice(SF_LRU_MAX) // the ones that fell off the end
  } catch {
    return []
  }
}

async function diskCacheGet(url) {
  if (!sfCacheable()) return null
  try {
    const hit = await (await caches.open(SF_CACHE)).match(url)
    if (!hit) return null
    sfLruTouch(new URL(url, location.origin).pathname) // a hit is a use
    return await hit.arrayBuffer()
  } catch {
    return null // storage disabled (private mode, blocked cookies): just fetch
  }
}
async function diskCachePut(url, buf) {
  if (!sfCacheable()) return
  try {
    const c = await caches.open(SF_CACHE)
    await c.put(url, new Response(buf, {
      headers: { 'Content-Type': 'application/octet-stream', 'Content-Length': String(buf.byteLength) },
    }))
    const dropped = sfLruTouch(new URL(url, location.origin).pathname)
    for (const req of await c.keys()) {
      const p = new URL(req.url).pathname
      if (dropped.includes(p)) await c.delete(req)
    }
  } catch { /* over quota, or eviction raced us: the network still works */ }
}

// Fetch a soundfont's bytes, in-memory per name for this page and on disk (see
// above) across reloads. A failed fetch clears its slot so it can be retried.
function cachedBuffer(cache, name, url) {
  if (!cache.has(name)) {
    const load = (async () => {
      const hit = await diskCacheGet(url)
      if (hit) return hit
      const buf = await readWithProgress(await call(url, 'soundfont fetch failed'), name)
      diskCachePut(url, buf) // not awaited: playback must not wait on the write
      return buf
    })().catch((e) => {
      cache.delete(name)
      throw e
    })
    cache.set(name, load)
  }
  return cache.get(name)
}
const pubSfCache = new Map()
export async function fetchPublicSoundfont() {
  const info = await publicSoundfontInfo()
  if (!info.selected) throw new Error('no soundfont installed')
  return cachedBuffer(pubSfCache, info.selected, publicSoundfontFileUrl(info.selected))
}

export function getFacets() {
  return getJSON('/api/facets', 'facets failed')
}

export function setStar(id, starred) {
  return getJSON(songUrl(id) + '/star', 'star failed', jsonOpts({ starred }))
}

// --- per-user practice overlays ('sync' | 'transpose' | 'backing' | 'cues';
// 'midi_mix' has its own endpoint but shows up in listings) ----------------- //
export function putMyPref(id, kind, blob) {
  return call(songUrl(id) + '/prefs/' + kind, 'pref save failed', jsonOpts(blob, 'PUT'))
}
export function deleteMyPref(id, kind) {
  return call(songUrl(id) + '/prefs/' + kind, 'pref reset failed', { method: 'DELETE' })
}
// admin: every user's saved version of one kind + the current shared default
export function allUserPrefs(id, kind) {
  return getJSON(songUrl(id) + '/prefs/' + kind + '/all', 'prefs list failed')
}
// admin: promote one user's version to the shared song default
export function setPrefDefault(id, kind, user) {
  return getJSON(songUrl(id) + '/prefs/' + kind + '/default', 'set default failed', jsonOpts({ user }))
}
// "promote my setup as default" request workflow
export function requestPromote(id) {
  return call(songUrl(id) + '/prefs/request', 'request failed', { method: 'POST' })
}
export function cancelPromote(id) {
  return call(songUrl(id) + '/prefs/request', 'cancel failed', { method: 'DELETE' })
}
export function listPrefRequests() {
  return getJSON('/api/admin/pref-requests', 'requests list failed') // { requests: [...] }
}
export function acceptPrefRequest(songId, user) {
  return getJSON('/api/admin/pref-requests/accept', 'accept failed', jsonOpts({ song_id: Number(songId), user }))
}
export function rejectPrefRequest(songId, user) {
  return call('/api/admin/pref-requests/reject', 'reject failed', jsonOpts({ song_id: Number(songId), user }))
}

// --- draft setup / publish ------------------------------------------------- //
// admin: make the song's whole setup live — every draft backing track becomes
// visible to everyone, and the caller's own mix/sync/transpose become the shared
// defaults. Levels (volume/mute/solo, MIDI and stems) stay personal and are never
// promoted. Returns { published_tracks, promoted }.
export function publishSong(id) {
  return getJSON(songUrl(id) + '/publish', 'publish failed', jsonOpts({}))
}
// admin: publish one track on its own, or send a published one back to draft.
export async function setTrackPublished(id, tid, published) {
  await call(songUrl(id) + '/backing/tracks/' + encodeURIComponent(tid), 'publish failed',
    jsonOpts({ published }, 'PATCH'))
}

// --- tag sharing: users, groups, share lists (see internal/store/sharing.go) -- //
export const getUsers = () => getJSON('/api/users', 'users failed') // { users: [{ user, name }] }
export const getGroups = () => getJSON('/api/groups', 'groups failed') // { groups: [{ id, name, owner, members }] }
// create (id 0) or update one of the caller's groups
export function saveGroup(id, name, members) {
  return getJSON('/api/groups' + (id ? '/' + id : ''), 'group save failed', jsonOpts({ name, members }, id ? 'PUT' : 'POST'))
}
export function deleteGroup(id) {
  return call('/api/groups/' + id, 'group delete failed', { method: 'DELETE' })
}
export function getTagShares(tag) {
  return getJSON('/api/tag-shares?tag=' + encodeURIComponent(tag), 'shares failed') // { tag, shares: [{ kind, target }] }
}
export function putTagShares(tag, shares) {
  return getJSON('/api/tag-shares', 'share failed', jsonOpts({ tag, shares }, 'PUT'))
}
// put a song under (on) / take it off a tag another user shared with the caller
export function setSongSharedTag(id, owner, tag, on) {
  return getJSON(songUrl(id) + '/shared-tags', 'shared tag failed', jsonOpts({ owner, tag, on }, 'PUT')) // { shared_tags }
}

// Replace a song's tag set (writers only). Returns the normalised tags.
export function setSongTags(id, tags) {
  return getJSON(songUrl(id) + '/tags', 'tags failed', jsonOpts({ tags }, 'PUT'))
}

export function setTranspose(id, semitones) {
  return getJSON(songUrl(id) + '/transpose', 'transpose failed', jsonOpts({ semitones }))
}

export function setNote(id, note) {
  return getJSON(songUrl(id) + '/note', 'save note failed', jsonOpts({ note }))
}

export function getAnnotations(id) {
  return getJSON(songUrl(id) + '/annotations', 'annotations failed')
}

export function putAnnotation(id, bar, ann) {
  return getJSON(`${songUrl(id)}/annotations/${bar}`, 'save annotation failed', jsonOpts(ann, 'PUT'))
}

export async function deleteAnnotation(id, bar) {
  await call(`${songUrl(id)}/annotations/${bar}`, 'delete annotation failed', { method: 'DELETE' })
}

export function putChordOverride(id, name, diagram) {
  return getJSON(`${songUrl(id)}/chords/${encodeURIComponent(name)}`, 'save chord failed', jsonOpts(diagram, 'PUT'))
}

export async function deleteChordOverride(id, name) {
  await call(`${songUrl(id)}/chords/${encodeURIComponent(name)}`, 'reset chord failed', { method: 'DELETE' })
}

export function backingTrackAudioUrl(id, tid) {
  return songUrl(id) + '/backing/tracks/' + encodeURIComponent(tid) + '/audio'
}

// --- per-song video memos ----------------------------------------------------
export function videoFileUrl(id, vid) {
  return songUrl(id) + '/videos/' + encodeURIComponent(vid) + '/file'
}
export function uploadVideo(id, file, name) {
  return postForm(songUrl(id) + '/videos', 'video upload failed', { file, name: name || null }) // { id, name, ... }
}
export async function renameVideo(id, vid, name) {
  await call(songUrl(id) + '/videos/' + encodeURIComponent(vid), 'video rename failed', jsonOpts({ name }, 'PATCH'))
}
export async function deleteVideo(id, vid) {
  await call(songUrl(id) + '/videos/' + encodeURIComponent(vid), 'video delete failed', { method: 'DELETE' })
}

// --- per-song linked files (PDF sheet music, photos) --------------------------
export function attachmentFileUrl(id, aid) {
  return songUrl(id) + '/attachments/' + encodeURIComponent(aid) + '/file'
}
export function uploadAttachment(id, file) {
  return postForm(songUrl(id) + '/attachments', 'file upload failed', { file }) // { id, name, ... }
}
export async function renameAttachment(id, aid, name) {
  await call(songUrl(id) + '/attachments/' + encodeURIComponent(aid), 'file rename failed', jsonOpts({ name }, 'PATCH'))
}
export async function deleteAttachment(id, aid) {
  await call(songUrl(id) + '/attachments/' + encodeURIComponent(aid), 'file delete failed', { method: 'DELETE' })
}

export function addBackingTrack(id, file, name, onProgress) {
  return xhrUpload(songUrl(id) + '/backing/tracks', 'upload failed', { file, name: name || null }, onProgress)
}

export async function updateBackingTrack(id, tid, patch) {
  await call(songUrl(id) + '/backing/tracks/' + encodeURIComponent(tid), 'update failed', jsonOpts(patch, 'PATCH'))
}

export async function reorderBackingTracks(id, order) {
  await call(songUrl(id) + '/backing/tracks/reorder', 'reorder failed', jsonOpts({ order }))
}

export async function deleteBackingTrack(id, tid) {
  await call(songUrl(id) + '/backing/tracks/' + encodeURIComponent(tid), 'remove failed', { method: 'DELETE' })
}

export async function setBackingSync(id, data) {
  await call(songUrl(id) + '/backing/sync', 'sync save failed', jsonOpts(data))
}

// Upload a score file (.gp/.gpx/.gp5); returns { id } of the indexed song.
export function uploadSong(file) {
  return postForm('/api/songs/upload', 'upload failed', { file })
}

// Drop one song's cached JSON so it's re-parsed on the next load.
export async function recacheSong(id) {
  await call(songUrl(id) + '/recache', 'recache failed', { method: 'POST' })
}

// Persist the per-song MIDI mixer state (master + per-channel).
export async function setMidiMix(id, data) {
  await call(songUrl(id) + '/midi/mix', 'midi mix save failed', jsonOpts(data))
}

// --- per-song MIDI backing + global soundfont ---------------------------- //
export function songMidiUrl(id) {
  return songUrl(id) + '/midi'
}
export function uploadMidi(id, file) {
  return postForm(songMidiUrl(id), 'midi upload failed', { file })
}
export async function deleteMidi(id) {
  await call(songMidiUrl(id), 'midi delete failed', { method: 'DELETE' })
}
export async function generateMidi(id, opts = {}) {
  const r = await fetch(songMidiUrl(id) + '/generate?' + qs(opts), { method: 'POST' })
  // include the server's error body: it says WHY generation failed (no MuseScore…)
  if (!r.ok) {
    const body = await r.text().catch(() => '')
    let msg = body
    try { msg = JSON.parse(body).message || body } catch { /* not JSON */ }
    throw new Error('midi generate failed: ' + r.status + ' ' + msg)
  }
  return r.json()
}

// Global MIDI generation defaults (engine, humanizer) + which engines exist.
export function getMidiConfig() {
  return getJSON('/api/config', 'config fetch failed')
}
export async function setMidiConfig(cfg) {
  await call('/api/config', 'config save failed', jsonOpts(cfg))
}
// Tablature for a song (per stringed track), parsed lazily server-side from the
// Guitar Pro source. Returns { tracks: [{ name, instrument, tuning, capo, beats }] }.
export function fetchTab(id) {
  return getJSON('/api/songs/' + id + '/tab', 'tab fetch failed')
}

// Soundfonts: a server-side library (uploaded via the UI, stored on the data
// PVC); one is the global default used for MIDI playback.
export function soundfontFileUrl(name) {
  return '/api/soundfont/file/' + encodeURIComponent(name)
}
export function soundfontInfo(usage = false) {
  // { present, selected, files, tags: { name: [..] }, kinds: { name: 'gm'|'specific' } }
  // usage adds used: { name: count of saved mixes }, a scan of every mix server-side.
  return getJSON('/api/soundfont/info' + (usage ? '?usage=1' : ''), 'soundfont info failed')
}
export function renameSoundfont(from, to) {
  presetCache.delete(from)
  return getJSON('/api/soundfont/rename', 'soundfont rename failed', jsonOpts({ from, to })) // { files, selected, tags }
}
// Admin: classify a font. kind 'gm' = full set (default-eligible), 'specific' =
// subset (override-only), '' or 'auto' = auto-detect from preset coverage.
export function setSoundfontKind(name, kind) {
  return getJSON('/api/soundfont/kind', 'soundfont kind failed', jsonOpts({ name, kind })) // { kinds }
}
// Library feed: scores, backing tracks, videos and files users added, newest first.
export function fetchNews(limit = 30) {
  // [{ id, ts, user, kind: song|backing|video|attachment, song_id, label, title, artist }]
  return getJSON('/api/news?' + qs({ limit }), 'news failed')
}
// Admin: audit trail of API requests (user / ip / path / status). A non-empty
// `user` filters to that user; the response also lists the distinct users.
export function fetchAuditLog(limit = 100, offset = 0, user = '') {
  // { entries: [{ id, ts, user, ip, method, path, status, detail, error }], total, users }
  return getJSON('/api/admin/audit?' + qs({ limit, offset, user }), 'audit log failed')
}
// Admin: URL that downloads the full audit trail (optionally one user) as JSON.
export function auditDownloadUrl(user = '') {
  const q = qs({ user })
  return '/api/admin/audit/download' + (q ? '?' + q : '')
}

// Global channel presets: named instrument+fx bundles reusable on any song.
export function listChannelPresets() {
  return getJSON('/api/presets/channel', 'presets list failed') // { presets: [{ id, name, data, updated }] }
}
export function saveChannelPreset(name, data, id = '') {
  return getJSON('/api/presets/channel', 'preset save failed', jsonOpts({ id, name, data }))
}
export function deleteChannelPreset(id) {
  return getJSON('/api/presets/channel/' + encodeURIComponent(id), 'preset delete failed', { method: 'DELETE' })
}
export function setSoundfontTags(name, tags) {
  return getJSON('/api/soundfont/tags', 'soundfont tags failed', jsonOpts({ name, tags })) // { tags }
}
export function selectSoundfont(name) {
  return getJSON('/api/soundfont/select', 'soundfont select failed', jsonOpts({ name }))
}
// convert: compress .sf2 -> .sf3 in the background. quality is the libvorbis
// -q:a used for that pass (-1..10, higher = better and bigger); ignored when
// convert is false or the upload is not an .sf2.
export function uploadSoundfont(file, convert = true, quality, onProgress) {
  return xhrUpload('/api/soundfont/upload', 'soundfont upload failed', {
    file,
    convert: convert ? '1' : '0',
    quality: quality == null ? null : String(quality),
  }, onProgress) // { files, selected, converting }
}
export function soundfontJobs() {
  return getJSON('/api/soundfont/jobs', 'soundfont jobs failed') // { jobs: [{ name, state, error, started, done }] }
}
export function deleteSoundfont(name) {
  presetCache.delete(name)
  return getJSON(soundfontFileUrl(name), 'soundfont delete failed', { method: 'DELETE' })
}
// Fetch the SELECTED soundfont's bytes (see cachedBuffer). Refetches if the
// default changes. Call prefetchSoundfont() at app start to warm it.
export async function fetchSoundfont() {
  const info = await soundfontInfo()
  if (!info.selected) throw new Error('no soundfont installed')
  return fetchSoundfontByName(info.selected)
}
export function prefetchSoundfont() { fetchSoundfont().catch(() => { /* none yet */ }) }

// Preset list of one soundfont (name, program, bank), parsed server-side from the
// PHDR chunk. Cached in-memory (the response is immutable, also HTTP-cached).
const presetCache = new Map()
export function soundfontPresets(name) {
  if (!presetCache.has(name)) {
    // { name, presets: [{ name, program, bank, drum }] }
    presetCache.set(name, getJSON('/api/soundfont/presets/' + encodeURIComponent(name), 'soundfont presets failed')
      .catch((e) => { presetCache.delete(name); throw e }))
  }
  return presetCache.get(name)
}
// Fetch ANY soundfont's bytes by name (for loading it as a secondary bank).
// One cache with fetchSoundfont(), so a font that is both the default and a
// channel's font downloads once.
const sfByName = new Map()
export function fetchSoundfontByName(name) {
  return cachedBuffer(sfByName, name, soundfontFileUrl(name))
}

export function reindex(full = false) {
  return getJSON('/api/reindex' + (full ? '?full=true' : ''), 'reindex failed', { method: 'POST' })
}

export function clearCache() {
  return getJSON('/api/clearcache', 'clear cache failed', { method: 'POST' })
}

export function reindexStatus() {
  return getJSON('/api/reindex/status', 'status failed')
}
