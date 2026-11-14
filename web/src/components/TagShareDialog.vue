<script setup>
// Share one of the caller's tags with users and groups, and manage the caller's
// groups. Opened through ui.js openShare(tag); mounted once in App.vue. Every
// tick is saved at once: there is no Save button.
import { computed, ref, watch } from 'vue'
import { shareDlg, facets, loadFacets } from '../ui.js'
import { auth } from '../auth.js'
import { getUsers, getGroups, saveGroup, deleteGroup, getTagShares, putTagShares } from '../api.js'
import { askConfirm, askPrompt } from '../dialog.js'

const users = ref([])
const groups = ref([])
const shares = ref([]) // [{ kind, target }]
const error = ref('')
const editing = ref(null) // id of the group whose members are being edited

const me = computed(() => auth.user || 'local')
const myTags = computed(() => {
  const names = (facets.value.tags || []).map((t) => t.name)
  return shareDlg.tag && !names.includes(shareDlg.tag) ? [shareDlg.tag, ...names] : names
})
const others = computed(() => users.value.filter((u) => u.user !== me.value))
const nameOf = (u) => (users.value.find((x) => x.user === u) || {}).name || u
const has = (kind, target) => shares.value.some((s) => s.kind === kind && s.target === String(target))

async function guard(fn) {
  error.value = ''
  try { await fn() } catch (e) { error.value = String(e.message || e) }
}
async function loadShares() {
  shares.value = []
  if (!shareDlg.tag) return
  await guard(async () => { shares.value = (await getTagShares(shareDlg.tag)).shares || [] })
}
async function loadGroups() { groups.value = (await getGroups()).groups || [] }
watch(() => shareDlg.open, (open) => {
  if (!open) return
  editing.value = null
  if (!shareDlg.tag) shareDlg.tag = myTags.value[0] || ''
  guard(async () => {
    users.value = (await getUsers()).users || []
    await loadGroups()
  })
  loadShares()
})
watch(() => shareDlg.tag, () => { if (shareDlg.open) loadShares() })

function toggle(kind, target) {
  const t = String(target)
  const next = has(kind, t) ? shares.value.filter((s) => !(s.kind === kind && s.target === t)) : [...shares.value, { kind, target: t }]
  guard(async () => {
    shares.value = (await putTagShares(shareDlg.tag, next)).shares || []
    loadFacets()
  })
}
async function newGroup() {
  const name = await askPrompt('Group name')
  if (!name || !name.trim()) return
  guard(async () => {
    const g = await saveGroup(0, name.trim(), [])
    await loadGroups()
    editing.value = g.id
  })
}
function toggleMember(g, user) {
  const members = g.members.includes(user) ? g.members.filter((m) => m !== user) : [...g.members, user]
  guard(async () => { await saveGroup(g.id, g.name, members); await loadGroups() })
}
async function renameGroup(g) {
  const name = await askPrompt('Group name', g.name)
  if (!name || !name.trim() || name.trim() === g.name) return
  guard(async () => { await saveGroup(g.id, name.trim(), g.members); await loadGroups() })
}
async function removeGroup(g) {
  if (!(await askConfirm(`Delete the group "${g.name}"? Tags shared with it stop being shared.`))) return
  guard(async () => { await deleteGroup(g.id); await loadGroups(); await loadShares(); loadFacets() })
}
function close() { shareDlg.open = false }
</script>

<template>
  <Teleport to="body">
    <div v-if="shareDlg.open" class="tsd-back" @click.self="close" @keydown.esc="close">
      <div class="tsd" role="dialog" aria-modal="true" aria-label="Share a tag">
        <div class="tsd-head">
          <span>Share tag</span>
          <select v-model="shareDlg.tag" aria-label="Tag">
            <option v-for="t in myTags" :key="t" :value="t">{{ t }}</option>
          </select>
          <button class="tsd-x" @click="close" title="Close">×</button>
        </div>
        <p v-if="!myTags.length" class="tsd-empty">You have no tag yet: add one to a song first.</p>
        <template v-else>
          <p class="tsd-hint">People you share with see this tag and can put songs under it or take them off.</p>

          <div class="tsd-title">Users</div>
          <p v-if="!others.length" class="tsd-empty">Nobody else has signed in yet.</p>
          <label v-for="u in others" :key="u.user" class="tsd-row">
            <input type="checkbox" :checked="has('user', u.user)" @change="toggle('user', u.user)" />
            <span class="tsd-name">{{ u.name || u.user }}</span>
            <span v-if="u.name && u.name !== u.user" class="tsd-sub">{{ u.user }}</span>
          </label>

          <div class="tsd-title">Groups <button class="tsd-link" @click="newGroup">+ new group</button></div>
          <p v-if="!groups.length" class="tsd-empty">No group yet.</p>
          <div v-for="g in groups" :key="g.id" class="tsd-group">
            <div class="tsd-row">
              <label class="tsd-pick">
                <input type="checkbox" :checked="has('group', g.id)" @change="toggle('group', g.id)" />
                <span class="tsd-name">{{ g.name }}</span>
              </label>
              <span class="tsd-sub">{{ g.members.length }} member{{ g.members.length === 1 ? '' : 's' }}<template v-if="g.owner !== me"> · by {{ nameOf(g.owner) }}</template></span>
              <template v-if="g.owner === me">
                <button class="tsd-link" @click="editing = editing === g.id ? null : g.id">{{ editing === g.id ? 'done' : 'members' }}</button>
                <button class="tsd-link" @click="renameGroup(g)">rename</button>
                <button class="tsd-link danger" @click="removeGroup(g)">delete</button>
              </template>
            </div>
            <div v-if="editing === g.id" class="tsd-members">
              <p v-if="!others.length" class="tsd-empty">Nobody else has signed in yet.</p>
              <label v-for="u in others" :key="u.user" class="tsd-row">
                <input type="checkbox" :checked="g.members.includes(u.user)" @change="toggleMember(g, u.user)" />
                <span class="tsd-name">{{ u.name || u.user }}</span>
              </label>
            </div>
          </div>
        </template>
        <p v-if="error" class="tsd-err">{{ error }}</p>
      </div>
    </div>
  </Teleport>
</template>

<style scoped>
.tsd-back { position: fixed; inset: 0; z-index: 1900; display: flex; align-items: center; justify-content: center;
  background: rgba(0, 0, 0, 0.5); backdrop-filter: blur(3px); }
.tsd { width: min(460px, 94vw); max-height: 86vh; overflow-y: auto; display: flex; flex-direction: column; gap: 6px;
  padding: 18px; background: var(--card); border: 1px solid var(--border); border-radius: 12px;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.45); font-size: 13px; }
.tsd-head { display: flex; align-items: center; gap: 10px; font-weight: 600; font-size: 15px; }
.tsd-head select { flex: 1; min-width: 0; }
.tsd-x { margin-left: auto; padding: 0 6px; border: none; background: none; color: var(--muted); font-size: 20px; line-height: 1; cursor: pointer; }
.tsd-x:hover { color: var(--fg); }
.tsd-hint, .tsd-empty { margin: 0; color: var(--muted); font-size: 12px; }
.tsd-title { display: flex; align-items: center; gap: 10px; margin-top: 12px; padding-bottom: 4px; border-bottom: 1px solid var(--border);
  font-size: 11px; font-weight: 600; letter-spacing: 1px; text-transform: uppercase; color: var(--muted); }
.tsd-row { display: flex; align-items: center; gap: 8px; padding: 5px 4px; border-radius: 6px; }
label.tsd-row, .tsd-pick { cursor: pointer; }
label.tsd-row:hover { background: var(--bg); }
.tsd-pick { display: flex; align-items: center; gap: 8px; }
.tsd-name { font-weight: 500; }
.tsd-sub { color: var(--muted); font-size: 12px; }
.tsd-group .tsd-row .tsd-sub { margin-right: auto; }
.tsd-link { padding: 0; border: none; background: none; color: var(--accent); font-size: 12px; cursor: pointer;
  text-transform: none; letter-spacing: 0; font-weight: 400; }
.tsd-link:hover { text-decoration: underline; }
.tsd-link.danger { color: var(--muted); }
.tsd-link.danger:hover { color: #e2555a; }
.tsd-title .tsd-link { margin-left: auto; }
.tsd-members { margin: 0 0 6px 24px; padding-left: 10px; border-left: 2px solid var(--border); }
.tsd-err { margin: 6px 0 0; color: #e2555a; font-size: 12px; }
</style>
