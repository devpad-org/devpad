<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import type { UserQuestionAnswer } from '@/api/ai'
import {
  turnBlocks,
  turnLayout,
  type ApprovalSegment,
  type DisplayMessage,
  type QuestionSegment,
} from '@/components/ide/aiTranscript'
import { summarizeWork } from '@/components/ide/aiToolDisplay'
import AiApprovalCard from '@/components/ide/AiApprovalCard.vue'
import AiMessageCopyButton from '@/components/ide/AiMessageCopyButton.vue'
import AiQuestionCard from '@/components/ide/AiQuestionCard.vue'
import AiWorkSteps from '@/components/ide/AiWorkSteps.vue'
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'

// One reply of the assistant: what it wrote, set as text on the page, with
// its thinking and tool calls as quiet lines between. Once the reply is
// over, the work that led to its answer can fold into one line.
const props = defineProps<{
  message: DisplayMessage
  // A run is still writing this reply.
  live?: boolean
  // When that run started, in milliseconds since the epoch.
  startedAt?: number | null
}>()

const emit = defineEmits<{
  (e: 'approve', segment: ApprovalSegment, approved: boolean): void
  (e: 'answered', segment: QuestionSegment, answers: UserQuestionAnswer[]): void
  (e: 'question-error', segment: QuestionSegment, message: string): void
  (e: 'toggle-fold'): void
}>()

const blocks = computed(() => turnBlocks(props.message))
const layout = computed(() => turnLayout(blocks.value))
const foldable = computed(() => !props.live && layout.value.foldable)
const folded = computed(() => foldable.value && props.message.folded)
const shown = computed(() => (folded.value ? layout.value.answer : blocks.value))

const summary = computed(() => {
  const work = summarizeWork(layout.value.tools)
  const steps = layout.value.steps
  return { steps: `${steps} ${steps === 1 ? 'step' : 'steps'}`, parts: work.parts.slice(0, 3).join(', '), failed: work.failed }
})

// What the run is doing, in a word, under the reply it is writing. The
// steps above say what it is working on; this says that it still is.
const phase = computed<{ label: string; waiting: boolean } | null>(() => {
  if (!props.live) return null
  const segments = props.message.segments
  const waiting = segments.find(
    (seg) => (seg.type === 'approval' || seg.type === 'question') && seg.status === 'pending',
  )
  if (waiting) {
    return { label: waiting.type === 'approval' ? 'Waiting for your approval' : 'Waiting for your answer', waiting: true }
  }
  const shown = segments.filter((seg) => seg.type !== 'plan')
  const last = shown[shown.length - 1]
  return { label: last?.type === 'text' ? 'Writing' : 'Working', waiting: false }
})

const now = ref(Date.now())
let ticker: number | null = null

function stopTicker() {
  if (ticker !== null) clearInterval(ticker)
  ticker = null
}

watch(
  () => props.live,
  (live) => {
    stopTicker()
    if (!live) return
    now.value = Date.now()
    ticker = window.setInterval(() => (now.value = Date.now()), 1000)
  },
  { immediate: true },
)

onUnmounted(stopTicker)

const elapsed = computed(() => {
  if (!props.startedAt) return ''
  const seconds = Math.max(0, Math.floor((now.value - props.startedAt) / 1000))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${String(seconds % 60).padStart(2, '0')}s`
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, '0')}m`
})
</script>

<template>
  <article v-if="live || blocks.length > 0" class="turn" :class="{ 'turn--live': live }" aria-label="Assistant">
    <button
      v-if="foldable"
      type="button"
      class="turn-fold"
      :class="{ 'turn-fold--open': !folded }"
      :aria-expanded="!folded"
      :title="folded ? 'Show the work behind this reply' : 'Hide the work behind this reply'"
      @click="emit('toggle-fold')"
    >
      <svg class="turn-fold-chevron" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="m9 6 6 6-6 6" />
      </svg>
      <span class="turn-fold-steps">{{ summary.steps }}</span>
      <span v-if="summary.parts" class="turn-fold-parts">{{ summary.parts }}</span>
      <span v-if="summary.failed > 0" class="turn-fold-failed">{{ summary.failed }} failed</span>
    </button>

    <template v-for="block in shown" :key="block.key">
      <MarkdownMessage v-if="block.type === 'prose'" class="prose turn-block" :content="block.content" />
      <AiWorkSteps
        v-else-if="block.type === 'steps'"
        class="turn-block"
        :steps="block.steps"
        :live="live && block === blocks[blocks.length - 1]"
      />
      <AiApprovalCard
        v-else-if="block.type === 'approval'"
        class="turn-block"
        :segment="block.segment"
        @resolve="emit('approve', block.segment, $event)"
      />
      <AiQuestionCard
        v-else-if="block.type === 'question'"
        class="turn-block"
        :request="block.segment.request"
        :status="block.segment.status"
        :answers="block.segment.answers"
        :error="block.segment.error"
        @answered="emit('answered', block.segment, $event)"
        @error="emit('question-error', block.segment, $event)"
      />
      <p v-else class="turn-error turn-block" role="alert">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M3 12a9 9 0 1 0 18 0a9 9 0 1 0-18 0" />
          <path d="M12 8v4.5" />
          <path d="M12 16h.01" />
        </svg>
        <span>{{ block.content }}</span>
      </p>
    </template>

    <div v-if="phase" class="turn-status" :class="{ 'turn-status--waiting': phase.waiting }">
      <span class="turn-status-dot" aria-hidden="true" />
      <span class="turn-status-label" role="status">{{ phase.label }}</span>
      <span v-if="elapsed" class="turn-status-time" aria-hidden="true">{{ elapsed }}</span>
    </div>
    <div v-else-if="message.content" class="turn-actions">
      <AiMessageCopyButton :markdown="message.content" />
    </div>
  </article>
</template>

<style scoped src="@/components/ide/aiProse.css"></style>
<style scoped>
.turn {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

/* Blocks of a reply sit a line apart; steps sit closer to the words that
   lead into them than to the ones that follow. */
.turn-block + .turn-block {
  margin-top: var(--space-3);
}

.turn-block.steps + .turn-block {
  margin-top: 14px;
}

.turn-fold {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 6px;
  max-width: calc(100% + 12px);
  min-height: 26px;
  margin: 0 -6px;
  padding: 0 var(--space-2) 0 6px;
  border-radius: var(--radius-md);
  color: var(--text-tertiary);
  font-size: var(--chat-small);
  line-height: 1.4;
  text-align: left;
  transition: background var(--transition-fast), color var(--transition-fast);
}

.turn-fold:hover {
  background: var(--bg-hover);
  color: var(--text-secondary);
}

.turn-fold + .turn-block {
  margin-top: var(--space-2);
}

.turn-fold-chevron {
  width: 16px;
  flex-shrink: 0;
  color: var(--text-tertiary);
  transition: transform var(--transition-fast);
}

.turn-fold--open .turn-fold-chevron {
  transform: rotate(90deg);
}

.turn-fold-steps {
  flex-shrink: 0;
  color: var(--text-secondary);
  font-weight: 500;
  white-space: nowrap;
}

.turn-fold-parts {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.turn-fold-failed {
  flex-shrink: 0;
  color: var(--error);
  white-space: nowrap;
}

.turn-error {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border: 0.5px solid var(--error-border);
  border-radius: var(--radius-lg);
  background: var(--error-bg);
  color: var(--error);
  font-size: var(--chat-small);
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.turn-error svg {
  flex-shrink: 0;
  margin-top: 2px;
}

.turn-status {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 26px;
  margin-top: var(--space-2);
  font-size: var(--chat-small);
  line-height: 1.4;
}

.turn-status:first-child {
  margin-top: 0;
}

.turn-status-dot {
  width: 6px;
  height: 6px;
  flex-shrink: 0;
  margin: 0 5px;
  border-radius: 50%;
  background: var(--accent);
  animation: turn-pulse 1.4s ease-in-out infinite;
}

@keyframes turn-pulse {
  50% {
    opacity: 0.3;
    transform: scale(0.8);
  }
}

/* A highlight passing over the label says the run is alive without moving
   anything on the page. */
.turn-status-label {
  background: linear-gradient(90deg, var(--text-tertiary) 0%, var(--text-tertiary) 35%, var(--text-primary) 50%, var(--text-tertiary) 65%, var(--text-tertiary) 100%);
  background-size: 250% 100%;
  background-clip: text;
  -webkit-background-clip: text;
  color: transparent;
  font-weight: 500;
  animation: turn-shimmer 2.2s linear infinite;
}

@keyframes turn-shimmer {
  from {
    background-position: 100% 0;
  }
  to {
    background-position: -25% 0;
  }
}

.turn-status-time {
  color: var(--text-tertiary);
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
  font-variant-numeric: tabular-nums;
}

.turn-status--waiting .turn-status-dot {
  background: var(--attention);
  animation: none;
}

.turn-status--waiting .turn-status-label {
  background: none;
  color: var(--attention);
  animation: none;
}

.turn-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 24px;
  margin: var(--space-1) -5px 0;
  opacity: 0;
  transition: opacity var(--transition-fast);
}

.turn:hover .turn-actions,
.turn-actions:focus-within,
.turn-actions:has(.copied, .failed) {
  opacity: 1;
}

@media (hover: none) {
  .turn-actions {
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .turn-status-dot {
    animation: none;
  }

  .turn-status-label {
    background: none;
    color: var(--text-secondary);
    animation: none;
  }
}
</style>
