<script setup lang="ts">
import { computed, inject } from 'vue'
import DocLink from '@/components/DocLink.vue'
import RunIcon from '@/components/ide/RunIcon.vue'
import RunOutput from '@/components/ide/RunOutput.vue'
import { ideShellKey } from '@/components/ide/ideShell'
import { RUN_FILE_TEMPLATE, commandActive, type WorkspaceCommand } from '@/api/run'
import { workspaceApi } from '@/api/workspaces'
import { useRunStore, type RunEntry } from '@/stores/runs'
import { useToastStore } from '@/stores/toasts'
import { openPortPreview } from '@/components/ide/runPreview'

// The Run panel, beside the terminal: the workspace's run configurations
// and the commands agents started, each with its output. The list only
// chooses what the panel shows; the header above the output starts and
// stops it, as the title bar's Run control does its configuration.

const props = defineProps<{
  workspaceId: number
  visible: boolean
}>()

const runs = useRunStore()
const toasts = useToastStore()
const shell = inject(ideShellKey, null)

const RUN_FILE = '.devpad/run.yml'

const shown = computed(() => runs.shown)
const shownActive = computed(() => !!shown.value?.command && commandActive(shown.value.command.status))
const agentEntries = computed(() => runs.entries.filter((e) => !e.key.startsWith('run:')))
const runEntries = computed(() => runs.entries.filter((e) => e.key.startsWith('run:')))

function statusOf(command: WorkspaceCommand | null): { text: string; tone: 'idle' | 'running' | 'ok' | 'failed' | 'stopped' } {
  if (!command) return { text: 'Not run yet', tone: 'idle' }
  switch (command.status) {
    case 'starting':
    case 'running':
      return { text: 'Running', tone: 'running' }
    case 'stopping':
      return { text: 'Stopping…', tone: 'running' }
    case 'stopped':
      return { text: 'Stopped', tone: 'stopped' }
  }
  if (command.error) return { text: "Couldn't run", tone: 'failed' }
  if (command.exit_code === 0) return { text: 'Exited', tone: 'ok' }
  return { text: `Exited with ${command.exit_code ?? '?'}`, tone: 'failed' }
}

function isBusy(entry: RunEntry): boolean {
  return runs.busy.has(entry.key)
}

function runEntry(entry: RunEntry, restart = false) {
  if (entry.configuration) void runs.run(entry.configuration.name, restart)
}

function openRunFile() {
  shell?.openFile(`/workspace/${runs.configs?.file || RUN_FILE}`)
}

async function createRunFile() {
  try {
    await workspaceApi.writeFile(props.workspaceId, `/workspace/${RUN_FILE}`, RUN_FILE_TEMPLATE)
  } catch (e) {
    toasts.show({ tone: 'error', key: 'run-file', text: `Couldn't create ${RUN_FILE}`, detail: e instanceof Error ? e.message : undefined })
    return
  }
  await runs.refreshConfigs()
  shell?.openFile(`/workspace/${RUN_FILE}`)
}

function preview(port: number) {
  void openPortPreview(props.workspaceId, port)
}
</script>

<template>
  <div class="run-panel">
    <div v-if="runs.agentOutdated" class="run-empty">
      <p>This workspace's agent is from before run configurations. Restart the workspace to use them.</p>
    </div>
    <template v-else>
      <nav class="run-list" aria-label="Run configurations">
        <div v-if="runs.configsError" class="run-list-note run-list-note--error">{{ runs.configsError }}</div>
        <div v-else-if="runs.configs?.error" class="run-list-note run-list-note--error">
          <strong>{{ runs.configs.file }} has a problem</strong>
          <span>{{ runs.configs.error }}</span>
          <button class="run-link" @click="openRunFile">Open {{ runs.configs.file }}</button>
        </div>
        <button
          v-for="entry in runEntries"
          :key="entry.key"
          class="run-row"
          :class="{ selected: runs.shownKey === entry.key }"
          :title="entry.configuration ? entry.configuration.run : 'No longer in the run file'"
          :aria-current="runs.shownKey === entry.key ? 'true' : undefined"
          @click="runs.show(entry.key)"
        >
          <span class="run-dot" :class="`tone-${statusOf(entry.command).tone}`" />
          <span class="run-row-label" :class="{ gone: !entry.configuration }">{{ entry.label }}</span>
        </button>
        <template v-if="agentEntries.length">
          <div class="run-list-heading">Started by agents</div>
          <button
            v-for="entry in agentEntries"
            :key="entry.key"
            class="run-row"
            :class="{ selected: runs.shownKey === entry.key }"
            :title="entry.label"
            :aria-current="runs.shownKey === entry.key ? 'true' : undefined"
            @click="runs.show(entry.key)"
          >
            <span class="run-dot" :class="`tone-${statusOf(entry.command).tone}`" />
            <span class="run-row-label run-row-label--command">{{ entry.label }}</span>
          </button>
        </template>
        <div v-if="runs.configs && !runs.configs.file && !runs.configsError" class="run-list-note">
          <span>No run configurations yet.</span>
          <button class="run-link" @click="createRunFile">Create {{ RUN_FILE }}</button>
        </div>
        <div v-else-if="runs.configs?.file && !runs.configs.error" class="run-list-foot">
          <button class="run-link" @click="openRunFile">Edit {{ runs.configs.file }}</button>
          <DocLink topic="runConfigurations" label="Run configurations" />
        </div>
      </nav>

      <section class="run-detail" :aria-label="shown ? shown.label : 'Run output'">
        <header v-if="shown" class="run-detail-header">
          <span class="run-dot" :class="`tone-${statusOf(shown.command).tone}`" />
          <span class="run-detail-name" :title="shown.label">{{ shown.configuration ? shown.label : shown.command?.source === 'run' ? shown.label : 'Agent command' }}</span>
          <span class="run-detail-status">{{ statusOf(shown.command).text }}</span>
          <code class="run-detail-command" :title="shown.configuration?.run ?? shown.command?.command">
            <template v-if="shown.configuration?.cwd">{{ shown.configuration.cwd }}$ </template>{{ shown.configuration?.run ?? shown.command?.command }}
          </code>
          <div class="run-detail-actions">
            <button
              v-if="shown.configuration?.port && shownActive"
              class="run-act"
              :title="`Open a preview of port ${shown.configuration.port} in a new tab`"
              :aria-label="`Open a preview of port ${shown.configuration.port}`"
              @click="preview(shown.configuration.port)"
            >
              <RunIcon name="preview" />
            </button>
            <button
              v-if="shown.configuration && shownActive"
              class="run-act"
              :disabled="isBusy(shown)"
              :title="`Restart ${shown.label}`"
              :aria-label="`Restart ${shown.label}`"
              @click="runEntry(shown, true)"
            >
              <RunIcon name="restart" />
            </button>
            <button
              v-if="shownActive"
              class="run-act run-act--stop"
              :disabled="isBusy(shown)"
              :title="`Stop ${shown.label} and everything it started`"
              :aria-label="`Stop ${shown.label}`"
              @click="runs.stop(shown)"
            >
              <RunIcon name="stop" />
            </button>
            <button
              v-else-if="shown.configuration"
              class="run-act run-act--start"
              :disabled="isBusy(shown)"
              :title="`Run ${shown.label}`"
              :aria-label="`Run ${shown.label}`"
              @click="runEntry(shown)"
            >
              <RunIcon name="run" />
            </button>
          </div>
        </header>
        <RunOutput
          v-if="shown?.command"
          :workspace-id="workspaceId"
          :command-id="shown.command.command_id"
          :visible="visible"
        />
        <div v-else class="run-empty">
          <p v-if="shown">Run {{ shown.label }} with the play button above. Its output shows here.</p>
          <p v-else-if="runs.configurations.length">Pick a configuration to see its output.</p>
          <p v-else>
            List the commands you start often, such as a build or a dev server, in <code>{{ RUN_FILE }}</code>,
            and start and stop them here or from the title bar's Run control.
          </p>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.run-panel {
  display: flex;
  flex: 1;
  min-height: 0;
  background: var(--terminal-bg);
}

.run-list {
  display: flex;
  flex-direction: column;
  width: 200px;
  flex-shrink: 0;
  overflow-y: auto;
  padding: var(--space-1) 0;
  border-right: 0.5px solid var(--border-subtle);
  background: var(--bg-base);
}

.run-list-heading {
  padding: var(--space-2) var(--space-3) var(--space-1);
  font-size: 0.68rem;
  font-weight: 500;
  color: var(--text-tertiary);
  text-transform: uppercase;
  letter-spacing: 0.03em;
}

.run-list-note,
.run-list-foot {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  font-size: 0.72rem;
  line-height: 1.4;
  color: var(--text-secondary);
}

.run-list-foot {
  flex-direction: row;
  align-items: center;
  margin-top: auto;
}

.run-list-note--error {
  color: var(--text-primary);
  background: var(--error-bg);
  border-bottom: 0.5px solid var(--error-border);
  overflow-wrap: anywhere;
}

.run-link {
  padding: 0;
  font-size: 0.72rem;
  color: var(--accent);
}

.run-link:hover {
  text-decoration: underline;
}

.run-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 26px;
  padding: 0 var(--space-3);
  font-size: 0.78rem;
  color: var(--text-secondary);
  text-align: left;
  transition: background var(--transition-fast);
}

.run-row:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.run-row.selected {
  background: var(--bg-selected);
  color: var(--text-primary);
  box-shadow: inset 2px 0 0 var(--accent);
}

.run-row-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.run-row-label.gone {
  color: var(--text-tertiary);
  font-style: italic;
}

.run-row-label--command {
  font-family: var(--font-mono);
  font-size: 0.72rem;
}

.run-dot {
  width: 7px;
  height: 7px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--text-dim);
}

.run-dot.tone-running {
  background: var(--success);
  box-shadow: 0 0 0 2px var(--success-bg);
}

.run-dot.tone-ok {
  background: var(--text-tertiary);
}

.run-dot.tone-failed {
  background: var(--error);
}

.run-dot.tone-stopped {
  background: var(--warning);
}

.run-detail {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.run-detail-header {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 30px;
  padding: 0 var(--space-2) 0 var(--space-3);
  border-bottom: 0.5px solid var(--border-subtle);
  background: var(--bg-base);
  flex-shrink: 0;
}

.run-detail-name {
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--text-primary);
  white-space: nowrap;
}

.run-detail-status {
  font-size: 0.72rem;
  color: var(--text-tertiary);
  white-space: nowrap;
}

.run-detail-command {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: 0.72rem;
  color: var(--text-tertiary);
}

.run-detail-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
}

/* As the title bar's Run control: the icon's colour says what it does. */
.run-act {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  transition: background var(--transition-fast), color var(--transition-fast);
}

.run-act:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.run-act:disabled {
  opacity: 0.4;
  cursor: default;
}

.run-act--start,
.run-act--start:hover:not(:disabled) {
  color: var(--success);
}

.run-act--stop,
.run-act--stop:hover:not(:disabled) {
  color: var(--error);
}

.run-empty {
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
  font-size: 0.78rem;
  line-height: 1.5;
  color: var(--text-tertiary);
  text-align: center;
}

.run-empty p {
  max-width: 420px;
}

.run-empty code {
  font-family: var(--font-mono);
  color: var(--text-secondary);
}
</style>
