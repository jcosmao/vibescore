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

export async function syncLyrics(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/lyrics/sync', { method: 'POST' })
  if (!r.ok) {
    let msg = 'sync failed: ' + r.status
    try { const j = await r.json(); if (j && j.message) msg = j.message } catch {}
    throw new Error(msg)
  }
  return r.json()
}

export async function clearLyricsSync(id) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/lyrics/sync', { method: 'DELETE' })
  if (!r.ok && r.status !== 204) throw new Error('clear failed: ' + r.status)
}

export async function setBackingSync(id, data) {
  const r = await fetch('/api/songs/' + encodeURIComponent(id) + '/backing/sync', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(data),
  })
  if (!r.ok && r.status !== 204) throw new Error('sync save failed: ' + r.status)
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
