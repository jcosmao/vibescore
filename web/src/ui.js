import { reactive, ref } from 'vue'
import { getFacets } from './api.js'

// App shell state: sidebar expanded or collapsed to an icon rail (persisted),
// and the phone drawer (the sidebar slid over the page).
const SKEY = 'vibescore.sidebar'
export const ui = reactive({ sidebarOpen: localStorage.getItem(SKEY) !== 'rail', drawer: false, helpOpen: false })
// Quick mix: right sidebar on the current song's page (mute / solo / volume).
ui.quickMix = localStorage.getItem('quickMix') === '1'
export function toggleQuickMix() {
  ui.quickMix = !ui.quickMix
  localStorage.setItem('quickMix', ui.quickMix ? '1' : '0')
}
export function toggleSidebar() {
  ui.sidebarOpen = !ui.sidebarOpen
  localStorage.setItem(SKEY, ui.sidebarOpen ? 'open' : 'rail')
}

// Search facets, shared by the search page (filters) and the sidebar (song
// count, personal tags). Reloaded after a tag edit.
export const facets = ref({ signatures: [], keys: [], pattern_types: [], tags: [], shared_tags: [], tempo_min: 0, tempo_max: 0, count: 0 })
// The "share a tag" dialog (TagShareDialog.vue, mounted in App.vue).
export const shareDlg = reactive({ open: false, tag: '' })
export function openShare(tag = '') { shareDlg.tag = tag; shareDlg.open = true }
export function loadFacets() {
  return getFacets().then((f) => { facets.value = f }).catch(() => { /* keep the last ones */ })
}

// Recently opened songs (sidebar), newest first, per browser like the playlist.
const RKEY = 'vibescore.recent'
function loadRecent() { try { return JSON.parse(localStorage.getItem(RKEY) || '[]') } catch { return [] } }
export const recent = reactive(loadRecent())
export function addRecent(id, m) {
  const i = recent.findIndex((r) => String(r.id) === String(id))
  if (i >= 0) recent.splice(i, 1)
  recent.unshift({ id, title: m.title || '', artist: m.artist || '', key: m.key || '' })
  recent.splice(8)
  localStorage.setItem(RKEY, JSON.stringify(recent))
}
export function clearRecent() {
  recent.splice(0)
  localStorage.setItem(RKEY, '[]')
}

// "Eb Major" -> "Eb", "C# Minor" -> "C#m": key tiles (phone rows, recent list)
export function shortKey(key) {
  if (!key) return '-'
  const [root, mode] = key.split(' ')
  return mode === 'Minor' ? root + 'm' : root
}
