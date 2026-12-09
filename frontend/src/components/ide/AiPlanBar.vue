<script setup lang="ts">
import { computed, ref } from 'vue'
import type { PlanStep } from '@/api/ai'

// The agent's latest plan, above the message box: where it has got to in
// one line, and every step when opened.
const props = defineProps<{ steps: PlanStep[] }>()

const expanded = ref(false)

const summary = computed(() => {
  const steps = props.steps
  const total = steps.length
  const done = steps.filter((step) => step.status === 'completed').length
  // The step in hand: the one in progress, else the next one waiting.
  const current = steps.find((step) => step.status === 'in_progress') ?? steps.find((step) => step.status === 'pending')
  if (current) return { done, total, title: current.title, finished: false }
  return { done, total, title: done === total ? 'Plan complete' : steps[total - 1].title, finished: done === total }
})
</script>

<template>
  <div v-if="steps.length > 0" class="plan">
    <button type="button" class="plan-toggle" :aria-expanded="expanded" @click="expanded = !expanded">
      <span class="plan-count">{{ summary.done }}/{{ summary.total }}</span>
      <span class="plan-track" aria-hidden="true">
        <span v-for="(step, index) in steps" :key="index" class="plan-tick" :class="`plan-tick--${step.status}`" />
      </span>
      <span class="plan-title" :class="{ 'plan-title--finished': summary.finished }">{{ summary.title }}</span>
      <svg
        class="plan-chevron"
        :class="{ expanded }"
        width="12"
        height="12"
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="m6 15 6-6 6 6" />
      </svg>
    </button>
    <ol v-if="expanded" class="plan-steps">
      <li v-for="(step, index) in steps" :key="index" class="plan-step" :class="`plan-step--${step.status}`">
        <span class="plan-step-mark">
          <svg v-if="step.status === 'completed'" width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" role="img" aria-label="Done">
            <path d="M20 6 9 17l-5-5" />
          </svg>
          <svg v-else-if="step.status === 'failed'" width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" role="img" aria-label="Failed">
            <path d="M18 6 6 18" />
            <path d="m6 6 12 12" />
          </svg>
          <span v-else-if="step.status === 'in_progress'" class="plan-step-spinner" role="img" aria-label="In progress" />
          <span v-else class="plan-step-dot" />
        </span>
        <span class="plan-step-title">{{ step.title }}</span>
      </li>
    </ol>
  </div>
</template>

<style scoped>
.plan {
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  background: var(--bg-base);
}

.plan-toggle {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 32px;
  padding: 0 10px 0 var(--space-3);
  border-radius: var(--radius-lg);
  color: var(--text-secondary);
  font-size: var(--chat-small);
  text-align: left;
  transition: background var(--transition-fast);
}

.plan-toggle:hover {
  background: var(--bg-hover);
}

.plan-count {
  flex-shrink: 0;
  color: var(--text-tertiary);
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
  font-variant-numeric: tabular-nums;
}

/* A long plan's ticks narrow rather than push its current step out. */
.plan-track {
  display: inline-flex;
  flex: 0 1 auto;
  gap: 2px;
  min-width: 0;
  max-width: 40%;
  overflow: hidden;
}

.plan-tick {
  flex: 0 1 auto;
  width: 10px;
  min-width: 3px;
  height: 3px;
  border-radius: 2px;
  background: var(--border-strong);
}

.plan-tick--completed {
  background: var(--success);
}

.plan-tick--failed {
  background: var(--error);
}

.plan-tick--in_progress {
  background: var(--accent);
  animation: plan-pulse 1.6s ease-in-out infinite;
}

@keyframes plan-pulse {
  50% {
    opacity: 0.35;
  }
}

.plan-title {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--text-primary);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plan-title--finished {
  color: var(--text-secondary);
}

.plan-chevron {
  flex-shrink: 0;
  color: var(--text-tertiary);
  transition: transform var(--transition-fast);
}

.plan-chevron.expanded {
  transform: rotate(180deg);
}

.plan-steps {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: min(40vh, 280px);
  margin: 0;
  padding: 2px var(--space-3) 10px;
  overflow-y: auto;
  list-style: none;
}

.plan-step {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  color: var(--text-secondary);
  font-size: var(--chat-small);
  line-height: 1.5;
}

.plan-step-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 18px;
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.plan-step--completed .plan-step-mark {
  color: var(--success);
}

.plan-step--completed .plan-step-title {
  color: var(--text-tertiary);
}

.plan-step--failed .plan-step-mark,
.plan-step--failed .plan-step-title {
  color: var(--error);
}

.plan-step--in_progress .plan-step-title {
  color: var(--text-primary);
  font-weight: 500;
}

.plan-step--pending .plan-step-title {
  color: var(--text-tertiary);
}

.plan-step-spinner {
  width: 10px;
  height: 10px;
  border: 1.5px solid var(--spinner-track);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

.plan-step-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--border-strong);
}

@media (prefers-reduced-motion: reduce) {
  .plan-tick--in_progress {
    animation: none;
  }
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .plan-toggle {
    min-height: 40px;
  }
}
</style>
