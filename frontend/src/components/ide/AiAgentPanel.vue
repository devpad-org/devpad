<script setup lang="ts">
import DocLink from '@/components/DocLink.vue'
import { ref, computed, nextTick, onMounted, onUnmounted, watch } from 'vue'
import { aiApi, attachmentUrl, type AISkill, type ChatImage, type StreamEvent, type PlanStep, type ToolResult, type ContextSize, type UserQuestionAnswer } from '@/api/ai'
import { useConversationStore } from '@/stores/chatHistory'
import { useAgentRunStore, isAgentRunActiveStatus } from '@/stores/agentRuns'
import { useAiAgentStore } from '@/stores/aiAgents'
import { useAiModelStore } from '@/stores/aiModels'
import { defaultAIModel, defaultThinkingEffort, isBuiltInAgentId, thinkingEffortLabel } from '@/utils/aiModels'
import AiChatTurn from '@/components/ide/AiChatTurn.vue'
import AiPlanBar from '@/components/ide/AiPlanBar.vue'
import AiMessageCopyButton from '@/components/ide/AiMessageCopyButton.vue'
import AiImageAttachments, { storedImageItems, type ImageAttachmentItem } from '@/components/ide/AiImageAttachments.vue'
import HandoffModal from '@/components/project/HandoffModal.vue'
import type { Task } from '@/api/tasks'
import { useActiveProjectStore } from '@/stores/activeProject'
import SelectMenu, { type SelectMenuOption } from '@/components/SelectMenu.vue'
import {
  appendError,
  applyRunEvent,
  cloneDisplayMessages,
  hasDisplayableRunEventContent,
  markQuestionAnswered,
  newDisplayMessage,
  reconstructDisplayMessages,
  type ApprovalSegment,
  type DisplayMessage,
  type PlanSegment,
  type QuestionSegment,
} from '@/components/ide/aiTranscript'

const props = defineProps<{
  workspaceId: number
  selectedAgentId: string
  focusedRunId?: number | null
  // Set in a project's own workspace, where a conversation can be handed off
  // to a background task.
  projectId?: number | null
}>()

const emit = defineEmits<{
  (e: 'clear-focused-run'): void
  (e: 'select-agent', agentId: string): void
}>()

// An image in the composer: uploading until image is set, or failed with error.
interface PendingImage {
  key: string
  previewUrl: string
  image?: ChatImage
  error?: string
}

// The most images one message may carry, and the largest file the server takes.
const maxImagesPerMessage = 10
const maxImageBytes = 10 * 1024 * 1024

interface SlashCommand {
  name: string
  description: string
  // What may follow the name; only skills take anything.
  argumentHint?: string
  // The request sent for the command and what the user typed after it.
  prompt: (args: string) => string
  // Whether text may follow the name.
  takesArguments?: boolean
}

// How long the workspace's skills are reused before the slash menu reads
// them again, so a skill just added shows up without a reload.
const skillsRefreshMs = 10_000

const conversationStore = useConversationStore()
const agentRunStore = useAgentRunStore()
const aiAgentStore = useAiAgentStore()
const aiModelStore = useAiModelStore()
const slashCommands: SlashCommand[] = [
  {
    name: '/init',
    description: 'Create or update AGENTS.md with project instructions',
    prompt: () => `Initialize this repository for future AI coding agents by creating or updating AGENTS.md at the workspace root.

Inspect the repository structure, README, package or build configuration, and any existing AGENTS.md first. Then write a concise AGENTS.md that captures:
- Project overview and architecture
- Common development, build, test, and lint commands that actually exist in the repository
- Code conventions and workflow constraints useful to future agents
- Any important notes about generated files or files that should not be edited manually

If AGENTS.md already exists, preserve useful guidance and update stale or missing sections instead of replacing it blindly. Keep the file specific to this repository, avoid inventing commands, and briefly summarize what changed after writing it.`,
  },
]
const skills = ref<AISkill[]>([])
let skillsFetchedAt = 0
// The workspace's skills, after the built-in commands, which a skill of the
// same name does not replace. The model loads the skill itself, so its
// instructions stay in the conversation for the turns after.
const allSlashCommands = computed<SlashCommand[]>(() => [
  ...slashCommands,
  ...skills.value
    .filter((skill) => skill.userInvocable && !slashCommands.some((command) => command.name === `/${skill.name}`))
    .map((skill) => ({
      name: `/${skill.name}`,
      description: skill.description,
      argumentHint: skill.argumentHint,
      takesArguments: true,
      prompt: (args: string) => {
        const request = `Use the skill \`${skill.name}\`: load it with load_skill, then follow its instructions.`
        return args ? `${request}\n\nArguments: ${args}` : request
      },
    })),
])
const activeConversationId = ref<number | null>(null)

// messages is only what the panel displays. The server owns the conversation:
// it loads the history for each run and saves everything the run produces.
const messages = ref<DisplayMessage[]>([])

const inputValue = ref('')
const pendingImages = ref<PendingImage[]>([])
const imageNotice = ref('')
const imageInput = ref<HTMLInputElement | null>(null)
const draggingImages = ref(false)
let pendingImageSeq = 0
const chatBody = ref<HTMLElement | null>(null)
const models = computed(() => aiModelStore.models)
const selectedModel = ref('')

const projectStore = useActiveProjectStore()
const showHandoff = ref(false)
// The tasks this chat was handed off to, newest last.
const handedOff = ref<Task[]>([])
const thinkingPreferences = ref<Record<string, boolean>>({})
const thinkingEffortPreferences = ref<Record<string, string>>({})
const streaming = ref(false)
const abortController = ref<AbortController | null>(null)
const activeAgentRunId = ref<number | null>(null)
const inputFocused = ref(false)
const inputEl = ref<HTMLTextAreaElement | null>(null)
const streamStartedAt = ref<number | null>(null)
const focusedRunMessages = ref<DisplayMessage[]>([])
const focusedRunLoading = ref(false)
const focusedRunError = ref<string | null>(null)
const focusedRunLastSequence = ref(0)
const focusedRunEventController = ref<AbortController | null>(null)
const focusedRunOutputStarted = ref(false)
const activeContextSize = ref<ContextSize | null>(null)
const focusedRunContextSize = ref<ContextSize | null>(null)
const autoScrollEnabled = ref(true)

const currentModel = computed(() => models.value.find((model) => model.id === selectedModel.value) ?? null)
const canAttachImages = computed(() => currentModel.value?.vision === true)
const imagesUploading = computed(() => pendingImages.value.some((pending) => !pending.image && !pending.error))
const pendingImageItems = computed<ImageAttachmentItem[]>(() =>
  pendingImages.value.map((pending) => ({
    key: pending.key,
    src: pending.previewUrl,
    href: pending.image ? attachmentUrl(pending.image.attachmentId) : undefined,
    status: pending.error ? 'error' : pending.image ? undefined : 'uploading',
    error: pending.error,
  })),
)
// Pending images the selected model can't take, and uploads that failed,
// block sending, rather than being dropped without the user knowing.
const pendingImagesBlocked = computed(() => pendingImages.value.length > 0 && !canAttachImages.value)
const pendingImagesFailed = computed(() => pendingImages.value.some((pending) => pending.error))
const canSend = computed(() =>
  (inputValue.value.trim() !== '' || pendingImages.value.some((pending) => pending.image)) &&
  !imagesUploading.value &&
  !pendingImagesBlocked.value &&
  !pendingImagesFailed.value,
)
// The model and effort the user set for the selected agent, if it is built in.
const currentAgentDefaults = computed(() => aiModelStore.agentDefaults[props.selectedAgentId])

const viewingFocusedRun = computed(() => props.focusedRunId !== null && props.focusedRunId !== undefined)

const focusedRun = computed(() => {
  if (!props.focusedRunId) return null
  return agentRunStore.runs.find((run) => run.id === props.focusedRunId) ?? null
})

const focusedRunTitle = computed(() => (
  focusedRun.value?.promptPreview?.trim() || (props.focusedRunId ? `Agent Run #${props.focusedRunId}` : currentAgentName.value)
))

const currentAgentName = computed(() => (
  aiAgentStore.agents.find((agent) => agent.id === props.selectedAgentId)?.name ?? 'AI Agent'
))

const focusedRunStatus = computed(() => (
  focusedRun.value?.status.replace('_', ' ') ?? 'loading'
))

const focusedRunActive = computed(() => (
  focusedRun.value ? isAgentRunActiveStatus(focusedRun.value.status) : false
))

const canContinueFocusedRun = computed(() => Boolean(focusedRun.value?.conversationId) && !focusedRunActive.value)

const visibleMessages = computed(() => (
  viewingFocusedRun.value ? focusedRunMessages.value : messages.value
))

const displayStreaming = computed(() => (
  viewingFocusedRun.value ? focusedRunActive.value : streaming.value
))

const displayedContextSize = computed(() => (
  viewingFocusedRun.value ? focusedRunContextSize.value : activeContextSize.value
))

const canToggleThinking = computed(() => {
  const model = currentModel.value
  return Boolean(model?.thinking.supported && model.thinking.canDisable)
})

const canSelectThinkingEffort = computed(() => {
  const model = currentModel.value
  return Boolean(model?.thinking.supported && (model.thinking.supportedEfforts?.length ?? 0) > 0)
})

const agentOptions = computed<SelectMenuOption[]>(() =>
  aiAgentStore.agents.map((agent) => ({ value: agent.id, label: agent.name, description: agent.purpose || undefined })),
)

const modelOptions = computed<SelectMenuOption[]>(() =>
  models.value.map((model) => ({ value: model.id, label: model.name, description: model.providerName })),
)

const thinkingEffortOptions = computed<SelectMenuOption[]>(() =>
  (currentModel.value?.thinking.supportedEfforts ?? []).map((effort) => ({ value: effort, label: thinkingEffortLabel(effort) })),
)

const thinkingEnabled = computed(() => {
  const model = currentModel.value
  if (!model?.thinking.supported) {
    return false
  }

  const override = thinkingPreferences.value[model.id]
  if (override !== undefined) {
    return override
  }

  return model.thinking.enabledByDefault
})

const thinkingEffort = computed<string>({
  get() {
    const model = currentModel.value
    if (!model?.thinking.supported) {
      return ''
    }

    return thinkingEffortPreferences.value[model.id] ?? defaultThinkingEffort(model, currentAgentDefaults.value)
  },
  set(value: string) {
    const model = currentModel.value
    if (!model?.thinking.supported) {
      return
    }

    thinkingEffortPreferences.value = {
      ...thinkingEffortPreferences.value,
      [model.id]: value,
    }
  },
})

const thinkingRequest = computed(() => {
  const model = currentModel.value
  if (!model?.thinking.supported) {
    return undefined
  }

  const request: { enabled: boolean; effort?: string } = {
    enabled: thinkingEnabled.value,
  }

  if (thinkingEnabled.value && canSelectThinkingEffort.value) {
    request.effort = thinkingEffort.value || defaultThinkingEffort(model, currentAgentDefaults.value)
  }

  return request
})

const slashCommandOptions = computed(() => {
  const value = inputValue.value.trim()
  if (!value.startsWith('/') || /\s/.test(value)) {
    return []
  }
  return allSlashCommands.value.filter((command) => command.name.startsWith(value))
})

const slashMenuOpen = computed(() => inputValue.value.trimStart().startsWith('/'))

watch(slashMenuOpen, (open) => {
  if (open && Date.now() - skillsFetchedAt > skillsRefreshMs) void fetchSkills()
})

async function fetchSkills() {
  if (props.workspaceId <= 0) return
  skillsFetchedAt = Date.now()
  try {
    const { skills: found } = await aiApi.listSkills(props.workspaceId)
    skills.value = found
  } catch {
    // Without its skills the menu still has the built-in commands.
  }
}

// resolveSlashCommand matches a message to a command, and returns the text
// after its name.
function resolveSlashCommand(text: string): { command: SlashCommand; args: string } | undefined {
  const value = text.trim()
  const [name = ''] = value.split(/\s/, 1)
  const command = allSlashCommands.value.find((candidate) => candidate.name === name)
  if (!command || (name !== value && !command.takesArguments)) return undefined
  return { command, args: value.slice(name.length).trim() }
}

function applySlashCommand(command: SlashCommand) {
  inputValue.value = command.argumentHint ? `${command.name} ` : command.name
  void nextTick(() => {
    autoResize()
    inputEl.value?.focus()
  })
}

function autoResize() {
  const el = inputEl.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = Math.min(el.scrollHeight, 200) + 'px'
}

function resetInputHeight() {
  const el = inputEl.value
  if (!el) return
  el.style.height = 'auto'
}

function toggleThinking() {
  const model = currentModel.value
  if (!model || !canToggleThinking.value) return

  thinkingPreferences.value = {
    ...thinkingPreferences.value,
    [model.id]: !thinkingEnabled.value,
  }
}

function selectAgent(agentId: string) {
  aiAgentStore.setSelectedAgent(agentId)
  emit('select-agent', agentId)
}

onMounted(async () => {
  await aiModelStore.fetchModels()
  const defaultModel = defaultAIModel(models.value, currentAgentDefaults.value)
  if (defaultModel) {
    selectedModel.value = defaultModel.id
  }
  // Fetch conversation metadata for internal thread tracking (non-blocking).
  conversationStore.fetchConversations(props.workspaceId)
  aiAgentStore.fetchAgents(props.workspaceId)
  void fetchSkills()
})

// The transcript's room changes with the plan and the message box below it;
// keep its end in view through that while it is being followed.
let chatResizeObserver: ResizeObserver | null = null

onMounted(() => {
  if (!chatBody.value) return
  chatResizeObserver = new ResizeObserver(() => scrollToBottom())
  chatResizeObserver.observe(chatBody.value)
})

onUnmounted(() => {
  chatResizeObserver?.disconnect()
  cancelFocusedRunEventStream()
  if (scrollRaf !== null) cancelAnimationFrame(scrollRaf)
  window.removeEventListener('pointerup', endUserScroll)
  if (fetchRunsDebounceTimer !== null) clearTimeout(fetchRunsDebounceTimer)
  clearPendingImages()
})

// Switching to a built-in agent moves to its default model: the one the user
// set for it, else devpad's. Custom agents keep the model in use.
watch(() => props.selectedAgentId, (agentId) => {
  if (!isBuiltInAgentId(agentId)) return
  const model = defaultAIModel(models.value, currentAgentDefaults.value)
  if (model) {
    selectedModel.value = model.id
  }
})

watch(() => props.focusedRunId, (runId) => {
  void loadFocusedRun(runId ?? null)
}, { immediate: true })

async function handleApproval(seg: ApprovalSegment, approved: boolean) {
  try {
    await aiApi.approveCommand(seg.id, approved)
    seg.status = approved ? 'approved' : 'denied'
    seg.error = undefined
  } catch (err) {
    seg.error = err instanceof Error ? err.message : 'Failed to resolve approval'
  }
}

function answerQuestion(seg: QuestionSegment, answers: UserQuestionAnswer[]) {
  markQuestionAnswered(seg, answers)
}

function markQuestionError(seg: QuestionSegment, message: string): void {
  seg.error = message
}

function formatTokenCount(tokens: number): string {
  if (tokens >= 1000) {
    return `${(tokens / 1000).toFixed(1).replace(/\.0$/, '')}k`
  }
  return `${tokens}`
}

function contextSizeLabel(size: ContextSize): string {
  if (size.inputBudgetTokens > 0) {
    return `~${formatTokenCount(size.nextRequestTokens)} / ${formatTokenCount(size.inputBudgetTokens)} tokens`
  }
  return `~${formatTokenCount(size.nextRequestTokens)} tokens`
}

function contextSizeTitle(size: ContextSize): string {
  const parts = [
    `Approximate provider input for the next request: ${size.nextRequestTokens.toLocaleString()} tokens.`,
    `Transcript before compaction: ${size.totalTranscriptTokens.toLocaleString()} tokens.`,
    `Provider-facing after compaction: ${size.providerFacingTokens.toLocaleString()} tokens.`,
  ]
  if (size.inputBudgetTokens > 0) {
    parts.push(`Budget used: ${size.percentageUsed.toFixed(1)}% of ${size.inputBudgetTokens.toLocaleString()} tokens.`)
  }
  return parts.join(' ')
}

function refreshRunForEvent(event: StreamEvent): void {
  if (!event.runId) return
  agentRunStore.refreshRun(event.runId).catch((err) => {
    console.error('Failed to refresh agent run:', err)
  })
}

function cancelFocusedRunEventStream() {
  focusedRunEventController.value?.abort()
  focusedRunEventController.value = null
}

async function loadFocusedRun(runId: number | null) {
  cancelFocusedRunEventStream()
  focusedRunMessages.value = []
  focusedRunError.value = null
  focusedRunLastSequence.value = 0
  focusedRunOutputStarted.value = false
  focusedRunContextSize.value = null

  if (runId === null) {
    focusedRunLoading.value = false
    return
  }

  focusedRunLoading.value = true
  const loadedRun = await agentRunStore.refreshRun(runId)
  if (props.focusedRunId !== runId) {
    focusedRunLoading.value = false
    return
  }
  if (!loadedRun) {
    focusedRunLoading.value = false
    focusedRunError.value = agentRunStore.error
    return
  }
  focusedRunMessages.value = reconstructDisplayMessages(loadedRun.inputMessages ?? [])
  await nextTick()
  scrollToBottom({ force: true })

  const controller = new AbortController()
  focusedRunEventController.value = controller
  focusedRunLoading.value = false

  try {
    await aiApi.streamAgentRunEvents(
      runId,
      (event) => {
        applyFocusedRunEvent(event)
        focusedRunLastSequence.value = Math.max(focusedRunLastSequence.value, event.sequence ?? 0)
        void nextTick(() => scrollToBottom())
      },
      focusedRunLastSequence.value,
      controller.signal,
    )
  } catch (err) {
    if (!isAbortError(err)) {
      focusedRunError.value = err instanceof Error ? err.message : 'Failed to load agent run events'
    }
  } finally {
    if (focusedRunEventController.value === controller) {
      focusedRunEventController.value = null
    }
    if (props.workspaceId > 0) {
      void agentRunStore.fetchRuns(props.workspaceId)
    }
  }
}

// applyEvent adds a run's event to the reply it is writing, and keeps the
// Agent Runs panel in step with what the event says about the run.
function applyEvent(msg: DisplayMessage, event: StreamEvent) {
  applyRunEvent(msg, event)
  if (event.toolResult) refreshRunsAfterSubAgentTool(event.toolResult)
  if (event.approvalRequired || event.approvalResolved || event.questionRequired || event.questionResolved) {
    refreshRunForEvent(event)
  }
}

function applyFocusedRunEvent(event: StreamEvent) {
  if (event.contextSize) {
    focusedRunContextSize.value = event.contextSize
  }

  if (!hasDisplayableRunEventContent(event)) {
    return
  }

  applyEvent(ensureFocusedRunAssistantMessage(), event)
}

let fetchRunsDebounceTimer: number | null = null

function refreshRunsAfterSubAgentTool(toolResult: ToolResult) {
  if (toolResult.name !== 'spawn_sub_agent' || props.workspaceId <= 0) return
  if (fetchRunsDebounceTimer !== null) clearTimeout(fetchRunsDebounceTimer)
  fetchRunsDebounceTimer = window.setTimeout(() => {
    fetchRunsDebounceTimer = null
    void agentRunStore.fetchRuns(props.workspaceId)
  }, 300)
}

function ensureFocusedRunAssistantMessage(): DisplayMessage {
  const last = focusedRunMessages.value[focusedRunMessages.value.length - 1]
  if (focusedRunOutputStarted.value && last && last.role === 'assistant') {
    return last
  }

  focusedRunMessages.value.push(newDisplayMessage('assistant'))
  focusedRunOutputStarted.value = true
  return focusedRunMessages.value[focusedRunMessages.value.length - 1]
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError'
}

async function loadConversation(convId: number) {
  // Handoff notes belong to the conversation they came from.
  handedOff.value = []
  const res = await aiApi.getMessages(convId)
  messages.value = reconstructDisplayMessages(res.messages)
  activeConversationId.value = convId
  conversationStore.setActive(convId)
  await nextTick()
  scrollToBottom({ force: true })
}

function addImageFiles(files: File[]) {
  const imageFiles = files.filter((file) => file.type.startsWith('image/'))
  if (imageFiles.length === 0) return
  imageNotice.value = ''
  if (!canAttachImages.value) {
    imageNotice.value = `${currentModel.value?.name ?? 'This model'} can't view images.`
    return
  }
  const room = maxImagesPerMessage - pendingImages.value.length
  if (imageFiles.length > room) {
    imageNotice.value = `A message can carry at most ${maxImagesPerMessage} images.`
  }
  for (const file of imageFiles.slice(0, Math.max(room, 0))) {
    const pending: PendingImage = { key: `pending-${++pendingImageSeq}`, previewUrl: URL.createObjectURL(file) }
    pendingImages.value.push(pending)
    if (file.size > maxImageBytes) {
      pending.error = 'Images can be at most 10 MB'
      continue
    }
    aiApi.uploadAttachment(file).then(
      (image) => updatePendingImage(pending.key, { image }),
      (err: Error) => updatePendingImage(pending.key, { error: err.message || 'Upload failed' }),
    )
  }
}

function updatePendingImage(key: string, update: Partial<PendingImage>) {
  // The image may have been removed while it uploaded.
  const pending = pendingImages.value.find((candidate) => candidate.key === key)
  if (pending) Object.assign(pending, update)
}

function removePendingImage(key: string) {
  const index = pendingImages.value.findIndex((pending) => pending.key === key)
  if (index === -1) return
  URL.revokeObjectURL(pendingImages.value[index].previewUrl)
  pendingImages.value.splice(index, 1)
  imageNotice.value = ''
}

function clearPendingImages() {
  for (const pending of pendingImages.value) URL.revokeObjectURL(pending.previewUrl)
  pendingImages.value = []
  imageNotice.value = ''
}

function onComposerPaste(event: ClipboardEvent) {
  const files = Array.from(event.clipboardData?.files ?? [])
  if (!files.some((file) => file.type.startsWith('image/'))) return
  // Copying an image from a page can bring its text along; keep pasting
  // that as usual.
  if (!event.clipboardData?.getData('text/plain')) event.preventDefault()
  addImageFiles(files)
}

function onComposerDragOver(event: DragEvent) {
  if (!event.dataTransfer?.types.includes('Files') || streaming.value) return
  event.preventDefault()
  event.dataTransfer.dropEffect = 'copy'
  draggingImages.value = true
}

function onComposerDrop(event: DragEvent) {
  draggingImages.value = false
  if (!event.dataTransfer?.files.length || streaming.value) return
  event.preventDefault()
  addImageFiles(Array.from(event.dataTransfer.files))
}

function openImagePicker() {
  if (!imageInput.value) return
  imageInput.value.value = ''
  imageInput.value.click()
}

function onImagesPicked(event: Event) {
  const input = event.target as HTMLInputElement
  addImageFiles(Array.from(input.files ?? []))
}

async function ensureActiveConversation(): Promise<number | null> {
  if (activeConversationId.value !== null) {
    return activeConversationId.value
  }

  try {
    const conv = await conversationStore.createConversation(props.workspaceId, selectedModel.value)
    activeConversationId.value = conv.id
    conversationStore.setActive(conv.id)
    return conv.id
  } catch (err) {
    console.error('Failed to create conversation for agent run:', err)
    return null
  }
}

// refuseToSend answers a message that could not be sent, in devpad's words.
async function refuseToSend(reason: string) {
  const msg = newDisplayMessage('assistant')
  appendError(msg, reason)
  messages.value.push(msg)
  await nextTick()
  scrollToBottom({ force: true })
}

async function sendMessage() {
  const text = inputValue.value.trim()
  if (!canSend.value || streaming.value) return
  const images = pendingImages.value.flatMap((pending) => (pending.image ? [pending.image] : []))
  const slashCommand = resolveSlashCommand(text)
  const requestText = slashCommand ? slashCommand.command.prompt(slashCommand.args) : text

  if (!selectedModel.value) {
    await refuseToSend('No AI model is configured. Add an API key for an AI provider in Settings.')
    return
  }

  const conversationId = await ensureActiveConversation()
  if (conversationId === null) {
    await refuseToSend('Unable to start the AI agent because the chat session could not be created.')
    return
  }

  // The replies before this one are read: fold their work away.
  for (const earlier of messages.value) earlier.folded = true

  messages.value.push(newDisplayMessage('user', { content: text, images: images.length > 0 ? images : undefined }))
  inputValue.value = ''
  clearPendingImages()
  resetInputHeight()

  // Add an empty reply for the run to write. Keep a reference to it rather
  // than its index: loading another conversation replaces messages while this
  // stream may still be delivering events.
  messages.value.push(newDisplayMessage('assistant'))
  const assistantMsg = messages.value[messages.value.length - 1]

  await nextTick()
  scrollToBottom({ force: true })

  streaming.value = true
  streamStartedAt.value = Date.now()
  const controller = new AbortController()
  abortController.value = controller
  activeContextSize.value = null

  try {
    const created = await aiApi.createAgentRun(
      selectedModel.value,
      requestText,
      images,
      props.workspaceId,
      conversationId,
      thinkingRequest.value,
      props.selectedAgentId,
      slashCommand ? text : undefined,
    )
    agentRunStore.upsertRun(created.run)
    activeAgentRunId.value = created.run.id

    await aiApi.streamAgentRunEvents(
      created.run.id,
      (event: StreamEvent) => {
        if (event.contextSize) {
          activeContextSize.value = event.contextSize
        }
        applyEvent(assistantMsg, event)
        scrollToBottom()
      },
      0,
      controller.signal,
    )
  } catch (err) {
    // Aborting only detaches this panel from the SSE stream; the run keeps going
    // server-side and saves its own output.
    if (!isAbortError(err)) {
      appendError(assistantMsg, err instanceof Error ? err.message : 'The run could not be started.')
    }
  } finally {
    streaming.value = false
    streamStartedAt.value = null
    abortController.value = null
    const completedRunId = activeAgentRunId.value
    activeAgentRunId.value = null
    await nextTick()
    scrollToBottom()

    // The run may have titled the conversation or moved it to the top.
    conversationStore.fetchConversations(props.workspaceId).catch((err) => {
      console.error('Failed to refresh conversations:', err)
    })

    if (completedRunId !== null) {
      agentRunStore.refreshRun(completedRunId).catch((err) => {
        console.error('Failed to refresh completed agent run:', err)
      })
    }
  }
}

function stopStreaming() {
  if (activeAgentRunId.value !== null) {
    aiApi.cancelAgentRun(activeAgentRunId.value).catch((err) => {
      console.error('Failed to cancel agent run:', err)
      abortController.value?.abort()
    })
    return
  }

  abortController.value?.abort()
}

// The conversation goes to a background agent once it has something in it and
// no run is writing to it, so the agent gets all of it.
const canHandOff = computed(() =>
  Boolean(props.projectId) && activeConversationId.value !== null && messages.value.length > 0 && !streaming.value,
)

const handOffHint = computed(() => {
  if (streaming.value) return 'Wait for this reply to finish, so the task gets all of it'
  if (!canHandOff.value) return 'Send a message first: there is nothing to hand off yet'
  return 'Turn this conversation into a task: an agent finishes the work in its own sandbox and opens a merge request. This chat stays here.'
})

const handoffTitle = computed(() => {
  const first = messages.value.find((m) => m.role === 'user')?.content ?? ''
  const line = first.split('\n').find((l) => l.trim()) ?? ''
  return line.trim().slice(0, 80)
})

function handedOffTask(task: Task) {
  showHandoff.value = false
  handedOff.value = [...handedOff.value, task]
}

function openTask(id: number) {
  projectStore.selectedTaskId = id
}

function newChat() {
  if (streaming.value) {
    // Disconnect from the SSE stream without cancelling the backend run.
    // The run continues in the background and remains visible in AiAgentRunsPanel.
    // Use stopStreaming() to explicitly cancel a run.
    abortController.value?.abort()
  }
  messages.value = []
  handedOff.value = []
  inputValue.value = ''
  clearPendingImages()
  activeAgentRunId.value = null
  activeContextSize.value = null
  focusedRunContextSize.value = null
  autoScrollEnabled.value = true
  resetInputHeight()
  activeConversationId.value = null
  conversationStore.setActive(null)
}

async function continueFocusedRunConversation() {
  const conversationId = focusedRun.value?.conversationId
  if (!conversationId) return

  try {
    const focusedTranscript = cloneDisplayMessages(focusedRunMessages.value)
    await loadConversation(conversationId)
    if (focusedTranscript.length > 0) {
      messages.value = focusedTranscript
    }
    emit('clear-focused-run')
    await nextTick()
    scrollToBottom({ force: true })
    inputEl.value?.focus()
  } catch (err) {
    focusedRunError.value = err instanceof Error ? err.message : 'Failed to load conversation for this run'
  }
}

// Find the latest plan across all messages.
const activePlan = computed<PlanStep[] | null>(() => {
  for (let i = visibleMessages.value.length - 1; i >= 0; i--) {
    const msg = visibleMessages.value[i]
    if (msg.role !== 'assistant') continue
    for (let j = msg.segments.length - 1; j >= 0; j--) {
      const seg = msg.segments[j]
      if (seg.type === 'plan') return (seg as PlanSegment).steps
    }
  }
  return null
})


// The reply a run is writing right now, and when that run started.
const liveMessage = computed<DisplayMessage | null>(() => {
  if (!displayStreaming.value) return null
  const last = visibleMessages.value[visibleMessages.value.length - 1]
  return last && last.role === 'assistant' ? last : null
})

const liveStartedAt = computed<number | null>(() => {
  if (!viewingFocusedRun.value) return streamStartedAt.value
  const started = focusedRun.value?.startedAt ?? focusedRun.value?.createdAt
  const time = started ? Date.parse(started) : NaN
  return Number.isNaN(time) ? null : time
})

// How full the model's context is, as the part of a ring to draw.
function contextMeterOffset(size: ContextSize): number {
  const used = Math.min(Math.max(size.percentageUsed, 0), 100)
  return CONTEXT_METER_LENGTH * (1 - used / 100)
}

const CONTEXT_METER_LENGTH = 2 * Math.PI * 5

let scrollRaf: number | null = null
let scrollRafForce = false
const AUTO_SCROLL_THRESHOLD_PX = 48

function isNearChatBottom(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight <= AUTO_SCROLL_THRESHOLD_PX
}

// The transcript follows the reply being written until the user moves away
// from its end, and again once they are back there. Only the user's own
// scrolling stops it, which a scroll event alone can't tell from a reply
// that grew, or folded, faster than the page kept up with: so a scroll
// counts as theirs while they hold the transcript, or just after they
// wheeled or keyed upwards.
let userScrolling = false
let userScrolledUpAt = -Infinity
const USER_SCROLL_WINDOW_MS = 500

function handleChatScroll() {
  const el = chatBody.value
  if (!el) return
  if (isNearChatBottom(el)) {
    autoScrollEnabled.value = true
  } else if (userScrolling || performance.now() - userScrolledUpAt < USER_SCROLL_WINDOW_MS) {
    autoScrollEnabled.value = false
  }
}

function noteScrollUp() {
  userScrolledUpAt = performance.now()
  // The browser may have scrolled already by the time it says why.
  handleChatScroll()
}

function handleChatWheel(event: WheelEvent) {
  if (event.deltaY < 0) noteScrollUp()
}

function handleChatKeydown(event: KeyboardEvent) {
  if (event.key === 'ArrowUp' || event.key === 'PageUp' || event.key === 'Home') noteScrollUp()
}

// The pointer on the transcript's scrollbar, or a finger on the transcript.
function beginScrollbarDrag() {
  userScrolling = true
  window.addEventListener('pointerup', endUserScroll, { once: true })
}

function beginTouchScroll() {
  userScrolling = true
}

function endUserScroll() {
  userScrolling = false
}

function scrollToBottom(options: { force?: boolean } = {}) {
  const force = options.force === true
  if (!force && !autoScrollEnabled.value) return
  scrollRafForce = scrollRafForce || force
  if (scrollRaf !== null) return
  scrollRaf = requestAnimationFrame(() => {
    scrollRaf = null
    const shouldForce = scrollRafForce
    scrollRafForce = false
    const el = chatBody.value
    if (el && (shouldForce || autoScrollEnabled.value)) {
      el.scrollTop = el.scrollHeight
      autoScrollEnabled.value = true
    }
  })
}
</script>
<template>
  <div class="agent-panel">
    <div class="agent-header">
      <div class="agent-header-info">
        <span class="agent-avatar">
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="m12 3-1.912 5.813a2 2 0 0 1-1.275 1.275L3 12l5.813 1.912a2 2 0 0 1 1.275 1.275L12 21l1.912-5.813a2 2 0 0 1 1.275-1.275L21 12l-5.813-1.912a2 2 0 0 1-1.275-1.275L12 3Z" />
            <path d="M5 3v4" />
            <path d="M19 17v4" />
            <path d="M3 5h4" />
            <path d="M17 19h4" />
          </svg>
        </span>
        <span class="agent-title">{{ focusedRunTitle }}</span>
        <DocLink topic="assistant" label="The assistant" />
      </div>
      <div class="agent-header-actions">
        <span v-if="viewingFocusedRun" class="focused-run-status" :class="{ active: focusedRunActive }">
          <span class="focused-run-dot" />
          {{ focusedRunStatus }}
        </span>
        <span
          v-if="displayedContextSize"
          class="context-meter"
          :class="{ warning: displayedContextSize.warning }"
          :title="contextSizeTitle(displayedContextSize)"
        >
          <svg v-if="displayedContextSize.inputBudgetTokens > 0" width="14" height="14" viewBox="0 0 14 14" fill="none" aria-hidden="true">
            <circle class="context-meter-track" cx="7" cy="7" r="5" />
            <circle
              class="context-meter-fill"
              cx="7"
              cy="7"
              r="5"
              transform="rotate(-90 7 7)"
              :stroke-dasharray="CONTEXT_METER_LENGTH"
              :stroke-dashoffset="contextMeterOffset(displayedContextSize)"
            />
          </svg>
          <span class="context-meter-label">{{ contextSizeLabel(displayedContextSize) }}</span>
        </span>
        <template v-if="viewingFocusedRun">
          <button
            class="header-btn"
            type="button"
            :disabled="!canContinueFocusedRun"
            title="Continue this conversation"
            @click="continueFocusedRunConversation"
          >
            Continue
          </button>
          <button class="header-icon-btn" type="button" title="Return to chat" aria-label="Return to chat" @click="emit('clear-focused-run')">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="m12 19-7-7 7-7" />
              <path d="M19 12H5" />
            </svg>
          </button>
        </template>
        <template v-else>
          <button
            v-if="projectId"
            class="header-btn"
            type="button"
            :disabled="!canHandOff"
            :title="handOffHint"
            @click="showHandoff = true"
          >
            Hand off as task
          </button>
          <button class="header-icon-btn" type="button" title="New Chat" aria-label="New chat" @click="newChat">
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
              <path d="M12 5v14" />
              <path d="M5 12h14" />
            </svg>
          </button>
        </template>
      </div>
    </div>

    <div class="agent-stage">
      <div
        ref="chatBody"
        class="agent-body"
        @scroll="handleChatScroll"
        @wheel.passive="handleChatWheel"
        @keydown="handleChatKeydown"
        @pointerdown.self="beginScrollbarDrag"
        @touchstart.passive="beginTouchScroll"
        @touchend.passive="endUserScroll"
        @touchcancel.passive="endUserScroll"
      >
        <div class="chat-column transcript">
          <div v-if="viewingFocusedRun" class="run-focus-banner">
            <span>Viewing a background run</span>
            <template v-if="focusedRun?.model">
              <span class="run-focus-sep" aria-hidden="true">·</span>
              <span class="run-focus-model">{{ focusedRun.model }}</span>
              <span
                v-if="!aiModelStore.isModelAvailable(focusedRun.model)"
                class="model-unavailable"
                title="This model is no longer available."
              >(unavailable)</span>
            </template>
          </div>
          <div v-if="focusedRunError" class="run-focus-error" role="alert">
            {{ focusedRunError }}
          </div>
          <div v-if="focusedRunLoading" class="chat-empty">
            <p class="empty-text">Loading agent run…</p>
          </div>
          <div v-else-if="visibleMessages.length === 0" class="chat-empty">
            <template v-if="viewingFocusedRun">
              <p class="empty-text">No events have been recorded for this run yet.</p>
            </template>
            <template v-else>
              <span class="empty-mark">
                <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
                  <path d="m12 3-1.912 5.813a2 2 0 0 1-1.275 1.275L3 12l5.813 1.912a2 2 0 0 1 1.275 1.275L12 21l1.912-5.813a2 2 0 0 1 1.275-1.275L21 12l-5.813-1.912a2 2 0 0 1-1.275-1.275L12 3Z" />
                  <path d="M5 3v4" />
                  <path d="M19 17v4" />
                  <path d="M3 5h4" />
                  <path d="M17 19h4" />
                </svg>
              </span>
              <h2 class="empty-title">{{ currentAgentName }}</h2>
              <p class="empty-text">Ask about your code, or describe a change to make.</p>
              <ul class="empty-hints">
                <li><kbd>/</kbd> Commands and skills</li>
                <li><kbd>↵</kbd> Send</li>
                <li><kbd>⇧</kbd><kbd>↵</kbd> New line</li>
              </ul>
            </template>
          </div>
          <template v-for="msg in visibleMessages" :key="msg.id">
            <div v-if="msg.role === 'user'" class="user-turn">
              <div class="user-actions">
                <AiMessageCopyButton v-if="msg.content" :markdown="msg.content" />
              </div>
              <div class="user-bubble">
                <AiImageAttachments v-if="msg.images?.length" class="user-images" :items="storedImageItems(msg.images)" />
                <p v-if="msg.content" class="user-text">{{ msg.content }}</p>
              </div>
            </div>
            <AiChatTurn
              v-else
              :message="msg"
              :live="msg === liveMessage"
              :started-at="liveStartedAt"
              @approve="handleApproval"
              @answered="answerQuestion"
              @question-error="markQuestionError"
              @toggle-fold="msg.folded = !msg.folded"
            />
          </template>
        </div>
      </div>
      <button
        v-if="!autoScrollEnabled && visibleMessages.length > 0"
        type="button"
        class="jump-latest"
        :class="{ live: displayStreaming }"
        title="Jump to the latest"
        aria-label="Jump to the latest"
        @click="scrollToBottom({ force: true })"
      >
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M12 5v14" />
          <path d="m6 13 6 6 6-6" />
        </svg>
      </button>
    </div>

    <div class="agent-dock">
      <div class="chat-column">
        <AiPlanBar v-if="activePlan" class="dock-plan" :steps="activePlan" />

        <div v-if="viewingFocusedRun" class="run-focus-footer">
          <button class="dock-btn" type="button" @click="emit('clear-focused-run')">
            Return to chat
          </button>
          <button
            class="dock-btn dock-btn--primary"
            type="button"
            :disabled="!canContinueFocusedRun"
            @click="continueFocusedRunConversation"
          >
            Continue conversation
          </button>
        </div>

        <template v-else>
          <div v-for="task in handedOff" :key="task.id" class="handoff-note">
            <span>Handed off to task #{{ task.id }}: {{ task.title }}</span>
            <button type="button" class="handoff-link" @click="openTask(task.id)">Open task</button>
          </div>
          <div
            class="input-shell"
            :class="{ focused: inputFocused, dragging: draggingImages }"
            @dragover="onComposerDragOver"
            @dragleave="draggingImages = false"
            @drop="onComposerDrop"
          >
            <div v-if="slashCommandOptions.length > 0" class="slash-command-menu">
              <button
                v-for="command in slashCommandOptions"
                :key="command.name"
                type="button"
                class="slash-command-option"
                @mousedown.prevent="applySlashCommand(command)"
              >
                <span class="slash-command-name">
                  {{ command.name }}<span v-if="command.argumentHint" class="slash-command-hint"> {{ command.argumentHint }}</span>
                </span>
                <span class="slash-command-description">{{ command.description }}</span>
              </button>
            </div>
            <div v-if="pendingImages.length > 0 || imageNotice" class="composer-images">
              <AiImageAttachments
                v-if="pendingImages.length > 0"
                :items="pendingImageItems"
                removable
                @remove="removePendingImage"
              />
              <span v-if="pendingImagesBlocked" class="composer-image-notice">
                {{ currentModel?.name ?? 'This model' }} can't view images. Pick another model or remove them.
              </span>
              <span v-else-if="pendingImagesFailed" class="composer-image-notice">
                An image failed to upload. Remove it to send the message.
              </span>
              <span v-else-if="imageNotice" class="composer-image-notice">{{ imageNotice }}</span>
            </div>
            <div class="input-container" @click="inputEl?.focus()">
              <textarea
                v-model="inputValue"
                class="agent-input"
                :placeholder="streaming ? 'Working on your last message…' : 'Ask anything, or type / for commands'"
                aria-label="Message the assistant"
                rows="1"
                :disabled="streaming"
                @keydown.enter.exact.prevent="sendMessage"
                @paste="onComposerPaste"
                @focus="inputFocused = true"
                @blur="inputFocused = false"
                @input="autoResize"
                ref="inputEl"
              />
            </div>
            <div class="input-toolbar">
              <div class="toolbar-controls">
                <button
                  type="button"
                  class="attach-image-btn"
                  :disabled="!canAttachImages || streaming"
                  :title="canAttachImages ? 'Attach images (or paste or drop them)' : `${currentModel?.name ?? 'This model'} can't view images`"
                  aria-label="Attach images"
                  @click="openImagePicker"
                >
                  <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
                    <rect x="3" y="3" width="18" height="18" rx="2" />
                    <circle cx="9" cy="9" r="2" />
                    <path d="m21 15-3.09-3.09a2 2 0 0 0-2.82 0L6 21" />
                  </svg>
                </button>
                <input
                  ref="imageInput"
                  class="image-input"
                  type="file"
                  accept="image/png,image/jpeg,image/gif,image/webp"
                  multiple
                  @change="onImagesPicked"
                />
                <template v-if="models.length > 0">
                  <SelectMenu
                    class="toolbar-select toolbar-select--agent"
                    :model-value="props.selectedAgentId"
                    :options="agentOptions"
                    title="Agent"
                    placement="above"
                    @update:model-value="selectAgent"
                  />
                  <SelectMenu
                    v-model="selectedModel"
                    class="toolbar-select toolbar-select--model"
                    :options="modelOptions"
                    title="Model"
                    placement="above"
                  />
                  <button
                    v-if="canToggleThinking"
                    type="button"
                    class="thinking-toggle"
                    :class="{ active: thinkingEnabled }"
                    :aria-pressed="thinkingEnabled"
                    :title="thinkingEnabled ? 'Thinking is enabled for this model.' : 'Thinking is disabled for this model.'"
                    @click="toggleThinking"
                  >
                    <span class="thinking-toggle-label">Thinking</span>
                    <span class="thinking-toggle-state">{{ thinkingEnabled ? 'On' : 'Off' }}</span>
                  </button>
                  <SelectMenu
                    v-if="canSelectThinkingEffort && thinkingEnabled"
                    v-model="thinkingEffort"
                    class="toolbar-select toolbar-select--effort"
                    :options="thinkingEffortOptions"
                    title="Reasoning effort"
                    prefix="Effort"
                    placement="above"
                  />
                </template>
                <span v-else class="agent-badge">No Models</span>
              </div>
              <button v-if="streaming" type="button" class="agent-send agent-stop" title="Stop" aria-label="Stop" @click="stopStreaming">
                <svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                  <rect x="5" y="5" width="14" height="14" rx="2.5" />
                </svg>
              </button>
              <button v-else type="button" class="agent-send" :class="{ active: canSend }" title="Send" aria-label="Send" @click="sendMessage">
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M12 19V5" />
                  <path d="m6 11 6-6 6 6" />
                </svg>
              </button>
            </div>
          </div>
        </template>
      </div>
    </div>

    <HandoffModal
      v-if="projectId && activeConversationId !== null"
      :show="showHandoff"
      :project-id="projectId"
      :workspace-id="workspaceId"
      :conversation-id="activeConversationId"
      :default-title="handoffTitle"
      :default-model="selectedModel"
      :default-effort="thinkingEffort"
      @close="showHandoff = false"
      @created="handedOffTask"
    />
  </div>
</template>

<style scoped>
.agent-panel {
  --ide-header-icon: var(--accent);
  /* The transcript's type scale, at the app's 14px root: 13, 12 and 11px. */
  --chat-text: 0.9286rem;
  --chat-small: 0.8571rem;
  --chat-micro: 0.7857rem;
  /* How wide a line of the conversation runs, and the room either side. */
  --chat-measure: 760px;
  --chat-gutter: var(--space-5);
  display: flex;
  flex-direction: column;
  height: 100%;
  background: var(--ide-surface-bg);
}

/* The transcript and the message box share one centred column. */
.chat-column {
  width: 100%;
  max-width: calc(var(--chat-measure) + 2 * var(--chat-gutter));
  margin: 0 auto;
  padding: 0 var(--chat-gutter);
}

/* ── Header ─────────────────────────────────────────────────────────────── */

.agent-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: 0 var(--space-3);
  border-bottom: 0.5px solid var(--border-subtle);
  background: var(--ide-header-bg);
  height: 38px;
  flex-shrink: 0;
}

.agent-header-info {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.agent-avatar {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  color: var(--ide-header-icon);
}

.agent-title {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--ide-header-title-size);
  font-weight: 600;
  color: var(--text-primary);
}

.agent-header-actions {
  display: flex;
  flex-shrink: 0;
  align-items: center;
  gap: var(--space-2);
}

.focused-run-status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--text-tertiary);
  font-size: var(--chat-micro);
  text-transform: capitalize;
  white-space: nowrap;
}

.focused-run-status.active {
  color: var(--success);
}

.focused-run-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: currentColor;
}

.context-meter {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--text-tertiary);
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  cursor: default;
}

.context-meter-track,
.context-meter-fill {
  stroke-width: 2;
}

.context-meter-track {
  stroke: var(--border-strong);
}

.context-meter-fill {
  stroke: var(--text-tertiary);
  stroke-linecap: round;
  transition: stroke-dashoffset var(--transition-normal);
}

.context-meter.warning {
  color: var(--warning);
}

.context-meter.warning .context-meter-fill {
  stroke: var(--warning);
}

.header-btn,
.header-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  height: 24px;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  font-size: 0.75rem;
  font-weight: 500;
  white-space: nowrap;
  transition: background var(--transition-fast), border-color var(--transition-fast), color var(--transition-fast);
}

.header-btn {
  padding: 0 var(--space-2);
}

.header-icon-btn {
  width: 24px;
}

.header-btn:hover:not(:disabled),
.header-icon-btn:hover {
  border-color: var(--border-strong);
  background: var(--bg-hover);
  color: var(--text-primary);
}

.header-btn:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

/* ── Transcript ─────────────────────────────────────────────────────────── */

.agent-stage {
  position: relative;
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
}

/* The transcript fades out above the message box rather than meeting a rule. */
.agent-stage::after {
  content: '';
  position: absolute;
  right: var(--space-2);
  bottom: 0;
  left: 0;
  height: var(--space-4);
  background: linear-gradient(to bottom, transparent, var(--ide-surface-bg));
  pointer-events: none;
}

.agent-body {
  flex: 1;
  min-height: 0;
  padding: var(--space-6) 0 var(--space-5);
  overflow-y: auto;
  /* Room for the scrollbar on both sides, so the column stays centred over
     the message box whether or not there is one. */
  scrollbar-gutter: stable both-edges;
}

.transcript {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
  min-height: 100%;
}

.run-focus-banner {
  display: flex;
  align-items: baseline;
  justify-content: center;
  flex-wrap: wrap;
  gap: 6px;
  color: var(--text-tertiary);
  font-size: var(--chat-small);
  line-height: 1.4;
}

.run-focus-sep {
  color: var(--text-dim);
}

.run-focus-model {
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
}

.model-unavailable {
  color: var(--warning);
}

.run-focus-error {
  padding: var(--space-2) var(--space-3);
  border: 0.5px solid var(--error-border);
  border-radius: var(--radius-lg);
  background: var(--error-bg);
  color: var(--error);
  font-size: var(--chat-small);
  line-height: 1.55;
}

.chat-empty {
  display: flex;
  flex: 1;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding-bottom: var(--space-8);
  text-align: center;
}

.empty-mark {
  display: inline-flex;
  margin-bottom: var(--space-3);
  color: var(--accent);
}

.empty-title {
  color: var(--text-primary);
  font-size: 1.07rem;
  font-weight: 600;
  line-height: 1.35;
  letter-spacing: -0.01em;
}

.empty-text {
  margin-top: var(--space-1);
  color: var(--text-tertiary);
  font-size: var(--chat-text);
  line-height: 1.55;
}

.empty-hints {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2) var(--space-4);
  margin-top: var(--space-5);
  color: var(--text-tertiary);
  font-size: var(--chat-small);
  line-height: 1.5;
  list-style: none;
}

.empty-hints li {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  white-space: nowrap;
}

.empty-hints kbd {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 var(--space-1);
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  font-family: var(--font-mono);
  font-size: var(--chat-micro);
  line-height: 1;
}

.empty-hints kbd:last-of-type {
  margin-right: 2px;
}

/* What the user said: a bubble on the right. What the assistant says is set
   straight onto the page, so the two never need telling apart by label. */
.user-turn {
  display: flex;
  align-items: flex-start;
  justify-content: flex-end;
  gap: var(--space-1);
  min-width: 0;
}

.user-bubble {
  min-width: 0;
  max-width: min(100%, 85%);
  padding: var(--space-2) 14px;
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-xl);
  background: var(--bg-elevated);
}

.user-text {
  color: var(--text-primary);
  font-size: var(--chat-text);
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.user-images {
  margin: var(--space-1) 0;
}

.user-images + .user-text {
  margin-top: var(--space-2);
}

.user-actions {
  display: flex;
  flex-shrink: 0;
  padding-top: 5px;
  opacity: 0;
  transition: opacity var(--transition-fast);
}

.user-turn:hover .user-actions,
.user-actions:focus-within,
.user-actions:has(.copied, .failed) {
  opacity: 1;
}

.jump-latest {
  position: absolute;
  bottom: var(--space-3);
  left: 50%;
  z-index: 1;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  margin-left: -15px;
  border: 0.5px solid var(--border-strong);
  border-radius: 50%;
  background: var(--bg-raised);
  box-shadow: var(--shadow-popover);
  color: var(--text-secondary);
  transition: color var(--transition-fast), border-color var(--transition-fast);
}

.jump-latest:hover {
  color: var(--text-primary);
}

/* More is arriving below. */
.jump-latest.live {
  border-color: var(--accent-border);
  color: var(--accent);
}

/* ── Dock: plan and message box ─────────────────────────────────────────── */

.agent-dock {
  flex-shrink: 0;
  padding: 0 var(--space-2) var(--space-4);
}

.dock-plan {
  margin-bottom: var(--space-2);
}

.run-focus-footer {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.dock-btn {
  min-height: 30px;
  padding: 0 14px;
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-md);
  color: var(--text-primary);
  font-size: var(--chat-small);
  font-weight: 500;
  transition: background var(--transition-fast), border-color var(--transition-fast), opacity var(--transition-fast);
}

.dock-btn:hover:not(:disabled) {
  background: var(--bg-hover);
}

.dock-btn--primary {
  border-color: var(--accent);
  background: var(--accent);
  color: var(--text-on-accent);
  font-weight: 600;
}

.dock-btn--primary:hover:not(:disabled) {
  border-color: var(--accent-dim);
  background: var(--accent-dim);
}

.dock-btn:disabled {
  cursor: not-allowed;
  opacity: 0.45;
}

.handoff-note {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-2);
  padding: 6px var(--space-3);
  border: 0.5px solid var(--accent-border);
  border-radius: var(--radius-lg);
  background: var(--accent-glow);
  color: var(--text-primary);
  font-size: var(--chat-small);
  line-height: 1.5;
}

.handoff-note span {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.handoff-link {
  flex-shrink: 0;
  color: var(--accent);
  font-size: var(--chat-small);
  font-weight: 600;
}

.handoff-link:hover {
  text-decoration: underline;
}

.input-shell {
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border: 0.5px solid var(--border-strong);
  border-radius: var(--radius-xl);
  background: var(--bg-elevated);
  transition: border-color var(--transition-fast);
}

.input-shell.focused {
  border-color: var(--accent-border);
}

.input-shell.dragging {
  border-color: var(--accent);
  border-style: dashed;
}

.slash-command-menu {
  display: flex;
  flex-direction: column;
  max-height: min(40vh, 264px);
  padding: var(--space-1);
  overflow-y: auto;
  border-bottom: 0.5px solid var(--border-hairline);
}

.slash-command-option {
  display: flex;
  align-items: baseline;
  gap: var(--space-3);
  width: 100%;
  padding: 6px 10px;
  border-radius: var(--radius-md);
  color: var(--text-tertiary);
  text-align: left;
  transition: background var(--transition-fast), color var(--transition-fast);
}

.slash-command-option:hover {
  background: var(--bg-hover);
  color: var(--text-secondary);
}

.slash-command-name {
  flex-shrink: 0;
  color: var(--text-primary);
  font-family: var(--font-mono);
  font-size: var(--chat-small);
}

.slash-command-hint {
  margin-left: 0.6ch;
  color: var(--text-tertiary);
}

.slash-command-description {
  overflow: hidden;
  font-size: var(--chat-small);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.composer-images {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) 14px 0;
}

.composer-image-notice {
  color: var(--text-tertiary);
  font-size: var(--chat-small);
}

.input-container {
  display: flex;
  padding: var(--space-3) 14px var(--space-1);
  cursor: text;
}

.agent-input {
  flex: 1;
  min-height: 22px;
  max-height: 200px;
  padding: 0;
  border: none;
  background: transparent;
  color: var(--text-primary);
  font-family: var(--font-sans);
  font-size: var(--chat-text);
  line-height: 1.6;
  resize: none;
  outline: none;
}

.agent-input:focus-visible {
  box-shadow: none;
}

.agent-input::placeholder {
  color: var(--text-dim);
}

.input-toolbar {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
  padding: var(--space-1) var(--space-2) var(--space-2);
}

.toolbar-controls {
  display: flex;
  flex: 1;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px;
  min-width: 0;
}

/* The pickers sit in the message box as plain labels until pointed at, so
   the box reads as one field rather than a row of buttons. */
.toolbar-select :deep(.select-menu),
.thinking-toggle,
.attach-image-btn {
  min-height: 28px;
  border: 0.5px solid transparent;
  border-radius: var(--radius-md);
  background: transparent;
  color: var(--text-tertiary);
  transition: background var(--transition-fast), color var(--transition-fast);
}

.toolbar-select :deep(.select-menu:hover:not(:disabled)),
.toolbar-select :deep(.select-menu.open),
.thinking-toggle:hover,
.attach-image-btn:hover:not(:disabled) {
  border-color: transparent;
  background: var(--bg-hover);
  color: var(--text-primary);
}

.toolbar-select--agent,
.toolbar-select--model {
  max-width: 14rem;
}

.attach-image-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  flex-shrink: 0;
}

.attach-image-btn:disabled {
  cursor: not-allowed;
  opacity: 0.4;
}

.image-input {
  display: none;
}

.thinking-toggle {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px var(--space-2);
  font-size: 0.75rem;
  line-height: 1.3;
}

.thinking-toggle-state {
  color: var(--text-dim);
}

.thinking-toggle.active .thinking-toggle-state {
  color: var(--accent);
}

.agent-badge {
  padding: 0 var(--space-2);
  color: var(--text-tertiary);
  font-size: 0.75rem;
}

.agent-send {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  flex-shrink: 0;
  border: 0.5px solid transparent;
  border-radius: var(--radius-lg);
  background: var(--bg-neutral);
  color: var(--text-dim);
  transition: background var(--transition-fast), border-color var(--transition-fast), color var(--transition-fast);
}

.agent-send.active {
  background: var(--accent);
  color: var(--text-on-accent);
}

.agent-send.active:hover {
  background: var(--accent-dim);
}

.agent-stop {
  border-color: var(--border-strong);
  background: var(--bg-raised);
  color: var(--text-primary);
}

.agent-stop:hover {
  border-color: var(--error-border);
  color: var(--error);
}

@media (hover: none) {
  .user-actions {
    opacity: 1;
  }
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. The textarea stays at the
   global 16px touch size (anything smaller makes iOS zoom on focus), so the
   rest of the composer is sized around it. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .agent-panel {
    --chat-gutter: var(--space-3);
    /* 14, 13 and 12px: a phone is read from further away than its type suggests. */
    --chat-text: 1rem;
    --chat-small: 0.9286rem;
    --chat-micro: 0.8571rem;
  }

  /* The ring alone says how full the context is; its title has the numbers. */
  .context-meter svg + .context-meter-label {
    display: none;
  }

  .agent-body {
    padding-top: var(--space-4);
    scrollbar-gutter: auto;
  }

  .agent-dock {
    padding: 0 0 var(--space-2);
  }

  .empty-hints {
    display: none;
  }

  .user-bubble {
    max-width: 92%;
  }

  .input-container {
    padding: 10px var(--space-3) 2px;
  }

  .agent-input {
    min-height: 24px;
    line-height: 1.5;
  }

  .agent-send {
    width: 36px;
    height: 36px;
  }

  .agent-send svg {
    width: 16px;
    height: 16px;
  }

  /* One swipeable row of pickers instead of wrapping onto several lines. */
  .toolbar-controls {
    flex-wrap: nowrap;
    overflow-x: auto;
    scrollbar-width: none;
    overscroll-behavior-x: contain;
  }

  .toolbar-controls::-webkit-scrollbar {
    display: none;
  }

  .toolbar-controls > * {
    flex-shrink: 0;
  }

  .toolbar-select--agent,
  .toolbar-select--model {
    flex-shrink: 1;
    min-width: 5.5rem;
    max-width: 11rem;
  }

  .toolbar-select :deep(.select-menu),
  .thinking-toggle,
  .attach-image-btn {
    min-height: 36px;
  }

  .attach-image-btn {
    width: 36px;
  }

  .thinking-toggle {
    padding: 4px 10px;
    font-size: 0.86rem;
  }

  .slash-command-option {
    min-height: 44px;
    padding: var(--space-2) var(--space-3);
  }

  .slash-command-name,
  .slash-command-description {
    font-size: 0.9rem;
  }

  .dock-btn {
    flex: 1;
    min-height: 44px;
    font-size: 0.9rem;
  }
}
</style>
