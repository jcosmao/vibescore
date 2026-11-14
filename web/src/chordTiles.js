// Filled chord-tile styling for the song sheet chord grid.
//
// A chord grid renders each chord as a degree-coloured tile: by day the name and
// a thin frame in the degree colour on a pale tint of it, at night the tile
// filled with the colour and the name in a dark shade of it. Minor chords use a deeper shade of the same hue so major/minor read
// at a glance. Hues are read from the live CSS vars (single source of truth); a
// MutationObserver re-resolves them when the theme toggles.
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
// WCAG contrast ratio of two colours (1 = identical, 21 = black on white)
function contrast(a, b) {
  const la = relLum(a), lb = relLum(b)
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05)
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
    themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'data-palette'] })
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
  // Memo for tileStyle. A grid can hold hundreds of chips, and the sheet
  // re-renders on every frame of playback (the transport readout reads the
  // clock), so recomputing the hex -> HSL -> contrast chain per chip per frame
  // was pure waste: only a handful of distinct (chord, lit) pairs exist. The
  // cache is a computed, so it is thrown away whenever the theme palette or the
  // song key changes — the two things the colours depend on.
  const tileCache = computed(() => {
    degHex.value; isDarkTheme.value; getKey() // deps: rebuild the memo on change
    return new Map()
  })

  // Inline style for one chord tile: coloured name and frame on a tint (day), or
  // the colour as the fill under a dark shade of it (night).
  // `lit` marks the chord currently sounding — the tile shifts on top of the red
  // frame the grid already draws, so the eye lands on it without having to read
  // the outline.
  function tileStyle(name, lit = false) {
    const cache = tileCache.value
    const memoKey = (lit ? 'L' : 'N') + name
    const hit = cache.get(memoKey)
    if (hit) return hit
    const style = computeTileStyle(name, lit)
    cache.set(memoKey, style)
    return style
  }
  function computeTileStyle(name, lit) {
    const i = degreeColorIndex(getKey(), name)
    if (i < 0) {
      // non-diatonic: a quiet neutral tile, not a colour
      return {
        background: `color-mix(in srgb, var(--fg) ${lit ? 18 : 8}%, transparent)`,
        color: 'var(--fg)',
      }
    }
    let rgb = hexToRgb(degHex.value[i])
    if (chordIsMinor(name)) rgb = darkenMinor(rgb) // minor = deeper, more saturated hue
    // Day: a pale tint of the degree colour, with the name and a frame in the
    // full colour (the light palette is saturated and dark enough for text).
    // Solid fills read as heavy blocks on the light page. The sounding chord
    // gets a deeper tint.
    if (!isDarkTheme.value) {
      const tint = (a) => rgb.map((v) => Math.round(255 - (255 - v) * a))
      const bg = tint(lit ? 0.32 : 0.14)
      const c = `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`
      return {
        background: `rgb(${bg[0]}, ${bg[1]}, ${bg[2]})`,
        color: c,
        boxShadow: `inset 0 0 0 1.5px rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${lit ? 0.9 : 0.55})`,
      }
    }
    // Night inverts it: the tile is filled with the degree colour, the name,
    // frame and degree plate are a saturated dark shade of the same hue. The ink
    // starts at 30% lightness and darkens until it reads at 4.5:1 on its tile, so
    // the deeper minor fills stay as legible as the majors. A soft bottom edge
    // gives the tile depth; the sounding chord brightens, takes a full frame and
    // glows in its own colour. The degree plate (.chip-deg) is a darker shade of
    // the tile colour with a near-black numeral of the same hue.
    const fill = lit ? rgb.map((v) => Math.round(v + (255 - v) * 0.22)) : rgb
    const [h, sat] = rgb2hsl(rgb[0], rgb[1], rgb[2])
    const inkSat = Math.min(1, sat * 1.4 + 0.15)
    let inkL = 0.3
    let ink = hsl2rgb(h, inkSat, inkL).map(Math.round)
    while (contrast(ink, fill) < 4.5 && inkL > 0.08) {
      inkL -= 0.02
      ink = hsl2rgb(h, inkSat, inkL).map(Math.round)
    }
    const plateInk = hsl2rgb(h, inkSat, 0.08).map(Math.round)
    let k = 0.75
    let plate = rgb.map((v) => Math.round(v * k))
    while (contrast(plateInk, plate) < 4.5 && k < 0.9) {
      k += 0.03
      plate = rgb.map((v) => Math.round(v * k))
    }
    const i3 = `${ink[0]}, ${ink[1]}, ${ink[2]}`
    const f3 = `${fill[0]}, ${fill[1]}, ${fill[2]}`
    return {
      background: `rgb(${f3})`,
      color: `rgb(${i3})`,
      '--deg-bg': `rgb(${plate[0]}, ${plate[1]}, ${plate[2]})`,
      '--deg-ink': `rgb(${plateInk[0]}, ${plateInk[1]}, ${plateInk[2]})`,
      boxShadow: lit
        ? `inset 0 0 0 2px rgb(${i3}), 0 0 14px rgba(${f3}, 0.55)`
        : `inset 0 0 0 1.5px rgba(${i3}, 0.5), inset 0 -3px 0 rgba(${i3}, 0.22)`,
    }
  }

  return { tileStyle, chordColor }
}
