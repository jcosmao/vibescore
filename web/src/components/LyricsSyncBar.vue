<script setup>
import { ref } from 'vue'
import { syncLyrics, clearLyricsSync } from '../api.js'
import { auth } from '../auth.js'

// Manual lyrics sync with LRCLIB (never automatic). On success the parent
// reloads so the re-flowed lyrics render.
const props = defineProps({
  songId: { type: [String, Number], default: null },
  synced: { type: Boolean, default: false },
})
const emit = defineEmits(['changed'])

const syncing = ref(false)
const msg = ref('')

async function doSync() {
  if (syncing.value || props.songId == null) return
  syncing.value = true
  msg.value = ''
  try {
    const r = await syncLyrics(props.songId)
    msg.value = `Synced ${r.matched}/${r.total} words from ${r.artist} – ${r.track}`
    emit('changed')
  } catch (err) {
    msg.value = String(err.message || err)
  } finally {
    syncing.value = false
  }
}
async function clear() {
  if (props.songId == null) return
  try {
    await clearLyricsSync(props.songId)
    msg.value = ''
    emit('changed')
  } catch (err) {
    msg.value = String(err.message || err)
  }
}
</script>

<template>
  <div class="lyrics-sync" v-if="songId != null">
    <button class="lyric-sync-btn" :disabled="syncing || !auth.canWrite" :title="auth.canWrite ? '' : 'Read-only access'" @click="doSync">
      🎤 {{ syncing ? 'Syncing…' : 'Sync lyrics with LRCLIB' }}
    </button>
    <button v-if="synced" class="lyric-sync-clear" :disabled="!auth.canWrite" @click="clear" title="Revert to original layout">↺ Clear</button>
    <span v-if="synced" class="pill ok">✓ synced</span>
    <span v-if="msg" class="lyric-sync-msg">{{ msg }}</span>
  </div>
</template>

<style scoped>
.lyrics-sync { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin: 2px 0 14px; }
.lyric-sync-btn { font-size: 12px; padding: 4px 10px; border-radius: 8px; cursor: pointer; }
.lyric-sync-btn:disabled { opacity: .6; cursor: default; }
.lyric-sync-clear { font-size: 12px; padding: 4px 8px; border-radius: 8px; cursor: pointer; }
.lyric-sync-msg { font-size: 12px; color: var(--muted); }
.pill.ok { color: #2e7d32; border-color: #2e7d32; }
</style>
