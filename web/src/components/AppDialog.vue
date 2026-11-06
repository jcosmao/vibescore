<script setup>
import { computed, nextTick, ref, watch } from 'vue'
import { dialogs, closeDialog } from '../dialog.js'

const d = computed(() => dialogs[0])
const input = ref(null)
const okBtn = ref(null)

watch(d, async (v) => {
  if (!v) return
  await nextTick()
  if (v.kind === 'prompt') { input.value?.focus(); input.value?.select() }
  else okBtn.value?.focus()
})

function ok() { closeDialog(d.value.kind === 'prompt' ? d.value.value : d.value.kind === 'confirm' ? true : undefined) }
function cancel() { closeDialog(d.value.kind === 'prompt' ? null : d.value.kind === 'confirm' ? false : undefined) }
</script>

<template>
  <Teleport to="body">
    <div v-if="d" class="dlg-back" @click.self="cancel" @keydown.esc="cancel">
      <form class="dlg" role="dialog" aria-modal="true" @submit.prevent="ok">
        <p class="dlg-msg">{{ d.message }}</p>
        <input v-if="d.kind === 'prompt'" ref="input" v-model="d.value" class="dlg-in" />
        <div class="dlg-btns">
          <button v-if="d.kind !== 'alert'" type="button" @click="cancel">Cancel</button>
          <button ref="okBtn" type="submit" class="dlg-ok">OK</button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<style scoped>
.dlg-back { position: fixed; inset: 0; z-index: 2000; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); }
.dlg { width: min(420px, 92vw); display: flex; flex-direction: column; gap: 14px; padding: 18px;
  background: var(--card); border: 1px solid var(--border); border-radius: 12px;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); }
.dlg-msg { margin: 0; color: var(--fg); font-size: 14px; white-space: pre-wrap; overflow-wrap: anywhere;
  max-height: 50vh; overflow-y: auto; }
.dlg-in { background: var(--bg); color: var(--fg); border: 1px solid var(--border); border-radius: 6px;
  padding: 6px 8px; font-size: 14px; }
.dlg-in:focus { outline: none; border-color: var(--accent); }
.dlg-btns { display: flex; justify-content: flex-end; gap: 8px; }
.dlg-ok { background: var(--accent); color: var(--on-accent); border-color: var(--accent); font-weight: 600; }
</style>
