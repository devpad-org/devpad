<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { forgesApi, type ForgeAccess, type ProjectForge } from '@/api/forges'
import { useActiveProjectStore } from '@/stores/activeProject'
import ProjectCard from './ProjectCard.vue'
import type { CardStatus } from './card'

// The project's upstream as its forge has it: the repository, whether it is
// a fork and of what, and what your account may do there. Devpad's server
// reads it with your token for the forge, from Settings > Forges.
const store = useActiveProjectStore()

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
      <p class="card-lead">
        {{ ACCESS[forge.repo.access].text }}
        <template v-if="forge.repo.defaultBranch">
          Its default branch is <span class="mono">{{ forge.repo.defaultBranch }}</span>.
        </template>
      </p>
      <p class="card-note">Read with your {{ forgeName }} account <span class="mono">{{ forge.login }}</span>.</p>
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

    <p v-if="error" class="notice notice-error card-message">{{ error }}</p>

    <template #actions>
      <RouterLink v-if="fixInSettings" class="btn btn-secondary btn-sm" :to="{ name: 'settings-forges' }">Settings &gt; Forges</RouterLink>
      <button class="btn btn-secondary btn-sm" :disabled="loading" @click="load">{{ loading ? 'Reading…' : 'Refresh' }}</button>
    </template>
  </ProjectCard>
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
