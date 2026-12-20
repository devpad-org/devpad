<script setup lang="ts">
import { computed } from 'vue'
import type { PullRequestComment } from '@/api/mergeRequests'
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import { fullTime, timeAgo } from '@/utils/time'
import { forgeAuthor } from './format'

// One comment of the pull request on its forge: who wrote it and whose
// they are (a maintainer, your own account, an app), when, and what it
// says, shown only as text. It is the forge's, so it can't be edited or
// answered here.
const props = defineProps<{ comment: PullRequestComment; reply?: boolean }>()

// Edited on the forge after it was written.
const edited = computed(() => Date.parse(props.comment.updatedAt) - Date.parse(props.comment.createdAt) > 60_000)
</script>

<template>
  <div class="note" :class="{ 'note-reply': reply }">
    <div class="note-meta">
      <span class="avatar avatar-sm avatar-forge">
        <MrIcon :name="comment.bot ? 'bot' : 'user'" :size="11" />
      </span>
      <strong class="note-author">{{ forgeAuthor(comment) }}</strong>
      <span v-if="comment.own" class="tag" title="Your own account on the forge, which opened the pull request">you</span>
      <span v-else-if="comment.maintainer" class="tag tag-maintainer" title="One of the upstream's own people">maintainer</span>
      <span v-if="comment.bot" class="tag" title="An app's account">bot</span>
      <span class="muted" :title="fullTime(comment.createdAt)">{{ timeAgo(comment.createdAt) }}</span>
      <span v-if="edited" class="muted" :title="`Edited ${fullTime(comment.updatedAt)}`">&middot; edited</span>
    </div>
    <MarkdownMessage v-if="comment.body" :content="comment.body" literal-html />
    <p v-else class="muted empty-body">No text.</p>
    <p v-if="comment.bodyCut" class="form-hint cut-hint">
      It goes on past what devpad keeps:
      <a :href="comment.url" target="_blank" rel="noopener noreferrer">read the rest on the forge</a>.
    </p>
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.note {
  padding: var(--space-2) var(--space-3);
  font-size: var(--font-size-sm);
}

.note-reply {
  border-top: 0.5px solid var(--border-hairline);
  background: color-mix(in srgb, var(--bg-raised) 45%, transparent);
}

.note-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-bottom: var(--space-1);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.note-author {
  font-weight: 500;
  color: var(--text-primary);
}

.empty-body,
.cut-hint {
  margin: 0;
}

.cut-hint a {
  color: var(--accent);
}

.muted {
  color: var(--text-tertiary);
}
</style>
