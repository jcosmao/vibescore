<script setup>
import { ref, computed, onMounted } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import { prefetchSoundfont } from './api.js'
import { auth, loadAuth } from './auth.js'
import { initPlayer, player, queue } from './player.js'
import PlayerBar from './components/PlayerBar.vue'
import AppDialog from './components/AppDialog.vue'

// Create the global background player once, here in the app root's setup, so the
// audio engine (and its keyboard/warm listeners) lives for the whole app session
// and keeps playing across route changes — instead of dying with the song page.
initPlayer()
// build stamp: one look at the console tells which bundle actually runs
console.info('[vibescore] build', typeof __BUILD__ !== 'undefined' ? __BUILD__ : 'unknown')

// On a public /share page the visitor is anonymous: skip the authed bootstrap
// (/api/me, /api/soundfont/info) — those sit behind the SSO proxy and would just
// bounce to the login redirect. The shared view warms its own public soundfont.
const onShare = window.location.pathname.startsWith('/share')
onMounted(() => { if (!onShare) loadAuth() })
// Warm the MIDI soundfont in the background at app start so the first MIDI play
// is instant (it's large; the browser HTTP cache keeps it across reloads).
onMounted(() => { if (!onShare) prefetchSoundfont() })

// Theme (persisted). Default dark.
const theme = ref(localStorage.getItem('theme') || 'dark')
function applyTheme() { document.documentElement.setAttribute('data-theme', theme.value) }
applyTheme()
function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  localStorage.setItem('theme', theme.value)
  applyTheme()
}

// Logo swaps with theme: night (yellow) on dark, day (brown) on light.
const logoSrc = computed(() => theme.value === 'dark' ? '/logo-dark.png' : '/logo-light.png')

const route = useRoute()
// Active tab is driven by the query, which vue-router ignores for active-class.
const createTab = computed(() => route.path === '/create')
const midiTab = computed(() => route.path === '/midi')
const configTab = computed(() => route.path === '/config')
// public share pages show only the song — no app menu/header
const isShare = computed(() => route.path.startsWith('/share'))
// The app-wide player bar shows on every route EXCEPT the current song's own page,
// where SongSheet already renders the full transport + mixer (avoids two bars).
const onCurrentSongPage = computed(() =>
  (route.name === 'song' && String(route.params.id) === String(player.currentSongId)) ||
  (route.name === 'share' && route.params.token === player.currentPublicToken && !!player.currentPublicToken))
// visible when something is loaded OR the playlist has songs waiting to be played.
// Hidden on /create too: that page has its OWN fixed transport (the grid player),
// and the two bars stacked on top of each other made create's play unreachable.
const showPlayerBar = computed(() =>
  (player.hasSong || queue.length > 0) && !onCurrentSongPage.value && route.path !== '/create')
// Starred is the DEFAULT tab: bare `/` (and `?starred=1`) show the starred
// list; the full search sits behind `?starred=0`.
const starredTab = computed(() => route.path === '/' && route.query.starred !== '0')
const allTab = computed(() => route.path === '/' && route.query.starred === '0')
</script>

<template>
  <header class="app-header" v-if="!isShare">
    <h1><RouterLink to="/">
      <img class="brand" :src="logoSrc" alt="VibeScore" /></RouterLink></h1>
    <nav class="nav">
      <RouterLink to="/" :class="{ active: starredTab }">★ Starred</RouterLink>
      <RouterLink :to="{ path: '/', query: { starred: 0 } }" :class="{ active: allTab }">Search</RouterLink>
      <RouterLink to="/create" :class="{ active: createTab }">✎ Create</RouterLink>
      <RouterLink to="/midi" :class="{ active: midiTab }">
        <svg class="navico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
          <rect x="3" y="5" width="18" height="14" rx="1.5" /><line x1="9" y1="5" x2="9" y2="13" /><line x1="15" y1="5" x2="15" y2="13" />
        </svg> MIDI</RouterLink>
    </nav>
    <span class="spacer" />
    <a v-if="auth.admin" class="ico" href="/api/docs" target="_blank" rel="noopener" title="API docs (OpenAPI / Redoc)">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20" /><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2z" />
      </svg>
    </a>
    <RouterLink v-if="auth.admin" class="ico" :class="{ on: configTab }" to="/config" title="Configuration">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
        <circle cx="12" cy="12" r="3" />
      </svg>
    </RouterLink>
    <button class="ico" @click="toggleTheme" :title="theme === 'dark' ? 'Light mode' : 'Dark mode'">
      <svg v-if="theme === 'dark'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5 19 19M19 5l-1.5 1.5M6.5 17.5 5 19" />
      </svg>
      <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8Z" />
      </svg>
    </button>
    <span class="ident" v-if="auth.enabled" :title="auth.user">
      {{ auth.name || 'anonymous' }} <span class="role-badge" :class="auth.role">{{ auth.role.toUpperCase() }}</span>
    </span>
    <a class="ico" v-if="auth.enabled && auth.logoutUrl && auth.user" :href="auth.logoutUrl" title="Log out">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" /><polyline points="16 17 21 12 16 7" /><line x1="21" y1="12" x2="9" y2="12" />
      </svg>
    </a>
  </header>
  <main :class="{ 'has-playerbar': showPlayerBar }">
    <RouterView />
  </main>
  <PlayerBar v-if="showPlayerBar" />
  <AppDialog />
</template>

<style scoped>
/* keep page content clear of the fixed app-wide player bar: exact height
   published by PlayerBar as --playerbar-h (ResizeObserver), plus breathing room */
main.has-playerbar { padding-bottom: calc(var(--playerbar-h, 110px) + 16px); }
.nav { display: flex; gap: 14px; }
.nav a { color: var(--muted); font-size: 14px; padding: 4px 0; border-bottom: 2px solid transparent; }
.nav a .navico { width: 13px; height: 13px; vertical-align: -1.5px; }
.nav a.active { color: var(--fg); border-bottom-color: var(--accent); }
.spacer { flex: 1; }
.small { font-size: 12px; font-variant-numeric: tabular-nums; }
.ident { font-size: 13px; color: var(--fg); display: inline-flex; align-items: center; gap: 6px; }
.role-badge {
  font-size: 10px; font-weight: 700; letter-spacing: .5px;
  padding: 1px 6px; border-radius: 10px;
  border: 1px solid var(--border); color: var(--muted);
}
.role-badge.rw, .role-badge.admin { color: var(--accent); border-color: var(--accent); }
.ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 6px; background: transparent; border: 1px solid transparent; color: var(--muted);
  text-decoration: none;
}
.ico:hover:not(:disabled) { color: var(--fg); background: var(--border); }
.ico:disabled { opacity: .4; cursor: not-allowed; }
.ico svg { width: 18px; height: 18px; display: block; }
.ico.spin svg { animation: spin 1s linear infinite; }
.sfcfg { display: inline-flex; align-items: center; gap: 4px; }
.sfcfg select {
  max-width: 150px; background: var(--card); color: var(--fg);
  border: 1px solid var(--border); border-radius: 6px; padding: 3px 6px; font-size: 12px;
}
.sfcfg label.ico { cursor: pointer; }
@keyframes spin { to { transform: rotate(360deg); } }

/* phone: the header must NEVER exceed the viewport width — any overflow makes
   mobile Chrome lay the whole page out wider and zoom it out (tiny UI, taps
   land off-target). The nav scrolls horizontally instead; identity is dropped
   (the SSO proxy owns it anyway). */
@media (max-width: 640px) {
  .nav { flex: 1 1 auto; min-width: 0; overflow-x: auto; scrollbar-width: none; }
  .nav::-webkit-scrollbar { display: none; }
  .nav a { white-space: nowrap; }
  .ident { display: none; }
}
</style>
