<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { forgesApi, type ForgeAccess, type ProjectForge } from '@/api/forges'
import { projectApi } from '@/api/projects'
import ConfirmModal from '@/components/ConfirmModal.vue'
import DocLink from '@/components/DocLink.vue'
import { useActiveProjectStore } from '@/stores/activeProject'
import { useToastStore } from '@/stores/toasts'
import ProjectCard from './ProjectCard.vue'
import type { CardStatus } from './card'

// The project's upstream as its forge has it: the repository, whether it is
// a fork and of what, and what your account may do there, with your fork of
// it, which pull requests push their branches to, and whether changes land
// on it through pull requests. Devpad's server reads it with your token for
// the forge, from Settings > Forges.
const store = useActiveProjectStore()
const toasts = useToastStore()
const TOAST_KEY = 'project-fork'
const LANDS_TOAST_KEY = 'project-contribution'

const forge = ref<ProjectForge | null>(null)
const loading = ref(false)
// Why the server couldn't be asked. How the forge answered is in forge.
const error = ref('')
// Bumped for each load, so a slow response can't overwrite a newer one.
let seq = 0

const ACCESS: Record<ForgeAccess, { label: string; tone: CardStatus['tone']; text: string }> = {
  admin: { label: 'Maintainer', tone: 'ok', text: 'You maintain it, and can push to it.' },
  write: { label: 'Can push', tone: 'ok', text: 'You can push to it.' },
  read: { label: 'Read only', tone: 'neutral', text: 'You can read it but not push to it.' },
  none: { label: 'No access', tone: 'warn', text: 'Your account has no access to its code.' },
}

const forgeName = computed(() => forge.value?.label || forge.value?.host || 'the forge')

const cardStatus = computed<CardStatus>(() => {
  const f = forge.value
  if (!f) return loading.value ? { label: 'Loading…', tone: 'busy' } : { label: '', tone: 'neutral' }
  switch (f.status) {
    case 'ok': {
      const access = ACCESS[f.repo?.access ?? 'read']
      return { label: access.label, tone: access.tone }
    }
    case 'not_connected': return { label: 'Not connected', tone: 'warn' }
    case 'token_unreadable': return { label: 'Enter token again', tone: 'warn' }
    case 'token_rejected': return { label: 'Token rejected', tone: 'error' }
    case 'not_found': return { label: 'Not found', tone: 'error' }
    case 'rate_limited': return { label: 'Rate limited', tone: 'warn' }
    case 'unavailable': return { label: 'Unreachable', tone: 'error' }
    case 'unsupported_host': return { label: 'Not supported', tone: 'neutral' }
    default: return { label: 'Not on a forge', tone: 'neutral' }
  }
})

const retryTime = computed(() => {
  const at = forge.value?.retryAt
  return at ? new Date(at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : ''
})

// Whether what's wrong is put right under Settings > Forges.
const fixInSettings = computed(() => {
  const s = forge.value?.status
  return s === 'not_connected' || s === 'token_unreadable' || s === 'token_rejected' || s === 'not_found'
})

// Whether you can push to the upstream itself, so pull requests need no
// fork.
const canPushUpstream = computed(() => {
  const access = forge.value?.repo?.access
  return access === 'write' || access === 'admin'
})

// The upstream as the card names it: as its forge does once read, else as
// its URL has it.
const upstreamPath = computed(() => forge.value?.repo?.path || forge.value?.path || 'the upstream')

// Changes land through pull requests: the project's setting, which the card
// offers once it has read the upstream from its forge, and always while it
// is on, so it can be turned off. It's suggested where you can't push to
// the upstream, whose branches then get your changes only as pull requests.
const landsOn = computed(() => !!store.project?.landsThroughPullRequests)
const landsBusy = ref(false)
const showLands = computed(() => landsOn.value || forge.value?.status === 'ok')
const suggestLands = computed(() => !landsOn.value && forge.value?.status === 'ok' && !canPushUpstream.value)

async function setLands(e: Event) {
  const input = e.target as HTMLInputElement
  const id = store.projectId
  if (id === null || landsBusy.value) {
    input.checked = landsOn.value
    return
  }
  const on = input.checked
  // Turning it on stops merging into these automatically.
  const dropped = on ? [...(store.project?.autoMergeBranches ?? [])] : []
  landsBusy.value = true
  try {
    const res = await projectApi.setLandsThroughPullRequests(id, on)
    store.setProject(res.project)
    let text = on ? 'Merge requests now end in pull requests, and nothing merges in devpad' : 'Merge requests merge in devpad again'
    if (dropped.length) text += `; ${dropped.join(', ')} no longer ${dropped.length === 1 ? 'merges' : 'merge'} automatically`
    toasts.show({ tone: 'success', text, key: LANDS_TOAST_KEY })
  } catch (err) {
    input.checked = landsOn.value
    toasts.show({ tone: 'error', text: err instanceof Error && err.message ? err.message : 'Failed to change the setting', key: LANDS_TOAST_KEY })
  } finally {
    landsBusy.value = false
  }
}

// The upstream is a fork you can push to, of a repository you can see: the
// project can contribute to that repository instead, through this fork.
const parentOfFork = computed(() => {
  const repo = forge.value?.status === 'ok' ? forge.value.repo : undefined
  return repo?.fork && repo.parent && canPushUpstream.value ? repo.parent : ''
})
const askUseParent = ref(false)
const parentBusy = ref(false)

async function useParent() {
  const id = store.projectId
  const parent = parentOfFork.value
  if (id === null || parentBusy.value || !parent) return
  parentBusy.value = true
  try {
    const res = await forgesApi.useParent(id)
    settle(res.forge)
    toasts.show({ tone: 'success', text: `The project now contributes to ${parent} through your fork ${res.forge.fork?.path ?? ''}, and is syncing from it`, key: TOAST_KEY })
  } catch (e) {
    toasts.show({ tone: 'error', text: e instanceof Error && e.message ? e.message : `Failed to contribute to ${parent}`, key: TOAST_KEY })
  } finally {
    parentBusy.value = false
    askUseParent.value = false
  }
}

// The fork being entered, while the form is open, and why saving it failed.
const forkEditing = ref(false)
const forkInput = ref('')
const forkError = ref('')
const forkBusy = ref(false)

function editFork() {
  forkInput.value = forge.value?.fork?.path ?? ''
  forkError.value = ''
  forkEditing.value = true
}

function cancelFork() {
  forkEditing.value = false
  forkError.value = ''
}

// Takes the project's forge repository as an action left it, and the
// project, which keeps the fork.
function settle(next: ProjectForge) {
  seq++
  loading.value = false
  error.value = ''
  forge.value = next
  void store.refresh()
}

async function saveFork() {
  const id = store.projectId
  if (id === null || forkBusy.value) return
  forkBusy.value = true
  forkError.value = ''
  try {
    const res = await forgesApi.setFork(id, forkInput.value.trim())
    settle(res.forge)
    forkEditing.value = false
  } catch (e) {
    forkError.value = e instanceof Error && e.message ? e.message : 'Failed to set the fork'
  } finally {
    forkBusy.value = false
  }
}

async function removeFork() {
  const id = store.projectId
  const path = forge.value?.fork?.path
  if (id === null || forkBusy.value || !path) return
  forkBusy.value = true
  try {
    const res = await forgesApi.setFork(id, '')
    settle(res.forge)
    toasts.show({ tone: 'success', text: `The project no longer uses ${path} for pull requests`, key: TOAST_KEY })
  } catch (e) {
    toasts.show({ tone: 'error', text: e instanceof Error && e.message ? e.message : 'Failed to remove the fork', key: TOAST_KEY })
  } finally {
    forkBusy.value = false
  }
}

async function createFork() {
  const id = store.projectId
  if (id === null || forkBusy.value) return
  forkBusy.value = true
  try {
    const res = await forgesApi.createFork(id)
    settle(res.forge)
    forkEditing.value = false
    const path = res.forge.fork?.path
    toasts.show({ tone: 'success', text: path ? `Pull requests now push to your fork ${path}` : 'Forked the upstream', key: TOAST_KEY })
  } catch (e) {
    toasts.show({ tone: 'error', text: e instanceof Error && e.message ? e.message : 'Failed to fork the upstream', key: TOAST_KEY })
  } finally {
    forkBusy.value = false
  }
}

async function load() {
  const id = store.projectId
  if (id === null || !store.project?.upstreamUrl) {
    forge.value = null
    return
  }
  const mine = ++seq
  loading.value = true
  error.value = ''
  try {
    const res = await forgesApi.projectRepo(id)
    if (mine !== seq) return
    forge.value = res.forge
  } catch (e) {
    if (mine !== seq) return
    forge.value = null
    error.value = e instanceof Error && e.message ? e.message : 'Failed to read the forge repository'
  } finally {
    if (mine === seq) loading.value = false
  }
}

// Two sources, compared one by one: a getter returning an array would be a
// new array each time, and reload whenever the store replaces the project,
// as it does on each poll while the project is being created.
watch(
  [() => store.projectId, () => store.project?.upstreamUrl],
  () => {
    forge.value = null
    forkEditing.value = false
    void load()
  },
)

onMounted(() => void load())
</script>

<template>
  <ProjectCard
    v-if="store.project?.upstreamUrl"
    title="Forge repository"
    doc="projectForge"
    doc-label="The project's forge repository"
    :status="cardStatus.label"
    :tone="cardStatus.tone"
  >
    <template #icon>
      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <path d="M4 19.5v-15A2.5 2.5 0 0 1 6.5 2H20v20H6.5a2.5 2.5 0 0 1 0-5H20" />
        <path d="M8 7h8" />
      </svg>
    </template>

    <template v-if="forge?.status === 'ok' && forge.repo">
      <div class="forge-repo">
        <a class="mono forge-link" :href="forge.repo.url" target="_blank" rel="noopener noreferrer">{{ forge.repo.path }}</a>
        <span class="forge-tag">{{ forge.repo.visibility }}</span>
        <span class="card-note">on {{ forgeName }}</span>
      </div>
      <p v-if="forge.repo.fork" class="card-lead">
        A fork of
        <a v-if="forge.repo.parent" class="mono forge-link" :href="forge.repo.parentUrl" target="_blank" rel="noopener noreferrer">{{ forge.repo.parent }}</a>
        <template v-else>a repository your token can't see</template>.
      </p>
      <p v-else class="card-lead">Not a fork.</p>
      <div v-if="parentOfFork" class="forge-parent">
        <p class="card-lead">
          You can push to this fork. To contribute to {{ parentOfFork }}, make it the upstream, with this fork as the project's fork.
          <DocLink topic="contributeFromFork" label="Contributing from your fork" />
        </p>
        <button class="btn btn-secondary btn-sm" :disabled="parentBusy" @click="askUseParent = true">Contribute to {{ parentOfFork }}</button>
      </div>
      <p class="card-lead">
        {{ ACCESS[forge.repo.access].text }}
        <template v-if="forge.repo.defaultBranch">
          Its default branch is <span class="mono">{{ forge.repo.defaultBranch }}</span>.
        </template>
      </p>
      <p class="card-note">Read with your {{ forgeName }} account <span class="mono">{{ forge.login }}</span>.</p>

      <div class="forge-fork">
        <div class="fork-head">
          <span class="card-label">Fork</span>
          <DocLink topic="projectFork" label="Your fork" />
        </div>
        <form v-if="forkEditing" class="fork-form" @submit.prevent="saveFork">
          <input
            v-model="forkInput"
            class="form-input form-mono"
            type="text"
            autocomplete="off"
            spellcheck="false"
            aria-label="Your fork"
            :placeholder="`${forge.login || 'you'}/${forge.repo.path.split('/').pop()}`"
            :disabled="forkBusy"
          />
          <button type="submit" class="btn btn-primary btn-sm" :disabled="forkBusy || !forkInput.trim()">{{ forkBusy ? 'Checking…' : 'Save' }}</button>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="forkBusy" @click="cancelFork">Cancel</button>
          <p class="form-hint fork-hint">Its path or URL on {{ forgeName }}. Devpad checks it's a fork of {{ forge.repo.path }} you can push to.</p>
          <p v-if="forkError" class="form-error fork-hint">{{ forkError }}</p>
        </form>
        <template v-else-if="forge.fork">
          <p class="card-lead">
            Pull requests push their branches to
            <a class="mono forge-link" :href="forge.fork.url" target="_blank" rel="noopener noreferrer">{{ forge.fork.path }}</a>.
          </p>
          <p v-if="forge.fork.problem" class="card-note card-warn">Devpad can't push there: {{ forge.fork.problem }}.</p>
          <div class="fork-actions">
            <button class="btn btn-secondary btn-sm" :disabled="forkBusy" @click="editFork">Change</button>
            <button class="btn btn-secondary btn-sm" :disabled="forkBusy" @click="removeFork">Remove</button>
          </div>
        </template>
        <template v-else>
          <p v-if="canPushUpstream" class="card-lead">None. Pull requests push their branches to the upstream itself, which you can push to.</p>
          <p v-else class="card-lead">You can't push to the upstream, so pull requests need your fork of it.</p>
          <div class="fork-actions">
            <button class="btn btn-sm" :class="canPushUpstream ? 'btn-secondary' : 'btn-primary'" :disabled="forkBusy" @click="createFork">
              {{ forkBusy ? 'Forking…' : 'Create fork' }}
            </button>
            <button class="btn btn-secondary btn-sm" :disabled="forkBusy" @click="editFork">Use a fork you have</button>
          </div>
        </template>
      </div>
    </template>

    <template v-else-if="forge">
      <p v-if="forge.path" class="card-lead">
        The upstream is <span class="mono">{{ forge.path }}</span> on <span class="mono">{{ forge.host }}</span>.
      </p>
      <p v-if="forge.status === 'not_connected'" class="card-note">
        Connect your {{ forgeName }} account under Settings &gt; Forges for devpad to read it.
      </p>
      <p v-else-if="forge.status === 'token_unreadable'" class="card-note card-warn">
        Your {{ forgeName }} token can no longer be read, as happens when the server's encryption key changes. Enter it again under Settings &gt; Forges.
      </p>
      <p v-else-if="forge.status === 'token_rejected'" class="card-note card-error">
        {{ forgeName }} rejected your token: it may have expired or been revoked. Replace it under Settings &gt; Forges.
      </p>
      <p v-else-if="forge.status === 'not_found'" class="card-note card-error">
        {{ forgeName }} has no such repository that your account <span class="mono">{{ forge.login }}</span> can see. If it's private, your token
        may need access to private repositories.
      </p>
      <p v-else-if="forge.status === 'rate_limited'" class="card-note card-warn">
        {{ forgeName }} is refusing devpad's calls for its rate limit until {{ retryTime }}.
      </p>
      <p v-else-if="forge.status === 'unavailable'" class="card-note card-error">
        Couldn't read it from {{ forgeName }}: {{ forge.message }}
      </p>
      <p v-else-if="forge.status === 'unsupported_host'" class="card-note">
        Devpad works with the forges on github.com and gitlab.com, so it doesn't read repositories on {{ forge.host }}.
      </p>
      <p v-else-if="forge.status === 'unrecognized'" class="card-note">
        The upstream URL doesn't name a repository on a forge, so there's nothing for devpad to read.
      </p>
    </template>

    <div v-if="showLands" class="forge-section">
      <div class="fork-head">
        <span class="card-label">Changes land through pull requests</span>
        <DocLink topic="contributionProjects" label="Contribution projects" />
        <span v-if="suggestLands" class="forge-tag">Suggested</span>
        <label class="switch">
          <input
            type="checkbox"
            role="switch"
            aria-label="Changes land through pull requests"
            :checked="landsOn"
            :disabled="landsBusy"
            @change="setLands"
          />
          <span class="switch-track" aria-hidden="true" />
        </label>
      </div>
      <p v-if="landsOn" class="card-lead">
        Nothing merges into the protected branches in devpad: each merge request ends in a pull request on {{ upstreamPath }}, which its maintainers
        merge. The protected branches move only when devpad syncs them from it, as it does before a task starts.
      </p>
      <p v-else-if="suggestLands" class="card-lead">
        You can't push to {{ upstreamPath }}, so your changes reach it only as pull requests. Turn this on so that merge requests end in them,
        rather than merging into branches {{ upstreamPath }} never gets.
      </p>
      <p v-else class="card-note">Off: merge requests merge into the protected branches in devpad, which you push upstream.</p>
    </div>

    <p v-if="error" class="notice notice-error card-message">{{ error }}</p>

    <template #actions>
      <RouterLink v-if="fixInSettings" class="btn btn-secondary btn-sm" :to="{ name: 'settings-forges' }">Settings &gt; Forges</RouterLink>
      <button class="btn btn-secondary btn-sm" :disabled="loading" @click="load">{{ loading ? 'Reading…' : 'Refresh' }}</button>
    </template>
  </ProjectCard>

  <ConfirmModal
    :show="askUseParent"
    :title="`Contribute to ${parentOfFork}`"
    :message="`Make ${parentOfFork} the project's upstream, and ${upstreamPath}, your fork, the project's fork, which pull requests push their branches to? Devpad forgets what it synced from ${upstreamPath} and syncs from ${parentOfFork}. The protected branches stay where they are until a sync fast-forwards them; one with commits ${parentOfFork} lacks shows as diverged.`"
    confirm-label="Contribute"
    :loading="parentBusy"
    @confirm="useParent"
    @cancel="askUseParent = false"
  />
</template>

<style scoped src="./shared.css"></style>
<style scoped src="./card.css"></style>
<style scoped>
.forge-repo {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-2);
}

.forge-link {
  color: var(--accent);
  text-decoration: none;
  overflow-wrap: anywhere;
}

.forge-link:hover {
  text-decoration: underline;
}

.forge-repo .forge-link {
  font-size: var(--font-size-sm);
  font-weight: 500;
}

.forge-fork,
.forge-section {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  margin-top: var(--space-2);
  padding-top: var(--space-3);
  border-top: 0.5px solid var(--border-hairline);
}

.forge-parent {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-2);
}

/* The setting's switch, at the end of its heading. */
.switch {
  position: relative;
  display: inline-flex;
  margin-left: auto;
  cursor: pointer;
}

.switch input {
  position: absolute;
  opacity: 0;
  width: 0;
  height: 0;
}

.switch-track {
  position: relative;
  flex-shrink: 0;
  width: 34px;
  height: 20px;
  background: var(--bg-raised);
  border: 0.5px solid var(--border-subtle);
  border-radius: 10px;
  transition:
    background var(--transition-fast),
    border-color var(--transition-fast);
}

.switch-track::after {
  content: '';
  position: absolute;
  top: 2.5px;
  left: 2.5px;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: var(--text-tertiary);
  transition:
    transform var(--transition-fast),
    background var(--transition-fast);
}

.switch input:checked + .switch-track {
  background: var(--success-bg);
  border-color: var(--success-border);
}

.switch input:checked + .switch-track::after {
  transform: translateX(14px);
  background: var(--success);
}

.switch input:focus-visible + .switch-track {
  box-shadow:
    0 0 0 3px var(--accent-glow),
    0 0 0 1px var(--accent-border);
}

.switch input:disabled + .switch-track {
  opacity: 0.6;
}

.fork-head {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.fork-form {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.fork-form .form-input {
  flex: 1 1 14rem;
  min-width: 0;
}

.fork-hint {
  flex-basis: 100%;
  margin: 0;
}

.fork-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.forge-tag {
  padding: 0 6px;
  border-radius: var(--radius-sm);
  background: var(--bg-neutral);
  border: 0.5px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: var(--font-size-2xs);
  font-weight: 500;
}
</style>
