<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import { ApiError } from '@/api/client'
import { commandActive, runApi } from '@/api/run'
import { currentTheme, terminalTheme } from '@/theme'
import { codeFontFamily, codeFontReady } from '@/utils/codeFont'
import { useRunStore } from '@/stores/runs'

// Shows a command's output as its terminal drew it, following it while it
// runs. The output is read only: a run takes no input.

const props = defineProps<{
  workspaceId: number
  // The command shown, null for none.
  commandId: string | null
  // Whether the panel is on screen, which is when the terminal can be
  // measured.
  visible: boolean
}>()

const runs = useRunStore()
const host = ref<HTMLElement | null>(null)

// How long a read waits for output while the command runs.
const WAIT_MS = 5000
// How long to wait after a read fails before the next.
const RETRY_MS = 2000

let terminal: Terminal | null = null
let fit: FitAddon | null = null
let observer: ResizeObserver | null = null
// Each follow is a token, which a newer follow or unmounting cancels.
let following: { cancelled: boolean } | null = null

function fitTerminal() {
  if (!terminal || !fit || !props.visible || !host.value?.offsetParent) return
  fit.fit()
  runs.setTerminalSize(terminal.cols, terminal.rows)
}

function note(text: string) {
  terminal?.write(`\r\n\x1b[2m[${text}]\x1b[0m\r\n`)
}

async function follow(commandId: string, token: { cancelled: boolean }) {
  let cursor = 0
  let running = true
  while (!token.cancelled) {
    let read
    try {
      read = await runApi.output(props.workspaceId, commandId, cursor, running ? WAIT_MS : 0)
    } catch (e) {
      if (token.cancelled) return
      if (e instanceof ApiError && e.status === 404) {
        note('This output is no longer kept')
        return
      }
      await new Promise((resolve) => setTimeout(resolve, RETRY_MS))
      continue
    }
    if (token.cancelled) return
    if (read.truncated && read.cursor > cursor) {
      if (cursor > 0) note('Output dropped here: the workspace keeps the last megabyte')
      else terminal?.write('\x1b[2m[Earlier output dropped: the workspace keeps the last megabyte]\x1b[0m\r\n')
    }
    if (read.output) terminal?.write(read.output)
    cursor = read.next_cursor
    running = commandActive(read.status)
    if (!running && !read.has_more) {
      runs.ended(commandId)
      return
    }
  }
}

function start(commandId: string | null) {
  if (following) following.cancelled = true
  following = null
  // Not open yet: opening it starts the command shown by then.
  if (!terminal) return
  terminal.reset()
  if (!commandId) return
  const token = { cancelled: false }
  following = token
  void follow(commandId, token)
}

let unmounted = false

onMounted(async () => {
  // xterm sizes its cells from the font once, as it opens.
  await codeFontReady()
  if (unmounted || !host.value) return
  terminal = new Terminal({
    fontSize: 13,
    // The font's own line: see TerminalPanel.
    lineHeight: 1,
    fontFamily: codeFontFamily(),
    fontWeight: '400',
    fontWeightBold: '700',
    theme: terminalTheme(),
    minimumContrastRatio: 4.5,
    disableStdin: true,
    cursorBlink: false,
    cursorInactiveStyle: 'none',
    // Commands an agent starts write bare newlines, not a terminal's.
    convertEol: true,
    scrollback: 10000,
  })
  fit = new FitAddon()
  terminal.loadAddon(fit)
  terminal.open(host.value)
  observer = new ResizeObserver(() => fitTerminal())
  observer.observe(host.value)
  fitTerminal()
  start(props.commandId)
})

onBeforeUnmount(() => {
  unmounted = true
  if (following) following.cancelled = true
  observer?.disconnect()
  terminal?.dispose()
  terminal = null
  fit = null
})

watch(() => [props.workspaceId, props.commandId] as const, ([, id]) => start(id))
watch(() => props.visible, (visible) => {
  if (visible) requestAnimationFrame(() => fitTerminal())
})
watch(currentTheme, () => {
  if (terminal) terminal.options.theme = terminalTheme()
})
</script>

<template>
  <div ref="host" class="run-output" />
</template>

<style scoped>
.run-output {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  padding: var(--space-1) var(--space-2);
  background: var(--terminal-bg);
}

.run-output :deep(.xterm) {
  height: 100%;
  width: 100%;
  font-family: var(--font-mono);
  font-synthesis: none;
  font-variant-ligatures: none;
  font-feature-settings: "liga" 0, "calt" 0;
}

.run-output :deep(.xterm-screen),
.run-output :deep(.xterm-viewport) {
  background-color: var(--terminal-bg);
}

.run-output :deep(.xterm-viewport) {
  overflow-y: auto !important;
}
</style>
