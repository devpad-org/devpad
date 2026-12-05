import { ApiError } from '@/api/client'
import type { GitAction, GitActionResult, GitOutcome, GitReason, GitStatus } from '@/api/git'
import type { CheckoutResult } from '@/api/projects'
import { MAY_HAVE_RUN_TEXT, gitReasonText, operationStoppedText } from './gitCopy'

// Reads what a git action did, from the result the agent worked out of the
// repo before and after it, and says it as a notice. Nothing here reads
// git's output, which a notice only shows. The workspace git store is its
// one caller; `npm run check-git-results` checks it.

// What the IDE says after a git action, as a toast: what happened, and for
// a failure the output git printed.
export interface GitNotice {
  tone: 'success' | 'error' | 'info'
  text: string
  detail?: string
}

// What a git action did, as the rest of the IDE acts on it.
export interface GitRead {
  outcome: GitOutcome
  reason?: GitReason
  // Files on disk changed, so open editors are stale.
  reloadFiles: boolean
  // HEAD, or the branch it names, may have moved, so history and how the
  // branch stands against the project are stale.
  headMoved: boolean
  // Files that reload keep their unsaved changes, which the user agreed to
  // lose only for an action that did its work: this one failed, or may not
  // have run.
  keepUnsaved?: boolean
}

// What a caller says about its action, for its notice.
export interface GitWords {
  // What a done action did, or how to say it from the result, such as the
  // commit a commit made; no notice when absent, but for a checkout whose
  // post-checkout hook failed.
  done?: string | ((result: GitActionResult) => string)
  // What an action that had nothing to do found; done's words when absent.
  unchanged?: string
  // What stopped part-way; a sentence about the stopped rebase or merge
  // when absent.
  stopped?: string
  // What couldn't be done, such as "Couldn't merge x into y".
  failed: string
}

// Actions that can move HEAD or change the branch it names.
export const HEAD_ACTIONS: ReadonlySet<GitAction> = new Set<GitAction>([
  'commit',
  'checkout',
  'checkout-new',
  'merge',
  'merge-abort',
  'rebase',
  'rebase-continue',
  'rebase-skip',
  'rebase-abort',
  'pull',
  'init',
  'clone',
])

// Actions that can rewrite files on disk. A result says whether one did,
// but for one from an agent older than outcomes, which always reloads open
// files, as does a request that may have run and failed with no result.
const FILE_ACTIONS: ReadonlySet<GitAction> = new Set<GitAction>([
  'checkout',
  'merge',
  'merge-abort',
  'rebase',
  'rebase-continue',
  'rebase-skip',
  'rebase-abort',
  'pull',
  'discard',
  'clone',
])

// Reads a result. One from an agent older than outcomes, which sends only
// success and git's text, is done when it succeeded and failed otherwise,
// and reloads files after any action that can write them.
export function readGitResult(action: GitAction, result: GitActionResult): GitRead {
  if (!result.outcome) {
    return {
      outcome: result.success ? 'done' : 'failed',
      reloadFiles: FILE_ACTIONS.has(action),
      headMoved: result.success && HEAD_ACTIONS.has(action),
    }
  }
  const ran = result.outcome === 'done' || result.outcome === 'stopped'
  const moved = (result.headBefore ?? '') !== (result.headAfter ?? '')
  return {
    outcome: result.outcome,
    reason: result.reason,
    reloadFiles: !!result.reloadFiles,
    headMoved: HEAD_ACTIONS.has(action) && (ran || moved),
    // Where HEAD moved all the same, it is the switch, pull or merge the
    // user agreed to lose them for.
    keepUnsaved: result.outcome === 'failed' && !moved,
  }
}

// Whether an action whose request failed may have run. A 4xx is devpad or
// the agent turning it down before git starts; after anything else, such as
// a connection that dropped or a proxy that gave up, git may have run it or
// be running it still.
export function mayHaveRun(err: unknown): boolean {
  return !(err instanceof ApiError && err.status >= 400 && err.status < 500)
}

// The read of an action whose request failed with no result: all it can do
// if it may have run, else nothing.
export function unansweredGitRead(action: GitAction, err: unknown): GitRead {
  const ran = mayHaveRun(err)
  return { outcome: 'failed', reloadFiles: ran && FILE_ACTIONS.has(action), headMoved: ran && HEAD_ACTIONS.has(action), keepUnsaved: true }
}

// Why status says the repo's state blocks action, or undefined where it
// doesn't. An agent from before it refused a skip at a paused rebase doesn't
// say so, and git's skip there resets what isn't committed and leaves no
// commit out, so it's refused for that agent here: one since always gives a
// reason there.
export function blockedReason(status: Pick<GitStatus, 'blocked' | 'operation'>, action: GitAction): GitReason | undefined {
  const reason = status.blocked?.[action]
  if (reason) return reason
  if (action === 'rebase-skip' && status.operation?.kind === 'rebase' && status.operation.paused) return 'nothing_to_skip'
  return undefined
}

// Whether a request devpad turned down with a 4xx is one git ran and failed,
// which may have rewritten files part-way all the same, as a switch to a
// project branch says.
export function failedPartWay(err: unknown): boolean {
  return err instanceof ApiError && !mayHaveRun(err) && isRecord(err.body) && err.body.reloadFiles === true
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null
}

// The notice for a result, or null when there is nothing to say.
export function gitNoticeFor(read: GitRead, result: GitActionResult, words: GitWords): GitNotice | null {
  switch (read.outcome) {
    case 'done': {
      const text = typeof words.done === 'function' ? words.done(result) : words.done
      if (result.hookError) return hookFailedNotice(text, result.hookError)
      return text ? { tone: 'success', text } : null
    }
    case 'unchanged': {
      const text = words.unchanged ?? (typeof words.done === 'function' ? words.done(result) : words.done)
      return text ? { tone: 'info', text } : null
    }
    case 'stopped': {
      // One devpad stopped where its time ran out waits where git was, which
      // needn't be at a conflict.
      if (read.reason === 'timed_out') return failedNotice(read, result, words)
      // A rebase that stopped with no conflict to show for it, such as at an
      // untracked file in its way, says what git said.
      const text = operationStoppedText(result.operation)
      if (!result.success && result.operation?.paused) return { tone: 'error', text, detail: shownOutput(result) }
      return { tone: 'info', text: words.stopped ?? text }
    }
    case 'refused':
      // The agent's own sentence stands in for a reason this IDE predates.
      return {
        tone: 'error',
        text: sentences(words.failed, gitReasonText(read.reason, { operation: result.operation }) ?? result.error),
      }
    default:
      return failedNotice(read, result, words)
  }
}

// The notice for an action git ran that didn't do its work.
function failedNotice(read: GitRead, result: GitActionResult, words: GitWords): GitNotice {
  return {
    tone: 'error',
    text: sentences(words.failed, gitReasonText(read.reason, { operation: result.operation, rewrote: read.reloadFiles })),
    detail: shownOutput(result),
  }
}

// What git printed, for a notice to show beneath its own words.
function shownOutput(result: GitActionResult): string | undefined {
  return result.output || result.error || undefined
}

// The notice for an action refused before it was sent, for why.
export function gitRefusedNotice(words: GitWords, why: string): GitNotice {
  return { tone: 'error', text: sentences(words.failed, why) }
}

// The notice for an action whose request failed with no result, such as on
// a network error.
export function gitErrorNotice(words: GitWords, err: unknown): GitNotice {
  const message = err instanceof Error ? err.message : ''
  return {
    tone: 'error',
    text: sentences(words.failed, mayHaveRun(err) ? MAY_HAVE_RUN_TEXT : undefined),
    detail: message || undefined,
  }
}

// The notice for a project branch the workspace switched to. A post-checkout
// hook that failed leaves it checked out.
export function projectCheckoutNotice(res: CheckoutResult): GitNotice {
  const done = `Switched to ${res.branch}`
  return res.hookError ? hookFailedNotice(done, res.hookError) : { tone: 'success', text: done }
}

// The notice for an agent's branch the workspace checked out, or switched
// to where it had a copy, which says when that copy isn't the agent's.
export function agentCheckoutNotice(res: CheckoutResult): GitNotice {
  const done = res.created ? `Checked out ${res.branch}` : `Switched to ${res.branch}`
  if (res.hookError) return hookFailedNotice(done, res.hookError)
  if (res.created || res.sha === res.upstreamSha) return { tone: 'success', text: done }
  return { tone: 'info', text: `${done}. Your copy differs from the agent's; merge ${res.upstream} to pick up its latest work.` }
}

// The notice for a checkout whose post-checkout hook failed once it had
// switched, after what it did, such as "Switched to x", with what the hook
// said beneath. It stays until dismissed, as an error.
function hookFailedNotice(done: string | undefined, hookError: string): GitNotice {
  const text = done ? `${done.replace(/[.!]$/, '')}, but the post-checkout hook failed.` : 'The post-checkout hook failed.'
  return { tone: 'error', text, detail: hookError }
}

// Joins a headline and the sentence that explains it.
function sentences(headline: string, why: string | undefined): string {
  if (!why) return headline
  return `${headline.replace(/[.!]$/, '')}. ${why}`
}
