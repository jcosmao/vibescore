<script setup>
// The playlist (queue) button + popover, dropped into both PlayerBar and the song
// page's transport so the queue is reachable app-wide. Lists the queued songs with
// drag-reorder (⠿), remove (×), click-to-play, and the current song highlighted.
// Clicking an item's title plays it AND opens its song sheet; the ▶ button plays
// in the background without leaving the current page.
import { ref, onMounted, onUnmounted } from 'vue'
import { useRouter } from 'vue-router'
import { queue, queueIndex, playQueueAt, removeFromQueue, moveInQueue, clearQueue, player } from '../player.js'

const router = useRouter()
// play the item and switch to its song sheet (the title click)
function playAndOpen(i) {
  const it = queue[i]
  if (!it) return
  playQueueAt(i)
  open.value = false
  router.push({ name: 'song', params: { id: it.id } })
}

const open = ref(false)
const dragIdx = ref(null)
const root = ref(null)
const pop = ref(null)
// The popover is teleported to <body>: the transport shell it lives in is an
// overflow-y:auto container (same reason the chord popovers teleport), so an
// absolutely-positioned child would be clipped. Anchored to the button, fixed.
const popStyle = ref({})
function toggle() {
  open.value = !open.value
  if (open.value && root.value) {
    const r = root.value.getBoundingClientRect()
    popStyle.value = {
      position: 'fixed',
      right: Math.max(8, window.innerWidth - r.right) + 'px',
      bottom: (window.innerHeight - r.top + 8) + 'px',
    }
  }
}

function onDrop(to) { if (dragIdx.value != null) moveInQueue(dragIdx.value, to); dragIdx.value = null }
function isCurrent(i) { return String(queue[i].id) === String(player.currentSongId) }
function onDocClick(e) {
  if (!open.value) return
  if ((root.value && root.value.contains(e.target)) || (pop.value && pop.value.contains(e.target))) return
  open.value = false
}
onMounted(() => document.addEventListener('mousedown', onDocClick))
onUnmounted(() => document.removeEventListener('mousedown', onDocClick))
</script>

<template>
  <span class="queue-wrap" ref="root">
    <button class="ico queue-btn" :class="{ on: open }" @click="toggle"
      :title="queue.length ? queue.length + ' in the playlist' : 'Playlist (empty)'">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
        <line x1="3" y1="6" x2="15" y2="6" /><line x1="3" y1="12" x2="15" y2="12" /><line x1="3" y1="18" x2="11" y2="18" />
        <polygon points="17 8 22 12 17 16" fill="currentColor" stroke="none" />
      </svg>
      <span v-if="queue.length" class="qbadge">{{ queue.length }}</span>
    </button>
    <Teleport to="body">
    <div v-if="open" ref="pop" class="queue-pop" :style="popStyle" @mousedown.stop>
      <div class="qhead">
        <span class="qtitle">Playlist</span>
        <button v-if="queue.length" class="linkbtn" @click="clearQueue">Clear</button>
      </div>
      <div v-if="!queue.length" class="qempty muted small">
        Empty — add songs with “+ playlist” from the song list.
      </div>
      <ul v-else class="qlist">
        <li v-for="(q, i) in queue" :key="i"
          class="qitem" :class="{ current: isCurrent(i), drop: dragIdx != null && dragIdx !== i }"
          @dragover.prevent @drop="onDrop(i)">
          <span class="grip" draggable="true" @dragstart="dragIdx = i" @dragend="dragIdx = null" title="Drag to reorder">⠿</span>
          <button class="qplay" @click="playQueueAt(i)" :title="isCurrent(i) ? 'Playing' : 'Play now'">
            <svg v-if="isCurrent(i)" class="qico eq" viewBox="0 0 24 24" fill="currentColor"><rect x="4" y="10" width="3" height="10"/><rect x="10.5" y="5" width="3" height="15"/><rect x="17" y="13" width="3" height="7"/></svg>
            <svg v-else class="qico" viewBox="0 0 24 24" fill="currentColor"><polygon points="7 5 19 12 7 19"/></svg>
          </button>
          <span class="qmeta" @click="playAndOpen(i)" title="Play + open the song sheet">
            <span class="qname">{{ q.title || 'Untitled' }}</span>
            <span v-if="q.artist" class="qartist">{{ q.artist }}</span>
          </span>
          <button class="qdel" @click="removeFromQueue(i)" title="Remove from playlist">×</button>
        </li>
      </ul>
    </div>
    </Teleport>
  </span>
</template>

<style scoped>
.queue-wrap { position: relative; display: inline-flex; }
.ico { display: inline-flex; align-items: center; justify-content: center; padding: 6px; position: relative;
  background: transparent; border: 1px solid transparent; color: var(--muted); cursor: pointer; }
.ico:hover { color: var(--fg); background: var(--border); }
.ico.on { color: var(--accent); }
.ico svg { width: 18px; height: 18px; display: block; }
.qbadge { position: absolute; top: -2px; right: -2px; min-width: 15px; height: 15px; padding: 0 3px;
  font-size: 10px; line-height: 15px; text-align: center; border-radius: 8px;
  background: var(--accent); color: #1a1a1a; font-weight: 700; }
.queue-pop { z-index: 60; width: 300px; /* position set inline (fixed, anchored to the button) */
  max-height: 60vh; overflow-y: auto; padding: 8px;
  background: var(--card); border: 1px solid var(--border); border-radius: 10px;
  box-shadow: 0 8px 30px rgba(0,0,0,.4); }
.qhead { display: flex; align-items: center; justify-content: space-between; padding: 2px 4px 8px; }
.qtitle { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); }
.linkbtn { background: none; border: none; color: var(--muted); cursor: pointer; font-size: 12px; padding: 0; }
.linkbtn:hover { color: var(--accent); }
.qempty { padding: 6px 4px 4px; }
.qlist { list-style: none; margin: 0; padding: 0; }
.qitem { display: flex; align-items: center; gap: 6px; padding: 4px 4px; border-radius: 6px; }
.qitem:hover { background: var(--border); }
.qitem.current { background: color-mix(in srgb, var(--accent) 16%, var(--card)); }
.qitem.drop { outline: 1px dashed var(--accent); }
.grip { cursor: grab; color: var(--muted); font-size: 14px; flex: none; }
.qplay { flex: none; display: inline-flex; padding: 3px; background: none; border: none; color: var(--fg); cursor: pointer; }
.qplay .qico { width: 15px; height: 15px; }
.qplay .eq { color: var(--accent); }
.qmeta { flex: 1 1 auto; min-width: 0; display: flex; flex-direction: column; cursor: pointer; line-height: 1.2; }
.qname { color: var(--fg); font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.qartist { color: var(--muted); font-size: 11px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.qitem.current .qname { color: var(--accent); font-weight: 600; }
.qdel { flex: none; background: none; border: none; color: var(--muted); font-size: 16px; cursor: pointer; padding: 0 4px; }
.qdel:hover { color: #e2555a; }
</style>
