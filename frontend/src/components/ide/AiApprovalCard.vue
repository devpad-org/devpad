<script setup lang="ts">
import { computed, ref } from 'vue'
import type { ApprovalSegment } from '@/components/ide/aiTranscript'
import ApprovalDetails from '@/components/ide/ApprovalDetails.vue'
import AiStepIcon from '@/components/ide/AiStepIcon.vue'
import AiStepRow from '@/components/ide/AiStepRow.vue'

// A tool call that waits for the user: a card with Approve and Deny while it
// waits, and one line saying how it was answered once it has been.
const props = defineProps<{ segment: ApprovalSegment }>()

const emit = defineEmits<{ (e: 'resolve', approved: boolean): void }>()

const open = ref(false)

const pending = computed(() => props.segment.status === 'pending')

const resolved = computed(() => {
  switch (props.segment.status) {
    case 'approved':
      return { verb: 'Approved', icon: 'check', state: 'ok' } as const
    case 'denied':
      return { verb: 'Denied', icon: 'cross', state: 'error' } as const
    case 'expired':
      return { verb: 'Approval expired', icon: 'shield', state: 'warning' } as const
    default:
      return { verb: 'Approval failed', icon: 'shield', state: 'warning' } as const
  }
})
</script>

<template>
  <div v-if="pending" class="approval">
    <div class="approval-header">
      <span class="approval-icon"><AiStepIcon name="shield" /></span>
      <span class="approval-title">{{ segment.title || 'Sudo command needs your approval' }}</span>
    </div>
    <p v-if="segment.title" class="approval-summary">{{ segment.command }}</p>
    <pre v-else class="approval-command">{{ segment.command }}</pre>
    <ApprovalDetails v-if="segment.details?.length" :details="segment.details" />
    <div class="approval-actions">
      <button type="button" class="approval-btn approval-btn--approve" @click="emit('resolve', true)">Approve</button>
      <button type="button" class="approval-btn" @click="emit('resolve', false)">Deny</button>
    </div>
    <p v-if="segment.error" class="approval-error">{{ segment.error }}</p>
  </div>
  <AiStepRow
    v-else
    :icon="resolved.icon"
    :verb="resolved.verb"
    :target="segment.title || segment.command"
    :code="!segment.title"
    :state="resolved.state"
    :open="open"
    expandable
    @toggle="open = !open"
  >
    <p v-if="segment.title" class="approval-summary approval-summary--resolved">{{ segment.command }}</p>
    <pre v-else class="approval-command">{{ segment.command }}</pre>
    <ApprovalDetails v-if="segment.details?.length" :details="segment.details" />
    <p v-if="segment.error" class="approval-error">{{ segment.error }}</p>
  </AiStepRow>
</template>

<style scoped>
/* Attention colours only while the approval waits on the user. */
.approval {
  padding: var(--space-3) 14px 14px;
  border: 0.5px solid var(--attention-border);
  border-radius: var(--radius-lg);
  background: var(--attention-bg);
}

.approval-header {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.approval-icon {
  display: inline-flex;
  flex-shrink: 0;
  color: var(--attention);
}

.approval-title {
  min-width: 0;
  color: var(--text-primary);
  font-size: var(--chat-text);
  font-weight: 600;
  line-height: 1.4;
}

.approval-summary {
  margin: var(--space-2) 0 0;
  color: var(--text-primary);
  font-size: var(--chat-text);
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.approval-summary--resolved {
  margin-top: 0;
  color: var(--text-secondary);
  font-size: var(--chat-small);
}

.approval-command {
  margin: var(--space-2) 0 0;
  padding: var(--space-2) 10px;
  border: 0.5px solid var(--border-hairline);
  border-radius: var(--radius-md);
  background: var(--bg-void);
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: var(--chat-small);
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.step .approval-command {
  margin-top: 0;
  background: var(--bg-base);
  color: var(--text-secondary);
  font-size: var(--chat-micro);
}

.approval-actions {
  display: flex;
  gap: var(--space-2);
  margin-top: var(--space-3);
}

.approval-btn {
  min-height: 28px;
  padding: 0 14px;
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-md);
  color: var(--text-primary);
  font-size: var(--chat-small);
  font-weight: 500;
  transition: background var(--transition-fast), border-color var(--transition-fast);
}

.approval-btn:hover {
  background: var(--bg-hover);
}

.approval-btn--approve {
  border-color: var(--accent);
  background: var(--accent);
  color: var(--text-on-accent);
  font-weight: 600;
}

.approval-btn--approve:hover {
  border-color: var(--accent-dim);
  background: var(--accent-dim);
}

.approval-error {
  margin: var(--space-2) 0 0;
  color: var(--error);
  font-size: var(--chat-small);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. Approving is the action a
   phone is most often picked up for. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .approval-btn {
    flex: 1;
    min-height: 44px;
    font-size: 0.9rem;
  }
}
</style>
