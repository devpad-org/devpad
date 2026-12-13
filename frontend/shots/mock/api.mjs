// The mocked devpad API: every /api request the app makes is answered from
// here. A request no route matches is recorded and answered with an empty
// object, so shots.mjs can list what is still unmocked.

import * as w from './world.mjs'
import * as files from './files.mjs'
import * as git from './git.mjs'
import * as ai from './ai.mjs'
import { fileURLToPath } from 'node:url'
import { loadDocs } from './docs.mjs'

// The repo's own user docs, three directories up from here.
const DOCS_DIR = fileURLToPath(new URL('../../../docs', import.meta.url))
let docsCache = null
const docs = () => (docsCache ??= loadDocs(DOCS_DIR))

const json = (body, status = 200) => ({ status, contentType: 'application/json', body: JSON.stringify(body) })
const text = (body, status = 200) => ({ status, contentType: 'text/plain; charset=utf-8', body })
const notFound = (message = 'not found') => json({ error: message }, 404)
const noContent = () => ({ status: 204, body: '' })
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

// The commands the Run tab lists: one run configuration running, one that
// exited, and a command the assistant started.
const E = '\u001b['
const commands = [
  { command_id: 'run-dev', command: 'npm run dev -- --host 0.0.0.0', cwd: '/workspace', status: 'running', started_at: w.ago(47), cursor: 0, source: 'run', name: 'dev' },
  { command_id: 'run-seed', command: 'go run ./tools/seed -orders 250', cwd: '/workspace', status: 'exited', exit_code: 0, started_at: w.ago(95), finished_at: w.ago(94), cursor: 0, source: 'run', name: 'seed' },
  { command_id: 'agent-1', command: 'npm test -- --watch src/utils', cwd: '/workspace', status: 'running', started_at: w.ago(19), cursor: 0, source: 'agent' },
]

const commandOutput = {
  'run-dev': [
    '',
    '> storefront@2.8.0 dev',
    '> vite --host 0.0.0.0',
    '',
    '',
    `  ${E}32m${E}1mVITE${E}22m v6.0.3${E}39m  ${E}2mready in ${E}0m${E}1m412${E}22m${E}2m ms${E}0m`,
    '',
    `  ${E}32m➜${E}39m  ${E}1mLocal${E}22m:   ${E}36mhttp://localhost:${E}1m5173${E}22m/${E}39m`,
    `  ${E}32m➜${E}39m  ${E}1mNetwork${E}22m: ${E}36mhttp://172.19.0.3:${E}1m5173${E}22m/${E}39m`,
    `${E}2m  ➜  press ${E}22m${E}1mh + enter${E}22m${E}2m to show help${E}22m`,
    `${E}2m14:02:11${E}22m ${E}36m${E}1m[vite]${E}22m${E}39m ${E}32mhmr update ${E}39m${E}2m/src/components/OrderHistory.vue${E}22m`,
    `${E}2m14:09:48${E}22m ${E}36m${E}1m[vite]${E}22m${E}39m ${E}32mhmr update ${E}39m${E}2m/src/utils/orderFilters.ts, /src/components/OrderHistory.vue${E}22m`,
    `${E}2m14:17:03${E}22m ${E}36m${E}1m[vite]${E}22m${E}39m ${E}33mwarning:${E}39m "badgeHtml" is imported from "src/utils/orderFilters.ts" but never used`,
    `${E}2m14:17:03${E}22m ${E}36m${E}1m[vite]${E}22m${E}39m ${E}32mpage reload ${E}39m${E}2msrc/main.ts${E}22m`,
    `${E}2m14:25:30${E}22m ${E}31m${E}1m[vite]${E}22m${E}39m ${E}31mInternal server error: Failed to resolve import "@/utils/orderFilter" from "src/components/OrderHistory.vue". Does the file exist?${E}39m`,
    `  ${E}2mPlugin: ${E}22m${E}35mvite:import-analysis${E}39m`,
    `  ${E}2mFile: ${E}22m${E}36m/workspace/src/components/OrderHistory.vue${E}39m:4:28`,
    `${E}33m  4  |  import { matches } from '@/utils/orderFilter'${E}39m`,
    `${E}33m     |                            ^${E}39m`,
    `${E}2m14:25:52${E}22m ${E}36m${E}1m[vite]${E}22m${E}39m ${E}32mhmr update ${E}39m${E}2m/src/components/OrderHistory.vue${E}22m`,
    '',
  ].join('\r\n'),
  'run-seed': 'Seeded 10000 orders for 40 customers in 1.8s\r\n',
  'agent-1': ' RUN  v3.2.4 /workspace\r\n\r\n ✓ src/utils/currency.spec.ts (18 tests) 12ms\r\n ❯ src/utils/orderFilters.spec.ts (12 tests | 1 failed) 31ms\r\n\r\n Test Files  1 failed | 1 passed (2)\r\n      Tests  1 failed | 29 passed (30)\r\n\r\n FAIL  Tests failed. Watching for file changes...\r\n',
}

const MR_DIFF_FILES = {
  1: [
    { path: 'src/api/orders.ts', status: 'M', additions: 31, deletions: 6, binary: false },
    { path: 'src/composables/usePagination.ts', status: 'M', additions: 38, deletions: 14, binary: false },
    { path: 'src/components/OrderHistory.vue', status: 'M', additions: 22, deletions: 3, binary: false },
    { path: 'src/api/orders.spec.ts', status: 'A', additions: 96, deletions: 0, binary: false },
    { path: 'src/composables/usePagination.spec.ts', status: 'M', additions: 41, deletions: 8, binary: false },
    { path: 'docs/architecture.md', status: 'M', additions: 18, deletions: 2, binary: false },
    { path: 'eslint.config.js', status: 'M', additions: 3, deletions: 1, binary: false },
    { path: 'public/empty-orders.png', status: 'A', additions: 0, deletions: 0, binary: true },
    { path: 'src/components/checkout/legacyCursor.ts', status: 'D', additions: 0, deletions: 27, binary: false },
  ],
}

function mergeRequestChange(id) {
  const mr = w.mergeRequests.find((m) => m.id === id)
  return {
    baseSha: w.sha('main-tip'),
    headSha: mr?.headSha ?? '',
    mergeBase: w.sha('main-m1'),
    mergeBases: 1,
    from: w.sha('main-m1'),
    to: mr?.headSha ?? '',
    files: MR_DIFF_FILES[id] ?? [
      { path: 'src/components/SearchBox.vue', status: 'M', additions: 64, deletions: 12, binary: false },
      { path: 'src/components/SearchBox.spec.ts', status: 'A', additions: 88, deletions: 0, binary: false },
    ],
    lookClosely: id === 1
      ? { files: [{ path: 'eslint.config.js', reason: 'checks' }], reasons: [{ reason: 'checks', files: 1 }] }
      : { files: [], reasons: [] },
    pipelineFile: '',
    instructionsFile: '',
  }
}

const SPEC_FILE = `import { describe, expect, it } from 'vitest'
import { api } from './client'
import { listOrders, MAX_LIMIT } from './orders'

describe('listOrders', () => {
  it('asks for 25 orders by default', async () => {
    const page = await listOrders()
    expect(page.orders).toHaveLength(25)
    expect(page.nextCursor).not.toBeNull()
  })

  it('refuses a limit above 100', async () => {
    await expect(listOrders({ limit: MAX_LIMIT + 1 })).rejects.toThrow('limit must be <= 100')
  })

  it('keeps the unpaginated response', async () => {
    const res = await api.get('/api/orders')
    expect(res.nextCursor).toBeUndefined()
  })
})
`

/**
 * @param {{ signedOut?: boolean, theme?: string, workspaceStatus?: 'running' | 'stopped' | 'none' }} opts
 */
export function createMockApi(opts = {}) {
  const theme = opts.theme ?? 'modern-dark'
  const workspaceStatus = opts.workspaceStatus ?? 'running'
  const unmocked = new Map()
  const preferences = { diffViewSideBySide: true, editorWordWrap: false, theme }

  /** @type {Array<[string, RegExp, (ctx: { params: string[], query: URLSearchParams, body: any }) => any]>} */
  const routes = []
  const on = (method, pattern, handler) => {
    const source = pattern.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/:(\w+)\\\*/g, '(.+)').replace(/:(\w+)/g, '([^/]+)')
    routes.push([method, new RegExp(`^${source}$`), handler])
  }
  const get = (pattern, handler) => on('GET', pattern, handler)
  const ws = () => (workspaceStatus === 'none' ? null : w.workspace(workspaceStatus))

  // ── Auth and settings ────────────────────────────────────────────────────
  get('/api/auth/setup', () => json({ needsSetup: false }))
  get('/api/auth/me', () => (opts.signedOut ? json({ error: 'not authenticated' }, 401) : json({ user: w.user })))
  on('POST', '/api/auth/logout', () => noContent())
  get('/api/settings/preferences', () => json(preferences))
  on('PUT', '/api/settings/preferences', ({ body }) => json(Object.assign(preferences, body ?? {})))
  get('/api/settings/mfa', () => json({ totpEnabled: true }))
  get('/api/settings/ssh-key', () => json({ publicKey: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHk3Qm9wM0xkZjR2VnE4c1p5dE5hUjJXcGc2Y0x4SmhGbTFrVHo devpad-ada@northwind' }))
  get('/api/settings/git-identity', () => json({ name: 'Ada Kowalczyk', email: '', accountName: 'ada', accountEmail: 'ada@northwind.example', saved: true }))
  get('/api/settings/forges', () => json({ accounts: w.forgeAccounts }))

  // ── Launcher ─────────────────────────────────────────────────────────────
  get('/api/projects', () => json({ projects: w.projects }))
  get('/api/projects/overview', () => json(w.projectOverview))
  get('/api/workspaces', () => json({ workspaces: [...(ws() ? [ws()] : []), ...w.standaloneWorkspaces] }))
  get('/api/pull-requests/attention', () => json({ items: w.pullRequestAttention }))
  get('/api/ai/agent/attention', () => json({ items: ai.attentionItems }))

  // ── A project ────────────────────────────────────────────────────────────
  const projectOf = (id) => w.projects.find((p) => p.id === Number(id))
  get('/api/projects/:id', ({ params }) => (projectOf(params[0]) ? json({ project: projectOf(params[0]) }) : notFound('no such project')))
  get('/api/projects/:id/branches', () => json(w.repoBranches))
  get('/api/projects/:id/sandboxes', ({ params }) => json({ sandboxes: params[0] === '1' ? w.sandboxes : [] }))
  get('/api/projects/:id/upstream', () => json(w.upstreamStatus))
  get('/api/projects/:id/workspace', ({ params }) => {
    const live = ws()
    if (params[0] !== '1' || !live) return notFound('no workspace')
    return json({ workspace: { id: live.id, name: live.name, status: live.status, kind: 'interactive', branch: '', projectId: 1, createdAt: live.createdAt, updatedAt: live.updatedAt } })
  })
  get('/api/projects/:id/workspace/setup', () => json({ setup: w.workspaceSetup }))
  get('/api/projects/:id/workspace/branch-status', ({ query }) => {
    const branch = query.get('branch') ?? ''
    // Only the branch the workspace is on has a commit the project lacks.
    const current = branch === 'feat/order-filters'
    const tip = w.repoBranches.branches.find((b) => b.name === branch)?.sha ?? w.sha(branch)
    return json({ branch, published: true, sha: current ? w.sha('feat-order-filters') : tip, canonicalSha: current ? w.sha('feat-of-1') : tip, ahead: current ? 1 : 0, behind: 0, sandboxOwned: branch.startsWith('task/') })
  })
  get('/api/projects/:id/environment', () => json({ environment: w.projectEnvironment }))
  get('/api/projects/:id/git-activity', () => json({ events: [], latest: 4, epoch: 'mock-epoch' }))
  get('/api/projects/:id/conversion', () => json({ conversion: null }))
  get('/api/projects/:id/services', () => json({ services: w.projectServices, catalog: w.serviceCatalog }))
  get('/api/projects/:id/forge', () => json({ forge: w.projectForge }))
  get('/api/projects/:id/forge/issues', () => json({ forge: { status: 'ok', host: 'github.com', label: 'GitHub', path: 'northwind/storefront', login: 'ada-nw', issues: w.forgeIssues, next: 2 } }))
  get('/api/projects/:id/forge/issues/:number', ({ params }) => {
    const issue = w.forgeIssues.find((i) => i.number === Number(params[1]))
    return json({ forge: { status: issue ? 'ok' : 'issue_not_found', host: 'github.com', label: 'GitHub', path: 'northwind/storefront', number: Number(params[1]), issue: issue ? { ...issue, draft: `> ${issue.title}\n\nFrom ${issue.url}` } : undefined } })
  })
  get('/api/projects/:id/file', ({ query }) => {
    const path = query.get('path') ?? ''
    const rev = query.get('rev') ?? ''
    const old = rev === w.sha('main-m1') || rev === w.sha('main-tip')
    if (path === 'src/api/orders.spec.ts') return old ? notFound() : text(SPEC_FILE)
    const content = old ? files.OLD_CONTENT[path] : files.FILE_CONTENT[path]
    if (content === undefined) return old ? text(`// ${path}\n`) : text(`// ${path}\n// changed\n`)
    return text(content)
  })

  // Tasks
  get('/api/projects/:id/tasks', ({ params }) => json({ tasks: params[0] === '1' ? w.tasks : [] }))
  get('/api/projects/:id/tasks/:task/comments', ({ params }) => json({ comments: w.taskComments[params[1]] ?? [] }))
  get('/api/projects/:id/tasks/:task/issue', ({ params }) => {
    const t = w.tasks.find((x) => x.id === Number(params[1]))
    const issue = w.forgeIssues.find((i) => i.number === t?.issue?.number)
    return json({ forge: { status: 'ok', host: 'github.com', label: 'GitHub', path: 'northwind/storefront', number: t?.issue?.number ?? 0, issue } })
  })

  // Merge requests
  get('/api/projects/:id/merge-requests', ({ params }) => json({ mergeRequests: params[0] === '1' ? w.mergeRequests : [] }))
  get('/api/projects/:id/merge-requests/:mr', ({ params }) => {
    const detail = w.mergeRequestDetail(Number(params[1]))
    return detail ? json({ mergeRequest: detail }) : notFound('no such merge request')
  })
  get('/api/projects/:id/merge-requests/:mr/diff', ({ params }) => json(mergeRequestChange(Number(params[1]))))
  get('/api/projects/:id/merge-requests/:mr/commits', () => json(w.mr1Commits))
  get('/api/projects/:id/merge-requests/:mr/pipeline', ({ params }) => json({ status: w.mergeRequestPipelineStatus(Number(params[1])) }))
  get('/api/projects/:id/merge-requests/:mr/pull-request', () =>
    json({
      draft: {
        title: 'Paginate the order history endpoint',
        body: 'Adds cursor pagination to `GET /api/orders`.\n\nCloses #479.',
        issue: 479,
        target: { ready: true, problem: '', host: 'github.com', label: 'GitHub', repo: 'northwind/storefront', repoUrl: 'https://github.com/northwind/storefront', headRepo: 'northwind/storefront', headRepoUrl: 'https://github.com/northwind/storefront', viaFork: false, login: 'ada-nw', titleMax: 256, bodyMax: 65536 },
      },
    }),
  )
  on('POST', '/api/projects/:id/merge-requests/:mr/pull-request/seen', () => noContent())

  // Pipelines
  get('/api/projects/:id/pipelines', ({ query }) => {
    let list = w.pipelines
    const branch = query.get('branch')
    const mr = Number(query.get('mergeRequestId') ?? 0)
    const before = Number(query.get('before') ?? 0)
    if (branch) list = list.filter((p) => p.kind === 'branch' && p.branch === branch)
    if (mr) list = list.filter((p) => p.mergeRequestId === mr)
    if (query.get('purpose')) list = list.filter((p) => p.purpose === query.get('purpose'))
    if (before) list = list.filter((p) => p.id < before)
    return json({ pipelines: list })
  })
  get('/api/projects/:id/pipelines/latest', ({ query }) => {
    const branches = {}
    for (const b of query.getAll('branch')) branches[b] = w.branchStanding(b)
    const ids = query.getAll('mergeRequestId').map(Number)
    const mergeRequests = ids.map((id) => w.pipelines.find((p) => p.mergeRequestId === id)).filter(Boolean)
    return json({ mergeRequests, branches })
  })
  get('/api/projects/:id/pipelines/commits', ({ query }) => {
    const commits = {}
    for (const s of query.getAll('sha')) {
      const hit = w.pipelines.filter((p) => p.kind === 'branch' && p.headSha === s)
      if (hit.length) commits[s] = hit
    }
    return json({ commits })
  })
  get('/api/projects/:id/pipelines/:pipeline', ({ params }) => {
    const p = w.pipelineById(Number(params[1]))
    return p ? json({ pipeline: p }) : notFound('no such pipeline')
  })
  get('/api/projects/:id/pipelines/:pipeline/jobs/:job/output', ({ params, query }) => {
    const p = w.pipelineById(Number(params[1]))
    const j = p?.jobs.find((x) => x.id === Number(params[2]))
    const offset = Number(query.get('offset') ?? 0)
    const all = w.JOB_OUTPUT[j?.name] ?? `$ ${j?.run ?? ''}\n\nadded 612 packages, and audited 613 packages in 19s\n\nfound 0 vulnerabilities\n\n> storefront@2.8.0 ${j?.name}\n\nDone in 41.2s\n`
    const data = offset === 0 ? all : ''
    return json({
      offset,
      data,
      next: Buffer.byteLength(all),
      done: j?.status !== 'running',
      dropped: false,
      notes: offset === 0
        ? [
            { at: j?.startedAt ?? w.ago(10), text: 'Started the job\'s container from devpad-project-1:9f2c7ab1' },
            ...(j?.services.length ? [{ at: j?.startedAt ?? w.ago(10), text: 'postgres is ready' }] : []),
            ...(j?.finishedAt ? [{ at: j.finishedAt, text: j.status === 'failed' ? 'The job exited with code 1' : 'The job exited with code 0' }] : []),
          ]
        : [],
    })
  })

  // ── The project workspace ────────────────────────────────────────────────
  get('/api/workspaces/:id', ({ params }) => {
    const id = Number(params[0])
    if (id === w.WORKSPACE_ID && ws()) return json({ workspace: ws() })
    const other = w.standaloneWorkspaces.find((x) => x.id === id)
    return other ? json({ workspace: other }) : notFound('no such workspace')
  })
  get('/api/workspaces/:id/files', ({ query }) => json({ entries: files.listDirectory(query.get('path') ?? '/workspace') }))
  get('/api/workspaces/:id/file', ({ query }) => {
    const content = files.readFile(query.get('path') ?? '')
    return content === null ? notFound('no such file') : text(content)
  })
  get('/api/workspaces/:id/info', () => json(w.workspaceInfo))
  get('/api/workspaces/:id/processes', () => json({ processes: w.processes }))
  get('/api/workspaces/:id/services', () => json({ services: w.workspaceServices, catalog: w.serviceCatalog }))
  get('/api/workspaces/:id/skills', () => json({ skills: ai.skills }))
  get('/api/workspaces/:id/conversion', () => json({ repos: [], credentials: [], credentialIncludes: [], credentialScanIncomplete: false }))
  get('/api/workspaces/:id/run-configurations', () =>
    json({
      file: '.devpad/run.yml',
      configurations: [
        { name: 'dev', run: 'npm run dev -- --host 0.0.0.0', port: 5173 },
        { name: 'test:watch', run: 'npm test -- --watch' },
        { name: 'seed', run: 'go run ./tools/seed -orders 250' },
      ],
    }),
  )
  get('/api/workspaces/:id/commands', () => json({ commands }))
  get('/api/workspaces/:id/commands/:command/output', async ({ params, query }) => {
    const c = commands.find((x) => x.command_id === params[1])
    const all = commandOutput[params[1]] ?? ''
    const cursor = Number(query.get('cursor') ?? 0)
    const fresh = cursor < all.length
    // A long poll with nothing new waits, as the agent would.
    if (!fresh && c?.status === 'running') await sleep(Math.min(Number(query.get('wait_ms') ?? 0), 20_000))
    return json({ command_id: params[1], status: c?.status ?? 'exited', output: fresh ? all.slice(cursor) : '', cursor, next_cursor: all.length, truncated: false, has_more: false, exit_code: c?.exit_code })
  })

  // Git
  get('/api/workspaces/:id/git/status', () => json(git.gitStatus))
  get('/api/workspaces/:id/git/commits', () => json({ commits: git.gitCommits }))
  get('/api/workspaces/:id/git/branches', () => json(git.gitBranches))
  get('/api/workspaces/:id/git/remotes', () => json({ remotes: git.gitRemotes }))
  get('/api/workspaces/:id/git/commit-files', () => json({ files: git.commitFiles }))
  get('/api/workspaces/:id/git/commit-diff', ({ query }) => json(git.fileDiff(query.get('path') ?? '')))
  get('/api/workspaces/:id/git/file-diff', ({ query }) => json(git.fileDiff(query.get('path') ?? '')))
  get('/api/workspaces/:id/git/diff', ({ query }) => json({ diff: git.unifiedDiff(query.get('path') ?? 'src/api/orders.ts') }))

  // ── AI ───────────────────────────────────────────────────────────────────
  get('/api/ai/models', () => json({ models: ai.models, agentDefaults: ai.agentDefaults }))
  get('/api/ai/providers', () => json({ providers: ai.providers }))
  get('/api/ai/agents', () => json({ agents: ai.agents }))
  get('/api/ai/agent-defaults', () => json({ agents: ai.builtInAgentDefaults }))
  get('/api/ai/budgets', () => json({ budgets: ai.budgets }))
  get('/api/ai/summary-model', () => json({ model: '' }))
  get('/api/ai/usage', ({ query }) => json(ai.usageReport({ period: query.get('period'), from: query.get('from'), to: query.get('to') })))
  get('/api/ai/conversations', () => json({ conversations: ai.conversations }))
  get('/api/ai/conversations/:id/messages', ({ params }) => json({ turns: ai.conversationTurns(Number(params[0])) }))
  get('/api/ai/agent/runs', ({ query }) => json({ runs: Number(query.get('workspaceId')) === w.WORKSPACE_ID ? ai.runs : [] }))
  get('/api/ai/agent/runs/:id', ({ params }) => {
    const id = Number(params[0])
    const r = ai.runs.find((x) => x.id === id)
    return r ? json({ run: { ...r, inputTurns: ai.inputTurnsFor(id) } }) : notFound('no such run')
  })
  get('/api/ai/agent/runs/:id/events', ({ params }) => ({
    status: 200,
    contentType: 'text/event-stream',
    body: ai.runEvents(Number(params[0])).map((e) => `data: ${JSON.stringify(e)}\n\n`).join(''),
  }))

  // ── Docs and admin ───────────────────────────────────────────────────────
  get('/api/docs', () => json({ pages: docs().map(({ body: _body, ...info }) => info) }))
  get('/api/docs/:slug', ({ params }) => {
    const page = docs().find((p) => p.slug === params[0])
    return page ? json(page) : notFound('no such page')
  })
  get('/api/admin/users', () => json({ users: w.adminUsers }))
  get('/api/admin/invites', () => json({ invites: w.adminInvites }))
  get('/api/admin/workspaces', () => json({ workspaces: w.adminWorkspaces }))

  /** Answers one request. `body` is the parsed JSON body, if any. */
  async function handle(method, url, body) {
    const u = new URL(url)
    for (const [m, re, handler] of routes) {
      if (m !== method) continue
      const match = re.exec(u.pathname)
      if (!match) continue
      return handler({ params: match.slice(1).map(decodeURIComponent), query: u.searchParams, body })
    }
    const key = `${method} ${u.pathname}`
    unmocked.set(key, (unmocked.get(key) ?? 0) + 1)
    return json({})
  }

  return { handle, unmocked }
}
