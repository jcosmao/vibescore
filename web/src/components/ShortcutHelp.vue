<script setup>
import { nextTick, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { toggleQuickMix } from '../ui.js'

const router = useRouter()
const open = defineModel({ type: Boolean, default: false })

const KEYS = [
  ['Space', 'Play / pause'],
  ['← →', 'Previous / next bar'],
  ['↑ ↓', 'Previous / next section'],
  ['Home', 'Back to the first bar'],
  ['M', 'Metronome on / off'],
  ['X', 'Quick mix (song page)'],
  ['/', 'Search'],
  ['?', 'This help'],
]

async function focusSearch() {
  if (!document.querySelector('.search-bar input')) {
    await router.push({ path: '/', query: { starred: 0 } })
    await nextTick()
  }
  const el = document.querySelector('.search-bar input')
  if (el) { el.focus(); el.select() }
}

function onKey(e) {
  if (e.ctrlKey || e.metaKey || e.altKey) return
  if (open.value && e.key === 'Escape') { open.value = false; return }
  const el = document.activeElement
  if (el && (/^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName) || el.isContentEditable)) return
  if (e.key === '?') { e.preventDefault(); open.value = !open.value }
  else if (e.key === '/') { e.preventDefault(); open.value = false; focusSearch() }
  else if (e.key === 'x' || e.key === 'X') toggleQuickMix()
}
onMounted(() => window.addEventListener('keydown', onKey))
onUnmounted(() => window.removeEventListener('keydown', onKey))
</script>

<template>
  <Teleport to="body">
    <div v-if="open" class="kh-back" @click.self="open = false">
      <div class="kh" role="dialog" aria-modal="true" aria-label="Keyboard shortcuts">
        <div class="kh-head">
          <span>Keyboard shortcuts</span>
          <button class="kh-x" @click="open = false" title="Close (Esc)">&times;</button>
        </div>
        <div v-for="[k, what] in KEYS" :key="k" class="kh-row">
          <span class="kh-keys"><kbd v-for="part in k.split(' ')" :key="part">{{ part }}</kbd></span>
          <span>{{ what }}</span>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.kh-back { position: fixed; inset: 0; z-index: 2000; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); }
.kh { width: min(380px, 92vw); padding: 16px 18px; background: var(--card); border: 1px solid var(--border);
  border-radius: 12px; box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); }
.kh-head { display: flex; align-items: center; font-weight: 600; margin-bottom: 10px; }
.kh-x { margin-left: auto; background: none; border: none; color: var(--muted); font-size: 20px; line-height: 1; cursor: pointer; }
.kh-row { display: flex; align-items: center; gap: 12px; padding: 6px 0; font-size: 14px; border-top: 1px solid var(--border); }
.kh-keys { width: 96px; display: flex; gap: 4px; }
kbd { min-width: 22px; padding: 2px 6px; text-align: center; font: 12px ui-monospace, SFMono-Regular, Menlo, monospace;
  color: var(--fg); background: var(--bg); border: 1px solid var(--border); border-bottom-width: 2px; border-radius: 5px; }
</style>
