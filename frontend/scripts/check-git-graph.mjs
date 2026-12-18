// Checks src/utils/gitGraph.ts, which lays out the Git graph:
//  - a history with a feature branch, a main branch behind its remote copy
//    and merged branches has the lanes it should: main leftmost, with nothing
//    in its lane above it, each other branch in a lane of its own until the
//    commit it started from;
//  - whatever the history, following the lines down from a commit reaches
//    its parents and no other commit, and lines never cross a commit that
//    isn't on them;
//  - a branch and its remote copies have one colour, and main's is only
//    theirs;
//  - uncommitted changes go on top of HEAD, by a dashed line.
// Run with `npm run check-git-graph` (`npm run build` runs it too); exits
// non-zero on any problem.

import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import ts from 'typescript'

const source = readFileSync(fileURLToPath(new URL('../src/utils/gitGraph.ts', import.meta.url)), 'utf8')
const js = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ES2022, target: ts.ScriptTarget.ES2022 } }).outputText
const { GRAPH_COLORS, MAIN_COLOR, graphLinePath, layoutGitGraph } = await import(`data:text/javascript;base64,${Buffer.from(js).toString('base64')}`)

let failures = 0
function check(ok, message) {
  if (!ok) {
    failures++
    console.log(`✗ ${message}`)
  }
}

const history = (text) => text.trim().split('\n').map((line) => {
  const [hash, ...parents] = line.trim().split(/\s+/)
  return { hash, parents }
})
const lanes = (layout) => layout.nodes.map((node) => node.lane).join(' ')
const local = (name, hash) => ({ name, hash, remote: false })
const remote = (name, hash, on = 'devpad') => ({ name: `${on}/${name}`, hash, remote: true, remoteBranch: name })
const layOut = (commits, refs, options = {}) => layoutGitGraph({ commits, refs, head: '', mainBranches: ['main'], workingTree: false, ...options })

// Follows the lines down from each commit to the next commits they reach.
function checkLines(layout, commits, what) {
  const rows = layout.nodes.length
  const nodeAt = new Map(layout.nodes.map((node, row) => [`${node.lane} ${row}`, row]))
  const steps = new Map()
  const step = (lane, row, next) => {
    const key = `${lane} ${row}`
    steps.set(key, (steps.get(key) ?? new Set()).add(next))
  }
  for (const line of layout.lines) {
    for (let i = 1; i < line.points.length; i++) {
      const [a, b] = [line.points[i - 1], line.points[i]]
      if (a.lane !== b.lane && b.row !== a.row + 1) return `${what}: a line changes lanes over more than a row`
      if (a.lane >= layout.laneCount || b.lane >= layout.laneCount) return `${what}: a line is outside the lanes`
      for (let row = a.row; row < b.row; row++) step(row === a.row ? a.lane : b.lane, row, row + 1 >= rows ? 'below' : `${b.lane} ${row + 1}`)
    }
  }
  const rowOf = new Map(commits.map((commit, row) => [commit.hash, row]))
  for (let row = 0; row < rows; row++) {
    const reached = new Set()
    for (let at of steps.get(`${layout.nodes[row].lane} ${row}`) ?? []) {
      while (at !== 'below' && !nodeAt.has(at)) {
        const next = [...(steps.get(at) ?? [])]
        if (next.length !== 1) return `${what}: the line at ${at} goes ${next.length} ways`
        at = next[0]
      }
      reached.add(at === 'below' ? at : nodeAt.get(at))
    }
    const parents = new Set((commits[row].parents ?? []).map((hash) => rowOf.get(hash) ?? 'below'))
    // A merge on the last row has no row below to show a second line in.
    if (row === rows - 1) continue
    const same = reached.size === parents.size && [...parents].every((parent) => reached.has(parent))
    if (!same) return `${what}: row ${row} reaches ${[...reached]}, not its parents ${[...parents]}`
  }
  return ''
}
const checkReaches = (layout, commits, what) => {
  const problem = checkLines(layout, commits, what)
  check(problem === '', problem)
}

// ── A feature branch beside main, whose remote copy is ahead ───────────────

const commits = history(`
  edd5d0e 5e93cc2
  3476a29 27fd68f e75a8d1
  e75a8d1 03bf4d9
  03bf4d9 47666a4
  47666a4 2b2742e
  2b2742e c8702ba
  c8702ba 27fd68f
  5e93cc2 22d9236
  22d9236 27fd68f
  27fd68f 2d3f7d5 be219cf
  be219cf 459ef68
  459ef68 2a3aa14
  2a3aa14 08a4ce8
  08a4ce8 2d3f7d5
  2d3f7d5 04dffb8 8e47c46
  8e47c46 ddb1235
  ddb1235 04dffb8
  04dffb8 0000001
`)
const feature = 'feature/cross-platform-builds'
const refs = [local(feature, 'edd5d0e'), remote(feature, 'edd5d0e'), remote('main', '3476a29'), local('main', '27fd68f')]
{
  const layout = layOut(commits, refs, { head: 'edd5d0e' })
  check(lanes(layout) === '1 2 3 3 3 3 3 1 1 0 1 1 1 1 0 1 1 0', `each branch has its lane: ${lanes(layout)}`)
  checkReaches(layout, commits, 'a feature branch beside main')
  check(layout.nodes[0].head && layout.nodes.filter((node) => node.head).length === 1, 'HEAD is marked')
  check(layout.nodes.map((node) => (node.kind === 'merge' ? 'm' : '.')).join('') === '.m.......m....m...', 'merges are marked')
  const color = (hash) => layout.nodes[commits.findIndex((commit) => commit.hash === hash)].color
  check(color('27fd68f') === MAIN_COLOR && color('3476a29') === MAIN_COLOR, "main and its remote copy have main's colour")
  check(['edd5d0e', 'e75a8d1', 'be219cf', '8e47c46'].every((hash) => color(hash) !== MAIN_COLOR), "no other branch has main's colour")
  check(color('edd5d0e') !== color('e75a8d1'), 'branches beside each other differ')
  check(layout.bands.some((band) => band.lane === 3 && band.from === 2 && band.to === 6), "a band spans a branch's own commits")
  const fork = layout.lines.find((line) => line.points[0].lane === 2 && line.points[0].row === 1 && line.points.length === 3)
  check(fork && JSON.stringify(fork.points.slice(1)) === '[{"lane":2,"row":8},{"lane":0,"row":9}]', `a branch joins the commit it started from just above it: ${JSON.stringify(fork?.points)}`)
  check(graphLinePath([{ lane: 1, row: 0 }, { lane: 1, row: 2 }, { lane: 0, row: 3 }], (lane) => lane * 10, (row) => row * 20) === 'M 10 0 V 40 C 10 50 0 50 0 60', 'a line curves where it changes lanes')

  // As an agent from before date order lists it.
  const topo = ['edd5d0e', '5e93cc2', '22d9236', ...commits.map((c) => c.hash).filter((h) => !['edd5d0e', '5e93cc2', '22d9236'].includes(h))]
    .map((hash) => commits.find((commit) => commit.hash === hash))
  const inTopo = layOut(topo, refs, { head: 'edd5d0e' })
  check(lanes(inTopo) === '1 1 1 2 3 3 3 3 3 0 1 1 1 1 0 1 1 0', `branches have lanes of their own in topological order: ${lanes(inTopo)}`)
  checkReaches(inTopo, topo, 'topological order')

  // New commits on top leave the colours below them as they were.
  const more = [{ hash: 'fffffff', parents: ['edd5d0e'] }, ...commits]
  const grown = layOut(more, [local(feature, 'fffffff'), ...refs.slice(1)], { head: 'fffffff' })
  check(commits.every((_, row) => grown.nodes[row + 1].color === layout.nodes[row].color), 'colours hold as history grows')
}

// ── Uncommitted changes ────────────────────────────────────────────────────

{
  const changed = [{ hash: '', parents: ['27fd68f'] }, ...commits]
  const layout = layOut(commits, refs, { head: '27fd68f', workingTree: true })
  check(layout.nodes[0].kind === 'working' && layout.nodes[0].lane === 0 && layout.nodes[0].color === MAIN_COLOR, "changes on main go in main's lane")
  const dashed = layout.lines.filter((line) => line.dashed)
  check(dashed.length === 1 && JSON.stringify(dashed[0].points) === '[{"lane":0,"row":0},{"lane":0,"row":10}]', 'a dashed line leads down to HEAD')
  check(layout.bands.every((band) => band.from > 0), "no band takes in uncommitted changes")
  checkReaches(layout, changed, 'changes on main')

  const behind = layOut(commits, refs, { head: '2d3f7d5', workingTree: true })
  check(behind.nodes[0].lane !== 0 && behind.lines.filter((line) => line.dashed).length === 1, "changes on a commit within main go beside it")
  checkReaches(behind, [{ hash: '', parents: ['2d3f7d5'] }, ...commits], 'changes on a commit within main')

  const merged = history('m1 b f1\nb a\nf1 a\na')
  const head = layOut(merged, [local('main', 'm1'), local('f', 'f1')], { head: 'f1', workingTree: true })
  checkReaches(head, [{ hash: '', parents: ['f1'] }, ...merged], 'changes on a merged branch')
  const own = head.lines.find((line) => !line.dashed && line.points[0].row === 1 && line.points.at(-1).row === 3)
  check(own && own.points.at(-1).lane === head.nodes[3].lane, "a merge's line to HEAD is its own, never the dashed one")

  const unborn = layOut([], [], { workingTree: true })
  check(unborn.nodes.length === 1 && unborn.lines.length === 0, 'changes before the first commit stand alone')
}

// ── Other histories ────────────────────────────────────────────────────────

{
  // develop's releases merge into main, from a commit below develop's tip.
  const releases = history('d3 d2\nm2 m1 d1\nd2 d1\nd1 m1\nm1')
  const layout = layOut(releases, [local('main', 'm2'), local('develop', 'd3')], { head: 'd3', mainBranches: ['main', 'develop'] })
  check(layout.nodes[0].lane === layout.nodes[2].lane && layout.nodes[1].lane === 0, `develop and main each have a lane: ${lanes(layout)}`)
  checkReaches(layout, releases, 'a release merge')

  // A branch made from develop leaves develop its own commits.
  const based = history('f1 d1\nd2 d1\nd1 m1\nm1')
  const fromDevelop = layOut(based, [local('main', 'm1'), local('develop', 'd2'), local('f', 'f1')], { head: 'f1', mainBranches: ['main', 'develop'] })
  check(fromDevelop.nodes[1].color === fromDevelop.nodes[2].color && fromDevelop.nodes[0].color !== fromDevelop.nodes[2].color, 'a branch made from develop leaves develop its commits')

  const alone = layOut(history('b a\na'), [local('trunk', 'b')], { head: 'b', mainBranches: [] })
  check(lanes(alone) === '0 0' && alone.laneCount === 1 && alone.nodes[0].color === MAIN_COLOR, 'without a main branch, HEAD has the leftmost lane')
  check(layOut([], []).nodes.length === 0, 'no commits draw nothing')
}

// Random histories, some cut short as by the limit on commits read.
let seed = 1
const random = (n) => (seed = (Math.imul(seed, 1103515245) + 12345) >>> 0) / 2 ** 32 * n | 0
for (let round = 0; round < 3000 && failures === 0; round++) {
  const size = 2 + random(40)
  const all = Array.from({ length: size }, (_, row) => {
    const parents = []
    const count = row === size - 1 ? 0 : [1, 1, 1, 1, 2, 2, 3, 0][random(8)]
    for (let i = 0; i < count; i++) parents.push(`c${row + 1 + random(Math.min(size - row - 1, 1 + random(12)))}`)
    return { hash: `c${row}`, parents: [...new Set(parents)] }
  })
  const shown = all.slice(0, 1 + random(size))
  // A whole hash, as c1 is also the start of c10.
  const at = () => `c${random(size)}`
  const someRefs = [local('main', at()), remote('main', at()), local('develop', at()), local('f', at()), remote('f', at())].filter(() => random(4) > 0)
    .filter((ref) => shown.some((commit) => commit.hash === ref.hash))
  const head = random(4) ? at() : ''
  const workingTree = random(2) === 1
  const layout = layOut(shown, someRefs, { head, workingTree, mainBranches: ['main', 'develop'] })
  const rows = workingTree ? [{ hash: '', parents: head ? [head] : [] }, ...shown] : shown
  const told = `random history ${round}`
  checkReaches(layout, rows, told)
  check(layout.nodes.length === rows.length && layout.nodes.every((node) => node.lane < layout.laneCount && node.color < GRAPH_COLORS), `${told}: every commit has a lane and colour`)
}

if (failures > 0) {
  console.log(`${failures} git graph check(s) failed`)
  process.exit(1)
}
console.log('git graph: ok')
