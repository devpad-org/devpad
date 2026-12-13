<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { plural } from './format'
import { useMergeRequest } from './useMergeRequest'

// The Send back button and the popover that starts the task's agent again
// on the feedback for the current commit, with a note from the user.
// Escape closes it through the modal, which knows what is on top.
const { mr, busy, sendBackOpen, sendBackNote, sendBackError, sendBackReviews, openThreads, pullRequestBranch, sendBack } = useMergeRequest()

const box = ref<HTMLElement | null>(null)
const input = ref<HTMLTextAreaElement | null>(null)

// Feedback the agent gets without a note: reviews of this commit, or threads left open.
const hasFeedback = computed(() => sendBackReviews.value.length > 0 || openThreads.value.length > 0)

watch(sendBackOpen, (open) => {
  sendBackError.value = ''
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
        <p v-if="hasFeedback" class="form-hint pop-hint">
          The agent gets
          <template v-if="sendBackReviews.length">the {{ plural(sendBackReviews.length, 'review') }} of this commit</template>
          <template v-if="sendBackReviews.length && openThreads.length"> and </template>
          <template v-if="openThreads.length">the {{ plural(openThreads.length, 'open thread') }}</template>, and can read and
          reply to every comment. Resolved threads are left out.
        </p>
        <p v-else class="form-hint pop-hint">
          Nothing on this commit has been reviewed yet, so tell the agent what to change. It can read and reply to every earlier comment.
        </p>
        <textarea
          ref="input"
          v-model="sendBackNote"
          class="form-input form-textarea"
          rows="4"
          :placeholder="hasFeedback ? 'Anything to add? (optional, Markdown)' : 'What should the agent change? (Markdown)'"
          aria-label="Note for the agent"
          @keydown.meta.enter.prevent="sendBack"
          @keydown.ctrl.enter.prevent="sendBack"
        />
        <p class="form-hint pop-hint">Your note stays on the merge request as a comment.</p>
        <p v-if="sendBackError" class="form-error">{{ sendBackError }}</p>
        <div class="pop-actions">
          <button class="btn btn-secondary btn-sm" @click="sendBackOpen = false">Cancel</button>
          <button class="btn btn-primary btn-sm" :disabled="busy" @click="sendBack">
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
  width: 400px;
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
