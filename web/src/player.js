import { reactive, computed, watch, ref } from 'vue'
import { transposeSong } from './chordlib.js'
import { getSong } from './api.js'
import { usePlayback } from './usePlayback.js'

// The global background player.
//
// usePlayback (the audio engine + transport + mixers) used to be created INSIDE
// SongSheet.vue, so it tore down on navigation and audio died when you left the
// song page. It now lives here as an app-lifetime singleton: created once (inside
// App.vue's setup, so its onMounted/onUnmounted bind to the app root — mounted
// once, torn down never), it keeps playing across route changes. SongSheet became
// a viewer that follows this player; PlayerBar is the one persistent transport.
//
// `state` holds the reactive inputs the engine reads — the same shape usePlayback
// used to get as SongSheet's props. Changing `state.song` swaps the per-song bits
// (sequencer/backing/mixer) while the engine itself lives on.
const state = reactive({ song: null, songId: null, publicToken: '' })

const EMPTY = { sections: [], metadata: {}, chords: {} }
const view = computed(() => (state.song ? transposeSong(state.song, state.song.transpose || 0) : EMPTY))
const meta = computed(() => view.value.metadata || {})

// A stable key for "which song is current", so a viewer can tell whether it is the
// one playing. Authed songs key on their id; public-share songs (id null) on token.
export function keyOf(songId, publicToken) {
  if (songId != null) return String(songId)
  if (publicToken) return 'pub:' + publicToken
  return null
}

// Reactive "who's current" — read by viewers (SongSheet) and PlayerBar (v-if +
// the song label / link).
export const player = reactive({
  currentSongId: null,
  currentKey: null,
  currentPublicToken: '',
  currentTitle: '',
  currentArtist: '',
  hasSong: false,
})

// --- the queue (Phase 2) --------------------------------------------------- //
// An ordered playlist of light song refs, persisted per-device in localStorage
// (no server-side playlists). Enqueue
// never interrupts; the current song is whichever the engine holds. Prev/next and
// auto-advance walk this order.
const QKEY = 'vibescore.queue'
function loadQueue() { try { return JSON.parse(localStorage.getItem(QKEY) || '[]') } catch { return [] } }
export const queue = reactive(loadQueue())
function persistQueue() { try { localStorage.setItem(QKEY, JSON.stringify([...queue])) } catch { /* quota */ } }

// Position last played from the queue. Kept explicitly because the same song can
// be queued twice: looking it up by id would always find the first copy, so
// auto-advance from the second one jumped back and looped.
const queuePos = ref(-1)
// index of the current song within the queue (-1 if the current song isn't queued)
export const queueIndex = computed(() => {
  const i = queuePos.value
  if (i >= 0 && i < queue.length && String(queue[i].id) === String(player.currentSongId)) return i
  return queue.findIndex((q) => String(q.id) === String(player.currentSongId))
})

// Append a song to the queue WITHOUT touching current playback. `s` is a song row
// (id + metadata) or a {id,title,artist} lite ref.
export function enqueue(s) {
  const id = s.id
  if (id == null) return
  const title = s.title || (s.metadata && s.metadata.title) || ''
  const artist = s.artist || (s.metadata && s.metadata.artist) || ''
  queue.push({ id, title, artist })
  persistQueue()
}
export function removeFromQueue(i) {
  if (i < 0 || i >= queue.length) return
  const wasCurrent = i === queueIndex.value
  queue.splice(i, 1)
  if (i < queuePos.value) queuePos.value--
  persistQueue()
  // removing the current song advances to what slid into its slot (spec)
  if (wasCurrent) { if (i < queue.length) playQueueAt(i); else pausePlayback() }
}
export function moveInQueue(from, to) {
  if (from === to || from < 0 || to < 0 || from >= queue.length || to >= queue.length) return
  const [it] = queue.splice(from, 1)
  queue.splice(to, 0, it)
  const p = queuePos.value
  if (p === from) queuePos.value = to
  else if (from < p && to >= p) queuePos.value = p - 1
  else if (from > p && to <= p) queuePos.value = p + 1
  persistQueue()
}
export function clearQueue() { queue.splice(0, queue.length); queuePos.value = -1; persistQueue() }

// Play the queue item at index i (fetch its full song, become current, play).
export async function playQueueAt(i) {
  const it = queue[i]
  if (!it) return
  try {
    const song = await getSong(it.id)
    queuePos.value = i
    playSong(song, it.id)
  } catch { /* gone / unreachable */ }
}
// Prev/next walk the queue order relative to the current song. If the current song
// isn't in the queue, next starts at the top.
export function next() {
  const i = queueIndex.value
  const n = i >= 0 ? i + 1 : 0
  if (n < queue.length) playQueueAt(n)
}
export function prev() {
  const i = queueIndex.value
  if (i > 0) playQueueAt(i - 1)
  else pb && pb.restart() // no previous item → just restart the current song
}
function pausePlayback() { if (pb && pb.playing.value) pb.togglePlay() }

let pb = null
// Created once, from App.vue's setup(). Idempotent.
export function initPlayer() {
  if (pb) return pb
  pb = usePlayback({ props: state, view, meta, emit: onEmit })
  // Auto-advance: when the current song plays through to its end, move to the next
  // queue item. Source-agnostic — watch the unified transport clock (songCur/Dur)
  // rather than hooking each engine's end callback. Patterns loop forever (never
  // end) and a loop region repeats, so both are excluded. `armed` makes it fire
  // exactly once per play-through (the clock parks at the end while playing).
  let armed = false
  watch(() => pb.songCur.value, (cur) => {
    const dur = pb.songDur.value
    const pattern = state.song && state.song.category === 'pattern'
    if (!pb.playing.value || pattern || pb.hasLoop.value || !(dur > 0)) { armed = false; return }
    if (cur >= dur - 0.25) {
      if (armed) return
      armed = true
      const i = queueIndex.value
      if (i >= 0 && i + 1 < queue.length) playQueueAt(i + 1)
      else pausePlayback() // end of the queue (or unqueued) — stop at the end
    } else {
      armed = false
    }
  })
  return pb
}
export function usePlayer() { return pb || initPlayer() }

// Make `song` the current player song WITHOUT starting it (used by "changed"
// reloads and as the shared half of playSong). Fully swaps the per-song engine
// state to the new song.
export function setCurrentSong(song, songId = null, publicToken = '') {
  const p = usePlayer()
  p.loadSong(song, songId, publicToken)
  state.song = song
  state.songId = songId
  state.publicToken = publicToken
  player.currentSongId = songId
  player.currentKey = keyOf(songId, publicToken)
  player.currentPublicToken = publicToken || ''
  const m = (song && song.metadata) || {}
  player.currentTitle = m.title || ''
  player.currentArtist = m.artist || ''
  player.hasSong = !!song
}

// The view and the player can hold different copies of the same song (the player
// keeps the one it was started with across reloads of the view): a transpose
// made in the view must reach the playing copy too.
export function setCurrentTranspose(songId, n) {
  if (state.song && !state.publicToken && String(state.songId) === String(songId)) state.song.transpose = n
}

// "Play this" / queue-click / (Phase 2) auto-advance: become current and play
// from the top.
export function playSong(song, songId = null, publicToken = '') {
  setCurrentSong(song, songId, publicToken)
  pb.restart()
  pb.togglePlay()
}

// The engine emits 'changed' after an edit that needs the song reloaded (a backing
// stem or replacement MIDI was uploaded). Refetch and re-load into the player.
async function onEmit(evt) {
  if (evt !== 'changed' || state.songId == null) return
  try {
    const fresh = await getSong(state.songId) // public shares have no songId: returned above
    setCurrentSong(fresh, state.songId, state.publicToken)
  } catch { /* ignore — keep the current song */ }
}
