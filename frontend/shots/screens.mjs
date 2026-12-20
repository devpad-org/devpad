// The screens shots.mjs renders. Each has a name (its file is
// <theme>-<name>[-<part>].png), the mock API options it needs, and a script
// that drives the page and calls shot() once per PNG.
//
//   run({ page, goto, shot })
//     goto(path)                 opens base + path and waits for the app to mount
//     shot(part?, { fullPage })  waits for fonts and quiet, then writes the PNG

export const THEMES = ['modern-dark', 'modern-light']

const PROJECT = '/projects/1'

// ── Helpers ────────────────────────────────────────────────────────────────

/** Opens the project's IDE and waits until its shell has loaded. */
async function openProject(goto, page, query = '') {
  await goto(PROJECT + query)
  await page.waitForSelector('.ide-layout', { timeout: 60_000 })
}

/** Shows one of the IDE's surfaces by its activity bar button. */
async function activity(page, name) {
  await page.click(`.activity-btn--${name}`)
}

/**
 * A full-page shot of a view. The document itself never scrolls: a page's
 * scroller is an inner element, so the viewport grows by what that element
 * hides, the shot is taken, and the viewport goes back. Does nothing for a
 * page that already fits.
 */
async function fullPageShot(page, shot, part = 'full', scroller = null) {
  const size = page.viewportSize()
  // The scroller hiding the most (or the one named), marked so that it is
  // the one measured again after the viewport has grown.
  const hidden = () =>
    page.evaluate((selector) => {
      let el = document.querySelector('[data-shots-scroller]')
      if (!el && selector) el = document.querySelector(selector)
      if (!el) {
        let most = 4
        for (const candidate of document.querySelectorAll('body *')) {
          const overflow = getComputedStyle(candidate).overflowY
          if (overflow !== 'auto' && overflow !== 'scroll') continue
          const extra = candidate.scrollHeight - candidate.clientHeight
          if (extra > most) {
            most = extra
            el = candidate
          }
        }
      }
      if (!el) return 0
      el.setAttribute('data-shots-scroller', '')
      return el.scrollHeight - el.clientHeight
    }, scroller)
  let height = size.height
  // More than once: growing the viewport can reflow the page.
  for (let i = 0; i < 4; i++) {
    const extra = await hidden()
    if (extra <= 1) break
    height = Math.min(height + extra, 15_000)
    await page.setViewportSize({ width: size.width, height })
    await page.waitForTimeout(150)
    if (height === 15_000) break
  }
  await page.evaluate(() => document.querySelector('[data-shots-scroller]')?.removeAttribute('data-shots-scroller'))
  if (height === size.height) return
  await shot(part)
  await page.setViewportSize(size)
  await page.waitForTimeout(150)
}

/** Waits for Monaco to have drawn lines of the file in the active editor. */
async function monacoReady(page, scope = '') {
  await page.waitForSelector(`${scope} .monaco-editor .view-line`, { timeout: 60_000 })
  // Tokenisation and the measured font arrive a moment after the first lines.
  await page.waitForTimeout(600)
}

/** Opens a file through the explorer, expanding the directories on its way. */
async function openFile(page, path) {
  const parts = path.split('/')
  let dir = '/workspace'
  for (const name of parts.slice(0, -1)) {
    dir += `/${name}`
    const row = page.locator(`.tree-dir[title="${dir}"], .tree-dir:has(> .tree-label:text-is("${name}"))`).first()
    const expanded = await page.evaluate((d) => window.__expanded?.has(d) ?? false, dir)
    if (!expanded) {
      await row.click()
      await page.evaluate((d) => (window.__expanded ??= new Set()).add(d), dir)
      await page.waitForTimeout(150)
    }
  }
  await page.locator(`.tree-file:has(> .tree-label:text-is("${parts.at(-1)}"))`).first().click()
}

/** Minimizes the bottom panel (terminal and Run), leaving its tab strip. */
async function minimizeBottom(page) {
  if (await page.locator('.bottom-panel.minimized').count()) return
  await page.click('.bottom-toggle-btn')
  await page.waitForSelector('.bottom-panel.minimized')
}

/** Drags the bottom panel's resize handle so the panel is about `height` px tall. */
async function growBottom(page, height) {
  const handle = await page.locator('.resize-handle--vertical').boundingBox()
  const panel = await page.locator('#ide-terminal-panel').boundingBox()
  if (!handle || !panel) return
  const x = handle.x + handle.width / 2
  const y = handle.y + handle.height / 2
  await page.mouse.move(x, y)
  await page.mouse.down()
  await page.mouse.move(x, y - (height - panel.height), { steps: 8 })
  await page.mouse.up()
  // Off the handle, so it isn't drawn as hovered.
  await page.mouse.move(x, 4)
  await page.waitForTimeout(300)
}

/** Scrolls an element to a position. */
async function scrollTo(page, selector, top) {
  await page.evaluate(([sel, y]) => document.querySelector(sel)?.scrollTo({ top: y === 'end' ? 1e9 : y }), [selector, top])
  await page.waitForTimeout(200)
}

/** Scrolls the active Monaco editor so `line` is about its first line. */
async function scrollEditorTo(page, line) {
  // Monaco draws only the lines in view, so it is scrolled as a user would: by
  // wheel. It moves a fixed distance for each wheel event, whatever the event's
  // delta, so the first event measures that distance and the rest make it up.
  const box = await page.locator('.monaco-editor .overflow-guard').first().boundingBox()
  const scrolled = () =>
    page.evaluate(() => -parseFloat(document.querySelector('.monaco-editor .lines-content')?.style.top || '0'))
  const lineHeight = await page.evaluate(
    () => document.querySelector('.monaco-editor .view-line')?.getBoundingClientRect().height || 21,
  )
  const target = (line - 1) * lineHeight
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
  const before = await scrolled()
  await page.mouse.wheel(0, 100)
  await page.waitForTimeout(400)
  const step = (await scrolled()) - before
  if (step > 0) {
    const more = Math.max(0, Math.round((target - before - step) / step))
    for (let i = 0; i < more; i++) {
      await page.mouse.wheel(0, 100)
      await page.waitForTimeout(15)
    }
  }
  // Its smooth scrolling takes a moment to arrive.
  await page.waitForTimeout(700)
  await page.mouse.move(box.x + box.width / 2, 4)
}

// ── Screens ────────────────────────────────────────────────────────────────

export const SCREENS = [
  {
    name: 'login',
    api: { signedOut: true },
    async run({ page, goto, shot }) {
      await goto('/login')
      await page.waitForSelector('input')
      await shot()
    },
  },
  {
    name: 'home',
    async run({ page, goto, shot }) {
      await goto('/')
      await page.waitForSelector('.project-card')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'inbox',
    async run({ page, goto, shot }) {
      await goto('/inbox')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'usage',
    async run({ page, goto, shot }) {
      await goto('/usage')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'docs',
    async run({ page, goto, shot }) {
      await goto('/docs/pipelines')
      await page.waitForSelector('h1')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  ...[
    ['settings-appearance', '/settings/appearance'],
    ['settings-ai-keys', '/settings/ai/keys'],
    ['settings-ai-models', '/settings/ai/models'],
    ['settings-ai-budgets', '/settings/ai/budgets'],
    ['settings-ai-pricing', '/settings/ai/pricing'],
    ['settings-git', '/settings/git'],
    ['settings-security', '/settings/security'],
    ['settings-forges', '/settings/forges'],
  ].map(([name, path]) => ({
    name,
    async run({ page, goto, shot }) {
      await goto(path)
      await page.waitForSelector('.settings-content')
      await shot()
      await fullPageShot(page, shot)
    },
  })),
  {
    name: 'admin',
    async run({ page, goto, shot }) {
      await goto('/admin')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  // ── The project's IDE ────────────────────────────────────────────────────
  // Project surfaces are shot with the bottom panel minimized, so the surface
  // has the room; the terminal has screens of its own.
  {
    name: 'project-overview',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'project')
      await page.waitForSelector('.overview .hero-name')
      await minimizeBottom(page)
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'project-tasks',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'tasks')
      await page.waitForSelector('.task-surface .list-row')
      await minimizeBottom(page)
      await shot()
      await page.click('.task-surface .filter:has-text("All")')
      await shot('all')
    },
  },
  {
    name: 'project-task-detail',
    async run({ page, goto, shot }) {
      await openProject(goto, page, '?task=103')
      await page.waitForSelector('[role="dialog"]')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'project-issues',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'tasks')
      await minimizeBottom(page)
      await page.click('.task-surface .view-switch .segment:has-text("Issues")')
      await page.waitForSelector('.task-surface :text("#482")')
      await shot()
    },
  },
  {
    name: 'project-merge-requests',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'merge-requests')
      await minimizeBottom(page)
      await shot()
    },
  },
  {
    name: 'project-pipelines',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'pipelines')
      await page.waitForSelector('.pipelines-surface .pl-row')
      await minimizeBottom(page)
      await shot()
      // A failed pipeline, with its failing job's output open (it opens by
      // itself when the pipeline is picked; otherwise open it).
      await page.click('.pipelines-surface .pl-row:has-text("#46")')
      const testJob = page.locator('.pipelines-surface .job:has(.job-name:text-is("test"))')
      await testJob.waitFor()
      await page.waitForTimeout(400)
      if (!(await testJob.evaluate((el) => el.classList.contains('open')))) await testJob.locator('.job-head').click()
      await page.waitForSelector('.pipelines-surface .job.open .job-log')
      await shot('job-output')
    },
  },
  {
    name: 'project-agents',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'agents')
      await shot()
    },
  },
  {
    name: 'project-branches',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'project')
      await page.click('button:has-text("Manage branches")')
      await page.waitForSelector('[role="dialog"]')
      await shot()
    },
  },

  // ── The workspace: editor, git, chat, terminal ───────────────────────────
  {
    name: 'ide-editor',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'explorer')
      await page.waitForSelector('.tree-item')
      // Three tabs, and a tree open three levels deep.
      await openFile(page, 'README.md')
      await openFile(page, 'tools/seed/main.go')
      await openFile(page, 'src/components/checkout/validation.ts')
      await page.click('.editor-tab.active .tab-close')
      await openFile(page, 'src/utils/orderFilters.ts')
      await monacoReady(page)
      // Monaco's TypeScript worker underlines the '@/…' import it can't resolve
      // a moment after the file opens; wait for it, so every run shows the same.
      await page.waitForSelector('.monaco-editor .squiggly-error', { timeout: 15_000 }).catch(() => {})
      await shot()

      // The same file with the bottom panel minimized, further down, where
      // the operators sit in code rather than in the header comment.
      await minimizeBottom(page)
      await scrollEditorTo(page, 42)
      await shot('code')

      await page.click('.editor-tab:has-text("README.md")')
      await monacoReady(page)
      await shot('markdown')

      await page.click('.editor-tab:has-text("main.go")')
      await monacoReady(page)
      await shot('go')
    },
  },
  {
    name: 'ide-git',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'git')
      await page.waitForSelector('.git-graph-panel .commit-row')
      await shot()

      await minimizeBottom(page)
      await shot('graph')

      // A working-tree change in the diff viewer.
      await page.click('.git-panel .git-file:has-text("orders.ts")')
      await monacoReady(page, '.diff-shell')
      await shot('diff')

      // A commit: its card and files in the side panel, one of them diffed.
      await page.click('.git-graph-panel button[title="Close diff"]')
      await page.click('.git-graph-panel .commit-row:has-text("Load order history") .commit-card')
      await page.waitForSelector('.git-panel .git-commit-card')
      await shot('commit')
      await page.click('.git-panel .git-file:has-text("usePagination.ts")')
      await monacoReady(page, '.diff-shell')
      await page.click('.git-graph-panel .diff-layout-toggle')
      await page.waitForTimeout(500)
      await shot('commit-diff-inline')
    },
  },
  {
    name: 'ide-chat',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      const RUNS = '.ide-ai-side-panel'
      await page.waitForSelector(`${RUNS} .run-row`)
      // Opens the conversation's latest run, which reads its history and then
      // its reply as events, so the reply's work shows unfolded.
      await page.click(`${RUNS} .run-row:has-text("Makes sense. Fix it")`)
      await page.waitForSelector('.agent-body .turn .prose h2')
      // Back to the chat itself, with its message box, on that transcript.
      await page.click('button:has-text("Continue conversation")')
      await page.waitForSelector('.agent-panel textarea')
      await minimizeBottom(page)
      await scrollTo(page, '.agent-body', 0)
      await shot()
      // The reply's work: a group of reads, an edit's diff and a command's output, opened.
      const reply = page.locator('.agent-body .turn').last()
      for (const row of ['Read 3 files', 'Edited', 'Ran']) await reply.locator(`.step-row:has-text("${row}")`).first().click()
      await reply.locator('.steps').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await page.waitForTimeout(200)
      await shot('steps')
      for (const row of ['Read 3 files', 'Edited', 'Ran']) await reply.locator(`.step-row:has-text("${row}")`).first().click()
      // The answer's Markdown, a screen at a time.
      await reply.locator('.prose h1').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await page.waitForTimeout(200)
      await shot('markdown')
      await reply.locator('.prose pre').first().evaluate((el) => el.scrollIntoView({ block: 'center' }))
      await page.waitForTimeout(200)
      await shot('code')
      await scrollTo(page, '.agent-body', 'end')
      await shot('end')
      await fullPageShot(page, shot, 'full', '.agent-body')
    },
  },
  {
    name: 'ide-terminal',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'explorer')
      await page.waitForSelector('.xterm-screen')
      await growBottom(page, 560)
      await shot()
      await page.click('.bottom-tab:has-text("Run")')
      await page.waitForSelector('.run-panel .run-row')
      await shot('run')
    },
  },
  {
    name: 'ide-services',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'services')
      await minimizeBottom(page)
      await shot()
    },
  },
  {
    name: 'ide-info',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await activity(page, 'info')
      await minimizeBottom(page)
      await shot()
    },
  },

  // ── A merge request ──────────────────────────────────────────────────────
  {
    name: 'mr',
    async run({ page, goto, shot }) {
      await openProject(goto, page, '?mr=1')
      await page.waitForSelector('.mr-modal .tabbar')
      await page.waitForSelector('.mr-modal .description')
      await shot('overview')
      for (const [part, selector] of [['merge', '.mr-modal .merge-card, .mr-modal #mr-pipeline-card'], ['pipeline', '.mr-modal #mr-pipeline-card'], ['activity', '.mr-modal .activity']]) {
        await page.locator(selector).first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
        await page.waitForTimeout(200)
        await shot(part)
      }
      await page.locator('.mr-modal .review-card').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await shot('review')
      await fullPageShot(page, shot, 'overview-full')
      await page.click('.mr-modal .tab:has-text("Changes")')
      // A file with review threads on its lines.
      await page.click('.mr-modal .file-tree .tree-file:has-text("orders.ts")')
      await monacoReady(page, '.mr-modal')
      await shot('changes')
      await page.click('.mr-modal .file-tree .tree-file:has-text("OrderHistory.vue")')
      await monacoReady(page, '.mr-modal')
      await page.waitForTimeout(400)
      await shot('changes-vue')
    },
  },

  // ── Phone (390×844 at 3x, in the first theme only) ──────────────────────
  {
    name: 'phone-home',
    device: 'phone',
    async run({ page, goto, shot }) {
      await goto('/')
      await page.waitForSelector('.project-card')
      await shot()
      await fullPageShot(page, shot)
    },
  },
  {
    name: 'phone-project',
    device: 'phone',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      // A phone opens a project on what needs you.
      await page.waitForSelector('.mobile-tabbar')
      await shot()
      await page.click('.mobile-tab--tasks')
      await page.waitForSelector('.task-surface')
      await shot('tasks')
      await page.click('.mobile-tab--merge-requests')
      await shot('merge-requests')
      await page.click('.mobile-tab--more')
      await page.waitForSelector('#ide-more-sheet')
      await shot('more')
      await page.click('#ide-more-sheet .more-item:has-text("Project")')
      await page.waitForSelector('.overview .hero-name')
      await shot('overview')
    },
  },
  {
    name: 'phone-task',
    device: 'phone',
    async run({ page, goto, shot }) {
      await openProject(goto, page, '?task=103')
      await page.waitForSelector('[role="dialog"]')
      await shot()
    },
  },
  {
    name: 'phone-mr',
    device: 'phone',
    async run({ page, goto, shot }) {
      await openProject(goto, page, '?mr=1')
      await page.waitForSelector('.mr-modal .description')
      await shot()
    },
  },
  {
    name: 'phone-ide-chat',
    device: 'phone',
    async run({ page, goto, shot }) {
      await openProject(goto, page)
      await page.waitForSelector('.mobile-tabbar')
      await page.click('.mobile-tab--ai')
      await page.waitForSelector('.agent-panel')
      // The runs are a drawer on a phone.
      await page.click('.titlebar-toggle[title="Agent runs"]')
      await page.click('.ide-ai-side-panel .run-row:has-text("Makes sense. Fix it")')
      await page.waitForSelector('.agent-body .turn .prose h2')
      await page.click('button:has-text("Continue conversation")')
      await page.waitForSelector('.agent-panel textarea')
      await scrollTo(page, '.agent-body', 0)
      await shot()
      const reply = page.locator('.agent-body .turn').last()
      await reply.locator('.prose h1').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await page.waitForTimeout(200)
      await shot('markdown')
      await reply.locator('.prose table').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await page.waitForTimeout(200)
      await shot('table')
      await reply.locator('.prose pre').first().evaluate((el) => el.scrollIntoView({ block: 'start' }))
      await page.waitForTimeout(200)
      await shot('code')
    },
  },
  {
    name: 'phone-docs',
    device: 'phone',
    async run({ page, goto, shot }) {
      await goto('/docs/pipelines')
      await page.waitForSelector('h1')
      await shot()
      await fullPageShot(page, shot)
    },
  },
]
