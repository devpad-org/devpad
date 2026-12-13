<script setup lang="ts">
import { computed } from 'vue'
import MrIcon from '@/components/project/MrIcon.vue'
import MrForgeActions from './MrForgeActions.vue'
import MrForgeNote from './MrForgeNote.vue'
import type { ForgeThread } from './useMergeRequest'

// A thread of the pull request on its forge: on a line of a file, a whole
// file, or the pull request as a whole, with its replies. It is shown as
// the forge has it, and answered only there.
const props = defineProps<{ thread: ForgeThread }>()

const root = computed(() => props.thread.root)
</script>

<template>
  <article class="forge-thread">
    <div v-if="root.kind === 'line'" class="thread-location">
      <MrIcon name="file" :size="12" />
      <span class="mono ellipsis" :title="root.path">{{ root.path || 'A file devpad can\'t name' }}</span>
      <span v-if="root.line" class="line-chip" :title="root.oldSide ? 'A line of the file as it was before the change' : undefined">
        {{ root.oldSide ? 'old ' : '' }}L{{ root.line }}
      </span>
      <span v-if="root.outdated" class="tag tag-outdated" title="The lines it was left on have changed since">outdated</span>
      <span v-if="root.resolved" class="tag tag-resolved" title="Resolved on the forge">resolved</span>
    </div>
    <MrForgeNote :comment="root" />
    <MrForgeNote v-for="r in thread.replies" :key="r.id" :comment="r" reply />
    <div class="thread-footer">
      <span v-if="root.kind !== 'line' && root.resolved" class="tag tag-resolved" title="Resolved on the forge">resolved</span>
      <MrForgeActions :comment="root" what="thread" class="thread-actions" />
    </div>
  </article>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.forge-thread {
  background: var(--bg-elevated);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  overflow: hidden;
}

.thread-location {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 5px var(--space-3);
  background: var(--bg-raised);
  border-bottom: 0.5px solid var(--border-hairline);
  color: var(--text-secondary);
  font-size: var(--font-size-sm);
}

.thread-location .mono {
  min-width: 0;
}

.thread-footer {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-3);
  border-top: 0.5px solid var(--border-hairline);
  background: color-mix(in srgb, var(--bg-raised) 45%, transparent);
}

.thread-actions {
  flex: 1;
}
</style>
