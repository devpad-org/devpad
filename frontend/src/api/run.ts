import { apiClient } from './client'

// A command the workspace's .devpad/run.yml names, which the IDE starts and
// stops with a click.
export interface RunConfiguration {
  name: string
  run: string
  // Relative to /workspace; absent for /workspace itself.
  cwd?: string
  // The port it serves on, which the IDE offers to preview.
  port?: number
}

export interface RunConfigurations {
  // The run file read, '' when the workspace has none.
  file: string
  configurations: RunConfiguration[]
  // Why the file can't be read, absent when it can.
  error?: string
}

// Who started a command: a run configuration, an AI agent's start_command,
// a project's setup script, or nobody said (an agent from before sources).
export type CommandSource = 'run' | 'agent' | 'setup' | ''

export type CommandStatus = 'starting' | 'running' | 'stopping' | 'exited' | 'stopped'

// A long-running command in the workspace, as its agent keeps it: running,
// or for a while after it finished.
export interface WorkspaceCommand {
  command_id: string
  // Cut short in a list when it is long.
  command: string
  cwd: string
  status: CommandStatus
  exit_code?: number
  error?: string
  started_at: string
  finished_at?: string
  cursor: number
  source?: CommandSource
  // The run configuration it runs, for a run's only.
  name?: string
}

export interface CommandOutput {
  command_id: string
  status: CommandStatus
  output: string
  // Where this read starts, later than asked once older output was dropped.
  cursor: number
  next_cursor: number
  // Output before cursor was dropped: the agent keeps the last megabyte.
  truncated: boolean
  has_more: boolean
  exit_code?: number
  error?: string
}

// The body of a 409 that refuses to start a configuration that runs.
export interface RunningRefusal {
  error: string
  reason: 'running'
  running: WorkspaceCommand
}

export function isRunningRefusal(body: unknown): body is RunningRefusal {
  return typeof body === 'object' && body !== null && (body as { reason?: unknown }).reason === 'running'
}

export function commandActive(status: CommandStatus): boolean {
  return status === 'starting' || status === 'running' || status === 'stopping'
}

export const runApi = {
  configurations(workspaceId: number): Promise<RunConfigurations> {
    return apiClient.get<RunConfigurations>(`/api/workspaces/${workspaceId}/run-configurations`)
  },

  // Starts a configuration as the run file says it now, in a terminal of
  // the size given; restart stops it first if it runs.
  start(workspaceId: number, name: string, opts: { cols: number; rows: number; restart?: boolean }): Promise<WorkspaceCommand> {
    return apiClient.post<WorkspaceCommand>(
      `/api/workspaces/${workspaceId}/run-configurations/${encodeURIComponent(name)}/start`,
      { cols: opts.cols, rows: opts.rows, restart: opts.restart ?? false },
    )
  },

  async commands(workspaceId: number): Promise<WorkspaceCommand[]> {
    const res = await apiClient.get<{ commands: WorkspaceCommand[] }>(`/api/workspaces/${workspaceId}/commands`)
    return res.commands
  },

  // Reads output from cursor, waiting up to waitMs for some while it runs.
  output(workspaceId: number, commandId: string, cursor: number, waitMs: number): Promise<CommandOutput> {
    return apiClient.get<CommandOutput>(
      `/api/workspaces/${workspaceId}/commands/${encodeURIComponent(commandId)}/output?cursor=${cursor}&wait_ms=${waitMs}`,
    )
  },

  // Stops a command and all it started, resolving once it has ended.
  stop(workspaceId: number, commandId: string): Promise<WorkspaceCommand> {
    return apiClient.post<WorkspaceCommand>(`/api/workspaces/${workspaceId}/commands/${encodeURIComponent(commandId)}/stop`, {})
  },
}

// What a new run file starts with: one configuration to edit.
// The run file the IDE creates; a workspace may have .devpad/run.yaml
// instead, which RunConfigurations.file names.
export const RUN_FILE = '.devpad/run.yml'

// Whether a path the file watcher names may change what the run file says:
// either run file, or the folder holding them.
export function touchesRunFile(path: string): boolean {
  return path === '/workspace/.devpad' || path === '/workspace/.devpad/run.yml' || path === '/workspace/.devpad/run.yaml'
}

export const RUN_FILE_TEMPLATE = `# Commands to start and stop from the IDE's Run menu.
# See the docs: Projects > Run configurations.
configurations:
  dev:
    run: npm run dev
    # cwd: frontend   # where it runs, relative to /workspace
    # port: 5173      # offers Open preview while it runs
`
