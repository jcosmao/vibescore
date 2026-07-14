<script setup>
// The app-wide background-player bar: the slim transport for whatever song the
// global player is currently playing. Mounted once in App.vue, it shows on every
// route EXCEPT the current song's own page (there SongSheet renders the full
// transport + mixer). This is how you keep control of the audio after you navigate
// away from the song page — the whole point of the background player.
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { usePlayer, player } from '../player.js'
import TransportBar from './transport/TransportBar.vue'
import PlayButton from './transport/PlayButton.vue'
import IconToggle from './transport/IconToggle.vue'
import TempoStepper from './transport/TempoStepper.vue'
import TimeReadout from './transport/TimeReadout.vue'
import WaveSeek from './WaveSeek.vue'

const {
  playing, source, loading, midiLoading,
  tempo, tempoBase, metronome, autoscroll, countIn,
  songCur, songDur, songVol, setSongVol, songMuted, toggleSongMuted, seekSong,
  seekPeaks, sectionMarks, loopRange, loopFromRange, jumpTo,
  hasLoop, loopStart, loopEnd, toggleLoop,
  currentBar, startBar, playheadFrac, currentBarIdx, flatBars,
  togglePlay, restart, fmtTime,
} = usePlayer()

// spinner on Play while the backing audio or the MIDI engine is still loading.
const busy = computed(() => loading.value || midiLoading.value)
// current beat within the playing bar (bar.beat readout), from the bar's meter.
const beatNow = computed(() => {
  const fb = flatBars.value
  const b = fb[Math.max(0, Math.min(fb.length - 1, currentBarIdx.value))]
  const num = (() => {
    const p = String((b && b.sig) || '4/4').split('/').map(Number)
    return p[0] > 0 ? p[0] : 4
  })()
  return Math.max(1, Math.min(num, Math.floor((playheadFrac.value || 0) * num) + 1))
})
// back-to-start: live-seek to 0 while playing, else park the start bar (like Stop).
function rewind() { if (playing.value) seekSong(0); else restart() }

// where the song label links: the current song's own page (or its share page).
const songLink = computed(() => {
  if (player.currentSongId != null) return { name: 'song', params: { id: player.currentSongId } }
  if (player.currentPublicToken) return { name: 'share', params: { token: player.currentPublicToken } }
  return null
})
</script>

<template>
  <TransportBar v-if="player.hasSong" :bar-class="'mode-' + source">
    <span class="mrgroup transportg">
      <IconToggle round @click="rewind" title="Back to the start">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="19 20 9 12 19 4 19 20" /><line x1="5" y1="19" x2="5" y2="5" />
        </svg>
      </IconToggle>
      <PlayButton :playing="playing" :busy="busy" @click="togglePlay"
        title="Play / Pause — Space" />
      <IconToggle round @click="restart" title="Stop (back to bar 1)">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round">
          <rect x="6" y="6" width="12" height="12" rx="1" />
        </svg>
      </IconToggle>
    </span>
    <span class="vsep"></span>
    <span class="mrgroup">
      <IconToggle :on="countIn" title="Count-in (one bar of clicks before play)" @click="countIn = !countIn">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="13" r="8" /><path d="M12 13V9" /><path d="M9 2h6" />
        </svg>
      </IconToggle>
      <IconToggle :on="autoscroll" title="Auto-scroll" @click="autoscroll = !autoscroll">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <line x1="12" y1="4" x2="12" y2="20" /><polyline points="8 8 12 4 16 8" /><polyline points="8 16 12 20 16 16" />
        </svg>
      </IconToggle>
      <IconToggle :on="hasLoop" :disabled="loopEnd <= loopStart" title="Loop selected bars" @click="toggleLoop">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="m17 2 4 4-4 4" /><path d="M3 11v-1a4 4 0 0 1 4-4h14" /><path d="m7 22-4-4 4-4" /><path d="M21 13v1a4 4 0 0 1-4 4H3" />
        </svg>
      </IconToggle>
      <IconToggle :on="metronome" title="Metronome" @click="metronome = !metronome">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M8 21h8l-2.2-15.5A1.5 1.5 0 0 0 12.3 4h-.6a1.5 1.5 0 0 0-1.5 1.5L8 21Z" /><path d="M6.5 16h11" /><path d="m12 14 4-7" />
        </svg>
      </IconToggle>
    </span>
    <span class="vsep"></span>
    <div class="mr-play">
      <button class="mrbtn" :class="{ on: songMuted }" @click="toggleSongMuted"
        :title="songMuted ? 'Unmute' : 'Mute'" aria-label="Mute">
        <svg v-if="songMuted" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><line x1="22" y1="9" x2="16" y2="15" /><line x1="16" y1="9" x2="22" y2="15" />
        </svg>
        <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5" /><path d="M15.54 8.46a5 5 0 0 1 0 7.07" /><path d="M19.07 4.93a10 10 0 0 1 0 14.14" />
        </svg>
      </button>
      <input class="mrvol" type="range" min="0" max="2" step="0.01" :value="songVol"
        @input="setSongVol(Number($event.target.value))" :title="'Master volume ' + Math.round(songVol * 100) + '%'" />
      <WaveSeek v-if="songDur > 0" class="mrseek-wave"
        :peaks="seekPeaks || []" :cur="songCur" :dur="songDur"
        :marks="sectionMarks" :loop="loopRange"
        @seek="seekSong" @range="loopFromRange" @jump="(m) => jumpTo(m.bar)" />
      <input v-else class="mrseek" type="range" min="0" max="0" value="0" disabled title="Seek" />
    </div>
    <TimeReadout big><b class="tc-bar">{{ currentBar || startBar || 1 }}<span class="tc-beat">.{{ beatNow }}</span></b><span class="tc-time">{{ fmtTime(songCur) }}</span><span class="tc-dur">/ {{ fmtTime(songDur) }}</span></TimeReadout>
    <span class="vsep"></span>
    <TempoStepper v-model:tempo="tempo" :base="tempoBase" />
    <span class="spacer" />
    <RouterLink v-if="songLink" class="nowplaying" :to="songLink" :title="'Open ' + player.currentTitle">
      <span class="np-title">{{ player.currentTitle || 'Now playing' }}</span>
      <span v-if="player.currentArtist" class="np-artist">{{ player.currentArtist }}</span>
    </RouterLink>
  </TransportBar>
</template>

<style scoped>
.mrgroup { display: inline-flex; align-items: center; gap: 6px; flex: none; }
.transportg { gap: 8px; }
.mr-play { flex: 1 1 0; min-width: 0; display: flex; align-items: center; gap: 10px; }
.mrbtn {
  flex: none; display: inline-flex; align-items: center; justify-content: center;
  width: 28px; height: 26px; border: 1px solid var(--border); border-radius: 6px;
  background: var(--card); color: var(--fg); cursor: pointer;
}
.mrbtn svg { width: 16px; height: 16px; display: block; flex: none; }
.mrbtn.on { color: #e2555a; border-color: #e2555a; }
.mrvol { flex: none; width: 96px; }
.mrseek { flex: 1 1 auto; min-width: 120px; accent-color: var(--accent); }
.mrseek-wave { flex: 1 1 auto; min-width: 120px; }
.nowplaying {
  flex: none; display: flex; flex-direction: column; align-items: flex-end;
  max-width: 220px; text-decoration: none; line-height: 1.2;
}
.np-title { color: var(--fg); font-weight: 600; font-size: 13px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 220px; }
.np-artist { color: var(--muted); font-size: 11px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; max-width: 220px; }
.nowplaying:hover .np-title { color: var(--accent); }
@media (max-width: 640px) {
  .mrvol { display: none; }
  .nowplaying { max-width: 120px; }
  .np-title, .np-artist { max-width: 120px; }
}
</style>
