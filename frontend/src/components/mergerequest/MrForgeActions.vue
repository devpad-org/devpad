<script setup lang="ts">
import { computed } from 'vue'
import type { PullRequestComment } from '@/api/mergeRequests'
import MrIcon from '@/components/project/MrIcon.vue'
import { forgeLabel } from '@/utils/pullRequests'
import { fullTime, timeAgo } from '@/utils/time'
import { useMergeRequest } from './useMergeRequest'

// What can be done with a review or thread of the pull request: read it on
// the forge, and pick it to go back to the task's agent, which opens Send
// back with it ticked. A thread of a review picked goes with the review.
// It says when it was last sent.
const props = defineProps<{ comment: PullRequestComment; what: string }>()

const { mr, canSendBack, sendBackOpen, sendBackTaking, pickForSendBack } = useMergeRequest()

const forge = computed(() => forgeLabel(mr.value?.pullRequest?.host ?? ''))
const picked = computed(() => sendBackTaking.value.has(props.comment.id))
</script>

<template>
  <div class="forge-actions">
    <a class="forge-link" :href="comment.url" target="_blank" rel="noopener noreferrer">
      View on {{ forge }}
      <MrIcon name="external" :size="11" />
    </a>
    <span v-if="comment.sentAt" class="tag" :title="`Sent to the task's agent ${fullTime(comment.sentAt)}`">sent {{ timeAgo(comment.sentAt) }}</span>
    <button
      v-if="canSendBack && picked"
      type="button"
      class="btn btn-secondary btn-sm pick-button"
      :title="`The ${what} is picked to go back with Send back`"
      @click="sendBackOpen = true"
    >
      <MrIcon name="check" :size="13" />
      Picked
    </button>
    <button
      v-else-if="canSendBack"
      type="button"
      class="btn btn-secondary btn-sm pick-button"
      :title="`Pick the ${what} for Send back, which quotes it to the task's agent`"
      @click="pickForSendBack(comment.id)"
    >
      <MrIcon name="send" :size="13" />
      Send to agent
    </button>
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.forge-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-size: var(--font-size-xs);
}

.forge-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--accent);
  text-decoration: none;
}

.forge-link:hover {
  text-decoration: underline;
}

.pick-button {
  margin-left: auto;
}
</style>
