<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { projectApi, type UpstreamBranch, type UpstreamStatus } from '@/api/projects'
import { useActiveProjectStore } from '@/stores/activeProject'
import { useToastStore } from '@/stores/toasts'
import { fullTime, timeAgo } from '@/utils/time'
import PipelineStatusIcon from '@/components/pipeline/PipelineStatusIcon.vue'
import { PIPELINE_OUT_OF_DATE, PIPELINE_STATUS, noResultLook, shownOf, staleIn } from '@/components/pipeline/pipelineFormat'
import { shortSha } from '@/components/mergerequest/format'
import ProjectBranchesModal from './ProjectBranchesModal.vue'
import ProjectCard from './ProjectCard.vue'
import type { CardStatus } from './card'

const POLL_INTERVAL_MS = 3000
// The key of the toast that says what a sync or a push here did.
const TOAST_KEY = 'project-branches'

// The project's protected branches and, with an upstream, how each stands
// against it, with a way to sync from it and to push each branch to it.
// Syncing fast-forwards a protected branch the project has not moved past;
// one that diverged is brought in through a merge request.
const store = useActiveProjectStore()
const toasts = useToastStore()

const showBranches = ref(false)

const status = ref<UpstreamStatus | null>(null)
const syncing = ref(false)
// The branch being pushed upstream, if any.
const pushing = ref('')
// Why the upstream couldn't be read or last synced. What a sync or a push
// pressed here did, or couldn't, is said in a toast.
const error = ref('')

let timer: ReturnType<typeof setInterval> | null = null
// Bumped for each load, so a slow response can't overwrite a newer one.
let seq = 0

// Whether the upstream is followed: the project has one and its repo is ready.
const shown = computed(() => !!store.project?.upstreamUrl && store.ready)
const busy = computed(() => syncing.value || !!status.value?.syncing)

const cardStatus = computed<CardStatus>(() => {
  if (!store.project?.upstreamUrl) return { label: 'Local only', tone: 'neutral' }
  if (!shown.value) return { label: '', tone: 'neutral' }
  if (busy.value) return { label: 'Syncing…', tone: 'busy' }
  if (status.value?.error) return { label: 'Sync failed', tone: 'error' }
  const at = status.value?.fetchedAt
  if (!at) return { label: 'Not synced yet', tone: 'neutral' }
  const attention = status.value?.branches.some((b) => branchState(b).tone === 'attention')
  return { label: `Synced ${timeAgo(at)}`, tone: attention ? 'warn' : 'ok' }
})

// Each protected branch, the default first, with how it stands against the
// upstream once that is known.
const rows = computed(() => {
  const byName = new Map((status.value?.branches ?? []).map((b) => [b.branch, b]))
  return store.protectedBranches.map((name, i) => {
    const upstream = byName.get(name)
    const runsPipelines = store.project?.pipelineBranches?.includes(name) ?? false
    return { name, isDefault: i === 0, upstream, state: upstream ? branchState(upstream) : null, runsPipelines, pipeline: pipelineBadge(name) }
  })
})

// A ticked branch's pipeline as the server says it stands: the one of its
// commit and jobs as they are now, or one of them that was cancelled or
// couldn't run, with why, or else its latest, out of date once the server
// could read the branch's pipeline and found it moved on.
function pipelineBadge(name: string) {
  const st = store.pipelineBranchStandings[name]
  const p = shownOf(st)
  if (!st || !p) return null
  const noResult = st.noResult
  if (noResult && p.id === noResult.pipeline.id) return { look: noResultLook(noResult), title: noResult.reason }
  const status = PIPELINE_STATUS[p.status]
  if (st.configured !== null && staleIn(st, p.id)) {
    const why = st.tip !== p.headSha ? 'an older commit' : 'with jobs the branch no longer has'
    return { look: PIPELINE_OUT_OF_DATE, title: `Latest pipeline #${p.id} ${status.label.toLowerCase()} on ${shortSha(p.headSha)}, ${why}` }
  }
  return { look: status, title: `Latest pipeline #${p.id}: ${status.label.toLowerCase()} on ${shortSha(p.headSha)}, ${timeAgo(p.createdAt)}` }
}

type BranchState = { text: string; tone: 'ok' | 'pending' | 'attention' | 'muted'; push: boolean; hint?: string }

// Whether changes land through pull requests, so nothing merges into the
// protected branches and devpad pushes none upstream: they move only by
// syncing.
const landsThroughPullRequests = computed(() => !!store.project?.landsThroughPullRequests)

function branchState(b: UpstreamBranch): BranchState {
  const pushes = !landsThroughPullRequests.value
  if (!b.sha) return { text: 'not in the project', tone: 'muted', push: false }
  if (!b.upstreamSha) {
    return status.value?.fetchedAt
      ? { text: 'not on the upstream', tone: 'pending', push: pushes }
      : { text: 'not synced', tone: 'muted', push: pushes }
  }
  if (b.ahead > 0 && b.behind > 0) {
    return {
      text: `diverged: ${b.ahead} here, ${b.behind} upstream`,
      tone: 'attention',
      push: false,
      hint: pushes
        ? `Merge origin/${b.branch} into a branch in the workspace and open a merge request into ${b.branch}.`
        : `It has commits merged in devpad before changes landed through pull requests, so a sync can't fast-forward it.`,
    }
  }
  if (b.ahead > 0 && !pushes) {
    return {
      text: `${b.ahead} not on the upstream`,
      tone: 'attention',
      push: false,
      hint: 'Merged in devpad before changes landed through pull requests. Devpad doesn\'t push it, so these commits reach the upstream only in a pull request.',
    }
  }
  if (b.ahead > 0) return { text: `${b.ahead} to push`, tone: 'pending', push: true }
  if (b.behind > 0) return { text: `${b.behind} behind; sync to fast-forward`, tone: 'pending', push: false }
  return { text: b.fastForwarded ? 'fast-forwarded' : 'in step', tone: 'ok', push: false }
}

async function load() {
  const id = store.projectId
  if (id === null || !shown.value) return
  const mine = ++seq
  try {
    const res = await projectApi.upstreamStatus(id)
    if (mine !== seq) return
    status.value = res
    error.value = res.error ? `Last sync failed: ${res.error}` : ''
  } catch (e) {
    if (mine !== seq) return
    error.value = e instanceof Error ? e.message : 'Failed to load the upstream'
  }
}

async function sync() {
  const id = store.projectId
  if (id === null) return
  syncing.value = true
  error.value = ''
  toasts.dismissKey(TOAST_KEY)
  try {
    const res = await projectApi.syncUpstream(id)
    seq++
    status.value = res
    const moved = res.branches.filter((b) => b.fastForwarded).map((b) => b.branch)
    if (moved.length) toasts.show({ tone: 'success', text: `Fast-forwarded ${moved.join(', ')} from the upstream.`, key: TOAST_KEY })
  } catch (e) {
    toasts.show({ tone: 'error', text: e instanceof Error ? e.message : 'Sync failed', key: TOAST_KEY })
    // The card says how the upstream stands now, such as that its last sync
    // failed.
    void load()
  } finally {
    syncing.value = false
  }
}

async function push(branch: string) {
  const id = store.projectId
  if (id === null) return
  pushing.value = branch
  toasts.dismissKey(TOAST_KEY)
  try {
    const res = await projectApi.push(id, branch)
    toasts.show({ tone: 'success', text: `Pushed ${res.branch} (${res.sha.slice(0, 8)}) upstream.`, key: TOAST_KEY })
    await load()
  } catch (e) {
    toasts.show({ tone: 'error', text: e instanceof Error ? e.message : 'Push failed', key: TOAST_KEY })
  } finally {
    pushing.value = ''
  }
}

function syncTimer() {
  const polling = !!status.value?.syncing
  if (polling && timer === null) {
    timer = setInterval(() => {
      if (document.visibilityState === 'visible') void load()
    }, POLL_INTERVAL_MS)
  } else if (!polling && timer !== null) {
    clearInterval(timer)
    timer = null
  }
}

watch(() => status.value?.syncing, syncTimer)
watch(
  () => [store.projectId, shown.value, store.project?.upstreamUrl, store.protectedBranches.join(',')],
  () => {
    status.value = null
    error.value = ''
    void load()
  },
)

onMounted(() => void load())
onUnmounted(() => {
  if (timer !== null) clearInterval(timer)
})
</script>

<template>
  <ProjectCard
    title="Protected branches"
    doc="protectedBranches"
    doc-label="Protected branches"
    :status="cardStatus.label"
    :tone="cardStatus.tone"
  >
    <template #icon>
      <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
        <line x1="6" x2="6" y1="3" y2="15" />
        <circle cx="18" cy="6" r="3" />
        <circle cx="6" cy="18" r="3" />
        <path d="M18 9a9 9 0 0 1-9 9" />
      </svg>
    </template>

    <p v-if="landsThroughPullRequests" class="card-lead">
      These are the branches merge requests target, and change only when devpad syncs them from the upstream: changes land through pull requests,
      so nothing merges into them in devpad.
    </p>
    <p v-else class="card-lead">
      These change only through merge requests, and are the branches merge requests target{{ store.project?.upstreamUrl ? ' and devpad pushes upstream' : '' }}.
    </p>

    <ul class="branch-list">
      <li v-for="row in rows" :key="row.name" class="branch-item">
        <div class="branch-row">
          <svg class="branch-lock" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect width="18" height="11" x="3" y="11" rx="2" ry="2" />
            <path d="M7 11V7a5 5 0 0 1 10 0v4" />
          </svg>
          <span class="mono branch-name" :title="row.name">{{ row.name }}</span>
          <span v-if="row.isDefault" class="branch-tag">default</span>
          <span
            v-if="row.runsPipelines"
            class="branch-pipeline"
            :title="row.pipeline ? row.pipeline.title : 'No pipeline has run on this branch yet'"
          >
            <PipelineStatusIcon v-if="row.pipeline" :look="row.pipeline.look" :size="16" :title="row.pipeline.title" />
            <span class="branch-pipeline-text">{{ row.pipeline ? row.pipeline.look.label : 'no pipeline yet' }}</span>
          </span>
          <span v-if="row.state" class="branch-state" :class="`state-${row.state.tone}`">{{ row.state.text }}</span>
          <button
            v-if="row.state?.push"
            class="btn btn-secondary btn-sm branch-push"
            :disabled="!!pushing || busy"
            :title="`Push ${row.name} to the upstream`"
            @click="push(row.name)"
          >
            {{ pushing === row.name ? 'Pushing…' : 'Push' }}
          </button>
        </div>
        <p v-if="row.state?.hint" class="card-note branch-hint">{{ row.state.hint }}</p>
      </li>
    </ul>

    <template v-if="store.project?.upstreamUrl">
      <p class="card-note">
        Upstream <span class="mono" :title="fullTime(status?.fetchedAt)">{{ store.project.upstreamUrl }}</span>.
        In the workspace, <code>git fetch origin</code> syncs too, and the upstream's branches show as <code>origin/&lt;branch&gt;</code>.
      </p>
    </template>
    <p v-else class="card-note">The project has no upstream: its branches live only in devpad. You can add one in the project's settings.</p>

    <p v-if="error" class="notice notice-error card-message">{{ error }}</p>

    <template #actions>
      <button v-if="store.ready" class="btn btn-secondary btn-sm" @click="showBranches = true">Manage branches</button>
      <button
        v-if="shown"
        class="btn btn-secondary btn-sm"
        :disabled="busy"
        title="Fetch the upstream and fast-forward the protected branches"
        @click="sync"
      >
        {{ busy ? 'Syncing…' : 'Sync from upstream' }}
      </button>
    </template>

    <ProjectBranchesModal :show="showBranches" @close="showBranches = false" />
  </ProjectCard>
</template>

<style scoped src="./shared.css"></style>
<style scoped src="./card.css"></style>
<style scoped>
.branch-list {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
  border: 0.5px solid var(--border-hairline);
  border-radius: var(--radius-md);
  overflow: hidden;
}

.branch-item + .branch-item {
  border-top: 0.5px solid var(--border-hairline);
}

.branch-item {
  padding: var(--space-2) var(--space-3);
}

.branch-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 26px;
}

.branch-lock {
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.branch-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-primary);
  font-size: var(--font-size-xs);
}

.branch-tag {
  flex-shrink: 0;
  padding: 0 6px;
  border-radius: var(--radius-sm);
  background: var(--accent-glow);
  color: var(--accent);
  font-size: var(--font-size-2xs);
  font-weight: 500;
}

.branch-pipeline {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  flex-shrink: 0;
  font-size: var(--font-size-2xs);
  color: var(--text-tertiary);
}

.branch-state {
  flex: 1;
  min-width: 0;
  text-align: right;
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.branch-push {
  flex-shrink: 0;
}

.state-ok {
  color: var(--success);
}

.state-pending {
  color: var(--warning);
}

.state-attention {
  color: var(--error);
}

.state-muted {
  color: var(--text-tertiary);
}

.branch-hint {
  margin: var(--space-1) 0 0 20px;
}
</style>
