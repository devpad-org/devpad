<script setup lang="ts">
import AiStepIcon, { type StepIcon } from '@/components/ide/AiStepIcon.vue'

// One line of an agent's work: an icon, what was done, to what, and how it
// went. A row with more to show opens onto it.
defineProps<{
  icon: StepIcon
  verb: string
  target?: string
  // The target is a path, pattern or command, shown in the code font.
  code?: boolean
  meta?: string
  state?: 'running' | 'error' | 'done' | 'ok' | 'warning'
  open?: boolean
  expandable?: boolean
}>()

defineEmits<{ (e: 'toggle'): void }>()
</script>

<template>
  <div class="step" :class="[`step--${state ?? 'done'}`, { 'step--open': open }]">
    <component
      :is="expandable ? 'button' : 'div'"
      class="step-row"
      :type="expandable ? 'button' : undefined"
      :aria-expanded="expandable ? open : undefined"
      @click="expandable && $emit('toggle')"
    >
      <span class="step-icon">
        <span v-if="state === 'running'" class="step-spinner" role="img" aria-label="Running" />
        <AiStepIcon v-else :name="icon" />
      </span>
      <span class="step-label">
        <span class="step-verb">{{ verb }}</span>
        <span v-if="target" class="step-target" :class="{ 'step-target--code': code }">{{ target }}</span>
      </span>
      <span v-if="meta" class="step-meta">{{ meta }}</span>
      <svg
        v-if="expandable"
        class="step-chevron"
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
        <path d="m9 6 6 6-6 6" />
      </svg>
    </component>
    <div v-if="open" class="step-detail">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.step {
  min-width: 0;
}

.step-row {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  max-width: calc(100% + 12px);
  min-height: 26px;
  margin: 0 -6px;
  padding: 0 6px;
  border-radius: var(--radius-md);
  color: var(--text-tertiary);
  font-size: var(--chat-small);
  line-height: 1.4;
  text-align: left;
  vertical-align: top;
  transition: background var(--transition-fast), color var(--transition-fast);
}

button.step-row:hover {
  background: var(--bg-hover);
}

.step-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.step-label {
  display: inline-flex;
  align-items: baseline;
  gap: 6px;
  min-width: 0;
}

.step-verb {
  flex-shrink: 0;
  color: var(--text-secondary);
  font-weight: 500;
  white-space: nowrap;
}

.step-target {
  min-width: 0;
  overflow: hidden;
  color: var(--text-tertiary);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.step-target--code {
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
}

.step-meta {
  flex-shrink: 0;
  padding-left: var(--space-2);
  border-left: 0.5px solid var(--border-subtle);
  color: var(--text-tertiary);
  font-size: var(--chat-micro);
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
  white-space: nowrap;
}

.step-chevron {
  flex-shrink: 0;
  margin-left: -2px;
  color: var(--text-dim);
  opacity: 0;
  transition: transform var(--transition-fast), opacity var(--transition-fast);
}

button.step-row:hover .step-chevron,
button.step-row:focus-visible .step-chevron,
.step--open > .step-row .step-chevron {
  opacity: 1;
}

.step--open > .step-row .step-chevron {
  transform: rotate(90deg);
}

.step--open > .step-row .step-verb,
button.step-row:hover .step-verb {
  color: var(--text-primary);
}

.step--running .step-verb {
  color: var(--text-primary);
}

.step--error .step-icon,
.step--error .step-meta {
  color: var(--error);
}

.step--ok .step-icon {
  color: var(--success);
}

.step--warning .step-icon {
  color: var(--warning);
}

.step-spinner {
  width: 11px;
  height: 11px;
  border: 1.5px solid var(--spinner-track);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

.step-detail {
  min-width: 0;
  margin-left: 24px;
  padding: 2px 0 var(--space-2);
}

@media (hover: none) {
  .step-chevron {
    opacity: 1;
  }
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: rows a thumb can press. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .step-row {
    min-height: 32px;
  }
}
</style>
