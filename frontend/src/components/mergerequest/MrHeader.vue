<script setup lang="ts">
import DocLink from '@/components/DocLink.vue'
import { computed } from 'vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { fullTime, timeAgo } from '@/utils/time'
import MrPullRequestPopover from './MrPullRequestPopover.vue'
import MrSendBackPopover from './MrSendBackPopover.vue'
import { useMergeRequest } from './useMergeRequest'

// The modal's header: the merge request's title, state and branches, and
// the pull request it became, with the actions that move it along: review
// again, send back to the task's agent, open a pull request upstream. In a
// contribution project the pull request is the merge card's main action
// instead.
const emit = defineEmits<{ close: [] }>()

const {
  mr,
  isOpen,
  busy,
  statusIcon,
  pendingAgentReview,
  latestAgentReview,
  rereviewModel,
  canSendBack,
  canOpenPullRequest,
  mergesLocally,
  taskWorking,
  rereview,
} = useMergeRequest()

// Opening a pull request is offered here beside merging, where merging is
// the merge card's.
const pullRequestHere = computed(() => canOpenPullRequest.value && mergesLocally.value)

// The pull request's link says how it stands upstream.
const pullRequestLabel = computed(() => {
  const pr = mr.value?.pullRequest
  if (!pr) return ''
  if (pr.state === 'merged') return 'Merged pull request'
  if (pr.state === 'closed') return 'Closed pull request'
  return pr.draft ? 'Draft pull request' : 'Pull request'
})

// The task's agent is about to change the branch, so a review now would be
// of a commit on its way out.
const rereviewHint = computed(() => {
  if (pendingAgentReview.value) return 'A review agent is reviewing it'
  if (taskWorking.value) return "Wait for the task's agent to finish its changes"
  return rereviewModel.value ? `Review the latest commit again with ${rereviewModel.value}` : 'Review the latest commit again'
})
</script>

<template>
  <header v-if="mr" class="modal-header">
    <div class="heading">
      <span class="eyebrow">
        <MrIcon name="open" :size="12" />
        Merge request !{{ mr.id }}
        <DocLink topic="mergeRequests" label="Merge requests" />
      </span>
      <h2 id="mr-modal-title" class="modal-title">{{ mr.title }}</h2>
      <div class="summary">
        <span class="state-pill" :class="`state-${mr.status}`">
          <MrIcon :name="statusIcon" :size="12" />
          {{ mr.status }}
        </span>
        <span class="branch-chip" :title="mr.sourceBranch">
          <MrIcon name="branch" :size="12" />
          {{ mr.sourceBranch }}
        </span>
        <MrIcon name="arrow-right" :size="13" class="muted" />
        <span class="branch-chip" :title="mr.targetBranch">
          <MrIcon name="branch" :size="12" />
          {{ mr.targetBranch }}
        </span>
        <span class="summary-item" :title="fullTime(mr.createdAt)">
          <MrIcon name="clock" :size="12" />
          opened {{ timeAgo(mr.createdAt) }}
        </span>
        <a
          v-if="mr.pullRequest"
          class="summary-item pr-link"
          :href="mr.pullRequest.url"
          target="_blank"
          rel="noopener noreferrer"
          :title="`Opened ${fullTime(mr.pullRequest.openedAt)} from ${mr.pullRequest.headRepo}`"
        >
          <MrIcon name="external" :size="12" />
          {{ pullRequestLabel }} #{{ mr.pullRequest.number }} on
          <span class="mono">{{ mr.pullRequest.repo }}</span>
        </a>
      </div>
    </div>
    <div v-if="isOpen && (latestAgentReview || canSendBack || pullRequestHere)" class="header-actions">
      <button
        v-if="latestAgentReview"
        class="btn btn-secondary btn-sm"
        :disabled="busy || pendingAgentReview || taskWorking"
        :title="rereviewHint"
        @click="rereview"
      >
        <span v-if="pendingAgentReview" class="spinner spinner-sm" />
        <MrIcon v-else name="retry" :size="13" />
        Re-review
      </button>
      <MrSendBackPopover v-if="canSendBack" />
      <MrPullRequestPopover v-if="pullRequestHere" />
    </div>
    <button class="modal-close" aria-label="Close" title="Close (Esc)" @click="emit('close')">
      <MrIcon name="close" :size="16" />
    </button>
  </header>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="@/components/project/taskModal.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.modal-title {
  margin: var(--space-1) 0 var(--space-2);
  font-size: var(--font-size-lg);
  letter-spacing: var(--tracking-lg);
}

.summary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.summary-item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-left: var(--space-1);
}

.summary-item .mr-icon {
  color: var(--text-tertiary);
}

.pr-link {
  color: var(--accent);
  text-decoration: none;
}

.pr-link:hover {
  text-decoration: underline;
}

.pr-link .mr-icon {
  color: inherit;
}

.state-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 1px var(--space-2) 1px 6px;
  border-radius: 999px;
  border: 0.5px solid transparent;
  font-size: var(--font-size-xs);
  font-weight: 600;
  text-transform: capitalize;
}

.state-open {
  color: var(--hue-blue);
  background: color-mix(in srgb, var(--hue-blue) 12%, transparent);
  border-color: color-mix(in srgb, var(--hue-blue) 30%, transparent);
}

.state-merged {
  color: var(--success);
  background: var(--success-bg);
  border-color: var(--success-border);
}

.state-closed {
  color: var(--text-secondary);
  background: var(--bg-neutral);
  border-color: var(--border-subtle);
}

.branch-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 280px;
  padding: 2px var(--space-2);
  border-radius: var(--radius-sm);
  background: var(--bg-raised);
  border: 0.5px solid var(--border-subtle);
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.branch-chip .mr-icon {
  color: var(--text-tertiary);
}

.muted {
  color: var(--text-tertiary);
}

.header-actions {
  flex-wrap: nowrap;
  margin-top: 2px;
}

@container (max-width: 640px) {
  .modal-header {
    flex-wrap: wrap;
  }

  /* The actions take their own row under the title; close stays top right. */
  .header-actions {
    order: 1;
    flex-basis: 100%;
    flex-wrap: wrap;
  }
}
</style>
