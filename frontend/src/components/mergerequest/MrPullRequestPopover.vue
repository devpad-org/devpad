<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import DocLink from '@/components/DocLink.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { shortSha } from './format'
import { useMergeRequest } from './useMergeRequest'

// The Open pull request button and the popover that pushes the merge
// request's branch, at the head it showed when it opened, to your fork or
// the upstream, and opens a pull request on the upstream from it. Its title
// and description start from the merge request's, for you to edit first:
// maintainers and anyone who can see the upstream read them. One longer
// than the forge takes, as a long merge request's can be, is said beside it
// and can't be sent. Escape closes it through the modal, which knows what
// is on top.
const {
  mr,
  busy,
  pullRequestOpen,
  pullRequestDraft,
  pullRequestLoading,
  pullRequestRead,
  pullRequestHead,
  pullRequestTitle,
  pullRequestBody,
  pullRequestAsDraft,
  pullRequestError,
  pullRequestTitleProblem,
  pullRequestBodyProblem,
  pullRequestWarnings,
  openPullRequest,
} = useMergeRequest()

const props = defineProps<{
  // The button is the main action where it stands, as on the merge card of
  // a contribution project.
  primary?: boolean
}>()

const box = ref<HTMLElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)

const target = computed(() => pullRequestDraft.value?.target ?? null)
const ready = computed(() => Boolean(target.value?.ready))
// The merge request has moved since the popover opened, so the commit it
// would push isn't the one it shows now.
const moved = computed(() => Boolean(mr.value && pullRequestHead.value && mr.value.headSha !== pullRequestHead.value))
// It opens only once what it shows was read for the head it pushes, and
// with a title and description the forge would be sent.
const canOpen = computed(
  () =>
    ready.value &&
    pullRequestRead.value &&
    !moved.value &&
    pullRequestTitle.value.trim() !== '' &&
    !pullRequestTitleProblem.value &&
    !pullRequestBodyProblem.value,
)

watch(pullRequestOpen, (open) => {
  if (open) void nextTick(() => titleInput.value?.focus())
})

function onDocumentPointer(e: PointerEvent) {
  if (pullRequestOpen.value && box.value && !box.value.contains(e.target as Node)) pullRequestOpen.value = false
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
      :aria-expanded="pullRequestOpen"
      @click="pullRequestOpen = !pullRequestOpen"
    >
      <MrIcon name="external" :size="props.primary ? 14 : 13" />
      Open pull request
    </button>
    <Transition name="pop">
      <div v-if="pullRequestOpen && mr" class="pr-pop" role="dialog" aria-labelledby="mr-pr-title">
        <div class="pop-header">
          <span id="mr-pr-title" class="pop-title">
            Open a pull request
            <DocLink topic="pullRequests" label="Pull requests" />
          </span>
          <button class="icon-button" aria-label="Close" @click="pullRequestOpen = false">
            <MrIcon name="close" :size="14" />
          </button>
        </div>

        <div v-if="pullRequestLoading && !target" class="pop-loading">
          <span class="spinner spinner-sm" />
          Reading where it goes…
        </div>

        <template v-if="target">
          <p v-if="!ready" class="notice notice-warning notice-row pop-notice">
            <MrIcon name="warning" :size="13" />
            <span>{{ target.problem }}</span>
          </p>
          <p v-else class="pop-route">
            Pushes <span class="mono">{{ mr.sourceBranch }}</span> at <span class="mono">{{ shortSha(pullRequestHead) }}</span> to
            <a class="mono pop-link" :href="target.headRepoUrl" target="_blank" rel="noopener noreferrer">{{ target.headRepo }}</a
            ><template v-if="!target.viaFork">, the upstream itself,</template> and opens a pull request on
            <a class="mono pop-link" :href="target.repoUrl" target="_blank" rel="noopener noreferrer">{{ target.repo }}</a>
            into <span class="mono">{{ mr.targetBranch }}</span>.
          </p>
          <p v-if="moved" class="notice notice-warning notice-row pop-notice">
            <MrIcon name="warning" :size="13" />
            <span>The merge request has moved to {{ shortSha(mr.headSha) }} since this opened. Close it and open it again to push that.</span>
          </p>
          <ul v-if="ready && pullRequestWarnings.length" class="pop-warnings">
            <li v-for="w in pullRequestWarnings" :key="w" class="notice notice-warning notice-row pop-notice">
              <MrIcon name="alert" :size="13" />
              <span>{{ w }}</span>
            </li>
          </ul>

          <label class="form-label" for="mr-pr-title-input">Title</label>
          <input
            id="mr-pr-title-input"
            ref="titleInput"
            v-model="pullRequestTitle"
            class="form-input"
            type="text"
            :maxlength="target.titleMax || undefined"
            :aria-invalid="pullRequestTitleProblem ? true : undefined"
            autocomplete="off"
          />
          <p v-if="pullRequestTitleProblem" class="form-error">{{ pullRequestTitleProblem }}</p>
          <label class="form-label" for="mr-pr-body">Description</label>
          <textarea
            id="mr-pr-body"
            v-model="pullRequestBody"
            class="form-input form-textarea"
            rows="8"
            placeholder="Markdown"
            :aria-invalid="pullRequestBodyProblem ? true : undefined"
          />
          <p v-if="pullRequestBodyProblem" class="form-error">{{ pullRequestBodyProblem }}</p>
          <p v-if="pullRequestDraft?.issue" class="form-hint pop-hint">
            <span class="mono">Fixes #{{ pullRequestDraft.issue }}</span> closes the issue the task was made from once the pull request merges.
          </p>
          <label class="form-check">
            <input v-model="pullRequestAsDraft" type="checkbox" />
            Open as a draft
          </label>
          <p v-if="ready" class="form-hint pop-hint">
            Anyone who can see <span class="mono">{{ target.repo }}</span> can read it. Devpad opens it with your {{ target.label }} account
            <span class="mono">{{ target.login }}</span>.
          </p>
        </template>

        <p v-if="pullRequestError" class="form-error">{{ pullRequestError }}</p>
        <div class="pop-actions">
          <button class="btn btn-secondary btn-sm" @click="pullRequestOpen = false">Cancel</button>
          <button class="btn btn-primary btn-sm" :disabled="busy || !canOpen" @click="openPullRequest">
            <span v-if="busy" class="spinner spinner-sm" />
            <MrIcon v-else name="external" :size="13" />
            {{ busy ? 'Opening…' : 'Open pull request' }}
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

.pop-link {
  color: var(--accent);
  text-decoration: none;
}

.pop-link:hover {
  text-decoration: underline;
}

.pop-warnings {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin: 0;
  padding: 0;
  list-style: none;
}

.pop-notice,
.pop-hint,
.pr-pop .form-error {
  margin: 0;
}

.pr-pop .form-label {
  margin-top: var(--space-1);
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
