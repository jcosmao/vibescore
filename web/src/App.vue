<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { prefetchSoundfont } from './api.js'
import { auth, loadAuth } from './auth.js'
import { initPlayer, player, queue } from './player.js'
import { ui, toggleSidebar, facets, loadFacets, recent, clearRecent, shortKey, openShare } from './ui.js'
import PlayerBar from './components/PlayerBar.vue'
import AppDialog from './components/AppDialog.vue'
import TagShareDialog from './components/TagShareDialog.vue'
import ShortcutHelp from './components/ShortcutHelp.vue'
import Icon from './components/Icon.vue'
import NewsFeed from './components/NewsFeed.vue'

// Create the global background player once, here in the app root's setup, so the
// audio engine (and its keyboard/warm listeners) lives for the whole app session
// and keeps playing across route changes — instead of dying with the song page.
initPlayer()
// build stamp: one look at the console tells which bundle actually runs
console.info('[vibescore] build', typeof __BUILD__ !== 'undefined' ? __BUILD__ : 'unknown')

// On a public /share page the visitor is anonymous: skip the authed bootstrap
// (/api/me, /api/soundfont/info, /api/facets) — those sit behind the SSO proxy and
// would just bounce to the login redirect. The shared view warms its own soundfont.
const onShare = window.location.pathname.startsWith('/share')
onMounted(() => { if (!onShare) loadAuth() })
// Warm the MIDI soundfont in the background at app start so the first MIDI play
// is instant (it's large; the browser HTTP cache keeps it across reloads).
onMounted(() => { if (!onShare) prefetchSoundfont() })
onMounted(() => { if (!onShare) loadFacets() })

// Theme (persisted). Default dark.
const theme = ref(localStorage.getItem('theme') || 'dark')
// Palette (persisted): the colour family; the toggle picks its dark or light variant.
const PALETTES = [['default', 'Default'], ['gruvbox', 'Gruvbox'], ['catppuccin', 'Catppuccin']]
const palette = ref(PALETTES.some((p) => p[0] === localStorage.getItem('palette')) ? localStorage.getItem('palette') : 'default')
function applyTheme() {
  document.documentElement.setAttribute('data-theme', theme.value)
  document.documentElement.setAttribute('data-scheme', palette.value)
}
applyTheme()
watch(palette, (p) => { localStorage.setItem('palette', p); applyTheme() })
function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  localStorage.setItem('theme', theme.value)
  applyTheme()
}

// Logo swaps with theme: night (yellow) on dark, day (brown) on light. The
// collapsed rail shows the square icon instead.
const logoSrc = computed(() => theme.value === 'dark' ? '/logo-dark.png' : '/logo-light.png')
const iconSrc = computed(() => theme.value === 'dark' ? '/icon-dark.png' : '/icon-light.png')

const route = useRoute()
const router = useRouter()
// Active item is driven by the query, which vue-router ignores for active-class.
const configTab = computed(() => route.path === '/config')
// public share pages show only the song — no app menu
const isShare = computed(() => route.path.startsWith('/share'))
// The app-wide player bar shows on every route EXCEPT the current song's own page,
// where SongSheet already renders the full transport + mixer (avoids two bars).
const onCurrentSongPage = computed(() =>
  (route.name === 'song' && String(route.params.id) === String(player.currentSongId)) ||
  (route.name === 'share' && route.params.token === player.currentPublicToken && !!player.currentPublicToken))
// visible when something is loaded OR the playlist has songs waiting to be played.
const showPlayerBar = computed(() => (player.hasSong || queue.length > 0) && !onCurrentSongPage.value)
// Starred is the DEFAULT tab: bare `/` (and `?starred=1`) show the starred
// list; the full library sits behind `?starred=0`.
const starredTab = computed(() => route.path === '/' && route.query.starred !== '0')
const allTab = computed(() => route.path === '/' && route.query.starred === '0')

// Sidebar tags filter the list through the URL; the search page follows the query.
// `tag` holds the caller's own tags, `stag` ("owner:tag") the ones shared with them.
const activeTags = computed(() => route.path === '/' ? [].concat(route.query.tag ?? []) : [])
const activeStags = computed(() => route.path === '/' ? [].concat(route.query.stag ?? []) : [])
function toggleTag(name, key = 'tag') {
  const cur = key === 'tag' ? activeTags.value : activeStags.value
  const next = cur.includes(name) ? cur.filter((t) => t !== name) : [...cur, name]
  const query = route.path === '/' ? { ...route.query } : { starred: '0' }
  // a shared tag lists the owner's songs: the viewer's own starred filter would hide them
  if (key === 'stag') query.starred = '0'
  delete query.offset
  if (next.length) query[key] = next
  else delete query[key]
  router.push({ path: '/', query })
}
watch(() => route.fullPath, () => { ui.drawer = false })
const initial = computed(() => (auth.name || auth.user || '?').charAt(0).toUpperCase())
</script>

<template>
  <div class="shell" :class="{ rail: !ui.sidebarOpen, share: isShare, qmix: ui.quickMix && onCurrentSongPage }">
    <aside v-if="!isShare" class="sidebar" :class="{ open: ui.drawer }">
      <div class="sb-head">
        <RouterLink to="/" class="sb-brand">
          <img class="brand" :src="logoSrc" alt="VibeScore" />
          <img class="brand-ico" :src="iconSrc" alt="VibeScore" />
        </RouterLink>
        <button class="ico sb-toggle" @click="toggleSidebar" :title="ui.sidebarOpen ? 'Collapse the sidebar' : 'Expand the sidebar'">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="4" width="18" height="16" rx="2" /><path d="M9 4v16" />
            <path v-if="ui.sidebarOpen" d="m16 10-2 2 2 2" /><path v-else d="m14 10 2 2-2 2" />
          </svg>
        </button>
      </div>

      <nav class="sb-nav">
        <RouterLink to="/" :class="{ active: starredTab }" title="Starred">
          <Icon name="star" :filled="starredTab" /><span class="sb-label">Starred</span></RouterLink>
        <RouterLink :to="{ path: '/', query: { starred: 0 } }" :class="{ active: allTab }" title="Library">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M4 19V5M9 19V5M14 19l-3-14M19 19 16 5" />
          </svg><span class="sb-label">Library</span>
          <span v-if="facets.count" class="sb-count">{{ facets.count.toLocaleString() }}</span></RouterLink>
      </nav>

      <div v-if="recent.length" class="sb-recent">
        <span class="sb-title">Recent <button class="sb-clear" @click="clearRecent" title="Clear the recent list">Clear</button></span>
        <RouterLink v-for="r in recent" :key="r.id" :to="{ name: 'song', params: { id: r.id } }" class="rc"
          :class="{ cur: String(r.id) === String(player.currentSongId) }" :title="r.title + (r.artist ? ' - ' + r.artist : '')">
          <span class="rc-key">{{ shortKey(r.key) }}</span>
          <span class="rc-text"><span class="rc-title">{{ r.title }}</span><span class="rc-artist">{{ r.artist }}</span></span>
        </RouterLink>
      </div>

      <NewsFeed />

      <div v-if="facets.tags && facets.tags.length" class="sb-tags">
        <span class="sb-title">My tags
          <button v-if="auth.canWrite" class="sb-clear" @click="openShare()" title="Share a tag with other users or a group">Share</button>
        </span>
        <div class="sb-tagrow">
          <button v-for="t in facets.tags" :key="t.name" class="tag-pill" :class="{ on: activeTags.includes(t.name) }"
            :title="t.shared ? 'Shared with ' + t.shared + (t.shared === 1 ? ' user or group' : ' users or groups') : ''"
            @click="toggleTag(t.name)"><span v-if="t.shared" class="tp-shared"></span>{{ t.name }} <span class="tp-count">{{ t.count }}</span></button>
        </div>
      </div>

      <div v-if="facets.shared_tags && facets.shared_tags.length" class="sb-tags">
        <span class="sb-title">Shared with me</span>
        <div class="sb-tagrow">
          <button v-for="t in facets.shared_tags" :key="t.owner + ':' + t.name" class="tag-pill"
            :class="{ on: activeStags.includes(t.owner + ':' + t.name) }" :title="'Shared by ' + t.owner"
            @click="toggleTag(t.owner + ':' + t.name, 'stag')">{{ t.name }} <span class="tp-owner">{{ t.owner }}</span> <span class="tp-count">{{ t.count }}</span></button>
        </div>
      </div>

      <div class="sb-foot">
        <div v-if="auth.enabled" class="ident" :title="auth.user">
          <span class="avatar">{{ initial }}</span>
          <span class="ident-text">
            <span class="ident-name">{{ auth.name || 'anonymous' }}</span>
            <span class="role-badge" :class="auth.role">{{ auth.role.toUpperCase() }}</span>
          </span>
        </div>
        <div class="sb-tools">
          <RouterLink class="ico" :class="{ on: configTab }" to="/config" title="Configuration">
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
            <circle cx="12" cy="12" r="3" />
            </svg>
          </RouterLink>
          <a class="ico" v-if="auth.enabled && auth.logoutUrl && auth.user" :href="auth.logoutUrl" title="Log out">
            <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" /><polyline points="16 17 21 12 16 7" /><line x1="21" y1="12" x2="9" y2="12" />
            </svg>
          </a>
        </div>
      </div>
    </aside>
    <div v-if="ui.drawer" class="drawer-veil" @click="ui.drawer = false"></div>

    <main :class="{ 'has-playerbar': showPlayerBar }">
      <div v-if="!isShare" class="topbar">
        <button class="ico" :class="{ on: ui.helpOpen }" @click="ui.helpOpen = !ui.helpOpen" title="Keyboard shortcuts (?)">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect x="2" y="6" width="20" height="12" rx="2" /><path d="M6 10h.01M10 10h.01M14 10h.01M18 10h.01M7 14h10" />
          </svg>
        </button>
        <select v-model="palette" class="palette-pick" title="Colour theme" aria-label="Colour theme">
          <option v-for="p in PALETTES" :key="p[0]" :value="p[0]">{{ p[1] }}</option>
        </select>
        <button class="ico" @click="toggleTheme" :title="theme === 'dark' ? 'Light mode' : 'Dark mode'">
          <svg aria-hidden="true" v-if="theme === 'dark'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="4" /><path d="M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5 19 19M19 5l-1.5 1.5M6.5 17.5 5 19" />
          </svg>
          <svg aria-hidden="true" v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M21 12.8A9 9 0 1 1 11.2 3 7 7 0 0 0 21 12.8Z" />
          </svg>
        </button>
      </div>
      <RouterView />
    </main>
    <PlayerBar v-if="showPlayerBar" />

    <!-- phone: bottom tab bar instead of the sidebar; Menu slides the sidebar in -->
    <nav v-if="!isShare" class="tabbar">
      <RouterLink to="/" :class="{ active: starredTab }"><Icon name="star" :filled="starredTab" />Starred</RouterLink>
      <RouterLink :to="{ path: '/', query: { starred: 0 } }" :class="{ active: allTab }">
        <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>Library</RouterLink>
      <RouterLink to="/config" :class="{ active: configTab }">
        <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2Z" />
            <circle cx="12" cy="12" r="3" /></svg>Settings</RouterLink>
      <button :class="{ active: ui.drawer }" @click="ui.drawer = !ui.drawer">
        <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M4 6h16M4 12h16M4 18h16" /></svg>Menu</button>
    </nav>
  </div>
  <TagShareDialog v-if="!isShare" />
  <AppDialog />
  <ShortcutHelp v-if="!isShare" v-model="ui.helpOpen" />
</template>

<style scoped>
.shell { --sidebar-w: 240px; }
.shell.rail { --sidebar-w: 68px; }
.shell.share { --sidebar-w: 0px; }

.sidebar {
  position: fixed; top: 0; bottom: 0; left: 0; z-index: 40; width: var(--sidebar-w);
  display: flex; flex-direction: column; gap: 22px; padding: 16px 12px;
  background: var(--sidebar); border-right: 1px solid var(--border);
  overflow-y: auto; overflow-x: hidden; scrollbar-width: thin;
}
.sb-head { display: flex; align-items: center; gap: 6px; min-height: 40px; }
.sb-brand { display: flex; align-items: center; padding: 0 4px; min-width: 0; }
.sb-brand .brand { height: 32px; width: auto; display: block; }
.sb-brand .brand-ico { height: 32px; width: 32px; display: none; }
.sb-toggle { margin-left: auto; }

.sb-nav { display: flex; flex-direction: column; gap: 2px; }
.sb-nav a {
  display: flex; align-items: center; gap: 12px; padding: 9px 12px; border-radius: 10px;
  color: var(--muted); font-size: 14px; white-space: nowrap;
}
.sb-nav a:hover { color: var(--fg); background: var(--card); }
.sb-nav a.active { color: var(--fg); font-weight: 600; background: var(--active-bg); }
.sb-nav a.active > svg { color: var(--accent); }
.sb-nav svg { width: 18px; height: 18px; flex: none; }
.sb-count { margin-left: auto; font-family: var(--mono); font-size: 11px; font-weight: 400; color: var(--muted); }

.sb-tags { display: flex; flex-direction: column; gap: 10px; }
.sb-recent { display: flex; flex-direction: column; gap: 2px; }
.sb-recent .sb-title, .sb-tags .sb-title { display: flex; align-items: center; }
.sb-recent .sb-title { margin-bottom: 4px; }
.sb-clear { min-height: 32px; margin-block: -10px; margin-left: auto; padding: 0; background: none; border: none; font-size: 11px; color: var(--muted);
  text-transform: none; letter-spacing: 0; font-weight: 400; }
.sb-clear:hover:not(:disabled) { color: var(--fg); }
.rc { display: flex; align-items: center; gap: 10px; padding: 5px 10px; border-radius: 8px; min-width: 0; }
.rc:hover { background: var(--card); }
.rc.cur { background: var(--active-bg); }
.rc.cur .rc-title, .rc.cur .rc-key { color: var(--accent); }
.rc-key { width: 30px; height: 30px; flex: none; border-radius: 7px; background: var(--chip-bg); display: flex;
  align-items: center; justify-content: center; font-family: var(--display); font-weight: 700; font-size: 12px; }
.rc-text { display: flex; flex-direction: column; min-width: 0; }
.rc-title { font-size: 13px; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.rc-artist { font-size: 11px; color: var(--muted); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.sb-title { padding: 0 12px; font-size: 11px; font-weight: 600; color: var(--muted); }
.sb-tagrow { display: flex; flex-wrap: wrap; gap: 6px; padding: 0 8px; }

.sb-foot { margin-top: auto; display: flex; flex-direction: column; gap: 10px; }
.ident { display: flex; align-items: center; gap: 10px; padding: 8px 10px; border-radius: 10px; background: var(--card); min-width: 0; }
.avatar {
  width: 32px; height: 32px; flex: none; border-radius: 50%; display: flex; align-items: center; justify-content: center;
  background: var(--active-bg); color: var(--accent-ink); font-weight: 700;
}
.ident-text { display: flex; flex-direction: column; align-items: flex-start; gap: 3px; min-width: 0; }
.ident-name { font-size: 13px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 100%; }
.role-badge {
  font-size: 9px; font-weight: 700; letter-spacing: .5px;
  padding: 1px 6px; border-radius: 10px;
  border: 1px solid var(--border); color: var(--muted);
}
.role-badge.rw, .role-badge.admin { color: var(--accent); border-color: var(--accent); }
.sb-tools { display: flex; align-items: center; justify-content: space-between; gap: 2px; }
/* top-right of every page: shortcut help and theme toggle */
.topbar { display: flex; justify-content: flex-end; align-items: center; gap: 2px; height: 36px; margin: -16px -20px 0 0; }
.palette-pick { height: 28px; padding: 0 6px; margin-right: 2px; font-size: 12px; color: var(--muted); background: transparent;
  border: 1px solid var(--field-edge); border-radius: 8px; cursor: pointer; }
.palette-pick:hover, .palette-pick:focus { color: var(--fg); background: var(--card); border-color: var(--border); }

.ico {
  display: inline-flex; align-items: center; justify-content: center;
  padding: 7px; background: transparent; border: 1px solid transparent; border-radius: 8px; color: var(--muted);
  text-decoration: none;
}
.ico:hover:not(:disabled) { color: var(--fg); background: var(--card); border-color: transparent; }
.ico.on { color: var(--accent); }
.ico svg { width: 18px; height: 18px; display: block; }

/* collapsed: an icon rail */
.rail .sidebar { padding: 16px 10px; align-items: center; }
.rail .sb-head { flex-direction: column; }
.rail .sb-toggle { margin-left: 0; }
.rail .sb-brand .brand { display: none; }
.rail .sb-brand .brand-ico { display: block; }
.rail .sb-label, .rail .sb-count, .rail .sb-tags, .rail .ident-text, .rail .sb-recent, .rail .sb-news { display: none; }
.rail .sb-nav a { padding: 10px; justify-content: center; }
.rail .ident { padding: 4px; background: none; }
.rail .sb-tools { flex-direction: column; align-items: center; }

/* the quick mix (SongSheet) is a fixed right sidebar on the current song's page */
@media (min-width: 900px) { .shell.qmix { --rsb-w: 300px; } }

main {
  margin-left: var(--sidebar-w);
  margin-right: var(--rsb-w, 0px);
  padding: 28px 36px 40px;
}
/* keep page content clear of the fixed app-wide player bar: exact height
   published by PlayerBar as --playerbar-h (ResizeObserver), plus breathing room */
main.has-playerbar { padding-bottom: calc(var(--playerbar-h, 110px) + 16px); }

.tabbar, .drawer-veil { display: none; }

/* phone: no sidebar column; a bottom tab bar, and the sidebar becomes a drawer.
   Nothing may exceed the viewport width (mobile Chrome would zoom the page out). */
@media (max-width: 640px) {
  .shell { --sidebar-w: 0px; --tabbar-h: calc(56px + env(safe-area-inset-bottom)); }
  .shell.rail { --sidebar-w: 0px; }
  .sidebar { width: 272px; transform: translateX(-100%); transition: transform .2s ease; box-shadow: none; }
  .sidebar.open { transform: none; box-shadow: 0 0 40px var(--shade-3); }
  /* the drawer is always the full sidebar, whatever the desktop rail state */
  .rail .sidebar { padding: 16px 12px; align-items: stretch; }
  .rail .sb-head { flex-direction: row; }
  .rail .sb-brand .brand { display: block; }
  .rail .sb-brand .brand-ico { display: none; }
  .rail .sb-label, .rail .sb-count, .rail .ident-text { display: initial; }
  .rail .sb-tags, .rail .sb-recent, .rail .sb-news { display: flex; }
  .rail .sb-nav a { padding: 9px 12px; justify-content: flex-start; }
  .rail .ident { padding: 8px 10px; background: var(--card); }
  .rail .sb-tools { flex-direction: row; }
  .sb-toggle { display: none; }
  .drawer-veil { display: block; position: fixed; inset: 0; z-index: 39; background: var(--scrim); }

  main { padding: 16px 12px calc(var(--tabbar-h) + 16px); }
  .topbar { margin: -10px -4px 0 0; }
  main.has-playerbar { padding-bottom: calc(var(--playerbar-h, 110px) + var(--tabbar-h) + 16px); }

  .tabbar {
    display: grid; grid-template-columns: repeat(4, minmax(0, 1fr));
    position: fixed; left: 0; right: 0; bottom: 0; z-index: 35;
    height: var(--tabbar-h); padding-bottom: env(safe-area-inset-bottom);
    background: var(--sidebar); border-top: 1px solid var(--border);
  }
  .tabbar a, .tabbar button {
    display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px;
    font: inherit; font-size: 11px; color: var(--muted); background: none; border: none; border-radius: 0; padding: 0;
  }
  .tabbar a.active, .tabbar button.active { color: var(--accent); }
  .tabbar svg { width: 20px; height: 20px; }
}
</style>
