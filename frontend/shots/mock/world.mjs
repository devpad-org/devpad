// The mock world: one user, four projects, and everything in project 1
// ("storefront") that the app's screens read. Every time is relative to NOW,
// which shots.mjs also freezes in the browser, so "5m ago" labels are the same
// on every run.

export const NOW = new Date('2026-12-13T14:32:00Z')

/** An ISO time `minutes` before NOW. */
export const ago = (minutes) => new Date(NOW.getTime() - minutes * 60_000).toISOString()
export const hours = (n) => n * 60
export const days = (n) => n * 1440

/** A stable fake 40-hex sha from a seed string. */
export function sha(seed) {
  let h1 = 0x811c9dc5
  let out = ''
  for (let round = 0; out.length < 40; round++) {
    for (const ch of seed + ':' + round) {
      h1 ^= ch.charCodeAt(0)
      h1 = Math.imul(h1, 0x01000193) >>> 0
    }
    out += h1.toString(16).padStart(8, '0')
  }
  return out.slice(0, 40)
}

// ── Users ──────────────────────────────────────────────────────────────────

export const user = { id: 1, username: 'ada', email: 'ada@northwind.example', isAdmin: true, totpEnabled: true }

export const adminUsers = [
  { id: 1, username: 'ada', email: 'ada@northwind.example', isAdmin: true, createdAt: ago(days(212)), updatedAt: ago(days(3)) },
  { id: 2, username: 'tomasz.k', email: 'tomasz@northwind.example', isAdmin: true, createdAt: ago(days(190)), updatedAt: ago(days(41)) },
  { id: 3, username: 'priya', email: 'priya.raman@northwind.example', isAdmin: false, createdAt: ago(days(143)), updatedAt: ago(days(143)) },
  { id: 4, username: 'jonas-lindqvist', email: 'jonas.lindqvist@northwind.example', isAdmin: false, createdAt: ago(days(88)), updatedAt: ago(days(12)) },
  { id: 5, username: 'mei', email: 'mei.tanaka@contractors.northwind.example', isAdmin: false, createdAt: ago(days(21)), updatedAt: ago(days(21)) },
]

export const adminInvites = [
  { id: 7, isAdmin: false, invitedBy: 'ada', expiresAt: ago(-days(5)), createdAt: ago(days(2)), expired: false },
  { id: 6, isAdmin: true, invitedBy: 'tomasz.k', expiresAt: ago(-days(1)), createdAt: ago(days(6)), expired: false },
  { id: 4, isAdmin: false, invitedBy: 'ada', expiresAt: ago(days(9)), createdAt: ago(days(16)), expired: true },
]

const GiB = 1024 ** 3
export const adminWorkspaces = [
  { id: 11, userId: 1, name: 'storefront', description: "Project workspace for storefront", status: 'running', memoryLimit: 8 * GiB, nanoCpus: 4e9, createdAt: ago(days(60)), updatedAt: ago(hours(3)) },
  { id: 21, userId: 1, name: 'storefront-task-104', description: 'Sandbox for task #104', status: 'running', memoryLimit: 4 * GiB, nanoCpus: 2e9, createdAt: ago(hours(2)), updatedAt: ago(8) },
  { id: 23, userId: 1, name: 'storefront-review-3', description: 'Review sandbox for merge request !3', status: 'running', memoryLimit: 4 * GiB, nanoCpus: 2e9, createdAt: ago(40), updatedAt: ago(6) },
  { id: 12, userId: 1, name: 'ledger-api', description: 'Project workspace for ledger-api', status: 'stopped', memoryLimit: 4 * GiB, nanoCpus: 2e9, createdAt: ago(days(48)), updatedAt: ago(days(2)) },
  { id: 31, userId: 2, name: 'infra-scripts', description: 'Terraform modules and deploy scripts', status: 'running', memoryLimit: 2 * GiB, nanoCpus: 1e9, createdAt: ago(days(120)), updatedAt: ago(hours(20)) },
  { id: 32, userId: 3, name: 'design-tokens', description: 'Project workspace for design-tokens', status: 'stopped', memoryLimit: 0, nanoCpus: 0, createdAt: ago(days(75)), updatedAt: ago(days(9)) },
  { id: 33, userId: 4, name: 'mobile-app', description: 'React Native client', status: 'creating', memoryLimit: 6 * GiB, nanoCpus: 3e9, createdAt: ago(2), updatedAt: ago(2) },
]

// ── Projects ───────────────────────────────────────────────────────────────

const PIPELINE_YML = `# Runs on main, and on merge requests into it.
jobs:
  lint:
    run: npm ci && npm run lint
    timeout: 5m
  typecheck:
    run: npm ci && npx vue-tsc --noEmit
    timeout: 5m
  test:
    run: |
      npm ci
      npm test -- --reporter=dot
    timeout: 10m
    services: [postgres]
  build:
    run: npm ci && npm run build
    timeout: 10m
`

const SETUP_SCRIPT = `#!/usr/bin/env bash
set -euo pipefail

npm ci
npx playwright install --with-deps chromium
npm run db:migrate
npm run db:seed -- --orders 250
`

const ENVIRONMENT = `RUN apt-get update && apt-get install -y --no-install-recommends \\
      postgresql-client jq \\
    && rm -rf /var/lib/apt/lists/*

ENV NODE_VERSION=22.11.0
RUN curl -fsSL https://nodejs.org/dist/v$NODE_VERSION/node-v$NODE_VERSION-linux-x64.tar.xz \\
    | tar -xJ -C /usr/local --strip-components=1

RUN npm install -g npm@10 pnpm@9
`

function project(id, name, description, extra = {}) {
  return {
    id,
    name,
    description,
    defaultBranch: 'main',
    protectedBranches: ['main'],
    autoMergeBranches: [],
    pipelineBranches: [],
    pipelineConfig: '',
    upstreamUrl: `git@github.com:northwind/${name}.git`,
    forkPath: '',
    landsThroughPullRequests: false,
    setupScript: '',
    environment: '',
    maxSandboxes: 3,
    autoReview: true,
    status: 'ready',
    error: '',
    createdAt: ago(days(60)),
    updatedAt: ago(hours(5)),
    ...extra,
  }
}

export const projects = [
  project(1, 'storefront', 'Customer-facing shop: Vue 3 and TypeScript, with a small Go seeding tool. Orders, cart and checkout live here.', {
    protectedBranches: ['main', 'release'],
    autoMergeBranches: [],
    pipelineBranches: ['main'],
    pipelineConfig: '',
    setupScript: SETUP_SCRIPT,
    environment: ENVIRONMENT,
    maxSandboxes: 4,
  }),
  project(2, 'ledger-api', 'Double-entry billing service in Go. Invoices, payouts and the nightly reconciliation job.', {
    createdAt: ago(days(48)),
    updatedAt: ago(days(2)),
    pipelineBranches: ['main'],
    autoMergeBranches: ['main'],
  }),
  project(3, 'design-tokens', 'Shared colour, type and spacing tokens, published to npm for every Northwind front end.', {
    createdAt: ago(days(75)),
    updatedAt: ago(days(9)),
    upstreamUrl: 'git@gitlab.com:northwind/design/tokens.git',
    landsThroughPullRequests: true,
    forkPath: 'ada/tokens',
  }),
  project(4, 'ops-runbooks', 'On-call runbooks and incident templates.', {
    createdAt: ago(days(12)),
    updatedAt: ago(days(12)),
    upstreamUrl: '',
    autoReview: false,
  }),
]

export const projectOverview = {
  projects: [
    { projectId: 1, runningAgents: 2, activeTasks: 5, openMergeRequests: 3, awaitingReview: 1, lastActivityAt: ago(4) },
    { projectId: 2, runningAgents: 0, activeTasks: 1, openMergeRequests: 1, awaitingReview: 0, lastActivityAt: ago(days(2)) },
    { projectId: 3, runningAgents: 0, activeTasks: 0, openMergeRequests: 0, awaitingReview: 0, lastActivityAt: ago(days(9)) },
    { projectId: 4, runningAgents: 0, activeTasks: 0, openMergeRequests: 0, awaitingReview: 0, lastActivityAt: ago(days(12)) },
  ],
  workspaces: [
    { workspaceId: 11, projectId: 1, kind: 'interactive', status: 'running', taskId: 0, mergeRequestId: 0 },
    { workspaceId: 21, projectId: 1, kind: 'task', status: 'running', taskId: 104, mergeRequestId: 0 },
    { workspaceId: 23, projectId: 1, kind: 'review', status: 'running', taskId: 0, mergeRequestId: 3 },
    { workspaceId: 12, projectId: 2, kind: 'interactive', status: 'stopped', taskId: 0, mergeRequestId: 0 },
    { workspaceId: 32, projectId: 3, kind: 'interactive', status: 'stopped', taskId: 0, mergeRequestId: 0 },
  ],
}

// ── Workspaces ─────────────────────────────────────────────────────────────

export const WORKSPACE_ID = 11

export function workspace(status = 'running') {
  return {
    id: WORKSPACE_ID,
    name: 'storefront',
    description: 'Project workspace for storefront',
    status,
    containerId: status === 'running' ? '5d1f0c7a9b3e' : '',
    defaultAgentId: 'default',
    projectId: 1,
    kind: 'interactive',
    branch: '',
    createdAt: ago(days(60)),
    updatedAt: ago(hours(3)),
  }
}

// Workspaces from before projects, which the launcher offers to convert.
export const standaloneWorkspaces = [
  {
    id: 41,
    name: 'old-prototype',
    description: 'Checkout prototype from the spring hack week',
    status: 'stopped',
    containerId: '',
    defaultAgentId: 'default',
    createdAt: ago(days(230)),
    updatedAt: ago(days(97)),
  },
]

export const sandboxes = [
  { id: 21, name: 'storefront-task-104', status: 'running', kind: 'task', branch: 'task/104-zod-checkout-validation', projectId: 1, createdAt: ago(hours(2)), updatedAt: ago(8) },
  { id: 23, name: 'storefront-review-3', status: 'running', kind: 'review', branch: 'review/3-search-keyboard-nav', projectId: 1, createdAt: ago(40), updatedAt: ago(6) },
  { id: 22, name: 'storefront-task-105', status: 'stopped', kind: 'task', branch: 'task/105-cache-product-search', projectId: 1, createdAt: ago(days(1)), updatedAt: ago(hours(6)) },
  { id: 24, name: 'storefront-task-103', status: 'stopped', kind: 'task', branch: 'task/103-paginate-order-history', projectId: 1, createdAt: ago(days(2)), updatedAt: ago(hours(20)) },
]

export const workspaceInfo = {
  agentVersion: '0.42.1',
  expectedAgentVersion: '0.42.1',
  stats: {
    cpuPercent: 37.4,
    memoryUsage: 2.31 * GiB,
    memoryLimit: 8 * GiB,
    memoryPercent: 28.9,
    networkRx: 184_320_113,
    networkTx: 22_518_440,
    blockRead: 912_441_344,
    blockWrite: 1_310_720_000,
    pids: 64,
  },
}

export const processes = [
  { pid: 1, ppid: 0, user: 'root', state: 'S', command: '/usr/local/bin/devpad-agent --listen :9100', memoryBytes: 41_320_448, cpuTimeSeconds: 312, killable: false },
  { pid: 212, ppid: 1, user: 'devpad', state: 'S', command: '/bin/bash --login', memoryBytes: 5_873_664, cpuTimeSeconds: 2, killable: true },
  { pid: 344, ppid: 212, user: 'devpad', state: 'S', command: 'npm run dev', memoryBytes: 71_892_992, cpuTimeSeconds: 14, killable: true },
  { pid: 361, ppid: 344, user: 'devpad', state: 'R', command: 'node /workspace/node_modules/.bin/vite --host 0.0.0.0 --port 5173', memoryBytes: 412_581_888, cpuTimeSeconds: 948, killable: true },
  { pid: 402, ppid: 361, user: 'devpad', state: 'S', command: '/workspace/node_modules/@esbuild/linux-x64/bin/esbuild --service=0.24.0 --ping', memoryBytes: 38_797_312, cpuTimeSeconds: 61, killable: true },
  { pid: 517, ppid: 1, user: 'devpad', state: 'S', command: 'node /workspace/node_modules/typescript/lib/tsserver.js --useInferredProjectPerProjectRoot', memoryBytes: 688_914_432, cpuTimeSeconds: 1290, killable: true },
  { pid: 640, ppid: 212, user: 'devpad', state: 'S', command: 'npm test -- --watch', memoryBytes: 64_552_960, cpuTimeSeconds: 9, killable: true },
  { pid: 655, ppid: 640, user: 'devpad', state: 'S', command: 'node /workspace/node_modules/vitest/vitest.mjs --watch', memoryBytes: 301_465_600, cpuTimeSeconds: 233, killable: true },
  { pid: 702, ppid: 1, user: 'devpad', state: 'Z', command: '[git] <defunct>', memoryBytes: 0, cpuTimeSeconds: 0, killable: true },
]

// ── Services ───────────────────────────────────────────────────────────────

export const serviceCatalog = [
  { type: 'postgres' },
  { type: 'mysql' },
  { type: 'mariadb' },
  { type: 'redis' },
  { type: 'valkey' },
  { type: 'mongodb', license: { name: 'Server Side Public License', url: 'https://www.mongodb.com/legal/licensing/server-side-public-license', notes: ['Running it for your own development is within its terms.'] } },
  { type: 'elasticsearch', unavailable: 'vm.max_map_count on this Docker host is too low' },
]

export const workspaceServices = [
  {
    id: 1,
    workspaceId: WORKSPACE_ID,
    serviceType: 'postgres',
    status: 'running',
    host: 'postgres-ws11',
    connection: { label: 'Connection URL', value: 'postgres://devpad:mock-postgres-password@postgres-ws11:5432/devpad?sslmode=disable' },
    credentials: [
      { label: 'User', value: 'devpad' },
      { label: 'Password', value: 'mock-postgres-password' },
      { label: 'Database', value: 'devpad' },
    ],
    config: { image: 'postgres:17-alpine', port: 5432, defaultUser: 'devpad', defaultPass: '', defaultDb: 'devpad' },
    createdAt: ago(days(58)),
    updatedAt: ago(hours(3)),
  },
  {
    id: 2,
    workspaceId: WORKSPACE_ID,
    serviceType: 'redis',
    status: 'stopped',
    host: 'redis-ws11',
    connection: { label: 'Connection URL', value: 'redis://:mock-redis-password@redis-ws11:6379/0' },
    credentials: [{ label: 'Password', value: 'mock-redis-password' }],
    config: { image: 'redis:7-alpine', port: 6379, defaultUser: '', defaultPass: '', defaultDb: '' },
    createdAt: ago(days(20)),
    updatedAt: ago(days(4)),
  },
]

export const projectServices = [
  { serviceType: 'postgres', createdAt: ago(days(58)) },
]

// ── Project page cards ─────────────────────────────────────────────────────

export const projectEnvironment = {
  build: {
    status: 'succeeded',
    log: [
      'Step 1/4 : FROM devpad-workspace:latest',
      ' ---> 8c1f4f0a52be',
      'Step 2/4 : RUN apt-get update && apt-get install -y --no-install-recommends postgresql-client jq',
      ' ---> Using cache',
      'Step 3/4 : RUN curl -fsSL https://nodejs.org/dist/v22.11.0/node-v22.11.0-linux-x64.tar.xz | tar -xJ -C /usr/local --strip-components=1',
      ' ---> Running in 4be0a9c1d2f7',
      ' ---> 0f3a6d1e77c2',
      'Step 4/4 : RUN npm install -g npm@10 pnpm@9',
      'added 1 package in 2s',
      'Successfully built 3b9d2e41c0aa',
      'Successfully tagged devpad-project-1:9f2c7ab1',
    ].join('\n'),
    error: '',
    startedAt: ago(days(6) + 3),
    finishedAt: ago(days(6)),
  },
  custom: true,
  current: true,
  workspaceStale: false,
}

export const workspaceSetup = {
  script: SETUP_SCRIPT,
  status: 'succeeded',
  exitCode: 0,
  output: [
    'added 612 packages, and audited 613 packages in 21s',
    '',
    '148 packages are looking for funding',
    '  run `npm fund` for details',
    '',
    'found 0 vulnerabilities',
    'Downloading Chromium 131.0.6778.33 (playwright build v1148)',
    '  164.9 MiB [====================] 100% 0.0s',
    '> storefront@2.8.0 db:migrate',
    'Applied 0007_order_filters.sql',
    'Applied 0008_delivery_estimates.sql',
    '> storefront@2.8.0 db:seed',
    'Seeded 250 orders for 40 customers in 1.8s',
  ].join('\n'),
  error: '',
  startedAt: ago(days(6) - 2),
  finishedAt: ago(days(6) - 4),
}

export const upstreamStatus = {
  fetchedAt: ago(11),
  syncing: false,
  branches: [
    { branch: 'main', sha: sha('main-tip'), upstreamSha: sha('main-up'), ahead: 2, behind: 0 },
    { branch: 'release', sha: sha('release-tip'), upstreamSha: sha('release-tip'), ahead: 0, behind: 0 },
  ],
}

export const projectForge = {
  status: 'ok',
  host: 'github.com',
  label: 'GitHub',
  path: 'northwind/storefront',
  login: 'ada-nw',
  repo: {
    path: 'northwind/storefront',
    url: 'https://github.com/northwind/storefront',
    defaultBranch: 'main',
    visibility: 'private',
    fork: false,
    access: 'write',
  },
}

export const forgeAccounts = [
  {
    host: 'github.com',
    label: 'GitHub',
    kind: 'github',
    connected: true,
    login: 'ada-nw',
    profileUrl: 'https://github.com/ada-nw',
    scopes: ['repo', 'read:org', 'workflow'],
    expiresAt: ago(-days(47)),
    checkedAt: ago(hours(2)),
  },
  { host: 'gitlab.com', label: 'GitLab', kind: 'gitlab', connected: false, scopes: null },
]

export const forgeIssues = [
  { number: 482, title: 'Search suggestions cannot be reached with the keyboard', author: 'kestrel-dev', labels: ['accessibility', 'bug', 'search'], comments: 7, updated: hours(3), created: days(9) },
  { number: 479, title: 'Order history times out for customers with more than 2,000 orders', author: 'priya-raman', labels: ['bug', 'performance'], comments: 12, updated: hours(20), created: days(11) },
  { number: 476, title: 'Prices show "NaN" for products without a regional price list', author: 'tomasz-k', labels: ['bug', 'i18n'], comments: 3, updated: days(1), created: days(13) },
  { number: 471, title: 'Add Apple Pay to the checkout', author: 'm-okafor', labels: ['enhancement', 'checkout'], comments: 21, updated: days(2), created: days(30) },
  { number: 468, title: 'Cart drawer traps focus after closing with Escape', author: 'kestrel-dev', labels: ['accessibility'], comments: 2, updated: days(2), created: days(15) },
  { number: 460, title: 'Docs: explain how regional price lists are resolved, with a worked example for a customer who changes country mid-session', author: 'jonas-lindqvist', labels: ['documentation', 'good first issue'], comments: 0, updated: days(4), created: days(18) },
  { number: 455, title: 'Webhook retries hammer the payment provider during an outage', author: 'priya-raman', labels: ['bug', 'payments', 'priority: high'], comments: 9, updated: days(5), created: days(22) },
  { number: 441, title: 'Support gift cards as a payment method', author: 'm-okafor', labels: ['enhancement'], comments: 14, updated: days(8), created: days(41) },
  { number: 437, title: 'Flaky test: cart.spec.ts › restores the cart after sign-in', author: 'tomasz-k', labels: ['testing', 'flaky'], comments: 5, updated: days(9), created: days(44) },
].map((i) => ({
  number: i.number,
  title: i.title,
  url: `https://github.com/northwind/storefront/issues/${i.number}`,
  state: 'open',
  author: i.author,
  authorUrl: `https://github.com/${i.author}`,
  labels: i.labels,
  comments: i.comments,
  createdAt: ago(i.created),
  updatedAt: ago(i.updated),
}))

// ── Tasks ──────────────────────────────────────────────────────────────────

const noRounds = { count: 0, limit: 3, held: '' }

function task(id, title, status, extra = {}) {
  return {
    id,
    projectId: 1,
    title,
    body: '',
    status,
    branch: '',
    workspaceId: 0,
    conversationId: 0,
    runId: 0,
    agentId: 'task',
    model: 'claude-sonnet-5-5',
    effort: 'medium',
    pendingMessage: '',
    headSha: '',
    baseBranch: '',
    handedOff: false,
    budgetUsd: 5,
    costUsd: 0,
    blockedBy: [],
    blocks: [],
    related: [],
    blocked: false,
    startWhenUnblocked: false,
    error: '',
    pipelineRounds: noRounds,
    issue: null,
    createdAt: ago(days(3)),
    updatedAt: ago(hours(4)),
    ...extra,
  }
}

const TASK_103_BODY = `The order history page loads every order a customer has ever placed in one request. For our largest accounts that is several thousand rows, and the endpoint times out (see upstream issue #479).

## What to change

1. \`GET /api/orders\` takes \`cursor\` and \`limit\` (default **25**, at most 100) and answers with \`nextCursor\`.
2. \`OrderHistory.vue\` loads the first page, then more as the user scrolls.
3. Keep the existing \`status\` filter working with pagination.

## Notes

- Cursors are opaque: encode \`(placedAt, id)\`, never an offset, so new orders don't shift pages.
- The \`usePagination\` composable in \`src/composables\` already does most of the client side.
- Don't change the response for callers that pass no \`limit\`; the mobile app still relies on it until *2.9*.

\`\`\`ts
interface OrderPage {
  orders: Order[]
  nextCursor: string | null
}
\`\`\`

> The API team asked that \`limit\` above 100 is a 400, not silently clamped.
`

export const tasks = [
  task(104, 'Migrate checkout form validation to zod schemas', 'in_progress', {
    body: 'Replace the hand-written validators in `src/components/checkout/validation.ts` with zod schemas, one per step of the form. Error messages must stay word for word: support has macros that quote them.\n\nKeep `validateAddress` exported until #108 removes its last callers.',
    branch: 'task/104-zod-checkout-validation',
    workspaceId: 21,
    conversationId: 204,
    runId: 904,
    headSha: sha('t104'),
    costUsd: 1.37,
    blocks: [108],
    createdAt: ago(hours(3)),
    updatedAt: ago(8),
  }),
  task(103, 'Paginate the order history endpoint', 'in_review', {
    body: TASK_103_BODY,
    branch: 'task/103-paginate-order-history',
    workspaceId: 24,
    conversationId: 203,
    runId: 903,
    headSha: sha('mr1-head'),
    budgetUsd: 8,
    costUsd: 3.84,
    related: [105],
    issue: {
      host: 'github.com',
      repo: 'northwind/storefront',
      number: 479,
      url: 'https://github.com/northwind/storefront/issues/479',
      title: 'Order history times out for customers with more than 2,000 orders',
    },
    createdAt: ago(days(2)),
    updatedAt: ago(hours(1) + 12),
  }),
  task(111, 'Keyboard navigation for the search suggestions', 'in_review', {
    body: 'Arrow keys move through the suggestions, Enter opens the highlighted one, Escape closes the list and returns focus to the field. Follow the ARIA combobox pattern.',
    branch: 'task/111-search-keyboard-nav',
    workspaceId: 0,
    headSha: sha('mr3-head'),
    costUsd: 2.11,
    issue: {
      host: 'github.com',
      repo: 'northwind/storefront',
      number: 482,
      url: 'https://github.com/northwind/storefront/issues/482',
      title: 'Search suggestions cannot be reached with the keyboard',
    },
    createdAt: ago(hours(9)),
    updatedAt: ago(40),
  }),
  task(105, 'Cache product search results per query', 'changes_requested', {
    body: 'Search hits the catalogue service on every keystroke. Cache results for 60 seconds, keyed by the normalised query and the region.',
    branch: 'task/105-cache-product-search',
    workspaceId: 22,
    headSha: sha('mr2-head'),
    costUsd: 4.62,
    budgetUsd: 5,
    related: [103],
    pipelineRounds: { count: 2, limit: 3, held: '' },
    createdAt: ago(days(1) + hours(4)),
    updatedAt: ago(hours(6)),
  }),
  task(107, 'Add retry with backoff to the payment webhook handler', 'queued', {
    body: 'Retries currently fire immediately, five times. Use exponential backoff with jitter, capped at 5 minutes, and stop on a 4xx.',
    model: 'claude-opus-5-5',
    effort: 'high',
    budgetUsd: 10,
    createdAt: ago(hours(1)),
    updatedAt: ago(22),
  }),
  task(108, 'Remove the legacy validation helpers', 'todo', {
    body: 'Once the zod migration has merged, delete `validateAddress`, `validateCard` and their tests.',
    blockedBy: [104],
    blocked: true,
    startWhenUnblocked: true,
    createdAt: ago(hours(3)),
    updatedAt: ago(hours(3)),
  }),
  task(106, 'Show estimated delivery date on the product page', 'todo', {
    body: 'Use the carrier estimates the checkout already fetches. Show a range ("Arrives 16–18 December") under the price.',
    createdAt: ago(days(1)),
    updatedAt: ago(days(1)),
  }),
  task(112, 'Write an onboarding guide for the checkout module', 'todo', {
    body: '',
    model: 'gpt-6.2-sol',
    effort: '',
    createdAt: ago(hours(30)),
    updatedAt: ago(hours(30)),
  }),
  task(109, 'Upgrade Vite to 8 and fix the build warnings', 'failed', {
    body: 'Move to Vite 8 and the Rolldown bundler. Fix the deprecation warnings rather than silencing them.',
    branch: 'task/109-vite-8',
    headSha: sha('t109'),
    budgetUsd: 3,
    costUsd: 3.0,
    error: 'The task reached its budget of $3.00 before its agent finished.',
    createdAt: ago(days(4)),
    updatedAt: ago(days(3)),
  }),
  task(102, 'Fix cart badge count after removing the last item', 'merged', {
    body: 'The badge keeps showing "1" after the last item is removed, until the page reloads.',
    branch: 'task/102-cart-badge-count',
    headSha: sha('t102'),
    costUsd: 0.42,
    createdAt: ago(days(6)),
    updatedAt: ago(days(5)),
  }),
  task(101, 'Add currency formatting helper for multi-region prices', 'merged', {
    body: 'One helper, `formatPrice(amount, currency, locale)`, used everywhere a price is shown.',
    branch: 'task/101-currency-format',
    headSha: sha('t101'),
    costUsd: 1.08,
    createdAt: ago(days(9)),
    updatedAt: ago(days(8)),
  }),
  task(110, 'Experiment: server-side render the landing page', 'cancelled', {
    body: 'Spike only. Measure LCP with and without SSR on the landing page.',
    branch: 'task/110-ssr-landing',
    costUsd: 0.91,
    createdAt: ago(days(7)),
    updatedAt: ago(days(6)),
  }),
]

export const taskComments = {
  103: [
    {
      id: 1,
      taskId: 103,
      author: 'user',
      body: 'The mobile app still calls this without `limit`. Whatever you do, **don\'t** change what it gets back.',
      revisions: 1,
      createdAt: ago(days(2) - 20),
      updatedAt: ago(days(2) - 20),
    },
    {
      id: 2,
      taskId: 103,
      author: 'task_agent',
      body: 'Understood. Requests without `limit` keep the old response: the full list, no `nextCursor`. I added a test that pins it (`orders.spec.ts › keeps the unpaginated response`).\n\nTwo things I noticed on the way:\n\n- `usePagination` assumed numeric offsets; I made it generic over the cursor type.\n- The `status` filter was applied *after* the query. It is now part of it, so a page is always full.',
      revisions: 2,
      createdAt: ago(days(1) + hours(5)),
      updatedAt: ago(days(1) + hours(4)),
    },
    {
      id: 3,
      taskId: 103,
      author: 'assistant',
      body: 'For reference, the cursor format is documented in `docs/architecture.md#cursors`.',
      revisions: 1,
      createdAt: ago(hours(20)),
      updatedAt: ago(hours(20)),
    },
  ],
}

// ── Merge requests ─────────────────────────────────────────────────────────

const MR1_DESCRIPTION = `Order history loaded every order in one request, which timed out for large accounts. This adds cursor pagination to \`GET /api/orders\` and loads pages as the user scrolls.

## What changed

- **API client** — \`listOrders\` takes \`{ cursor, limit, status }\` and returns an \`OrderPage\`.
- **\`usePagination\`** — generic over the cursor type, with \`loadMore()\`, \`reset()\` and an \`exhausted\` flag.
- **\`OrderHistory.vue\`** — an \`IntersectionObserver\` sentinel asks for the next page; the status filter resets the list.

Callers that pass no \`limit\` get the old, unpaginated response, so the mobile app is unaffected.

## How I tested it

1. \`npm test\` — 214 passed, 9 of them new.
2. Seeded 2,500 orders for one customer and scrolled to the end: 100 requests of 25, each under 40 ms.

| Orders | Before | After (first page) |
| ---: | ---: | ---: |
| 250 | 310 ms | 31 ms |
| 2,500 | 4.8 s | 34 ms |
| 25,000 | *timeout* | 37 ms |

Closes northwind/storefront#479.
`

const basePr = null

function mergeRequest(id, taskId, title, sourceBranch, extra = {}) {
  return {
    id,
    projectId: 1,
    taskId,
    openedBy: 'task_agent',
    title,
    description: '',
    sourceBranch,
    targetBranch: 'main',
    status: 'open',
    headSha: sha(`mr${id}-head`),
    baseSha: sha('main-tip'),
    mergeSha: '',
    mergedAt: null,
    mergedBy: '',
    pipelineOverride: null,
    reviewAwaitsPipeline: false,
    lookClosely: { reasons: [] },
    createdAt: ago(days(1)),
    updatedAt: ago(hours(2)),
    agentReviewing: false,
    pullRequest: basePr,
    ...extra,
  }
}

export const mergeRequests = [
  mergeRequest(3, 111, 'Keyboard navigation for the search suggestions', 'task/111-search-keyboard-nav', {
    description: 'Implements the ARIA combobox pattern for the search field.',
    createdAt: ago(45),
    updatedAt: ago(40),
    agentReviewing: true,
    reviewAwaitsPipeline: false,
  }),
  mergeRequest(1, 103, 'Paginate the order history endpoint', 'task/103-paginate-order-history', {
    description: MR1_DESCRIPTION,
    createdAt: ago(days(1) + hours(4)),
    updatedAt: ago(hours(1) + 12),
    lookClosely: { reasons: [{ reason: 'checks', files: 1 }] },
  }),
  mergeRequest(2, 105, 'Cache product search results per query', 'task/105-cache-product-search', {
    description: 'Adds a 60 second LRU cache in front of the catalogue search call.',
    createdAt: ago(days(1)),
    updatedAt: ago(hours(6)),
  }),
  mergeRequest(6, 0, 'Bump eslint and enable the import-order rule', 'chore/eslint-import-order', {
    openedBy: 'user',
    description: 'Housekeeping before the zod migration lands.',
    status: 'merged',
    mergeSha: sha('merge-6'),
    mergedAt: ago(days(3)),
    mergedBy: 'user',
    createdAt: ago(days(4)),
    updatedAt: ago(days(3)),
  }),
  mergeRequest(5, 102, 'Fix cart badge count after removing the last item', 'task/102-cart-badge-count', {
    status: 'merged',
    mergeSha: sha('merge-5'),
    mergedAt: ago(days(5)),
    mergedBy: 'auto',
    createdAt: ago(days(6)),
    updatedAt: ago(days(5)),
  }),
  mergeRequest(4, 101, 'Add currency formatting helper for multi-region prices', 'task/101-currency-format', {
    status: 'merged',
    mergeSha: sha('merge-4'),
    mergedAt: ago(days(8)),
    mergedBy: 'user',
    createdAt: ago(days(9)),
    updatedAt: ago(days(8)),
  }),
  mergeRequest(7, 0, 'Try a virtualised product grid', 'spike/virtual-grid', {
    openedBy: 'assistant',
    description: 'Spike. Not for merging as it is.',
    status: 'closed',
    createdAt: ago(days(11)),
    updatedAt: ago(days(10)),
  }),
]

function review(id, extra) {
  return {
    id,
    author: 'agent',
    status: 'submitted',
    verdict: 'approve',
    body: '',
    headSha: sha('mr1-head'),
    workspaceId: 0,
    runId: 0,
    agentId: 'review',
    model: 'claude-sonnet-5-5',
    effort: 'medium',
    autoFix: false,
    round: 1,
    budgetUsd: 2,
    costUsd: 0,
    error: '',
    autoMergeError: '',
    finishing: false,
    createdAt: ago(hours(20)),
    updatedAt: ago(hours(20)),
    ...extra,
  }
}

const mr1Reviews = [
  review(1, {
    verdict: 'request_changes',
    headSha: sha('mr1-first'),
    autoFix: true,
    round: 1,
    costUsd: 0.38,
    body: 'The pagination itself is sound, and the tests cover the edges I would have asked about. Two things need to change before this merges:\n\n1. **The cursor is decoded without validation.** A cursor from another customer\'s session is accepted as is.\n2. `limit` above 100 is clamped, but the task asks for a `400`.\n\nSmaller notes are inline.',
    createdAt: ago(hours(22)),
    updatedAt: ago(hours(22)),
  }),
  review(2, {
    verdict: 'approve',
    autoFix: true,
    round: 2,
    costUsd: 0.21,
    body: 'Both blocking points are fixed: cursors are now signed and checked against the customer, and `limit > 100` returns `400` with a clear message. The new tests fail without the fix. Approving.',
    createdAt: ago(hours(19)),
    updatedAt: ago(hours(19)),
  }),
  review(3, {
    author: 'user',
    verdict: 'comment',
    agentId: '',
    model: '',
    effort: '',
    budgetUsd: 0,
    body: 'Looks good to me. One question on the sentinel before I merge.',
    createdAt: ago(hours(2)),
    updatedAt: ago(hours(2)),
  }),
]

function comment(id, reviewId, extra) {
  return {
    id,
    reviewId,
    replyTo: 0,
    author: 'agent',
    path: '',
    line: 0,
    body: '',
    headSha: sha('mr1-head'),
    blocking: false,
    createdAt: ago(hours(22)),
    resolvedBy: '',
    resolvedAt: null,
    ...extra,
  }
}

const mr1Comments = [
  comment(1, 1, {
    path: 'src/api/orders.ts',
    line: 41,
    blocking: true,
    headSha: sha('mr1-first'),
    body: '`decodeCursor` trusts whatever it is given. Sign the cursor (an HMAC over `customerId:placedAt:id` is enough) and reject one that doesn\'t verify with a `400`.',
    resolvedBy: 'agent',
    resolvedAt: ago(hours(19)),
  }),
  comment(2, 0, {
    replyTo: 1,
    author: 'task_agent',
    path: 'src/api/orders.ts',
    line: 41,
    body: 'Done in `3f9c2e1`. The cursor is now `base64url(payload).base64url(hmac)`; a bad signature or another customer\'s cursor is a `400 invalid cursor`.',
    createdAt: ago(hours(20)),
  }),
  comment(3, 1, {
    path: 'src/api/orders.ts',
    line: 58,
    blocking: true,
    headSha: sha('mr1-first'),
    body: 'The task says a `limit` above 100 is a 400, not clamped:\n\n```ts\nif (limit > MAX_LIMIT) throw new ApiError(400, `limit must be <= ${MAX_LIMIT}`)\n```',
    resolvedBy: 'agent',
    resolvedAt: ago(hours(19)),
  }),
  comment(4, 1, {
    path: 'src/composables/usePagination.ts',
    line: 27,
    headSha: sha('mr1-first'),
    body: 'Nit: `exhausted` flips to `true` on an empty page, but an empty page with a `nextCursor` is legal (a filter can empty one). Use `nextCursor === null` alone.',
  }),
  comment(5, 0, {
    replyTo: 4,
    author: 'task_agent',
    path: 'src/composables/usePagination.ts',
    line: 27,
    body: 'Good catch, fixed. Added a test with an empty middle page.',
    createdAt: ago(hours(20)),
  }),
  comment(6, 3, {
    author: 'user',
    path: 'src/components/OrderHistory.vue',
    line: 34,
    body: 'Does the observer keep firing while a page is already loading? I\'d rather not send two requests for the same cursor.',
    createdAt: ago(hours(2)),
  }),
  comment(7, 0, {
    replyTo: 6,
    author: 'task_agent',
    path: 'src/components/OrderHistory.vue',
    line: 34,
    body: 'It can fire again, but `loadMore()` returns early while `loading` is set, so only one request per cursor goes out. There is a test for it: *"ignores the sentinel while a page loads"*.',
    createdAt: ago(hours(1) + 30),
  }),
  comment(8, 0, {
    author: 'assistant',
    body: 'I checked the mobile app\'s client: it never sends `limit`, so it keeps getting the unpaginated response.',
    createdAt: ago(hours(1) + 12),
  }),
]

const mr1Pushes = [
  { id: 1, source: 'task', beforeSha: sha('mr1-first'), headSha: sha('mr1-second'), createdAt: ago(hours(20)) },
  { id: 2, source: 'task', beforeSha: sha('mr1-second'), headSha: sha('mr1-head'), createdAt: ago(hours(19) + 20) },
]

export function mergeRequestDetail(id) {
  const mr = mergeRequests.find((m) => m.id === id)
  if (!mr) return null
  const t = tasks.find((x) => x.id === mr.taskId)
  const detail = {
    ...mr,
    reviews: [],
    comments: [],
    pushes: [],
    ahead: 3,
    behind: 0,
    pullRequestBranch: null,
    pullRequestComments: [],
    task: t
      ? { id: t.id, status: t.status, workspaceId: t.workspaceId, error: t.error, budgetUsd: t.budgetUsd, costUsd: t.costUsd, pipelineRounds: t.pipelineRounds }
      : null,
  }
  if (id === 1) {
    detail.reviews = mr1Reviews
    detail.comments = mr1Comments
    detail.pushes = mr1Pushes
    detail.ahead = 5
    detail.behind = 2
  }
  if (id === 3) {
    detail.reviews = [
      review(9, { status: 'pending', verdict: '', headSha: mr.headSha, workspaceId: 23, runId: 923, autoFix: true, costUsd: 0.12, finishing: false, createdAt: ago(40), updatedAt: ago(6) }),
    ]
  }
  if (id === 2) {
    detail.reviews = [
      review(8, { verdict: 'request_changes', headSha: mr.headSha, round: 3, autoFix: true, costUsd: 0.44, body: 'The cache key ignores the region, so a customer in one region can be shown another\'s prices.', createdAt: ago(hours(6)), updatedAt: ago(hours(6)) }),
    ]
  }
  return detail
}

export const mr1Commits = {
  truncated: false,
  commits: [
    { sha: sha('mr1-head'), parents: [sha('mr1-second')], author: 'devpad agent', authoredAt: ago(hours(19) + 20), subject: 'Use nextCursor alone to decide a list is exhausted' },
    { sha: sha('mr1-second'), parents: [sha('mr1-first')], author: 'devpad agent', authoredAt: ago(hours(20)), subject: 'Sign order cursors and refuse limit above 100' },
    { sha: sha('mr1-first'), parents: [sha('mr1-c2')], author: 'devpad agent', authoredAt: ago(days(1) + hours(4)), subject: 'Load order history a page at a time' },
    { sha: sha('mr1-c2'), parents: [sha('mr1-c1')], author: 'devpad agent', authoredAt: ago(days(1) + hours(5)), subject: 'Make usePagination generic over its cursor' },
    { sha: sha('mr1-c1'), parents: [sha('main-tip')], author: 'devpad agent', authoredAt: ago(days(1) + hours(6)), subject: 'Add cursor and limit to GET /api/orders' },
  ],
}

// ── Pipelines ──────────────────────────────────────────────────────────────

let jobId = 500
function job(name, position, status, extra = {}) {
  const done = !['queued', 'running'].includes(status)
  return {
    id: ++jobId,
    name,
    position,
    timeoutMs: name === 'lint' || name === 'typecheck' ? 300_000 : 600_000,
    services: name === 'test' ? ['postgres'] : [],
    status,
    exitCode: status === 'passed' ? 0 : status === 'failed' ? 1 : null,
    error: '',
    outputBytes: done ? 18_400 + position * 7_211 : status === 'running' ? 6_120 : 0,
    keptBytes: done ? 18_400 + position * 7_211 : status === 'running' ? 6_120 : 0,
    outputKept: status !== 'queued' && status !== 'skipped',
    startedAt: null,
    finishedAt: null,
    ...extra,
  }
}

const JOB_RUN = {
  lint: 'npm ci && npm run lint',
  typecheck: 'npm ci && npx vue-tsc --noEmit',
  test: 'npm ci\nnpm test -- --reporter=dot\n',
  build: 'npm ci && npm run build',
}

function pipeline(id, kind, status, started, extra = {}) {
  const jobStatuses = extra.jobStatuses ?? {
    passed: ['passed', 'passed', 'passed', 'passed'],
    failed: ['passed', 'passed', 'failed', 'skipped'],
    running: ['passed', 'passed', 'running', 'queued'],
    queued: ['queued', 'queued', 'queued', 'queued'],
    cancelled: ['passed', 'cancelled', 'cancelled', 'cancelled'],
  }[status] ?? []
  const names = ['lint', 'typecheck', 'test', 'build']
  const durations = [48, 71, 213, 96]
  let at = started - 1
  const jobs = jobStatuses.map((s, i) => {
    const j = job(names[i], i, s)
    if (s !== 'queued' && s !== 'skipped') {
      j.startedAt = ago(at)
      if (s !== 'running') {
        at -= durations[i] / 60
        j.finishedAt = ago(at)
      }
    }
    return j
  })
  const finished = ['passed', 'failed', 'cancelled', 'error', 'invalid', 'conflict', 'not_configured', 'superseded', 'interrupted'].includes(status)
  const { jobStatuses: _drop, ...rest } = extra
  return {
    id,
    projectId: 1,
    kind,
    purpose: 'official',
    branch: kind === 'branch' ? 'main' : '',
    mergeRequestId: 0,
    sourceBranch: '',
    targetBranch: '',
    headSha: sha(`p${id}-head`),
    targetSha: kind === 'merge_request' ? sha('main-tip') : '',
    testedSha: sha(`p${id}-tested`),
    configSource: 'file',
    configPath: '.devpad/pipeline.yml',
    configHash: sha('pipeline-config').slice(0, 16),
    configSha: sha('main-tip'),
    image: 'devpad-project-1:9f2c7ab1',
    status,
    error: '',
    conflictPaths: [],
    conflictMore: 0,
    trigger: 'merged',
    rerunOf: 0,
    createdAt: ago(started),
    startedAt: status === 'queued' ? null : ago(started - 0.2),
    finishedAt: finished ? ago(Math.max(at, 0)) : null,
    jobs,
    ...rest,
  }
}

const mrPipe = (id, mrId, status, started, extra = {}) => {
  const mr = mergeRequests.find((m) => m.id === mrId)
  return pipeline(id, 'merge_request', status, started, {
    mergeRequestId: mrId,
    sourceBranch: mr.sourceBranch,
    targetBranch: mr.targetBranch,
    headSha: mr.headSha,
    trigger: 'source_moved',
    ...extra,
  })
}

export const pipelines = [
  mrPipe(48, 3, 'running', 6, { trigger: 'opened' }),
  pipeline(47, 'branch', 'passed', hours(3), { headSha: sha('main-tip'), trigger: 'merged' }),
  mrPipe(46, 2, 'failed', hours(6)),
  mrPipe(45, 1, 'passed', hours(19)),
  mrPipe(44, 1, 'failed', hours(20) + 10, { headSha: sha('mr1-second') }),
  mrPipe(43, 2, 'failed', hours(22)),
  pipeline(42, 'branch', 'failed', days(1) + hours(2), { headSha: sha('main-old-1'), trigger: 'upstream' }),
  mrPipe(41, 1, 'cancelled', days(1) + hours(4), { headSha: sha('mr1-first'), trigger: 'opened' }),
  pipeline(40, 'branch', 'passed', days(3), { headSha: sha('merge-6'), trigger: 'merged' }),
  pipeline(39, 'branch', 'passed', days(5), { headSha: sha('merge-5'), trigger: 'merged' }),
  pipeline(38, 'branch', 'passed', days(6), { headSha: sha('main-old-2'), trigger: 'user' }),
  pipeline(37, 'branch', 'passed', days(8), { headSha: sha('merge-4'), trigger: 'merged' }),
]

export function pipelineById(id) {
  const p = pipelines.find((x) => x.id === id)
  if (!p) return null
  return {
    ...p,
    jobs: p.jobs.map((j) => ({ ...j, run: JOB_RUN[j.name] })),
    canRunAgain: p.status !== 'running' && p.status !== 'queued',
  }
}

export function mergeRequestPipelineStatus(mrId) {
  const mr = mergeRequests.find((m) => m.id === mrId)
  const own = pipelines.filter((p) => p.mergeRequestId === mrId)
  const current = own.find((p) => p.headSha === mr?.headSha) ?? null
  const open = mr?.status === 'open'
  const state = !open ? 'closed' : !current ? 'not_run' : current.status === 'passed' ? 'passed' : current.status === 'running' ? 'running' : current.status === 'failed' ? 'failed' : 'not_run'
  const clear = state === 'passed'
  return {
    current: open ? current : null,
    latest: own[0] ?? null,
    noResult: null,
    open,
    headSha: mr?.headSha ?? '',
    targetSha: sha('main-tip'),
    configHash: sha('pipeline-config').slice(0, 16),
    source: 'file',
    configPath: '.devpad/pipeline.yml',
    invalid: '',
    configured: true,
    automatic: open,
    gate: {
      state,
      guarded: true,
      clear,
      waits: state === 'running',
      overridable: open && !clear,
      reason: clear ? '' : state === 'running' ? 'its pipeline is still running' : state === 'failed' ? 'its pipeline failed' : 'its pipeline has not run',
      pipelineId: current?.id ?? null,
      headSha: mr?.headSha ?? '',
      targetSha: sha('main-tip'),
    },
    onTarget: state === 'failed' ? { branch: 'main', pipelineId: 47, failing: [], pending: false } : null,
    proposed: null,
  }
}

export function branchStanding(branch) {
  const own = pipelines.filter((p) => p.kind === 'branch' && p.branch === branch)
  return {
    current: own[0] ?? null,
    latest: own[0] ?? null,
    noResult: null,
    tip: sha(`${branch}-tip`),
    automatic: branch === 'main',
    configured: branch === 'main',
  }
}

const ESC = '\u001b['
export const JOB_OUTPUT = {
  test: [
    '$ npm ci',
    '',
    'added 612 packages, and audited 613 packages in 19s',
    '',
    '148 packages are looking for funding',
    '  run `npm fund` for details',
    '',
    'found 0 vulnerabilities',
    '$ npm test -- --reporter=dot',
    '',
    '> storefront@2.8.0 test',
    '> vitest run --reporter=dot',
    '',
    ` ${ESC}1m${ESC}46m RUN ${ESC}0m ${ESC}36mv3.2.4${ESC}0m ${ESC}90m/workspace${ESC}0m`,
    '',
    ` ${ESC}32m✓${ESC}0m src/utils/currency.spec.ts ${ESC}90m(18 tests)${ESC}0m ${ESC}33m12ms${ESC}0m`,
    ` ${ESC}32m✓${ESC}0m src/composables/usePagination.spec.ts ${ESC}90m(11 tests)${ESC}0m ${ESC}33m31ms${ESC}0m`,
    ` ${ESC}32m✓${ESC}0m src/stores/cart.spec.ts ${ESC}90m(27 tests)${ESC}0m ${ESC}33m48ms${ESC}0m`,
    ` ${ESC}31m❯${ESC}0m src/api/orders.spec.ts ${ESC}90m(14 tests | ${ESC}0m${ESC}31m1 failed${ESC}0m${ESC}90m)${ESC}0m ${ESC}33m212ms${ESC}0m`,
    `   ${ESC}31m×${ESC}0m listOrders ${ESC}90m>${ESC}0m refuses a limit above 100 ${ESC}33m9ms${ESC}0m`,
    `     ${ESC}31m→ expected 200 to be 400 // Object.is equality${ESC}0m`,
    ` ${ESC}32m✓${ESC}0m src/components/OrderHistory.spec.ts ${ESC}90m(9 tests)${ESC}0m ${ESC}33m164ms${ESC}0m`,
    '',
    `${ESC}31m──────────────────────── Failed Tests 1 ────────────────────────${ESC}0m`,
    '',
    ` ${ESC}1m${ESC}41m FAIL ${ESC}0m src/api/orders.spec.ts ${ESC}90m>${ESC}0m listOrders ${ESC}90m>${ESC}0m refuses a limit above 100`,
    `${ESC}1m${ESC}31mAssertionError${ESC}0m${ESC}31m: expected 200 to be 400 // Object.is equality${ESC}0m`,
    '',
    `${ESC}32m- Expected${ESC}0m`,
    `${ESC}31m+ Received${ESC}0m`,
    '',
    `${ESC}32m- 400${ESC}0m`,
    `${ESC}31m+ 200${ESC}0m`,
    '',
    ` ${ESC}36m❯${ESC}0m src/api/orders.spec.ts:${ESC}33m88${ESC}0m:${ESC}33m27${ESC}0m`,
    `     ${ESC}90m86|${ESC}0m   it('refuses a limit above 100', async () => {`,
    `     ${ESC}90m87|${ESC}0m     const res = await api.get('/api/orders?limit=101')`,
    `     ${ESC}90m88|${ESC}0m     expect(res.status).toBe(400)`,
    `     ${ESC}90m  |${ESC}0m                           ${ESC}31m^${ESC}0m`,
    `     ${ESC}90m89|${ESC}0m     expect(await res.json()).toEqual({ error: 'limit must be <= 100' })`,
    `     ${ESC}90m90|${ESC}0m   })`,
    '',
    `${ESC}90m Test Files ${ESC}0m ${ESC}1m${ESC}31m1 failed${ESC}0m ${ESC}90m|${ESC}0m ${ESC}1m${ESC}32m4 passed${ESC}0m ${ESC}90m(5)${ESC}0m`,
    `${ESC}90m      Tests ${ESC}0m ${ESC}1m${ESC}31m1 failed${ESC}0m ${ESC}90m|${ESC}0m ${ESC}1m${ESC}32m78 passed${ESC}0m ${ESC}90m(79)${ESC}0m`,
    `${ESC}90m   Start at ${ESC}0m 18:21:07`,
    `${ESC}90m   Duration ${ESC}0m 3.41s ${ESC}90m(transform 412ms, setup 0ms, collect 1.92s, tests 467ms, environment 1ms, prepare 388ms)${ESC}0m`,
    '',
  ].join('\n'),
}

// ── Branches ───────────────────────────────────────────────────────────────

export const repoBranches = {
  defaultBranch: 'main',
  branches: [
    { name: 'main', sha: sha('main-tip') },
    { name: 'release', sha: sha('release-tip') },
    { name: 'feat/order-filters', sha: sha('feat-order-filters') },
    { name: 'task/103-paginate-order-history', sha: sha('mr1-head') },
    { name: 'task/104-zod-checkout-validation', sha: sha('t104') },
    { name: 'task/105-cache-product-search', sha: sha('mr2-head') },
    { name: 'task/111-search-keyboard-nav', sha: sha('mr3-head') },
    { name: 'task/109-vite-8', sha: sha('t109') },
    { name: 'chore/remove-moment', sha: sha('chore-moment') },
    { name: 'spike/virtual-grid', sha: sha('spike-grid') },
  ],
}

// ── Inbox ──────────────────────────────────────────────────────────────────

export const pullRequestAttention = [
  {
    projectId: 3,
    mergeRequestId: 12,
    taskId: 0,
    title: 'Add the 2xs type step and document the scale',
    status: 'open',
    pullRequest: {
      host: 'gitlab.com',
      repo: 'northwind/design/tokens',
      number: 214,
      url: 'https://gitlab.com/northwind/design/tokens/-/merge_requests/214',
      headRepo: 'ada/tokens',
      headBranch: 'feat/type-scale-2xs',
      headSha: sha('pr214'),
      baseBranch: 'main',
      draft: false,
      openedAt: ago(days(3)),
      state: 'open',
      forgeHeadSha: sha('pr214'),
      mergeSha: '',
      merger: '',
      endedAt: null,
      review: 'changes_requested',
      checks: { state: 'passed', total: 4, failed: 0, pending: 0, url: 'https://gitlab.com/northwind/design/tokens/-/pipelines' },
      checkedAt: ago(4),
      followProblem: '',
      unmergedCommits: 0,
      needsYou: 'changes_requested',
    },
  },
]
