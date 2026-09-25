import { computed, ref } from 'vue'

// Parallel uploads with one progress entry per file (rendered as UploadChips).
// run(files, send) starts every send(file, onProgress) at once, drops each
// entry as it settles, and resolves to { results, errors } once all are done.
// A new batch is refused while one is running.
export function useUploads() {
  const uploads = ref([])
  const busy = computed(() => uploads.value.length > 0)
  async function run(files, send) {
    if (busy.value || !files.length) return { results: [], errors: [] }
    const entries = files.map((f, i) => ({ id: i, name: f.name, pct: 0, phase: 'upload' }))
    uploads.value = entries
    const settled = await Promise.allSettled(files.map((f, i) =>
      send(f, (frac) => {
        const e = uploads.value.find((u) => u.id === entries[i].id)
        if (!e) return
        e.pct = Math.round(frac * 100)
        if (frac >= 1) e.phase = 'process'
      }).finally(() => { uploads.value = uploads.value.filter((u) => u.id !== entries[i].id) })))
    return {
      results: settled.filter((s) => s.status === 'fulfilled').map((s) => s.value),
      errors: settled.flatMap((s, i) => (s.status === 'rejected' ? [files[i].name + ': ' + s.reason] : [])),
    }
  }
  return { uploads, busy, run }
}
