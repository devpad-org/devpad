// Checks src/utils/gitResult.ts and src/utils/gitCopy.ts, which turn what a
// git action did into what the IDE does and says about it:
//  - the outcome, the reason and whether files reload come from the result's
//    fields, never from git's output, which a notice only shows;
//  - a result from an agent older than outcomes reads as done or failed, and
//    reloads files after any action that can write them;
//  - HEAD has moved only when an action that can move it did something;
//  - a request that failed without a result may have run, unless by a 4xx, and
//    then it may have done all its action can;
//  - an action that failed keeps unsaved changes in the files it reloads,
//    unless HEAD moved all the same, and a switch to a project branch that
//    git failed part-way reloads them too;
//  - one stopped as its time ran out says so, and that files may have
//    changed where they reload, even where it left a rebase or merge stopped;
//  - each outcome's notice: done and unchanged say the caller's words, a
//    stopped rebase, merge, cherry-pick or revert says what it waits for, a
//    refusal says why, and a failure shows git's output beneath the
//    caller's words;
//  - a rebase that paused, with no commit half-applied, never asks for
//    conflicts to be resolved, and one git stopped on an error shows it;
//  - a rebase that can't go on, with nothing left to resolve, says why
//    rather than asking for Continue, and one whose Continue begins its step
//    again says to discard what git had changed for it, not to commit it;
//  - a rebase stopped before its first commit asks only for Abort;
//  - a skip at a paused rebase is blocked even by an agent older than its
//    refusal there;
//  - a checkout, or a switch to a project branch, whose post-checkout hook
//    failed says it switched, and shows what the hook said until it is
//    dismissed, and a new branch's refreshes history, though HEAD's commit
//    is where it was;
//  - checking out an agent's branch says whether the workspace got it new or
//    switched to its own copy, and when that copy isn't the agent's;
//  - every reason has its sentence, and one this IDE predates falls back to
//    the agent's own.
// Run with `npm run check-git-results` (`npm run build` runs it too); exits
// non-zero on any problem.

import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import ts from 'typescript'

const dir = mkdtempSync(join(tmpdir(), 'devpad-git-results-'))
const sources = {}
for (const [name, path] of [['gitCopy', 'utils/gitCopy'], ['gitResult', 'utils/gitResult'], ['client', 'api/client']]) {
  const source = readFileSync(fileURLToPath(new URL(`../src/${path}.ts`, import.meta.url)), 'utf8')
  sources[name] = source
  const js = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ES2022, target: ts.ScriptTarget.ES2022 } }).outputText
  writeFileSync(join(dir, `${name}.mjs`), js.replace("from './gitCopy'", "from './gitCopy.mjs'").replace("from '@/api/client'", "from './client.mjs'"))
}
const { GIT_REASON_TEXT, MAY_HAVE_RUN_TEXT, gitReasonText, headLabel, mergeStoppedText, operationTitle, operationWaitsText } = await import(pathToFileURL(join(dir, 'gitCopy.mjs')).href)
const { ApiError } = await import(pathToFileURL(join(dir, 'client.mjs')).href)
const { agentCheckoutNotice, blockedReason, readGitResult, gitNoticeFor, gitRefusedNotice, gitErrorNotice, failedPartWay, mayHaveRun, projectCheckoutNotice, unansweredGitRead } = await import(pathToFileURL(join(dir, 'gitResult.mjs')).href)
rmSync(dir, { recursive: true, force: true })

let failures = 0
function check(ok, message) {
  if (!ok) {
    failures++
    console.log(`✗ ${message}`)
  }
}

const words = { done: 'Merged x into y', unchanged: 'y already has x', failed: "Couldn't merge x into y" }
const notice = (action, result, w = words) => gitNoticeFor(readGitResult(action, result), result, w)
const HEAD = 'a'.repeat(40)
const MOVED = 'b'.repeat(40)

// Git's output decides nothing.
{
  const result = { success: true, outcome: 'done', output: 'Current branch main is up to date.\nCONFLICT (content): nothing', headBefore: HEAD, headAfter: MOVED, reloadFiles: true }
  const read = readGitResult('rebase', result)
  check(read.outcome === 'done' && read.reloadFiles && read.headMoved, 'a rebase whose hook prints "up to date" is done and reloads files')
  check(notice('rebase', result)?.text === words.done && notice('rebase', result)?.tone === 'success', 'a done rebase says done whatever git printed')
  const failed = { success: false, outcome: 'failed', output: 'Already up to date.', error: 'exit status 1', headBefore: HEAD, headAfter: HEAD }
  check(readGitResult('merge', failed).outcome === 'failed' && notice('merge', failed)?.tone === 'error', 'a failure that prints "up to date" is a failure')
  // Its one read is in shownOutput, whose every use is a notice's detail.
  const count = (re) => (sources.gitResult.match(re) ?? []).length
  check(count(/\.output\b/g) === 1 && /return result\.output \|\| result\.error/.test(sources.gitResult), 'gitResult.ts reads git\'s output in one place')
  check(count(/shownOutput\(/g) - 1 === count(/detail: shownOutput\(result\)/g), 'gitResult.ts reads git\'s output only to show it')
}

// Results from an agent older than outcomes.
{
  const merged = readGitResult('merge', { success: true, output: 'Updating a..b\nFast-forward' })
  check(merged.outcome === 'done' && merged.reloadFiles && merged.headMoved, 'a legacy merge that succeeded is done and reloads files')
  const conflicted = readGitResult('merge', { success: false, output: 'CONFLICT (content): Merge conflict in a.txt' })
  check(conflicted.outcome === 'failed' && conflicted.reloadFiles && !conflicted.headMoved, 'a legacy merge that failed is failed and still reloads files')
  const staged = readGitResult('stage', { success: true, output: '' })
  check(staged.outcome === 'done' && !staged.reloadFiles && !staged.headMoved, 'a legacy stage moves nothing')
  const committed = readGitResult('commit', { success: true, output: '[main 1234567] subject' })
  check(committed.headMoved && !committed.reloadFiles, 'a legacy commit moves HEAD but no files')
  const fetched = readGitResult('fetch', { success: true, output: '' })
  check(!fetched.headMoved && !fetched.reloadFiles, 'a legacy fetch moves neither')
  check(notice('merge', { success: true, output: 'Already up to date.' })?.text === words.done, 'a legacy merge says done: its output is never read')
}

// Which results move HEAD and reload files.
{
  const unchanged = readGitResult('merge', { success: true, outcome: 'unchanged', output: '', headBefore: HEAD, headAfter: HEAD, reloadFiles: false })
  check(!unchanged.headMoved && !unchanged.reloadFiles, 'an unchanged merge moves nothing')
  const refused = readGitResult('checkout', { success: false, outcome: 'refused', reason: 'busy', output: '', reloadFiles: false })
  check(!refused.headMoved && !refused.reloadFiles, 'a refusal moves nothing')
  const failedMoved = readGitResult('pull', { success: false, outcome: 'failed', output: '', headBefore: HEAD, headAfter: MOVED, reloadFiles: true })
  check(failedMoved.headMoved && failedMoved.reloadFiles, 'a failure that moved HEAD says so')
  const created = readGitResult('checkout-new', { success: true, outcome: 'done', output: '', headBefore: HEAD, headAfter: HEAD, reloadFiles: false })
  check(created.headMoved, 'a new branch changes the branch HEAD names')
  const pushed = readGitResult('push', { success: true, outcome: 'done', output: '', reloadFiles: false })
  check(!pushed.headMoved, 'a push leaves HEAD alone')
  const discarded = readGitResult('discard', { success: true, outcome: 'done', output: '', reloadFiles: true })
  check(discarded.reloadFiles && !discarded.headMoved, 'a discard reloads files')
}

// Which reloads keep unsaved changes the user agreed to lose.
{
  const partWay = readGitResult('checkout', { success: false, outcome: 'failed', output: 'fatal: z.lfs: smudge filter lfs failed', headBefore: HEAD, headAfter: HEAD, reloadFiles: true })
  check(partWay.reloadFiles && !partWay.headMoved && partWay.keepUnsaved, 'a checkout that failed part-way reloads files and keeps their unsaved changes')
  const unborn = readGitResult('merge-abort', { success: false, outcome: 'failed', output: '', reloadFiles: true })
  check(unborn.keepUnsaved, 'a failure on an unborn branch keeps them too')
  const failedMoved = readGitResult('pull', { success: false, outcome: 'failed', output: '', headBefore: HEAD, headAfter: MOVED, reloadFiles: true })
  check(!failedMoved.keepUnsaved, 'a failure that moved HEAD is the pull they were given up for')
  for (const outcome of ['done', 'stopped']) {
    check(!readGitResult('merge', { success: outcome === 'done', outcome, output: '', headBefore: HEAD, headAfter: MOVED, reloadFiles: true }).keepUnsaved, `a ${outcome} merge loses them as agreed`)
  }
  check(unansweredGitRead('checkout', new TypeError('Failed to fetch')).keepUnsaved, 'a checkout whose answer was lost keeps them')
  const switchFailed = (status, body) => failedPartWay(new ApiError('switching to x: failed', status, body))
  check(switchFailed(409, { error: 'switching to x: failed', reloadFiles: true }), 'a switch git failed part-way reloads files')
  check(!switchFailed(409, { error: 'Git is busy.', reason: 'busy' }) && !switchFailed(409, null), 'a switch turned down before git ran reloads none')
  check(!switchFailed(502, { reloadFiles: true }) && !failedPartWay(new TypeError('Failed to fetch')), 'a switch whose answer was lost is left to what may have run')
}

// Actions stopped as their time ran out.
{
  const w = { done: 'Switched to x', failed: "Couldn't switch to x" }
  const checkout = notice('checkout', { success: false, outcome: 'failed', reason: 'timed_out', output: '', error: 'signal: terminated', headBefore: HEAD, headAfter: HEAD, reloadFiles: true }, w)
  check(checkout?.tone === 'error' && checkout.text === `Couldn't switch to x. ${GIT_REASON_TEXT.timed_out({ rewrote: true })}` && /too long/.test(checkout.text) && /files may have changed/.test(checkout.text) && checkout.detail === 'signal: terminated', 'a checkout that ran out of time says so, and that files may have changed')
  const push = notice('push', { success: false, outcome: 'failed', reason: 'timed_out', output: '', error: 'signal: terminated', reloadFiles: false }, { failed: "Couldn't push" })
  check(push?.text === "Couldn't push. It took too long, so devpad stopped it.", 'a push that ran out of time says so, and nothing of files')
  const rebase = notice('rebase', { success: false, outcome: 'stopped', reason: 'timed_out', output: 'Rebasing (2/3)', error: 'signal: terminated', headBefore: HEAD, headAfter: MOVED, reloadFiles: true, operation: { kind: 'rebase', branch: 'feature', step: 2, total: 3, paused: true } }, { done: 'Rebased feature', failed: "Couldn't rebase feature" })
  check(rebase?.tone === 'error' && rebase.text.startsWith("Couldn't rebase feature. It took too long") && !/Continue|Resolve/.test(rebase.text) && rebase.detail === 'Rebasing (2/3)', 'a rebase stopped as its time ran out says so rather than where it waits')
  const merge = notice('merge', { success: false, outcome: 'stopped', reason: 'timed_out', output: '', reloadFiles: true, operation: { kind: 'merge' } }, { ...words, stopped: mergeStoppedText('Merging x into y') })
  check(merge?.tone === 'error' && /too long/.test(merge.text) && !/conflicts/.test(merge.text), 'a merge stopped as its time ran out says nothing of conflicts')
}

// Notices for each outcome.
{
  const unchanged = notice('merge', { success: true, outcome: 'unchanged', output: 'Already up to date.' })
  check(unchanged?.tone === 'info' && unchanged.text === words.unchanged, 'unchanged says the caller\'s unchanged words')
  check(notice('merge', { success: true, outcome: 'unchanged', output: '' }, { done: 'Done', failed: 'No' })?.text === 'Done', 'unchanged falls back to done')
  check(notice('stage', { success: true, outcome: 'done', output: '' }, { failed: 'No' }) === null, 'a done action without done words has no notice')

  const committed = gitNoticeFor(readGitResult('commit', { success: true, outcome: 'done', output: '', commit: MOVED }), { success: true, outcome: 'done', output: '', commit: MOVED }, {
    done: (r) => `Committed ${r.commit.slice(0, 7)}`,
    failed: 'Commit failed',
  })
  check(committed?.text === 'Committed bbbbbbb', 'done words can read the result')

  const stoppedMerge = { success: false, outcome: 'stopped', output: '', operation: { kind: 'merge' }, reloadFiles: true }
  const stopped = notice('merge', stoppedMerge, { ...words, stopped: mergeStoppedText('Merging x into y') })
  check(stopped?.tone === 'info' && stopped.text.startsWith('Merging x into y stopped on conflicts'), 'a stopped merge says the caller\'s stopped words')
  check(notice('pull', stoppedMerge, { done: 'Pulled', failed: "Couldn't pull" })?.text.includes('merge stopped on conflicts'), 'a stopped merge without stopped words says what it waits for')
  const stoppedRebase = { success: false, outcome: 'stopped', output: '', operation: { kind: 'rebase', branch: 'feature', step: 2, total: 3 }, reloadFiles: true }
  const rebase = notice('rebase-continue', stoppedRebase, { done: 'Rebased feature', failed: "Couldn't continue" })
  check(rebase?.tone === 'info' && rebase.text.includes('2 of 3') && !rebase.text.includes('Rebased'), 'a continue that stops again doesn\'t say the rebase finished')

  const pausedRebase = { success: true, outcome: 'stopped', output: 'Stopped at 1234567', operation: { kind: 'rebase', branch: 'feature', step: 2, total: 3, paused: true }, reloadFiles: true }
  const paused = notice('rebase-continue', pausedRebase, { done: 'Rebased feature', failed: "Couldn't continue" })
  check(paused?.tone === 'info' && paused.text.includes('2 of 3') && !/Resolve|Rebased/.test(paused.text), 'a continue that reaches an edit step neither says it finished nor asks for conflicts to be resolved')
  const inTheWay = notice('rebase', { ...pausedRebase, success: false, output: 'untracked files would be overwritten' }, { done: 'Rebased feature', failed: "Couldn't rebase" })
  check(inTheWay?.tone === 'error' && inTheWay.detail?.includes('untracked'), 'a rebase git stopped on an error shows what git said')

  const refused = notice('checkout', { success: false, outcome: 'refused', reason: 'operation_in_progress', output: '', error: 'agent text', operation: { kind: 'merge' } }, { done: 'Switched', failed: "Couldn't switch to x" })
  check(refused?.tone === 'error' && refused.text === `Couldn't switch to x. ${GIT_REASON_TEXT.operation_in_progress({ operation: { kind: 'merge' } })}` && !refused.detail, 'a refusal says why, without detail')
  check(refused?.text.includes('merge') && !refused.text.includes('agent text'), 'a refusal\'s sentence is the IDE\'s own')
  const newer = notice('checkout', { success: false, outcome: 'refused', reason: 'some_new_reason', output: '', error: 'The agent explains.' }, { failed: "Couldn't switch" })
  check(newer?.text === "Couldn't switch. The agent explains.", 'a reason this IDE predates falls back to the agent\'s sentence')

  const failed = notice('delete-branch', { success: false, outcome: 'failed', reason: 'not_fully_merged', output: "error: the branch 'x' is not fully merged", error: 'exit status 1' }, { failed: "Couldn't delete x" })
  check(failed?.tone === 'error' && failed.text === `Couldn't delete x. ${GIT_REASON_TEXT.not_fully_merged({})}` && failed.detail?.includes('not fully merged'), 'a failure says why and shows git\'s output beneath')
  const plain = notice('push', { success: false, outcome: 'failed', output: '', error: 'exit status 128' }, { failed: "Couldn't push" })
  check(plain?.text === "Couldn't push" && plain.detail === 'exit status 128', 'a failure without output shows the error')

  check(gitRefusedNotice({ failed: "Couldn't stage a.txt." }, 'Git is busy.').text === "Couldn't stage a.txt. Git is busy.", 'a refusal joins its sentences once')
}

// Requests that failed without a result.
{
  const unknown = [new TypeError('Failed to fetch'), new SyntaxError('Unexpected end of JSON input'), ...[500, 502, 504].map((status) => new ApiError('x', status, null)), undefined]
  for (const err of unknown) {
    const name = err instanceof ApiError ? err.status : err?.name
    check(mayHaveRun(err), `a request that failed by ${name} may have run`)
    const pull = unansweredGitRead('pull', err)
    check(pull.outcome === 'failed' && pull.reloadFiles && pull.headMoved, `a pull that failed by ${name} may have moved HEAD and rewritten files`)
    const notice = gitErrorNotice({ failed: "Couldn't pull" }, err)
    check(notice.text === `Couldn't pull. ${MAY_HAVE_RUN_TEXT}` && notice.detail === (err?.message || undefined), `a pull that failed by ${name} says it may have run, with the error beneath`)
  }
  for (const status of [400, 401, 403, 404, 409, 413]) {
    const err = new ApiError('turned down', status, { error: 'turned down' })
    check(!mayHaveRun(err), `a request turned down by a ${status} never ran`)
    const pull = unansweredGitRead('pull', err)
    check(pull.outcome === 'failed' && !pull.reloadFiles && !pull.headMoved, `a pull turned down by a ${status} did nothing`)
    const notice = gitErrorNotice({ failed: "Couldn't pull" }, err)
    check(notice.text === "Couldn't pull" && notice.detail === 'turned down', `a pull turned down by a ${status} says why, and not that it may have run`)
  }
  const lost = new TypeError('Failed to fetch')
  for (const [action, files, head] of [['discard', true, false], ['commit', false, true], ['checkout', true, true], ['stage', false, false], ['push', false, false], ['fetch', false, false]]) {
    const read = unansweredGitRead(action, lost)
    check(read.reloadFiles === files && read.headMoved === head, `a ${action} whose answer was lost does no more than a ${action} can`)
  }
}

// Switches to a project branch.
{
  const res = { branch: 'task/1', sha: HEAD, upstream: 'devpad/task/1', upstreamSha: HEAD, created: false }
  const clean = projectCheckoutNotice(res)
  check(clean.tone === 'success' && clean.text === 'Switched to task/1' && !clean.detail, 'a switch says so')
  const hooked = projectCheckoutNotice({ ...res, hookError: 'git-lfs was not found' })
  check(hooked.tone === 'error' && /^Switched to task\/1\b.*hook failed/.test(hooked.text) && hooked.detail === 'git-lfs was not found', 'a switch whose hook failed says it switched, with what the hook said beneath')

  // An agent's branch, checked out from its task or the Agents panel.
  const made = agentCheckoutNotice({ ...res, created: true })
  check(made.tone === 'success' && made.text === 'Checked out task/1', "an agent's branch the workspace didn't have says it was checked out")
  const same = agentCheckoutNotice(res)
  check(same.tone === 'success' && same.text === 'Switched to task/1', "a switch to the workspace's copy of an agent's branch says so")
  const differs = agentCheckoutNotice({ ...res, sha: MOVED })
  check(differs.tone === 'info' && /^Switched to task\/1\. .*merge devpad\/task\/1\b/.test(differs.text), "a switch to a copy that isn't the agent's says to merge the agent's in")
  const agentHooked = agentCheckoutNotice({ ...res, created: true, hookError: 'git-lfs was not found' })
  check(agentHooked.tone === 'error' && /^Checked out task\/1\b.*hook failed/.test(agentHooked.text) && agentHooked.detail === 'git-lfs was not found', "an agent's branch whose hook failed says it was checked out, with what the hook said beneath")

  // The checkout actions say it as the switch does.
  const switched = { success: false, outcome: 'done', output: 'git-lfs was not found', error: 'exit status 1', headBefore: HEAD, headAfter: MOVED, reloadFiles: true, hookError: 'git-lfs was not found' }
  const checkout = notice('checkout', switched, { done: 'Switched to task/1', failed: "Couldn't switch to task/1" })
  check(checkout?.tone === 'error' && checkout.text === hooked.text && checkout.detail === hooked.detail, 'a checkout whose hook failed says it switched, as a switch to a project branch does')
  const read = readGitResult('checkout', switched)
  check(read.outcome === 'done' && read.reloadFiles && read.headMoved && !read.keepUnsaved, 'a checkout whose hook failed reloads files as one that switched')
  const created = { ...switched, headAfter: HEAD, reloadFiles: false }
  check(readGitResult('checkout-new', created).headMoved, 'a new branch whose hook failed refreshes history, though HEAD\'s commit is where it was')
  check(notice('checkout-new', created, { done: 'Created x from main', failed: "Couldn't create x" })?.text === 'Created x from main, but the post-checkout hook failed.', 'a new branch whose hook failed says it was created')
  const quiet = notice('checkout-new', created, { failed: "Couldn't create x" })
  check(quiet?.tone === 'error' && quiet.text === 'The post-checkout hook failed.' && quiet.detail === 'git-lfs was not found', 'a hook that failed is said where the caller has no words for done')
  check(notice('checkout', { ...switched, success: true, hookError: undefined }, { done: 'Switched to x', failed: "Couldn't switch to x" })?.tone === 'success', 'a checkout whose hook passed says it switched')
}

// The sentences.
{
  for (const [reason, sentence] of Object.entries(GIT_REASON_TEXT)) {
    const text = sentence({ operation: { kind: 'rebase' }, busy: { action: 'checkout' } })
    check(typeof text === 'string' && /^[A-Z].*[.!]$/.test(text), `${reason}'s sentence is a sentence: ${JSON.stringify(text)}`)
  }
  check(gitReasonText('busy', { busy: { action: 'rebase', terminal: true } })?.includes('terminal'), 'busy names a terminal\'s git')
  check(gitReasonText('busy', { busy: { action: 'checkout-new' } })?.includes('creating a branch'), 'busy names devpad\'s action')
  for (const kind of ['rebase', 'cherry-pick', 'revert']) {
    check(gitReasonText('operation_in_progress', { operation: { kind } })?.includes(kind), `a stopped ${kind} is named`)
    const stopped = notice('pull', { success: false, outcome: 'stopped', output: '', operation: { kind } }, { failed: "Couldn't pull" })
    check(stopped?.tone === 'info' && stopped.text.includes(kind), `a ${kind} that stopped says what it waits for`)
  }
  for (const kind of ['rebase', 'merge', 'cherry-pick', 'revert']) {
    check(operationTitle({ kind, branch: 'feature' }, 'main').length > 0, `a stopped ${kind} has a title`)
    for (const [conflicts, word] of [[1, '1 file'], [2, '2 files']]) {
      const text = operationWaitsText({ kind, step: 1, total: 2 }, conflicts)
      check(text.includes(word) && /Resolve/.test(text), `a ${kind} that conflicts in ${word} asks for them: ${text}`)
    }
    check(!/Resolve/.test(operationWaitsText({ kind }, 0)), `a ${kind} with nothing left to resolve asks for nothing`)
  }
  check(operationTitle({ kind: 'merge' }, 'HEAD') === 'Merging', "a merge into a detached HEAD doesn't call it a branch")
  check(/Continue/.test(operationWaitsText({ kind: 'rebase', paused: true, step: 2, total: 3 }, 0)), 'a paused rebase waits for Continue')
  check(!/[Cc]ommit/.test(operationWaitsText({ kind: 'rebase', paused: true, step: 2, total: 3 }, 0)), 'a rebase paused where Continue commits asks for no commit')
  for (const conflicts of [0, 1, 2]) {
    const text = operationWaitsText({ kind: 'rebase', paused: true, commitFirst: true, step: 2, total: 3 }, conflicts)
    check(/[Cc]ommit .*Continue/.test(text), `a rebase that won't go on until changes are committed asks for that first: ${text}`)
    check(!/commit 2 of 3/i.test(text), `a paused rebase's conflicts aren't put down to a commit of its own: ${text}`)
  }
  // Continue greyed out, in each state where nothing conflicts.
  for (const [reason, states] of [
    ['unstaged_changes', [{}, { paused: true }]],
    ['nothing_to_commit', [{}]],
    ['dirty_worktree', [{ commitFirst: true }, { paused: true, commitFirst: true }]],
  ]) {
    const why = GIT_REASON_TEXT[reason]({})
    for (const state of states) {
      const op = { kind: 'rebase', step: 2, total: 3, ...state }
      const text = operationWaitsText(op, 0, why)
      check(text.endsWith(` ${why}`) && text.includes('2 of 3'), `a rebase that can't go on says where it is and why: ${text}`)
      check(!/Continue/.test(text), `a rebase that can't go on doesn't ask for Continue: ${text}`)
      check(operationWaitsText(op, 1, GIT_REASON_TEXT.conflicts_unresolved({})) === operationWaitsText(op, 1), 'a rebase that conflicts asks for its conflicts whatever blocks Continue')
    }
  }
  // Paused where Continue begins the step again, as after git was stopped
  // part-way through it: changes may be what git had written for it.
  {
    const op = { kind: 'rebase', step: 3, total: 4, paused: true, commitFirst: true, replays: true }
    const why = gitReasonText('dirty_worktree', { operation: op })
    const text = operationWaitsText(op, 0, why)
    check(/Discard what git had changed/.test(text) && /changes of your own/.test(text) && !/Commit them/.test(text), `a rebase that begins its step again says to discard what git wrote for it: ${text}`)
    check(gitReasonText('dirty_worktree', { operation: { ...op, replays: false } }) === GIT_REASON_TEXT.dirty_worktree({}), 'a rebase paused at a break asks for its changes to be committed')
    check(!/[Cc]ommit/.test(operationWaitsText(op, 0)), `a rebase that begins its step again asks for no commit once nothing's changed: ${operationWaitsText(op, 0)}`)
  }
  // Stopped as it checked out what it rebases onto: only Abort puts it right.
  {
    const op = { kind: 'rebase', branch: 'feature', paused: true, notBegun: true }
    for (const [conflicts, blocked] of [[0, ''], [0, GIT_REASON_TEXT.rebase_not_begun({})], [1, GIT_REASON_TEXT.conflicts_unresolved({})]]) {
      const text = operationWaitsText(op, conflicts, blocked)
      check(/Abort it to put feature back/.test(text) && !/Continue|[Cc]ommit them|Resolve/.test(text), `a rebase stopped as it began asks only for Abort: ${text}`)
    }
    const stopped = notice('rebase', { success: false, outcome: 'stopped', output: 'error: signal', operation: op }, { failed: "Couldn't rebase feature" })
    check(/Abort/.test(stopped?.text ?? '') && !/Continue/.test(stopped?.text ?? ''), `a rebase action that left one stopped as it began says to abort it: ${stopped?.text}`)
    check(/Abort/.test(gitReasonText('rebase_not_begun', { operation: op }) ?? ''), 'a refusal at a rebase stopped as it began says to abort it')
  }
  for (const kind of ['merge', 'cherry-pick', 'revert']) {
    check(operationWaitsText({ kind }, 0, GIT_REASON_TEXT.no_operation({})) === operationWaitsText({ kind }, 0), `a ${kind} doesn't wait for a rebase's Continue`)
  }
  check(headLabel({ branch: 'HEAD', operation: { kind: 'rebase', branch: 'feature' } }) === 'Rebasing feature', 'a rebase is named by its branch, not its detached HEAD')
  check(headLabel({ branch: 'main', operation: { kind: 'merge' } }) === 'main' && headLabel({ branch: 'HEAD' }) === 'Detached HEAD', 'any other branch is named as it is')
  check(gitReasonText('toString') === undefined && gitReasonText('nope') === undefined && gitReasonText(undefined) === undefined, 'an unknown reason has no sentence')
}

// What status blocks, and a skip at a paused rebase for an agent that
// doesn't say it blocks it.
{
  const paused = { kind: 'rebase', step: 1, total: 2, paused: true }
  check(blockedReason({ operation: paused }, 'rebase-skip') === 'nothing_to_skip', 'a skip at a paused rebase is blocked where status has no blocked')
  check(blockedReason({ operation: paused, blocked: { push: 'operation_in_progress' } }, 'rebase-skip') === 'nothing_to_skip', 'a skip at a paused rebase is blocked where status doesn\'t block it')
  check(blockedReason({ operation: paused, blocked: { 'rebase-skip': 'busy' } }, 'rebase-skip') === 'busy', 'a reason status gives stands')
  check(blockedReason({ operation: { ...paused, paused: false }, blocked: {} }, 'rebase-skip') === undefined, 'a skip at a rebase stopped on a commit stays open')
  check(blockedReason({ operation: { kind: 'merge', paused: true }, blocked: {} }, 'rebase-skip') === undefined, 'only a rebase is held to that')
  check(blockedReason({ operation: paused, blocked: {} }, 'rebase-continue') === undefined, 'a paused rebase leaves Continue to status')
  check(blockedReason({ blocked: { commit: 'conflicts_unresolved' } }, 'commit') === 'conflicts_unresolved', 'status\'s reasons are read as they are')
}

if (failures > 0) {
  console.log(`${failures} git result check(s) failed`)
  process.exit(1)
}
console.log('git results: ok')
