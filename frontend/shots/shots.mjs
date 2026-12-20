#!/usr/bin/env node
// Renders devpad's real frontend on a mocked API and saves a screenshot of
// every screen, to look at what a change to the UI does on all of them.
//
//   npm run shots -- [--only <substring>[,…]] [--theme <id>[,…]] [--out <dir>]
//                    [--base <url>] [--list]
//
// It needs a browser, once:  npx playwright-core install chromium-headless-shell
//
// The script starts a Vite dev server of its own, without the proxy to a
// devpad, so nothing the page asks for reaches a real one: every /api request
// is answered here (mock/api.mjs, its data in mock/*.mjs), and the run ends by
// listing the requests nothing answered and what each page logged as an
// error. --base uses a dev server that is already running instead.
//
// The screens are in screens.mjs. Files are named
// <theme>-<screen>[-<part>].png and go to shots/out/, which git ignores,
// unless --out names another directory. Both Modern themes are rendered
// unless --theme names others; phone screens only in the first.

import { existsSync, mkdirSync, readFileSync, readdirSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'
import { createMockApi } from './mock/api.mjs'
import { NOW } from './mock/world.mjs'
import { terminalSession } from './mock/terminal.mjs'
import { SCREENS, THEMES } from './screens.mjs'

const HERE = dirname(fileURLToPath(import.meta.url))
const FRONTEND = resolve(HERE, '..')
const USAGE = 'usage: npm run shots -- [--only <substring>[,…]] [--theme <id>[,…]] [--out <dir>] [--base <url>] [--list]'

// ── Arguments ──────────────────────────────────────────────────────────────

function parseArgs(argv) {
  const args = { out: join(HERE, 'out'), only: [], base: null, themes: null, list: false }
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i]
    const value = () => {
      const v = argv[++i]
      if (v === undefined) fail(`${a} needs a value`)
      return v
    }
    if (a === '--out') args.out = resolve(value())
    else if (a === '--only') args.only.push(...value().split(',').filter(Boolean))
    else if (a === '--base') args.base = value().replace(/\/$/, '')
    else if (a === '--theme') args.themes = value().split(',').filter(Boolean)
    else if (a === '--list') args.list = true
    else if (a === '-h' || a === '--help') {
      console.log(USAGE)
      process.exit(0)
    } else fail(`unknown argument ${a}\n${USAGE}`)
  }
  return args
}

function fail(message) {
  console.error(`shots: ${message}`)
  process.exit(2)
}

/** The themes the app has, read from where it defines them. */
function appThemes() {
  const css = readFileSync(join(FRONTEND, 'src/assets/styles/themes.css'), 'utf8')
  return [...css.matchAll(/^\[data-theme='([\w-]+)'\]/gm)].map((m) => m[1])
}

// ── Dev server ─────────────────────────────────────────────────────────────

/**
 * Starts a Vite dev server for the frontend on the first free port from
 * 5199, configured as vite.config.ts says except that it proxies nothing: a
 * request the mock doesn't answer must never reach a devpad running here.
 */
async function startVite() {
  const { createServer, loadConfigFromFile } = await import('vite')
  const loaded = await loadConfigFromFile({ command: 'serve', mode: 'development' }, join(FRONTEND, 'vite.config.ts'), FRONTEND)
  if (!loaded) fail(`cannot read ${join(FRONTEND, 'vite.config.ts')}`)
  const server = await createServer({
    ...loaded.config,
    root: FRONTEND,
    configFile: false,
    clearScreen: false,
    logLevel: 'warn',
    server: { ...loaded.config.server, proxy: undefined, host: '127.0.0.1', port: 5199, strictPort: false, open: false },
  })
  await server.listen()
  const base = server.resolvedUrls?.local[0]?.replace(/\/$/, '')
  if (!base) fail('the dev server started without an address')
  return { base, close: () => server.close() }
}

async function checkServer(base) {
  try {
    const res = await fetch(base, { signal: AbortSignal.timeout(5000) })
    const html = await res.text()
    if (!res.ok || !html.includes('/src/main.ts')) throw new Error(`it answered ${res.status}, but not with devpad's index.html`)
  } catch (e) {
    fail(`the dev server at ${base} isn't reachable (${e.cause?.code ?? e.message}).\n  Leave --base out and the script starts one itself.`)
  }
}

// ── Browser ────────────────────────────────────────────────────────────────

// Chromium needs shared libraries that a machine without a desktop often
// lacks (libatk, libgbm, libasound, libXcomposite and the like). With root,
// `npx playwright-core install-deps chromium` installs them. Without it, the
// distribution's packages can be unpacked under shots/.libs/, which git
// ignores and which is searched here. On Ubuntu 24.04:
//   mkdir -p shots/.libs/debs && cd shots/.libs/debs
//   apt-get download libatk1.0-0t64 libatk-bridge2.0-0t64 libatspi2.0-0t64 libxcomposite1 \
//     libxdamage1 libxfixes3 libxrandr2 libgbm1 libasound2t64 libxi6 libxrender1
//   for d in *.deb; do dpkg -x "$d" ..; done
function browserEnv() {
  const lib = join(HERE, '.libs/usr/lib')
  if (!existsSync(lib)) return process.env
  // The libraries are in a directory named for the machine (x86_64-linux-gnu).
  const dirs = [lib, ...readdirSync(lib).map((name) => join(lib, name))]
  return { ...process.env, LD_LIBRARY_PATH: [...dirs, process.env.LD_LIBRARY_PATH].filter(Boolean).join(':') }
}

async function launchBrowser() {
  try {
    return await chromium.launch({ env: browserEnv() })
  } catch (e) {
    fail(
      `the browser didn't start:\n${String(e.message ?? e).trim()}\n\n` +
        '  The browser is installed with:  npx playwright-core install chromium-headless-shell\n' +
        '  For a shared library it says is missing, see browserEnv in shots/shots.mjs.',
    )
  }
}

const DEVICES = {
  desktop: { viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 },
  phone: {
    viewport: { width: 390, height: 844 },
    deviceScaleFactor: 3,
    isMobile: true,
    hasTouch: true,
    userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1',
  },
}

// ── One screen ─────────────────────────────────────────────────────────────

async function renderScreen(context, screen, theme, args, report) {
  const label = `${theme}-${screen.name}`
  const page = await context.newPage()
  const api = createMockApi({ theme, ...(screen.api ?? {}) })
  const errors = []
  const written = []

  page.on('console', (msg) => {
    if (msg.type() !== 'error') return
    const text = msg.text()
    // The mock answers 401 for the signed-out screen and 404 for files a change adds; the browser logs both.
    if (/Failed to load resource: the server responded with a status of (401|404)/.test(text)) return
    // The phone says it is Safari, so Monaco works around WebKit's clipboard on each click: it hands
    // clipboard.write a promise and cancels the last one. Safari refuses that write quietly; Chromium,
    // which this is, rejects it with the cancellation, and Monaco logs it.
    if (screen.device === 'phone' && /^%c\s+ERR color: \S+ Canceled: Canceled$/.test(text.split('\n')[0])) return
    errors.push(text.split('\n')[0].slice(0, 300))
  })
  page.on('pageerror', (err) => errors.push(`uncaught: ${String(err.message ?? err).split('\n')[0].slice(0, 300)}`))

  // Requests in flight, for settle(). The IDE polls and long-polls for as
  // long as it is open, so "no requests for a while" never comes: a long
  // poll (one that says how long it may wait) is not waited for.
  const pending = new Set()
  page.on('request', (request) => {
    if (!/[?&]wait_ms=[1-9]/.test(request.url())) pending.add(request)
  })
  page.on('requestfinished', (request) => pending.delete(request))
  page.on('requestfailed', (request) => pending.delete(request))
  pendingRequests.set(page, pending)

  await page.route(
    (url) => url.pathname.startsWith('/api/'),
    async (route) => {
      const request = route.request()
      let body = null
      try {
        body = request.postDataJSON()
      } catch {
        body = null
      }
      try {
        const answer = await api.handle(request.method(), request.url(), body)
        await route.fulfill({ status: answer.status, contentType: answer.contentType, body: answer.body })
      } catch (e) {
        // The page closed while a long poll waited; nothing to answer.
        if (!page.isClosed()) errors.push(`mock failed for ${request.method()} ${new URL(request.url()).pathname}: ${e.message}`)
      }
    },
  )

  // The file watcher only needs to stay open; the terminal plays a session.
  await page.routeWebSocket(/\/api\/workspaces\/\d+\/watch$/, () => {})
  await page.routeWebSocket(/\/api\/workspaces\/\d+\/terminal$/, (ws) => {
    let sent = false
    ws.onMessage((message) => {
      // The app sends its size once the socket opens; answer with the session.
      if (sent || typeof message !== 'string' || !message.includes('"resize"')) return
      sent = true
      const { cols } = JSON.parse(message)
      ws.send(terminalSession(cols))
    })
  })

  // Vite reloads the page when a source file it can't hot-swap changes, or
  // when it first optimises a dependency. A shot taken across a reload shows
  // a page the script didn't drive, so the screen starts again instead.
  let loads = 0
  let expectedLoads = 0
  page.on('load', () => loads++)
  const reloaded = () => loads !== expectedLoads

  const shot = async (part = '', options = {}) => {
    await settle(page)
    if (reloaded()) throw new Reloaded()
    const file = join(args.out, `${label}${part ? `-${part}` : ''}.png`)
    await page.screenshot({ path: file, fullPage: options.fullPage ?? false, animations: 'disabled', caret: 'hide' })
    if (reloaded()) throw new Reloaded()
    written.push(file)
    console.log(`wrote ${file}`)
  }
  const goto = async (path) => {
    await context.clock.setSystemTime(NOW)
    await gotoApp(page, args.base + path)
    expectedLoads = loads
  }

  const started = Date.now()
  for (let attempt = 1; ; attempt++) {
    try {
      await screen.run({ page, shot, goto, base: args.base, theme })
      break
    } catch (e) {
      if ((e instanceof Reloaded || reloaded()) && attempt < 4) {
        console.log(`  ${label}: the dev server reloaded the page; starting the screen again (attempt ${attempt + 1})`)
        errors.length = 0
        await page.waitForTimeout(500)
        continue
      }
      errors.push(`screen failed: ${String(e.message ?? e).split('\n')[0]}`)
      // Keep what the page looked like when it failed, to see why.
      try {
        const file = join(args.out, `${label}-FAILED.png`)
        await page.screenshot({ path: file })
        console.log(`wrote ${file}  (the screen's script failed; see the errors below)`)
      } catch {
        // The page is gone.
      }
      break
    }
  }
  report.push({ label, written: [...new Set(written)], errors, unmocked: [...api.unmocked.entries()], ms: Date.now() - started })
  if (process.env.SHOTS_TIMING) console.log(`  ${label}: ${((Date.now() - started) / 1000).toFixed(1)}s`)
  await page.close()
}

class Reloaded extends Error {
  constructor() {
    super('the dev server reloaded the page')
  }
}

async function gotoApp(page, url) {
  await page.goto(url, { waitUntil: 'load' })
  await page.waitForSelector('#app > *', { timeout: 30_000 })
}

const pendingRequests = new WeakMap()

/**
 * Waits for the page to come to rest: no request in flight for a moment
 * (but for long polls), fonts loaded, and two frames painted.
 */
export async function settle(page) {
  const pending = pendingRequests.get(page) ?? new Set()
  const deadline = Date.now() + 8000
  let quietSince = null
  while (Date.now() < deadline) {
    if (pending.size > 0) quietSince = null
    else quietSince ??= Date.now()
    if (quietSince !== null && Date.now() - quietSince >= 400) break
    await new Promise((r) => setTimeout(r, 50))
  }
  await page.evaluate(async () => {
    await document.fonts.ready
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))
  })
  // Fonts a late stylesheet asked for.
  await page.evaluate(() => document.fonts.ready)
  await page.waitForTimeout(150)
}

// ── Main ───────────────────────────────────────────────────────────────────

const args = parseArgs(process.argv.slice(2))

if (args.list) {
  for (const s of SCREENS) console.log(`${s.name}${s.device === 'phone' ? '  (phone, first theme only)' : ''}`)
  process.exit(0)
}

const themes = args.themes ?? THEMES
const known = appThemes()
const unknown = themes.filter((id) => !known.includes(id))
if (unknown.length > 0) fail(`the app has no theme ${unknown.join(', ')}; it has ${known.join(', ')}`)
const selected = SCREENS.filter((s) => args.only.length === 0 || args.only.some((o) => s.name.includes(o)))
if (selected.length === 0) fail(`no screen matches --only ${args.only.join(',')}; see --list`)

let vite = null
if (args.base) await checkServer(args.base)
else {
  vite = await startVite()
  args.base = vite.base
  console.log(`dev server at ${vite.base}`)
}
mkdirSync(args.out, { recursive: true })

const browser = await launchBrowser()
const report = []

try {
  for (const device of ['desktop', 'phone']) {
    const screens = selected.filter((s) => (s.device ?? 'desktop') === device)
    if (screens.length === 0) continue
    for (const theme of device === 'phone' ? themes.slice(0, 1) : themes) {
      // One context per theme and device: its HTTP cache makes every page after the first quick.
      const context = await browser.newContext({
        ...DEVICES[device],
        locale: 'en-US',
        timezoneId: 'UTC',
        colorScheme: theme.endsWith('light') ? 'light' : 'dark',
        // Monaco writes its selection to the clipboard when the editor is clicked.
        permissions: ['clipboard-read', 'clipboard-write'],
      })
      // The app reads its theme from localStorage before the first paint.
      await context.addInitScript((id) => {
        try {
          localStorage.clear()
          localStorage.setItem('devpad-theme', id)
        } catch {
          // about:blank has no storage.
        }
      }, theme)
      // The browser's clock starts at the mock's NOW for every screen and
      // then runs as usual, so "5m ago" is the same on every run. (A frozen
      // clock would also freeze what the app animates by Date.now(), such as
      // Monaco's smooth scrolling.)
      await context.clock.install({ time: NOW })
      for (const screen of screens) await renderScreen(context, screen, theme, args, report)
      await context.close()
    }
  }
} finally {
  await browser.close()
  await vite?.close()
}

// ── Report ─────────────────────────────────────────────────────────────────

const total = report.reduce((n, r) => n + r.written.length, 0)
console.log(`\n${total} screenshots in ${args.out}`)

const unmocked = new Map()
for (const r of report) for (const [key, n] of r.unmocked) unmocked.set(key, [...(unmocked.get(key) ?? []), `${r.label}×${n}`])
console.log('\nUnmocked /api requests (answered with {}):')
if (unmocked.size === 0) console.log('  none')
for (const [key, where] of [...unmocked].sort()) console.log(`  ${key}    [${where.join(', ')}]`)

console.log('\nConsole errors:')
const withErrors = report.filter((r) => r.errors.length > 0)
if (withErrors.length === 0) console.log('  none')
for (const r of withErrors) {
  console.log(`  ${r.label}:`)
  for (const e of [...new Set(r.errors)]) console.log(`    ${e}`)
}

const failed = report.filter((r) => r.errors.some((e) => e.startsWith('screen failed')))
if (failed.length > 0) console.log(`\n${failed.length} screen(s) failed: ${failed.map((r) => r.label).join(', ')}`)
// Nothing the dev server or the browser left behind keeps the script alive.
process.exit(failed.length > 0 ? 1 : 0)
