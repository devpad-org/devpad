<script setup lang="ts">
import { computed } from 'vue'
import DocLink from '@/components/DocLink.vue'
import BudgetReached from '@/components/project/BudgetReached.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { gateConfirmation } from '@/api/mergeRequests'
import { GATE_OVERRIDDEN, sentence } from '@/components/pipeline/pipelineFormat'
import { PIPELINE_COPY } from '@/components/pipeline/pipelineCopy'
import { fullTime, timeAgo } from '@/utils/time'
import { shortSha } from './format'
import MrPullRequestPopover from './MrPullRequestPopover.vue'
import MrUpdatePullRequestPopover from './MrUpdatePullRequestPopover.vue'
import { useMergeRequest } from './useMergeRequest'

// The merge widget for an open merge request: its checks, any conflicts, the
// strategy and the merge button, which asks before merging over a pipeline
// that keeps the merge request from merging. In a contribution project,
// where nothing merges in devpad, the main action is opening its pull
// request instead, and then its link. Merged and closed ones show the
// outcome, and whether you merged over the pipeline.
const {
  mr,
  project,
  isOpen,
  busy,
  checks,
  conflicts,
  strategy,
  strategies,
  strategyHint,
  pushAfterMerge,
  mergeError,
  overrideAsk,
  cancelOverride,
  gateConflicted,
  pipelines,
  statusIcon,
  merge,
  resolveConflicts,
  taskBudgetStop,
  continueTask,
  continueError,
  syncing,
  syncFromUpstream,
  mergesLocally,
  canOpenPullRequest,
  canUpdatePullRequest,
  updateWaiting,
  pullRequestRewritten,
  pullRequestBranch,
} = useMergeRequest()

// How it merged: by you, by devpad on a review agent's approval, or
// upstream, where its pull request merged.
const mergedTitle = computed(() => {
  const m = mr.value
  if (!m) return ''
  if (m.mergedBy === 'upstream') return `Merged upstream into ${m.targetBranch}`
  return `${m.mergedBy === 'auto' ? 'Merged automatically' : 'Merged'} into ${m.targetBranch}`
})

// The pipeline keeps the merge request from merging, so merging asks first.
const gateShut = computed(() => {
  const g = pipelines.gate.value
  return !!g && !g.clear && g.overridable
})
</script>

<template>
  <template v-if="mr">
    <section v-if="isOpen" class="card merge-card" :class="{ 'merge-card-upstream': !mergesLocally }" aria-label="Merge">
      <ul class="checks">
        <li v-for="check in checks" :key="check.key" class="check" :class="`tone-${check.tone}`">
          <span class="check-icon">
            <span v-if="check.spin" class="spinner spinner-sm" />
            <MrIcon v-else :name="check.icon" :size="14" />
          </span>
          <span class="check-text">
            <span class="check-title">{{ check.title }}</span>
            <span v-if="check.detail" class="check-detail">{{ check.detail }}</span>
          </span>
        </li>
      </ul>
      <BudgetReached
        v-if="taskBudgetStop"
        class="budget-stop"
        :budgets="taskBudgetStop.budgets"
        :action="taskBudgetStop.action"
        :hint="taskBudgetStop.hint"
        :busy="busy"
        :error="continueError"
        @raise="continueTask"
      />
      <div v-if="conflicts" class="conflicts">
        <ul class="conflict-list">
          <li v-for="file in conflicts" :key="file" class="mono">
            <MrIcon name="file" :size="12" />
            {{ file }}
          </li>
        </ul>
        <button v-if="mr.taskId" class="btn btn-secondary btn-sm" :disabled="busy" @click="resolveConflicts">
          <MrIcon name="bot" :size="13" />
          Ask the task's agent to resolve them
        </button>
      </div>
      <div v-if="!mergesLocally" class="merge-footer">
        <p class="form-hint upstream-hint">
          <template v-if="mr.pullRequest">
            Changes land through pull requests in this project, so this merges when the upstream's maintainers merge pull request
            #{{ mr.pullRequest.number }}, never in devpad.
          </template>
          <template v-else>
            Changes land through pull requests in this project, so this merges when the upstream's maintainers merge its pull request, never in
            devpad.
          </template>
          <DocLink topic="contributionProjects" label="Contribution projects" />
        </p>
        <div class="merge-actions">
          <a v-if="mr.pullRequest" class="btn btn-secondary" :href="mr.pullRequest.url" target="_blank" rel="noopener noreferrer">
            <MrIcon name="external" :size="14" />
            Pull request #{{ mr.pullRequest.number }}
          </a>
          <MrPullRequestPopover v-else-if="canOpenPullRequest" primary />
          <!-- The main action while an update or a rebased branch waits, or commits pushed on the forge do. -->
          <MrUpdatePullRequestPopover
            v-if="canUpdatePullRequest"
            :primary="updateWaiting || pullRequestRewritten || !!pullRequestBranch?.forgeMoved"
          />
        </div>
      </div>
      <div v-else class="merge-footer">
        <div class="merge-options">
          <div class="segmented" role="radiogroup" aria-label="Merge strategy">
            <button
              v-for="s in strategies"
              :key="s.value"
              type="button"
              role="radio"
              :aria-checked="strategy === s.value"
              class="segment"
              :class="{ active: strategy === s.value }"
              @click="strategy = s.value"
            >
              {{ s.label }}
            </button>
          </div>
          <span class="form-hint strategy-hint">{{ strategyHint }}</span>
        </div>
        <div class="merge-actions">
          <label v-if="project?.upstreamUrl" class="form-check">
            <input v-model="pushAfterMerge" type="checkbox" />
            Push {{ mr.targetBranch }} upstream
          </label>
          <button
            class="btn"
            :class="gateShut || gateConflicted ? 'btn-secondary' : 'btn-success'"
            :disabled="busy || !!overrideAsk || gateConflicted"
            :title="gateConflicted ? PIPELINE_COPY.gateConflict : undefined"
            @click="merge()"
          >
            <MrIcon name="merged" :size="14" />
            Merge into {{ mr.targetBranch }}{{ gateShut ? '…' : '' }}
          </button>
        </div>
      </div>
      <div v-if="overrideAsk" class="override" role="alertdialog" aria-labelledby="mr-override-title" aria-describedby="mr-override-detail">
        <p id="mr-override-title" class="override-title">
          <MrIcon name="warning" :size="14" />
          {{ overrideAsk.changed ? PIPELINE_COPY.overrideChanged : PIPELINE_COPY.overrideTitle }}
          <DocLink topic="mergeGate" label="The merge gate" />
        </p>
        <p id="mr-override-detail" class="override-detail">{{ sentence(overrideAsk.reason) }} {{ PIPELINE_COPY.overrideRecorded }}</p>
        <div class="override-actions">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="cancelOverride">Cancel</button>
          <button type="button" class="btn btn-danger btn-sm" :disabled="busy" @click="merge(gateConfirmation(overrideAsk))">Merge anyway</button>
        </div>
      </div>
      <p v-if="mergeError" class="form-error merge-error">{{ mergeError }}</p>
    </section>

    <section v-else class="card outcome-card" :class="`state-${mr.status}`">
      <span class="outcome-icon"><MrIcon :name="statusIcon" :size="18" /></span>
      <div v-if="mr.status === 'merged'" class="outcome-text">
        <strong>{{ mergedTitle }}</strong>
        <p class="muted outcome-detail">
          <template v-if="mr.mergeSha">as <span class="mono">{{ shortSha(mr.mergeSha) }}</span></template>
          <span :title="fullTime(mr.mergedAt)"><template v-if="mr.mergeSha"> &middot; </template>{{ timeAgo(mr.mergedAt) }}</span>
          <template v-if="mr.mergedBy === 'auto'"> &middot; after a review agent approved it</template>
          <template v-if="mr.mergedBy === 'upstream' && mr.pullRequest">
            &middot; pull request #{{ mr.pullRequest.number }}<template v-if="mr.pullRequest.merger"> by {{ mr.pullRequest.merger }}</template>
          </template>
          <template v-if="mr.pipelineOverride">
            &middot; by you although {{ GATE_OVERRIDDEN[mr.pipelineOverride.state] }}<template v-if="mr.pipelineOverride.pipelineId">
              (#{{ mr.pipelineOverride.pipelineId }})</template
            >
          </template>
        </p>
        <p v-if="mr.mergedBy === 'upstream'" class="muted outcome-detail">
          {{ mr.targetBranch }} in devpad gets it when devpad syncs from the upstream, which takes your SSH key, so it waits for you.
        </p>
      </div>
      <div v-else>
        <strong>Closed without merging</strong>
        <p class="muted outcome-detail" :title="fullTime(mr.updatedAt)">{{ timeAgo(mr.updatedAt) }}</p>
      </div>
      <!-- After both outcomes, so the closed one stays the merged one's v-else. -->
      <button
        v-if="mr.status === 'merged' && mr.mergedBy === 'upstream' && project?.upstreamUrl"
        class="btn btn-secondary btn-sm outcome-action"
        :disabled="syncing"
        title="Fetch the upstream and fast-forward the project's protected branches that are behind it"
        @click="syncFromUpstream"
      >
        <span v-if="syncing" class="spinner spinner-sm" />
        <MrIcon v-else name="retry" :size="13" />
        Sync from upstream
      </button>
    </section>
  </template>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="@/assets/styles/segmented.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.merge-card {
  overflow: hidden;
}

/* The pull request's form opens over what follows the card, so the card
   doesn't clip it, and its footer keeps the card's corners. */
.merge-card-upstream {
  overflow: visible;
}

.merge-card-upstream .merge-footer {
  border-radius: 0 0 var(--radius-lg) var(--radius-lg);
}

.upstream-hint {
  flex: 1 1 18rem;
  min-width: 0;
  margin: 0;
}

.budget-stop {
  margin: 0 var(--space-4) var(--space-3);
}

.conflicts {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-3);
  padding: 0 var(--space-4) var(--space-3) calc(var(--space-4) + 26px + var(--space-3));
}

.conflict-list {
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 2px;
  color: var(--text-secondary);
}

.conflict-list li {
  display: flex;
  align-items: center;
  gap: 6px;
}

.merge-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  background: var(--bg-raised);
  border-top: 0.5px solid var(--border-subtle);
}

.merge-options {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.strategy-hint {
  margin: 0;
}

.merge-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-3);
}

.override {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-top: 0.5px solid var(--warning-border);
  background: var(--warning-bg);
}

.override-title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  font-size: var(--font-size-sm);
  font-weight: 500;
  color: var(--warning);
}

.override-detail {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
}

.override-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.merge-error {
  margin: 0;
  padding: var(--space-2) var(--space-4);
  border-top: 0.5px solid var(--error-border);
  background: var(--error-bg);
}

.outcome-card {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  font-size: var(--font-size-sm);
}

.outcome-text {
  flex: 1;
  min-width: 0;
}

.outcome-action {
  flex-shrink: 0;
}

.outcome-card strong {
  font-weight: 500;
}

.outcome-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 50%;
  background: var(--bg-neutral);
}

.outcome-card.state-merged {
  border-color: var(--success-border);
  background: color-mix(in srgb, var(--success) 6%, var(--bg-elevated));
}

.outcome-card.state-merged .outcome-icon {
  color: var(--success);
  background: var(--success-bg);
}

.outcome-detail {
  font-size: var(--font-size-xs);
}
</style>
