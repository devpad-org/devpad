<script setup lang="ts">
import { ref } from 'vue'
import type { WorkStep } from '@/components/ide/aiTranscript'
import { toolGroupRow } from '@/components/ide/aiToolDisplay'
import AiApprovalCard from '@/components/ide/AiApprovalCard.vue'
import AiStepRow from '@/components/ide/AiStepRow.vue'
import AiToolRow from '@/components/ide/AiToolRow.vue'
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'

// A run of an agent's work between what it says: its thinking, its tool
// calls and the approvals it was given, one line each, down a rail.
defineProps<{
  steps: WorkStep[]
  // The run is still writing the last step.
  live?: boolean
}>()

const open = ref<Set<string>>(new Set())

function toggle(key: string) {
  const next = new Set(open.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  open.value = next
}

// A thought in one line: where it begins, with Markdown's marks left out.
function thoughtPreview(content: string): string {
  for (const line of content.split('\n')) {
    const plain = plainLine(line)
    if (plain) return plain.slice(0, 200)
  }
  return ''
}

function plainLine(line: string): string {
  return line
    .replace(/^\s*(#{1,6}|>|[-*+]|\d+[.)])\s+/, '')
    .replace(/(\*\*|__|`)/g, '')
    .trim()
}
</script>

<template>
  <ol class="steps">
    <li v-for="(step, index) in steps" :key="step.key" class="steps-item">
      <AiStepRow
        v-if="step.type === 'thinking'"
        icon="thought"
        :verb="live && index === steps.length - 1 ? 'Thinking' : 'Thought'"
        :target="thoughtPreview(step.segment.content)"
        :state="live && index === steps.length - 1 ? 'running' : 'done'"
        :open="open.has(step.key)"
        expandable
        @toggle="toggle(step.key)"
      >
        <MarkdownMessage v-if="open.has(step.key)" class="prose thought" :content="step.segment.content" />
      </AiStepRow>
      <AiApprovalCard v-else-if="step.type === 'approval'" :segment="step.segment" />
      <AiStepRow
        v-else-if="step.type === 'notice'"
        icon="agent"
        verb="devpad told it"
        :target="step.segment.content"
        :open="open.has(step.key)"
        expandable
        @toggle="toggle(step.key)"
      >
        <p v-if="open.has(step.key)" class="notice">{{ step.segment.content }}</p>
      </AiStepRow>
      <AiToolRow v-else-if="step.group.tools.length === 1" :tool="step.group.tools[0]" />
      <AiStepRow
        v-else
        v-bind="toolGroupRow(step.group)"
        :open="open.has(step.key)"
        expandable
        @toggle="toggle(step.key)"
      >
        <ol v-if="open.has(step.key)" class="steps steps--nested">
          <li v-for="tool in step.group.tools" :key="tool.toolCallId" class="steps-item">
            <AiToolRow :tool="tool" />
          </li>
        </ol>
      </AiStepRow>
    </li>
  </ol>
</template>

<style scoped src="@/components/ide/aiProse.css"></style>
<style scoped>
.steps {
  display: flex;
  flex-direction: column;
  margin: 0;
  padding: 0;
  list-style: none;
}

.steps-item {
  position: relative;
  min-width: 0;
}

/* The rail: a hairline from each step's icon down to the next one's. */
.steps-item:not(:last-child)::before {
  content: '';
  position: absolute;
  top: 23px;
  bottom: -3px;
  left: 7.5px;
  width: 1px;
  background: var(--border-subtle);
}

.steps--nested {
  padding-top: 2px;
}

/* A thought, opened: the model's working notes, set quieter than a reply. */
.prose.thought {
  max-height: min(50vh, 360px);
  padding: 2px var(--space-3) 2px 0;
  overflow-y: auto;
  color: var(--text-tertiary);
  font-size: var(--chat-small);
}

.thought :deep(strong),
.thought :deep(h1),
.thought :deep(h2),
.thought :deep(h3),
.thought :deep(h4) {
  color: var(--text-secondary);
  font-size: 1em;
}

/* What devpad told the model, opened: its words in full. */
.notice {
  margin: 0;
  padding: 2px var(--space-3) 2px 0;
  color: var(--text-secondary);
  font-size: var(--chat-small);
  line-height: 1.55;
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts, where rows are taller. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .steps-item:not(:last-child)::before {
    top: 26px;
  }
}
</style>
