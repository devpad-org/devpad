<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import DocLink from '@/components/DocLink.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { plural, shortSha } from './format'
import { useMergeRequest } from './useMergeRequest'

// The Update pull request button and the popover that brings the merge
// request's pull request up to date: devpad reads the pull request's branch
// where it pushed it first, then pushes the merge request's new commits
// there, or brings in commits someone pushed there that only add to the
// merge request's. Where the merge request no longer has commits devpad
// pushed, as after a rebase, it replaces the pull request's branch, with the
// commit devpad last pushed or read there as the lease, so it refuses where
// anyone has pushed there since. Its title and description start from the
// pull request's as the forge has them, which a maintainer may have edited,
// and go only where you change them. Escape closes it through the modal,
// which knows what is on top.
const {
  mr,
  busy,
  taskOpen,
  taskWorking,
  updateOpen,
  updateText,
  updateLoading,
  updateRead,
  updateHead,
  updateTitle,
  updateBody,
  updateError,
  updateTitleProblem,
  updateBodyProblem,
  pullRequestBranch,
  updateWaiting,
  pullRequestRewritten,
  updateReplaces,
  fillMergeRequestText,
  updatePullRequest,
} = useMergeRequest()

const props = defineProps<{
  // The button is the main action where it stands, as on the merge card of
  // a contribution project.
  primary?: boolean
}>()

const box = ref<HTMLElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)

const pr = computed(() => mr.value?.pullRequest ?? null)
// The commits of the pull request's branch replacing it drops.
const dropped = computed(() => pullRequestBranch.value?.dropped?.commits ?? [])
// What devpad couldn't do to show what replacing drops, where it couldn't.
const unlisted = computed(() =>
  pullRequestBranch.value?.behind
    ? "list the commits of the pull request's branch it no longer has"
    : "compare it with the pull request's branch",
)
const text = computed(() => (updateText.value && !updateText.value.problem ? updateText.value : null))
// The merge request has moved since the popover opened, so the commit it
// would push isn't the one it shows now.
const moved = computed(() => Boolean(mr.value && updateHead.value && mr.value.headSha !== updateHead.value))
const textChanged = computed(() => !!text.value && (updateTitle.value !== text.value.title || updateBody.value !== text.value.body))
const sameAsMergeRequest = computed(
  () => !!text.value && updateTitle.value === text.value.mergeRequestTitle && updateBody.value === text.value.mergeRequestBody,
)
const canUpdate = computed(
  () =>
    updateRead.value &&
    !moved.value &&
    (!textChanged.value || (updateTitle.value.trim() !== '' && !updateTitleProblem.value && !updateBodyProblem.value)),
)

watch(updateOpen, (open) => {
  if (open) void nextTick(() => titleInput.value?.focus())
})

function onDocumentPointer(e: PointerEvent) {
  if (updateOpen.value && box.value && !box.value.contains(e.target as Node)) updateOpen.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onDocumentPointer)
})

onUnmounted(() => {
  document.removeEventListener('pointerdown', onDocumentPointer)
})
</script>

<template>
  <div ref="box" class="pr-anchor">
    <button
      class="btn"
      :class="props.primary ? 'btn-primary' : 'btn-secondary btn-sm'"
      :aria-expanded="updateOpen"
      @click="updateOpen = !updateOpen"
    >
      <MrIcon name="retry" :size="props.primary ? 14 : 13" />
      Update pull request
    </button>
    <Transition name="pop">
      <div v-if="updateOpen && mr && pr" class="pr-pop" role="dialog" aria-labelledby="mr-update-title">
        <div class="pop-header">
          <span id="mr-update-title" class="pop-title">
            Update pull request #{{ pr.number }}
            <DocLink topic="updatingPullRequests" label="Updating a pull request" />
          </span>
          <button class="icon-button" aria-label="Close" @click="updateOpen = false">
            <MrIcon name="close" :size="14" />
          </button>
        </div>

        <template v-if="updateReplaces && pullRequestBranch">
          <p class="notice notice-warning notice-row pop-notice">
            <MrIcon name="warning" :size="13" />
            <span>
              <span class="mono">{{ mr.sourceBranch }}</span> no longer has {{ plural(pullRequestBranch.behind, 'commit') }} of the pull
              request's branch, as after a rebase. Updating replaces the pull request's branch on
              <span class="mono">{{ pr.headRepo }}</span> with <span class="mono">{{ mr.sourceBranch }}</span> at
              <span class="mono">{{ shortSha(updateHead) }}</span>, dropping them, only if nobody has pushed there since devpad last pushed or
              read it at <span class="mono">{{ shortSha(pr.headSha) }}</span>.
              <DocLink topic="rebasedPullRequests" label="Rebasing a pull request" />
            </span>
          </p>
          <!-- Whose commits go, a maintainer's that devpad brought in among them. -->
          <ul class="dropped" aria-label="Commits replacing the branch drops">
            <li v-for="c in dropped" :key="c.sha" class="dropped-commit">
              <span class="mono dropped-sha">{{ shortSha(c.sha) }}</span>
              <span class="dropped-subject">{{ c.subject }}</span>
              <span class="dropped-author">{{ c.author }}</span>
            </li>
            <li v-if="pullRequestBranch.dropped?.truncated" class="dropped-commit dropped-more">and more</li>
          </ul>
        </template>
        <!-- Devpad couldn't count or list what replacing drops, so this update replaces nothing. -->
        <p v-else-if="pullRequestRewritten" class="notice notice-warning notice-row pop-notice">
          <MrIcon name="warning" :size="13" />
          <span>
            <span class="mono">{{ mr.sourceBranch }}</span> has moved from what devpad pushed, and devpad couldn't {{ unlisted }}.
            Updating reads that branch first and replaces nothing: it pushes or brings in commits where one branch only adds to the other,
            and otherwise says so, and then lists what replacing the branch would drop, for you to agree to.
            <DocLink topic="rebasedPullRequests" label="Rebasing a pull request" />
          </span>
        </p>
        <p v-else-if="updateWaiting" class="pop-route">
          Pushes {{ plural(pullRequestBranch?.ahead ?? 0, 'commit') }} of <span class="mono">{{ mr.sourceBranch }}</span>, up to
          <span class="mono">{{ shortSha(updateHead) }}</span>, to <span class="mono">{{ pr.headRepo }}</span>, after checking nobody pushed
          there since devpad did.
        </p>
        <p v-else class="pop-route">
          The pull request has every commit of <span class="mono">{{ mr.sourceBranch }}</span>. Devpad reads its branch on
          <span class="mono">{{ pr.headRepo }}</span> first, and brings any commits pushed there that only add to
          <span class="mono">{{ mr.sourceBranch }}</span>'s into it.
        </p>
        <p v-if="pullRequestBranch?.forgeMoved" class="notice notice-warning notice-row pop-notice">
          <MrIcon name="user" :size="13" />
          <span>
            Someone pushed to the pull request's branch on the forge.
            <template v-if="pullRequestRewritten">
              Devpad never replaces commits pushed there since it last pushed or read the branch, so it will refuse if theirs are still there.
            </template>
            <template v-else-if="updateWaiting">
              Their commits and this merge request's new ones have likely diverged, and devpad never pushes over a pull request's commits,
              so it will say so rather than push.
            </template>
            <template v-else-if="taskWorking">
              Devpad brings their commits in only once the task's agent finishes its round, which would leave them out.
            </template>
            <template v-else-if="taskOpen">Devpad brings their commits into the branch, and the task's agent starts from them next round.</template>
            <template v-else>Devpad brings their commits into the branch.</template>
          </span>
        </p>
        <p v-if="moved" class="notice notice-warning notice-row pop-notice">
          <MrIcon name="warning" :size="13" />
          <span>The merge request has moved to {{ shortSha(mr.headSha) }} since this opened. Close it and open it again to push that.</span>
        </p>

        <div v-if="updateLoading && !updateText" class="pop-loading">
          <span class="spinner spinner-sm" />
          Reading its title and description…
        </div>
        <p v-else-if="updateText?.problem" class="notice notice-warning notice-row pop-notice">
          <MrIcon name="warning" :size="13" />
          <span>{{ updateText.problem }} Its title and description stay as they are.</span>
        </p>
        <template v-if="text">
          <div class="pop-text-head">
            <label class="form-label" for="mr-update-title-input">Title</label>
            <button v-if="!sameAsMergeRequest" class="link-button" type="button" @click="fillMergeRequestText">
              Use the merge request's title and description
            </button>
          </div>
          <input
            id="mr-update-title-input"
            ref="titleInput"
            v-model="updateTitle"
            class="form-input"
            type="text"
            :maxlength="text.titleMax || undefined"
            :aria-invalid="updateTitleProblem ? true : undefined"
            autocomplete="off"
          />
          <p v-if="updateTitleProblem" class="form-error">{{ updateTitleProblem }}</p>
          <label class="form-label" for="mr-update-body">Description</label>
          <textarea
            id="mr-update-body"
            v-model="updateBody"
            class="form-input form-textarea"
            rows="8"
            placeholder="Markdown"
            :aria-invalid="updateBodyProblem ? true : undefined"
          />
          <p v-if="updateBodyProblem" class="form-error">{{ updateBodyProblem }}</p>
          <p v-if="text.bodyCut" class="form-hint pop-hint">
            The description on the forge is longer than devpad sends, so changing it here cuts it to what shows.
          </p>
          <p class="form-hint pop-hint">
            {{ textChanged ? 'Devpad sends the title and description as they are here.' : 'Devpad leaves them as they are unless you change them.' }}
            Maintainers and anyone who can see <span class="mono">{{ pr.repo }}</span> read them.
          </p>
        </template>

        <p v-if="updateError" class="form-error">{{ updateError }}</p>
        <div class="pop-actions">
          <button class="btn btn-secondary btn-sm" @click="updateOpen = false">Cancel</button>
          <button class="btn btn-primary btn-sm" :disabled="busy || !canUpdate" @click="updatePullRequest">
            <span v-if="busy" class="spinner spinner-sm" />
            <MrIcon v-else name="retry" :size="13" />
            <template v-if="busy">{{ updateReplaces ? 'Replacing…' : 'Updating…' }}</template>
            <template v-else>{{ updateReplaces ? 'Replace branch and update' : 'Update pull request' }}</template>
          </button>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.pr-anchor {
  position: relative;
}

.pr-pop {
  position: absolute;
  top: calc(100% + var(--space-2));
  right: 0;
  z-index: 50;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  width: 480px;
  /* The modal is a size container, so the popover never outgrows it. */
  max-width: calc(100cqw - 2 * var(--space-4));
  max-height: calc(100cqh - 120px);
  overflow-y: auto;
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
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--font-size-md);
  font-weight: 500;
}

.pop-loading {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--text-tertiary);
  font-size: var(--font-size-sm);
}

.pop-route {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}

.dropped {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin: 0;
  padding: var(--space-2);
  list-style: none;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-base);
}

.dropped-commit {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
  font-size: var(--font-size-xs);
}

.dropped-sha {
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.dropped-subject {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-primary);
}

.dropped-author {
  flex-shrink: 0;
  max-width: 40%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-tertiary);
}

.dropped-more {
  color: var(--text-tertiary);
}

.pop-text-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--space-2);
  margin-top: var(--space-1);
}

.link-button {
  padding: 0;
  border: none;
  background: none;
  color: var(--accent);
  font: inherit;
  font-size: var(--font-size-xs);
  cursor: pointer;
}

.link-button:hover {
  text-decoration: underline;
}

.pop-notice,
.pop-hint,
.pr-pop .form-error {
  margin: 0;
}

.pop-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
  margin-top: var(--space-1);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: the popover spans the modal. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .pr-pop {
    width: calc(100cqw - 2 * var(--space-4));
  }
}
</style>
