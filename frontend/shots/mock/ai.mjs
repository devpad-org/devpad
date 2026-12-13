// AI: the model catalogue, the assistant's conversations and runs in the
// project workspace, the transcript the chat screen shows, and usage.

import { NOW, WORKSPACE_ID, ago, days, hours } from './world.mjs'
import { FILE_CONTENT } from './files.mjs'

// ── Catalogue ──────────────────────────────────────────────────────────────

const efforts = ['low', 'medium', 'high', 'xhigh', 'max']
const thinks = (canDisable, list = efforts) => ({ supported: true, enabledByDefault: true, canDisable, supportedEfforts: list, defaultEffort: 'medium' })

function model(id, name, providerId, providerName, configured, pricing, thinking = thinks(true)) {
  return { id, name, providerId, providerName, configured, thinking, vision: true, pricing }
}

export const models = [
  model('claude-opus-5-5', 'Claude Opus 5.5', 'anthropic', 'Anthropic', true, { input: 4, output: 20, cacheRead: 0.2, cacheWrite: 5 }, thinks(false)),
  model('claude-sonnet-5-5', 'Claude Sonnet 5.5', 'anthropic', 'Anthropic', true, { input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5 }),
  model('claude-haiku-5-5', 'Claude Haiku 5.5', 'anthropic', 'Anthropic', true, {
    input: 0.1, output: 0.5, cacheRead: 0.01, cacheWrite: 0.125,
    longContextThreshold: 100_000,
    longContext: { input: 0.5, output: 2.5, cacheRead: 0.05, cacheWrite: 0.625 },
  }),
  model('gpt-6.2-sol', 'GPT-6.2 Sol', 'openai', 'OpenAI', true, {
    input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5,
    longContextThreshold: 272_000,
    longContext: { input: 4, output: 15, cacheRead: 0.2, cacheWrite: 5 },
  }, thinks(false)),
  model('gpt-6.2-astra', 'GPT-6.2 Astra', 'openai', 'OpenAI', true, {
    input: 8, output: 40, cacheRead: 0.4, cacheWrite: 10,
    longContextThreshold: 272_000,
    longContext: { input: 16, output: 60, cacheRead: 0.8, cacheWrite: 20 },
  }, thinks(false)),
  model('gpt-6-luna', 'GPT-6 Luna', 'openai', 'OpenAI', true, { input: 0.1, output: 0.5, cacheRead: 0.01, cacheWrite: 0.125 }),
  model('mistral-medium-3-5', 'Mistral Medium 3.5', 'mistral', 'Mistral AI', true, { input: 1.5, output: 7.5, cacheRead: 0.15, cacheWrite: 0 }, thinks(false, ['low', 'medium', 'high'])),
  model('mistral-large-4-0', 'Mistral Large 4', 'mistral', 'Mistral AI', true, { input: 0.7, output: 2.1, cacheRead: 0.07, cacheWrite: 0 }, thinks(false, ['low', 'medium', 'high'])),
  model('mistral-small-latest', 'Mistral Small 4', 'mistral', 'Mistral AI', true, { input: 0.15, output: 0.6, cacheRead: 0.015, cacheWrite: 0 }, thinks(false, ['low', 'medium', 'high'])),
  model('kimi-k3-1-pro', 'Kimi K3.1 Pro', 'moonshot', 'Moonshot AI', false, { input: 0.9, output: 3.6, cacheRead: 0.09, cacheWrite: 0 }),
  model('minimax-m4', 'MiniMax M4', 'minimax', 'MiniMax', false, undefined),
]

export const agentDefaults = {
  default: { agentId: 'default', model: 'claude-sonnet-5-5', effort: 'medium' },
  review: { agentId: 'review', model: 'claude-opus-5-5', effort: 'high' },
}

export const providers = [
  { id: 'anthropic', name: 'Anthropic', hasApiKey: true },
  { id: 'openai', name: 'OpenAI', hasApiKey: true },
  { id: 'mistral', name: 'Mistral AI', hasApiKey: true },
  { id: 'moonshot', name: 'Moonshot AI', hasApiKey: false },
  { id: 'minimax', name: 'MiniMax', hasApiKey: true, keyUnreadable: true },
]

export const builtInAgentDefaults = [
  { agentId: 'default', name: 'Coding Agent', purpose: 'Writes and changes code: features, fixes, refactors and tests', model: 'claude-sonnet-5-5', effort: 'medium' },
  { agentId: 'review', name: 'Code Review Agent', purpose: 'Reviews a change for bugs, risks and missing tests without modifying it', model: 'claude-opus-5-5', effort: 'high' },
]

export const budgets = { taskUsd: 5, reviewUsd: 2, assistantUsd: 1.5 }

const epoch = new Date(0).toISOString()
export const agents = [
  { id: 'default', name: 'Coding Agent', purpose: 'Writes and changes code: features, fixes, refactors and tests', instructions: "You are Devpad's coding agent. You implement features, fix bugs, refactor and write tests in the workspace.", isGlobal: true, isDefault: true, isBuiltIn: true, createdAt: epoch, updatedAt: epoch },
  { id: 'review', name: 'Code Review Agent', purpose: 'Reviews a change for bugs, risks and missing tests without modifying it', instructions: "You are Devpad's code review agent. You review a change and report problems; you do not fix them.", isGlobal: true, isDefault: false, isBuiltIn: true, createdAt: epoch, updatedAt: epoch },
  { id: 'a-7f3c', userId: 1, name: 'Release Notes Writer', purpose: 'Turns merged merge requests into a changelog entry in the house style', instructions: 'Write release notes for customers, not engineers. One line per change, grouped under Added, Changed and Fixed.', isGlobal: true, isDefault: false, isBuiltIn: false, createdAt: ago(days(30)), updatedAt: ago(days(4)) },
  { id: 'a-91be', userId: 1, workspaceId: WORKSPACE_ID, name: 'SQL Tuner', purpose: 'Explains slow queries and proposes indexes for the storefront database', instructions: 'Always run EXPLAIN (ANALYZE, BUFFERS) before proposing an index.', isGlobal: false, isDefault: false, isBuiltIn: false, createdAt: ago(days(12)), updatedAt: ago(days(12)) },
]

export const skills = [
  { name: 'release-notes', description: 'Write the changelog entry for a release from its merged merge requests.', argumentHint: '[version]', modelInvocable: true, userInvocable: true },
  { name: 'add-migration', description: 'Add a numbered SQL migration and its rollback, following the repo conventions.', modelInvocable: true, userInvocable: true },
  { name: 'triage-issue', description: 'Read an upstream issue and propose a task for it.', argumentHint: '[issue-number]', modelInvocable: false, userInvocable: true },
]

// ── Conversations and runs ─────────────────────────────────────────────────

export const CHAT_RUN_ID = 812

export const conversations = [
  { id: 61, userId: 1, workspaceId: WORKSPACE_ID, title: 'Why does the order filter miss refunded orders?', model: 'claude-sonnet-5-5', createdAt: ago(52), updatedAt: ago(18) },
  { id: 58, userId: 1, workspaceId: WORKSPACE_ID, title: 'Plan the zod migration for checkout', model: 'claude-opus-5-5', createdAt: ago(hours(5)), updatedAt: ago(hours(4)) },
  { id: 55, userId: 1, workspaceId: WORKSPACE_ID, title: 'Explain the cursor format', model: 'claude-haiku-5-5', createdAt: ago(days(1)), updatedAt: ago(days(1)) },
]

function run(id, conversationId, promptPreview, status, startedMin, durationMin, usage, extra = {}) {
  return {
    id,
    userId: 1,
    workspaceId: WORKSPACE_ID,
    conversationId,
    promptPreview,
    agentId: 'default',
    model: 'claude-sonnet-5-5',
    status,
    usage,
    createdAt: ago(startedMin),
    updatedAt: ago(startedMin - durationMin),
    startedAt: ago(startedMin),
    completedAt: ['completed', 'failed', 'cancelled'].includes(status) ? ago(startedMin - durationMin) : undefined,
    ...extra,
  }
}

const QUESTION_1 = 'The new status filter on the order history page never shows refunded orders, even with only "Refunded" ticked. Can you find out why?'
const QUESTION_2 = 'Makes sense. Fix it, then give me a short write-up of how the filter works end to end that I can paste into the merge request.'

export const runs = [
  run(CHAT_RUN_ID, 61, QUESTION_2, 'completed', 21, 3, { inputTokens: 48_210, outputTokens: 2_904, cacheReadTokens: 31_000, cacheWriteTokens: 9_800, costUsd: 0.1532 }),
  run(811, 61, QUESTION_1, 'completed', 52, 4, { inputTokens: 36_480, outputTokens: 1_711, cacheReadTokens: 12_400, cacheWriteTokens: 22_100, costUsd: 0.1466 }),
  run(813, undefined, 'Check the filter predicates against the server\'s status enum', 'completed', 50, 1.5, { inputTokens: 9_200, outputTokens: 611, costUsd: 0.0245 }, { parentRunId: 811, agentId: 'review', model: 'claude-haiku-5-5' }),
  run(805, 58, 'Plan the zod migration for the checkout form. Which validators can go first?', 'completed', hours(5), 6, { inputTokens: 91_300, outputTokens: 5_480, cacheReadTokens: 60_200, costUsd: 0.4861 }, { model: 'claude-opus-5-5' }),
  run(806, 58, 'Turn that plan into tasks, one per step of the form.', 'waiting_approval', hours(4) + 10, 2, { inputTokens: 22_840, outputTokens: 1_102, costUsd: 0.1134 }, { model: 'claude-opus-5-5', completedAt: undefined }),
  run(799, 55, 'Explain the cursor format the orders API uses.', 'failed', days(1), 1, { inputTokens: 4_100, outputTokens: 220 }, { model: 'claude-haiku-5-5', error: "The reply reached its budget of $1.50 before it finished." }),
]

// What a tool call and its result look like in a saved turn.
let callSeq = 0
function call(name, args, result, isError = false) {
  const id = `toolu_${String(++callSeq).padStart(4, '0')}`
  return {
    call: { kind: 'tool_call', toolCall: { id, name, arguments: JSON.stringify(args) } },
    result: { kind: 'tool_result', toolResult: { toolCallId: id, name, content: result, isError: isError || undefined } },
    event: { id, type: 'function', name, arguments: JSON.stringify(args) },
    resultEvent: { toolCallId: id, name, content: result, isError: isError || undefined },
  }
}

const numbered = (text, from = 1) => text.split('\n').map((line, i) => `${String(from + i).padStart(4)}  ${line}`).join('\n')

const SEARCH_RESULT = [
  'src/utils/orderFilters.ts:22:export const STATUS_BITS: Record<OrderStatus, number> = {',
  'src/utils/orderFilters.ts:48:    if ((STATUS_BITS[order.status] & mask) === 0) return false',
  'src/components/OrderHistory.vue:12:  const page = await listOrders({ cursor, status: status.value || undefined })',
  'src/api/orders.ts:3:export type OrderStatus = \'pending\' | \'paid\' | \'shipped\' | \'delivered\' | \'refunded\'',
].join('\n')

const TEST_OUTPUT = [
  '> storefront@2.8.0 test',
  '> vitest run src/utils/orderFilters.spec.ts',
  '',
  ' RUN  v3.2.4 /workspace',
  '',
  ' ❯ src/utils/orderFilters.spec.ts (12 tests | 1 failed) 31ms',
  '   × matches > keeps refunded orders when only Refunded is ticked 6ms',
  '     → expected [] to have a length of 3 but got +0',
  '',
  ' Test Files  1 failed (1)',
  '      Tests  1 failed | 11 passed (12)',
  '   Duration  1.12s',
].join('\n')

// The earlier exchange of the conversation: read back from the server, so its
// work shows folded into one line.
const first = {
  search: call('search_files', { pattern: 'STATUS_BITS|OrderStatus', path_filter: 'src/**' }, SEARCH_RESULT),
  readFilters: call('read_file', { path: 'src/utils/orderFilters.ts' }, numbered(FILE_CONTENT['src/utils/orderFilters.ts'])),
  readOrders: call('read_file_lines', { path: 'src/api/orders.ts', start_line: 1, end_line: 24 }, numbered(FILE_CONTENT['src/api/orders.ts'].split('\n').slice(0, 24).join('\n'))),
  test: call('run_command', { command: 'npm test -- src/utils/orderFilters.spec.ts' }, TEST_OUTPUT),
  sub: call('spawn_sub_agent', { agent_id: 'review', prompt: "Check the filter predicates against the server's status enum" }, JSON.stringify({ run_id: 813, status: 'completed', result: 'The server sends refunded as 0x20, not 0x10.' })),
}

const ANSWER_1 = `Found it. The client and the server disagree about the bit for **refunded**.

\`STATUS_BITS\` in \`src/utils/orderFilters.ts\` gives \`refunded\` the value \`0x10\`, but the API has used \`0x20\` since the *partially refunded* status took \`0x10\` in 2.7. With only "Refunded" ticked the mask is \`0x10\`, the server reads that as *partially refunded*, and the list comes back empty.

The failing test \`keeps refunded orders when only Refunded is ticked\` reproduces it. I have not changed anything yet: do you want me to fix it?`

// The reply the chat screen shows being read as the run's events: expanded
// tool rows, then the rich Markdown answer.
const second = {
  list: call('list_files', { path: 'src/utils' }, 'src/utils\n  currency.spec.ts\n  currency.ts\n  orderFilters.spec.ts\n  orderFilters.ts'),
  read1: call('read_file', { path: 'src/components/OrderHistory.vue' }, numbered(FILE_CONTENT['src/components/OrderHistory.vue'])),
  read2: call('read_file_lines', { path: 'src/utils/orderFilters.ts', start_line: 18, end_line: 62 }, numbered(FILE_CONTENT['src/utils/orderFilters.ts'].split('\n').slice(17, 62).join('\n'), 18)),
  read3: call('read_file', { path: 'docs/architecture.md' }, '', false),
  grep: call('search_files', { pattern: '0x10|0x20', path_filter: 'src/**/*.ts' }, 'src/utils/orderFilters.ts:27:  refunded: 0x10,\nsrc/utils/orderFilters.spec.ts:9:const REFUNDED = 0x10'),
  edit: call(
    'edit_file',
    {
      path: 'src/utils/orderFilters.ts',
      old_text: "  delivered: 0x08,\n  refunded: 0x10,\n}",
      new_text: "  delivered: 0x08,\n  partially_refunded: 0x10,\n  refunded: 0x20,\n}",
    },
    'Edited src/utils/orderFilters.ts',
  ),
  cmd: call('run_command', { command: 'npm test -- src/utils/orderFilters.spec.ts' }, [
    '> storefront@2.8.0 test',
    '> vitest run src/utils/orderFilters.spec.ts',
    '',
    ' RUN  v3.2.4 /workspace',
    '',
    ' ✓ src/utils/orderFilters.spec.ts (12 tests) 28ms',
    '',
    ' Test Files  1 passed (1)',
    '      Tests  12 passed (12)',
    '   Duration  1.09s',
  ].join('\n')),
  docs: call('read_devpad_docs', { page: 'pipelines' }, 'Pipelines run a project\'s jobs on its protected branches and on merge requests into them.'),
}
second.read3.result.toolResult.content = 'open /workspace/docs/architecture.md: file is larger than 256 KiB; read a range of lines instead'
second.read3.result.toolResult.isError = true
second.read3.resultEvent.content = second.read3.result.toolResult.content
second.read3.resultEvent.isError = true

export const ANSWER_2 = `# How the order status filter works

The filter is a **bit mask** that travels from the checkboxes to the SQL query. Here is the whole path, and where it breaks.

## The path of a filter

1. \`OrderHistory.vue\` keeps the ticked statuses and calls \`toQuery(filter)\`.
2. \`toQuery\` packs them into one byte, written as hex: \`statuses=0x0C\` for *shipped* and *delivered*.
3. The API reads the byte and turns it into a \`WHERE status IN (…)\` clause.
4. \`matches(filter)\` applies the same mask on the client, so a page already loaded narrows *without* a request.

A mask of \`0xFF\` means "every status" and is left out of the URL altogether.

### Where it goes wrong

The client and the server disagree about one bit:

| Status | Client (\`STATUS_BITS\`) | Server | Agrees |
| --- | ---: | ---: | :---: |
| pending | \`0x01\` | \`0x01\` | yes |
| paid | \`0x02\` | \`0x02\` | yes |
| shipped | \`0x04\` | \`0x04\` | yes |
| delivered | \`0x08\` | \`0x08\` | yes |
| partially refunded | — | \`0x10\` | **no** |
| refunded | \`0x10\` | \`0x20\` | **no** |

> Since 2.7 the server uses \`0x10\` for *partially refunded*. The client was never told, so "Refunded" asks for a status the customer almost never has.

## The fix

Two small changes, both in \`src/utils/orderFilters.ts\`:

- added \`partially_refunded\` to \`OrderStatus\`, with \`0x10\`
- moved \`refunded\` to \`0x20\`
  - the test constant \`REFUNDED = 0x10\` moved with it
  - no migration is needed: the mask is never stored

\`\`\`ts
// src/utils/orderFilters.ts
export const STATUS_BITS: Record<OrderStatus, number> = {
  pending: 0x01,
  paid: 0x02,
  shipped: 0x04,
  delivered: 0x08,
  partially_refunded: 0x10,
  refunded: 0x20,
}

export const matches = (filter: OrderFilter) => (order: Order): boolean => {
  const mask = filter.statuses ?? 0xFF
  if ((STATUS_BITS[order.status] & mask) === 0) return false
  if (filter.from != null && order.placedAt <= filter.from) return false
  return filter.query?.trim() !== '' || order.total >= 0 /* a -> b, b <- a */
}
\`\`\`

For a quick check from the terminal, run \`npm test -- orderFilters\`; the one failing test, *keeps refunded orders when only Refunded is ticked*, now passes, and ~~the old constant~~ is gone.

#### Not in scope

The mobile app has the same table. I left it alone; see [the architecture notes](/docs/projects#the-upstream) for who owns it.

---

Shall I open a merge request for it?`

const text = (t) => ({ kind: 'text', text: t })
const thinking = (t) => ({ kind: 'thinking', thinking: { text: t } })

/** The turns a run was given: the conversation before its own reply. */
export function inputTurnsFor(runId) {
  const firstExchange = [
    { role: 'user', parts: [text(QUESTION_1)] },
    { role: 'assistant', parts: [thinking('The filter is a bit mask. I should compare the bits the client uses with what the API expects.'), first.search.call] },
    { role: 'user', parts: [first.search.result] },
    { role: 'assistant', parts: [first.readFilters.call, first.readOrders.call] },
    { role: 'user', parts: [first.readFilters.result, first.readOrders.result] },
    { role: 'assistant', parts: [first.test.call] },
    { role: 'user', parts: [first.test.result] },
    { role: 'assistant', parts: [first.sub.call] },
    { role: 'user', parts: [first.sub.result] },
    { role: 'assistant', parts: [text(ANSWER_1)] },
  ]
  if (runId === 811) return [{ role: 'user', parts: [text(QUESTION_1)] }]
  if (runId === CHAT_RUN_ID) return [...firstExchange, { role: 'user', parts: [text(QUESTION_2)] }]
  const r = runs.find((x) => x.id === runId)
  return [{ role: 'user', parts: [text(r?.promptPreview ?? '')] }]
}

/** The whole saved conversation, as GET /conversations/{id}/messages gives it. */
export function conversationTurns(id) {
  if (id !== 61) return []
  return [
    ...inputTurnsFor(CHAT_RUN_ID),
    { role: 'assistant', parts: [second.list.call, second.read1.call, second.read2.call] },
    { role: 'user', parts: [second.list.result, second.read1.result, second.read2.result] },
    { role: 'assistant', parts: [text(ANSWER_2)] },
  ]
}

/** A run's events, as the server replays them to a page that opens the run. */
export function runEvents(runId) {
  if (runId !== CHAT_RUN_ID) {
    return [{ runId, sequence: 1, content: runId === 811 ? ANSWER_1 : 'Done.' }, { runId, sequence: 2, done: true }]
  }
  const events = [
    { reasoningContent: 'The fix is two lines, but the write-up should stand on its own in the merge request. I should trace the mask from the checkboxes to the query, show the table of bits side by side, then the change.' },
    {
      plan: [
        { title: 'Trace the filter from the page to the API', status: 'completed' },
        { title: 'Move refunded to 0x20 and add partially_refunded', status: 'completed' },
        { title: 'Run the filter tests', status: 'completed' },
        { title: 'Write it up for the merge request', status: 'in_progress' },
      ],
    },
    { content: "I'll trace the filter from the page to the API first, then make the change." },
    { toolCalls: [second.list.event] },
    { toolResult: second.list.resultEvent },
    { toolCalls: [second.read1.event, second.read2.event, second.read3.event] },
    { toolResult: second.read1.resultEvent },
    { toolResult: second.read2.resultEvent },
    { toolResult: second.read3.resultEvent },
    { toolCalls: [second.grep.event] },
    { toolResult: second.grep.resultEvent },
    { toolCalls: [second.edit.event] },
    { toolResult: second.edit.resultEvent },
    { toolCalls: [second.cmd.event] },
    { toolResult: second.cmd.resultEvent },
    { toolCalls: [second.docs.event] },
    { toolResult: second.docs.resultEvent },
    { content: ANSWER_2 },
    {
      contextSize: {
        approximate: true,
        providerId: 'anthropic',
        model: 'claude-sonnet-5-5',
        nextRequestTokens: 51_114,
        totalTranscriptTokens: 51_114,
        providerFacingTokens: 51_114,
        inputBudgetTokens: 200_000,
        percentageUsed: 25.6,
        warningThresholdPercentage: 80,
        warning: false,
      },
    },
    { usage: runs[0].usage },
    { done: true },
  ]
  return events.map((e, i) => ({ runId, sequence: i + 1, ...e }))
}

// ── Inbox ──────────────────────────────────────────────────────────────────

export const attentionItems = [
  {
    run: { ...runs.find((r) => r.id === 806), inputTurns: undefined },
    approval: {
      id: 'appr-806-1',
      title: 'Create 3 tasks in storefront',
      command: 'Create the tasks "Zod schema for the address step", "Zod schema for the payment step" and "Zod schema for the review step", each starting from main.',
      details: [
        { label: 'Project', value: 'storefront' },
        { label: 'Start', value: 'When you start them' },
        { label: 'Instructions', value: 'Replace validateAddress with an addressSchema. Keep every error message word for word; support quotes them in macros.', text: true },
      ],
    },
  },
  {
    run: {
      id: 904,
      userId: 1,
      workspaceId: 21,
      conversationId: 204,
      promptPreview: 'Migrate checkout form validation to zod schemas',
      agentId: 'default',
      model: 'claude-sonnet-5-5',
      status: 'waiting_user',
      createdAt: ago(hours(2)),
      updatedAt: ago(8),
      startedAt: ago(hours(2)),
    },
    question: {
      id: 'q-904-1',
      title: 'Postcode validation',
      questions: [
        {
          id: 'postcode',
          prompt: 'The old validator accepts UK postcodes without a space ("SW1A1AA"). The zod schema I wrote requires one. Which should it be?',
          type: 'single_choice',
          options: [
            { value: 'accept', label: 'Accept both, and store it with the space' },
            { value: 'strict', label: 'Require the space, as the new schema does' },
          ],
          allowCustom: true,
          placeholder: 'Or say what it should do',
        },
      ],
    },
  },
]

// ── Usage ──────────────────────────────────────────────────────────────────

// A small deterministic generator, so the chart is the same on every run.
function rng(seed) {
  let s = seed >>> 0
  return () => {
    s = (Math.imul(s, 1664525) + 1013904223) >>> 0
    return s / 2 ** 32
  }
}

const USAGE_PROJECTS = [
  { id: 1, name: 'storefront', deleted: false, weight: 1 },
  { id: 2, name: 'ledger-api', deleted: false, weight: 0.45 },
  { id: 3, name: 'design-tokens', deleted: false, weight: 0.12 },
  { id: 9, name: 'pricing-experiments', deleted: true, weight: 0.08 },
  { id: 0, name: '', deleted: false, weight: 0.05 },
]

const USAGE_MODELS = [
  { id: 'claude-sonnet-5-5', name: 'Claude Sonnet 5.5', weight: 1, in: 2, out: 10 },
  { id: 'claude-opus-5-5', name: 'Claude Opus 5.5', weight: 0.5, in: 4, out: 20 },
  { id: 'gpt-6.2-sol', name: 'GPT-6.2 Sol', weight: 0.3, in: 2, out: 10 },
  { id: 'claude-haiku-5-5', name: 'Claude Haiku 5.5', weight: 0.6, in: 0.1, out: 0.5 },
  { id: 'minimax-m4', name: 'MiniMax M4', weight: 0.1, in: 0, out: 0 },
]

function periodStarts(period, from, to) {
  const out = []
  const d = new Date(`${from}T00:00:00Z`)
  const end = new Date(`${to}T00:00:00Z`)
  if (period === 'week') d.setUTCDate(d.getUTCDate() - ((d.getUTCDay() + 6) % 7))
  if (period === 'month') d.setUTCDate(1)
  while (d <= end && out.length < 400) {
    out.push(d.toISOString().slice(0, 10))
    if (period === 'day') d.setUTCDate(d.getUTCDate() + 1)
    else if (period === 'week') d.setUTCDate(d.getUTCDate() + 7)
    else d.setUTCMonth(d.getUTCMonth() + 1)
  }
  return out
}

export function usageReport({ period = 'day', from, to }) {
  const today = NOW.toISOString().slice(0, 10)
  from ||= new Date(NOW.getTime() - 29 * 86_400_000).toISOString().slice(0, 10)
  to ||= today
  const periods = periodStarts(period, from, to)
  const scale = period === 'day' ? 1 : period === 'week' ? 6 : 24
  const rows = []
  for (const p of periods) {
    const dayRand = rng(Number(p.replaceAll('-', '')))
    const weekday = new Date(`${p}T00:00:00Z`).getUTCDay()
    const quiet = period === 'day' && (weekday === 0 || weekday === 6) ? 0.15 : 1
    const busy = 0.4 + dayRand() * 1.2
    for (const project of USAGE_PROJECTS) {
      for (const m of USAGE_MODELS) {
        if (dayRand() > 0.35 + project.weight * 0.6) continue
        const requests = Math.max(1, Math.round(busy * quiet * scale * project.weight * m.weight * (20 + dayRand() * 60)))
        const inputTokens = Math.round(requests * (9_000 + dayRand() * 14_000))
        const outputTokens = Math.round(requests * (350 + dayRand() * 900))
        const cacheReadTokens = Math.round(inputTokens * (0.4 + dayRand() * 0.4))
        const cacheWriteTokens = Math.round(inputTokens * 0.12)
        const priced = m.in > 0
        rows.push({
          period: p,
          projectId: project.id,
          model: m.id,
          requests,
          unpricedRequests: priced ? 0 : requests,
          inputTokens,
          outputTokens,
          cacheReadTokens,
          cacheWriteTokens,
          costUsd: priced ? Number((((inputTokens - cacheReadTokens) * m.in + cacheReadTokens * m.in * 0.05 + outputTokens * m.out) / 1e6).toFixed(4)) : 0,
        })
      }
    }
  }
  return {
    period,
    periods,
    projects: USAGE_PROJECTS.map(({ weight: _w, ...p }) => p),
    models: USAGE_MODELS.map(({ id, name }) => ({ id, name })),
    rows,
  }
}
