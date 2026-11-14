<script setup>
// The app-wide background-player bar: the slim transport for whatever song the
// global player is currently playing. Mounted once in App.vue, it shows on every
// route EXCEPT the current song's own page (there SongSheet renders the full
// transport + mixer). This is how you keep control of the audio after you navigate
// away from the song page — the whole point of the background player.
//
// Deliberately minimal (user feedback): the song title gets its OWN line above the
// controls; no tempo stepper, no autoscroll (that's a song-view concern), and a
// plain progress bar without the section markers.
import { computed, ref, watch, onUnmounted } from 'vue'
import { RouterLink } from 'vue-router'
import { usePlayer, player, queue, queueIndex, next, prev } from '../player.js'
import TransportBar from './transport/TransportBar.vue'
import PlayButton from './transport/PlayButton.vue'
import IconToggle from './transport/IconToggle.vue'
import TimeReadout from './transport/TimeReadout.vue'
import QueueButton from './QueueButton.vue'
import { volPos, posVol, VOL_POS_MAX2, fmtDb } from '../playback/utils.js'

const {
  playing, source, loading, midiLoading, metronome, countIn,
  songCur, songDur, songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
  togglePlay, stop, fmtTime,
} = usePlayer()

// spinner on Play while the backing audio or the MIDI engine is still loading.
const busy = computed(() => loading.value || midiLoading.value)
// The bar also shows when the playlist has songs but nothing is loaded yet: the
// play button then starts the queue from the top (next() with no current song
// plays item 0).
function onPlay() {
  if (!player.hasSong && queue.length) { next(); return }
  togglePlay()
}

// Publish the bar's real height as --playerbar-h on <html> so the page can pad
// its bottom exactly (the bar is fixed and two lines tall — a hardcoded padding
// left the pagination hidden underneath). Tracks wraps / mobile via ResizeObserver.
const barEl = ref(null)
let ro = null
watch(barEl, (c) => {
  if (ro) { ro.disconnect(); ro = null }
  const el = c && c.$el
  if (!el) { document.documentElement.style.removeProperty('--playerbar-h'); return }
  ro = new ResizeObserver(() => {
    document.documentElement.style.setProperty('--playerbar-h', el.offsetHeight + 'px')
  })
  ro.observe(el)
})
onUnmounted(() => {
  if (ro) ro.disconnect()
  document.documentElement.style.removeProperty('--playerbar-h')
})

// where the song label links: the current song's own page (or its share page).
const songLink = computed(() => {
  if (player.currentSongId != null) return { name: 'song', params: { id: player.currentSongId } }
  if (player.currentPublicToken) return { name: 'share', params: { token: player.currentPublicToken } }
  return null
})
</script>

<template>
  <TransportBar v-if="player.hasSong || queue.length" ref="barEl" :bar-class="'mode-' + source">
    <!-- line 1: what's playing (links back to the song page); with nothing loaded
         yet (queue only), a hint that play starts the playlist -->
    <div class="nprow">
      <RouterLink v-if="songLink" class="nowplaying" :to="songLink" :title="'Open ' + player.currentTitle">
        <span class="np-title">{{ player.currentTitle || 'Now playing' }}</span>
        <span v-if="player.currentArtist" class="np-artist">by {{ player.currentArtist }}</span>
      </RouterLink>
      <span v-else class="np-idle muted">Playlist: {{ queue.length }} song{{ queue.length > 1 ? 's' : '' }}, press play</span>
    </div>
    <!-- line 2: the controls -->
    <div class="ctlrow">
      <span class="mrgroup transportg">
        <IconToggle round :disabled="queueIndex <= 0" @click="prev" title="Previous in playlist">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="19 20 9 12 19 4 19 20" /><line x1="5" y1="19" x2="5" y2="5" />
          </svg>
        </IconToggle>
        <PlayButton :playing="playing" :busy="busy" @click="onPlay"
          title="Play / Pause — Space" />
        <IconToggle round :disabled="queueIndex < 0 || queueIndex + 1 >= queue.length" @click="next" title="Next in playlist">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polygon points="5 4 15 12 5 20 5 4" /><line x1="19" y1="5" x2="19" y2="19" />
          </svg>
        </IconToggle>
        <IconToggle round @click="stop" title="Stop (back to the selected bar, else bar 1)">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round">
            <rect x="6" y="6" width="12" height="12" rx="1" />
          </svg>
        </IconToggle>
      </span>
      <span class="vsep"></span>
      <span class="mrgroup">
        <IconToggle :on="countIn" title="Count-in (one bar of clicks before play)" @click="countIn = !countIn">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="13" r="8" /><path d="M12 13V9" /><path d="M9 2h6" />
          </svg>
        </IconToggle>
        <IconToggle :on="metronome" title="Metronome" @click="metronome = !metronome">
          <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M8 21h8l-2.2-15.5A1.5 1.5 0 0 0 12.3 4h-.6a1.5 1.5 0 0 0-1.5 1.5L8 21Z" /><path d="M6.5 16h11" /><path d="m12 14 4-7" />
          </svg>
        </IconToggle>
      </span>
      <span class="vsep"></span>
      <button class="mrbtn" :class="{ on: songMuted }" @click="toggleSongMuted"
        :title="songMuted ? 'Unmute' : 'Mute'" aria-label="Mute">
        <svg aria-hidden="true" v-if="songMuted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><line x1="22" y1="9" x2="16" y2="15" /><line x1="16" y1="9" x2="22" y2="15" />
        </svg>
        <svg aria-hidden="true" v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><path d="M15.54 8.46a5 5 0 0 1 0 7.07" /><path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
        </svg>
      </button>
      <input class="mrvol" type="range" min="0" :max="VOL_POS_MAX2" step="0.005" :value="volPos(songVol)"
        @input="setSongVol(posVol(Number($event.target.value)))" :title="'Master volume ' + fmtDb(songVol)" />
      <!-- plain progress/seek — no section markers here, that's the song view's job -->
      <input class="mrseek" type="range" min="0" :max="songDur || 0" step="0.1" :value="songCur"
        :disabled="!(songDur > 0)" @input="seekSong(Number($event.target.value))" title="Seek" />
      <TimeReadout><span class="tc-time">{{ fmtTime(songCur) }}</span><span class="tc-dur">/ {{ fmtTime(songDur) }}</span></TimeReadout>
      <QueueButton />
    </div>
  </TransportBar>
</template>

<style scoped>
.nprow { flex-basis: 100%; display: flex; align-items: center; min-width: 0; }
.nowplaying { display: inline-flex; align-items: baseline; gap: 6px; min-width: 0; text-decoration: none; }
.np-title { color: var(--fg); font-weight: 600; font-size: 14px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.np-artist { color: var(--muted); font-size: 12px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.nowplaying:hover .np-title { color: var(--accent); }
.np-idle { font-size: 13px; }
.ctlrow { flex-basis: 100%; display: flex; align-items: center; gap: 12px; min-width: 0; }
.ctlrow .vsep { width: 1px; align-self: stretch; background: var(--border); flex: none; }
.mrgroup { display: inline-flex; align-items: center; gap: 6px; flex: none; }
.transportg { gap: 8px; }
.mrbtn {
  flex: none; display: inline-flex; align-items: center; justify-content: center;
  width: 28px; height: 26px; border: 1px solid var(--border); border-radius: 6px;
  background: var(--card); color: var(--fg); cursor: pointer;
}
.mrbtn svg { width: 16px; height: 16px; display: block; flex: none; }
.mrbtn.on { color: var(--danger); border-color: var(--danger); }
.mrvol { flex: none; width: 96px; }
.mrseek { flex: 1 1 auto; min-width: 100px; accent-color: var(--accent); }
@media (max-width: 640px) {
  .ctlrow { gap: 8px; }
  .mrvol { display: none; }
}
</style>
