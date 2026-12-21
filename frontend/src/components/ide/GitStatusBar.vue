<script setup lang="ts">
import { computed, ref } from 'vue'
import { useGitJobClock } from '@/composables/useGitJobClock'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { DEVPAD_REMOTE, useProjectBranchStore } from '@/stores/projectBranch'
import { actionDoingText, elapsedText, headLabel } from '@/utils/gitCopy'
import GitRemotesModal from './GitRemotesModal.vue'

// The bar along the IDE's foot: the branch and its changes, as the workspace
// git store last read them, and how it stands against its upstream or, in a
// project's IDE, the project's copy.
defineProps<{
  workspaceId: number
}>()

const emit = defineEmits<{
  (e: 'open-git'): void
}>()

const git = useWorkspaceGitStore()
const projectBranch = useProjectBranchStore()
const status = computed(() => git.status)
const loading = computed(() => git.loading)
const error = computed(() => git.error)
const showRemotes = ref(false)

const stagedCount = computed(() => (status.value?.files ?? []).filter((file) => file.staged).length)
const unstagedCount = computed(() => (status.value?.files ?? []).filter((file) => !file.staged).length)
const changeCount = computed(() => status.value?.files.length ?? 0)

const branchLabel = computed(() => {
  if (error.value) return 'Git unavailable'
  if (!status.value) return loading.value ? 'Loading git...' : 'Git status'
  if (!status.value.isRepo) return 'No git repository'
  if (!status.value.branch) return 'Unknown branch'
  return headLabel(status.value)
})

const changeLabel = computed(() => {
  if (!status.value?.isRepo) return ''
  if (changeCount.value === 0) return 'Clean'

  const parts: string[] = []
  if (stagedCount.value > 0) parts.push(`${stagedCount.value} staged`)
  if (unstagedCount.value > 0) parts.push(`${unstagedCount.value} unstaged`)
  return parts.join(', ')
})

const syncLabel = computed(() => {
  if (!status.value?.isRepo) return ''

  const counts = projectBranch.counts
  // In a project's IDE, until the project's count is in, or when it
  // couldn't be had: git's own would be wrong there.
  if (!counts) return projectBranch.error ? 'Not compared' : 'Comparing…'
  const parts: string[] = []
  const { ahead, behind } = counts
  if (ahead > 0) parts.push(`↑ ${ahead}`)
  if (behind > 0) parts.push(`↓ ${behind}`)
  if (parts.length > 0) return parts.join('  ')
  return status.value.remotes.length > 0 ? 'Synced' : 'No remote'
})

// What the counts are against: in a project's IDE, the project's copy of
// the branch on the devpad remote.
const syncTitle = computed(() => {
  if (projectBranch.error) return projectBranch.error
  const counts = projectBranch.counts
  const branch = projectBranch.branch
  if (!counts || !branch) return 'Open source control sync status'
  return `${counts.ahead} to push to ${DEVPAD_REMOTE}/${branch}, ${counts.behind} to pull from it`
})

const statusTone = computed(() => {
  if (error.value) return 'error'
  if (!status.value?.isRepo) return 'muted'
  return changeCount.value > 0 ? 'warning' : 'success'
})

// Git taking its time, wherever in the IDE the user is: Source Control
// shows each such action, with a way to stop it.
const { now, slow } = useGitJobClock()
const jobLabel = computed(() => {
  const job = slow.value[0]
  if (!job) return ''
  const more = slow.value.length > 1 ? ` and ${slow.value.length - 1} more` : ''
  return `${actionDoingText(job.action)}${more}… ${elapsedText(now.value - job.startedAt)}`
})

function openGitPanel() {
  emit('open-git')
}
</script>

<template>
  <footer id="ide-status-bar" class="git-status-bar" role="contentinfo" aria-label="IDE status bar">
    <button
      type="button"
      class="git-status-item git-status-branch"
      :class="`tone-${statusTone}`"
      :title="error || 'Open source control'"
      @click="openGitPanel"
    >
      <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <circle cx="18" cy="18" r="3" />
        <circle cx="6" cy="6" r="3" />
        <path d="M6 21V9a9 9 0 0 0 9 9" />
      </svg>
      <span class="git-status-label">{{ branchLabel }}</span>
    </button>

    <button
      v-if="status?.isRepo"
      type="button"
      class="git-status-item"
      :class="`tone-${statusTone}`"
      title="Open source control changes"
      @click="openGitPanel"
    >
      <span class="status-dot" aria-hidden="true" />
      <span class="git-status-label">{{ changeLabel }}</span>
    </button>

    <button
      v-if="status?.isRepo"
      type="button"
      class="git-status-item"
      :title="syncTitle"
      @click="openGitPanel"
    >
      <span class="git-status-label">{{ syncLabel }}</span>
    </button>

    <button
      v-if="jobLabel"
      type="button"
      class="git-status-item git-status-job"
      title="Open source control to see it, or stop it"
      @click="openGitPanel"
    >
      <span class="job-spinner" aria-hidden="true" />
      <span class="git-status-label" role="status">{{ jobLabel }}</span>
    </button>

    <span v-if="error" class="git-status-message" role="status">{{ error }}</span>

    <div class="git-status-end">
      <button
        v-if="status?.isRepo"
        type="button"
        class="git-status-item git-status-remotes"
        title="Manage remotes"
        @click="showRemotes = true"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="10" />
          <path d="M2 12h20" />
          <path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z" />
        </svg>
        Remotes
      </button>
    </div>
  </footer>

  <GitRemotesModal
    :show="showRemotes"
    :workspace-id="workspaceId"
    @close="showRemotes = false"
  />
</template>

<style scoped>
.git-status-bar {
  display: flex;
  align-items: center;
  gap: 2px;
  /* Drawn straight on the desk the panels above float on. */
  min-height: 30px;
  padding: 0 var(--space-2);
  color: var(--text-secondary);
  font-family: var(--font-sans);
  font-size: var(--font-size-xs);
  line-height: 1;
  flex-shrink: 0;
  overflow: hidden;
}

.git-status-item {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  min-height: 22px;
  padding: 0 7px;
  border: 0.5px solid transparent;
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  font: inherit;
  font-weight: 500;
  white-space: nowrap;
  transition: color var(--transition-fast), background var(--transition-fast), border-color var(--transition-fast);
}

.git-status-item:hover {
  background: var(--bg-hover);
  border-color: var(--border-subtle);
  color: var(--text-primary);
}

.git-status-branch {
  max-width: 260px;
}

/* These cut what overflows, so their line holds the whole glyph: the bar's
   line-height of 1 is shorter than a g or a y. */
.git-status-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.3;
}

.git-status-message {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  line-height: 1.3;
  color: var(--error);
  font-weight: 500;
}

.git-status-job {
  font-variant-numeric: tabular-nums;
}

.job-spinner {
  width: 9px;
  height: 9px;
  flex-shrink: 0;
  border: 1.5px solid var(--spinner-track);
  border-top-color: currentColor;
  border-radius: 50%;
  animation: spin 0.6s linear infinite;
}

.git-status-end {
  margin-left: auto;
  display: flex;
  align-items: center;
  gap: 2px;
}

.git-status-remotes {
  color: var(--text-tertiary);
}

.status-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: currentColor;
}

.tone-success {
  color: var(--success);
}

.tone-warning {
  color: var(--warning);
}

.tone-error {
  color: var(--error);
}

.tone-muted {
  color: var(--text-tertiary);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. A phone has no desk: the
   bar is a strip under the edge-to-edge panels. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .git-status-bar {
    min-height: 26px;
    background: var(--bg-elevated);
    border-top: 0.5px solid var(--border-subtle);
  }
}
</style>
