import { ref, shallowRef, reactive, computed, onBeforeUnmount, watch, toValue, type Ref, type MaybeRefOrGetter } from 'vue'
import type * as MonacoType from 'monaco-editor'
import { DEVPAD_MONACO_THEME, registerDevpadTheme } from '@/theme'
import { codeFontFamily, codeFontFeatures } from '@/utils/codeFont'
import EditorWorker from 'monaco-editor/editor/editor.worker?worker'
import CssWorker from 'monaco-editor/language/css/css.worker?worker'
import HtmlWorker from 'monaco-editor/language/html/html.worker?worker'
import JsonWorker from 'monaco-editor/language/json/json.worker?worker'
import TsWorker from 'monaco-editor/language/typescript/ts.worker?worker'

let monaco: typeof MonacoType | null = null
let monacoPromise: Promise<typeof MonacoType> | null = null

function getMonacoWorker(_workerId: string, label: string): Worker {
  switch (label) {
    case 'css':
    case 'scss':
    case 'less':
      return new CssWorker()
    case 'html':
    case 'handlebars':
    case 'razor':
      return new HtmlWorker()
    case 'json':
      return new JsonWorker()
    case 'typescript':
    case 'javascript':
      return new TsWorker()
    default:
      return new EditorWorker()
  }
}

// Monaco places the cursor and selections by character widths it measures
// once, when the first editor is laid out, which can be before the editor's
// font has arrived: the widths are then the fallback font's. So it measures
// again whenever font files finish loading, later ones (italics, another
// script) included.
function remeasureAsFontsArrive(m: typeof MonacoType) {
  document.fonts.addEventListener('loadingdone', (event) => {
    if (event.fontfaces.length > 0) m.editor.remeasureFonts()
  })
}

/**
 * The editors' line height, as a multiple of the font size. Left to itself
 * Monaco picks one by operating system (1.5 on a Mac, 1.35 elsewhere), so
 * the same file would be set tighter on Windows and Linux than on a Mac.
 */
export const EDITOR_LINE_HEIGHT = 1.5

export async function loadMonaco(): Promise<typeof MonacoType> {
  if (monaco) return monaco
  if (!monacoPromise) {
    self.MonacoEnvironment = { getWorker: getMonacoWorker }
    monacoPromise = import('monaco-editor').then((m) => {
      monaco = m
      remeasureAsFontsArrive(m)
      return m
    })
  }
  return monacoPromise
}

/** Map file extensions to Monaco language IDs */
export function getLanguageFromPath(filePath: string): string {
  const ext = filePath.split('.').pop()?.toLowerCase() ?? ''
  const map: Record<string, string> = {
    ts: 'typescript',
    tsx: 'typescript',
    js: 'javascript',
    jsx: 'javascript',
    json: 'json',
    html: 'html',
    htm: 'html',
    css: 'css',
    scss: 'scss',
    less: 'less',
    vue: 'html',
    md: 'markdown',
    yaml: 'yaml',
    yml: 'yaml',
    xml: 'xml',
    sql: 'sql',
    py: 'python',
    go: 'go',
    rs: 'rust',
    java: 'java',
    c: 'c',
    cpp: 'cpp',
    h: 'c',
    hpp: 'cpp',
    cs: 'csharp',
    rb: 'ruby',
    php: 'php',
    sh: 'shell',
    bash: 'shell',
    zsh: 'shell',
    dockerfile: 'dockerfile',
    toml: 'ini',
    ini: 'ini',
    env: 'ini',
    makefile: 'plaintext',
    txt: 'plaintext',
    log: 'plaintext',
    svg: 'xml',
  }

  // Handle Dockerfile, Makefile etc.
  const name = filePath.split('/').pop()?.toLowerCase() ?? ''
  if (name === 'dockerfile') return 'dockerfile'
  if (name === 'makefile') return 'plaintext'
  if (name === '.gitignore' || name === '.dockerignore') return 'plaintext'
  if (name === 'go.mod' || name === 'go.sum') return 'go'

  return map[ext] ?? 'plaintext'
}

export function useMonacoEditor(
  container: Ref<HTMLElement | null>,
  options?: {
    readOnly?: boolean
    minimap?: MaybeRefOrGetter<boolean>
    // Wraps long lines to the editor's width.
    wordWrap?: MaybeRefOrGetter<boolean>
  },
) {
  const editorInstance = shallowRef<MonacoType.editor.IStandaloneCodeEditor | null>(null)
  const isDirty = ref(false)
  const isLoading = ref(true)

  // Per-file models and view states
  const models = new Map<string, MonacoType.editor.ITextModel>()
  const viewStates = new Map<string, MonacoType.editor.ICodeEditorViewState | null>()
  const dirtyFiles = reactive(new Set<string>())
  // What each file was last loaded or saved as, which its edits are on top of.
  const bases = new Map<string, string>()
  // When each file was last edited, by performance.now().
  const editedAt = new Map<string, number>()
  // Set while a file's content is being replaced, which isn't an edit.
  let replacing = false
  let activeFilePath: string | null = null

  let editorReady: Promise<void> | null = null
  let resolveEditorReady: (() => void) | null = null

  function initEditorReadyPromise() {
    editorReady = new Promise<void>((resolve) => {
      resolveEditorReady = resolve
    })
  }
  initEditorReadyPromise()

  async function createEditor() {
    if (!container.value || editorInstance.value) return

    const m = await loadMonaco()
    registerDevpadTheme(m)

    if (!container.value) return // container may have been removed during await
    isLoading.value = false

    editorInstance.value = m.editor.create(container.value, {
      theme: DEVPAD_MONACO_THEME,
      readOnly: options?.readOnly ?? false,
      automaticLayout: true,
      minimap: {
        enabled: toValue(options?.minimap ?? true),
        scale: 1,
        showSlider: 'mouseover',
        renderCharacters: false,
        maxColumn: 80,
      },
      lineNumbers: 'on',
      fontSize: 14,
      lineHeight: EDITOR_LINE_HEIGHT,
      fontFamily: codeFontFamily(),
      fontLigatures: codeFontFeatures(),
      tabSize: 2,
      insertSpaces: true,
      renderWhitespace: 'selection',
      smoothScrolling: true,
      cursorBlinking: 'smooth',
      cursorSmoothCaretAnimation: 'on',
      padding: { top: 8, bottom: 8 },
      scrollBeyondLastLine: false,
      bracketPairColorization: { enabled: true },
      guides: {
        bracketPairs: true,
        indentation: true,
      },
      overviewRulerLanes: 0,
      hideCursorInOverviewRuler: true,
      renderLineHighlight: 'line',
      contextmenu: true,
      wordWrap: toValue(options?.wordWrap ?? false) ? 'on' : 'off',
      scrollbar: {
        verticalScrollbarSize: 8,
        horizontalScrollbarSize: 8,
        useShadows: false,
      },
    })

    editorInstance.value.onDidChangeModelContent(() => {
      if (replacing || !activeFilePath) return
      editedAt.set(activeFilePath, performance.now())
      setDirty(activeFilePath, true)
    })

    resolveEditorReady?.()
  }

  /** Open or update a file's model and switch the editor to it */
  async function setContent(content: string, filePath: string) {
    await editorReady
    if (!editorInstance.value || !monaco) return

    // Save view state of the previous file
    if (activeFilePath && activeFilePath !== filePath) {
      viewStates.set(activeFilePath, editorInstance.value.saveViewState())
    }

    const language = getLanguageFromPath(filePath)
    let model = models.get(filePath)

    if (!model) {
      const normalizedPath = filePath.startsWith('/') ? filePath : `/${filePath}`
      const uri = monaco.Uri.from({ scheme: 'devpad', path: normalizedPath })
      model = monaco.editor.createModel(content, language, uri)
      models.set(filePath, model)
    } else {
      replaceContent(model, content)
      monaco.editor.setModelLanguage(model, language)
    }
    bases.set(filePath, content)

    editorInstance.value.setModel(model)

    // Restore view state if we had one
    const savedState = viewStates.get(filePath)
    if (savedState) {
      editorInstance.value.restoreViewState(savedState)
    }

    activeFilePath = filePath
    isDirty.value = dirtyFiles.has(filePath)
  }

  /** Switch to an already-open file without reloading content */
  function switchToFile(filePath: string) {
    if (!editorInstance.value) return
    const model = models.get(filePath)
    if (!model) return

    // Save current view state
    if (activeFilePath && activeFilePath !== filePath) {
      viewStates.set(activeFilePath, editorInstance.value.saveViewState())
    }

    editorInstance.value.setModel(model)

    const savedState = viewStates.get(filePath)
    if (savedState) {
      editorInstance.value.restoreViewState(savedState)
    }

    activeFilePath = filePath
    isDirty.value = dirtyFiles.has(filePath)
  }

  /** Close a file's model and clean up */
  function closeFile(filePath: string) {
    const model = models.get(filePath)
    if (model) {
      model.dispose()
      models.delete(filePath)
    }
    viewStates.delete(filePath)
    dirtyFiles.delete(filePath)
    bases.delete(filePath)
    editedAt.delete(filePath)

    if (activeFilePath === filePath) {
      activeFilePath = null
      isDirty.value = false
    }
  }

  // Sets a model's content unless it has it already, which would reset its
  // undo stack.
  function replaceContent(model: MonacoType.editor.ITextModel, content: string) {
    if (model.getValue() === content) return
    replacing = true
    try {
      model.setValue(content)
    } finally {
      replacing = false
    }
  }

  /** Replace an open file's content, such as after a branch switch, and mark it clean */
  function reloadFile(filePath: string, content: string) {
    const model = models.get(filePath)
    if (!model) return
    replaceContent(model, content)
    bases.set(filePath, content)
    setDirty(filePath, false)
  }

  /** Whether the user has edited an open file since a time by performance.now() */
  function editedSince(filePath: string, since: number): boolean {
    return (editedAt.get(filePath) ?? -Infinity) >= since
  }

  /**
   * Keep an open file's edits over what disk now holds, null when that's
   * nothing or isn't known. Returns whether saving them would replace
   * something else: what disk holds is neither what they were made on nor
   * what they come to.
   */
  function keepEdits(filePath: string, onDisk: string | null): boolean {
    const model = models.get(filePath)
    if (!model) return false
    if (model.getValue() === onDisk) {
      markSaved(filePath, onDisk)
      return false
    }
    // Even a file saved meanwhile, since disk no longer has what was saved.
    setDirty(filePath, true)
    return bases.get(filePath) !== onDisk
  }

  function isFileDirty(filePath: string): boolean {
    return dirtyFiles.has(filePath)
  }

  function setDirty(filePath: string, dirty: boolean) {
    if (dirty) dirtyFiles.add(filePath)
    else dirtyFiles.delete(filePath)
    if (activeFilePath === filePath) {
      isDirty.value = dirty
    }
  }

  /** Note that an open file was saved as content; it may have been edited since it was sent */
  function markSaved(filePath: string, content: string) {
    const model = models.get(filePath)
    if (!model) return
    bases.set(filePath, content)
    if (model.getValue() === content) setDirty(filePath, false)
  }

  function getContent(): string {
    return editorInstance.value?.getValue() ?? ''
  }

  function getFileContent(filePath: string): string {
    const model = models.get(filePath)
    return model?.getValue() ?? ''
  }

  function getDirtyFiles(): string[] {
    return [...dirtyFiles]
  }

  const hasDirtyFiles = computed(() => dirtyFiles.size > 0)

  function dispose() {
    models.forEach((m) => m.dispose())
    models.clear()
    viewStates.clear()
    dirtyFiles.clear()
    bases.clear()
    editedAt.clear()
    editorInstance.value?.dispose()
    editorInstance.value = null
  }

  // Create editor when container is available
  watch(container, (el) => {
    if (el && !editorInstance.value) {
      createEditor()
    }
  })

  watch(
    () => toValue(options?.minimap ?? true),
    (enabled) => editorInstance.value?.updateOptions({ minimap: { enabled } }),
  )

  watch(
    () => toValue(options?.wordWrap ?? false),
    (wrap) => editorInstance.value?.updateOptions({ wordWrap: wrap ? 'on' : 'off' }),
  )

  onBeforeUnmount(() => {
    dispose()
  })

  return {
    editor: editorInstance,
    isDirty,
    isLoading,
    hasDirtyFiles,
    createEditor,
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
    dispose,
  }
}
