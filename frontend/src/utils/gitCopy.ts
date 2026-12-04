import type { GitBusy, GitOperation, GitReason, GitStatus } from '@/api/git'

// The IDE's sentences about the workspace repo's state: why devpad refused
// or git failed an action, and what an operation stopped part-way waits
// for. The agent sends reasons, never sentences the IDE shows.

// What a sentence can name, as status or the action's result last said.
export interface GitReasonContext {
  // The rebase, merge, cherry-pick or revert stopped part-way.
  operation?: GitOperation | null
  // The work holding the repo.
  busy?: GitBusy | null
  // The action may have rewritten files before it ended.
  rewrote?: boolean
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
        return 'A rebase is stopped part-way. Continue or abort it first.'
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
  unstaged_changes: () => "Some changes aren't staged. Stage or discard them first.",
  nothing_to_skip: () => "The rebase has paused with no commit half-applied, so there's none to skip.",
  rebase_not_begun: () => 'The rebase was stopped as it began, before its first commit. Abort it to put the branch back.',
  nothing_to_commit: () => "There's nothing staged to commit. Stage what the commit should change, or skip it.",
  dirty_worktree: ({ operation }) =>
    operation?.kind === 'rebase' && operation.replays
      ? 'You have uncommitted changes. Discard what git had changed for this step, since Continue starts it again, and commit any changes of your own.'
      : 'You have uncommitted changes. Commit them first.',
  other_branch: () => 'Another branch is checked out now.',
  published_commits: () => 'It would rewrite commits the project already has.',
  not_fully_merged: () => "It has commits that aren't merged.",
  ssh_host_key: () => "The server's SSH host key isn't trusted yet.",
  timed_out: ({ rewrote }) => `It took too long, so devpad stopped it.${rewrote ? ' Some files may have changed already.' : ''}`,
}

// The sentence for reason, or undefined for one this IDE doesn't know, from
// an agent newer than it.
export function gitReasonText(reason: string | undefined, c: GitReasonContext = {}): string | undefined {
  if (!reason || !Object.prototype.hasOwnProperty.call(GIT_REASON_TEXT, reason)) return undefined
  return GIT_REASON_TEXT[reason as GitReason](c)
}

// What devpad adds where an action's request failed with nothing to say
// what git did.
export const MAY_HAVE_RUN_TEXT = "devpad can't tell how it ended, so it may have run all the same."

// What a merge that stopped on conflicts waits for, after what stopped,
// such as "Merging main into feature".
export function mergeStoppedText(what: string): string {
  return `${what} stopped on conflicts. Resolve each conflicted file and stage it, then commit to finish.`
}

// What a rebase, merge, cherry-pick or revert stopped part-way waits for,
// when nothing more is known of what stopped.
export function operationStoppedText(operation: GitOperation | null | undefined): string {
  switch (operation?.kind) {
    case 'rebase':
      if (operation.notBegun) return GIT_REASON_TEXT.rebase_not_begun({})
      return operation.paused
        ? `The rebase paused${at('step', operation)}. Continue or abort it.`
        : `The rebase stopped${at('commit', operation)}. Resolve each conflicted file and stage it, then Continue.`
    case 'cherry-pick':
    case 'revert':
      return `The ${operation.kind} stopped. Resolve its conflicts and stage them, then finish it in a terminal.`
    default:
      return mergeStoppedText('The merge')
  }
}

// " at commit 2 of 3", or '' when the operation doesn't say.
function at(what: string, { step, total }: GitOperation): string {
  return step && total ? ` at ${what} ${step} of ${total}` : ''
}

// The commit a rebase stopped at, as a sentence names it.
export function rebaseCommit({ step, total }: GitOperation): string {
  return step && total ? `commit ${step} of ${total}` : 'this commit'
}

// What an operation stopped part-way is, as a title. branch is the one
// checked out, which a merge is into.
export function operationTitle(operation: GitOperation, branch: string): string {
  const into = branch && branch !== 'HEAD' ? ` into ${branch}` : ''
  switch (operation.kind) {
    case 'rebase':
      return operation.branch ? `Rebasing ${operation.branch}` : 'Rebasing'
    case 'merge':
      return `Merging${into}`
    case 'cherry-pick':
      return `Cherry-picking${into}`
    case 'revert':
      return 'Reverting'
  }
}

// What an operation stopped part-way waits for, with conflicts files still
// conflicting. blocked is why a rebase can't go on now, as status says, or
// '': once nothing conflicts, the rebase waits for that rather than for
// Continue, which is greyed out.
export function operationWaitsText(operation: GitOperation, conflicts: number, blocked = ''): string {
  const files = conflicts === 1 ? '1 file' : `${conflicts} files`
  const resolve = conflicts === 1 ? 'Resolve it and stage it' : 'Resolve them and stage each one'
  switch (operation.kind) {
    case 'rebase': {
      // Only Abort is open, whatever else blocks Continue.
      if (operation.notBegun) {
        return `Stopped as it began, part-way through checking out what it rebases onto. Abort it to put ${operation.branch || 'the branch'} back.`
      }
      if (operation.paused) {
        // What conflicts isn't the rebase's own, such as a stash popped at
        // a break.
        const then = operation.commitFirst ? 'commit and Continue' : 'Continue'
        if (conflicts > 0) return `${files} ${conflicts === 1 ? 'conflicts' : 'conflict'}. ${resolve}, then ${then}.`
        // A break stops for changes, which git wants committed; a step that
        // Continue begins again stops for none.
        const changes = operation.commitFirst && !operation.replays ? 'Commit any changes you make, then ' : ''
        return `Paused${at('step', operation)}, with no conflicts to resolve. ${blocked || `${changes}Continue to go on.`}`
      }
      if (conflicts > 0) {
        const commit = rebaseCommit(operation)
        return `${commit.charAt(0).toUpperCase()}${commit.slice(1)} conflicts in ${files}. ${resolve}, then Continue.`
      }
      return `Nothing in ${rebaseCommit(operation)} conflicts now. ${blocked || 'Continue to commit it and go on.'}`
    }
    case 'merge':
      if (conflicts > 0) return `${files} ${conflicts === 1 ? 'conflicts' : 'conflict'}. ${resolve}, then commit to finish the merge.`
      return 'Nothing conflicts now. Commit to finish the merge.'
    default: {
      const finish = `finish or abort it in a terminal (git ${operation.kind} --continue or --abort).`
      return conflicts > 0 ? `${files} ${conflicts === 1 ? 'conflicts' : 'conflict'}. ${resolve}, then ${finish}` : `Nothing conflicts now: ${finish}`
    }
  }
}

// The checked-out branch as a label. HEAD is detached while a rebase is
// under way, so its branch is the one being rebased.
export function headLabel(status: Pick<GitStatus, 'branch' | 'operation'>): string {
  if (status.operation?.kind === 'rebase') return operationTitle(status.operation, status.branch)
  return !status.branch || status.branch === 'HEAD' ? 'Detached HEAD' : status.branch
}
