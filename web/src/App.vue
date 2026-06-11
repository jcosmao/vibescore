<script setup>
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { RouterLink, RouterView, useRoute } from 'vue-router'
import { reindex, reindexStatus, clearCache } from './api.js'
import { auth, loadAuth } from './auth.js'

onMounted(loadAuth)

// Theme (persisted). Default dark.
const theme = ref(localStorage.getItem('theme') || 'dark')
function applyTheme() { document.documentElement.setAttribute('data-theme', theme.value) }
applyTheme()
function toggleTheme() {
  theme.value = theme.value === 'dark' ? 'light' : 'dark'
  localStorage.setItem('theme', theme.value)
  applyTheme()
}

const route = useRoute()
// Active tab is driven by the query, which vue-router ignores for active-class.
const starredTab = computed(() => route.path === '/' && route.query.starred === '1')
const allTab = computed(() => route.path === '/' && route.query.starred !== '1')

const indexing = ref(false)
const idxStats = ref(null)
let poll = null

async function startReindex(full = false) {
  if (indexing.value) return
  if (full && !confirm('Full reindex: re-parse every file and clear caches. Continue?')) return
  try {
    await reindex(full)
    indexing.value = true
    poll = setInterval(checkStatus, 1000)
  } catch (e) {
    alert(String(e))
  }
}

const clearing = ref(false)
async function doClearCache() {
  if (clearing.value) return
  clearing.value = true
  try {
    await clearCache()
  } catch (e) {
    alert(String(e))
  } finally {
    clearing.value = false
  }
}

async function checkStatus() {
  try {
    const s = await reindexStatus()
    idxStats.value = s.stats
    if (!s.running) {
      indexing.value = false
      clearInterval(poll)
      poll = null
    }
  } catch { /* ignore */ }
}

onUnmounted(() => poll && clearInterval(poll))
</script>

<template>
  <header class="app-header">
    <h1><RouterLink to="/">
      <svg class="brand" viewBox="0 0 100 60" fill="none" aria-hidden="true">
        <defs>
          <linearGradient id="vibeRainbow" x1="0" y1="60" x2="100" y2="0" gradientUnits="userSpaceOnUse">
            <stop offset="0" stop-color="#ff8a9b"/>
            <stop offset="0.25" stop-color="#ffb36b"/>
            <stop offset="0.5" stop-color="#ffd84d"/>
            <stop offset="0.7" stop-color="#5fd6a0"/>
            <stop offset="0.86" stop-color="#5fb3f5"/>
            <stop offset="1" stop-color="#b07bff"/>
          </linearGradient>
        </defs>
        <path d="M4 40 C18 18 30 18 44 38 S70 60 96 28" stroke="url(#vibeRainbow)" stroke-width="5" stroke-linecap="round"/>
        <g font-family="sans-serif">
          <text x="14" y="30" font-size="22" fill="#ff5d8f" transform="rotate(-18 14 30)">&#x266A;</text>
          <text x="34" y="20" font-size="26" fill="#f5a623" transform="rotate(12 34 20)">&#x266B;</text>
          <text x="54" y="46" font-size="20" fill="#2bb673" transform="rotate(-12 54 46)">&#x2669;</text>
          <text x="70" y="22" font-size="24" fill="#4a9ff5" transform="rotate(16 70 22)">&#x266C;</text>
          <text x="88" y="40" font-size="19" fill="#a06bff" transform="rotate(-8 88 40)">&#x266A;</text>
        </g>
        <circle cx="26" cy="44" r="1.6" fill="#ffd84d"/>
        <circle cx="62" cy="14" r="1.6" fill="#5fb3f5"/>
        <circle cx="82" cy="48" r="1.6" fill="#ff8a9b"/>
      </svg> VibeScore</RouterLink></h1>
    <nav class="nav">
      <RouterLink to="/" :class="{ active: allTab }">All</RouterLink>
      <RouterLink :to="{ path: '/', query: { starred: 1 } }" :class="{ active: starredTab }">★ My songs</RouterLink>
    </nav>
    <span class="spacer" />
    <span class="muted small" v-if="indexing && idxStats">{{ idxStats.Indexed }}/{{ idxStats.Scanned }}</span>
    <button class="ico" :class="{ spin: indexing }" @click="startReindex(false)" :disabled="indexing || !auth.admin" :title="auth.admin ? 'Reindex (incremental)' : 'Admin only'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="21 3 21 8 16 8" /><polyline points="3 21 3 16 8 16" />
        <path d="M20 8A8 8 0 0 0 6 5.5L3 8" /><path d="M4 16a8 8 0 0 0 14 2.5L21 16" />
      </svg>
    </button>
    <button class="ico" @click="startReindex(true)" :disabled="indexing || !auth.admin" :title="auth.admin ? 'Full reindex (re-parse all + clear caches)' : 'Admin only'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <ellipse cx="12" cy="5" rx="8" ry="3" /><path d="M4 5v6a8 3 0 0 0 16 0V5" /><path d="M4 11v6a8 3 0 0 0 16 0v-6" />
      </svg>
    </button>
    <button class="ico" @click="doClearCache" :disabled="clearing || !auth.admin" :title="auth.admin ? 'Clear cached song JSON' : 'Admin only'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="3 6 5 6 21 6" /><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6" />
        <path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" /><line x1="10" y1="11" x2="10" y2="17" /><line x1="14" y1="11" x2="14" y2="17" />
      </svg>
    </button>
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
  <main>
    <RouterView />
  </main>
</template>

<style scoped>
.nav { display: flex; gap: 14px; }
.nav a { color: var(--muted); font-size: 14px; padding: 4px 0; border-bottom: 2px solid transparent; }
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
@keyframes spin { to { transform: rotate(360deg); } }
</style>
