<script setup lang="ts">
import { computed, inject, ref } from 'vue'
import type { GitAction, GitOperation } from '@/api/git'
import ConfirmModal from '@/components/ConfirmModal.vue'
import DocLink from '@/components/DocLink.vue'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { GIT_REASON_TEXT, operationTitle, operationWaitsText, rebaseCommit } from '@/utils/gitCopy'
import type { GitWords } from '@/utils/gitResult'
import { confirmDiscardKey } from './ideShell'

// A rebase, merge, cherry-pick or revert that stopped part-way, shown in
// Source Control in place of the branch's card until it is finished or
// aborted: what it waits for, and the steps that move it on. A rebase goes
// on with Continue, which commits what's staged but where it must be
// committed first; a merge ends with a commit from the box below; a
// cherry-pick or revert was started in a terminal and ends there. Its steps
// run through the workspace git store, which says what each is blocked by.
const props = defineProps<{
  operation: GitOperation
  // The checked-out branch, which a merge is into.
  branch: string
  // How many files still conflict.
  conflicts: number
}>()

type Step = Extract<GitAction, 'rebase-continue' | 'rebase-skip' | 'rebase-abort' | 'merge-abort'>

const git = useWorkspaceGitStore()
const confirmDiscard = inject(confirmDiscardKey, () => Promise.resolve(true))
// The step waiting for the user to confirm it.
const confirming = ref<Exclude<Step, 'rebase-continue'> | null>(null)

const branchName = computed(() => {
  const name = props.operation.kind === 'rebase' ? props.operation.branch : props.branch
  return name && name !== 'HEAD' ? name : 'the branch'
})
const title = computed(() => operationTitle(props.operation, props.branch))
// Git at work in a terminal or another window, which the steps wait for.
const busy = computed(() => (git.runs.length === 0 ? git.status?.busy : null))
const detail = computed(() =>
  busy.value
    ? GIT_REASON_TEXT.busy({ busy: busy.value })
    : operationWaitsText(props.operation, props.conflicts, git.whyBlocked('rebase-continue')),
)

const CONFIRM: Record<Exclude<Step, 'rebase-continue'>, { title: string; label: string; message: () => string }> = {
  'rebase-skip': {
    title: 'Skip this commit',
    label: 'Skip commit',
    message: () => `Leave ${rebaseCommit(props.operation)} out of ${branchName.value}? Its changes are dropped, along with anything you've changed since the rebase stopped.`,
  },
  'rebase-abort': {
    title: 'Abort the rebase',
    label: 'Abort rebase',
    message: () => `Stop rebasing ${branchName.value}? It goes back to how it was before the rebase, and the conflicts you've resolved and your other uncommitted changes are lost.`,
  },
  'merge-abort': {
    title: 'Abort the merge',
    label: 'Abort merge',
    message: () => "Your branch goes back to how it was before the merge, and the conflicts you've resolved so far are lost.",
  },
}
const confirmation = computed(() => (confirming.value ? CONFIRM[confirming.value] : null))

function wordsFor(step: Step): GitWords {
  switch (step) {
    case 'rebase-continue':
      return { done: `Rebased ${branchName.value}`, failed: "Couldn't continue the rebase" }
    case 'rebase-skip':
      return { done: `Rebased ${branchName.value}`, failed: "Couldn't skip the commit" }
    case 'rebase-abort':
      return { done: `Rebase aborted. ${branchName.value} is back where it was.`, failed: "Couldn't abort the rebase" }
    case 'merge-abort':
      return { done: 'Merge aborted', failed: "Couldn't abort the merge" }
  }
}

const DISCARD_WARNING: Record<Step, string> = {
  'rebase-continue': 'Continuing the rebase reloads your open files from disk, so their unsaved changes will be lost.',
  'rebase-skip': 'Skipping the commit reloads your open files from disk, so their unsaved changes will be lost.',
  'rebase-abort': 'Aborting the rebase reloads your open files from disk, so their unsaved changes will be lost.',
  'merge-abort': 'Aborting the merge reloads your open files from disk, so their unsaved changes will be lost.',
}

// A step the repo's state blocks is refused before anything is asked.
async function run(step: Step) {
  confirming.value = null
  const words = wordsFor(step)
  const workspace = git.workspaceId
  if (!git.whyNot(step) && !(await confirmDiscard(DISCARD_WARNING[step]))) return
  // The IDE has moved to another workspace meanwhile.
  if (git.workspaceId !== workspace) return
  await git.run(step, {}, words)
}
</script>

<template>
  <section class="op-card" :aria-label="title">
    <div class="op-state">
      <span class="op-icon" aria-hidden="true">
        <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="18" cy="18" r="3" /><circle cx="6" cy="6" r="3" /><path d="M6 21V9a9 9 0 0 0 9 9" />
        </svg>
      </span>
      <div class="op-text" role="status">
        <span class="op-title">
          {{ title }}
          <DocLink
            v-if="operation.kind === 'rebase'"
            topic="updatingBranches"
            label="Updating a branch"
          />
          <DocLink v-else topic="conflicts" label="Conflicts" />
        </span>
        <span class="op-detail">{{ detail }}</span>
      </div>
    </div>
    <div v-if="operation.kind === 'rebase'" class="op-actions">
      <button
        type="button"
        class="op-btn"
        :disabled="!git.can('rebase-abort')"
        :title="git.whyNot('rebase-abort') || 'Put the branch back as it was before the rebase'"
        @click="confirming = 'rebase-abort'"
      >
        <span v-if="git.running('rebase-abort')" class="spinner" />
        Abort
      </button>
      <button
        type="button"
        class="op-btn"
        :disabled="!git.can('rebase-skip')"
        :title="git.whyNot('rebase-skip') || `Leave ${rebaseCommit(operation)} out and go on`"
        @click="confirming = 'rebase-skip'"
      >
        <span v-if="git.running('rebase-skip')" class="spinner" />
        Skip commit
      </button>
      <button
        type="button"
        class="op-btn op-btn--primary"
        :disabled="!git.can('rebase-continue')"
        :title="git.whyNot('rebase-continue') || (operation.paused ? 'Go on with the rebase' : `Commit ${rebaseCommit(operation)} as it stands and go on`)"
        @click="run('rebase-continue')"
      >
        <span v-if="git.running('rebase-continue')" class="spinner" />
        Continue
      </button>
    </div>
    <div v-else-if="operation.kind === 'merge'" class="op-actions">
      <button
        type="button"
        class="op-btn"
        :disabled="!git.can('merge-abort')"
        :title="git.whyNot('merge-abort') || 'Put the branch back as it was before the merge'"
        @click="confirming = 'merge-abort'"
      >
        <span v-if="git.running('merge-abort')" class="spinner" />
        Abort merge
      </button>
    </div>

    <ConfirmModal
      :show="confirmation !== null"
      :title="confirmation?.title ?? ''"
      :message="confirmation?.message() ?? ''"
      :confirm-label="confirmation?.label"
      variant="danger"
      @confirm="confirming && run(confirming)"
      @cancel="confirming = null"
    />
  </section>
</template>

<style scoped>
.op-card {
  border: 0.5px solid var(--attention-border);
  border-radius: var(--radius-md);
  background: var(--bg-elevated);
  overflow: hidden;
}

.op-state {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: var(--space-2) var(--space-2) var(--space-2) 10px;
}

.op-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--attention-bg);
  color: var(--attention);
}

.op-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
}

.op-title {
  font-size: 0.76rem;
  font-weight: 500;
  color: var(--text-primary);
  overflow-wrap: anywhere;
}

.op-detail {
  font-size: 0.68rem;
  line-height: 1.35;
  color: var(--text-tertiary);
  overflow-wrap: anywhere;
}

.op-actions {
  display: flex;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-1);
  padding: 6px var(--space-2);
  border-top: 0.5px solid var(--border-hairline);
}

.op-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 10px;
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  font-size: 0.72rem;
  white-space: nowrap;
  transition: color var(--transition-fast), background var(--transition-fast);
}

.op-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.op-btn--primary {
  background: var(--accent);
  color: var(--text-on-accent);
  font-weight: 600;
}

.op-btn--primary:hover:not(:disabled) {
  background: color-mix(in srgb, var(--accent) 85%, var(--fill-hover-mix));
  color: var(--text-on-accent);
}

.op-btn:disabled {
  opacity: 0.5;
  cursor: default;
}

.spinner {
  width: 10px;
  height: 10px;
  border: 1.5px solid var(--spinner-track);
  border-top-color: currentColor;
  border-radius: 50%;
  animation: spin 0.6s linear infinite;
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: touch-sized controls. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .op-title {
    font-size: 0.85rem;
  }

  .op-detail {
    font-size: 0.75rem;
  }

  .op-btn {
    height: 40px;
  }
}
</style>
