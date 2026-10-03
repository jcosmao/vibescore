<script setup>
// The instrument picker modal — fuzzy search over a flat option list (GM
// programs, soundfont presets, channel presets), starred favourites pinned on
// top. Extracted from the song sheet's MIDI mixer. Pure UI: the owner
// supplies `options` [{key, name, font, tags,
// preset?}] and applies the choice on @pick.
import { ref, computed, watch, nextTick } from 'vue'

const props = defineProps({
  title: { type: String, default: 'Instrument' },
  options: { type: Array, required: true },
  currentKey: { type: String, default: '' }, // highlighted as the active choice
  managePresets: Boolean, // show rename / update / delete on preset rows
})
// pick does NOT close the picker: the owner applies the choice live so the
// user can try instruments one after another, then close (x / Esc / outside)
const emit = defineEmits(['pick', 'close', 'rename', 'update', 'delete'])

const query = ref('')
const idx = ref(0)
const vFocus = { mounted: (el) => el.focus() }

// starred instruments float to the top (persisted per browser, shared app-wide)
const stars = ref(new Set(JSON.parse(localStorage.getItem('instStars') || '[]')))
function toggleStar(key) {
  const s = new Set(stars.value)
  s.has(key) ? s.delete(key) : s.add(key)
  stars.value = s
  localStorage.setItem('instStars', JSON.stringify([...s]))
}

// subsequence fuzzy match: every query token must match the "font tags name"
// haystack; consecutive hits and word starts score higher.
function fuzzyScore(q, s) {
  let qi = 0
  let score = 0
  let streak = 0
  let last = -2
  for (let i = 0; i < s.length && qi < q.length; i++) {
    if (s[i] === q[qi]) {
      streak = last === i - 1 ? streak + 1 : 1
      score += 1 + streak * 2 + (i === 0 || /[\s\-_(/.]/.test(s[i - 1]) ? 3 : 0)
      last = i
      qi++
    }
  }
  return qi < q.length ? -1 : score - s.length * 0.01
}
const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  const opts = props.options
  const st = stars.value
  const rank = (o) => (o.preset ? 2 : 0) + (st.has(o.key) ? 4 : 0) // starred > preset > rest
  if (!q) return opts.slice().sort((a, b) => rank(b) - rank(a))
  const tokens = q.split(/\s+/)
  const scored = []
  for (const o of opts) {
    const hay = (o.font + ' ' + (o.tags || '') + ' ' + o.name).toLowerCase()
    let total = 0
    for (const t of tokens) {
      const sc = fuzzyScore(t, hay)
      if (sc < 0) { total = -1; break }
      total += sc
    }
    if (total >= 0) scored.push([total + rank(o) * 1000, o])
  }
  scored.sort((a, b) => b[0] - a[0])
  return scored.map((x) => x[1])
})
watch(query, () => { idx.value = 0 })
watch(() => props.options, () => {
  idx.value = Math.max(0, filtered.value.findIndex((o) => o.key === props.currentKey))
}, { immediate: true })

function nav(d) {
  const n = filtered.value.length
  if (!n) return
  idx.value = Math.max(0, Math.min(n - 1, idx.value + d))
  nextTick(() => {
    const el = document.querySelector('.inst-item.sel')
    if (el) el.scrollIntoView({ block: 'nearest' })
  })
}
function enter() {
  const o = filtered.value[idx.value]
  if (o) emit('pick', o)
}
</script>

<template>
  <Teleport to="body">
    <div class="ovr-modal" @click.self="emit('close')">
      <div class="ovr-modal-box inst-box">
        <div class="ovr-modal-head">
          <span>{{ title }}</span>
          <button class="ovr-modal-x" @click="emit('close')" title="Close">×</button>
        </div>
        <input class="inst-search" v-model="query" v-focus type="text"
          placeholder="Search instrument… (e.g. 'str ens', 'gm piano', font name)"
          @keydown.down.prevent="nav(1)" @keydown.up.prevent="nav(-1)"
          @keydown.enter.prevent="enter()" @keydown.esc="emit('close')" />
        <ul class="inst-list">
          <li v-for="(o, i) in filtered" :key="o.key">
            <button class="inst-item" :class="{ sel: i === idx, cur: currentKey === o.key, preset: !!o.preset }"
              @click="emit('pick', o)" @mousemove="idx = i">
              <span class="inst-font">{{ o.font }}</span>{{ o.name }}
              <span v-if="o.tags && !o.preset" class="inst-tags">{{ o.tags }}</span>
              <span v-if="o.preset && managePresets" class="inst-acts">
                <span title="Rename preset" @click.stop="emit('rename', o)">✎</span>
                <span title="Overwrite preset with this track's current sound" @click.stop="emit('update', o)">⤓</span>
                <span class="del" title="Delete preset" @click.stop="emit('delete', o)">×</span>
              </span>
              <span class="inst-star" :class="{ on: stars.has(o.key) }"
                title="Star — keep at the top of the list"
                @click.stop="toggleStar(o.key)">★</span>
            </button>
          </li>
          <li v-if="!filtered.length" class="ovr-modal-empty">No match.</li>
        </ul>
        <div class="inst-hint">Click an instrument to hear it; Esc or × closes.</div>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.ovr-modal { position: fixed; inset: 0; z-index: 1100; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); }
.ovr-modal-box { max-height: 70vh; display: flex; flex-direction: column;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px; overflow: hidden;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); }
.ovr-modal-head { display: flex; align-items: center; padding: 12px 14px; font-weight: 600; color: var(--fg);
  border-bottom: 1px solid var(--border); }
.ovr-modal-x { margin-left: auto; background: none; border: none; color: var(--muted); font-size: 20px; line-height: 1; cursor: pointer; }
.ovr-modal-x:hover { color: var(--fg); }
.ovr-modal-empty { padding: 10px; color: var(--muted); font-size: 13px; }
.inst-box { width: min(440px, 94vw); }
.inst-search { margin: 10px 12px 6px; padding: 7px 10px; font-size: 14px;
  background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 8px; outline: none; }
.inst-search:focus { border-color: var(--accent); }
.inst-list { list-style: none; margin: 0 0 8px; padding: 0 6px; overflow-y: auto; }
.inst-list .inst-item { display: flex; align-items: center; gap: 8px; width: 100%; text-align: left;
  padding: 6px 8px; border: none; border-radius: 7px; background: none; color: var(--fg);
  font-size: 13px; cursor: pointer; }
.inst-list .inst-item.sel { background: color-mix(in srgb, var(--accent) 16%, transparent); }
.inst-list .inst-item.cur { color: var(--accent); font-weight: 600; }
.inst-list .inst-font { flex: none; min-width: 42px; padding: 1px 6px; border-radius: 8px; text-align: center;
  font-size: 10px; color: var(--muted); border: 1px solid var(--border); background: var(--bg); }
.inst-list .inst-tags { margin-left: auto; font-size: 10px; color: var(--muted); font-style: italic;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 40%; }
.inst-list .inst-item.preset .inst-font { color: var(--accent); border-color: color-mix(in srgb, var(--accent) 50%, var(--border)); }
.inst-list .inst-star { margin-left: auto; padding: 0 3px; color: var(--muted); opacity: 0; font-size: 13px; }
.inst-list .inst-tags + .inst-star, .inst-list .inst-item.preset .inst-star { margin-left: 6px; }
.inst-list .inst-item:hover .inst-star, .inst-list .inst-item.sel .inst-star { opacity: 0.6; }
.inst-list .inst-star.on { opacity: 1 !important; color: var(--accent); }
.inst-list .inst-acts { margin-left: auto; display: inline-flex; gap: 2px; }
.inst-list .inst-acts span { padding: 0 5px; border-radius: 5px; color: var(--muted); font-size: 13px; }
.inst-list .inst-acts span:hover { color: var(--fg); background: var(--border); }
.inst-list .inst-acts span.del:hover { color: #e2555a; }
.inst-hint { padding: 6px 14px 10px; font-size: 11px; color: var(--muted); border-top: 1px solid var(--border); }
</style>
