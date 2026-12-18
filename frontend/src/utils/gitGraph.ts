// Lays out the Git graph: which lane and colour each commit has, and the
// lines between them. `npm run check-git-graph` checks it.
//
// History is read as branches, each a run of commits along their first
// parents. A branch keeps one lane and one colour from its tip down to the
// commit it started from, and its line joins that commit there, not before:
// a line that joined another earlier would read as starting from whatever
// commit that one has next. The default branch has the leftmost lane to
// itself, so what isn't in it yet always shows beside it.

export interface GraphCommit {
  hash: string
  // Parents, the first being the commit it was made on.
  parents?: string[]
}

export interface GraphRef {
  // As git shows it: main, or devpad/main for a remote's.
  name: string
  // The commit it points at, whole or abbreviated.
  hash: string
  remote?: boolean
  // A remote branch's name on its remote.
  remoteBranch?: string
}

export interface GraphInput {
  // Newest first, each commit above its parents, as git log lists them.
  commits: GraphCommit[]
  refs: GraphRef[]
  // The commit checked out, '' when there is none.
  head: string
  // The branches others start from and land in, the default first. The first
  // one that shows has the leftmost lane and MAIN_COLOR.
  mainBranches: string[]
  // Adds a first row for uncommitted changes, above HEAD's branch.
  workingTree: boolean
}

export interface GraphNode {
  lane: number
  color: number
  kind: 'commit' | 'merge' | 'working'
  head: boolean
}

// A point a line passes: rows count from 0 at the top, and a whole number is
// the middle of its row. Two points in a row are in one lane, or in
// neighbouring rows, between which the line curves across.
export interface GraphPoint {
  lane: number
  row: number
}

export interface GraphLine {
  color: number
  points: GraphPoint[]
  // Leads to uncommitted changes.
  dashed: boolean
}

// The rows a branch's own commits span, first to last.
export interface GraphBand {
  lane: number
  color: number
  from: number
  to: number
}

export interface GraphLayout {
  laneCount: number
  // One for each row: the uncommitted changes, if any, then each commit.
  nodes: GraphNode[]
  lines: GraphLine[]
  bands: GraphBand[]
}

// Colours are numbers the view gives meaning to: MAIN_COLOR is the leftmost
// branch's and its remote copies', and the rest are shared by the others.
export const GRAPH_COLORS = 6
export const MAIN_COLOR = 0

// Rows a lane is taken for.
interface Span {
  start: number
  end: number
  lane: number
}

interface Branch extends Span {
  // Its commits' rows, tip first.
  rows: number[]
  // The row its last commit was made on, when that shows and is another
  // branch's.
  base: number | null
  // Its last commit's parent is older than the commits listed.
  continues: boolean
  // The branch name its tip has, '' without one.
  name: string
  color: number
}

// A merge's line to a commit it merged that isn't next on a lane already.
interface MergeSpan extends Span {
  from: number
  to: number
  continues: boolean
}

const WORKING_TREE = ''

export function layoutGitGraph(input: GraphInput): GraphLayout {
  const commits: GraphCommit[] = input.workingTree
    ? [{ hash: WORKING_TREE, parents: input.head ? [input.head] : [] }, ...input.commits]
    : input.commits
  const rowOf = new Map(commits.map((commit, row) => [commit.hash, row]))
  const parentsOf = commits.map((commit) => [...new Set(commit.parents ?? [])].filter(Boolean))
  // A parent's row, or null when it isn't listed.
  const parentRow = (row: number, hash: string): number | null => {
    const parent = rowOf.get(hash)
    return parent !== undefined && parent > row ? parent : null
  }

  const refsAt = new Map<number, GraphRef[]>()
  for (const ref of input.refs) {
    if (!ref.hash) continue
    const row = rowOf.get(ref.hash) ?? commits.findIndex((commit) => commit.hash.startsWith(ref.hash))
    if (row === -1) continue
    const there = refsAt.get(row)
    if (there) there.push(ref)
    else refsAt.set(row, [ref])
  }
  const headRow = input.head ? rowOf.get(input.head) ?? null : null

  // ── Branches ─────────────────────────────────────────────────────────────

  const branches: Branch[] = []
  const branchAt: (Branch | undefined)[] = new Array(commits.length)

  // Takes the commits down from a tip that no branch has yet.
  function take(tip: number, name = ''): Branch | null {
    if (branchAt[tip]) return null
    // Uncommitted changes go on top of the branch they were made on.
    const top = input.workingTree && tip === headRow && !branchAt[0] ? 0 : tip
    const branch: Branch = {
      rows: [], base: null, continues: false, name: name || tipName(refsAt.get(tip)), color: MAIN_COLOR, start: top, end: top, lane: 0,
    }
    for (let row: number | null = top; row !== null;) {
      branch.rows.push(row)
      branchAt[row] = branch
      const first: string | undefined = parentsOf[row][0]
      const next: number | null = first === undefined ? null : parentRow(row, first)
      if (first !== undefined && next === null) branch.continues = true
      if (next !== null && branchAt[next]) {
        branch.base = next
        break
      }
      row = next
    }
    branches.push(branch)
    return branch
  }

  // The main branches come first, so that a branch made from one never takes
  // its commits, then the one checked out, then the rest from the top.
  let main: Branch | null = null
  for (const name of input.mainBranches) {
    for (const row of refRows(refsAt, name)) {
      const branch = take(row, name)
      main ??= branch
    }
  }
  if (headRow !== null) {
    const branch = take(headRow)
    main ??= branch
  }
  for (let row = 0; row < commits.length; row++) take(row)

  // ── Lanes ────────────────────────────────────────────────────────────────

  const last = commits.length - 1
  for (const branch of branches) {
    const bottom = branch.rows[branch.rows.length - 1]
    branch.end = branch.base !== null ? branch.base - 1 : branch.continues ? last : bottom
  }

  // A merge opens the lane of the branch it merged just below itself. One
  // that merged a commit further down a branch gets a lane of its own down
  // to it, unless that commit is the next one on its branch's lane already,
  // under another commit rather than uncommitted changes.
  const joins: { from: number; to: number }[] = []
  const mergeSpans: MergeSpan[] = []
  parentsOf.forEach((parents, row) => {
    for (const hash of parents.slice(1)) {
      const to = parentRow(row, hash)
      if (to === null) {
        if (row < last) mergeSpans.push({ from: row, to: last, continues: true, start: row + 1, end: last, lane: 0 })
        continue
      }
      const branch = branchAt[to]!
      const index = branch.rows.indexOf(to)
      const above = branch.rows[index - 1]
      if (index === 0) {
        branch.start = Math.min(branch.start, row + 1)
        joins.push({ from: row, to })
      } else if (to === row + 1 || (above < row && !(input.workingTree && above === 0))) {
        joins.push({ from: row, to })
      } else {
        mergeSpans.push({ from: row, to, continues: false, start: row + 1, end: to - 1, lane: 0 })
      }
    }
  })

  // Each takes the leftmost lane free for all its rows, from the top; the
  // main branch's is kept free above it too.
  const spans: Span[] = [...branches.filter((branch) => branch !== main), ...mergeSpans]
  spans.sort((a, b) => a.start - b.start)
  const takenUntil: number[] = main ? [Infinity] : []
  for (const span of spans) {
    let lane = takenUntil.findIndex((end) => end < span.start)
    if (lane === -1) lane = takenUntil.length
    takenUntil[lane] = span.end
    span.lane = lane
  }

  colorBranches(branches, main, commits)

  // ── Lines ────────────────────────────────────────────────────────────────

  const lines: GraphLine[] = []
  for (const branch of branches) {
    const points: GraphPoint[] = [{ lane: branch.lane, row: branch.start }]
    if (branch.end > branch.start) points.push({ lane: branch.lane, row: branch.end })
    if (branch.base !== null) points.push({ lane: branchAt[branch.base]!.lane, row: branch.base })
    else if (branch.continues) points.push({ lane: branch.lane, row: last + 0.5 })
    const changes = input.workingTree && branch.rows[0] === 0
    if (changes && branch.rows.length > 1) {
      // Only the line from the changes down to HEAD is dashed.
      const headPoint = { lane: branch.lane, row: branch.rows[1] }
      addLine(lines, branch.color, [points[0], headPoint], true)
      addLine(lines, branch.color, [headPoint, ...points.filter((p) => p.row > headPoint.row)], false)
    } else {
      addLine(lines, branch.color, points, changes)
    }
  }
  for (const { from, to } of joins) {
    const branch = branchAt[to]!
    addLine(lines, branch.color, [{ lane: branchAt[from]!.lane, row: from }, { lane: branch.lane, row: from + 1 }], false)
  }
  for (const span of mergeSpans) {
    const from = branchAt[span.from]!
    const to = span.continues ? null : branchAt[span.to]!
    addLine(lines, (to ?? from).color, [
      { lane: from.lane, row: span.from },
      { lane: span.lane, row: span.start },
      { lane: span.lane, row: span.end },
      to ? { lane: to.lane, row: span.to } : { lane: span.lane, row: last + 0.5 },
    ], false)
  }

  return {
    laneCount: Math.max(1, takenUntil.length),
    nodes: commits.map((_, row) => ({
      lane: branchAt[row]!.lane,
      color: branchAt[row]!.color,
      kind: input.workingTree && row === 0 ? 'working' : parentsOf[row].length > 1 ? 'merge' : 'commit',
      head: row === headRow,
    })),
    lines,
    bands: branches.flatMap((branch) => {
      const rows = input.workingTree ? branch.rows.filter((row) => row !== 0) : branch.rows
      return rows.length ? [{ lane: branch.lane, color: branch.color, from: rows[0], to: rows[rows.length - 1] }] : []
    }),
  }
}

// A branch's colour comes from its name, or from its first commit for one
// whose name is gone, so it keeps it as history grows. It gives way to
// another only beside a branch that has it already.
function colorBranches(branches: Branch[], main: Branch | null, commits: GraphCommit[]) {
  const colored: Branch[] = []
  const byName = new Map<string, number>()
  if (main?.name) byName.set(main.name, MAIN_COLOR)
  for (const branch of [...branches].sort((a, b) => a.start - b.start)) {
    const own = branch === main ? MAIN_COLOR : branch.name ? byName.get(branch.name) : undefined
    if (own !== undefined) {
      branch.color = own
    } else {
      const beside = new Set(colored.filter((other) => other.end >= branch.start - 1).map((other) => other.color))
      const start = hashText(branch.name || commits[branch.rows[branch.rows.length - 1]].hash) % (GRAPH_COLORS - 1)
      branch.color = start + 1
      for (let step = 0; step < GRAPH_COLORS - 1; step++) {
        const color = ((start + step) % (GRAPH_COLORS - 1)) + 1
        if (beside.has(color)) continue
        branch.color = color
        break
      }
      if (branch.name) byName.set(branch.name, branch.color)
    }
    colored.push(branch)
  }
}

function addLine(lines: GraphLine[], color: number, points: GraphPoint[], dashed: boolean) {
  const distinct = points.filter((p, i) => i === 0 || p.row !== points[i - 1].row || p.lane !== points[i - 1].lane)
  if (distinct.length > 1) lines.push({ color, points: distinct, dashed })
}

// The rows a branch's refs are on: the local one first, then its copies on
// remotes, which may be ahead of it.
function refRows(refsAt: Map<number, GraphRef[]>, name: string): number[] {
  const rows: { row: number; remote: boolean }[] = []
  for (const [row, refs] of refsAt) {
    for (const ref of refs) if (branchName(ref) === name) rows.push({ row, remote: !!ref.remote })
  }
  return rows.sort((a, b) => Number(a.remote) - Number(b.remote) || a.row - b.row).map(({ row }) => row)
}

function branchName(ref: GraphRef): string {
  return ref.remote ? ref.remoteBranch || ref.name : ref.name
}

function tipName(refs: GraphRef[] | undefined): string {
  const ref = refs?.find((r) => !r.remote) ?? refs?.[0]
  return ref ? branchName(ref) : ''
}

function hashText(text: string): number {
  let hash = 0
  for (let i = 0; i < text.length; i++) hash = (Math.imul(hash, 31) + text.charCodeAt(i)) >>> 0
  return hash
}

// A line as an SVG path, curving where it changes lanes.
export function graphLinePath(points: GraphPoint[], x: (lane: number) => number, y: (row: number) => number): string {
  return points.map((point, i) => {
    const [px, py] = [x(point.lane), y(point.row)]
    if (i === 0) return `M ${px} ${py}`
    const before = points[i - 1]
    if (before.lane === point.lane) return `V ${py}`
    const middle = (y(before.row) + py) / 2
    return `C ${x(before.lane)} ${middle} ${px} ${middle} ${px} ${py}`
  }).join(' ')
}
