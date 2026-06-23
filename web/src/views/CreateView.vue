<script setup>
// Create: author a simple chord grid + tempo and play it with the bourdon drone
// (the same Tone.js engine the song sheet's synth used). Structures are stored
// client-side in localStorage — this is a scratch/practice tool, not indexed
// songs (those come from the file indexer).
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { createPlayer } from '../playback.js'

// Bourdon drone params (mirrors the old synth defaults). Kept as one global voice
// setting for the page; a few are exposed as sliders below.
const params = ref(loadJSON('createDrone', {
  wave: 'sawtooth', octave: 2, volume: -15, wet: 0.45,
  cutoff: 1200, filterQ: 1, detune: 0, spread: 30,
  attack: 0.12, decay: 0.3, sustain: 0.85, release: 0.8,
}))
watch(params, (v) => localStorage.setItem('createDrone', JSON.stringify(v)), { deep: true })

// Saved structures: [{ id, name, bpm, beatsPerBar, chords }].
const structures = ref(loadJSON('createStructures', []))
const selId = ref(structures.value[0]?.id || null)
const cur = computed(() => structures.value.find((s) => s.id === selId.value) || null)
watch(structures, (v) => localStorage.setItem('createStructures', JSON.stringify(v)), { deep: true })

function loadJSON(key, fallback) {
  try { return JSON.parse(localStorage.getItem(key)) ?? fallback } catch { return fallback }
}
function newStruct() {
  const s = { id: 'c' + Date.now().toString(36), name: 'New structure', bpm: 90, beatsPerBar: 4, chords: 'C G Am F' }
  structures.value = [...structures.value, s]
  selId.value = s.id
}
function delStruct(id) {
  if (!confirm('Delete this structure?')) return
  structures.value = structures.value.filter((s) => s.id !== id)
  if (selId.value === id) selId.value = structures.value[0]?.id || null
  stop()
}

// Parse the chord text into bars. Tokens are whitespace-separated (a leading "|"
// bar separator is ignored); a token may hold several chords split by "," that
// subdivide the bar evenly. e.g. "C G Am,F | E".
const bars = computed(() => {
  if (!cur.value) return []
  const toks = String(cur.value.chords || '').replace(/\|/g, ' ').split(/\s+/).filter(Boolean)
  return toks.map((t, i) => {
    const chs = t.split(',').filter(Boolean)
    return { absBar: i + 1, chord: chs[0], chords: chs }
  })
})

// transport (global toggles, not saved per structure)
const playing = ref(false)
const currentBar = ref(0)
const metronome = ref(false)
const loopAll = ref(false)
let player = null

function play() {
  stop()
  if (!cur.value || !bars.value.length) return
  currentBar.value = 0
  const bpb = Number(cur.value.beatsPerBar) || 4
  player = createPlayer({
    bpm: () => Number(cur.value?.bpm) || 90,
    beatsPerBar: bpb,
    bars: bars.value,
    opts: () => ({
      metronome: metronome.value, bass: true, metroVol: -14, clicks: [],
      loop: loopAll.value, ...params.value,
    }),
    onBar: (ab) => { currentBar.value = ab },
    onStop: () => { playing.value = false; currentBar.value = 0; player = null },
  })
  playing.value = true
}
function stop() {
  if (player) { player.stop(); player = null }
  playing.value = false
  currentBar.value = 0
}
function toggle() { playing.value ? stop() : play() }
// restart when the grid/tempo structure changes mid-play (player captures bars)
watch([() => cur.value?.beatsPerBar, () => cur.value?.chords, selId, loopAll], () => {
  if (playing.value) play()
})

onMounted(() => { if (!structures.value.length) newStruct() })
onUnmounted(() => stop())
</script>

<template>
  <div class="create">
    <div class="clist">
      <div class="chead">
        <strong>Structures</strong>
        <button class="ico" @click="newStruct" title="New structure">＋</button>
      </div>
      <ul>
        <li v-for="s in structures" :key="s.id"
            :class="{ on: s.id === selId }" @click="selId = s.id">
          <span class="nm">{{ s.name || '(unnamed)' }}</span>
          <button class="del" @click.stop="delStruct(s.id)" title="Delete">×</button>
        </li>
        <li v-if="!structures.length" class="muted">No structures yet.</li>
      </ul>
    </div>

    <div class="cedit" v-if="cur">
      <div class="frow">
        <label>Name <input v-model="cur.name" placeholder="structure name" /></label>
        <label>Tempo <input type="number" min="20" max="300" v-model.number="cur.bpm" /> bpm</label>
        <label>Beats/bar <input type="number" min="1" max="16" v-model.number="cur.beatsPerBar" /></label>
      </div>
      <label class="full">Chords
        <textarea v-model="cur.chords" rows="3"
          placeholder="C G Am F   (whitespace = one bar each; comma = chords within a bar; | ignored)"></textarea>
      </label>

      <div class="playbar">
        <button class="play" @click="toggle">{{ playing ? '⏸ Stop' : '▶ Play' }}</button>
        <button class="tgl" :class="{ on: metronome }" @click="metronome = !metronome" title="Metronome">🎵</button>
        <button class="tgl" :class="{ on: loopAll }" @click="loopAll = !loopAll" title="Loop the whole grid">↻</button>
        <span class="spacer" />
        <label class="dp">Vol <input type="range" min="-40" max="0" step="1" v-model.number="params.volume" /></label>
        <label class="dp">Reverb <input type="range" min="0" max="1" step="0.01" v-model.number="params.wet" /></label>
        <label class="dp">Octave <input type="range" min="1" max="4" step="1" v-model.number="params.octave" /></label>
      </div>

      <div class="grid">
        <span v-for="b in bars" :key="b.absBar"
              class="cell" :class="{ playing: currentBar === b.absBar }">
          <span class="bn">{{ b.absBar }}</span>
          <span class="ch">{{ b.chords.join(' ') }}</span>
        </span>
        <span v-if="!bars.length" class="muted">Type some chords above.</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.create { display: grid; grid-template-columns: 240px 1fr; gap: 18px; padding: 16px; max-width: 1000px; margin: 0 auto; }
.clist .chead { display: flex; align-items: center; justify-content: space-between; margin-bottom: 8px; }
.clist ul { list-style: none; margin: 0; padding: 0; }
.clist li { display: flex; align-items: center; gap: 6px; padding: 6px 8px; border-radius: 6px; cursor: pointer; }
.clist li.on { background: var(--border); }
.clist li .nm { flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.clist li .del { background: none; border: none; color: var(--muted); cursor: pointer; }
.clist li .del:hover { color: #e2555a; }

.cedit .frow { display: flex; gap: 16px; flex-wrap: wrap; align-items: center; margin-bottom: 10px; }
.cedit label { display: flex; align-items: center; gap: 6px; color: var(--muted); font-size: 13px; }
.cedit label.full { display: block; }
.cedit input[type=text], .cedit input:not([type]) { background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 4px 8px; }
.cedit input[type=number] { width: 64px; background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 4px 6px; }
.cedit textarea { width: 100%; box-sizing: border-box; margin-top: 4px; background: var(--bg); border: 1px solid var(--border); color: var(--fg); border-radius: 6px; padding: 8px; font-family: ui-monospace, monospace; }

.playbar { display: flex; align-items: center; gap: 8px; margin: 12px 0; }
.playbar .play { padding: 6px 14px; border-radius: 8px; border: 1px solid var(--border); background: var(--accent); color: #fff; cursor: pointer; font-weight: 600; }
.playbar .tgl { width: 32px; height: 30px; border-radius: 6px; border: 1px solid var(--border); background: var(--bg); color: var(--muted); cursor: pointer; }
.playbar .tgl.on { color: var(--fg); border-color: var(--accent); background: var(--border); }
.playbar .spacer { flex: 1; }
.playbar .dp { font-size: 12px; }
.playbar .dp input { width: 80px; }

.grid { display: flex; flex-wrap: wrap; gap: 6px; }
.grid .cell { display: flex; flex-direction: column; min-width: 64px; padding: 8px 10px; border: 1px solid var(--border); border-radius: 8px; }
.grid .cell.playing { outline: 2px solid var(--accent); outline-offset: 1px; }
.grid .cell .bn { font-size: 10px; color: var(--muted); }
.grid .cell .ch { font-weight: 600; }
</style>
