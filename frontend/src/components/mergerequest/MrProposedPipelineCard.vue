<script setup lang="ts">
import { computed } from 'vue'
import DocLink from '@/components/DocLink.vue'
import MrIcon from '@/components/project/MrIcon.vue'
import PipelineView from '@/components/pipeline/PipelineView.vue'
import { PIPELINE_COPY } from '@/components/pipeline/pipelineCopy'
import { shortSha } from './format'
import { useMergeRequest } from './useMergeRequest'

// The pipeline the merge request's change proposes: when it touches the
// pipeline file, devpad runs the jobs of the file as the change leaves it,
// on the branch merged onto the target, apart from the merge request's own
// pipeline. Nothing here keeps the merge request from merging; the server
// counts none of it. Once the merge request can no longer merge, merged
// or closed or into a branch no longer protected, the card keeps the
// latest proposed pipeline of its last head, as the Pipeline card keeps
// its own, which the server sends only when one ran.
const { mr, projectId, isOpen, pipelines } = useMergeRequest()
const { status, proposed, proposedShown, proposedStale, proposedStarting, proposedStartError } = pipelines
// Whether the server still reads the change against its target.
const open = computed(() => !!status.value?.open)
// Whether a start would run the jobs the change proposes, as the server
// says: nothing runs once it can't merge, nor for a change that removes
// the pipeline file, that doesn't merge onto its target, or that proposes
// the jobs the merge request's own pipeline runs.
const runnable = computed(() => !!proposed.value?.runnable)
// What the card says the pipeline is: run as the change proposes it now,
// or, once nothing runs here, the latest that ran, of the merge request
// merged or closed, or open into a branch no longer protected.
const explain = computed(() => {
  const p = proposed.value
  const target = mr.value?.targetBranch ?? ''
  if (!p) return ''
  if (open.value) return PIPELINE_COPY.proposedExplain(p.file, target)
  return isOpen.value ? PIPELINE_COPY.proposedUnprotected(p.configPath, target) : PIPELINE_COPY.proposedEnded(p.configPath, target)
})
const showingNoResult = computed(() => {
  const p = proposed.value
  return !!p?.noResult && proposedShown.value?.id === p.noResult.pipeline.id
})

function started() {
  void pipelines.load()
}
</script>

<template>
  <section v-if="mr && proposed" class="card proposed-card" aria-label="Proposed pipeline">
    <div class="card-header">
      <span class="card-header-text">
        <strong>Proposed pipeline</strong>
        <span class="note">{{ PIPELINE_COPY.proposedNote }}</span>
        <DocLink topic="proposedPipeline" label="Proposed pipelines" />
      </span>
      <span class="card-header-end">
        <button
          v-if="runnable"
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="proposedStarting"
          :title="`Run the jobs this change proposes on this branch merged onto ${mr.targetBranch}`"
          @click="pipelines.startProposed"
        >
          <MrIcon name="play" :size="12" />
          {{ proposedStarting ? 'Starting…' : proposedShown ? 'Run proposed pipeline again' : 'Run proposed pipeline' }}
        </button>
      </span>
    </div>
    <div class="card-body">
      <p class="explain">{{ explain }}</p>
      <p v-if="proposedStartError" class="notice notice-error">{{ proposedStartError }}</p>
      <p v-if="proposed.removed" class="notice notice-info">{{ PIPELINE_COPY.proposedRemoved(mr.targetBranch) }}</p>
      <p v-else-if="proposed.conflict" class="notice notice-warning">{{ PIPELINE_COPY.proposedConflict(mr.targetBranch) }}</p>
      <p v-else-if="proposed.sameJobs" class="notice notice-info">{{ PIPELINE_COPY.proposedSameJobs(mr.targetBranch) }}</p>
      <template v-else>
        <!-- The pipeline shown may be of older commits, which parsed. -->
        <p v-if="proposed.invalid && !proposed.current" class="notice notice-error">{{ proposed.invalid }}</p>
        <p v-if="showingNoResult && proposed.noResult" class="notice" :class="proposed.noResult.pipeline.status === 'cancelled' ? 'notice-warning' : 'notice-error'">
          {{ proposed.noResult.reason }}
        </p>
        <p v-if="proposedStale && proposedShown" class="notice notice-warning">
          This proposed pipeline tested <span class="mono">{{ shortSha(proposedShown.headSha) }}</span> onto {{ proposedShown.targetBranch }} at
          <span class="mono">{{ shortSha(proposedShown.targetSha) }}</span>; now it is <span class="mono">{{ shortSha(proposed.headSha) }}</span> onto
          {{ mr.targetBranch }} at <span class="mono">{{ shortSha(proposed.targetSha) }}</span>.
        </p>
        <PipelineView
          v-if="proposedShown"
          :key="proposedShown.id"
          :project-id="projectId"
          :pipeline-id="proposedShown.id"
          :active="true"
          :offer-run-again="runnable"
          compact
          @started="started"
        />
        <p v-else class="muted empty">{{ proposed.automatic ? PIPELINE_COPY.proposedNoneAutomatic : PIPELINE_COPY.proposedNone(mr.targetBranch) }}</p>
      </template>
    </div>
  </section>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.card-header-text {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.note {
  color: var(--text-tertiary);
  font-size: var(--font-size-xs);
}

.card-header-end .btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}

.card-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.card-body .notice {
  margin: 0;
}

.explain {
  margin: 0;
  color: var(--text-secondary);
  font-size: var(--font-size-sm);
}

.empty {
  margin: 0;
  color: var(--text-tertiary);
  font-size: var(--font-size-sm);
}
</style>
