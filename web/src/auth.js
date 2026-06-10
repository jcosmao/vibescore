import { reactive } from 'vue'
import { getMe } from './api.js'

// Shared auth state, filled once at app start from GET /api/me. Components read
// `canWrite` / `admin` to disable controls; the backend enforces regardless.
export const auth = reactive({
  enabled: false, // role enforcement active (proxy in front)
  user: '',
  name: '',
  role: 'rw',
  admin: true,
  canWrite: true,
  logoutUrl: '',
  loaded: false,
})

export async function loadAuth() {
  try {
    const me = await getMe()
    auth.enabled = !!me.enabled
    auth.user = me.user || ''
    auth.name = me.name || ''
    auth.role = me.role || 'rw'
    auth.admin = !!me.admin
    auth.canWrite = me.role === 'rw' || me.role === 'admin'
    auth.logoutUrl = me.logout_url || ''
  } catch {
    // On failure, fall open (local/dev) rather than locking the UI.
    auth.enabled = false
    auth.canWrite = true
    auth.admin = true
  } finally {
    auth.loaded = true
  }
}
