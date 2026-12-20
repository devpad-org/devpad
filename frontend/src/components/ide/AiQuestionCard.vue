<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import AiStepIcon from '@/components/ide/AiStepIcon.vue'
import { aiApi, type UserQuestion, type UserQuestionAnswer, type UserQuestionRequest, type UserQuestionResult } from '@/api/ai'

const props = defineProps<{
  request: UserQuestionRequest
  status: 'pending' | UserQuestionResult['status']
  answers: UserQuestionAnswer[]
  error?: string
}>()

const emit = defineEmits<{
  (e: 'answered', answers: UserQuestionAnswer[]): void
  (e: 'error', message: string): void
}>()

const selections = reactive<Record<string, string[]>>({})
const customAnswers = reactive<Record<string, string>>({})

watch(
  () => [props.request, props.answers] as const,
  () => initializeAnswers(),
  { immediate: true, deep: true },
)

const ready = computed(() => (
  props.request.questions.every((question) => hasAnswer(question))
))

function initializeAnswers(): void {
  const activeQuestionIDs = new Set(props.request.questions.map((question) => question.id))
  for (const key of Object.keys(selections)) {
    if (!activeQuestionIDs.has(key)) delete selections[key]
  }
  for (const key of Object.keys(customAnswers)) {
    if (!activeQuestionIDs.has(key)) delete customAnswers[key]
  }

  for (const question of props.request.questions) {
    const answer = props.answers.find((candidate) => candidate.questionId === question.id)
    selections[question.id] = answer?.values ? [...answer.values] : selections[question.id] ?? []
    customAnswers[question.id] = answer?.custom ?? customAnswers[question.id] ?? ''
  }
}

function toggleOption(question: UserQuestion, value: string): void {
  if (props.status !== 'pending') return
  const current = selections[question.id] ?? []
  if (question.type === 'multiple_choice') {
    selections[question.id] = current.includes(value)
      ? current.filter((candidate) => candidate !== value)
      : [...current, value]
    return
  }
  selections[question.id] = current.includes(value) ? [] : [value]
}

function isSelected(question: UserQuestion, value: string): boolean {
  return (selections[question.id] ?? []).includes(value)
}

function updateCustomAnswer(question: UserQuestion, event: Event): void {
  customAnswers[question.id] = (event.target as HTMLTextAreaElement).value
}

function hasAnswer(question: UserQuestion): boolean {
  return (selections[question.id] ?? []).length > 0 || Boolean((customAnswers[question.id] ?? '').trim())
}

function buildAnswers(): UserQuestionAnswer[] {
  return props.request.questions.map((question) => {
    const values = selections[question.id] ?? []
    const custom = (customAnswers[question.id] ?? '').trim()
    return {
      questionId: question.id,
      values: values.length > 0 ? values : undefined,
      custom: custom || undefined,
      skipped: values.length === 0 && custom === '',
    }
  })
}

async function submit(): Promise<void> {
  if (props.status !== 'pending' || !ready.value) return
  const answers = buildAnswers()
  try {
    await aiApi.answerQuestion(props.request.id, answers)
    emit('answered', answers)
  } catch (err) {
    emit('error', err instanceof Error ? err.message : 'Failed to submit answer')
  }
}

// What the user answered a question with: the choices' labels, then
// anything they typed.
function answerText(question: UserQuestion): string {
  const chosen = (selections[question.id] ?? []).map(
    (value) => question.options?.find((option) => option.value === value)?.label ?? value,
  )
  const custom = (customAnswers[question.id] ?? '').trim()
  return [...chosen, ...(custom ? [custom] : [])].join(', ')
}

function statusLabel(status: 'pending' | UserQuestionResult['status']): string {
  switch (status) {
    case 'answered':
      return 'Answered'
    case 'expired':
      return 'Expired'
    case 'failed':
      return 'Failed'
    default:
      return 'Waiting for your answer'
  }
}
</script>

<template>
  <div class="question-card" :class="{ pending: status === 'pending' }">
    <div class="question-card-header">
      <span class="question-card-icon"><AiStepIcon :name="status === 'answered' ? 'check' : 'question'" /></span>
      <span class="question-card-title">{{ request.title || 'Clarification needed' }}</span>
      <span v-if="status !== 'pending'" class="question-card-status" :class="status">{{ statusLabel(status) }}</span>
    </div>

    <div v-if="status === 'pending'" class="question-list">
      <div
        v-for="question in request.questions"
        :key="question.id"
        class="question-item"
      >
        <div class="question-prompt">{{ question.prompt }}</div>
        <div v-if="question.type !== 'text' && (question.options?.length ?? 0) > 0" class="question-options">
          <button
            v-for="option in question.options"
            :key="option.value"
            type="button"
            class="question-option"
            :class="{ selected: isSelected(question, option.value), multiple: question.type === 'multiple_choice' }"
            :aria-pressed="isSelected(question, option.value)"
            @click="toggleOption(question, option.value)"
          >
            <span class="question-option-marker">
              <svg v-if="isSelected(question, option.value)" width="9" height="9" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="20 6 9 17 4 12" />
              </svg>
            </span>
            <span>{{ option.label }}</span>
          </button>
        </div>
        <textarea
          class="question-custom-input"
          rows="2"
          :value="customAnswers[question.id] ?? ''"
          :aria-label="question.type === 'text' ? 'Your answer' : 'Something else'"
          :placeholder="question.placeholder || (question.type === 'text' ? 'Type your answer…' : 'Or type something else…')"
          @input="updateCustomAnswer(question, $event)"
        />
      </div>
    </div>
    <dl v-else class="question-answers">
      <div v-for="question in request.questions" :key="question.id" class="question-answer">
        <dt>{{ question.prompt }}</dt>
        <dd v-if="answerText(question)">{{ answerText(question) }}</dd>
        <dd v-else class="none">No answer</dd>
      </div>
    </dl>

    <div v-if="status === 'pending'" class="question-actions">
      <button
        class="question-submit"
        type="button"
        :disabled="!ready"
        @click="submit"
      >
        Submit answer
      </button>
    </div>
    <div v-if="error" class="question-error">
      {{ error }}
    </div>
  </div>
</template>

<style scoped>
.question-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3) 14px 14px;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  background: var(--bg-base);
}

/* Attention colours only while the question waits on the user. */
.question-card.pending {
  border-color: var(--attention-border);
  background: var(--attention-bg);
}

.question-card-header {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.question-card-icon {
  display: inline-flex;
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.question-card.pending .question-card-icon {
  color: var(--attention);
}

.question-card-title {
  flex: 1;
  min-width: 0;
  color: var(--text-primary);
  font-size: var(--font-size-sm);
  font-weight: 600;
  line-height: 1.4;
}

.question-card-status {
  flex-shrink: 0;
  color: var(--text-tertiary);
  font-size: var(--font-size-2xs);
  white-space: nowrap;
}

.question-card-status.expired,
.question-card-status.failed {
  color: var(--warning);
}

.question-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.question-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.question-prompt {
  color: var(--text-primary);
  font-size: var(--font-size-sm);
  line-height: 1.5;
}

.question-options {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.question-option {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  min-height: 28px;
  padding: 3px 10px 3px 8px;
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-md);
  background: var(--bg-base);
  color: var(--text-secondary);
  font-size: var(--font-size-xs);
  line-height: 1.35;
  text-align: left;
  transition: border-color var(--transition-fast), background var(--transition-fast), color var(--transition-fast);
}

.question-option:hover {
  background: var(--bg-raised);
  color: var(--text-primary);
}

.question-option.selected {
  border-color: var(--accent);
  background: var(--bg-raised);
  color: var(--text-primary);
}

.question-option-marker {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 13px;
  height: 13px;
  flex-shrink: 0;
  border: 1px solid var(--text-dim);
  border-radius: 50%;
}

.question-option.multiple .question-option-marker {
  border-radius: var(--radius-sm);
}

.question-option.selected .question-option-marker {
  border-color: var(--accent);
  background: var(--accent);
  color: var(--text-on-accent);
}

.question-custom-input {
  width: 100%;
  min-height: 52px;
  padding: var(--space-2) 10px;
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-md);
  background: var(--bg-base);
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: var(--font-size-xs);
  line-height: 1.5;
  resize: vertical;
  outline: none;
  transition: border-color var(--transition-fast);
}

.question-custom-input::placeholder {
  color: var(--text-dim);
}

.question-custom-input:focus {
  border-color: var(--accent);
}

.question-answers {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  margin: 0;
}

.question-answer dt {
  color: var(--text-tertiary);
  font-size: var(--font-size-xs);
  line-height: 1.5;
}

.question-answer dd {
  margin: 2px 0 0;
  color: var(--text-primary);
  font-size: var(--font-size-sm);
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.question-answer dd.none {
  color: var(--text-tertiary);
}

.question-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.question-submit {
  min-height: 28px;
  padding: 0 14px;
  border: 0.5px solid var(--accent);
  border-radius: var(--radius-md);
  background: var(--accent);
  color: var(--text-on-accent);
  font-size: var(--font-size-xs);
  font-weight: 600;
  transition: background var(--transition-fast), border-color var(--transition-fast), opacity var(--transition-fast);
}

.question-submit:hover:not(:disabled) {
  border-color: var(--accent-dim);
  background: var(--accent-dim);
}

.question-submit:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.question-error {
  color: var(--error);
  font-size: var(--font-size-xs);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: touch-sized choices. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .question-option {
    min-height: 44px;
    padding: var(--space-2) var(--space-3);
    font-size: var(--font-size-sm);
  }

  .question-submit {
    flex: 1;
    min-height: 44px;
    font-size: var(--font-size-sm);
  }
}
</style>
