import { ApiError } from '@/api/client'
import type { GitAction, GitActionResult, GitOutcome, GitReason } from '@/api/git'
import type { CheckoutResult } from '@/api/projects'
import { MAY_HAVE_RUN_TEXT, gitReasonText, operationStoppedText } from './gitCopy'

// Reads what a git action did, from the result the agent worked out of the
// repo before and after it, and says it as a notice. Nothing here reads
// git's output, which a notice only shows. The workspace git store is its
// one caller; `npm run check-git-results` checks it.

// A message the Source Control panel shows after a git action: what
// happened, and for a failure the output git printed.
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
}

// What a caller says about its action, for its notice.
export interface GitWords {
  // What a done action did, or how to say it from the result, such as the
  // commit a commit made; no notice when absent.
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
  return {
    outcome: result.outcome,
    reason: result.reason,
    reloadFiles: !!result.reloadFiles,
    headMoved: HEAD_ACTIONS.has(action) && (ran || (result.headBefore ?? '') !== (result.headAfter ?? '')),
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
  return { outcome: 'failed', reloadFiles: ran && FILE_ACTIONS.has(action), headMoved: ran && HEAD_ACTIONS.has(action) }
}

// The notice for a result, or null when there is nothing to say.
export function gitNoticeFor(read: GitRead, result: GitActionResult, words: GitWords): GitNotice | null {
  switch (read.outcome) {
    case 'done': {
      const text = typeof words.done === 'function' ? words.done(result) : words.done
      return text ? { tone: 'success', text } : null
    }
    case 'unchanged': {
      const text = words.unchanged ?? (typeof words.done === 'function' ? words.done(result) : words.done)
      return text ? { tone: 'info', text } : null
    }
    case 'stopped': {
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
      return {
        tone: 'error',
        text: sentences(words.failed, gitReasonText(read.reason, { operation: result.operation })),
        detail: shownOutput(result),
      }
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
  if (!res.hookError) return { tone: 'success', text: `Switched to ${res.branch}` }
  return { tone: 'error', text: `Switched to ${res.branch}, but the post-checkout hook failed.`, detail: res.hookError }
}

// Joins a headline and the sentence that explains it.
function sentences(headline: string, why: string | undefined): string {
  if (!why) return headline
  return `${headline.replace(/[.!]$/, '')}. ${why}`
}
