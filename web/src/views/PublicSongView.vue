<script setup>
// Public, read-only song view reached via a share link (/share/:token). Fetches
// the song through the anonymous /api/public endpoints and renders SongSheet in
// strict read-only mode (publicToken set). No auth required.
import { ref, watch } from 'vue'
import { getPublicSong } from '../api.js'
import SongSheet from '../components/SongSheet.vue'
import Icon from '../components/Icon.vue'

const props = defineProps({ token: { type: String, required: true } })

const song = ref(null)
const loading = ref(true)
const error = ref('')

async function load(tok) {
  loading.value = true
  error.value = ''
  song.value = null
  try {
    song.value = await getPublicSong(tok)
  } catch (e) {
    error.value = 'This shared link is invalid or has been revoked.'
  } finally {
    loading.value = false
  }
}
watch(() => props.token, (t) => load(t), { immediate: true })
</script>

<template>
  <div v-if="loading" class="state">Loading…</div>
  <div v-else-if="error" class="state"><Icon name="warn" /> {{ error }}</div>
  <template v-else-if="song">
    <div class="song-title">
      <h1>{{ song.metadata.title }}</h1>
      <span class="shared muted">shared, read-only</span>
    </div>
    <div class="muted" v-if="song.metadata.artist || song.metadata.album">{{ song.metadata.artist }}<span v-if="song.metadata.album" class="album">{{ song.metadata.album.replace(/\(\s+/g, '(').replace(/\s+\)/g, ')') }}</span></div>
    <SongSheet :song="song" :song-id="null" :public-token="token" :annotations="[]" :note="''" />
  </template>
</template>

<style scoped>
.song-title { display: flex; align-items: center; gap: 12px; margin: 8px 0 0; }
.song-title h1 { margin: 0; overflow-wrap: break-word; min-width: 0; }
.shared { font-size: 12px; border: 1px solid var(--border); border-radius: 12px; padding: 2px 10px; }
.state { padding: 40px 0; text-align: center; color: var(--muted); }
.album { margin-left: 10px; padding-left: 10px; border-left: 1px solid var(--border); opacity: .8; }
</style>
