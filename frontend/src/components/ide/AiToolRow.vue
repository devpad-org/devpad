<script setup lang="ts">
import { computed, inject, ref } from 'vue'
import {
  hasToolDetail,
  projectRefs,
  toolDetail,
  toolRow,
  type ProjectRef,
  type ToolDisplaySegment,
} from '@/components/ide/aiToolDisplay'
import { ideShellKey } from '@/components/ide/ideShell'
import AiImageAttachments, { storedImageItems } from '@/components/ide/AiImageAttachments.vue'
import AiStepRow from '@/components/ide/AiStepRow.vue'
import { useActiveProjectStore } from '@/stores/activeProject'

// One tool call: a row saying what it did, which opens onto what it was
// given and what came back.
const props = defineProps<{ tool: ToolDisplaySegment }>()

const open = ref(false)
const row = computed(() => toolRow(props.tool))
const expandable = computed(() => hasToolDetail(props.tool))
const detail = computed(() => (open.value ? toolDetail(props.tool) : null))

// In the project shell, tasks and merge requests that project tools mention
// open in place, each in its modal.
const shell = inject(ideShellKey, null)
const projectStore = useActiveProjectStore()
const refs = computed(() => (shell ? projectRefs(props.tool) : []))

function openRef(ref: ProjectRef) {
  if (ref.kind === 'task') projectStore.selectedTaskId = ref.id
  else projectStore.selectedMergeRequestId = ref.id
}

const DIFF_SIGNS = { add: '+', del: '−', context: ' ', gap: ' ' } as const
</script>

<template>
  <AiStepRow
    :icon="row.icon"
    :verb="row.verb"
    :target="row.target"
    :code="row.code"
    :meta="row.meta"
    :state="row.state"
    :open="open"
    :expandable="expandable"
    @toggle="open = !open"
  >
    <template v-if="detail">
      <div v-if="detail.input" class="detail-block">
        <div class="detail-label">{{ detail.input.label }}</div>
        <pre class="detail-text" :class="{ 'detail-text--prose': !detail.input.code }">{{ detail.input.text }}</pre>
      </div>
      <div v-if="detail.diff" class="detail-block">
        <div class="detail-text detail-diff" role="group" aria-label="Changes">
          <div v-for="(line, index) in detail.diff" :key="index" class="diff-line" :class="`diff-line--${line.kind}`">
            <span class="diff-sign" aria-hidden="true">{{ DIFF_SIGNS[line.kind] }}</span>
            <span class="diff-text">{{ line.text }}</span>
          </div>
        </div>
      </div>
      <div v-if="detail.output" class="detail-block">
        <div class="detail-label">{{ detail.output.label }}</div>
        <pre class="detail-text" :class="{ 'detail-text--error': detail.output.error }">{{ detail.output.text }}</pre>
      </div>
      <AiImageAttachments v-if="tool.images?.length" class="detail-block" :items="storedImageItems(tool.images)" />
      <div v-if="refs.length > 0" class="detail-block detail-refs">
        <button
          v-for="projectRef in refs"
          :key="`${projectRef.kind}-${projectRef.id}`"
          type="button"
          class="detail-ref"
          :title="projectRef.kind === 'task' ? 'Open the task' : 'Open the merge request'"
          @click="openRef(projectRef)"
        >
          {{ projectRef.label }}
        </button>
      </div>
    </template>
  </AiStepRow>
</template>

<style scoped>
.detail-block + .detail-block {
  margin-top: var(--space-2);
}

.detail-label {
  margin-bottom: var(--space-1);
  color: var(--text-tertiary);
  font-size: var(--chat-micro);
  line-height: 1.3;
}

.detail-text {
  max-height: min(42vh, 300px);
  margin: 0;
  padding: var(--space-2) 10px;
  overflow: auto;
  border: 0.5px solid var(--border-hairline);
  border-radius: var(--radius-md);
  background: var(--bg-base);
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
  line-height: 1.6;
  tab-size: 2;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.detail-text--prose {
  font-family: var(--font-sans);
  font-size: var(--chat-small);
}

/* A failure is marked by its frame; its text stays as easy to read. */
.detail-text--error {
  border-color: var(--error-border);
}

.detail-diff {
  padding: var(--space-1) 0;
  white-space: normal;
}

.diff-line {
  display: flex;
  min-height: 1.6em;
  padding: 0 10px 0 0;
}

.diff-sign {
  flex-shrink: 0;
  width: 24px;
  color: var(--text-dim);
  text-align: center;
  user-select: none;
}

.diff-text {
  min-width: 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.diff-line--context {
  color: var(--text-tertiary);
}

.diff-line--add {
  background: var(--editor-diff-inserted);
  color: var(--text-primary);
}

.diff-line--add .diff-sign {
  color: var(--success);
}

.diff-line--del {
  background: var(--editor-diff-removed);
  color: var(--text-primary);
}

.diff-line--del .diff-sign {
  color: var(--error);
}

/* Between two edits, or the note of lines left out. */
.diff-line--gap {
  min-height: var(--space-2);
  color: var(--text-tertiary);
}

.detail-refs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.detail-ref {
  max-width: 100%;
  padding: 2px var(--space-2);
  overflow: hidden;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  color: var(--accent);
  font-size: var(--chat-micro);
  line-height: 1.5;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: background var(--transition-fast), border-color var(--transition-fast);
}

.detail-ref:hover {
  border-color: var(--accent-border);
  background: var(--accent-glow);
}
</style>
