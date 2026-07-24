<script setup>
import { computed, ref } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { auth } from '../auth.js'

// Song-level markdown notes, two layers:
// - the SHARED note (library annotation, writer-gated),
// - the caller's PRIVATE note ("Ma note", any authenticated user — it lives in
//   their per-user prefs and nobody else sees it).
// Editing is opened by the inline buttons or via startNote() (parent toolbar).
const props = defineProps({
  note: { type: String, default: '' },
  myNote: { type: String, default: '' },
})
const emit = defineEmits(['save-note', 'save-my-note'])

const editing = ref(false)
const draft = ref('')
const editingMine = ref(false)
const draftMine = ref('')
// Both notes reach v-html, so the markdown output MUST be sanitized: marked
// passes raw HTML through untouched, which would otherwise be stored XSS on the
// app's origin. The shared note is writer-authored and rendered for every
// reader; the private one is only ever shown back to its author, but it round
// -trips through the server, so it gets the same treatment.
const renderMd = (src) => (src ? DOMPurify.sanitize(marked.parse(src, { breaks: true })) : '')
const noteHtml = computed(() => renderMd(props.note))
const myNoteHtml = computed(() => renderMd(props.myNote))

function startNote() {
  draft.value = props.note || ''
  editing.value = true
}
function saveNote() {
  emit('save-note', draft.value)
  editing.value = false
}
function startMyNote() {
  draftMine.value = props.myNote || ''
  editingMine.value = true
}
function saveMyNote() {
  emit('save-my-note', draftMine.value)
  editingMine.value = false
}
defineExpose({ startNote, startMyNote })
</script>

<template>
  <div class="note-panel" v-if="note || editing || myNote || editingMine">
    <template v-if="note || editing">
      <div class="note-head">
        <span class="note-title">Notes</span>
        <button v-if="!editing" class="note-edit" :disabled="!auth.canWrite" :title="auth.canWrite ? '' : 'Read-only access'" @click="startNote">✎ Edit</button>
      </div>
      <template v-if="editing">
        <textarea v-model="draft" rows="6" placeholder="Markdown supported…"></textarea>
        <div class="note-actions">
          <button @click="saveNote">Save</button>
          <button @click="editing = false">Cancel</button>
        </div>
      </template>
      <div v-else class="md" v-html="noteHtml"></div>
    </template>
    <template v-if="myNote || editingMine">
      <div class="note-head" :class="{ sep: note || editing }">
        <span class="note-title mine">Ma note <b>privée</b></span>
        <button v-if="!editingMine" class="note-edit" @click="startMyNote">✎ Edit</button>
      </div>
      <template v-if="editingMine">
        <textarea v-model="draftMine" rows="6" placeholder="Markdown supported… (visible par toi seul; vider pour supprimer)"></textarea>
        <div class="note-actions">
          <button @click="saveMyNote">Save</button>
          <button @click="editingMine = false">Cancel</button>
        </div>
      </template>
      <div v-else class="md" v-html="myNoteHtml"></div>
    </template>
  </div>
</template>

<style scoped>
.note-panel {
  margin: 8px 0 18px;
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 10px 14px;
  background: var(--card);
}
.note-head { display: flex; align-items: center; gap: 10px; }
.note-head.sep { margin-top: 10px; padding-top: 10px; border-top: 1px dashed var(--border); }
.note-title { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); }
.note-title.mine b { color: var(--accent); font-weight: 600; }
.note-edit { margin-left: auto; font-size: 12px; padding: 3px 8px; }
.note-panel textarea { width: 100%; margin-top: 8px; font-family: inherit; font-size: 14px; }
.note-actions { display: flex; gap: 8px; margin-top: 8px; }
.note-empty { font-size: 13px; padding: 2px 0; }
.md { font-size: 14px; line-height: 1.5; }
.md :first-child { margin-top: 4px; }
.md :last-child { margin-bottom: 0; }
.md h1, .md h2, .md h3 { font-size: 1.05em; margin: 10px 0 4px; }
.md code { background: var(--bg); padding: 1px 4px; border-radius: 4px; }
.md pre { background: var(--bg); padding: 8px; border-radius: 6px; overflow-x: auto; }
.md a { color: var(--accent); text-decoration: underline; }
.md ul, .md ol { padding-left: 20px; margin: 4px 0; }
.md blockquote { border-left: 3px solid var(--border); margin: 4px 0; padding-left: 10px; color: var(--muted); }
</style>
