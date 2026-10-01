import { reactive } from 'vue'

// In-app replacements for window.alert/confirm/prompt, rendered by AppDialog.vue
// (mounted once in App.vue). Each call queues a dialog and resolves when the
// user answers: showAlert -> undefined, askConfirm -> bool, askPrompt -> string|null.
export const dialogs = reactive([])

function open(kind, message, value = '') {
  return new Promise((resolve) => dialogs.push({ kind, message: String(message), value, resolve }))
}

export const showAlert = (message) => open('alert', message)
export const askConfirm = (message) => open('confirm', message)
export const askPrompt = (message, def = '') => open('prompt', message, def ?? '')

export function closeDialog(result) {
  const d = dialogs.shift()
  if (d) d.resolve(result)
}
