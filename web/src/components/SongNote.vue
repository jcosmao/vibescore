<script setup>
import { computed, ref } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import { auth } from '../auth.js'

// Song-level markdown note. Editing is opened either by the inline "Edit"
// button or via startNote() (exposed for the parent's toolbar action).
const props = defineProps({
  note: { type: String, default: '' },
})
const emit = defineEmits(['save-note'])

const editing = ref(false)
const draft = ref('')
// The note is writer-authored but rendered for every reader, so the markdown
// output MUST be sanitized before it reaches v-html: marked passes raw HTML
// through untouched, which would otherwise be stored XSS on the app's origin.
const noteHtml = computed(() =>
  props.note ? DOMPurify.sanitize(marked.parse(props.note, { breaks: true })) : '',
)

function startNote() {
  draft.value = props.note || ''
  editing.value = true
}
function saveNote() {
  emit('save-note', draft.value)
  editing.value = false
}
defineExpose({ startNote })
</script>

<template>
  <div class="note-panel" v-if="note || editing">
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
.note-title { font-size: 12px; text-transform: uppercase; letter-spacing: .5px; color: var(--muted); }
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
