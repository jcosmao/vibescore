import { reactive, ref } from 'vue'
import { getFacets } from './api.js'

// App shell state: sidebar expanded or collapsed to an icon rail (persisted),
// and the phone drawer (the sidebar slid over the page).
const SKEY = 'vibescore.sidebar'
export const ui = reactive({ sidebarOpen: localStorage.getItem(SKEY) !== 'rail', drawer: false })
export function toggleSidebar() {
  ui.sidebarOpen = !ui.sidebarOpen
  localStorage.setItem(SKEY, ui.sidebarOpen ? 'open' : 'rail')
}

// Search facets, shared by the search page (filters) and the sidebar (song
// count, personal tags). Reloaded after a tag edit.
export const facets = ref({ signatures: [], keys: [], pattern_types: [], tags: [], tempo_min: 0, tempo_max: 0, count: 0 })
export function loadFacets() {
  return getFacets().then((f) => { facets.value = f }).catch(() => { /* keep the last ones */ })
}
