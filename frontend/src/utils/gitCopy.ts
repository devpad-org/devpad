import type { GitBusy, GitOperation, GitReason } from '@/api/git'

// The IDE's sentences about the workspace repo's state: why devpad refused
// or git failed an action, and what an operation stopped part-way waits
// for. The agent sends reasons, never sentences the IDE shows.

// What a sentence can name, as status or the action's result last said.
export interface GitReasonContext {
  // The rebase, merge, cherry-pick or revert stopped part-way.
  operation?: GitOperation | null
  // The work holding the repo.
  busy?: GitBusy | null
}

// The work devpad's own actions do, as "Git is busy with …" names it.
const ACTION_WORK: Record<string, string> = {
  stage: 'staging',
  unstage: 'unstaging',
  discard: 'discarding changes',
  commit: 'a commit',
  checkout: 'switching branches',
  'checkout-new': 'creating a branch',
  merge: 'a merge',
  'merge-abort': 'aborting a merge',
  rebase: 'a rebase',
  'rebase-continue': 'a rebase',
  'rebase-skip': 'a rebase',
  'rebase-abort': 'aborting a rebase',
  pull: 'a pull',
  init: 'creating the repository',
  clone: 'a clone',
  push: 'a push',
  fetch: 'a fetch',
  'delete-branch': 'deleting a branch',
  'force-delete-branch': 'deleting a branch',
  'remote-add': 'changing remotes',
  'remote-remove': 'changing remotes',
  'remote-rename': 'changing remotes',
  'remote-set-url': 'changing remotes',
  'set-config': 'saving your git identity',
  seed: 'setting up the repository',
  'init-contents': 'setting up the repository',
  'init-contents-undo': 'setting up the repository',
}

// One sentence for each reason the agent sends. A Record, so a reason added
// to GitReason without its sentence fails the type-check.
export const GIT_REASON_TEXT: Record<GitReason, (c: GitReasonContext) => string> = {
  busy: ({ busy }) => {
    if (busy?.terminal) return `A git ${busy.action} is running in a terminal. Try again once it finishes.`
    if (busy) return `Git is busy with ${ACTION_WORK[busy.action] ?? busy.action}. Try again once it finishes.`
    return 'Git is busy. Try again once it finishes.'
  },
  operation_in_progress: ({ operation }) => {
    switch (operation?.kind) {
      case 'rebase':
        return 'A rebase is stopped part-way. Continue or abort it in a terminal first.'
      case 'cherry-pick':
      case 'revert':
        return `A ${operation.kind} is stopped part-way. Finish or abort it in a terminal first.`
      default:
        return 'A merge is stopped part-way. Commit or abort it first.'
    }
  },
  no_operation: () => "There's no rebase or merge in progress.",
  conflicts_unresolved: () => 'Some files still conflict. Resolve each one and stage it first.',
  conflict_markers: () => 'It still has conflict markers.',
  dirty_worktree: () => 'You have uncommitted changes. Commit them first.',
  not_fully_merged: () => "It has commits that aren't merged.",
  ssh_host_key: () => "The server's SSH host key isn't trusted yet.",
}

// The sentence for reason, or undefined for one this IDE doesn't know, from
// an agent newer than it.
export function gitReasonText(reason: string | undefined, c: GitReasonContext = {}): string | undefined {
  if (!reason || !Object.prototype.hasOwnProperty.call(GIT_REASON_TEXT, reason)) return undefined
  return GIT_REASON_TEXT[reason as GitReason](c)
}

// What a merge that stopped on conflicts waits for, after what stopped,
// such as "Merging main into feature".
export function mergeStoppedText(what: string): string {
  return `${what} stopped on conflicts. Resolve each conflicted file and stage it, then commit to finish.`
}

// What a rebase, merge, cherry-pick or revert stopped part-way waits for,
// when nothing more is known of what stopped.
export function operationStoppedText(operation: GitOperation | null | undefined): string {
  switch (operation?.kind) {
    case 'rebase': {
      const at = operation.step && operation.total ? ` at commit ${operation.step} of ${operation.total}` : ''
      return `The rebase stopped${at}. Resolve its conflicts and stage them, then continue it in a terminal.`
    }
    case 'cherry-pick':
    case 'revert':
      return `The ${operation.kind} stopped. Resolve its conflicts and stage them, then finish it in a terminal.`
    default:
      return mergeStoppedText('The merge')
  }
}
