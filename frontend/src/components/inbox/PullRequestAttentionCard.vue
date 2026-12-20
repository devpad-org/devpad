<script setup lang="ts">
import type { PullRequestAttention } from '@/api/mergeRequests'
import { pullRequestNeedTitle } from '@/utils/pullRequests'
import { fullTime, timeAgo } from '@/utils/time'

// A pull request something happened to upstream that needs you: a
// maintainer approved it or asked for changes, or it closed, or it merged
// without commits of its merge request. Opening the merge request is
// seeing it.
const props = defineProps<{ item: PullRequestAttention }>()
const emit = defineEmits<{ 'open-merge-request': [id: number] }>()

function when(): string {
  const pr = props.item.pullRequest
  return pr.endedAt ?? pr.checkedAt ?? pr.openedAt
}
</script>

<template>
  <div class="pr-item">
    <div class="pr-item-header">
      <div class="pr-item-source">
        <span class="pr-item-kind">{{ pullRequestNeedTitle(item.pullRequest) }}</span>
        <span class="meta-row">
          <span>!{{ item.mergeRequestId }}</span>
          <span>&middot;</span>
          <span>#{{ item.pullRequest.number }} on {{ item.pullRequest.repo }}</span>
          <span>&middot;</span>
          <span :title="fullTime(when())">{{ timeAgo(when()) }}</span>
        </span>
      </div>
      <div class="pr-item-links">
        <button class="btn btn-secondary btn-sm" @click="emit('open-merge-request', item.mergeRequestId)">Open merge request</button>
        <a class="btn btn-secondary btn-sm" :href="item.pullRequest.url" target="_blank" rel="noopener noreferrer">Pull request</a>
      </div>
    </div>
    <p class="pr-item-title">{{ item.title }}</p>
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped>
.pr-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  min-width: 0;
  padding: var(--space-4);
  background: var(--bg-elevated);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-lg);
}

.pr-item-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-3);
}

.pr-item-source {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.pr-item-kind {
  font-size: var(--font-size-sm);
  font-weight: 500;
  color: var(--attention);
}

.pr-item-links {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.pr-item-title {
  margin: 0;
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}
</style>
