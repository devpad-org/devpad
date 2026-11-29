import type { ChatImage, PlanStep } from '@/api/ai'

export interface ToolDisplaySegment {
  type: 'tool'
  toolCallId: string
  name: string
  args: string
  result?: string
  // Images the tool returned, such as a screenshot read_file opened.
  images?: ChatImage[]
}

export interface ToolGroupDisplay {
  type: 'tool-group'
  key: string
  tools: ToolDisplaySegment[]
}

export function parseToolArgs(args: string): Record<string, unknown> | null {
  try {
    const parsed = JSON.parse(args)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    // Invalid model-provided JSON is displayed as raw text by callers.
  }

  return null
}

export function formatToolArgs(name: string, args: string): string {
  const parsed = parseToolArgs(args)
  if (parsed) {
    if (name === 'update_plan' && Array.isArray(parsed.steps)) {
      const steps = parsed.steps as { title: string; status: string }[]
      return `${steps.length} steps`
    }

    return Object.entries(parsed)
      .map(([k, v]) => {
        if (typeof v === 'string') return `${k}: ${v.length > 80 ? v.slice(0, 80) + '…' : v}`
        if (Array.isArray(v)) return `${k}: [${v.length} items]`
        if (v && typeof v === 'object') return `${k}: {…}`
        return `${k}: ${v}`
      })
      .join(', ')
  }

  return args
}

export function isToolError(seg: ToolDisplaySegment): boolean {
  if (!hasToolResult(seg)) return false
  return seg.result.startsWith('Error:') || seg.result.startsWith('Command failed') || seg.result.startsWith('Command timed out')
}

export function hasToolResult(seg: ToolDisplaySegment): seg is ToolDisplaySegment & { result: string } {
  return seg.result !== undefined
}

export function shouldRenderToolCall(name: string): boolean {
  return name !== 'update_plan' && name !== 'ask_user'
}

export function planStepsFromToolArgs(args: string): PlanStep[] {
  const parsed = parseToolArgs(args)
  const steps = parsed?.steps
  if (!Array.isArray(steps)) return []

  return steps.flatMap((step): PlanStep[] => {
    if (!step || typeof step !== 'object' || Array.isArray(step)) return []
    const record = step as Record<string, unknown>
    const title = record.title
    const status = record.status
    if (
      typeof title !== 'string' ||
      (status !== 'pending' && status !== 'in_progress' && status !== 'completed' && status !== 'failed')
    ) {
      return []
    }
    return [{ title, status }]
  })
}

export function toolGroupKey(name: string): string {
  if (name === 'read_file' || name === 'read_file_lines') return 'read_files'
  if (name === 'write_file') return 'write_files'
  if (name === 'edit_file') return 'edit_files'
  if (name === 'delete_file') return 'delete_files'
  if (name === 'list_files') return 'list_files'
  if (name === 'search_files') return 'search_files'
  if (name === 'run_command') return 'run_commands'
  if (name === 'spawn_sub_agent') return 'spawn_sub_agents'
  if (name === 'wait_for_sub_agents') return 'wait_for_sub_agents'
  return name
}

export function toolFriendlyName(name: string): string {
  switch (name) {
    case 'read_file':
      return 'Read file'
    case 'read_file_lines':
      return 'Read lines'
    case 'write_file':
      return 'Write file'
    case 'edit_file':
      return 'Edit file'
    case 'delete_file':
      return 'Delete file'
    case 'list_files':
      return 'List folder'
    case 'search_files':
      return 'Search files'
    case 'run_command':
      return 'Run command'
    case 'spawn_sub_agent':
      return 'Start sub-agent'
    case 'wait_for_sub_agents':
      return 'Wait for sub-agents'
    case 'list_tasks':
      return 'List tasks'
    case 'get_task':
      return 'Read task'
    case 'create_task':
      return 'Create task'
    case 'start_task':
      return 'Start task'
    case 'request_task_changes':
      return 'Request changes'
    case 'list_merge_requests':
      return 'List merge requests'
    case 'get_merge_request':
      return 'Read merge request'
    case 'create_merge_request':
      return 'Open merge request'
    case 'comment_on_line':
      return 'Comment on line'
    case 'resolve_comment_thread':
      return 'Resolve thread'
    case 'submit_review':
      return 'Submit review'
    case 'read_merge_request_comments':
      return 'Read review comments'
    case 'comment_on_merge_request':
      return 'Comment on merge request'
    default:
      return name.replace(/_/g, ' ')
  }
}

export function toolTargetLabel(seg: ToolDisplaySegment): string {
  switch (seg.name) {
    case 'write_file':
    case 'edit_file':
    case 'delete_file':
      return truncateMiddle(stringArg(seg.args, 'path') || formatToolArgs(seg.name, seg.args))
    case 'read_file':
    case 'read_file_lines': {
      const path = stringArg(seg.args, 'path')
      const startLine = countArg(seg.args, 'start_line')
      const endLine = countArg(seg.args, 'end_line')
      let range = ''
      if (startLine !== null || endLine !== null) range = `:${startLine ?? 1}-${endLine ?? ''}`
      return truncateMiddle(`${path || formatToolArgs(seg.name, seg.args)}${range}`)
    }
    case 'list_files': {
      const path = stringArg(seg.args, 'path')
      return path ? truncateMiddle(path) : 'Project root'
    }
    case 'search_files': {
      const pattern = stringArg(seg.args, 'pattern')
      const pathFilter = stringArg(seg.args, 'path_filter')
      const target = pattern && pathFilter ? `${pattern} in ${pathFilter}` : pattern || pathFilter
      return truncateEnd(target || formatToolArgs(seg.name, seg.args))
    }
    case 'run_command':
      return truncateEnd(stringArg(seg.args, 'command') || formatToolArgs(seg.name, seg.args), 110)
    case 'spawn_sub_agent':
      return truncateEnd(stringArg(seg.args, 'prompt') || formatToolArgs(seg.name, seg.args), 110)
    case 'wait_for_sub_agents': {
      const parsed = parseToolArgs(seg.args)
      const runIds = parsed?.run_ids
      if (Array.isArray(runIds) && runIds.length > 0) return `Runs ${runIds.join(', ')}`
      return formatToolArgs(seg.name, seg.args)
    }
    case 'list_tasks':
    case 'list_merge_requests':
      return `${stringArg(seg.args, 'status') || 'open'}`
    case 'get_task':
    case 'start_task':
    case 'request_task_changes': {
      const id = numberArg(seg.args, 'task_id')
      return id !== null ? `Task #${id}` : formatToolArgs(seg.name, seg.args)
    }
    case 'create_task':
      return truncateEnd(stringArg(seg.args, 'title') || formatToolArgs(seg.name, seg.args))
    case 'create_merge_request': {
      const source = stringArg(seg.args, 'source_branch')
      const target = stringArg(seg.args, 'target_branch')
      return source && target ? truncateMiddle(`${source} → ${target}`) : formatToolArgs(seg.name, seg.args)
    }
    case 'get_merge_request': {
      const id = numberArg(seg.args, 'merge_request_id')
      return id !== null ? `!${id}` : formatToolArgs(seg.name, seg.args)
    }
    default:
      return truncateEnd(formatToolArgs(seg.name, seg.args))
  }
}

export function toolGroupTitle(group: ToolGroupDisplay): string {
  const first = group.tools[0]
  const count = group.tools.length
  const target = first ? toolTargetLabel(first) : ''

  switch (toolGroupKey(first?.name ?? '')) {
    case 'read_files':
      return count === 1 ? `Read ${target}` : `Read ${count} ${pluralize(count, 'file')}`
    case 'write_files':
      return count === 1 ? `Write ${target}` : `Write ${count} ${pluralize(count, 'file')}`
    case 'edit_files':
      return count === 1 ? `Edit ${target}` : `Edit ${count} ${pluralize(count, 'file')}`
    case 'delete_files':
      return count === 1 ? `Delete ${target}` : `Delete ${count} ${pluralize(count, 'item')}`
    case 'list_files':
      return count === 1 ? `List ${target}` : `List ${count} folders`
    case 'search_files':
      return count === 1 ? `Search ${target}` : `Search ${count} patterns`
    case 'run_commands':
      return count === 1 ? 'Run command' : `Run ${count} commands`
    case 'spawn_sub_agents':
      return count === 1 ? 'Start sub-agent' : `Start ${count} sub-agents`
    case 'wait_for_sub_agents':
      return count === 1 ? 'Wait for sub-agents' : `Wait ${count} times for sub-agents`
    default:
      return count === 1 ? toolFriendlyName(first?.name ?? 'Tool call') : `${count} tool calls`
  }
}

export function toolGroupSubtitle(group: ToolGroupDisplay): string {
  if (group.tools.length === 1) return toolResultMeta(group.tools[0])
  const failed = group.tools.filter(isToolError).length
  const running = group.tools.filter((tool) => !hasToolResult(tool)).length
  if (running > 0) return `${running} running`
  if (failed > 0) return `${failed} failed`
  return 'Completed'
}

export function toolGroupState(group: ToolGroupDisplay): 'running' | 'error' | 'done' {
  if (group.tools.some((tool) => !hasToolResult(tool))) return 'running'
  if (group.tools.some(isToolError)) return 'error'
  return 'done'
}

export function toolStatusLabel(seg: ToolDisplaySegment): string {
  if (!hasToolResult(seg)) return 'Running'
  return isToolError(seg) ? 'Issue' : 'Done'
}

export function toolResultMeta(seg: ToolDisplaySegment): string {
  if (!hasToolResult(seg)) return 'Running'
  if (isToolError(seg)) return 'Needs attention'

  switch (seg.name) {
    case 'read_file':
    case 'read_file_lines': {
      // A read cut short ends with a note of the lines it shows.
      const text = seg.result.replace(/(^|\n\n)\[(Showing|Line \d+ is|The file is empty)[^\n]*\]$/, '')
      const lines = text === '' ? 0 : text.split('\n').length
      return `${lines} ${pluralize(lines, 'line')}`
    }
    case 'search_files': {
      // A conversation from before results were text keeps them as JSON,
      // an array of matches, or null for none.
      const saved = parseJSON(seg.result)
      if (saved === null) return '0 matches'
      if (Array.isArray(saved)) return `${saved.length} ${pluralize(saved.length, 'match', 'matches')}`
      // Matches come one a line as path:line:content, context lines as
      // path-line-content, groups apart with --, and notes in brackets. A
      // path may start with a bracket too, as a Next.js route's [id]/ does.
      const lines = seg.result.split('\n').filter((line) => line !== '' && line !== '--' && !isSearchNote(line))
      const args = parseToolArgs(seg.args)
      if (args?.files_only === true) return `${lines.length} ${pluralize(lines.length, 'file')}`
      // Without context lines every line is a match.
      const withContext = typeof args?.context_lines === 'number' && args.context_lines >= 1
      const matches = withContext ? lines.filter(isSearchMatchLine).length : lines.length
      return `${matches} ${pluralize(matches, 'match', 'matches')}`
    }
    case 'list_files': {
      // A conversation from before results were text keeps them as JSON,
      // with the listing's entries.
      const saved = parseToolResult(seg.result)
      if (saved) {
        const entries = saved.entries
        return Array.isArray(entries) ? `${entries.length} ${pluralize(entries.length, 'item')}` : 'Completed'
      }
      // Each directory's path comes on a line of its own, then its entries
      // indented below it, and notes in brackets.
      const items = seg.result.split('\n').filter((line) => line.startsWith('  ')).length
      return `${items} ${pluralize(items, 'item')}`
    }
    case 'run_command': {
      const lines = seg.result.trim() === '' ? 0 : seg.result.trim().split('\n').length
      return lines === 0 ? 'No output' : `${lines} output ${pluralize(lines, 'line')}`
    }
    case 'list_tasks':
    case 'list_merge_requests': {
      const count = parseToolResult(seg.result)?.count
      if (typeof count !== 'number') return 'Completed'
      return seg.name === 'list_tasks' ? `${count} ${pluralize(count, 'task')}` : `${count} ${pluralize(count, 'merge request')}`
    }
    case 'create_task':
    case 'start_task':
    case 'request_task_changes':
    case 'create_merge_request': {
      const message = parseToolResult(seg.result)?.message
      return typeof message === 'string' ? truncateEnd(message, 80) : 'Completed'
    }
    case 'spawn_sub_agent':
    case 'wait_for_sub_agents': {
      try {
        const parsed = JSON.parse(seg.result)
        if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
          const message = (parsed as Record<string, unknown>).message
          if (typeof message === 'string') return message
        }
      } catch {
        return 'Completed'
      }
      return 'Completed'
    }
    default:
      return 'Completed'
  }
}

// A task or merge request a project tool's result refers to, which the IDE
// shell can open.
export interface ProjectRef {
  kind: 'task' | 'mr'
  id: number
  label: string
}

const MAX_PROJECT_REFS = 8

// The tasks and merge requests a project tool's result mentions.
export function projectRefs(seg: ToolDisplaySegment): ProjectRef[] {
  if (!hasToolResult(seg) || isToolError(seg)) return []
  const result = parseToolResult(seg.result)
  if (!result) return []
  const refs: ProjectRef[] = []
  const add = (kind: ProjectRef['kind'], value: unknown) => {
    if (!value || typeof value !== 'object') return
    const record = value as Record<string, unknown>
    const id = record.id
    if (typeof id !== 'number' || !Number.isInteger(id) || id <= 0) return
    if (refs.some((ref) => ref.kind === kind && ref.id === id)) return
    const title = typeof record.title === 'string' ? record.title : ''
    const prefix = kind === 'task' ? `#${id}` : `!${id}`
    refs.push({ kind, id, label: title ? `${prefix} ${truncateEnd(title, 40)}` : prefix })
  }
  switch (seg.name) {
    case 'list_tasks':
      if (Array.isArray(result.tasks)) result.tasks.slice(0, MAX_PROJECT_REFS).forEach((t) => add('task', t))
      break
    case 'get_task':
    case 'create_task':
    case 'start_task':
    case 'request_task_changes': {
      add('task', result.task)
      const task = result.task as Record<string, unknown> | undefined
      add('mr', task?.mergeRequest)
      break
    }
    case 'list_merge_requests':
      if (Array.isArray(result.mergeRequests)) result.mergeRequests.slice(0, MAX_PROJECT_REFS).forEach((mr) => add('mr', mr))
      break
    case 'create_merge_request':
    case 'get_merge_request': {
      add('mr', result.mergeRequest)
      const taskId = (result.mergeRequest as Record<string, unknown> | undefined)?.taskId
      if (typeof taskId === 'number' && taskId > 0) add('task', { id: taskId })
      break
    }
  }
  return refs
}

function parseToolResult(result: string): Record<string, unknown> | null {
  return parseToolArgs(result)
}

// parseJSON reads text as JSON of any kind, or gives undefined.
function parseJSON(text: string): unknown {
  try {
    return JSON.parse(text)
  } catch {
    return undefined
  }
}

function stringArg(args: string, key: string): string {
  const parsed = parseToolArgs(args)
  const value = parsed?.[key]
  return typeof value === 'string' ? value : ''
}

function numberArg(args: string, key: string): number | null {
  const parsed = parseToolArgs(args)
  const value = parsed?.[key]
  return typeof value === 'number' && Number.isFinite(value) ? value : null
}

// A count a call gives, or null when it leaves it at its default, as the
// server reads one: a model that fills each optional parameter sends one it
// leaves out as null or 0.
function countArg(args: string, key: string): number | null {
  const value = numberArg(args, key)
  return value !== null && value >= 1 ? value : null
}

function truncateMiddle(value: string, maxLength = 82): string {
  if (value.length <= maxLength) return value
  const half = Math.floor((maxLength - 1) / 2)
  return `${value.slice(0, half)}…${value.slice(value.length - half)}`
}

function truncateEnd(value: string, maxLength = 96): string {
  if (value.length <= maxLength) return value
  return `${value.slice(0, maxLength - 1)}…`
}

// isSearchNote tells the notes search_files writes in brackets, saying it
// found nothing, stopped, or cut its output, from a path that starts with a
// bracket.
function isSearchNote(line: string): boolean {
  return /^\[(No matches\.|No files match\.|Stopped at \d+ |Output truncated to \d+ bytes\.)[^\n]*\]$/.test(line)
}

// isSearchMatchLine tells a search_files match (path:line:content) from a
// line of context around one (path-line-content) by which comes first. A
// path with -digits- in it, as a dated file name has, can make a match look
// like context, so it is asked only of results with context lines.
function isSearchMatchLine(line: string): boolean {
  const match = /:\d+:/.exec(line)
  const context = /-\d+-/.exec(line)
  return match !== null && (context === null || match.index < context.index)
}

function pluralize(count: number, singular: string, plural = `${singular}s`): string {
  return count === 1 ? singular : plural
}
