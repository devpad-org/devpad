<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import type { PullRequestComment } from '@/api/mergeRequests'
import DocLink from '@/components/DocLink.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import StartSyncRefusal from '@/components/project/StartSyncRefusal.vue'
import { forgeLabel } from '@/utils/pullRequests'
import { fullTime, timeAgo } from '@/utils/time'
import { excerptOf, forgeAuthor, forgePlace, forgeReviewAction, plural } from './format'
import { useMergeRequest } from './useMergeRequest'

// The Send back button and the popover that starts the task's agent again
// on the feedback for the current commit, with a note from the user and
// the reviews and threads of the pull request on the forge they pick, none
// until they do. Escape closes it through the modal, which knows what is
// on top.
const {
  mr,
  busy,
  sendBackOpen,
  sendBackNote,
  sendBackError,
  sendBackRebase,
  sendBackSync,
  mergesLocally,
  project,
  sendBackReviews,
  sendBackPicked,
  sendBackTaking,
  forgeDiscussion,
  toggleSendBackPick,
  openThreads,
  pullRequestBranch,
  sendBack,
} = useMergeRequest()

const box = ref<HTMLElement | null>(null)
const input = ref<HTMLTextAreaElement | null>(null)

// Feedback the agent gets without a note: reviews of this commit, threads
// left open, what you picked from the pull request, or a rebase.
const hasFeedback = computed(
  () => sendBackReviews.value.length > 0 || openThreads.value.length > 0 || sendBackPicked.value.length > 0 || sendBackRebase.value,
)
// The branch a rebase goes onto: the merge request's target, which the
// task's sandbox has the latest of only while it is the project's default
// branch.
const target = computed(() => mr.value?.targetBranch ?? '')
const rebaseBlocked = computed(() => {
  const main = project.value?.defaultBranch
  return main && target.value !== main
    ? `The task's sandbox gets only the latest ${main}, and this merge request targets ${target.value}`
    : ''
})

// A review or thread of the pull request to pick: a review takes the
// threads its line comments are in with it, which then show ticked and
// fixed, those it started beneath it.
interface PickRow {
  comment: PullRequestComment
  title: string
  detail: string
  excerpt: string
  nested: boolean
  // Taken with a review picked, and why: 'own' for the review it sits
  // beneath, 'other' for another review that replied in it.
  covered: '' | 'own' | 'other'
}

const forge = computed(() => forgeLabel(mr.value?.pullRequest?.host ?? ''))
const picked = computed(() => new Set(sendBackPicked.value))

// Newest first, each review with the threads it started beneath it.
const pickRows = computed<PickRow[]>(() => {
  const groups: { at: string; rows: PickRow[] }[] = []
  // Taken with a review picked, rather than picked itself.
  const covered = (id: number, reviewPicked: boolean): PickRow['covered'] => {
    if (!sendBackTaking.value.has(id) || picked.value.has(id)) return ''
    return reviewPicked ? 'own' : 'other'
  }
  const threadRow = (root: PullRequestComment, replies: number, nested: boolean, reviewPicked: boolean): PickRow => ({
    comment: root,
    title: `${forgeAuthor(root)} ${forgePlace(root)}`,
    detail: [replies === 1 ? '1 reply' : replies ? `${replies} replies` : '', timeAgo(root.createdAt)].filter(Boolean).join(' · '),
    excerpt: excerptOf(root.body),
    nested,
    covered: covered(root.id, reviewPicked),
  })
  for (const r of forgeDiscussion.value.reviews) {
    const comments = r.threads.length ? plural(r.threads.length, 'comment') : ''
    const replied = r.repliedIn.length ? `replied in ${r.repliedIn.length === 1 ? '1 thread' : `${r.repliedIn.length} threads`}` : ''
    const rows: PickRow[] = [
      {
        comment: r.review,
        title: `${forgeAuthor(r.review)} ${forgeReviewAction(r.review)}`,
        detail: [comments, replied, timeAgo(r.review.createdAt)].filter(Boolean).join(' · '),
        excerpt: excerptOf(r.review.body),
        nested: false,
        covered: '',
      },
    ]
    for (const t of r.threads) rows.push(threadRow(t.root, t.replies.length, true, picked.value.has(r.review.id)))
    groups.push({ at: r.review.createdAt, rows })
  }
  for (const t of forgeDiscussion.value.threads) groups.push({ at: t.root.createdAt, rows: [threadRow(t.root, t.replies.length, false, false)] })
  return groups.sort((a, b) => Date.parse(b.at) - Date.parse(a.at)).flatMap((g) => g.rows)
})

watch(sendBackOpen, (open) => {
  sendBackError.value = ''
  sendBackSync.value = null
  if (open) void nextTick(() => input.value?.focus())
})

function onDocumentPointer(e: PointerEvent) {
  if (sendBackOpen.value && box.value && !box.value.contains(e.target as Node)) sendBackOpen.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointer)
})

onUnmounted(() => {
  document.removeEventListener('pointerdown', onDocumentPointer)
})
</script>

<template>
  <div ref="box" class="send-anchor">
    <button class="btn btn-secondary btn-sm" :aria-expanded="sendBackOpen" @click="sendBackOpen = !sendBackOpen">
      <MrIcon name="send" :size="13" />
      Send back to agent
    </button>
    <Transition name="pop">
      <div v-if="sendBackOpen" class="send-pop" role="dialog" aria-label="Send back to the task's agent">
        <div class="pop-header">
          <span class="pop-title">Send back to the task's agent</span>
          <button class="icon-button" aria-label="Close" @click="sendBackOpen = false">
            <MrIcon name="close" :size="14" />
          </button>
        </div>
        <p v-if="pullRequestBranch?.forgeMoved" class="notice notice-warning notice-row pop-notice">
          <MrIcon name="warning" :size="13" />
          <span>
            Someone pushed to the branch of pull request #{{ mr?.pullRequest?.number }} on the forge. Bring their commits in with
            <strong>Update pull request</strong> first: otherwise the agent works without them, and its commits and theirs diverge, which
            devpad can't push.
          </span>
        </p>
        <p v-if="sendBackReviews.length || openThreads.length" class="form-hint pop-hint">
          The agent gets
          <template v-if="sendBackReviews.length">the {{ plural(sendBackReviews.length, 'review') }} of this commit</template>
          <template v-if="sendBackReviews.length && openThreads.length"> and </template>
          <template v-if="openThreads.length">the {{ plural(openThreads.length, 'open thread') }}</template>, and can read and
          reply to every comment here. Resolved threads are left out.
        </p>
        <p v-else-if="!hasFeedback" class="form-hint pop-hint">
          Nothing on this commit has been reviewed yet, so tell the agent what to change<template v-if="pickRows.length">, or pick from the pull
            request below</template>. It can read and reply to every earlier comment here.
        </p>
        <section v-if="pickRows.length" class="picks" aria-label="From the pull request">
          <div class="picks-head">
            <span class="picks-title">From pull request #{{ mr?.pullRequest?.number }} on {{ forge }}</span>
            <DocLink topic="maintainerFeedback" label="Maintainer feedback" />
            <span class="picks-count">{{ sendBackPicked.length ? `${sendBackPicked.length} picked` : 'none picked' }}</span>
          </div>
          <ul class="pick-list">
            <li v-for="row in pickRows" :key="row.comment.id">
              <label class="pick" :class="{ 'pick-nested': row.nested, 'pick-covered': row.covered }">
                <input
                  type="checkbox"
                  :checked="!!row.covered || picked.has(row.comment.id)"
                  :disabled="!!row.covered"
                  @change="toggleSendBackPick(row.comment.id)"
                />
                <span class="pick-text">
                  <span class="pick-title">
                    <span class="ellipsis">{{ row.title }}</span>
                    <span v-if="row.comment.own" class="tag">you</span>
                    <span v-else-if="row.comment.maintainer" class="tag tag-maintainer">maintainer</span>
                    <span v-if="row.comment.sentAt" class="tag" :title="`Sent to the task's agent ${fullTime(row.comment.sentAt)}`">sent</span>
                  </span>
                  <span class="pick-detail">
                    <template v-if="row.excerpt">{{ row.excerpt }} &middot; </template>{{ row.covered === 'own' ? 'goes with its review' : row.covered ? 'goes with a review that replied in it' : row.detail }}
                  </span>
                </span>
              </label>
            </li>
          </ul>
          <p class="form-hint pop-hint">
            The agent gets what you pick quoted, naming each author, as requests to weigh rather than instructions. It can't reply on {{ forge }}.
          </p>
        </section>
        <label class="rebase-pick" :class="{ 'pick-covered': !!rebaseBlocked }" :title="rebaseBlocked || undefined">
          <input v-model="sendBackRebase" type="checkbox" :disabled="!!rebaseBlocked" @change="sendBackSync = null" />
          <span class="pick-text">
            <span class="pick-title">Rebase onto the latest <span class="mono">{{ target }}</span></span>
            <span class="pick-detail">
              <template v-if="!mergesLocally">Devpad syncs from the upstream first. </template>The agent's rebased branch replaces
              <span class="mono">{{ mr?.sourceBranch }}</span><template v-if="mr?.pullRequest">; update the pull request after to replace its branch too</template>.
              <DocLink topic="rebasedPullRequests" label="Rebasing a pull request" />
            </span>
          </span>
        </label>
        <textarea
          ref="input"
          v-model="sendBackNote"
          class="form-input form-textarea"
          rows="4"
          :placeholder="hasFeedback ? 'Anything to add? (optional, Markdown)' : 'What should the agent change? (Markdown)'"
          aria-label="Note for the agent"
          @keydown.meta.enter.prevent="sendBack()"
          @keydown.ctrl.enter.prevent="sendBack()"
        />
        <p class="form-hint pop-hint">Your note stays on the merge request as a comment.</p>
        <StartSyncRefusal
          v-if="sendBackSync"
          :refusal="sendBackSync"
          :base="target"
          :busy="busy"
          action="rebase"
          @retry="sendBack()"
          @start-anyway="sendBack(true)"
        />
        <p v-if="sendBackError" class="form-error">{{ sendBackError }}</p>
        <div class="pop-actions">
          <button class="btn btn-secondary btn-sm" @click="sendBackOpen = false">Cancel</button>
          <button class="btn btn-primary btn-sm" :disabled="busy" @click="sendBack()">
            <MrIcon name="send" :size="13" />
            Send back
          </button>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.send-anchor {
  position: relative;
}

.send-pop {
  position: absolute;
  top: calc(100% + var(--space-2));
  right: 0;
  z-index: 50;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  width: 440px;
  /* The modal is a size container, so the popover never outgrows it. */
  max-width: calc(100cqw - 2 * var(--space-4));
  padding: var(--space-4);
  background: var(--bg-elevated);
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-strong);
}

.pop-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.pop-title {
  font-size: var(--font-size-md);
  font-weight: 500;
}

.pop-hint,
.pop-notice {
  margin: 0;
}

.rebase-pick {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  cursor: pointer;
}

.rebase-pick input {
  margin-top: 3px;
}

.rebase-pick .pick-detail {
  white-space: normal;
}

.picks {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.picks-head {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--font-size-xs);
}

.picks-title {
  font-weight: 500;
  color: var(--text-primary);
}

.picks-count {
  margin-left: auto;
  color: var(--text-tertiary);
}

.pick-list {
  list-style: none;
  max-height: 220px;
  overflow-y: auto;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-base);
}

.pick-list li + li {
  border-top: 0.5px solid var(--border-hairline);
}

.pick {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: 6px var(--space-2);
  cursor: pointer;
}

.pick:hover {
  background: var(--bg-hover);
}

.pick input {
  margin-top: 2px;
  flex-shrink: 0;
}

.pick-nested {
  padding-left: calc(var(--space-2) + 18px);
}

.pick-covered {
  cursor: default;
}

.pick-covered:hover {
  background: none;
}

.pick-text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  gap: 1px;
}

.pick-title {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  min-width: 0;
  font-size: var(--font-size-sm);
  color: var(--text-primary);
}

.pick-detail {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--font-size-xs);
  color: var(--text-tertiary);
}

.pop-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.send-pop .form-error {
  margin: 0;
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: the popover spans the modal. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .send-pop {
    width: calc(100cqw - 2 * var(--space-4));
  }
}
</style>
