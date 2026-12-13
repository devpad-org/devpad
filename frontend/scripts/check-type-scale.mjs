// Checks that text in the app is only ever set at a step of the type scale,
// the --font-size-* tokens in src/assets/styles/main.css:
//  - the steps are whole pixels on the 14px root, each larger than the one
//    before it, and none is under 11px, the smallest text the UI shows;
//  - every font-size in a stylesheet, a component's styles or an inline style
//    is a step, a token that stands for one (--chat-text and the like, whose
//    every value is a step), or a size relative to the text around it (em,
//    inherit), so a new size is a new step, argued for there, and never a
//    number in a component;
//  - the `font` shorthand, which sets a size too, is only ever `inherit`;
//  - the sizes the editor and the terminals take as numbers are steps;
//  - the few sizes that are not text at all (the root itself, the size iOS
//    needs of a field, a box drawn in em, display type) are listed below, each
//    with its reason, and a listed one that is gone fails too.
//  - letter-spacing is a --tracking-* token of main.css or 0, a label set in
//    capitals takes --tracking-caps, and the few spacings that are something
//    else are listed below like the sizes.
// Run with `npm run check-type-scale` (`npm run build` runs it too); exits
// non-zero on any problem.

import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const src = fileURLToPath(new URL('../src', import.meta.url))
const ROOT_PX = 14
const FLOOR_PX = 11

// Sizes that are not steps, by the file and rule they are in.
const EXCEPTIONS = [
  { file: 'assets/styles/main.css', selector: 'html, body', value: '14px', why: 'the root the steps are measured from' },
  { file: 'assets/styles/main.css', selector: /^input:not\(/, value: '16px !important', why: 'iOS zooms the page on focusing a field under 16px' },
  { file: 'components/project/ProjectModal.vue', selector: '.code-locked', value: '16px', why: 'lines fixed above a field, which follow the size iOS needs of it' },
  { file: 'components/ide/ServiceTile.vue', selector: '.service-tile', value: '1rem', why: "sizes the tile, which is drawn in em, and holds a logo, not text" },
  { file: 'components/ide/WorkspaceServiceCard.vue', selector: '.card-tile', value: '1.05rem', why: 'sizes a service tile, as above' },
  { file: 'components/ide/EditorPanel.vue', selector: '.logo-text', value: '4rem', why: "the empty editor's wordmark, which is a picture" },
  { file: 'views/UsageView.vue', selector: '.stat-hero .stat-value', value: '2rem', why: "display type: the Usage page's one headline figure" },
]

// Letter-spacings that are not a tracking token, by the file and rule they are in.
const TRACKING_EXCEPTIONS = [
  { file: 'components/auth/auth.css', selector: '.form-field .code-input', value: '0.4em', why: 'a one-time code, read and typed digit by digit' },
]

const problems = []
const fail = (message) => problems.push(message)

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    return statSync(path).isDirectory() ? walk(path) : [path]
  })
}

// Comments blanked, so that offsets and line numbers stay those of the file.
const blankComments = (text) => text.replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, ' '))
const lineOf = (text, index) => text.slice(0, index).split('\n').length
const oneLine = (text) => text.trim().replace(/\s+/g, ' ')

const files = walk(src).map((path) => ({ path, name: relative(src, path).replaceAll('\\', '/') }))
const styled = files.filter((f) => /\.(vue|css)$/.test(f.name)).map((f) => ({ ...f, text: blankComments(readFileSync(f.path, 'utf8')) }))
const scripted = files.filter((f) => /\.(vue|ts)$/.test(f.name)).map((f) => ({ ...f, text: readFileSync(f.path, 'utf8') }))

// ── The steps ──────────────────────────────────────────────────────────────

const main = styled.find((f) => f.name === 'assets/styles/main.css')
if (!main) fail('cannot find src/assets/styles/main.css')

// A step's value in pixels on the root: `1rem`, `calc(12rem / 14)` or `12px`.
function stepPx(value) {
  let m
  if ((m = value.match(/^([\d.]+)rem$/))) return Number(m[1]) * ROOT_PX
  if ((m = value.match(/^calc\(\s*([\d.]+)rem\s*\/\s*([\d.]+)\s*\)$/))) return (Number(m[1]) * ROOT_PX) / Number(m[2])
  if ((m = value.match(/^([\d.]+)px$/))) return Number(m[1])
  return NaN
}

const steps = new Map() // token → px
for (const [, name, value] of main?.text.matchAll(/(--font-size-[\w-]+)\s*:\s*([^;]+);/g) ?? []) {
  const px = stepPx(value.trim())
  if (!Number.isInteger(px)) fail(`main.css: ${name} is "${value.trim()}", which is not a whole number of pixels on the ${ROOT_PX}px root`)
  steps.set(name, px)
}
if (steps.size === 0) fail('main.css defines no --font-size-* steps')
{
  const list = [...steps]
  for (let i = 1; i < list.length; i++) {
    if (!(list[i][1] > list[i - 1][1])) fail(`main.css: ${list[i][0]} (${list[i][1]}px) is not larger than ${list[i - 1][0]} (${list[i - 1][1]}px), the step before it`)
  }
  if (list.length && list[0][1] < FLOOR_PX) fail(`main.css: ${list[0][0]} is ${list[0][1]}px, under the ${FLOOR_PX}px floor`)
}
const rootSize = main?.text.match(/html,\s*body\s*\{[^}]*font-size:\s*([^;]+);/)?.[1].trim()
if (rootSize !== `${ROOT_PX}px`) fail(`main.css: the root font-size is ${rootSize ?? 'not set'}, and the steps are worked out for ${ROOT_PX}px`)

// ── Tokens that stand for a step ───────────────────────────────────────────

const isStep = (value) => {
  const m = value.match(/^var\((--font-size-[\w-]+)\)$/)
  return m !== null && steps.has(m[1])
}

// Every value each custom property is given, anywhere.
const definitions = new Map()
for (const f of styled) {
  for (const [, name, value] of f.text.matchAll(/(--[\w-]+)\s*:\s*([^;}]+)[;}]/g)) {
    if (!definitions.has(name)) definitions.set(name, [])
    definitions.get(name).push(value.trim())
  }
}
const standsForStep = (value) => {
  const m = value.match(/^var\((--[\w-]+)\)$/)
  if (!m || m[1].startsWith('--font-size-')) return false
  const values = definitions.get(m[1])
  return values !== undefined && values.every(isStep)
}

// ── Every font-size ────────────────────────────────────────────────────────

const used = new Set() // exceptions that matched something
let checked = 0

for (const f of styled) {
  // The rules of the file, innermost first: a declaration's rule is the one
  // whose braces hold it.
  const rules = [...f.text.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((m) => ({
    selector: oneLine(m[1].replace(/^[\s\S]*<style[^>]*>/, '')),
    start: m.index + m[1].length,
    end: m.index + m[0].length,
  }))
  const ruleAt = (index) => rules.find((r) => index > r.start && index < r.end)

  for (const m of f.text.matchAll(/(?<![\w-])font-size\s*:\s*([^;}"'<]+)/g)) {
    checked++
    const value = oneLine(m[1])
    const bare = value.replace(/\s*!important$/, '')
    if (isStep(bare) || standsForStep(bare) || bare === 'inherit' || bare === '0' || /^[\d.]+em$/.test(bare)) continue
    const selector = ruleAt(m.index)?.selector ?? '(an inline style)'
    const exception = EXCEPTIONS.find((e) => e.file === f.name && e.value === value && (e.selector instanceof RegExp ? e.selector.test(selector) : e.selector === selector))
    if (exception) {
      used.add(exception)
      continue
    }
    const undefinedStep = bare.match(/^var\((--font-size-[\w-]+)\)$/)
    fail(
      `${f.name}:${lineOf(f.text, m.index)}: ${selector} sets font-size: ${value}, ` +
        (undefinedStep ? `and main.css defines no ${undefinedStep[1]}` : 'which is not a step of the type scale (--font-size-*)'),
    )
  }

  for (const m of f.text.matchAll(/(?<![\w-])font\s*:\s*([^;}"'<]+)/g)) {
    if (oneLine(m[1]) !== 'inherit') fail(`${f.name}:${lineOf(f.text, m.index)}: font: ${oneLine(m[1])} sets a size outside the type scale; set font-size to a step instead`)
  }
}

for (const e of EXCEPTIONS) {
  if (!used.has(e)) fail(`${e.file}: ${e.selector} no longer sets font-size: ${e.value} (${e.why}); take it off the list in scripts/check-type-scale.mjs`)
}

// ── Tracking ───────────────────────────────────────────────────────────────

const trackings = new Set([...(main?.text.matchAll(/(--tracking-[\w-]+)\s*:/g) ?? [])].map((m) => m[1]))
if (!trackings.has('--tracking-caps')) fail('main.css defines no --tracking-caps')

for (const f of styled) {
  for (const m of f.text.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const selector = oneLine(m[1].replace(/^[\s\S]*<style[^>]*>/, ''))
    const line = lineOf(f.text, m.index + m[1].length)
    const spacing = m[2].match(/(?<![\w-])letter-spacing\s*:\s*([^;]+)/)?.[1].trim()
    const capitals = /(?<![\w-])text-transform\s*:\s*uppercase/.test(m[2])
    if (capitals && spacing !== 'var(--tracking-caps)') {
      fail(`${f.name}:${line}: ${selector} is set in capitals, so its letter-spacing is var(--tracking-caps), not ${spacing ?? 'the font\'s own'}`)
      continue
    }
    if (spacing === undefined) continue
    checked++
    const token = spacing.match(/^var\((--tracking-[\w-]+)\)$/)?.[1]
    if (token ? trackings.has(token) : spacing === '0') continue
    const exception = TRACKING_EXCEPTIONS.find((e) => e.file === f.name && e.selector === selector && e.value === spacing)
    if (exception) {
      used.add(exception)
      continue
    }
    fail(`${f.name}:${line}: ${selector} sets letter-spacing: ${spacing}, ` + (token ? `and main.css defines no ${token}` : 'which is not a tracking token (--tracking-*)'))
  }
}

for (const e of TRACKING_EXCEPTIONS) {
  if (!used.has(e)) fail(`${e.file}: ${e.selector} no longer sets letter-spacing: ${e.value} (${e.why}); take it off the list in scripts/check-type-scale.mjs`)
}

// ── Sizes given as numbers ─────────────────────────────────────────────────

// Monaco and xterm take their size in pixels.
const stepSizes = new Set(steps.values())
for (const f of scripted) {
  for (const m of f.text.matchAll(/\bfontSize\s*:\s*['"]?([\d.]+)(px)?['"]?/g)) {
    checked++
    if (!stepSizes.has(Number(m[1]))) fail(`${f.name}:${lineOf(f.text, m.index)}: fontSize: ${m[1]} is not a step of the type scale (${[...stepSizes].join(', ')}px)`)
  }
}

if (problems.length > 0) {
  for (const p of problems) console.log(`  FAIL ${p}`)
  console.log(`\n${problems.length} type scale problem${problems.length === 1 ? '' : 's'}`)
  process.exit(1)
}
console.log(`type scale: ok (${checked} sizes and spacings on ${steps.size} steps: ${[...steps.values()].join(', ')}px)`)
