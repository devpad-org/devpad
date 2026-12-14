// The project workspace's repo: status, history across branches, and diffs.

import { NOW, sha } from './world.mjs'
import { FILE_CONTENT, OLD_CONTENT } from './files.mjs'

const unix = (minutesAgo) => String(Math.floor(NOW.getTime() / 1000 - minutesAgo * 60))

export const gitStatus = {
  isRepo: true,
  branch: 'feat/order-filters',
  head: sha('feat-order-filters'),
  files: [
    { path: 'src/utils/orderFilters.ts', statusCode: 'M ', status: 'modified', staged: true },
    { path: 'src/utils/orderFilters.spec.ts', statusCode: 'A ', status: 'added', staged: true },
    { path: 'src/api/orders.ts', statusCode: ' M', status: 'modified', staged: false },
    { path: 'src/components/OrderHistory.vue', statusCode: ' M', status: 'modified', staged: false },
    { path: 'src/composables/usePagination.ts', statusCode: ' M', status: 'modified', staged: false },
    { path: 'src/components/checkout/legacyValidators.ts', statusCode: ' D', status: 'deleted', staged: false },
    { path: 'README.md', statusCode: ' M', status: 'modified', staged: false },
    { path: 'docs/order-filters.md', statusCode: '??', status: 'untracked', staged: false },
  ],
  ahead: 2,
  behind: 0,
  remotes: ['devpad', 'origin'],
  userName: 'Ada Kowalczyk',
  userEmail: 'ada@northwind.example',
  operation: null,
  blocked: {},
  busy: null,
  jobs: [],
}

function commit(seed, parents, author, minutesAgo, message) {
  const hash = sha(seed)
  return {
    hash,
    shortHash: hash.slice(0, 7),
    parents: parents.map(sha),
    author,
    email: author === 'devpad agent' ? 'agent@devpad.local' : `${author.split(' ')[0].toLowerCase()}@northwind.example`,
    timestamp: unix(minutesAgo),
    message,
  }
}

const H = 60
const D = 1440

// Newest first, as `git log --all --date-order` gives them.
export const gitCommits = [
  commit('feat-order-filters', ['feat-of-1'], 'Ada Kowalczyk', 38, 'Describe an order filter in words for the badge'),
  commit('mr3-head', ['mr3-c1'], 'devpad agent', 41, 'Close the suggestion list on Escape and restore focus'),
  commit('feat-of-1', ['main-tip'], 'Ada Kowalczyk', 2 * H, 'Add order filter predicates and status bit flags'),
  commit('mr3-c1', ['main-tip'], 'devpad agent', 3 * H, 'Move through search suggestions with the arrow keys'),
  commit('main-tip', ['main-m1', 'eslint-2'], 'Ada Kowalczyk', 3 * H + 20, "Merge branch 'chore/eslint-import-order'"),
  commit('mr1-head', ['mr1-second'], 'devpad agent', 19 * H + 20, 'Use nextCursor alone to decide a list is exhausted'),
  commit('mr1-second', ['mr1-first'], 'devpad agent', 20 * H, 'Sign order cursors and refuse limit above 100'),
  commit('eslint-2', ['eslint-1'], 'Tomasz Kaczmarek', 22 * H, 'Sort imports in src/ with the new rule'),
  commit('mr1-first', ['mr1-c2'], 'devpad agent', D + 4 * H, 'Load order history a page at a time'),
  commit('mr1-c2', ['mr1-c1'], 'devpad agent', D + 5 * H, 'Make usePagination generic over its cursor'),
  commit('eslint-1', ['main-m1'], 'Tomasz Kaczmarek', D + 5 * H + 30, 'Bump eslint to 9.17 and enable import/order'),
  commit('mr1-c1', ['main-m1'], 'devpad agent', D + 6 * H, 'Add cursor and limit to GET /api/orders'),
  commit('main-m1', ['main-old-1', 't102'], 'devpad', 5 * D, "Merge branch 'task/102-cart-badge-count'"),
  commit('t102', ['main-old-1'], 'devpad agent', 5 * D + 2 * H, 'Recount the cart badge when the last item goes'),
  commit('main-old-1', ['main-old-2'], 'Priya Raman', 6 * D, 'Show the regional price list name in the footer'),
  commit('main-old-2', ['merge-4'], 'Jonas Lindqvist', 7 * D, 'docs: how regional price lists are resolved'),
  commit('merge-4', ['main-old-3', 't101'], 'Ada Kowalczyk', 8 * D, "Merge branch 'task/101-currency-format'"),
  commit('t101', ['main-old-3'], 'devpad agent', 8 * D + 3 * H, 'Add formatPrice and use it wherever a price shows'),
  commit('main-old-3', ['main-old-4'], 'Ada Kowalczyk', 11 * D, 'Release 2.7.0'),
  commit('main-old-4', [], 'Tomasz Kaczmarek', 14 * D, 'Fix a race between cart restore and sign-in'),
]

function branch(name, seed, extra = {}) {
  return { name, hash: sha(seed), upstream: '', current: false, remote: false, ...extra }
}

export const gitBranches = {
  current: 'feat/order-filters',
  branches: [
    branch('feat/order-filters', 'feat-order-filters', { current: true, upstream: 'devpad/feat/order-filters' }),
    branch('main', 'main-tip', { upstream: 'devpad/main' }),
    branch('task/103-paginate-order-history', 'mr1-head', { upstream: 'devpad/task/103-paginate-order-history' }),
    branch('devpad/main', 'main-tip', { remote: true, remoteName: 'devpad', remoteBranch: 'main' }),
    branch('devpad/release', 'main-old-3', { remote: true, remoteName: 'devpad', remoteBranch: 'release' }),
    branch('devpad/feat/order-filters', 'feat-of-1', { remote: true, remoteName: 'devpad', remoteBranch: 'feat/order-filters' }),
    branch('devpad/task/103-paginate-order-history', 'mr1-head', { remote: true, remoteName: 'devpad', remoteBranch: 'task/103-paginate-order-history' }),
    branch('devpad/task/111-search-keyboard-nav', 'mr3-head', { remote: true, remoteName: 'devpad', remoteBranch: 'task/111-search-keyboard-nav' }),
    branch('origin/main', 'main-m1', { remote: true, remoteName: 'origin', remoteBranch: 'main' }),
  ],
}

export const gitRemotes = [
  { name: 'devpad', fetchUrl: 'devpad::project', pushUrl: 'devpad::project' },
  { name: 'origin', fetchUrl: 'devpad::upstream', pushUrl: 'devpad::upstream' },
]

export const commitFiles = [
  { path: 'src/api/orders.ts', status: 'modified' },
  { path: 'src/composables/usePagination.ts', status: 'modified' },
  { path: 'src/components/OrderHistory.vue', status: 'modified' },
  { path: 'src/api/orders.spec.ts', status: 'added' },
]

/** The before and after of a file, for the diff viewer. */
export function fileDiff(path) {
  const name = path.split('/').pop()
  const now = FILE_CONTENT[path] ?? `// ${path}\nexport {}\n`
  const old = OLD_CONTENT[path] ?? (path in FILE_CONTENT ? '' : `// ${path}\n`)
  return {
    path,
    status: old === '' ? 'added' : 'modified',
    oldContent: old,
    newContent: now,
    oldFileName: name,
    newFileName: name,
  }
}

/** A unified diff of a file between OLD_CONTENT and FILE_CONTENT, good enough to read. */
export function unifiedDiff(path) {
  const a = (OLD_CONTENT[path] ?? '').split('\n')
  const b = (FILE_CONTENT[path] ?? '').split('\n')
  // Longest common subsequence, then hunks with three lines of context.
  const n = a.length
  const m = b.length
  const lcs = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1))
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) lcs[i][j] = a[i] === b[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1])
  }
  const ops = []
  let i = 0
  let j = 0
  while (i < n && j < m) {
    if (a[i] === b[j]) ops.push([' ', a[i], i++, j++])
    else if (lcs[i + 1][j] >= lcs[i][j + 1]) ops.push(['-', a[i], i++, j])
    else ops.push(['+', b[j], i, j++])
  }
  while (i < n) ops.push(['-', a[i], i++, j])
  while (j < m) ops.push(['+', b[j], i, j++])

  const out = [`diff --git a/${path} b/${path}`, `--- a/${path}`, `+++ b/${path}`]
  const CONTEXT = 3
  let k = 0
  while (k < ops.length) {
    while (k < ops.length && ops[k][0] === ' ') k++
    if (k >= ops.length) break
    const start = Math.max(0, k - CONTEXT)
    let end = k
    let last = k
    while (end < ops.length && end - last <= CONTEXT * 2) {
      if (ops[end][0] !== ' ') last = end
      end++
    }
    end = Math.min(ops.length, last + CONTEXT + 1)
    const hunk = ops.slice(start, end)
    const oldCount = hunk.filter((o) => o[0] !== '+').length
    const newCount = hunk.filter((o) => o[0] !== '-').length
    out.push(`@@ -${hunk[0][2] + 1},${oldCount} +${hunk[0][3] + 1},${newCount} @@`)
    for (const [sign, text] of hunk) out.push(sign + text)
    k = end
  }
  return out.join('\n') + '\n'
}
