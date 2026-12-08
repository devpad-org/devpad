import type {
  ApprovalDetail,
  ApprovalRequest,
  ApprovalResult,
  ChatImage,
  ChatMessage,
  PlanStep,
  StreamEvent,
  UserQuestion,
  UserQuestionAnswer,
  UserQuestionOption,
  UserQuestionRequest,
  UserQuestionResult,
} from '@/api/ai'
import {
  hasToolResult,
  planStepsFromToolArgs,
  shouldRenderToolCall,
  toolGroupKey,
  type ToolDisplaySegment,
  type ToolGroupDisplay,
} from '@/components/ide/aiToolDisplay'

// What the AI panel shows of a conversation. The server owns the
// conversation itself; these are only for display.

export interface TextSegment {
  type: 'text'
  content: string
}

export interface ToolSegment extends ToolDisplaySegment {
  type: 'tool'
}

export interface ApprovalSegment {
  type: 'approval'
  id: string
  // Set for actions other than sudo commands, such as starting an agent.
  title?: string
  command: string
  details?: ApprovalDetail[]
  status: 'pending' | ApprovalResult['status']
  error?: string
}

export interface QuestionSegment {
  type: 'question'
  request: UserQuestionRequest
  status: 'pending' | UserQuestionResult['status']
  answers: UserQuestionAnswer[]
  selections: Record<string, string[]>
  customAnswers: Record<string, string>
  error?: string
}

export interface PlanSegment {
  type: 'plan'
  steps: PlanStep[]
}

export interface ThinkingSegment {
  type: 'thinking'
  content: string
}

// Why a run stopped, or why it could not start: devpad's words, not the
// model's.
export interface ErrorSegment {
  type: 'error'
  content: string
}

// What devpad told the model in the middle of a reply, such as that its
// sub-agents were still running: devpad's words, which the model read as a
// message of their own.
export interface NoticeSegment {
  type: 'notice'
  content: string
}

export type MessageSegment =
  | TextSegment
  | ToolSegment
  | ApprovalSegment
  | QuestionSegment
  | PlanSegment
  | ThinkingSegment
  | ErrorSegment
  | NoticeSegment

export interface DisplayMessage {
  // Tells one message's components from another's when the list is replaced.
  id: number
  role: 'user' | 'assistant'
  // The message's text: what the user typed, or all the assistant wrote.
  content: string
  segments: MessageSegment[]
  // Images the user attached to the message.
  images?: ChatImage[]
  // Whether the work that led to a reply's answer is folded into one line.
  folded: boolean
}

let nextMessageId = 1

export function newDisplayMessage(role: DisplayMessage['role'], init: Partial<Omit<DisplayMessage, 'id' | 'role'>> = {}): DisplayMessage {
  return { id: nextMessageId++, role, content: '', segments: [], folded: false, ...init }
}

function upsertPlanSegment(segments: MessageSegment[], steps: PlanStep[]): void {
  if (steps.length === 0) return
  const existing = segments.find((seg): seg is PlanSegment => seg.type === 'plan')
  if (existing) {
    existing.steps = steps
  } else {
    segments.push({ type: 'plan', steps })
  }
}

function findApprovalSegment(segments: MessageSegment[], id: string): ApprovalSegment | undefined {
  return segments.find((seg): seg is ApprovalSegment => seg.type === 'approval' && seg.id === id)
}

function applyApprovalRequired(segments: MessageSegment[], request: ApprovalRequest): void {
  const existing = findApprovalSegment(segments, request.id)
  if (existing) {
    existing.command = request.command
    existing.title = request.title
    existing.details = request.details
    return
  }

  segments.push({
    type: 'approval',
    id: request.id,
    title: request.title,
    command: request.command,
    details: request.details,
    status: 'pending',
  })
}

function applyApprovalResolved(segments: MessageSegment[], result: ApprovalResult): void {
  const existing = findApprovalSegment(segments, result.id)
  if (existing) {
    existing.command = result.command || existing.command
    existing.title = result.title || existing.title
    existing.details = result.details ?? existing.details
    existing.status = result.status
    existing.error = undefined
    return
  }

  segments.push({
    type: 'approval',
    id: result.id,
    title: result.title,
    command: result.command,
    details: result.details,
    status: result.status,
  })
}

function createQuestionSegment(request: UserQuestionRequest, result?: UserQuestionResult): QuestionSegment {
  const selections: Record<string, string[]> = {}
  const customAnswers: Record<string, string> = {}
  const answers = result?.answers ?? []

  for (const question of request.questions) {
    const answer = answers.find((candidate) => candidate.questionId === question.id)
    selections[question.id] = answer?.values ? [...answer.values] : []
    customAnswers[question.id] = answer?.custom ?? ''
  }

  return {
    type: 'question',
    request,
    status: result?.status ?? 'pending',
    answers,
    selections,
    customAnswers,
  }
}

function parseQuestionFromToolArgs(toolCallId: string, args: string, result?: string): QuestionSegment | null {
  try {
    const parsed = JSON.parse(args) as Record<string, unknown>
    const rawQuestions = Array.isArray(parsed.questions) ? parsed.questions : []
    if (rawQuestions.length === 0) return null
    const request: UserQuestionRequest = {
      id: toolCallId,
      title: typeof parsed.title === 'string' ? parsed.title : undefined,
      questions: rawQuestions.flatMap((question): UserQuestion[] => {
        if (!question || typeof question !== 'object' || Array.isArray(question)) return []
        const record = question as Record<string, unknown>
        const id = typeof record.id === 'string' ? record.id : ''
        const prompt = typeof record.prompt === 'string' ? record.prompt : ''
        if (!id || !prompt) return []
        const rawType = record.type
        const type = rawType === 'multiple_choice' || rawType === 'text' ? rawType : 'single_choice'
        const rawOptions = Array.isArray(record.options) ? record.options : []
        const options = rawOptions.flatMap((option): UserQuestionOption[] => {
          if (!option || typeof option !== 'object' || Array.isArray(option)) return []
          const optionRecord = option as Record<string, unknown>
          const value = typeof optionRecord.value === 'string' ? optionRecord.value : ''
          if (!value) return []
          const label = typeof optionRecord.label === 'string' && optionRecord.label ? optionRecord.label : value
          return [{ value, label }]
        })
        return [{
          id,
          prompt,
          type,
          options,
          allowCustom: record.allow_custom !== false,
          placeholder: typeof record.placeholder === 'string' ? record.placeholder : undefined,
        }]
      }),
    }
    if (request.questions.length === 0) return null

    let parsedResult: UserQuestionResult | undefined
    if (result) {
      try {
        const resultValue = JSON.parse(result) as UserQuestionResult
        if (resultValue && typeof resultValue === 'object' && resultValue.status) {
          parsedResult = resultValue
        }
      } catch {
        parsedResult = undefined
      }
    }
    return createQuestionSegment(request, parsedResult)
  } catch {
    return null
  }
}

function findQuestionSegment(segments: MessageSegment[], id: string): QuestionSegment | undefined {
  return segments.find((seg): seg is QuestionSegment => seg.type === 'question' && seg.request.id === id)
}

function applyQuestionRequired(segments: MessageSegment[], request: UserQuestionRequest): void {
  const existing = findQuestionSegment(segments, request.id)
  if (existing) {
    existing.request = request
    existing.status = 'pending'
    return
  }

  segments.push(createQuestionSegment(request))
}

function applyQuestionResolved(segments: MessageSegment[], result: UserQuestionResult): void {
  const existing = findQuestionSegment(segments, result.id)
  if (!existing) return

  existing.status = result.status
  existing.answers = result.answers ?? []
  existing.error = undefined
  for (const answer of existing.answers) {
    existing.selections[answer.questionId] = answer.values ? [...answer.values] : []
    existing.customAnswers[answer.questionId] = answer.custom ?? ''
  }
}

export function markQuestionAnswered(seg: QuestionSegment, answers: UserQuestionAnswer[]): void {
  seg.status = 'answered'
  seg.answers = answers
  seg.error = undefined
  for (const answer of answers) {
    seg.selections[answer.questionId] = answer.values ? [...answer.values] : []
    seg.customAnswers[answer.questionId] = answer.custom ?? ''
  }
}

function appendText(msg: DisplayMessage, content: string): void {
  msg.content += content
  const last = msg.segments[msg.segments.length - 1]
  if (last && last.type === 'text') {
    last.content += content
  } else {
    msg.segments.push({ type: 'text', content })
  }
}

export function appendError(msg: DisplayMessage, content: string): void {
  msg.segments.push({ type: 'error', content })
}

// Whether a run event changes what a reply shows.
export function hasDisplayableRunEventContent(event: StreamEvent): boolean {
  return Boolean(
    event.error ||
    event.reasoningContent ||
    event.content ||
    event.toolCalls?.length ||
    event.toolResult ||
    event.approvalRequired ||
    event.approvalResolved ||
    event.questionRequired ||
    event.questionResolved ||
    event.plan?.length ||
    event.notice,
  )
}

// applyRunEvent adds what a run event carries to the reply it belongs to.
export function applyRunEvent(msg: DisplayMessage, event: StreamEvent): void {
  if (event.error) {
    appendError(msg, event.error)
  }

  if (event.reasoningContent) {
    const last = msg.segments[msg.segments.length - 1]
    if (last && last.type === 'thinking') {
      last.content += event.reasoningContent
    } else {
      msg.segments.push({ type: 'thinking', content: event.reasoningContent })
    }
  }

  if (event.content) {
    appendText(msg, event.content)
  }

  if (event.toolCalls) {
    for (const tc of event.toolCalls) {
      if (!shouldRenderToolCall(tc.name)) continue
      msg.segments.push({
        type: 'tool',
        toolCallId: tc.id,
        name: tc.name,
        args: tc.arguments,
      })
    }
  }

  const toolResult = event.toolResult
  if (toolResult) {
    const toolSeg = msg.segments.find(
      (seg): seg is ToolSegment => seg.type === 'tool' && seg.toolCallId === toolResult.toolCallId && !hasToolResult(seg),
    )
    if (toolSeg) {
      toolSeg.result = toolResult.content
      toolSeg.isError = toolResult.isError
      toolSeg.images = toolResult.images
    }
  }

  if (event.approvalRequired) applyApprovalRequired(msg.segments, event.approvalRequired)
  if (event.approvalResolved) applyApprovalResolved(msg.segments, event.approvalResolved)
  if (event.questionRequired) applyQuestionRequired(msg.segments, event.questionRequired)
  if (event.questionResolved) applyQuestionResolved(msg.segments, event.questionResolved)

  if (event.plan) {
    upsertPlanSegment(msg.segments, event.plan)
  }

  if (event.notice) {
    msg.segments.push({ type: 'notice', content: event.notice })
  }
}

function reconstructAssistantDisplay(rawMsgs: ChatMessage[], start: number, end: number): DisplayMessage {
  // A reply read back from the server is over, so its work starts folded.
  const display = newDisplayMessage('assistant', { folded: true })

  for (let i = start; i < end; i++) {
    const msg = rawMsgs[i]
    if (msg.notice) {
      display.segments.push({ type: 'notice', content: msg.content })
      continue
    }
    if (msg.role !== 'assistant') {
      continue
    }

    if (msg.reasoning_content) {
      display.segments.push({ type: 'thinking', content: msg.reasoning_content })
    }

    if (msg.content) {
      appendText(display, msg.content)
    }

    if (msg.tool_calls && msg.tool_calls.length > 0) {
      const toolResults = new Map<string, ChatMessage>()
      for (let j = i + 1; j < end && rawMsgs[j].role === 'tool'; j++) {
        const toolCallID = rawMsgs[j].tool_call_id
        if (toolCallID) toolResults.set(toolCallID, rawMsgs[j])
      }

      for (const tc of msg.tool_calls) {
        const result = toolResults.get(tc.id)
        if (tc.function.name === 'update_plan') {
          upsertPlanSegment(display.segments, planStepsFromToolArgs(tc.function.arguments))
          continue
        }
        if (tc.function.name === 'ask_user') {
          const questionSegment = parseQuestionFromToolArgs(tc.id, tc.function.arguments, result?.content)
          if (questionSegment) {
            display.segments.push(questionSegment)
          }
          continue
        }

        display.segments.push({
          type: 'tool',
          toolCallId: tc.id,
          name: tc.function.name,
          args: tc.function.arguments,
          result: result?.content,
          isError: result?.is_error,
          images: result?.images?.length ? result.images : undefined,
        })
      }
    }
  }

  return display
}

// reconstructDisplayMessages converts a raw ChatMessage[] into DisplayMessage[] for rendering.
// Assistant/tool rounds are merged back into a single reply until the next user message.
// What devpad told the model mid-reply is part of the reply, not a message of the user's.
export function reconstructDisplayMessages(rawMsgs: ChatMessage[]): DisplayMessage[] {
  const display: DisplayMessage[] = []
  const sentByUser = (msg: ChatMessage) => msg.role === 'user' && !msg.notice

  for (let i = 0; i < rawMsgs.length;) {
    const msg = rawMsgs[i]
    if (sentByUser(msg)) {
      display.push(newDisplayMessage('user', { content: msg.content, images: msg.images }))
      i++
      continue
    }

    // A reply can open with devpad's words: told its first response was
    // empty, the model answers after them.
    if (msg.role === 'assistant' || msg.notice) {
      let end = i + 1
      for (; end < rawMsgs.length && !sentByUser(rawMsgs[end]); end++) {
        // Walk through assistant/tool rounds until the next user message.
      }
      display.push(reconstructAssistantDisplay(rawMsgs, i, end))
      i = end
      continue
    }

    // role:"tool" messages are rendered as segments on the surrounding reply.
    i++
  }

  return display
}

export function cloneDisplayMessages(source: DisplayMessage[]): DisplayMessage[] {
  return source.map((msg) =>
    newDisplayMessage(msg.role, {
      content: msg.content,
      segments: msg.segments.map(cloneMessageSegment),
      images: msg.images,
      folded: msg.folded,
    }),
  )
}

function cloneMessageSegment(seg: MessageSegment): MessageSegment {
  switch (seg.type) {
    case 'text':
      return { type: 'text', content: seg.content }
    case 'tool':
      return { ...seg }
    case 'approval':
      return { ...seg }
    case 'question':
      return {
        type: 'question',
        request: {
          ...seg.request,
          questions: seg.request.questions.map((question) => ({
            ...question,
            options: question.options?.map((option) => ({ ...option })),
          })),
        },
        status: seg.status,
        answers: seg.answers.map((answer) => ({ ...answer, values: answer.values ? [...answer.values] : undefined })),
        selections: Object.fromEntries(Object.entries(seg.selections).map(([key, values]) => [key, [...values]])),
        customAnswers: { ...seg.customAnswers },
        error: seg.error,
      }
    case 'plan':
      return { type: 'plan', steps: seg.steps.map((step) => ({ ...step })) }
    case 'thinking':
      return { type: 'thinking', content: seg.content }
    case 'error':
      return { type: 'error', content: seg.content }
    case 'notice':
      return { type: 'notice', content: seg.content }
  }
}

// A reply laid out for reading: what the assistant wrote, with the work
// between (its thinking and tool calls) gathered into runs of steps.

export type WorkStep =
  | { type: 'thinking'; key: string; segment: ThinkingSegment }
  | { type: 'tools'; key: string; group: ToolGroupDisplay }
  // An approval the user has answered: one more line of the work.
  | { type: 'approval'; key: string; segment: ApprovalSegment }
  // What devpad told the model, between its steps.
  | { type: 'notice'; key: string; segment: NoticeSegment }

export type TurnBlock =
  | { type: 'prose'; key: string; content: string }
  | { type: 'steps'; key: string; steps: WorkStep[] }
  | { type: 'approval'; key: string; segment: ApprovalSegment }
  | { type: 'question'; key: string; segment: QuestionSegment }
  | { type: 'error'; key: string; content: string }

export function turnBlocks(msg: DisplayMessage): TurnBlock[] {
  const blocks: TurnBlock[] = []
  let steps: WorkStep[] = []
  let tools: ToolSegment[] = []

  const flushTools = () => {
    if (tools.length === 0) return
    steps.push({ type: 'tools', key: `tools-${tools[0].toolCallId}`, group: { type: 'tool-group', key: tools[0].toolCallId, tools } })
    tools = []
  }
  const flushSteps = () => {
    flushTools()
    if (steps.length === 0) return
    blocks.push({ type: 'steps', key: `steps-${steps[0].key}`, steps })
    steps = []
  }

  msg.segments.forEach((seg, index) => {
    switch (seg.type) {
      case 'tool':
        if (!shouldRenderToolCall(seg.name)) return
        if (tools.length > 0 && toolGroupKey(tools[0].name) !== toolGroupKey(seg.name)) flushTools()
        tools.push(seg)
        return
      case 'thinking':
        if (!seg.content.trim()) return
        flushTools()
        steps.push({ type: 'thinking', key: `thinking-${index}`, segment: seg })
        return
      case 'text':
        // Whitespace between two tool calls is not something the assistant said.
        if (!seg.content.trim()) return
        flushSteps()
        blocks.push({ type: 'prose', key: `prose-${index}`, content: seg.content })
        return
      case 'approval':
        // While it waits for the user it is a card of its own; once answered
        // it is a step among the others.
        if (seg.status === 'pending') {
          flushSteps()
          blocks.push({ type: 'approval', key: `approval-${seg.id}`, segment: seg })
        } else {
          flushTools()
          steps.push({ type: 'approval', key: `approval-${seg.id}`, segment: seg })
        }
        return
      case 'question':
        flushSteps()
        blocks.push({ type: 'question', key: `question-${seg.request.id}`, segment: seg })
        return
      case 'error':
        flushSteps()
        blocks.push({ type: 'error', key: `error-${index}`, content: seg.content })
        return
      case 'notice':
        flushTools()
        steps.push({ type: 'notice', key: `notice-${index}`, segment: seg })
        return
      case 'plan':
        // The plan shows in its own bar above the message box.
        return
    }
  })
  flushSteps()
  return blocks
}

// The fewest steps worth folding away: fewer read as easily as the line
// that would stand for them.
const MIN_FOLDED_STEPS = 4

export interface TurnLayout {
  // What led to the answer: steps, and what the assistant said between them.
  work: TurnBlock[]
  // What the reply ends with, once its work is done.
  answer: TurnBlock[]
  // Whether the work can fold into one line. Never while something in it
  // waits for the user.
  foldable: boolean
  // How many steps the work took: thoughts, tool calls and questions.
  steps: number
  // The work's tool calls, for saying what it came to.
  tools: ToolSegment[]
}

export function turnLayout(blocks: TurnBlock[]): TurnLayout {
  let split = blocks.length
  while (split > 0 && (blocks[split - 1].type === 'prose' || blocks[split - 1].type === 'error')) split--
  const work = blocks.slice(0, split)
  const answer = blocks.slice(split)

  const tools: ToolSegment[] = []
  let steps = 0
  let waiting = false
  for (const block of work) {
    if (block.type === 'steps') {
      for (const step of block.steps) {
        if (step.type === 'tools') {
          steps += step.group.tools.length
          tools.push(...(step.group.tools as ToolSegment[]))
        } else {
          steps++
        }
      }
    } else if (block.type === 'approval' || block.type === 'question') {
      steps++
      if (block.segment.status === 'pending') waiting = true
    }
  }

  return { work, answer, foldable: answer.length > 0 && steps >= MIN_FOLDED_STEPS && !waiting, steps, tools }
}
