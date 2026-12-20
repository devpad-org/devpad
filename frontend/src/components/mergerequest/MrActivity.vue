<script setup lang="ts">
import { computed, ref } from 'vue'
import { REVIEW_ROUNDS } from '@/api/mergeRequests'
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'
import BudgetReached from '@/components/project/BudgetReached.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { fullTime, timeAgo } from '@/utils/time'
import PipelineStatusIcon from '@/components/pipeline/PipelineStatusIcon.vue'
import { GATE_OVERRIDDEN, PIPELINE_OUTCOME, PIPELINE_STATUS, sourceLabel, triggerLabel } from '@/components/pipeline/pipelineFormat'
import MrCommits from './MrCommits.vue'
import MrForgeActions from './MrForgeActions.vue'
import MrForgeThread from './MrForgeThread.vue'
import MrThread from './MrThread.vue'
import {
  authorIcon,
  authorName,
  autoMergeReason,
  errorText,
  forgeAuthor,
  forgePlace,
  forgeReviewAction,
  forgeReviewIcon,
  forgeReviewTone,
  plural,
  pushSummary,
  reviewAction,
  reviewIcon,
  reviewTone,
  shortSha,
} from './format'
import { useMergeRequest, type TimelineItem } from './useMergeRequest'

// The merge request's timeline: opened with its first commits, each push of
// more, each review's verdict, every thread, on a line or on the whole
// change, and how it ended, saying when you merged it over its pipeline;
// and its pull request's reviews and threads on the forge, which only the
// forge answers, and which you can pick to send back to the task's agent.
// It can show only the threads still open, and ends with a box for a new
// comment.
const {
  mr,
  isOpen,
  timeline,
  openedCommits,
  commitLog,
  threads,
  openThreads,
  activityFilter,
  newComment,
  statusIcon,
  reviewCommentCount,
  postComment,
  busy,
  stoppedReview,
  continueReview,
  continueError,
  pipelines,
} = useMergeRequest()

// Shows a pipeline of the activity on the Pipeline card above it.
function showPipeline(id: number) {
  pipelines.show(id)
  document.getElementById('mr-pipeline-card')?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

const items = computed(() =>
  activityFilter.value === 'open' ? timeline.value.filter((item) => item.kind === 'thread' && !item.thread.root.resolvedBy) : timeline.value,
)
const showAll = computed(() => activityFilter.value === 'all')

function itemKey(item: TimelineItem): string {
  if (item.kind === 'review') return `review-${item.review.id}`
  if (item.kind === 'push') return `push-${item.event.push.id}`
  if (item.kind === 'pipeline') return `pipeline-${item.pipeline.id}`
  if (item.kind === 'forge-review') return `forge-review-${item.forge.review.id}`
  if (item.kind === 'forge-thread') return `forge-thread-${item.thread.root.id}`
  return `thread-${item.thread.root.id}`
}

const posting = ref(false)
const commentError = ref('')

async function submitComment() {
  const body = newComment.value.trim()
  if (!body || posting.value) return
  posting.value = true
  commentError.value = ''
  try {
    await postComment({ body })
    newComment.value = ''
  } catch (e) {
    commentError.value = errorText(e, 'Failed to comment')
  } finally {
    posting.value = false
  }
}
</script>

<template>
  <section v-if="mr" class="activity">
    <div class="activity-head">
      <h3 class="form-label">Activity</h3>
      <div v-if="threads.length" class="segmented" role="radiogroup" aria-label="Show">
        <button type="button" role="radio" class="segment" :class="{ active: showAll }" :aria-checked="showAll" @click="activityFilter = 'all'">
          All activity
        </button>
        <button type="button" role="radio" class="segment" :class="{ active: !showAll }" :aria-checked="!showAll" @click="activityFilter = 'open'">
          Open threads
          <span class="segment-count">{{ openThreads.length }}</span>
        </button>
      </div>
    </div>
    <ol class="timeline">
      <li v-if="showAll" class="event" :class="{ 'event-small': !openedCommits.length }">
        <span class="event-node tone-active"><MrIcon name="open" :size="13" /></span>
        <div class="event-content">
          <span class="event-line">
            Opened from <span class="mono">{{ mr.sourceBranch }}</span>
            <template v-if="mr.taskId"> by task #{{ mr.taskId }}</template>
            <template v-else-if="mr.openedBy === 'assistant'"> by the assistant</template>
            <template v-if="openedCommits.length"> with {{ plural(openedCommits.length, 'commit') }}</template>
            <span class="muted" :title="fullTime(mr.createdAt)"> &middot; {{ timeAgo(mr.createdAt) }}</span>
          </span>
          <MrCommits v-if="openedCommits.length" :commits="openedCommits" :truncated="commitLog?.truncated" />
        </div>
      </li>

      <template v-for="item in items" :key="itemKey(item)">
        <li v-if="item.kind === 'review'" class="event">
          <span class="event-node" :class="`tone-${reviewTone(item.review)}`">
            <MrIcon :name="reviewIcon(item.review)" :size="13" />
          </span>
          <article class="card review-card" :class="`edge-${reviewTone(item.review)}`">
            <div class="card-header">
              <span class="avatar" :class="`avatar-${item.review.author}`">
                <MrIcon :name="authorIcon(item.review.author)" :size="13" />
              </span>
              <span class="card-header-text">
                <strong>{{ authorName(item.review.author) }}</strong>
                <span>{{ reviewAction(item.review) }}</span>
                <span class="muted" :title="fullTime(item.review.createdAt)">&middot; {{ timeAgo(item.review.createdAt) }}</span>
              </span>
              <span class="card-header-end">
                <span v-if="reviewCommentCount(item.review)" class="tag">{{ plural(reviewCommentCount(item.review), 'comment') }}</span>
                <span v-if="item.review.model" class="tag">{{ item.review.model }}</span>
                <span v-if="item.review.author === 'agent' && item.review.autoFix" class="tag" :title="`The task's agent and the review agent go back and forth up to ${REVIEW_ROUNDS} reviews; the last one's requested changes wait for you.`">round {{ item.review.round }} of {{ REVIEW_ROUNDS }}</span>
                <span v-if="item.review.headSha && item.review.headSha !== mr.headSha" class="tag tag-outdated" :title="`Reviewed ${shortSha(item.review.headSha)}`">outdated</span>
                <span v-if="item.review.status === 'pending'" class="spinner spinner-sm" />
              </span>
            </div>
            <div v-if="item.review.error || item.review.autoMergeError || item.review.body || (item.review.workspaceId && item.review.status === 'pending')" class="card-body">
              <BudgetReached
                v-if="stoppedReview?.review.id === item.review.id"
                :budgets="stoppedReview.stop.budgets"
                :action="stoppedReview.stop.action"
                :hint="stoppedReview.stop.hint"
                :busy="busy"
                :error="continueError"
                @raise="continueReview"
              />
              <p v-else-if="item.review.error" class="notice notice-error">{{ item.review.error }}</p>
              <p v-if="item.review.autoMergeError" class="notice notice-warning">Not merged automatically: {{ autoMergeReason(item.review) }}.</p>
              <MarkdownMessage v-if="item.review.body" :content="item.review.body" literal-html />
              <RouterLink
                v-if="item.review.workspaceId && item.review.status === 'pending'"
                class="btn btn-secondary btn-sm watch-link"
                :to="{ name: 'ide', params: { id: item.review.workspaceId } }"
              >
                <MrIcon name="terminal" :size="13" />
                Watch in sandbox
              </RouterLink>
            </div>
          </article>
        </li>

        <li v-else-if="item.kind === 'push'" class="event" :class="{ 'event-small': !item.event.commits.length }">
          <span class="event-node tone-neutral"><MrIcon name="commit" :size="13" /></span>
          <div class="event-content">
            <span class="event-line">
              {{ pushSummary(item.event.push, item.event.commits.length, mr.sourceBranch) }}
              <span class="muted" :title="fullTime(item.event.push.createdAt)"> &middot; {{ timeAgo(item.event.push.createdAt) }}</span>
            </span>
            <MrCommits v-if="item.event.commits.length" :commits="item.event.commits" />
          </div>
        </li>

        <li v-else-if="item.kind === 'pipeline'" class="event event-small">
          <span class="event-node event-node-pipeline">
            <PipelineStatusIcon :look="PIPELINE_STATUS[item.pipeline.status]" :size="27" />
          </span>
          <span class="event-line">
            <button type="button" class="pipeline-link" :title="`Show pipeline #${item.pipeline.id} above`" @click="showPipeline(item.pipeline.id)">Pipeline #{{ item.pipeline.id }}</button>
            {{ PIPELINE_OUTCOME[item.pipeline.status] }}
            on <span class="mono">{{ shortSha(item.pipeline.headSha) }}</span>
            <span class="muted"> &middot; {{ triggerLabel(item.pipeline) }} &middot; {{ sourceLabel(item.pipeline) }}</span>
            <span class="muted" :title="fullTime(item.pipeline.createdAt)"> &middot; {{ timeAgo(item.pipeline.createdAt) }}</span>
          </span>
        </li>

        <li v-else-if="item.kind === 'forge-review'" class="event">
          <span class="event-node" :class="`tone-${forgeReviewTone(item.forge.review)}`">
            <MrIcon :name="forgeReviewIcon(item.forge.review)" :size="13" />
          </span>
          <article class="card review-card" :class="`edge-${forgeReviewTone(item.forge.review)}`">
            <div class="card-header">
              <span class="avatar avatar-forge">
                <MrIcon :name="item.forge.review.bot ? 'bot' : 'user'" :size="13" />
              </span>
              <span class="card-header-text">
                <strong>{{ forgeAuthor(item.forge.review) }}</strong>
                <span>{{ forgeReviewAction(item.forge.review) }}</span>
                <span class="muted" :title="fullTime(item.forge.review.createdAt)">&middot; {{ timeAgo(item.forge.review.createdAt) }}</span>
              </span>
              <span class="card-header-end">
                <span v-if="item.forge.review.own" class="tag" title="Your own account on the forge, which opened the pull request">you</span>
                <span v-else-if="item.forge.review.maintainer" class="tag tag-maintainer" title="One of the upstream's own people">maintainer</span>
                <span v-if="item.forge.threads.length" class="tag">{{ plural(item.forge.threads.length, 'comment') }}</span>
              </span>
            </div>
            <div v-if="item.forge.review.body || item.forge.threads.length || item.forge.repliedIn.length" class="card-body forge-review-body">
              <MarkdownMessage v-if="item.forge.review.body" :content="item.forge.review.body" literal-html />
              <p v-if="item.forge.review.bodyCut" class="form-hint">
                It goes on past what devpad keeps:
                <a class="text-button" :href="item.forge.review.url" target="_blank" rel="noopener noreferrer">read the rest on the forge</a>.
              </p>
              <MrForgeThread v-for="t in item.forge.threads" :key="t.root.id" :thread="t" />
              <p v-if="item.forge.repliedIn.length" class="form-hint">
                Also replied in {{ item.forge.repliedIn.length === 1 ? 'a thread' : `${item.forge.repliedIn.length} threads` }}
                started earlier, which {{ item.forge.repliedIn.length === 1 ? 'shows' : 'show' }} where
                {{ item.forge.repliedIn.length === 1 ? 'it starts' : 'each starts' }}:
                {{ item.forge.repliedIn.map((t) => forgePlace(t.root)).join(', ') }}.
              </p>
            </div>
            <MrForgeActions :comment="item.forge.review" what="review and its comments" class="forge-review-actions" />
          </article>
        </li>

        <li v-else-if="item.kind === 'forge-thread'" class="event">
          <span class="event-node" :class="item.thread.root.resolved ? 'tone-success' : 'tone-neutral'">
            <MrIcon :name="item.thread.root.resolved ? 'check-circle' : 'comment'" :size="13" />
          </span>
          <MrForgeThread :thread="item.thread" />
        </li>

        <li v-else-if="item.kind === 'thread'" class="event">
          <span class="event-node" :class="item.thread.root.resolvedBy ? 'tone-success' : 'tone-neutral'">
            <MrIcon :name="item.thread.root.resolvedBy ? 'check-circle' : 'comment'" :size="13" />
          </span>
          <MrThread :thread="item.thread" />
        </li>
      </template>

      <li v-if="showAll && mr.status !== 'open'" class="event event-small">
        <span class="event-node" :class="mr.status === 'merged' ? 'tone-success' : 'tone-neutral'">
          <MrIcon :name="statusIcon" :size="13" />
        </span>
        <span class="event-line">
          <template v-if="mr.status === 'merged'">
            Merged into <span class="mono">{{ mr.targetBranch }}</span>
            <template v-if="mr.pipelineOverride">
              by you although {{ GATE_OVERRIDDEN[mr.pipelineOverride.state] }}<template v-if="mr.pipelineOverride.pipelineId">
                (<button type="button" class="pipeline-link" :title="`Show pipeline #${mr.pipelineOverride.pipelineId} above`" @click="showPipeline(mr.pipelineOverride.pipelineId)">#{{ mr.pipelineOverride.pipelineId }}</button>)</template
              >
            </template>
            <span class="muted" :title="fullTime(mr.mergedAt)"> &middot; {{ timeAgo(mr.mergedAt) }}</span>
          </template>
          <template v-else>
            Closed
            <span class="muted" :title="fullTime(mr.updatedAt)"> &middot; {{ timeAgo(mr.updatedAt) }}</span>
          </template>
        </span>
      </li>

      <li v-if="isOpen && showAll && timeline.length === 0" class="event event-small">
        <span class="event-node tone-neutral"><MrIcon name="comment" :size="13" /></span>
        <span class="event-line">No reviews or comments yet. Use <strong>Review</strong> above, or start an agent review from the sidebar.</span>
      </li>

      <li v-if="isOpen && showAll" class="event">
        <span class="event-node tone-active"><MrIcon name="user" :size="13" /></span>
        <form class="card composer" @submit.prevent="submitComment">
          <textarea
            v-model="newComment"
            class="form-input form-textarea"
            rows="3"
            placeholder="Comment on the merge request... (Markdown)"
            aria-label="New comment"
            @keydown.meta.enter.prevent="submitComment"
            @keydown.ctrl.enter.prevent="submitComment"
          />
          <div class="composer-footer">
            <span v-if="commentError" class="form-error">{{ commentError }}</span>
            <span v-else class="form-hint">Starts a thread that can be replied to and resolved. To comment on a line, click its number on the Changes tab.</span>
            <button type="submit" class="btn btn-primary btn-sm" :disabled="posting || !newComment.trim()">Comment</button>
          </div>
        </form>
      </li>
    </ol>
    <p v-if="!showAll && items.length === 0" class="empty-text timeline-empty">Every thread is resolved.</p>
  </section>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="@/assets/styles/segmented.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.timeline {
  list-style: none;
  position: relative;
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.timeline::before {
  content: '';
  position: absolute;
  top: 12px;
  bottom: 12px;
  left: 13px;
  width: 1px;
  background: var(--border-subtle);
}

.event {
  position: relative;
  display: grid;
  grid-template-columns: 27px minmax(0, 1fr);
  gap: var(--space-3);
  align-items: start;
}

.event-node {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 27px;
  height: 27px;
  border-radius: 50%;
  color: var(--text-secondary);
  background: var(--bg-neutral);
  box-shadow: 0 0 0 4px var(--bg-base);
}

.event-node::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: 50%;
  background: var(--bg-base);
  z-index: -1;
}

.event-small {
  align-items: center;
}

.event-line {
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
}

.event-content {
  min-width: 0;
}

/* Lines up the text with the middle of the node beside it, when commits
 * follow it below. */
.event:not(.event-small) .event-content > .event-line {
  display: block;
  padding-top: 5px;
}

.review-card {
  border-left-width: 2px;
}

.edge-success {
  border-left-color: var(--success);
}

.edge-attention {
  border-left-color: var(--attention);
}

.edge-review {
  border-left-color: var(--hue-purple);
}

.edge-active {
  border-left-color: var(--hue-blue);
}

.edge-error {
  border-left-color: var(--error);
}

.activity-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-bottom: var(--space-3);
}

.activity-head .form-label {
  margin: 0;
}

.segment-count {
  margin-left: 5px;
  padding: 0 5px;
  border-radius: var(--radius-sm);
  background: var(--bg-neutral);
  font-size: var(--font-size-2xs);
  font-variant-numeric: tabular-nums;
}

.composer {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
}

.composer-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.composer-footer .form-hint,
.composer-footer .form-error {
  margin: 0;
}

.event-node-pipeline {
  background: none;
}

.pipeline-link {
  color: var(--text-primary);
  font-weight: 500;
}

.pipeline-link:hover {
  text-decoration: underline;
  text-underline-offset: 2px;
}

.watch-link {
  margin-top: var(--space-3);
}

.forge-review-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.forge-review-body .form-hint {
  margin: 0;
}

.forge-review-actions {
  padding: var(--space-2) var(--space-3);
  border-top: 0.5px solid var(--border-hairline);
}

.timeline-empty {
  padding-left: calc(27px + var(--space-3));
}
</style>
