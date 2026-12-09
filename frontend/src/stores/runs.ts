import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { ApiError } from '@/api/client'
import {
  RUN_FILE,
  RUN_FILE_TEMPLATE,
  commandActive,
  isRunningRefusal,
  runApi,
  touchesRunFile,
  type RunConfiguration,
  type RunConfigurations,
  type WorkspaceCommand,
} from '@/api/run'
import { workspaceApi } from '@/api/workspaces'
import { useFileWatcher } from '@/composables/useFileWatcher'
import { pollFailure, usePolling, type PollOutcome } from '@/composables/usePolling'
import { useToastStore } from '@/stores/toasts'

// The IDE's run configurations: what the workspace's .devpad/run.yml names,
// and the long-running commands its agent keeps, those the user started
// from here and those agents started. IdeView binds it to its running
// workspace; the title bar's Run menu and the Run panel read it, and start
// and stop through it.

// How often the list of commands is read, which tells of commands that
// ended or that an agent started.
const COMMANDS_POLL_MS = 3000

// How long the run file is left after it changes before it is read again,
// so that a save that writes it in steps is read once.
const RUN_FILE_SETTLE_MS = 300

// A row of the Run panel: a configuration from the run file, with the last
// command that ran it, or a command an agent started.
export interface RunEntry {
  key: string
  label: string
  configuration: RunConfiguration | null
  command: WorkspaceCommand | null
}

export function runKey(name: string): string {
  return `run:${name}`
}

function commandKey(id: string): string {
  return `cmd:${id}`
}

function selectionStorageKey(workspaceId: number): string {
  return `devpad.run.selected.${workspaceId}`
}

export const useRunStore = defineStore('runs', () => {
  const toasts = useToastStore()

  const workspaceId = ref(0)
  // What the run file says, null until read.
  const configs = ref<RunConfigurations | null>(null)
  // Why the run file couldn't be read at all, as opposed to read and found
  // wrong, which configs.error says.
  const configsError = ref('')
  const commands = ref<WorkspaceCommand[]>([])
  // The workspace's agent is from before run configurations, which takes a
  // restart of the workspace. The list is still asked for, less often, so
  // a restart from anywhere clears it.
  const agentOutdated = ref(false)
  // The configuration the title bar's Run button runs.
  const selectedName = ref<string | null>(null)
  // The row the Run panel shows.
  const shownKey = ref<string | null>(null)
  // The configurations and commands a start or stop is under way for, by
  // key.
  const busy = ref<ReadonlySet<string>>(new Set())
  // Bumped to ask the IDE to show the Run panel.
  const revealSeq = ref(0)
  // The size of the Run panel's terminal, which a command starts with.
  let ttySize = { cols: 120, rows: 30 }
  // Bumped by bind, so an answer about a workspace no longer bound is
  // dropped.
  let generation = 0

  const configurations = computed(() => configs.value?.configurations ?? [])

  // The newest command that ran each configuration, by name.
  const latestByName = computed(() => {
    const latest = new Map<string, WorkspaceCommand>()
    for (const c of commands.value) {
      if (c.source === 'run' && c.name) latest.set(c.name, c)
    }
    return latest
  })

  // The Run panel's rows: every configuration in the run file's order, any
  // configuration that ran but has since left the file, and the commands
  // agents started that still run, or that the panel shows.
  const entries = computed<RunEntry[]>(() => {
    const rows: RunEntry[] = []
    const named = new Set<string>()
    for (const configuration of configurations.value) {
      named.add(configuration.name)
      rows.push({
        key: runKey(configuration.name),
        label: configuration.name,
        configuration,
        command: latestByName.value.get(configuration.name) ?? null,
      })
    }
    for (const [name, command] of latestByName.value) {
      if (!named.has(name)) rows.push({ key: runKey(name), label: name, configuration: null, command })
    }
    for (const command of commands.value) {
      if (command.source === 'run' || command.source === 'setup') continue
      const key = commandKey(command.command_id)
      if (!commandActive(command.status) && key !== shownKey.value) continue
      rows.push({ key, label: command.command, configuration: null, command })
    }
    return rows
  })

  const shown = computed(() => entries.value.find((e) => e.key === shownKey.value) ?? null)
  const selected = computed(() => configurations.value.find((c) => c.name === selectedName.value) ?? configurations.value[0] ?? null)
  const runningCount = computed(() => commands.value.filter((c) => c.source !== 'setup' && commandActive(c.status)).length)

  const polling = usePolling(readCommands, COMMANDS_POLL_MS, computed(() => workspaceId.value > 0))

  // The run file is read again whenever it changes, however it does: saved
  // in the editor, written in a terminal, or brought by a pull. Pinia makes
  // the store inside whichever component first asks for it, and the watcher
  // must not close with that component.
  const watcher = useFileWatcher(() => workspaceId.value, { closeOnUnmount: false })
  let runFileTimer: ReturnType<typeof setTimeout> | null = null
  function runFileChanged() {
    if (runFileTimer) clearTimeout(runFileTimer)
    runFileTimer = setTimeout(() => {
      runFileTimer = null
      void refreshConfigs()
    }, RUN_FILE_SETTLE_MS)
  }
  watcher.onEvent((event) => {
    if (touchesRunFile(event.path)) runFileChanged()
  })
  watcher.onResync(runFileChanged)

  // Binds the store to a workspace, or with 0 to none, dropping everything
  // it knew of the last one.
  function bind(id: number) {
    if (id === workspaceId.value) return
    generation++
    workspaceId.value = id
    configs.value = null
    configsError.value = ''
    commands.value = []
    agentOutdated.value = false
    busy.value = new Set()
    shownKey.value = null
    selectedName.value = id ? localStorage.getItem(selectionStorageKey(id)) : null
    if (runFileTimer) clearTimeout(runFileTimer)
    runFileTimer = null
    if (id) {
      watcher.connect()
      void refreshConfigs()
    } else {
      watcher.disconnect()
    }
  }

  // Reads the run file again, as it is in the workspace now.
  async function refreshConfigs() {
    const id = workspaceId.value
    const gen = generation
    if (!id) return
    try {
      const read = await runApi.configurations(id)
      if (gen !== generation) return
      configs.value = read
      configsError.value = ''
      if (!shownKey.value && read.configurations.length) shownKey.value = runKey(read.configurations[0].name)
    } catch (e) {
      if (gen !== generation) return
      configsError.value = e instanceof Error ? e.message : 'The run file could not be read.'
    }
  }

  // Creates the run file from its template and says where it is, or where
  // the run file the workspace already has is, which it leaves as it is:
  // what the IDE last read may be old, as the user or a pull may have
  // written one since. Null when it is neither.
  async function createRunFile(): Promise<string | null> {
    const id = workspaceId.value
    const gen = generation
    if (!id) return null
    await refreshConfigs()
    if (gen !== generation) return null
    if (configsError.value) {
      toasts.show({ tone: 'error', key: 'run-file', text: `Couldn't create ${RUN_FILE}`, detail: configsError.value })
      return null
    }
    if (configs.value?.file) return configs.value.file
    try {
      await workspaceApi.writeFile(id, `/workspace/${RUN_FILE}`, RUN_FILE_TEMPLATE)
    } catch (e) {
      if (gen === generation) {
        toasts.show({ tone: 'error', key: 'run-file', text: `Couldn't create ${RUN_FILE}`, detail: e instanceof Error ? e.message : undefined })
      }
      return null
    }
    if (gen !== generation) return null
    await refreshConfigs()
    return RUN_FILE
  }

  async function readCommands(): Promise<PollOutcome> {
    const id = workspaceId.value
    const gen = generation
    if (!id) return 'stop'
    try {
      const list = await runApi.commands(id)
      if (gen !== generation) return
      commands.value = list
      agentOutdated.value = false
    } catch (e) {
      if (gen !== generation) return
      if (e instanceof ApiError && e.status === 409 && (e.body as { reason?: string } | null)?.reason === 'agent_outdated') {
        agentOutdated.value = true
        commands.value = []
        // Asked again, backing off, until the workspace restarts with an
        // agent that lists its commands.
        return 'failed'
      }
      return pollFailure(e)
    }
  }

  // Puts a command's newest status in the list, as a start or stop answers.
  function note(command: WorkspaceCommand) {
    const old = commands.value.find((c) => c.command_id === command.command_id)
    // A listed command keeps its place, and its clipped text, which the
    // list gives.
    commands.value = old
      ? commands.value.map((c) => (c.command_id === command.command_id ? { ...command, command: old.command } : c))
      : [...commands.value, command]
  }

  function setBusy(key: string, on: boolean) {
    const next = new Set(busy.value)
    if (on) next.add(key)
    else next.delete(key)
    busy.value = next
  }

  function select(name: string) {
    selectedName.value = name
    if (workspaceId.value) localStorage.setItem(selectionStorageKey(workspaceId.value), name)
  }

  function show(key: string, reveal = false) {
    shownKey.value = key
    if (reveal) revealSeq.value++
  }

  function setTerminalSize(cols: number, rows: number) {
    if (cols > 0 && rows > 0) ttySize = { cols, rows }
  }

  // Starts a configuration, or with restart stops it first if it runs, and
  // shows it in the Run panel.
  async function run(name: string, restart = false) {
    const id = workspaceId.value
    const gen = generation
    const key = runKey(name)
    if (!id || busy.value.has(key)) return
    setBusy(key, true)
    show(key, true)
    try {
      note(await runApi.start(id, name, { ...ttySize, restart }))
    } catch (e) {
      if (gen !== generation) return
      if (e instanceof ApiError && isRunningRefusal(e.body)) {
        // It was already running, as another tab may have started it.
        note(e.body.running)
        return
      }
      if (e instanceof ApiError && (e.status === 404 || e.status === 422)) void refreshConfigs()
      toasts.show({ tone: 'error', key: `run:${name}`, text: `Couldn't ${restart ? 'restart' : 'run'} ${name}`, detail: e instanceof Error ? e.message : undefined })
    } finally {
      if (gen === generation) setBusy(key, false)
    }
  }

  // Stops a command and everything it started.
  async function stop(entry: RunEntry) {
    const id = workspaceId.value
    const gen = generation
    const command = entry.command
    if (!id || !command || busy.value.has(entry.key)) return
    setBusy(entry.key, true)
    try {
      note(await runApi.stop(id, command.command_id))
    } catch (e) {
      if (gen !== generation) return
      toasts.show({ tone: 'error', key: entry.key, text: `Couldn't stop ${entry.label}`, detail: e instanceof Error ? e.message : undefined })
    } finally {
      if (gen === generation) {
        setBusy(entry.key, false)
        void polling.poll()
      }
    }
  }

  // Tells the store its workspace restarted: the agent may be a new one,
  // and the commands the old one ran have ended.
  function restarted() {
    if (!workspaceId.value) return
    void refreshConfigs()
    void polling.poll()
  }

  // Tells the store a command it shows has ended, as its output says,
  // before the next list does.
  function ended(commandId: string) {
    if (commands.value.some((c) => c.command_id === commandId && commandActive(c.status))) void polling.poll()
  }

  return {
    workspaceId,
    configs,
    configsError,
    configurations,
    commands,
    agentOutdated,
    selectedName,
    selected,
    shownKey,
    shown,
    entries,
    busy,
    revealSeq,
    runningCount,
    latestByName,
    bind,
    refreshConfigs,
    createRunFile,
    refreshCommands: () => polling.poll(),
    select,
    show,
    setTerminalSize,
    run,
    stop,
    ended,
    restarted,
  }
})
