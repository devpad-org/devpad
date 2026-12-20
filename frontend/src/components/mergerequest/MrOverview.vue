<script setup lang="ts">
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'
import { fullTime, timeAgo } from '@/utils/time'
import MrActivity from './MrActivity.vue'
import MrLookClosely from './MrLookClosely.vue'
import MrMergeCard from './MrMergeCard.vue'
import MrPipelineCard from './MrPipelineCard.vue'
import MrProposedPipelineCard from './MrProposedPipelineCard.vue'
import MrPullRequestCard from './MrPullRequestCard.vue'
import MrSidebar from './MrSidebar.vue'
import { useMergeRequest } from './useMergeRequest'

// The Overview section: description, the look-closely mark, merge widget,
// the pull request it became, pipelines and activity, with the details sidebar beside them. Each
// column scrolls on its own.
const { mr } = useMergeRequest()
</script>

<template>
  <div v-if="mr" class="overview">
    <div class="main-col">
      <section class="field">
        <div class="field-head">
          <h3 class="form-label">Description</h3>
          <span class="field-head-end muted" :title="fullTime(mr.createdAt)">{{ timeAgo(mr.createdAt) }}</span>
        </div>
        <div class="description">
          <MarkdownMessage v-if="mr.description" :content="mr.description" literal-html />
          <p v-else class="muted">No description provided.</p>
        </div>
      </section>

      <MrLookClosely />
      <MrMergeCard />
      <MrPullRequestCard />
      <MrPipelineCard />
      <MrProposedPipelineCard />
      <MrActivity />
    </div>

    <MrSidebar />
  </div>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="@/components/project/taskModal.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.overview {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 300px;
  grid-template-rows: minmax(0, 1fr);
  flex: 1;
  min-height: 0;
}

.main-col {
  overflow-y: auto;
}

/* The column scrolls rather than squeezing its sections: a card that clips
   its content, like the merge card, would otherwise shrink to nothing once
   the activity outgrows the column. */
.main-col > :deep(*) {
  flex-shrink: 0;
}

.field-head-end {
  font-size: var(--font-size-xs);
}

.description {
  font-size: var(--font-size-sm);
}

.muted {
  color: var(--text-tertiary);
}

/* The modal, not the window, decides the layout: on a phone it is the
   screen, and the body scrolls as one. */
@container (max-width: 900px) {
  .overview {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: none;
    flex: none;
  }

  .main-col {
    overflow: visible;
    padding-left: var(--space-4);
    padding-right: var(--space-4);
  }
}
</style>
