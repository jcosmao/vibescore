// Spectrogram rendering for the sync editor: a small self-contained STFT
// (radix-2 FFT + Hann window) that turns a slice of an AudioBuffer into an
// ImageData, one FFT column per output pixel column, log-frequency rows and a
// magma-like colormap (dark background, works over both themes).

// in-place radix-2 complex FFT (re/im are Float32Arrays, length = power of 2)
function fft(re, im) {
  const n = re.length
  for (let i = 1, j = 0; i < n; i++) {
    let bit = n >> 1
    for (; j & bit; bit >>= 1) j ^= bit
    j ^= bit
    if (i < j) {
      const tr = re[i]; re[i] = re[j]; re[j] = tr
      const ti = im[i]; im[i] = im[j]; im[j] = ti
    }
  }
  for (let len = 2; len <= n; len <<= 1) {
    const ang = -2 * Math.PI / len
    const wr = Math.cos(ang)
    const wi = Math.sin(ang)
    const half = len >> 1
    for (let i = 0; i < n; i += len) {
      let cr = 1, ci = 0
      for (let k = 0; k < half; k++) {
        const a = i + k
        const b = a + half
        const vr = re[b] * cr - im[b] * ci
        const vi = re[b] * ci + im[b] * cr
        re[b] = re[a] - vr; im[b] = im[a] - vi
        re[a] += vr; im[a] += vi
        const nr = cr * wr - ci * wi
        ci = cr * wi + ci * wr
        cr = nr
      }
    }
  }
}

// mono mixdown of an AudioBuffer (cache this per track — it's a big copy)
export function monoData(buffer) {
  const n = buffer.length
  const out = new Float32Array(n)
  const chs = buffer.numberOfChannels
  for (let c = 0; c < chs; c++) {
    const d = buffer.getChannelData(c)
    for (let i = 0; i < n; i++) out[i] += d[i]
  }
  if (chs > 1) for (let i = 0; i < n; i++) out[i] /= chs
  return out
}

// magma-ish colormap stops (t 0..1 -> [r,g,b])
const STOPS = [
  [0, 0, 6], [40, 11, 84], [113, 31, 129], [188, 55, 107],
  [243, 118, 74], [252, 195, 122], [252, 253, 197],
]
function color(t) {
  const x = Math.max(0, Math.min(0.9999, t)) * (STOPS.length - 1)
  const i = Math.floor(x)
  const f = x - i
  const a = STOPS[i]
  const b = STOPS[i + 1]
  return [a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f, a[2] + (b[2] - a[2]) * f]
}

// Draw the [t0, t1] (seconds) slice of `mono` as a min/max peak waveform with a
// brighter RMS body, straight onto a 2d context (cheap — one pass over the
// samples, no FFT). Colors are fixed for the editor's dark canvas.
export function drawWaveform(ctx, mono, sampleRate, { t0, t1, width, height }) {
  ctx.clearRect(0, 0, width, height)
  const mid = height / 2
  const n0 = Math.floor(t0 * sampleRate)
  const n1 = Math.min(mono.length, Math.ceil(t1 * sampleRate))
  const spp = Math.max(1e-9, (n1 - n0) / width)
  const mins = new Float32Array(width)
  const maxs = new Float32Array(width)
  const rms = new Float32Array(width)
  for (let x = 0; x < width; x++) {
    const a = Math.max(0, n0 + Math.floor(x * spp))
    const b = Math.max(a + 1, Math.min(n1, n0 + Math.floor((x + 1) * spp)))
    let mn = Infinity
    let mx = -Infinity
    let sq = 0
    for (let i = a; i < b; i++) {
      const v = mono[i] || 0
      if (v < mn) mn = v
      if (v > mx) mx = v
      sq += v * v
    }
    if (mx < mn) { mn = 0; mx = 0 }
    mins[x] = mn; maxs[x] = mx
    rms[x] = Math.sqrt(sq / (b - a))
  }
  ctx.strokeStyle = 'rgba(140,150,170,0.35)'
  ctx.lineWidth = 1
  ctx.beginPath(); ctx.moveTo(0, mid); ctx.lineTo(width, mid); ctx.stroke()
  ctx.fillStyle = 'rgba(106,159,216,0.55)' // peak envelope
  for (let x = 0; x < width; x++) {
    const yT = mid - maxs[x] * (mid - 1)
    const yB = mid - mins[x] * (mid - 1)
    ctx.fillRect(x, yT, 1, Math.max(1, yB - yT))
  }
  ctx.fillStyle = 'rgba(170,205,255,0.9)' // rms body
  for (let x = 0; x < width; x++) {
    const r = rms[x] * (mid - 1)
    if (r > 0.5) ctx.fillRect(x, mid - r, 1, r * 2)
  }
}

// Render the [t0, t1] (seconds) slice of `mono` into a width×height ImageData.
// One FFT per column at the column's center time; rows are log-frequency from
// fmax (top) down to fmin (bottom); intensity is dB above `floorDb`.
export function renderSpectrogram(mono, sampleRate, { t0, t1, width, height, fftSize = 2048, fmin = 45, fmax = 8000, floorDb = -70 }) {
  const img = new ImageData(width, height)
  const px = img.data
  const n = fftSize
  const re = new Float32Array(n)
  const im = new Float32Array(n)
  const win = new Float32Array(n)
  for (let i = 0; i < n; i++) win[i] = 0.5 - 0.5 * Math.cos((2 * Math.PI * i) / (n - 1))
  const nyq = sampleRate / 2
  const hi = Math.min(fmax, nyq * 0.95)
  const lo = Math.max(20, Math.min(fmin, hi / 4))
  const binHz = sampleRate / n
  // per-row bin span [b0, b1) — log scale, top row = highest frequency
  const rows = new Array(height)
  for (let y = 0; y < height; y++) {
    const fTop = hi * Math.pow(lo / hi, y / height)
    const fBot = hi * Math.pow(lo / hi, (y + 1) / height)
    rows[y] = [Math.max(1, fBot / binHz), Math.max(1, fTop / binHz)]
  }
  const mags = new Float32Array(n / 2)
  const ref = n / 4 // Hann coherent gain: full-scale sine peaks near n/4
  for (let x = 0; x < width; x++) {
    const tc = t0 + ((x + 0.5) / width) * (t1 - t0)
    const start = Math.round(tc * sampleRate - n / 2)
    for (let i = 0; i < n; i++) {
      const s = start + i
      re[i] = (s >= 0 && s < mono.length ? mono[s] : 0) * win[i]
      im[i] = 0
    }
    fft(re, im)
    for (let k = 0; k < n / 2; k++) mags[k] = Math.sqrt(re[k] * re[k] + im[k] * im[k])
    for (let y = 0; y < height; y++) {
      const [b0, b1] = rows[y]
      // max over the row's bin span (crisp harmonics), interpolate below 1 bin
      let m
      if (b1 - b0 >= 1) {
        m = 0
        const k1 = Math.min(n / 2 - 1, Math.ceil(b1))
        for (let k = Math.floor(b0); k <= k1; k++) if (mags[k] > m) m = mags[k]
      } else {
        const k = Math.min(n / 2 - 2, Math.floor(b0))
        const f = b0 - k
        m = mags[k] + (mags[k + 1] - mags[k]) * f
      }
      const db = 20 * Math.log10(m / ref + 1e-9)
      const v = Math.max(0, Math.min(1, (db - floorDb) / -floorDb))
      const [r, g, b] = color(Math.pow(v, 0.85))
      const o = (y * width + x) * 4
      px[o] = r; px[o + 1] = g; px[o + 2] = b; px[o + 3] = 255
    }
  }
  return img
}
