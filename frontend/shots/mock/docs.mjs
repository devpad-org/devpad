// The user docs, built from the repo's real docs/NN-slug.md the way
// internal/docs/page.go parses them (front matter, then sections from
// headings with an explicit {#anchor}, skipping fenced code).

import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

const FILE = /^\d{2}-([a-z0-9]+(?:-[a-z0-9]+)*)\.md$/
const HEADING = /^(#{1,6})[ \t]+(.*?)[ \t]*$/
const ANCHOR = /[ \t]+\{#([a-z0-9]+(?:-[a-z0-9]+)*)\}$/
const FENCE = /^[ \t]{0,3}(```|~~~)/

function parse(slug, data) {
  const page = { slug, title: '', summary: '', admin: false, sections: [], body: '' }
  data = data.replaceAll('\r\n', '\n')
  if (!data.startsWith('---\n')) throw new Error(`${slug}: no front matter`)
  const rest = data.slice(4)
  const cut = rest.indexOf('\n---\n')
  if (cut < 0) throw new Error(`${slug}: front matter not closed`)
  for (const line of rest.slice(0, cut).split('\n')) {
    const colon = line.indexOf(':')
    const key = line.slice(0, colon).trim()
    const value = line.slice(colon + 1).trim()
    if (key === 'title') page.title = value
    else if (key === 'summary') page.summary = value
    else if (key === 'audience') page.admin = value === 'admin'
  }
  page.body = rest.slice(cut + 5).replace(/^\n+/, '')

  let inFence = ''
  for (const line of page.body.split('\n')) {
    const f = FENCE.exec(line)
    if (f) {
      if (inFence === '') inFence = f[1]
      else if (inFence === f[1]) inFence = ''
      continue
    }
    if (inFence) continue
    const h = HEADING.exec(line)
    if (!h || h[1].length === 1) continue
    const a = ANCHOR.exec(h[2])
    if (!a) continue
    page.sections.push({ id: a[1], title: h[2].slice(0, -a[0].length).trim(), level: h[1].length })
  }
  return page
}

/** Every page of the docs under `dir`, in file order. */
export function loadDocs(dir) {
  return readdirSync(dir)
    .filter((name) => FILE.test(name))
    .sort()
    .map((name) => parse(FILE.exec(name)[1], readFileSync(join(dir, name), 'utf8')))
}
