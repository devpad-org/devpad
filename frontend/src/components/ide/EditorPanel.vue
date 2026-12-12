<script setup lang="ts">
import { computed, inject, ref, reactive, watch, nextTick, onUnmounted } from 'vue'
import { ApiError } from '@/api/client'
import { workspaceApi } from '@/api/workspaces'
import { useMonacoEditor } from '@/composables/useMonacoEditor'
import { useIsMobile } from '@/composables/useMediaQuery'
import { useUserPreferences } from '@/composables/useUserPreferences'
import { useToastStore } from '@/stores/toasts'
import type { FilesRewrite } from '@/stores/workspaceGit'
import { confirmDiscardKey } from './ideShell'

// A tab is an open workspace file; its id is the file's path.
interface Tab {
  id: string
  name: string
  // How many times it has been read again since it opened.
  reads: number
}

// What reading a file again found: what disk holds, that it holds no such
// file, or, when the read itself failed, neither.
type DiskRead = { content: string } | 'removed' | 'unread'

// Why an open file may not be what disk holds: its edits were kept over one
// that changed or was removed as they were made, or it couldn't be read.
type Outdated = 'changed' | 'removed' | 'unread'

const OUTDATED_TEXT: Record<Outdated, { title: string; text: string; reload: boolean }> = {
  changed: {
    title: 'Git changed this file while you were editing it',
    text: 'Git changed this file while you were editing it. Your edits are kept, and saving them replaces what git left.',
    reload: true,
  },
  removed: {
    title: 'This file was removed while you were editing it',
    text: 'This file was removed while you were editing it. Your edits are kept, and saving them writes it again.',
    reload: false,
  },
  unread: {
    title: "This file couldn't be read again from disk",
    text: "This file couldn't be read again from disk, where git may have changed it. It's shown as it was, and saving it replaces what git left.",
    reload: true,
  },
}

const props = defineProps<{
  workspaceId: number
  filePath: string | null
}>()

const emit = defineEmits<{
  (e: 'save', path: string, content: string): void
  (e: 'activeChange', path: string | null): void
}>()

const openTabs = reactive<Tab[]>([])
const activeTab = ref<string | null>(null)

const activeIsFile = computed(() => openTabs.some((t) => t.id === activeTab.value))

const editorContainer = ref<HTMLElement | null>(null)
const loading = ref(false)
const error = ref<string | null>(null)
const saving = ref(false)
const isMobile = useIsMobile()
const confirmDiscard = inject(confirmDiscardKey, () => Promise.resolve(true))
// The open files that may not be what disk holds, until they're saved or
// reloaded.
const outdated = reactive(new Map<string, Outdated>())
// The files the user is having reloaded.
const reloading = reactive(new Set<string>())
const toasts = useToastStore()
const {
  preferences,
  loading: preferencesLoading,
  saving: preferencesSaving,
  error: preferencesError,
  loadPreferences,
  setEditorWordWrap,
} = useUserPreferences()
const wordWrap = computed(() => preferences.value.editorWordWrap)

const {
  editor,
  isDirty,
  hasDirtyFiles,
  setContent,
  switchToFile,
  closeFile,
  reloadFile,
  editedSince,
  keepEdits,
  isFileDirty,
  markSaved,
  getContent,
  getFileContent,
  getDirtyFiles,
} = useMonacoEditor(editorContainer, {
  minimap: () => !isMobile.value,
  wordWrap: () => wordWrap.value,
})

void loadPreferences()

// Wraps long lines or stops wrapping them, for every file and workspace.
// The editor changes at once, and changes back if it can't be saved.
async function toggleWordWrap() {
  if (preferencesLoading.value || preferencesSaving.value) return
  if (await setEditorWordWrap(!wordWrap.value)) {
    toasts.dismissKey('editor-word-wrap')
    return
  }
  toasts.show({ tone: 'error', key: 'editor-word-wrap', text: `Couldn't save word wrap: ${preferencesError.value}` })
}

function tabName(path: string): string {
  return path.split('/').pop() ?? path
}

// Activates a tab and tells the parent which file is showing.
function activate(tab: Tab) {
  activeTab.value = tab.id
  error.value = null
  switchToFile(tab.id)
  emit('activeChange', tab.id)
}

function selectTab(id: string) {
  // Clicking the active tab again clears a failed file load.
  if (activeTab.value === id && !error.value) return
  const tab = openTabs.find((t) => t.id === id)
  if (tab) activate(tab)
}

// Removes a tab, moving to an adjacent one if it was showing.
function removeTab(id: string) {
  const idx = openTabs.findIndex((t) => t.id === id)
  if (idx === -1) return

  openTabs.splice(idx, 1)
  closeFile(id)
  outdated.delete(id)
  reloading.delete(id)

  if (activeTab.value === id) {
    // Switch to an adjacent tab, preferring the one to the left
    const nextTab = openTabs[Math.min(idx, openTabs.length - 1)] ?? null
    if (nextTab) {
      activate(nextTab)
    } else {
      activeTab.value = null
      emit('activeChange', null)
    }
  }
}

function closeTab(tab: Tab, event?: MouseEvent) {
  event?.stopPropagation()
  removeTab(tab.id)
}

// Writes an open file to disk as it is now.
async function saveFile(path: string, content: string) {
  await workspaceApi.writeFile(props.workspaceId, path, content)
  markSaved(path, content)
  outdated.delete(path)
  emit('save', path, content)
}

async function saveActiveFile() {
  if (!activeTab.value || !activeIsFile.value || !isDirty.value || saving.value) return
  saving.value = true
  try {
    await saveFile(activeTab.value, getContent())
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Failed to save file'
  } finally {
    saving.value = false
  }
}

async function saveAllFiles() {
  const dirty = getDirtyFiles()
  if (dirty.length === 0 || saving.value) return
  saving.value = true
  try {
    for (const filePath of dirty) await saveFile(filePath, getFileContent(filePath))
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Failed to save files'
  } finally {
    saving.value = false
  }
}

// Git runs in the repo at /workspace and names files from there. A tab is
// keyed by the path it was opened with: the full path from the explorer, or
// the repo's own path from Source Control.
const REPO_ROOT = '/workspace/'

function repoPath(id: string): string {
  return id.startsWith(REPO_ROOT) ? id.slice(REPO_ROOT.length) : id
}

// Re-reads what a git action rewrote from disk: every open file, such as
// after the workspace switched branches, or only the files it names and the
// files beneath them. Files that no longer exist are closed, and one that
// can't be read stays as it is and says so. Unsaved edits are dropped, which
// the user agreed to, but in a file edited since the action began, or any
// where the action failed or isn't known to have run: that keeps them, and
// says so if the file is no longer the one they were made on.
async function reloadFiles({ files: paths, since, keepUnsaved }: FilesRewrite) {
  const dirs = paths?.map((p) => p.replace(/\/$/, ''))
  const within = (id: string) => {
    if (!dirs) return true
    const path = repoPath(id)
    return dirs.some((dir) => path === dir || path.startsWith(`${dir}/`))
  }
  await Promise.all(openTabs.filter((t) => within(t.id)).map(async (tab) => {
    const disk = await readAgain(tab)
    if (disk) showDisk(tab.id, disk, editedSince(tab.id, since) || (!!keepUnsaved && isFileDirty(tab.id)))
  }))
}

// Reads an open file again, or returns null if it was closed meanwhile or a
// later read of it has begun, which is the one to go by.
async function readAgain(tab: Tab): Promise<DiskRead | null> {
  const nth = ++tab.reads
  let disk: DiskRead
  try {
    disk = { content: await workspaceApi.readFile(props.workspaceId, tab.id) }
  } catch (e) {
    disk = e instanceof ApiError && e.status === 404 ? 'removed' : 'unread'
  }
  return openTabs.includes(tab) && tab.reads === nth ? disk : null
}

// Shows what disk holds of an open file in place of what's in it, or keeps
// its edits over that.
function showDisk(path: string, disk: DiskRead, keep: boolean) {
  if (disk === 'removed' && !keep) {
    removeTab(path)
  } else if (disk === 'removed' || disk === 'unread') {
    if (keep) keepEdits(path, null)
    outdated.set(path, disk)
  } else if (keep && keepEdits(path, disk.content)) {
    outdated.set(path, 'changed')
  } else {
    if (!keep) reloadFile(path, disk.content)
    outdated.delete(path)
  }
}

function outdatedText(path: string | null) {
  const why = path === null ? undefined : outdated.get(path)
  return why && OUTDATED_TEXT[why]
}

const activeOutdated = computed(() => outdatedText(activeTab.value))
const activeReloading = computed(() => activeTab.value !== null && reloading.has(activeTab.value))

// Gives up what's in the active file, edits and all, for what's on disk.
async function reloadActiveFile() {
  const tab = openTabs.find((t) => t.id === activeTab.value)
  if (!tab || reloading.has(tab.id)) return
  const path = tab.id
  if (isFileDirty(path) && !(await confirmDiscard(`Reloading ${tab.name} from disk loses your unsaved changes to it.`))) return
  const since = performance.now()
  reloading.add(path)
  try {
    const disk = await readAgain(tab)
    // Edits the user gave up for what's on disk stay if nothing is there.
    if (disk) showDisk(path, disk, editedSince(path, since) || (disk === 'removed' && isFileDirty(path)))
  } finally {
    reloading.delete(path)
  }
}

const activeFileDirty = computed(() => activeIsFile.value && isDirty.value)

defineExpose({
  saveActiveFile,
  saveAllFiles,
  reloadFiles,
  isDirty: activeFileDirty,
  hasDirtyFiles,
})

// Register Ctrl+S and Alt+Z keybindings once editor is available
watch(editor, (ed) => {
  if (!ed) return
  ed.addCommand(
    2048 | 49, // CtrlCmd + S
    () => saveActiveFile(),
  )
  ed.addCommand(
    512 | 56, // Alt + Z, as in VS Code
    () => void toggleWordWrap(),
  )
})

// When parent requests a file, open it as a tab
let loadAbortController: AbortController | null = null

watch(() => props.filePath, async (newPath) => {
  if (!newPath) return

  // If already open, just switch to it
  const existing = openTabs.find((t) => t.id === newPath)
  if (existing) {
    selectTab(newPath)
    return
  }

  // Cancel any in-flight file load to avoid race conditions on rapid switching
  loadAbortController?.abort()
  loadAbortController = new AbortController()
  const signal = loadAbortController.signal

  // Open new tab
  loading.value = true
  error.value = null
  try {
    const content = await workspaceApi.readFile(props.workspaceId, newPath, signal)
    if (signal.aborted) return
    openTabs.push({ id: newPath, name: tabName(newPath), reads: 0 })
    activeTab.value = newPath
    await nextTick()
    setContent(content, newPath)
    emit('activeChange', newPath)
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = e instanceof Error ? e.message : 'Failed to load file'
  } finally {
    if (!signal.aborted) {
      loading.value = false
    }
  }
}, { immediate: true })

onUnmounted(() => {
  loadAbortController?.abort()
})
</script>

<template>
  <div class="editor-panel">
    <!-- Tab bar -->
    <div class="editor-tabs">
      <div class="editor-tab-list">
        <div
          v-for="tab in openTabs"
          :key="tab.id"
          class="editor-tab"
          :class="{ active: tab.id === activeTab, outdated: outdated.has(tab.id) }"
          :title="outdatedText(tab.id)?.title"
          @click="selectTab(tab.id)"
        >
          <span class="tab-icon">
            <span v-if="isFileDirty(tab.id)" class="dot-modified" />
          </span>
          <span class="tab-name">{{ tab.name }}</span>
          <button
            class="tab-close"
            title="Close"
            @click="closeTab(tab, $event)"
          >×</button>
        </div>
        <div v-if="openTabs.length === 0" class="editor-tab-empty" />
      </div>
      <button
        v-if="openTabs.length > 0"
        type="button"
        class="editor-action"
        :class="{ on: wordWrap }"
        :title="wordWrap ? 'Stop wrapping lines (Alt+Z)' : 'Wrap lines (Alt+Z)'"
        aria-label="Word wrap"
        :aria-pressed="wordWrap"
        :disabled="preferencesLoading || preferencesSaving"
        @click="toggleWordWrap"
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M3 6h18" />
          <path d="M3 12h15a3 3 0 0 1 0 6h-4" />
          <path d="m16 16-2 2 2 2" />
          <path d="M3 18h7" />
        </svg>
      </button>
    </div>

    <div v-if="activeOutdated && !loading && !error" class="editor-outdated" role="status">
      <span class="outdated-text">{{ activeOutdated.text }}</span>
      <button
        v-if="activeOutdated.reload"
        type="button"
        class="outdated-reload"
        :disabled="activeReloading"
        @click="reloadActiveFile"
      >{{ activeReloading ? 'Reloading…' : 'Reload from disk' }}</button>
    </div>

    <!-- Monaco editor container -->
    <div
      v-show="activeIsFile && !loading && !error"
      ref="editorContainer"
      class="editor-container"
    />

    <!-- Loading state -->
    <div v-if="loading" class="editor-empty">
      <span class="loading-text">Loading...</span>
    </div>

    <!-- Error state -->
    <div v-else-if="error" class="editor-empty">
      <span class="error-text">{{ error }}</span>
    </div>

    <!-- Empty state (no tabs open) -->
    <div v-else-if="openTabs.length === 0" class="editor-empty">
      <div class="empty-logo">
        <span class="logo-text">Devpad</span>
      </div>
      <div class="empty-shortcuts">
        <div class="shortcut-row">
          <kbd>Ctrl</kbd> + <kbd>S</kbd>
          <span class="shortcut-label">Save File</span>
        </div>
        <div class="shortcut-row">
          <kbd>Ctrl</kbd> + <kbd>Shift</kbd> + <kbd>S</kbd>
          <span class="shortcut-label">Save All Files</span>
        </div>
        <div class="shortcut-row">
          <kbd>Ctrl</kbd> + <kbd>`</kbd>
          <span class="shortcut-label">Toggle Terminal</span>
        </div>
        <div class="shortcut-row">
          <kbd>Alt</kbd> + <kbd>Z</kbd>
          <span class="shortcut-label">Toggle Word Wrap</span>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.editor-panel {
  display: flex;
  flex-direction: column;
  height: 100%;
  background: var(--ide-surface-bg);
}

/* Tabs: each floats in the bar, clear of the panel's rounded corners. The
   tabs scroll; the editor's actions stay at the bar's end. */
.editor-tabs {
  display: flex;
  align-items: stretch;
  gap: var(--space-1);
  padding: 5px;
  background: var(--ide-header-bg);
  border-bottom: 0.5px solid var(--border-hairline);
  height: 38px;
  flex-shrink: 0;
}

.editor-tab-list {
  display: flex;
  align-items: stretch;
  gap: 2px;
  flex: 1;
  min-width: 0;
  overflow-x: auto;
  overflow-y: hidden;
}

.editor-tab-list::-webkit-scrollbar {
  height: 0;
}

.editor-action {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  width: 28px;
  color: var(--text-tertiary);
  border: 0.5px solid transparent;
  border-radius: var(--radius-md);
  transition: color var(--transition-fast), background var(--transition-fast);
}

.editor-action:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.editor-action.on {
  color: var(--accent);
  background: var(--accent-glow);
  border-color: var(--accent-border);
}

.editor-action:disabled {
  opacity: 0.6;
  cursor: default;
}

.editor-tab {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 var(--space-2);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
  border: 0.5px solid transparent;
  border-radius: var(--radius-md);
  cursor: pointer;
  transition: color var(--transition-fast), background var(--transition-fast);
  white-space: nowrap;
  flex-shrink: 0;
}

.editor-tab:hover {
  background: var(--bg-hover);
}

.editor-tab.active {
  color: var(--text-primary);
  font-weight: 500;
  background: var(--ide-surface-bg);
  border-color: var(--border-subtle);
}

.tab-icon {
  display: flex;
  align-items: center;
  width: 6px;
}

.dot-modified {
  display: block;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-tertiary);
}

.tab-close {
  font-size: var(--font-size-md);
  line-height: 1;
  color: var(--text-tertiary);
  border-radius: var(--radius-sm);
  width: 18px;
  height: 18px;
  display: flex;
  align-items: center;
  justify-content: center;
  transition: all var(--transition-fast);
}

.tab-close:hover {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.editor-tab.outdated .tab-name {
  color: var(--attention);
}

.editor-outdated {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2) var(--space-3);
  flex-shrink: 0;
  padding: var(--space-2) var(--space-3);
  border-bottom: 0.5px solid var(--attention-border);
  background: var(--attention-bg);
  font-size: var(--font-size-xs);
  color: var(--text-primary);
}

.outdated-text {
  flex: 1 1 240px;
}

.outdated-reload {
  flex-shrink: 0;
  padding: 2px var(--space-2);
  border: 0.5px solid var(--attention-border);
  border-radius: var(--radius-sm);
  font-size: var(--font-size-xs);
  color: var(--text-primary);
  transition: background var(--transition-fast);
}

.outdated-reload:hover:not(:disabled) {
  background: var(--bg-hover);
}

.outdated-reload:disabled {
  opacity: 0.6;
  cursor: default;
}

/* Monaco container */
.editor-container {
  flex: 1;
  overflow: hidden;
}

/* Force opaque backgrounds on Monaco's absolutely-positioned overlay elements
   so that horizontally-scrolled content doesn't bleed through the minimap or
   overview ruler area on the right side of the editor. */
.editor-container :deep(.monaco-editor .minimap) {
  background-color: var(--ide-surface-bg);
}
.editor-container :deep(.monaco-editor .minimap-gutter) {
  background-color: var(--ide-surface-bg);
}
.editor-container :deep(.monaco-editor .decorationsOverviewRuler) {
  background-color: var(--ide-surface-bg);
}
.editor-container :deep(.monaco-editor .monaco-scrollable-element > .scrollbar.vertical) {
  background-color: var(--ide-surface-bg);
}

/* Empty state */
.editor-empty {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-8);
}

.empty-logo {
  opacity: 0.08;
}

.logo-text {
  font-size: 4rem;
  font-weight: 500;
  color: var(--accent);
}

.empty-shortcuts {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.shortcut-row {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: var(--font-size-xs);
  color: var(--text-muted);
}

.shortcut-label {
  margin-left: var(--space-2);
  color: var(--text-secondary);
}

kbd {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 22px;
  height: 22px;
  padding: 0 6px;
  background: var(--bg-surface);
  border: 0.5px solid var(--border-default);
  border-radius: var(--radius-sm);
  font-family: var(--font-sans);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.loading-text {
  color: var(--text-muted);
  font-size: var(--font-size-sm);
}

.error-text {
  color: var(--accent-rose);
  font-size: var(--font-size-sm);
}
</style>
