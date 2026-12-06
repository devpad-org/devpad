<script setup lang="ts">
import { computed, inject, nextTick, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { RUN_FILE_TEMPLATE, commandActive } from '@/api/run'
import { workspaceApi } from '@/api/workspaces'
import { ideShellKey } from '@/components/ide/ideShell'
import { runKey, useRunStore, type RunEntry } from '@/stores/runs'
import { useToastStore } from '@/stores/toasts'

// The title bar's Run control: the configuration it runs, Run or Stop and
// Restart for it, and a menu of every configuration in the run file.

const props = defineProps<{
  workspaceId: number
}>()

const emit = defineEmits<{
  // Asks the IDE to show the Run panel.
  'show-panel': []
}>()

const runs = useRunStore()
const toasts = useToastStore()
const shell = inject(ideShellKey, null)
const route = useRoute()

const RUN_FILE = '.devpad/run.yml'
const MENU_WIDTH = 300
const EDGE = 16
const GAP = 6

const open = ref(false)
const anchor = ref<HTMLElement | null>(null)
const menu = ref<HTMLElement | null>(null)
const placement = ref({ top: 0, right: 0, maxHeight: 0 })

const selected = computed(() => runs.selected)
const selectedEntry = computed(() => (selected.value ? runs.entries.find((e) => e.key === runKey(selected.value!.name)) ?? null : null))
const selectedRunning = computed(() => !!selectedEntry.value?.command && commandActive(selectedEntry.value.command.status))
const selectedBusy = computed(() => !!selectedEntry.value && runs.busy.has(selectedEntry.value.key))

function entryFor(name: string): RunEntry | undefined {
  return runs.entries.find((e) => e.key === runKey(name))
}

function running(name: string): boolean {
  const command = runs.latestByName.get(name)
  return !!command && commandActive(command.status)
}

function place() {
  const rect = anchor.value?.getBoundingClientRect()
  if (!rect) return
  const top = rect.bottom + GAP
  const right = Math.max(EDGE, Math.min(window.innerWidth - rect.right, window.innerWidth - EDGE - MENU_WIDTH))
  placement.value = { top, right, maxHeight: window.innerHeight - top - EDGE }
}

function toggle() {
  open.value = !open.value
}

function close(restoreFocus = false) {
  open.value = false
  if (restoreFocus) void nextTick(() => anchor.value?.querySelector<HTMLElement>('.run-select')?.focus())
}

function onDocumentPointer(e: PointerEvent) {
  const target = e.target as Node
  if (menu.value?.contains(target) || anchor.value?.contains(target)) return
  close()
}

function onKeydown(e: KeyboardEvent) {
  if (e.key !== 'Escape') return
  e.stopPropagation()
  close(true)
}

function listen(on: boolean) {
  if (on) {
    document.addEventListener('pointerdown', onDocumentPointer)
    document.addEventListener('keydown', onKeydown)
    window.addEventListener('resize', place)
    return
  }
  document.removeEventListener('pointerdown', onDocumentPointer)
  document.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', place)
}

watch(open, async (isOpen) => {
  listen(isOpen)
  if (!isOpen) return
  // The file may have changed since it was read.
  void runs.refreshConfigs()
  place()
  await nextTick()
  menu.value?.focus()
})
watch(() => route.fullPath, () => close())
onUnmounted(() => listen(false))

function runSelected(restart = false) {
  if (selected.value) void runs.run(selected.value.name, restart)
}

function stopSelected() {
  if (selectedEntry.value) void runs.stop(selectedEntry.value)
}

function pick(name: string) {
  runs.select(name)
  runs.show(runKey(name))
  close()
}

function runFromMenu(name: string) {
  runs.select(name)
  void runs.run(name)
  close()
}

function stopFromMenu(name: string) {
  const entry = entryFor(name)
  if (entry) void runs.stop(entry)
}

function showPanel() {
  emit('show-panel')
  close()
}

function openRunFile() {
  shell?.openFile(`/workspace/${runs.configs?.file || RUN_FILE}`)
  close()
}

async function createRunFile() {
  close()
  try {
    await workspaceApi.writeFile(props.workspaceId, `/workspace/${RUN_FILE}`, RUN_FILE_TEMPLATE)
  } catch (e) {
    toasts.show({ tone: 'error', key: 'run-file', text: `Couldn't create ${RUN_FILE}`, detail: e instanceof Error ? e.message : undefined })
    return
  }
  await runs.refreshConfigs()
  shell?.openFile(`/workspace/${RUN_FILE}`)
}
</script>

<template>
  <span ref="anchor" class="run-control">
    <button
      class="run-select"
      :class="{ active: open }"
      :title="selected ? `Run configuration: ${selected.name}` : 'Run configurations'"
      aria-haspopup="menu"
      :aria-expanded="open"
      @click="toggle"
    >
      <span v-if="selected" class="run-select-dot" :class="{ running: selectedRunning }" />
      <span class="run-select-name">{{ selected?.name ?? 'Run' }}</span>
      <svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
        <polyline points="6 9 12 15 18 9" />
      </svg>
    </button>
    <template v-if="selected && !runs.agentOutdated">
      <button
        v-if="selectedRunning"
        class="run-go"
        :disabled="selectedBusy"
        :title="`Restart ${selected.name}`"
        :aria-label="`Restart ${selected.name}`"
        @click="runSelected(true)"
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
          <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
          <path d="M3 3v5h5" />
        </svg>
      </button>
      <button
        v-if="selectedRunning"
        class="run-go run-go--stop"
        :disabled="selectedBusy"
        :title="`Stop ${selected.name}`"
        :aria-label="`Stop ${selected.name}`"
        @click="stopSelected"
      >
        <svg width="13" height="13" viewBox="0 0 24 24" fill="currentColor"><rect x="5" y="5" width="14" height="14" rx="2" /></svg>
      </button>
      <button
        v-else
        class="run-go run-go--start"
        :disabled="selectedBusy"
        :title="`Run ${selected.name}`"
        :aria-label="`Run ${selected.name}`"
        @click="runSelected()"
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15l12-7.5z" /></svg>
      </button>
    </template>
  </span>
  <Teleport to="body">
    <div
      v-if="open"
      ref="menu"
      class="run-menu"
      :style="{ top: `${placement.top}px`, right: `${placement.right}px`, maxHeight: `min(70vh, ${placement.maxHeight}px)` }"
      role="menu"
      aria-label="Run configurations"
      tabindex="-1"
    >
      <p v-if="runs.agentOutdated" class="run-menu-note">
        This workspace's agent is from before run configurations. Restart the workspace to use them.
      </p>
      <template v-else>
        <p v-if="runs.configsError" class="run-menu-note run-menu-note--error">{{ runs.configsError }}</p>
        <p v-else-if="runs.configs?.error" class="run-menu-note run-menu-note--error">
          <strong>{{ runs.configs.file }} has a problem:</strong> {{ runs.configs.error }}
        </p>
        <p v-else-if="runs.configs && !runs.configs.file" class="run-menu-note">
          List the commands you start often, such as a build or a dev server, in <code>{{ RUN_FILE }}</code>.
        </p>
        <div v-for="c in runs.configurations" :key="c.name" class="run-menu-row" :class="{ selected: c.name === selected?.name }">
          <button class="run-menu-pick" role="menuitemradio" :aria-checked="c.name === selected?.name" :title="c.run" @click="pick(c.name)">
            <span class="run-select-dot" :class="{ running: running(c.name) }" />
            <span class="run-menu-name">{{ c.name }}</span>
            <span v-if="c.port" class="run-menu-port">:{{ c.port }}</span>
          </button>
          <button
            v-if="running(c.name)"
            class="run-menu-action"
            role="menuitem"
            :aria-label="`Stop ${c.name}`"
            title="Stop"
            :disabled="runs.busy.has(runKey(c.name))"
            @click="stopFromMenu(c.name)"
          >
            <svg width="11" height="11" viewBox="0 0 24 24" fill="currentColor"><rect x="5" y="5" width="14" height="14" rx="2" /></svg>
          </button>
          <button
            v-else
            class="run-menu-action"
            role="menuitem"
            :aria-label="`Run ${c.name}`"
            title="Run"
            :disabled="runs.busy.has(runKey(c.name))"
            @click="runFromMenu(c.name)"
          >
            <svg width="11" height="11" viewBox="0 0 24 24" fill="currentColor"><path d="M7 4.5v15l12-7.5z" /></svg>
          </button>
        </div>
        <div class="run-menu-divider" />
        <button class="run-menu-item" role="menuitem" @click="showPanel">Show Run panel</button>
        <button v-if="runs.configs?.file" class="run-menu-item" role="menuitem" @click="openRunFile">Edit {{ runs.configs.file }}</button>
        <button v-else-if="runs.configs" class="run-menu-item" role="menuitem" @click="createRunFile">Create {{ RUN_FILE }}</button>
      </template>
    </div>
  </Teleport>
</template>

<style scoped>
.run-control {
  display: inline-flex;
  align-items: center;
  gap: 2px;
}

.run-select {
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 180px;
  height: 26px;
  padding: 0 var(--space-2);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-sm);
  font-size: 0.75rem;
  color: var(--text-secondary);
  transition: background var(--transition-fast), color var(--transition-fast);
}

.run-select:hover,
.run-select.active {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.run-select-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.run-select-dot {
  width: 7px;
  height: 7px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--text-dim);
}

.run-select-dot.running {
  background: var(--success);
  box-shadow: 0 0 0 2px var(--success-bg);
}

/* Sized as the title bar's other buttons; the icon's colour says what it
   does. */
.run-go {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  transition: all var(--transition-fast);
}

.run-go:hover:not(:disabled) {
  background: var(--bg-hover);
}

.run-go:disabled {
  opacity: 0.4;
  cursor: default;
}

.run-go--start {
  color: var(--success);
}

.run-go--stop {
  color: var(--error);
}

.run-menu {
  position: fixed;
  z-index: 1000;
  display: flex;
  flex-direction: column;
  width: 300px;
  max-width: calc(100vw - 2 * var(--space-4));
  overflow-y: auto;
  padding: var(--space-1) 0;
  background: var(--bg-elevated);
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-popover);
  outline: none;
}

.run-menu-note {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  font-size: 0.75rem;
  line-height: 1.45;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}

.run-menu-note code {
  font-family: var(--font-mono);
}

.run-menu-note--error {
  color: var(--text-primary);
  background: var(--error-bg);
  border-block: 0.5px solid var(--error-border);
}

.run-menu-row {
  display: flex;
  align-items: center;
  padding-right: var(--space-2);
  transition: background var(--transition-fast);
}

.run-menu-row:hover {
  background: var(--bg-hover);
}

.run-menu-row.selected {
  box-shadow: inset 2px 0 0 var(--accent);
}

.run-menu-pick {
  display: flex;
  flex: 1;
  min-width: 0;
  align-items: center;
  gap: var(--space-2);
  min-height: 28px;
  padding-left: var(--space-3);
  font-size: 0.8rem;
  color: var(--text-primary);
  text-align: left;
}

.run-menu-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.run-menu-port {
  font-family: var(--font-mono);
  font-size: 0.7rem;
  color: var(--text-tertiary);
}

.run-menu-action {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: var(--radius-sm);
  color: var(--text-tertiary);
}

.run-menu-action:hover:not(:disabled) {
  background: var(--bg-raised);
  color: var(--text-primary);
}

.run-menu-divider {
  height: 0.5px;
  margin: var(--space-1) 0;
  background: var(--border-subtle);
}

.run-menu-item {
  min-height: 28px;
  padding: 0 var(--space-3);
  font-size: 0.8rem;
  color: var(--text-secondary);
  text-align: left;
}

.run-menu-item:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}
</style>
