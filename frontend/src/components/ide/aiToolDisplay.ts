import type { ChatImage, PlanStep } from '@/api/ai'

export interface ToolDisplaySegment {
  type: 'tool'
  toolCallId: string
  name: string
  args: string
  result?: string
  // Whether the server marked the result as a failure.
  isError?: boolean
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

function formatToolArgs(name: string, args: string): string {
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
  return (
    seg.isError === true ||
    seg.result.startsWith('Error:') ||
    seg.result.startsWith('Command failed') ||
    seg.result.startsWith('Command timed out')
  )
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
  if (name === 'read_command_output') return 'read_command_output'
  if (name === 'spawn_sub_agent') return 'spawn_sub_agents'
  if (name === 'wait_for_sub_agents') return 'wait_for_sub_agents'
  return name
}

function toolTargetLabel(seg: ToolDisplaySegment): string {
  switch (seg.name) {
    case 'write_file':
    case 'edit_file':
    case 'delete_file':
    case 'summarize_file':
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
      return path && path !== '/' && path !== '.' ? truncateMiddle(path) : 'project root'
    }
    case 'search_files': {
      const pattern = stringArg(seg.args, 'pattern')
      const pathFilter = stringArg(seg.args, 'path_filter')
      const target = pattern && pathFilter ? `${pattern} in ${pathFilter}` : pattern || pathFilter
      return truncateEnd(target || formatToolArgs(seg.name, seg.args))
    }
    case 'run_command':
    case 'start_command':
      return truncateEnd(firstLine(stringArg(seg.args, 'command')) || formatToolArgs(seg.name, seg.args), 160)
    case 'read_command_output':
    case 'stop_command':
      return stringArg(seg.args, 'command_id')
    case 'spawn_sub_agent':
      return truncateEnd(firstLine(stringArg(seg.args, 'prompt')) || formatToolArgs(seg.name, seg.args), 160)
    case 'list_available_agents':
    case 'read_merge_request_comments':
    case 'resolve_comment_thread':
    case 'link_tasks':
    case 'edit_task_comment':
      return ''
    case 'load_skill': {
      const file = stringArg(seg.args, 'file')
      return [stringArg(seg.args, 'name'), file].filter(Boolean).join(' / ')
    }
    case 'read_devpad_docs':
      return stringArg(seg.args, 'page')
    case 'comment_on_line': {
      const line = numberArg(seg.args, 'line')
      return truncateMiddle(`${stringArg(seg.args, 'path')}${line !== null ? `:${line}` : ''}`)
    }
    case 'comment_on_merge_request':
    case 'add_merge_request_comment':
      return truncateEnd(firstLine(stringArg(seg.args, 'body')), 110)
    case 'submit_review':
      return stringArg(seg.args, 'verdict').replace(/_/g, ' ')
    case 'comment_on_task':
    case 'read_task_comments': {
      const id = numberArg(seg.args, 'task_id')
      return id !== null ? `#${id}` : ''
    }
    case 'wait_for_sub_agents': {
      const parsed = parseToolArgs(seg.args)
      const runIds = parsed?.run_ids
      if (Array.isArray(runIds) && runIds.length > 0) return `${pluralize(runIds.length, 'run')} ${runIds.join(', ')}`
      return ''
    }
    case 'list_tasks':
    case 'list_merge_requests':
      return `${stringArg(seg.args, 'status') || 'open'}`
    case 'get_task':
    case 'start_task':
    case 'request_task_changes': {
      const id = numberArg(seg.args, 'task_id')
      return id !== null ? `#${id}` : formatToolArgs(seg.name, seg.args)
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
      return seg.args.trim() === '' || seg.args.trim() === '{}' ? '' : truncateEnd(formatToolArgs(seg.name, seg.args))
  }
}

function toolGroupState(group: ToolGroupDisplay): 'running' | 'error' | 'done' {
  if (group.tools.some((tool) => !hasToolResult(tool))) return 'running'
  if (group.tools.some(isToolError)) return 'error'
  return 'done'
}

function toolResultMeta(seg: ToolDisplaySegment): string {
  if (!hasToolResult(seg)) return ''
  if (isToolError(seg)) return toolFailureLabel(seg.result)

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
        return Array.isArray(entries) ? `${entries.length} ${pluralize(entries.length, 'item')}` : ''
      }
      // Each directory's path comes on a line of its own, then its entries
      // indented below it, and notes in brackets.
      const items = seg.result.split('\n').filter((line) => line.startsWith('  ')).length
      return `${items} ${pluralize(items, 'item')}`
    }
    case 'run_command': {
      const lines = seg.result.trim() === '' ? 0 : seg.result.trim().split('\n').length
      return lines === 0 ? 'no output' : `${lines} ${pluralize(lines, 'line')}`
    }
    case 'list_tasks':
    case 'list_merge_requests': {
      const count = parseToolResult(seg.result)?.count
      if (typeof count !== 'number') return ''
      return seg.name === 'list_tasks' ? `${count} ${pluralize(count, 'task')}` : `${count} ${pluralize(count, 'merge request')}`
    }
    case 'create_task':
    case 'start_task':
    case 'request_task_changes':
    case 'create_merge_request': {
      const message = parseToolResult(seg.result)?.message
      return typeof message === 'string' ? truncateEnd(message, 80) : ''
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
        return ''
      }
      return ''
    }
    default:
      return ''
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

function firstLine(value: string): string {
  return value.split('\n').find((line) => line.trim() !== '')?.trim() ?? ''
}

// How a failed call failed, short enough for the end of its row.
function toolFailureLabel(result: string): string {
  const exit = /^Command failed \(exit code (-?\d+)\)/.exec(result)
  if (exit) return `exit ${exit[1]}`
  if (result.startsWith('Command timed out')) return 'timed out'
  if (result.startsWith('Command failed')) return 'failed'
  const line = firstLine(result.replace(/^Error:\s*/, ''))
  return line ? truncateEnd(line, 72) : 'failed'
}

export type ToolIcon =
  | 'file'
  | 'pencil'
  | 'trash'
  | 'folder'
  | 'search'
  | 'terminal'
  | 'agent'
  | 'clock'
  | 'task'
  | 'merge'
  | 'comment'
  | 'book'
  | 'tool'

function toolIcon(name: string): ToolIcon {
  switch (name) {
    case 'read_file':
    case 'read_file_lines':
    case 'summarize_file':
      return 'file'
    case 'write_file':
    case 'edit_file':
      return 'pencil'
    case 'delete_file':
      return 'trash'
    case 'list_files':
      return 'folder'
    case 'search_files':
      return 'search'
    case 'run_command':
    case 'start_command':
    case 'read_command_output':
    case 'stop_command':
      return 'terminal'
    case 'spawn_sub_agent':
    case 'list_available_agents':
      return 'agent'
    case 'wait_for_sub_agents':
      return 'clock'
    case 'list_tasks':
    case 'get_task':
    case 'create_task':
    case 'start_task':
    case 'request_task_changes':
    case 'link_tasks':
      return 'task'
    case 'list_merge_requests':
    case 'get_merge_request':
    case 'create_merge_request':
    case 'submit_review':
      return 'merge'
    case 'comment_on_line':
    case 'comment_on_merge_request':
    case 'add_merge_request_comment':
    case 'read_merge_request_comments':
    case 'resolve_comment_thread':
    case 'comment_on_task':
    case 'edit_task_comment':
    case 'read_task_comments':
      return 'comment'
    case 'load_skill':
    case 'read_devpad_docs':
      return 'book'
    default:
      return 'tool'
  }
}

// What a call is doing while it runs, and what it did once it has.
const TOOL_VERBS: Record<string, readonly [running: string, done: string]> = {
  read_file: ['Reading', 'Read'],
  read_file_lines: ['Reading', 'Read'],
  summarize_file: ['Summarizing', 'Summarized'],
  write_file: ['Writing', 'Wrote'],
  edit_file: ['Editing', 'Edited'],
  delete_file: ['Deleting', 'Deleted'],
  list_files: ['Listing', 'Listed'],
  search_files: ['Searching', 'Searched'],
  run_command: ['Running', 'Ran'],
  start_command: ['Starting', 'Started'],
  read_command_output: ['Reading output', 'Read output'],
  stop_command: ['Stopping', 'Stopped'],
  spawn_sub_agent: ['Starting sub-agent', 'Started sub-agent'],
  wait_for_sub_agents: ['Waiting for sub-agents', 'Waited for sub-agents'],
  list_available_agents: ['Listing agents', 'Listed agents'],
  list_tasks: ['Listing tasks', 'Listed tasks'],
  get_task: ['Reading task', 'Read task'],
  create_task: ['Creating task', 'Created task'],
  start_task: ['Starting task', 'Started task'],
  request_task_changes: ['Sending back task', 'Sent back task'],
  link_tasks: ['Linking tasks', 'Linked tasks'],
  list_merge_requests: ['Listing merge requests', 'Listed merge requests'],
  get_merge_request: ['Reading merge request', 'Read merge request'],
  create_merge_request: ['Opening merge request', 'Opened merge request'],
  comment_on_line: ['Commenting on', 'Commented on'],
  comment_on_merge_request: ['Commenting', 'Commented'],
  add_merge_request_comment: ['Commenting', 'Commented'],
  read_merge_request_comments: ['Reading review comments', 'Read review comments'],
  resolve_comment_thread: ['Resolving thread', 'Resolved thread'],
  submit_review: ['Submitting review', 'Submitted review'],
  comment_on_task: ['Commenting on task', 'Commented on task'],
  edit_task_comment: ['Editing comment', 'Edited comment'],
  read_task_comments: ['Reading comments on task', 'Read comments on task'],
  load_skill: ['Loading skill', 'Loaded skill'],
  read_devpad_docs: ['Reading docs', 'Read docs'],
}

function toolVerb(name: string, running: boolean): string {
  const verbs = TOOL_VERBS[name]
  if (verbs) return verbs[running ? 0 : 1]
  const words = name.replace(/_/g, ' ').trim()
  return words ? words[0].toUpperCase() + words.slice(1) : 'Tool call'
}

// Whether a call's target is a path, pattern or command, shown in the code font.
function toolTargetIsCode(name: string): boolean {
  switch (toolIcon(name)) {
    case 'file':
    case 'pencil':
    case 'trash':
    case 'folder':
    case 'search':
    case 'terminal':
      return true
    default:
      return name === 'comment_on_line'
  }
}

// One line of the transcript's work: what was done, to what, and how it went.
export interface ToolRowDisplay {
  icon: ToolIcon
  verb: string
  target: string
  // The target is a path, pattern or command.
  code: boolean
  meta: string
  state: 'running' | 'error' | 'done'
}

function toolState(seg: ToolDisplaySegment): ToolRowDisplay['state'] {
  if (!hasToolResult(seg)) return 'running'
  return isToolError(seg) ? 'error' : 'done'
}

export function toolRow(seg: ToolDisplaySegment): ToolRowDisplay {
  const state = toolState(seg)
  return {
    icon: toolIcon(seg.name),
    verb: toolVerb(seg.name, state === 'running'),
    target: toolTargetLabel(seg),
    code: toolTargetIsCode(seg.name),
    meta: toolResultMeta(seg),
    state,
  }
}

const GROUP_NOUNS: Record<string, readonly [singular: string, plural: string]> = {
  read_files: ['file', 'files'],
  write_files: ['file', 'files'],
  edit_files: ['file', 'files'],
  delete_files: ['item', 'items'],
  list_files: ['folder', 'folders'],
  search_files: ['pattern', 'patterns'],
  run_commands: ['command', 'commands'],
  spawn_sub_agents: ['sub-agent', 'sub-agents'],
}

function baseName(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  return trimmed.slice(trimmed.lastIndexOf('/') + 1) || path
}

// What a call acts on, for counting the distinct ones in a group.
function toolSubject(seg: ToolDisplaySegment): string {
  switch (toolGroupKey(seg.name)) {
    case 'read_files':
    case 'write_files':
    case 'edit_files':
    case 'delete_files':
    case 'list_files':
      return stringArg(seg.args, 'path')
    case 'search_files':
      return stringArg(seg.args, 'pattern')
    case 'run_commands':
      return firstLine(stringArg(seg.args, 'command'))
    default:
      return ''
  }
}

// The row standing for several calls of one kind made in a row.
export function toolGroupRow(group: ToolGroupDisplay): ToolRowDisplay {
  const first = group.tools[0]
  if (group.tools.length === 1) return toolRow(first)

  const state = toolGroupState(group)
  const running = state === 'running'
  const key = toolGroupKey(first.name)
  const count = group.tools.length
  const failed = group.tools.filter(isToolError).length
  const meta = failed > 0 ? `${failed} failed` : ''
  const row: ToolRowDisplay = { icon: toolIcon(first.name), verb: toolVerb(first.name, running), target: '', code: false, meta, state }

  const noun = GROUP_NOUNS[key]
  if (!noun) return { ...row, meta: meta || `${count}×` }
  if (key === 'spawn_sub_agents') {
    return { ...row, verb: `${running ? 'Starting' : 'Started'} ${count} sub-agents` }
  }

  // Commands count each call; the rest count what they touch, so three
  // reads of one file are that file, three times.
  const subjects = group.tools.map(toolSubject).filter(Boolean)
  const distinct = key === 'run_commands' ? subjects : [...new Set(subjects)]
  if (distinct.length === 1 && key !== 'run_commands') {
    const target = key === 'search_files' ? truncateEnd(distinct[0]) : truncateMiddle(distinct[0])
    return { ...row, target, code: true, meta: meta || `${count}×` }
  }
  const total = distinct.length || count
  const names = key === 'search_files' || key === 'run_commands' ? distinct : distinct.map(baseName)
  return {
    ...row,
    verb: `${row.verb} ${total} ${noun[total === 1 ? 0 : 1]}`,
    target: truncateEnd(names.join(key === 'run_commands' ? ' · ' : ', '), 200),
    code: true,
  }
}

export interface DiffLine {
  kind: 'add' | 'del' | 'context' | 'gap'
  text: string
}

// What opening a row shows: what the call was given, where the row can't
// show all of it, and what came back.
export interface ToolDetail {
  input?: { label: string; text: string; code: boolean }
  diff?: DiffLine[]
  output?: { label: string; text: string; error: boolean }
}

const MAX_DETAIL_CHARS = 20_000
const MAX_DIFF_LINES = 400

function clip(text: string): string {
  if (text.length <= MAX_DETAIL_CHARS) return text
  return `${text.slice(0, MAX_DETAIL_CHARS)}\n… ${(text.length - MAX_DETAIL_CHARS).toLocaleString()} more characters`
}

// JSON a tool answered with, laid out to be read; anything else as it came.
function readable(text: string): string {
  const trimmed = text.trim()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) return text
  const parsed = parseJSON(trimmed)
  return parsed !== undefined && parsed !== null && typeof parsed === 'object' ? JSON.stringify(parsed, null, 2) : text
}

// The lines an edit takes out and puts in. Lines the old and new text share
// at their start and end, which a model includes to place the edit, show as
// context.
function editDiff(args: Record<string, unknown> | null): DiffLine[] {
  if (!args) return []
  const edits = Array.isArray(args.edits) && args.edits.length > 0 ? args.edits : [args]
  const lines: DiffLine[] = []
  for (const edit of edits) {
    if (!edit || typeof edit !== 'object') continue
    const record = edit as Record<string, unknown>
    const oldText = typeof record.old_text === 'string' ? record.old_text : ''
    const newText = typeof record.new_text === 'string' ? record.new_text : ''
    if (!oldText && !newText) continue
    if (lines.length > 0) lines.push({ kind: 'gap', text: '' })
    const before = oldText === '' ? [] : oldText.split('\n')
    const after = newText === '' ? [] : newText.split('\n')
    let head = 0
    while (head < before.length && head < after.length && before[head] === after[head]) head++
    let tail = 0
    while (
      tail < before.length - head &&
      tail < after.length - head &&
      before[before.length - 1 - tail] === after[after.length - 1 - tail]
    ) tail++
    for (const text of before.slice(0, head)) lines.push({ kind: 'context', text })
    for (const text of before.slice(head, before.length - tail)) lines.push({ kind: 'del', text })
    for (const text of after.slice(head, after.length - tail)) lines.push({ kind: 'add', text })
    for (const text of before.slice(before.length - tail)) lines.push({ kind: 'context', text })
  }
  if (lines.length <= MAX_DIFF_LINES) return lines
  const more = lines.length - MAX_DIFF_LINES
  return [...lines.slice(0, MAX_DIFF_LINES), { kind: 'gap', text: `… ${more.toLocaleString()} more ${pluralize(more, 'line')}` }]
}

export function toolDetail(seg: ToolDisplaySegment): ToolDetail {
  const detail: ToolDetail = {}
  const error = isToolError(seg)
  const result = hasToolResult(seg) && seg.result.trim() !== '' ? seg.result : null
  const output = (label: string, errorLabel = 'Error') => {
    if (result !== null) detail.output = { label: error ? errorLabel : label, text: clip(readable(result)), error }
  }

  switch (seg.name) {
    case 'run_command':
    case 'start_command': {
      const command = stringArg(seg.args, 'command')
      const cwd = stringArg(seg.args, 'cwd')
      // The row already shows a command that fits on it.
      if (command && (cwd || command.trim() !== toolTargetLabel(seg))) {
        detail.input = { label: cwd ? `Command, in ${cwd}` : 'Command', text: command, code: true }
      }
      output('Output', 'Output')
      break
    }
    case 'edit_file': {
      const diff = editDiff(parseToolArgs(seg.args))
      if (diff.length > 0) detail.diff = diff
      if (error) output('Error')
      break
    }
    case 'write_file': {
      const content = stringArg(seg.args, 'content')
      if (content) detail.input = { label: 'Content', text: clip(content), code: true }
      if (error) output('Error')
      break
    }
    case 'spawn_sub_agent': {
      const prompt = stringArg(seg.args, 'prompt')
      if (prompt) detail.input = { label: 'Instructions', text: clip(prompt), code: false }
      output('Result')
      break
    }
    case 'read_file':
    case 'read_file_lines':
    case 'summarize_file':
    case 'list_files':
    case 'search_files':
    case 'read_command_output':
    case 'stop_command':
    case 'delete_file':
    case 'load_skill':
    case 'read_devpad_docs':
      output(seg.name === 'read_command_output' ? 'Output' : 'Result')
      break
    default: {
      const args = parseToolArgs(seg.args)
      if (args ? Object.keys(args).length > 0 : seg.args.trim() !== '') {
        detail.input = { label: 'Arguments', text: clip(args ? JSON.stringify(args, null, 2) : seg.args), code: true }
      }
      output('Result')
    }
  }
  return detail
}

// Whether opening a call's row would show anything, without working it out.
export function hasToolDetail(seg: ToolDisplaySegment): boolean {
  if (seg.images?.length) return true
  const result = hasToolResult(seg) && seg.result.trim() !== ''
  switch (seg.name) {
    case 'run_command':
    case 'start_command':
    case 'spawn_sub_agent':
    case 'edit_file':
    case 'write_file':
      return true
    case 'read_file':
    case 'read_file_lines':
    case 'summarize_file':
    case 'list_files':
    case 'search_files':
    case 'read_command_output':
    case 'stop_command':
    case 'delete_file':
    case 'load_skill':
    case 'read_devpad_docs':
      return result
    default:
      return result || (seg.args.trim() !== '' && seg.args.trim() !== '{}')
  }
}

// What a reply's work came to, for the line that stands for it once folded.
export interface WorkSummary {
  steps: number
  parts: string[]
  failed: number
}

export function summarizeWork(tools: ToolDisplaySegment[]): WorkSummary {
  const paths = (names: string[]) =>
    new Set(tools.filter((tool) => names.includes(tool.name)).map((tool) => stringArg(tool.args, 'path') || tool.toolCallId)).size
  const calls = (names: string[]) => tools.filter((tool) => names.includes(tool.name)).length

  const edited = paths(['edit_file', 'write_file'])
  const commands = calls(['run_command', 'start_command'])
  const read = paths(['read_file', 'read_file_lines', 'summarize_file'])
  const searches = calls(['search_files'])
  const agents = calls(['spawn_sub_agent'])

  const parts: string[] = []
  if (edited > 0) parts.push(`edited ${edited} ${pluralize(edited, 'file')}`)
  if (commands > 0) parts.push(`ran ${commands} ${pluralize(commands, 'command')}`)
  if (read > 0) parts.push(`read ${read} ${pluralize(read, 'file')}`)
  if (searches > 0) parts.push(`${searches} ${pluralize(searches, 'search', 'searches')}`)
  if (agents > 0) parts.push(`started ${agents} ${pluralize(agents, 'sub-agent')}`)

  return { steps: tools.length, parts, failed: tools.filter(isToolError).length }
}
