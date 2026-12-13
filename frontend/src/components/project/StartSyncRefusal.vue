<script setup lang="ts">
import { computed } from 'vue'
import type { UpstreamSyncRefusal } from '@/api/tasks'
import DocLink from '@/components/DocLink.vue'
import { sentence } from '@/components/pipeline/pipelineFormat'
import MrIcon from './MrIcon.vue'

// A task's start refused because, in a project whose changes land through
// pull requests, the sync from the upstream it waits for failed or was still
// running. It stays beside the start button, as a form's error does, with
// the two ways on: try the sync again, or start from the branch as it was
// last synced.
const props = defineProps<{
  refusal: UpstreamSyncRefusal
  // The branch the task's branch is made from.
  base: string
  busy: boolean
}>()

const emit = defineEmits<{
  retry: []
  startAnyway: []
}>()

const why = computed(() =>
  props.refusal.running
    ? 'Devpad is still syncing from the upstream.'
    : sentence(`Devpad couldn't sync from the upstream: ${props.refusal.reason || 'it gave no reason'}`),
)
</script>

<template>
  <div class="notice notice-warning sync-refusal" role="alert">
    <p class="sync-text">
      <MrIcon name="warning" :size="14" />
      <span>
        {{ why }} Devpad didn't start the agent, so that its branch starts from the upstream's latest
        <span class="mono">{{ base }}</span>.
        <DocLink topic="contributionProjects" label="Contribution projects" />
      </span>
    </p>
    <div class="sync-actions">
      <button type="button" class="btn btn-secondary btn-sm" :disabled="busy" @click="emit('retry')">
        <MrIcon name="retry" :size="13" />
        Retry
      </button>
      <button
        type="button"
        class="btn btn-secondary btn-sm"
        :disabled="busy"
        :title="`Start from ${base} as devpad last synced it`"
        @click="emit('startAnyway')"
      >
        <MrIcon name="play" :size="13" />
        Start anyway
      </button>
    </div>
  </div>
</template>

<style scoped src="./shared.css"></style>
<style scoped>
.sync-refusal {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.sync-text {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  margin: 0;
}

.sync-text .mr-icon {
  flex-shrink: 0;
  margin-top: 2px;
}

.sync-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding-left: calc(14px + var(--space-2));
}
</style>
