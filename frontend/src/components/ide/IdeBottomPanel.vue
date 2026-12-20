<script setup lang="ts">
import { computed, ref } from 'vue'
import TerminalPanel from '@/components/ide/TerminalPanel.vue'
import RunPanel from '@/components/ide/RunPanel.vue'
import { useRunStore } from '@/stores/runs'

// The IDE's bottom panel: the workspace's terminal, and the Run panel with
// its run configurations' output, one at a time under tabs.

export type BottomTab = 'terminal' | 'run'

const props = defineProps<{
  workspaceId: number
  minimized: boolean
  tab: BottomTab
}>()

const emit = defineEmits<{
  'toggle-minimize': []
  'update:tab': [tab: BottomTab]
}>()

const runs = useRunStore()
const terminalStatus = ref<'Connected' | 'Reconnecting' | 'Disconnected'>('Disconnected')

const terminalVisible = computed(() => !props.minimized && props.tab === 'terminal')
const runVisible = computed(() => !props.minimized && props.tab === 'run')

// Picking a tab shows it, expanding the panel if it was minimized.
function pick(tab: BottomTab) {
  if (tab !== props.tab) emit('update:tab', tab)
  if (props.minimized) emit('toggle-minimize')
}
</script>

<template>
  <div class="bottom-panel" :class="{ minimized }">
    <div class="bottom-header">
      <div class="bottom-tabs" role="tablist" aria-label="Bottom panel">
        <button
          class="bottom-tab"
          :class="{ active: tab === 'terminal' }"
          role="tab"
          :aria-selected="tab === 'terminal'"
          @click="pick('terminal')"
        >
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="4 17 10 11 4 5" />
            <line x1="12" x2="20" y1="19" y2="19" />
          </svg>
          Terminal
        </button>
        <button
          class="bottom-tab"
          :class="{ active: tab === 'run' }"
          role="tab"
          :aria-selected="tab === 'run'"
          @click="pick('run')"
        >
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M7 4.5v15l12-7.5z" />
          </svg>
          Run
          <span v-if="runs.runningCount > 0" class="bottom-tab-count" :aria-label="`${runs.runningCount} running`">{{ runs.runningCount }}</span>
        </button>
      </div>
      <div class="bottom-indicators">
        <span
          v-if="tab === 'terminal'"
          class="terminal-status"
          :class="{ connected: terminalStatus === 'Connected', reconnecting: terminalStatus === 'Reconnecting' }"
        >
          <span class="status-dot" />
          {{ terminalStatus }}
        </span>
        <button class="bottom-toggle-btn" @click="emit('toggle-minimize')" :title="minimized ? 'Expand panel' : 'Minimize panel'">
          <svg v-if="minimized" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="18 15 12 9 6 15" />
          </svg>
          <svg v-else width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="6 9 12 15 18 9" />
          </svg>
        </button>
      </div>
    </div>
    <TerminalPanel
      v-show="tab === 'terminal' && !minimized"
      :workspace-id="workspaceId"
      :visible="terminalVisible"
      @status="(s) => (terminalStatus = s)"
    />
    <RunPanel v-show="tab === 'run' && !minimized" :workspace-id="workspaceId" :visible="runVisible" />
  </div>
</template>

<style scoped>
.bottom-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: var(--terminal-bg);
}

.bottom-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 var(--space-3) 0 var(--space-1);
  min-height: 28px;
  background: var(--bg-elevated);
  border-bottom: 0.5px solid var(--border-subtle);
  flex-shrink: 0;
}

/* Minimized, the header is all there is: the panel's own edge follows it. */
.bottom-panel.minimized .bottom-header {
  border-bottom: none;
}

.bottom-tabs {
  display: flex;
  align-self: stretch;
}

.bottom-tab {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 var(--space-2);
  font-size: var(--font-size-xs);
  font-weight: 500;
  color: var(--text-tertiary);
  text-transform: uppercase;
  letter-spacing: var(--tracking-caps);
  box-shadow: inset 0 -2px 0 transparent;
  transition: color var(--transition-fast), box-shadow var(--transition-fast);
}

.bottom-tab:hover {
  color: var(--text-primary);
}

.bottom-tab.active {
  color: var(--text-secondary);
  box-shadow: inset 0 -2px 0 var(--accent);
}

.bottom-panel.minimized .bottom-tab.active {
  box-shadow: none;
}

.bottom-tab-count {
  min-width: 16px;
  padding: 0 4px;
  border-radius: 8px;
  font-size: var(--font-size-2xs);
  line-height: 16px;
  text-align: center;
  color: var(--text-on-accent);
  background: var(--success);
}

.bottom-indicators {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.terminal-status {
  display: flex;
  align-items: center;
  gap: 4px;
  font-size: var(--font-size-xs);
  color: var(--text-tertiary);
}

.terminal-status .status-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--error);
}

.terminal-status.connected .status-dot {
  background: var(--success);
}

.terminal-status.reconnecting .status-dot {
  background: var(--warning);
}

.bottom-toggle-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: var(--radius-sm);
  color: var(--text-tertiary);
  transition: all var(--transition-fast);
}

.bottom-toggle-btn:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
</style>
