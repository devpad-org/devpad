import { apiClient } from './client'

export interface Conversation {
  id: number
  userId: number
  workspaceId: number
  title: string
  model: string
  createdAt: string
  updatedAt: string
}

export interface AIModel {
  id: string
  name: string
  providerId: string
  providerName: string
  configured: boolean
  thinking: ThinkingCapability
  // Whether the model accepts images.
  vision: boolean
  // Absent when devpad doesn't know the model's prices.
  pricing?: ModelPricing
}

// USD per million tokens.
export interface TokenPrices {
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
}

export interface ModelPricing extends TokenPrices {
  // longContext replaces the standard prices for a request whose prompt is
  // over longContextThreshold tokens.
  longContextThreshold?: number
  longContext?: TokenPrices
}

export interface ThinkingCapability {
  supported: boolean
  enabledByDefault: boolean
  canDisable: boolean
  supportedEfforts?: string[]
  defaultEffort?: string
}

export interface ThinkingConfig {
  enabled?: boolean
  effort?: string
}

export type AgentRunStatus = 'queued' | 'running' | 'waiting_approval' | 'waiting_user' | 'completed' | 'failed' | 'cancelled'

export interface AgentRun {
  id: number
  parentRunId?: number
  userId: number
  workspaceId: number
  conversationId?: number
  promptPreview?: string
  agentId: string
  model: string
  status: AgentRunStatus
  error?: string
  inputMessages?: ChatMessage[]
  usage?: Usage
  createdAt: string
  updatedAt: string
  startedAt?: string
  completedAt?: string
}

// A provider and whether the user has a key for it. keyUnreadable marks a
// saved key the server can no longer decrypt, which must be entered again.
export interface AIProvider {
  id: string
  name: string
  hasApiKey: boolean
  keyUnreadable?: boolean
}

// The model and reasoning effort the user set for a built-in agent. An empty
// effort means the model's default.
export interface AgentDefaults {
  model: string
  effort?: string
}

// A built-in agent with the defaults the user set for it, as Settings edits them. An
// empty model means devpad's own default.
export interface BuiltInAgentDefaults {
  agentId: string
  name: string
  purpose: string
  model: string
  effort: string
}

// What the user's agents may spend, in USD. Zero means no limit.
// A new task starts with taskUsd as its budget, which its agent and the
// reviews of its merge request spend from; reviewUsd covers one review agent
// and assistantUsd one reply of the assistant.
export interface BudgetDefaults {
  taskUsd: number
  reviewUsd: number
  assistantUsd: number
}

export type UsagePeriod = 'day' | 'week' | 'month'

// Adds up provider requests. costUsd covers only the priced ones;
// unpricedRequests counts those whose model had no known prices.
export interface UsageTotals {
  requests: number
  unpricedRequests: number
  inputTokens: number
  outputTokens: number
  cacheReadTokens: number
  cacheWriteTokens: number
  costUsd: number
}

// Project id 0 stands for requests made outside any project.
export interface UsageProject {
  id: number
  name: string
  deleted: boolean
}

export interface UsageReportRow extends UsageTotals {
  period: string
  projectId: number
  model: string
}

// What provider requests cost in each period, by project and model.
// periods lists the first day (YYYY-MM-DD) of every period in the range;
// projects and models come most costly first.
export interface UsageReport {
  period: UsagePeriod
  periods: string[]
  projects: UsageProject[]
  models: { id: string; name: string }[]
  rows: UsageReportRow[]
}

export interface UsageQuery {
  period: UsagePeriod
  // YYYY-MM-DD, both included, counted in tz.
  from: string
  to: string
  tz: string
}

export interface AIAgent {
  id: string
  userId?: number
  workspaceId?: number
  name: string
  purpose: string
  instructions: string
  isGlobal: boolean
  isDefault: boolean
  isBuiltIn: boolean
  createdAt: string
  updatedAt: string
}

// A skill the workspace's project keeps, under .devpad/skills/ or
// .claude/skills/.
export interface AISkill {
  name: string
  description: string
  // What may follow the name, such as [issue-number].
  argumentHint?: string
  // False for a skill only the user starts, which the model is not told of.
  modelInvocable: boolean
  // False for a skill left out of the slash commands.
  userInvocable: boolean
}

export interface SaveAgentPayload {
  workspaceId: number
  name: string
  purpose: string
  instructions: string
  isGlobal: boolean
}

export interface ChatMessage {
  role: 'user' | 'assistant' | 'system' | 'tool'
  content: string
  reasoning_content?: string
  thinking_state?: unknown
  tool_calls?: ToolCall[]
  tool_call_id?: string
  // Whether a tool's result is a failure.
  is_error?: boolean
  // Images the user attached, or a tool returned.
  images?: ChatImage[]
  // A user message devpad wrote to the model mid-run, not one the user sent.
  notice?: boolean
}

// A stored image a message refers to. The server keeps the image itself.
export interface ChatImage {
  attachmentId: number
  mediaType: string
  width: number
  height: number
}

export interface ToolCall {
  id: string
  itemId?: string
  type: string
  function: {
    name: string
    arguments: string
  }
}

export interface ToolResult {
  toolCallId: string
  name: string
  content: string
  isError?: boolean
  images?: ChatImage[]
}

// A tool call waiting for the user's approval. Without a title, command is a
// sudo shell command; with one, command describes the action, such as
// starting a background agent, in the server's own words.
export interface ApprovalRequest {
  id: string
  title?: string
  command: string
  details?: ApprovalDetail[]
}

// One fact about an action awaiting approval. Text marks a value the model
// wrote, such as a task's instructions, shown verbatim and set apart.
export interface ApprovalDetail {
  label: string
  value: string
  text?: boolean
}

export interface AttentionItem {
  run: AgentRun
  approval?: ApprovalRequest
  question?: UserQuestionRequest
}

export interface ApprovalResult {
  id: string
  title?: string
  command: string
  details?: ApprovalDetail[]
  status: 'approved' | 'denied' | 'expired' | 'failed'
}

export type UserQuestionType = 'single_choice' | 'multiple_choice' | 'text'

export interface UserQuestionOption {
  value: string
  label: string
}

export interface UserQuestion {
  id: string
  prompt: string
  type: UserQuestionType
  options?: UserQuestionOption[]
  allowCustom: boolean
  placeholder?: string
}

export interface UserQuestionRequest {
  id: string
  title?: string
  questions: UserQuestion[]
}

export interface UserQuestionAnswer {
  questionId: string
  values?: string[]
  custom?: string
  skipped?: boolean
}

export interface UserQuestionResult {
  id: string
  status: 'answered' | 'expired' | 'failed'
  answers?: UserQuestionAnswer[]
}

export interface PlanStep {
  title: string
  status: 'pending' | 'in_progress' | 'completed' | 'failed'
}

// Usage is the tokens provider requests were billed for. costUsd is absent
// when the model's prices are not known.
export interface Usage {
  inputTokens: number
  outputTokens: number
  cacheReadTokens?: number
  cacheWriteTokens?: number
  costUsd?: number
}

export interface ContextSize {
  approximate: boolean
  providerId?: string
  model?: string
  nextRequestTokens: number
  totalTranscriptTokens: number
  providerFacingTokens: number
  inputBudgetTokens: number
  percentageUsed: number
  warningThresholdPercentage: number
  warning: boolean
}

export interface StreamToolCall {
  id: string
  itemId?: string
  type: string
  name: string
  arguments: string
}

export interface StreamEvent {
  runId?: number
  sequence?: number
  reasoningContent?: string
  thinkingState?: unknown
  content?: string
  toolCalls?: StreamToolCall[]
  toolResult?: ToolResult
  approvalRequired?: ApprovalRequest
  approvalResolved?: ApprovalResult
  questionRequired?: UserQuestionRequest
  questionResolved?: UserQuestionResult
  plan?: PlanStep[]
  contextSize?: ContextSize
  usage?: Usage
  // What devpad told the model mid-run.
  notice?: string
  done?: boolean
  error?: string
}

// Internal transport types matching the backend's DTO schema.
interface PartDTO {
  kind: string
  text?: string
  thinking?: { text?: string; state?: unknown }
  toolCall?: { id: string; itemId?: string; name: string; arguments: string }
  toolResult?: { toolCallId: string; name: string; content: string; isError?: boolean; images?: ChatImage[] }
  image?: ChatImage
}

interface TurnDTO {
  role: string
  parts: PartDTO[]
  // What the user typed, when the model was sent something else.
  displayText?: string
  // A turn devpad wrote to the model mid-run, not one the user sent.
  notice?: boolean
}

interface AgentRunDTO {
  id: number
  parentRunId?: number
  userId: number
  workspaceId: number
  conversationId?: number
  promptPreview?: string
  agentId: string
  model: string
  status: AgentRunStatus
  error?: string
  inputTurns?: TurnDTO[]
  usage?: Usage
  createdAt: string
  updatedAt: string
  startedAt?: string
  completedAt?: string
}

function messagesToTurns(messages: ChatMessage[]): TurnDTO[] {
  const turns: TurnDTO[] = []
  for (const msg of messages) {
    if (msg.role === 'tool') {
      turns.push({
        role: 'user',
        parts: [{
          kind: 'tool_result',
          toolResult: {
            toolCallId: msg.tool_call_id ?? '',
            name: '',
            content: msg.content,
            isError: msg.is_error || undefined,
            images: msg.images?.length ? msg.images : undefined,
          },
        }],
      })
    } else if (msg.role === 'assistant') {
      const parts: PartDTO[] = []
      // Redacted or encrypted reasoning arrives as state with no readable text; it must
      // still go back to the provider.
      if (msg.reasoning_content || msg.thinking_state != null) {
        parts.push({
          kind: 'thinking',
          thinking: { text: msg.reasoning_content, state: msg.thinking_state },
        })
      }
      if (msg.content) {
        parts.push({ kind: 'text', text: msg.content })
      }
      for (const tc of msg.tool_calls ?? []) {
        parts.push({
          kind: 'tool_call',
          toolCall: { id: tc.id, itemId: tc.itemId, name: tc.function.name, arguments: tc.function.arguments },
        })
      }
      // Conversations saved before empty rounds were dropped can still hold empty
      // assistant messages; providers reject a turn with no parts.
      if (parts.length > 0) turns.push({ role: 'assistant', parts })
    } else {
      // Images go first: models read a picture best before the question about it.
      const parts: PartDTO[] = (msg.images ?? []).map(image => ({ kind: 'image', image }))
      if (msg.content) parts.push({ kind: 'text', text: msg.content })
      turns.push(msg.notice ? { role: msg.role, parts, notice: true } : { role: msg.role, parts })
    }
  }
  return turns
}

function turnsToMessages(turns: TurnDTO[]): ChatMessage[] {
  const messages: ChatMessage[] = []
  for (const turn of turns) {
    if (turn.role === 'assistant') {
      const msg: ChatMessage = { role: 'assistant', content: '' }
      const toolCalls: ToolCall[] = []
      for (const part of turn.parts) {
        if (part.kind === 'text') {
          msg.content += part.text ?? ''
        } else if (part.kind === 'thinking' && part.thinking) {
          msg.reasoning_content = (msg.reasoning_content ?? '') + (part.thinking.text ?? '')
          if (part.thinking.state !== undefined) {
            msg.thinking_state = part.thinking.state
          }
        } else if (part.kind === 'tool_call' && part.toolCall) {
          toolCalls.push({
            id: part.toolCall.id,
            itemId: part.toolCall.itemId,
            type: 'function',
            function: { name: part.toolCall.name, arguments: part.toolCall.arguments },
          })
        }
      }
      if (toolCalls.length > 0) msg.tool_calls = toolCalls
      messages.push(msg)
    } else if (turn.role === 'user') {
      let userContent = ''
      const images: ChatImage[] = []
      for (const part of turn.parts) {
        if (part.kind === 'text') {
          userContent += part.text ?? ''
        } else if (part.kind === 'image' && part.image) {
          images.push(part.image)
        } else if (part.kind === 'tool_result' && part.toolResult) {
          const msg: ChatMessage = {
            role: 'tool',
            content: part.toolResult.content,
            tool_call_id: part.toolResult.toolCallId,
          }
          if (part.toolResult.isError) msg.is_error = true
          if (part.toolResult.images?.length) msg.images = part.toolResult.images
          messages.push(msg)
        }
      }
      // Saved turns are only displayed, so show what the user typed.
      if (turn.displayText) userContent = turn.displayText
      if (userContent || images.length > 0) {
        const msg: ChatMessage = { role: 'user', content: userContent }
        if (turn.notice) msg.notice = true
        if (images.length > 0) msg.images = images
        messages.push(msg)
      }
    } else {
      const text = turn.parts.filter(p => p.kind === 'text').map(p => p.text ?? '').join('')
      messages.push({ role: turn.role as ChatMessage['role'], content: text })
    }
  }
  return messages
}

function agentRunFromDTO(dto: AgentRunDTO): AgentRun {
  const run: AgentRun = {
    id: dto.id,
    parentRunId: dto.parentRunId,
    userId: dto.userId,
    workspaceId: dto.workspaceId,
    conversationId: dto.conversationId,
    promptPreview: dto.promptPreview,
    agentId: dto.agentId || 'default',
    model: dto.model,
    status: dto.status,
    error: dto.error,
    usage: dto.usage,
    createdAt: dto.createdAt,
    updatedAt: dto.updatedAt,
    startedAt: dto.startedAt,
    completedAt: dto.completedAt,
  }
  if (dto.inputTurns && dto.inputTurns.length > 0) {
    run.inputMessages = turnsToMessages(dto.inputTurns)
  }
  return run
}

export const aiApi = {
  listModels(): Promise<{ models: AIModel[]; agentDefaults?: Record<string, AgentDefaults> }> {
    return apiClient.get<{ models: AIModel[]; agentDefaults?: Record<string, AgentDefaults> }>('/api/ai/models')
  },

  listProviders(): Promise<{ providers: AIProvider[] }> {
    return apiClient.get<{ providers: AIProvider[] }>('/api/ai/providers')
  },

  listAgents(workspaceId: number): Promise<{ agents: AIAgent[] }> {
    return apiClient.get<{ agents: AIAgent[] }>(`/api/ai/agents?workspaceId=${workspaceId}`)
  },

  listSkills(workspaceId: number): Promise<{ skills: AISkill[] }> {
    return apiClient.get<{ skills: AISkill[] }>(`/api/workspaces/${workspaceId}/skills`)
  },

  createAgent(payload: SaveAgentPayload): Promise<{ agent: AIAgent }> {
    return apiClient.post<{ agent: AIAgent }>('/api/ai/agents', payload)
  },

  updateAgent(id: string, payload: SaveAgentPayload): Promise<{ agent: AIAgent }> {
    return apiClient.put<{ agent: AIAgent }>(`/api/ai/agents/${id}`, payload)
  },

  deleteAgent(id: string): Promise<void> {
    return apiClient.delete(`/api/ai/agents/${id}`)
  },

  setProviderKey(id: string, apiKey: string): Promise<void> {
    return apiClient.put<void>(`/api/ai/providers/${encodeURIComponent(id)}`, { apiKey })
  },

  removeProviderKey(id: string): Promise<void> {
    return apiClient.delete(`/api/ai/providers/${encodeURIComponent(id)}`)
  },

  listAgentDefaults(): Promise<{ agents: BuiltInAgentDefaults[] }> {
    return apiClient.get<{ agents: BuiltInAgentDefaults[] }>('/api/ai/agent-defaults')
  },

  setAgentDefaults(agentId: string, model: string, effort: string): Promise<{ agent: BuiltInAgentDefaults }> {
    return apiClient.put<{ agent: BuiltInAgentDefaults }>(`/api/ai/agent-defaults/${encodeURIComponent(agentId)}`, { model, effort })
  },

  getBudgets(): Promise<{ budgets: BudgetDefaults }> {
    return apiClient.get<{ budgets: BudgetDefaults }>('/api/ai/budgets')
  },

  setBudgets(budgets: BudgetDefaults): Promise<{ budgets: BudgetDefaults }> {
    return apiClient.put<{ budgets: BudgetDefaults }>('/api/ai/budgets', budgets)
  },

  // The model summarize_file uses; '' means the cheapest priced model the
  // user has a key for.
  getSummaryModel(): Promise<{ model: string }> {
    return apiClient.get<{ model: string }>('/api/ai/summary-model')
  },

  setSummaryModel(model: string): Promise<{ model: string }> {
    return apiClient.put<{ model: string }>('/api/ai/summary-model', { model })
  },

  getUsage(query: UsageQuery): Promise<UsageReport> {
    const params = new URLSearchParams({ period: query.period, from: query.from, to: query.to, tz: query.tz })
    return apiClient.get<UsageReport>(`/api/ai/usage?${params}`)
  },

  async chatStream(
    model: string,
    messages: ChatMessage[],
    onEvent: (event: StreamEvent) => void,
    signal?: AbortSignal,
    thinking?: ThinkingConfig,
  ): Promise<void> {
    const res = await fetch('/api/ai/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model, turns: messagesToTurns(messages), thinking }),
      signal,
    })

    if (!res.ok) {
      const err = await res.json()
      throw new Error(err.error || `Chat request failed: ${res.status}`)
    }

    await readSSEStream(res, onEvent)
  },

  // Runs in any workspace that are waiting for an approval or an answer.
  async listAttention(): Promise<{ items: AttentionItem[] }> {
    const res = await apiClient.get<{ items: (Omit<AttentionItem, 'run'> & { run: AgentRunDTO })[] }>('/api/ai/agent/attention')
    return { items: (res.items ?? []).map((item) => ({ ...item, run: agentRunFromDTO(item.run) })) }
  },

  approveCommand(id: string, approved: boolean): Promise<void> {
    return apiClient.post<void>('/api/ai/agent/approve', { id, approved })
  },

  answerQuestion(id: string, answers: UserQuestionAnswer[]): Promise<void> {
    return apiClient.post<void>('/api/ai/agent/questions/answer', { id, answers })
  },

  async listAgentRuns(workspaceId: number): Promise<{ runs: AgentRun[] }> {
    const res = await apiClient.get<{ runs: AgentRunDTO[] }>(`/api/ai/agent/runs?workspaceId=${workspaceId}`)
    return { runs: res.runs.map(agentRunFromDTO) }
  },

  async getAgentRun(id: number): Promise<{ run: AgentRun }> {
    const res = await apiClient.get<{ run: AgentRunDTO }>(`/api/ai/agent/runs/${id}`)
    return { run: agentRunFromDTO(res.run) }
  },

  // Continues a conversation with a new message. The server loads the
  // conversation's history and saves everything the run produces. displayText
  // is what the user typed, when the message sent to the model differs.
  async createAgentRun(
    model: string,
    message: string,
    images: ChatImage[],
    workspaceId: number,
    conversationId: number,
    thinking?: ThinkingConfig,
    agentId?: string,
    displayText?: string,
  ): Promise<{ run: AgentRun }> {
    const res = await apiClient.post<{ run: AgentRunDTO }>('/api/ai/agent/runs', {
      model,
      message,
      displayText,
      images: images.length > 0 ? images : undefined,
      workspaceId,
      conversationId,
      thinking,
      agentId,
    })
    return { run: agentRunFromDTO(res.run) }
  },

  cancelAgentRun(id: number): Promise<void> {
    return apiClient.post<void>(`/api/ai/agent/runs/${id}/cancel`, {})
  },

  async streamAgentRunEvents(
    runId: number,
    onEvent: (event: StreamEvent) => void,
    afterSequence = 0,
    signal?: AbortSignal,
  ): Promise<void> {
    const res = await fetch(`/api/ai/agent/runs/${runId}/events?after=${afterSequence}`, { signal })

    if (!res.ok) {
      const err = await res.json()
      throw new Error(err.error || `Agent run events request failed: ${res.status}`)
    }

    await readSSEStream(res, onEvent)
  },

  async agentStream(
    model: string,
    messages: ChatMessage[],
    workspaceId: number,
    onEvent: (event: StreamEvent) => void,
    signal?: AbortSignal,
    thinking?: ThinkingConfig,
    agentId?: string,
  ): Promise<void> {
    const res = await fetch('/api/ai/agent', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ model, turns: messagesToTurns(messages), workspaceId, thinking, agentId }),
      signal,
    })

    if (!res.ok) {
      const err = await res.json()
      throw new Error(err.error || `Agent request failed: ${res.status}`)
    }

    await readSSEStream(res, onEvent)
  },

  listConversations(workspaceId: number): Promise<{ conversations: Conversation[] }> {
    return apiClient.get<{ conversations: Conversation[] }>(`/api/ai/conversations?workspaceId=${workspaceId}`)
  },

  createConversation(workspaceId: number, model: string): Promise<{ conversation: Conversation }> {
    return apiClient.post<{ conversation: Conversation }>('/api/ai/conversations', { workspaceId, model })
  },

  deleteConversation(id: number): Promise<void> {
    return apiClient.delete(`/api/ai/conversations/${id}`)
  },

  async getMessages(conversationId: number): Promise<{ messages: ChatMessage[] }> {
    const res = await apiClient.get<{ turns: TurnDTO[] }>(`/api/ai/conversations/${conversationId}/messages`)
    return { messages: turnsToMessages(res.turns ?? []) }
  },

  // Stores an image to attach to a message. The server checks and shrinks it.
  async uploadAttachment(file: File): Promise<ChatImage> {
    const form = new FormData()
    form.append('file', file)
    const { attachment } = await apiClient.postForm<{ attachment: ChatImage }>('/api/ai/attachments', form)
    return { attachmentId: attachment.attachmentId, mediaType: attachment.mediaType, width: attachment.width, height: attachment.height }
  },
}

export function attachmentUrl(attachmentId: number): string {
  return `/api/ai/attachments/${attachmentId}`
}

async function readSSEStream(
  res: Response,
  onEvent: (event: StreamEvent) => void,
): Promise<void> {
  const reader = res.body?.getReader()
  if (!reader) throw new Error('No response body')

  const decoder = new TextDecoder()
  let buffer = ''

  while (true) {
    const { done, value } = await reader.read()
    if (done) break

    buffer += decoder.decode(value, { stream: true })
    const lines = buffer.split('\n')
    buffer = lines.pop() || ''

    for (const line of lines) {
      if (!line.startsWith('data: ')) continue
      const data = line.slice(6).trim()
      if (!data) continue

      let event: StreamEvent
      try {
        event = JSON.parse(data)
      } catch {
        console.error('Skipping malformed stream event:', data)
        continue
      }
      try {
        onEvent(event)
      } catch (err) {
        // A failing handler only affects what this page displays; the server
        // keeps the conversation, so log it and keep reading.
        console.error('Stream event handler failed:', err, event)
      }
    }
  }
}
