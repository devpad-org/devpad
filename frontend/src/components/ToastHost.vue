<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import { useToastStore } from '@/stores/toasts'

// Shows the toast store's toasts over the page's bottom corner, the newest
// on top, so that one arriving moves none of those showing. The app mounts
// it once, above its dialogs, which have results to show too.

const toasts = useToastStore()
const root = ref<HTMLElement | null>(null)

// The clocks stop while the pointer or the keyboard is on a toast, so none
// goes from under a click, and while the tab is hidden, so none goes unseen.
const hovered = ref(false)
const focused = ref(false)
const hidden = ref(document.hidden)

watchEffect(() => {
  if (hovered.value || focused.value || hidden.value) toasts.hold()
  else toasts.release()
})

function onVisibility() {
  hidden.value = document.hidden
}

function onFocusOut(e: FocusEvent) {
  if (!(e.relatedTarget instanceof Node) || !root.value?.contains(e.relatedTarget)) focused.value = false
}

// A toast that goes while it holds the pointer or the focus sends no event
// to say it has left.
function settle() {
  if (!root.value?.contains(document.activeElement)) focused.value = false
  if (toasts.items.length === 0) hovered.value = false
}

watch(() => toasts.items.length, settle)

// Gives up the room a leaving toast takes as it fades, so those above come
// down to its place rather than jump there once it has gone.
function collapse(el: Element) {
  const toast = el as HTMLElement
  toast.style.marginTop = `-${toast.offsetHeight}px`
}

onMounted(() => document.addEventListener('visibilitychange', onVisibility))
onUnmounted(() => {
  document.removeEventListener('visibilitychange', onVisibility)
  toasts.release()
})
</script>

<template>
  <div
    ref="root"
    class="toasts"
    role="region"
    aria-label="Notifications"
    aria-live="polite"
    aria-relevant="additions"
    @pointerenter="hovered = true"
    @pointerleave="hovered = false"
    @focusin="focused = true"
    @focusout="onFocusOut"
  >
    <TransitionGroup name="toast" @leave="collapse" @after-leave="settle">
      <div v-for="toast in toasts.items" :key="toast.id" class="toast" :class="`toast--${toast.tone}`">
        <svg v-if="toast.tone === 'error'" class="toast-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9" /><path d="M12 8v4" /><path d="M12 16h.01" />
        </svg>
        <svg v-else-if="toast.tone === 'success'" class="toast-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M20 6 9 17l-5-5" />
        </svg>
        <svg v-else class="toast-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="9" /><path d="M12 16v-4" /><path d="M12 8h.01" />
        </svg>
        <div class="toast-body">
          <span class="toast-text">{{ toast.text }}</span>
          <details v-if="toast.detail" class="toast-detail" open>
            <summary>Details</summary>
            <pre>{{ toast.detail }}</pre>
          </details>
        </div>
        <button class="toast-close" type="button" aria-label="Dismiss" @click="toasts.dismiss(toast.id)">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M18 6 6 18" /><path d="m6 6 12 12" /></svg>
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>

<style scoped>
/* Clear of the IDE's status bar. Only the toasts take the pointer, never
   the room around them. */
.toasts {
  position: fixed;
  right: var(--space-4);
  bottom: calc(var(--space-8) + var(--space-2));
  /* Above dialogs (1000) and the menus they open (1100). */
  z-index: 1150;
  display: flex;
  flex-direction: column-reverse;
  width: min(380px, calc(100vw - 2 * var(--space-4)));
  pointer-events: none;
}

.toast {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  margin-top: var(--space-2);
  padding: var(--space-2) var(--space-2) var(--space-2) var(--space-3);
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-lg);
  background: var(--bg-elevated);
  box-shadow: var(--shadow-strong);
  font-size: var(--font-size-sm);
  pointer-events: auto;
}

.toast--success {
  border-color: var(--success-border);
}

.toast--error {
  border-color: var(--error-border);
}

.toast-icon {
  flex-shrink: 0;
  margin-top: 3px;
  color: var(--hue-blue);
}

.toast--success .toast-icon {
  color: var(--success);
}

.toast--error .toast-icon {
  color: var(--error);
}

.toast-body {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: var(--space-1);
  min-width: 0;
}

.toast-text {
  color: var(--text-primary);
  line-height: 1.45;
  overflow-wrap: anywhere;
}

.toast-detail summary {
  width: fit-content;
  color: var(--text-tertiary);
  font-size: var(--font-size-xs);
  cursor: pointer;
  transition: color var(--transition-fast);
}

.toast-detail summary:hover {
  color: var(--text-primary);
}

.toast-detail pre {
  max-height: 96px;
  margin-top: var(--space-1);
  overflow: auto;
  padding: 6px var(--space-2);
  border-radius: var(--radius-sm);
  background: var(--bg-void);
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: var(--font-size-2xs);
  white-space: pre-wrap;
  word-break: break-word;
}

.toast-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  flex-shrink: 0;
  border-radius: var(--radius-sm);
  color: var(--text-tertiary);
  transition: color var(--transition-fast), background var(--transition-fast);
}

.toast-close:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.toast-enter-active {
  transition: opacity var(--transition-normal), transform var(--transition-normal);
}

.toast-leave-active {
  pointer-events: none;
  transition: opacity var(--transition-fast), margin-top var(--transition-normal);
}

.toast-enter-from {
  opacity: 0;
  transform: translateY(6px);
}

.toast-leave-to {
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .toast-enter-active,
  .toast-leave-active {
    transition: none;
  }
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: the toasts sit above the
   project's bottom tab bar and span the screen's gutters. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  /* Fixed to the viewport, so the safe-area insets that #app pads apply
     here too. */
  .toasts {
    left: calc(var(--space-4) + env(safe-area-inset-left));
    right: calc(var(--space-4) + env(safe-area-inset-right));
    bottom: calc(var(--mobile-tabbar-height) + env(safe-area-inset-bottom) + var(--space-3));
    width: auto;
  }

  /* A finger's width to press, without making a one-line toast taller. */
  .toast-close {
    width: 40px;
    height: 40px;
    margin: -9px -6px -9px -10px;
  }
}
</style>
