// Waveform rendering for the sync editor: mono mixdown of an AudioBuffer and
// a min/max peak + RMS drawer used by SyncEditor's canvas.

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
