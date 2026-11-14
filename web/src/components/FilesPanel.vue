<script setup>
// Files linked to a song (PDF sheet music, photos), the Files tab. Same rules
// as video memos: everyone sees them (public share included, read-only there),
// any signed-in user adds files, only the uploader or an admin renames or
// deletes. Images open in an overlay; a PDF opens in the browser's own viewer.
import { ref, watch } from 'vue'
import { uploadAttachment, renameAttachment, deleteAttachment, attachmentFileUrl, publicAttachmentFileUrl } from '../api.js'
import { auth } from '../auth.js'
import { askConfirm } from '../dialog.js'

const props = defineProps({
  songId: { type: [String, Number], default: null },
  attachments: { type: Array, default: () => [] },
  publicToken: { type: String, default: '' },
})
const emit = defineEmits(['count'])

const list = ref([])
watch(() => props.attachments, (v) => { list.value = (v || []).slice() }, { immediate: true })
watch(() => list.value.length, (n) => emit('count', n))
const busy = ref(false)
const err = ref('')
const editingId = ref(null)
const viewing = ref(null) // image shown in the overlay
const vFocus = { mounted: (el) => el.focus() }

const canUpload = !props.publicToken
function canEdit(a) {
  if (props.publicToken) return false
  if (!auth.enabled || auth.admin) return true
  return (a.added_by || '') === auth.user
}
const isPdf = (a) => /\.pdf$/i.test(a.filename || '')
const fileUrl = (a) => (props.publicToken ? publicAttachmentFileUrl(props.publicToken, a.id) : attachmentFileUrl(props.songId, a.id))

async function onUpload(e) {
  const files = [...(e.target.files || [])]
  e.target.value = ''
  if (!files.length || props.songId == null) return
  busy.value = true; err.value = ''
  try {
    for (const f of files) list.value.push(await uploadAttachment(props.songId, f))
  } catch (e2) { err.value = String(e2?.message || e2) } finally { busy.value = false }
}
async function onRename(a, name) {
  editingId.value = null
  name = name.trim()
  if (!name || name === a.name) return
  a.name = name
  try { await renameAttachment(props.songId, a.id, name) } catch (e2) { err.value = String(e2?.message || e2) }
}
async function onDelete(a) {
  if (!await askConfirm('Delete file "' + (a.name || 'file') + '"?')) return
  try {
    await deleteAttachment(props.songId, a.id)
    list.value = list.value.filter((x) => x.id !== a.id)
  } catch (e2) { err.value = String(e2?.message || e2) }
}
function onKey(e) { if (e.key === 'Escape') viewing.value = null }
</script>

<template>
  <div class="fpanel">
    <p v-if="err" class="ferr">{{ err }}</p>
    <ul class="flist" v-if="list.length">
      <li v-for="a in list" :key="a.id">
        <a v-if="isPdf(a)" class="fthumb pdf" :href="fileUrl(a)" target="_blank" rel="noopener" title="Open the PDF">PDF</a>
        <button v-else class="fthumb" @click="viewing = a" title="View">
          <img :src="fileUrl(a)" :alt="a.name" loading="lazy" />
        </button>
        <input v-if="editingId === a.id" class="fname-edit" :value="a.name" v-focus
          @keydown.enter="onRename(a, $event.target.value)" @keydown.esc="editingId = null" @blur="onRename(a, $event.target.value)" />
        <a v-else-if="isPdf(a)" class="fname" :href="fileUrl(a)" target="_blank" rel="noopener">{{ a.name || 'file' }}</a>
        <span v-else class="fname" @click="viewing = a">{{ a.name || 'file' }}</span>
        <span class="spacer" />
        <span v-if="a.added_by" class="fby muted small" :title="'Added by ' + a.added_by">{{ a.added_by }}</span>
        <button v-if="canEdit(a)" class="fbtn" @click="editingId = a.id" title="Rename"><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 20h9" /><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" /></svg></button>
        <button v-if="canEdit(a)" class="fbtn del" @click="onDelete(a)" title="Delete">×</button>
      </li>
    </ul>
    <p v-else class="muted small">No files yet{{ canUpload ? ': add a PDF score or a photo.' : '.' }}</p>
    <label v-if="canUpload" class="fupload" :class="{ busy }">
      {{ busy ? 'Uploading…' : '+ Add files' }}
      <input type="file" multiple accept=".pdf,application/pdf,image/jpeg,image/png,image/webp,image/gif" @change="onUpload" :disabled="busy" hidden />
    </label>
  </div>
  <Teleport to="body">
    <div v-if="viewing" class="fview" @click.self="viewing = null" @keydown="onKey" tabindex="-1" v-focus>
      <div class="fview-box">
        <div class="fview-bar">
          <span class="fview-title">{{ viewing.name || 'file' }}</span>
          <a class="fview-open" :href="fileUrl(viewing)" target="_blank" rel="noopener">Open original</a>
          <button class="fview-close" @click="viewing = null" title="Close (Esc)">×</button>
        </div>
        <img :src="fileUrl(viewing)" :alt="viewing.name" />
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.ferr { color: var(--danger); font-size: 12px; }
.flist { list-style: none; padding: 0; margin: 0 0 10px; display: flex; flex-direction: column; gap: 6px; }
.flist li { display: flex; align-items: center; gap: 10px; }
.fthumb { width: 44px; height: 44px; flex: none; border: 1px solid var(--border); border-radius: 6px; overflow: hidden;
  background: var(--bg); padding: 0; cursor: pointer; display: inline-flex; align-items: center; justify-content: center; }
.fthumb img { width: 100%; height: 100%; object-fit: cover; display: block; }
.fthumb.pdf { font-size: 11px; font-weight: 700; color: var(--danger); text-decoration: none; }
.fthumb:hover { border-color: var(--accent); }
.fname { cursor: pointer; color: var(--fg); }
.fname:hover { color: var(--accent); }
.fname-edit { font-size: 13px; padding: 2px 5px; }
.fby { flex: none; max-width: 90px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.fbtn { background: none; border: 1px solid var(--border); border-radius: 6px; color: var(--muted); cursor: pointer; padding: 1px 7px; }
.fbtn.del:hover { color: var(--danger); border-color: var(--danger); }
.fupload { display: inline-block; padding: 5px 12px; border: 1px dashed var(--border); border-radius: 6px;
  cursor: pointer; font-size: 13px; color: var(--muted); }
.fupload:hover { border-color: var(--accent); color: var(--accent); }
.fupload.busy { opacity: .6; pointer-events: none; }
.spacer { flex: 1; }

.fview { position: fixed; inset: 0; z-index: 1000; display: flex; align-items: center; justify-content: center;
  background: var(--scrim-strong); padding: 4vh 4vw; outline: none; }
.fview-box { max-width: 92vw; max-height: 92vh; display: flex; flex-direction: column; border-radius: 12px; overflow: hidden;
  box-shadow: 0 30px 90px var(--shade-4); background: var(--card); }
.fview-bar { display: flex; align-items: center; gap: 12px; padding: 8px 12px; }
.fview-title { color: var(--fg); font-weight: 600; }
.fview-open { margin-left: auto; font-size: 12px; color: var(--muted); }
.fview-open:hover { color: var(--accent); }
.fview-close { background: none; border: none; color: var(--muted); font-size: 22px; cursor: pointer; line-height: 1; }
.fview-close:hover { color: var(--fg); }
.fview img { max-width: 92vw; max-height: calc(92vh - 44px); object-fit: contain; display: block; background: var(--bg); }
</style>
