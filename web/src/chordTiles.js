// Filled chord-tile styling, shared by the song sheet and the create grid.
//
// A chord grid renders each chord as a SOLID degree-coloured tile: minor chords
// use a deeper, more saturated shade of the same hue so major/minor read at a
// glance, and the text colour (black or white) is picked per tile by contrast so
// every hue stays legible in both light and night themes. Hues are read from the
// live CSS vars (single source of truth); a MutationObserver re-resolves them
// when the theme toggles.
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { degreeColorIndex, chordIsMinor } from './music.js'

export function hexToRgb(h) {
  h = h.replace('#', '')
  if (h.length === 3) h = h.split('').map((c) => c + c).join('')
  const n = parseInt(h, 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}
export function relLum([r, g, b]) {
  const f = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4) }
  return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b)
}
// Lift a tile toward white until its luminance clears `minL`. Deep hues (violet,
// blue) darkened for minors can fall below the floor where black text stops
// reading — in night mode we want black on every tile, so brighten those.
function liftLum(rgb, minL) {
  let [r, g, b] = rgb
  for (let i = 0; i < 24 && relLum([r, g, b]) < minL; i++) {
    r += (255 - r) * 0.12; g += (255 - g) * 0.12; b += (255 - b) * 0.12
  }
  return [Math.round(r), Math.round(g), Math.round(b)]
}
function rgb2hsl(r, g, b) {
  r /= 255; g /= 255; b /= 255
  const mx = Math.max(r, g, b), mn = Math.min(r, g, b)
  let h = 0, s = 0; const l = (mx + mn) / 2
  if (mx !== mn) {
    const d = mx - mn
    s = l > 0.5 ? d / (2 - mx - mn) : d / (mx + mn)
    if (mx === r) h = (g - b) / d + (g < b ? 6 : 0)
    else if (mx === g) h = (b - r) / d + 2
    else h = (r - g) / d + 4
    h /= 6
  }
  return [h, s, l]
}
function hsl2rgb(h, s, l) {
  if (s === 0) { const v = l * 255; return [v, v, v] }
  const q = l < 0.5 ? l * (1 + s) : l + s - l * s
  const p = 2 * l - q
  const hue = (t) => {
    if (t < 0) t += 1; if (t > 1) t -= 1
    if (t < 1 / 6) return p + (q - p) * 6 * t
    if (t < 1 / 2) return q
    if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6
    return p
  }
  return [hue(h + 1 / 3) * 255, hue(h) * 255, hue(h - 1 / 3) * 255]
}
// Minor chords: a deeper shade of the same hue, kept PASTEL — saturation is
// capped instead of boosted (the old s*1.25 made the red minors scream) and the
// lightness drop is gentler, so major/minor still read apart without the glare.
function darkenMinor(rgb) {
  const [h, s, l] = rgb2hsl(rgb[0], rgb[1], rgb[2])
  return hsl2rgb(h, Math.min(0.55, s), l * 0.72).map(Math.round)
}

// Composable: `getKey` is a function returning the current key string. Returns a
// reactive `tileStyle(name)` and `chordColor(name)`; both track the theme.
export function useChordTiles(getKey) {
  const themeTick = ref(0)
  let themeObserver = null
  onMounted(() => {
    themeObserver = new MutationObserver(() => { themeTick.value++ })
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
  })
  onUnmounted(() => { if (themeObserver) themeObserver.disconnect() })

  // Resolved hex for each degree in the current theme (recomputed on theme change).
  const degHex = computed(() => {
    themeTick.value // dependency: re-read the CSS vars after a theme toggle
    const cs = getComputedStyle(document.documentElement)
    return Array.from({ length: 7 }, (_, i) => cs.getPropertyValue(`--deg-${i}`).trim() || '#888888')
  })
  // Is the app in the dark theme? Read the live --fg luminance (light text = dark
  // theme), so it follows both the explicit toggle and prefers-color-scheme.
  const isDarkTheme = computed(() => {
    themeTick.value
    const fg = getComputedStyle(document.documentElement).getPropertyValue('--fg').trim()
    const rgb = fg.startsWith('#') ? hexToRgb(fg) : (fg.match(/\d+/g) || [230, 230, 230]).map(Number)
    return relLum(rgb) > 0.5
  })

  function chordColor(name) {
    const i = degreeColorIndex(getKey(), name)
    return i >= 0 ? `var(--deg-${i})` : 'var(--muted)'
  }
  // Inline style for one chord tile: solid background + auto-contrast text.
  function tileStyle(name) {
    const i = degreeColorIndex(getKey(), name)
    if (i < 0) {
      // non-diatonic: a quiet neutral tile, not a colour
      return { background: 'color-mix(in srgb, var(--fg) 8%, transparent)', color: 'var(--fg)' }
    }
    let rgb = hexToRgb(degHex.value[i])
    if (chordIsMinor(name)) rgb = darkenMinor(rgb) // minor = deeper, more saturated hue
    // Night wants black text on every tile: lift a too-dark tile (deep minors
    // like violet/blue) above the readable floor so black keeps contrast.
    if (isDarkTheme.value) rgb = liftLum(rgb, 0.16)
    const L = relLum(rgb)
    // Text colour is biased to the THEME so the names read consistently, flipping
    // to the opposite only when the tile would make the default unreadable:
    //   night → black by default, white only on a very dark tile;
    //   day   → white by default, black only on a very light tile.
    const fg = isDarkTheme.value
      ? (L < 0.13 ? '#f5f0e7' : '#141310')
      : (L > 0.55 ? '#141310' : '#f5f0e7')
    return { background: `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`, color: fg }
  }

  return { tileStyle, chordColor }
}
