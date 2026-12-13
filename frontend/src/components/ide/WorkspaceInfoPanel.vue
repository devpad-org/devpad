<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import { workspaceApi, type WorkspaceInfo } from '@/api/workspaces'
import ConfirmModal from '@/components/ConfirmModal.vue'

const props = defineProps<{
  workspaceId: number
  // Stopping leaves the IDE without a workspace, which only project mode
  // copes with.
  canStop: boolean
  // The lifecycle action in progress, and the last one's error.
  busy: '' | 'stopping' | 'restarting'
  actionError: string
}>()

const emit = defineEmits<{
  stop: []
  restart: []
}>()

const confirming = ref<'' | 'stop' | 'restart'>('')
const agentOutdated = computed(() =>
  !!info.value?.agentVersion && !!info.value.expectedAgentVersion && info.value.agentVersion !== info.value.expectedAgentVersion,
)

const info = ref<WorkspaceInfo | null>(null)
// Why the last read failed, kept until one succeeds, so the panel doesn't
// blink between loading and the error with each poll while reads fail.
const error = ref('')

let pollTimer: ReturnType<typeof setInterval> | null = null

async function refresh() {
  if (!props.workspaceId) return
  try {
    info.value = await workspaceApi.getInfo(props.workspaceId)
    error.value = ''
  } catch (e: any) {
    error.value = e.message || 'Failed to load workspace info'
  }
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(1024))
  const val = bytes / Math.pow(1024, i)
  return `${val.toFixed(i > 1 ? 1 : 0)} ${units[i]}`
}

function formatPercent(val: number): string {
  return val.toFixed(1) + '%'
}

function confirmAction() {
  const action = confirming.value
  confirming.value = ''
  if (action === 'stop') emit('stop')
  else if (action === 'restart') emit('restart')
}

// Show the agent a restart brought up, rather than wait for the next poll.
watch(() => props.busy, (busy, was) => {
  if (!busy && was === 'restarting') void refresh()
})

onMounted(() => {
  refresh()
  pollTimer = setInterval(refresh, 5000)
})

onUnmounted(() => {
  if (pollTimer) clearInterval(pollTimer)
})
</script>

<template>
  <div class="info-panel">
    <div class="info-header">
      <span class="info-title">
        <svg class="panel-icon" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <rect width="20" height="8" x="2" y="2" rx="2" ry="2" />
          <rect width="20" height="8" x="2" y="14" rx="2" ry="2" />
          <line x1="6" x2="6.01" y1="6" y2="6" />
          <line x1="6" x2="6.01" y1="18" y2="18" />
        </svg>
        Workspace
      </span>
      <div class="info-header-actions">
        <button
          class="info-action"
          :class="{ spinning: busy === 'restarting' }"
          :disabled="!!busy"
          :title="busy === 'restarting' ? 'Restarting…' : 'Restart the workspace\'s container'"
          :aria-label="busy === 'restarting' ? 'Restarting' : 'Restart'"
          @click="confirming = 'restart'"
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8" />
            <path d="M3 3v5h5" />
          </svg>
        </button>
        <button
          v-if="canStop"
          class="info-action"
          :disabled="!!busy"
          :title="busy === 'stopping' ? 'Stopping…' : 'Stop the workspace\'s container'"
          :aria-label="busy === 'stopping' ? 'Stopping' : 'Stop'"
          @click="confirming = 'stop'"
        >
          <div v-if="busy === 'stopping'" class="info-spinner" />
          <svg v-else width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <rect width="14" height="14" x="5" y="5" rx="2" />
          </svg>
        </button>
      </div>
    </div>

    <div v-if="actionError" class="info-error">{{ actionError }}</div>

    <div v-if="!info && !error" class="info-loading">
      <div class="info-spinner" />
      Loading…
    </div>

    <div v-else-if="error && !info" class="info-error">{{ error }}</div>

    <div v-else-if="info" class="info-content">
      <!-- Agent section -->
      <div class="info-section">
        <div class="info-section-title">Agent</div>
        <div class="info-row">
          <span class="info-label">Version</span>
          <span class="info-value mono">{{ info.agentVersion || 'unknown' }}</span>
        </div>
        <div v-if="agentOutdated" class="info-warning">
          <span>Expected {{ info.expectedAgentVersion }}. Restart the workspace to update it.</span>
          <button class="info-warning-action" :disabled="!!busy" @click="confirming = 'restart'">
            {{ busy === 'restarting' ? 'Restarting…' : 'Restart now' }}
          </button>
        </div>
      </div>

      <!-- Resource usage section -->
      <div v-if="info.stats" class="info-section">
        <div class="info-section-title">Resource Usage</div>

        <!-- CPU -->
        <div class="info-metric">
          <div class="info-metric-header">
            <span class="info-label">CPU</span>
            <span class="info-value">{{ formatPercent(info.stats.cpuPercent) }}</span>
          </div>
          <div class="info-bar">
            <div
              class="info-bar-fill info-bar-fill--cpu"
              :style="{ width: Math.min(info.stats.cpuPercent, 100) + '%' }"
            />
          </div>
        </div>

        <!-- Memory -->
        <div class="info-metric">
          <div class="info-metric-header">
            <span class="info-label">Memory</span>
            <span class="info-value">{{ formatBytes(info.stats.memoryUsage) }} / {{ formatBytes(info.stats.memoryLimit) }}</span>
          </div>
          <div class="info-bar">
            <div
              class="info-bar-fill info-bar-fill--mem"
              :style="{ width: Math.min(info.stats.memoryPercent, 100) + '%' }"
            />
          </div>
        </div>

        <!-- PIDs -->
        <div class="info-row">
          <span class="info-label">Processes</span>
          <span class="info-value">{{ info.stats.pids }}</span>
        </div>

        <!-- Network -->
        <div class="info-row">
          <span class="info-label">Network Rx</span>
          <span class="info-value">{{ formatBytes(info.stats.networkRx) }}</span>
        </div>
        <div class="info-row">
          <span class="info-label">Network Tx</span>
          <span class="info-value">{{ formatBytes(info.stats.networkTx) }}</span>
        </div>

        <!-- Disk I/O -->
        <div class="info-row">
          <span class="info-label">Disk Read</span>
          <span class="info-value">{{ formatBytes(info.stats.blockRead) }}</span>
        </div>
        <div class="info-row">
          <span class="info-label">Disk Write</span>
          <span class="info-value">{{ formatBytes(info.stats.blockWrite) }}</span>
        </div>
      </div>

      <div v-else class="info-empty">
        Container stats unavailable
      </div>
    </div>

    <ConfirmModal
      :show="confirming === 'restart'"
      title="Restart Workspace"
      message="Restarting ends every process in the workspace: terminals, running commands and anything the assistant started. All files are kept, and devpad installs its current agent if this one is out of date. Terminals reconnect once it's back."
      confirm-label="Restart"
      @confirm="confirmAction"
      @cancel="confirming = ''"
    />
    <ConfirmModal
      :show="confirming === 'stop'"
      title="Stop Workspace"
      message="Stopping ends every process in the workspace and stops its services. All files are kept. The editor, terminals and assistant need it running, so start it again from any of their panels."
      confirm-label="Stop"
      variant="danger"
      @confirm="confirmAction"
      @cancel="confirming = ''"
    />
  </div>
</template>

<style scoped>
.info-panel {
  --ide-header-icon: var(--success);
  display: flex;
  flex-direction: column;
  height: 100%;
  overflow-y: auto;
  background: var(--ide-panel-bg);
}

.info-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 var(--space-3);
  border-bottom: 0.5px solid var(--border-subtle);
  background: var(--ide-header-bg);
  height: 38px;
  flex-shrink: 0;
}

.info-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--ide-header-title-size);
  font-weight: 600;
  color: var(--text-primary);
}

.panel-icon {
  color: var(--ide-header-icon);
  flex-shrink: 0;
}

.info-header-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.info-action {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  transition: all var(--transition-fast);
}

.info-action:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.info-action:disabled,
.info-warning-action:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.info-action.spinning svg {
  animation: spin 0.8s linear infinite reverse;
}

.info-action .info-spinner {
  width: 12px;
  height: 12px;
}

.info-loading {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-4) var(--space-3);
  color: var(--text-tertiary);
  font-size: var(--font-size-sm);
}

.info-spinner {
  width: 14px;
  height: 14px;
  border: 2px solid var(--border-subtle);
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: spin 0.8s linear infinite;
}

.info-error {
  padding: var(--space-3);
  color: var(--error);
  font-size: var(--font-size-sm);
}

.info-content {
  padding: var(--space-2) 0;
}

.info-section {
  padding: var(--space-2) var(--space-3);
}

.info-section + .info-section {
  border-top: 0.5px solid var(--border-subtle);
  margin-top: var(--space-1);
  padding-top: var(--space-3);
}

.info-section-title {
  font-size: var(--font-size-2xs);
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: var(--tracking-caps);
  color: var(--text-tertiary);
  margin-bottom: var(--space-2);
}

.info-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 3px 0;
}

.info-label {
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.info-value {
  font-size: var(--font-size-xs);
  color: var(--text-primary);
}

.info-value.mono {
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
}

.info-metric {
  margin-bottom: var(--space-2);
}

.info-metric-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 4px;
}

.info-bar {
  height: 4px;
  background: var(--bg-hover);
  border-radius: 2px;
  overflow: hidden;
}

.info-bar-fill {
  height: 100%;
  border-radius: 2px;
  transition: width var(--transition-normal);
}

.info-bar-fill--cpu {
  background: var(--hue-blue);
}

.info-bar-fill--mem {
  background: var(--hue-purple);
}

.info-empty {
  padding: var(--space-4) var(--space-3);
  color: var(--text-tertiary);
  font-size: var(--font-size-sm);
  text-align: center;
}

.info-warning {
  margin-top: var(--space-1);
  padding: var(--space-1) var(--space-2);
  background: var(--warning-bg);
  border: 0.5px solid var(--warning-border);
  border-radius: var(--radius-sm);
  color: var(--warning);
  font-size: var(--font-size-xs);
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.info-warning-action {
  flex-shrink: 0;
  padding: 2px var(--space-2);
  border: 0.5px solid var(--warning-border);
  border-radius: var(--radius-sm);
  color: var(--warning);
  font-size: var(--font-size-xs);
  font-weight: 500;
  transition: background var(--transition-fast);
}

.info-warning-action:hover:not(:disabled) {
  background: var(--warning-bg);
}
</style>
