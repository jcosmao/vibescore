<script setup>
// The floating transport shell of the song sheet: a
// fixed, frosted bar docked to the bottom of the viewport. Column-reverse stacks
// any docked strips + config panel ABOVE the bar (later DOM child = higher up).
//
// The bar itself is a wrapping flex row (the song lets a second `.masterrow`
// wrap to a full-width line). Views fill it with the shared transport atoms
// (PlayButton, IconToggle, TempoStepper, …) plus their own source-specific bits.
//
//   default slot -> the .playbar row(s)
//   #strips      -> docked strips above the bar (song: tab tracks / metronome)
//   #panel       -> the config panel (mixer)
//
// `barClass` carries the source/view tint classes (mode-midi / mode-track / …).
defineProps({ barClass: { type: String, default: '' } })
</script>

<template>
  <div class="transport">
    <div class="playbar" :class="barClass">
      <slot />
    </div>
    <slot name="strips" />
    <slot name="panel" />
  </div>
</template>

<style scoped>
.transport {
  /* clear of the sidebars (desktop) and of the tab bar (phone), all set on .shell */
  position: fixed; bottom: var(--tabbar-h, 0px); left: var(--sidebar-w, 0px); right: var(--rsb-w, 0px); z-index: 30;
  margin: 0; border-radius: 0;
  max-height: 82vh; overflow-y: auto;
  display: flex; flex-direction: column-reverse;
  box-shadow: 0 -10px 30px rgba(0, 0, 0, 0.45);
  /* kill the mobile double-tap-zoom gesture on the whole bar: Firefox Android
     still applies the ~300ms tap delay (and can swallow quick taps as a zoom
     gesture) when the page is zoomable — Play looked "not clickable" */
  touch-action: manipulation;
}
.playbar {
  display: flex; align-items: center; gap: 16px; flex-wrap: wrap;
  padding: 10px 16px 12px;
  /* frosted glass: translucent card + blur */
  background: color-mix(in srgb, var(--card) 82%, transparent);
  backdrop-filter: blur(9px); -webkit-backdrop-filter: blur(9px);
  border: none; border-top: 2px solid var(--modec, var(--border)); border-radius: 0;
  font-size: 13px; color: var(--muted);
}
/* mode tint on the top edge + active segment buttons (song bar): source colour
   (midi/track) and view colour (chords/tab). Consumed by :slotted .seg-* below. */
.playbar.mode-midi { --modec: color-mix(in srgb, var(--deg-3) 70%, var(--border)); }
.playbar.mode-track { --modec: color-mix(in srgb, var(--deg-1) 70%, var(--border)); }
.playbar.view-chords { --viewc: var(--deg-2); }
.playbar.view-tab { --viewc: var(--deg-4); }
/* structural helpers the views drop into the row */
.playbar :slotted(.vsep) { width: 1px; align-self: stretch; background: var(--border); margin: 0 4px; flex: none; }
.playbar :slotted(.spacer) { flex: 1; }
.playbar :slotted(.masterrow) {
  flex-basis: 100%; display: flex; align-items: center; gap: 16px; padding-top: 10px;
}
/* mobile compaction of the bar shell (the slotted controls tune themselves in
   the consuming view's own media query) */
@media (max-width: 640px) {
  .playbar {
    gap: 6px 8px; padding: 6px 8px;
    padding-bottom: calc(6px + env(safe-area-inset-bottom));
    font-size: 12px;
  }
}
</style>
