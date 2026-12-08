import { ApiError, apiClient } from './client'

export interface GitFileStatus {
  path: string
  statusCode: string
  status: string
  staged: boolean
}

export interface GitStatus {
  isRepo: boolean
  branch: string
  // HEAD's commit, '' before the first commit, which an action the user
  // agreed to for HEAD as it was names (expectedHead). Absent from an agent
  // older than expected heads, which checks none.
  head?: string
  files: GitFileStatus[]
  ahead: number
  behind: number
  remotes: string[]
  userName: string
  userEmail: string
  // A rebase, merge, cherry-pick or revert stopped part-way, absent when
  // there is none.
  operation?: GitOperation | null
  // Each action the repo's state blocks, with the reason, which the agent
  // also refuses it for. Absent from an agent older than the guard.
  blocked?: Partial<Record<GitAction, GitReason>>
  // Work holding the repo, which refuses every action that writes it.
  busy?: GitBusy | null
  // The git actions running in the workspace, here or from elsewhere, such
  // as another tab; none is an empty list. Absent or null from an agent
  // older than jobs, which a workspace keeps until it starts again, and on
  // which devpad runs no git action (agentOutdated in utils/gitResult.ts).
  jobs?: GitJob[] | null
}

// A git action running in the workspace, or one that has ended, with what
// it came to. The workspace's agent keeps it, so the request that starts one
// needn't last as long as git does: the IDE names the job, and reads it by
// that name however long it takes, and whatever becomes of its requests
// meanwhile.
export interface GitJob {
  id: string
  // The action, as GitAction names it.
  action: string
  // starting: devpad has yet to hand it to the workspace, as while a
  // project branch's bundle is on its way.
  state: 'starting' | 'running' | 'done'
  startedAt: string
  finishedAt?: string
  // A running job that has been asked to stop.
  stopping?: boolean
  // What a job that is done came to.
  result?: GitActionResult
}


// The actions a git job runs (POST /git/jobs).
export type GitAction =
  | 'stage'
  | 'unstage'
  | 'discard'
  | 'commit'
  | 'checkout'
  | 'checkout-new'
  | 'merge'
  | 'merge-abort'
  | 'rebase'
  | 'rebase-continue'
  | 'rebase-skip'
  | 'rebase-abort'
  | 'pull'
  | 'push'
  | 'fetch'
  | 'init'
  | 'clone'
  | 'delete-branch'
  | 'force-delete-branch'
  | 'remote-add'
  | 'remote-remove'
  | 'remote-rename'
  | 'remote-set-url'
  | 'set-config'
  | 'accept-ssh-host-key'

// The actions that write the workspace repo's index, HEAD or work tree,
// which the agent runs one at a time (its gitWriteActions, which a Go test
// holds this to). The rest only move refs or config, so they run beside
// anything.
export const REPO_WRITE_ACTIONS: ReadonlySet<GitAction> = new Set<GitAction>([
  'stage',
  'unstage',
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
  'discard',
  'init',
  'clone',
])

// What an action is sent besides its name; each action reads the fields it
// needs.
export interface GitActionOptions {
  files?: string[]
  message?: string
  branch?: string
  remote?: string
  url?: string
  newName?: string
  userName?: string
  userEmail?: string
  host?: string
  keyType?: string
  fingerprint?: string
  // Stage conflicted files that still hold conflict markers.
  force?: boolean
  // The branch the action was started for, which the agent refuses it once
  // another is checked out.
  onBranch?: string
  // The commit HEAD must be at, as status gives it ('' for none yet): the
  // agent refuses the action (head_moved) once HEAD has moved. Only for
  // what the user agreed to for HEAD as it was, such as a rebase confirmed
  // to rewrite published commits; most actions act on the branch as it is.
  expectedHead?: string
  // Refuse a rebase that would rewrite commits the project's copy of the
  // branch already has, until the user has confirmed it.
  keepPublished?: boolean
}

// Why the agent refused or failed an action.
export type GitReason =
  | 'busy'
  | 'operation_in_progress'
  | 'no_operation'
  | 'conflicts_unresolved'
  | 'conflict_markers'
  | 'unstaged_changes'
  | 'nothing_to_skip'
  | 'rebase_not_begun'
  | 'nothing_to_commit'
  | 'dirty_worktree'
  | 'other_branch'
  // HEAD isn't at the commit the action expected (expectedHead).
  | 'head_moved'
  | 'published_commits'
  | 'not_fully_merged'
  | 'ssh_host_key'
  // The user stopped the action.
  | 'cancelled'
  // The workspace stopped as the action ran.
  | 'workspace_stopped'
  // Devpad's own: the workspace's agent is older than git jobs.
  | 'agent_outdated'

// Work holding a workspace repo: one of devpad's git actions, or git run
// outside them, such as a rebase in a terminal.
export interface GitBusy {
  // The action, or the git subcommand a terminal runs.
  action: string
  terminal?: boolean
  // When devpad's action started.
  since?: string
  // The job running devpad's action, by which it can be stopped.
  job?: string
}

// A rebase, merge, cherry-pick or revert that has stopped part-way,
// usually on a conflict, for the user to finish or abort. Its conflicted
// files have the status 'conflicted' until they are staged. Devpad starts
// only rebases and merges; the others come from a terminal.
export interface GitOperation {
  kind: 'rebase' | 'merge' | 'cherry-pick' | 'revert'
  // The branch being rebased, since HEAD is detached meanwhile.
  branch?: string
  // The commit a rebase stopped at, counting from 1, of total.
  step?: number
  total?: number
  // A rebase that waits with no commit half-applied, as at an edit step of
  // an interactive one: there is no commit to skip.
  paused?: boolean
  // A rebase that won't go on until what's staged has been committed, as at
  // a break step of an interactive one, rather than Continue committing it.
  commitFirst?: boolean
  // A paused rebase whose Continue begins its step again, as one git was
  // stopped part-way through: changes to tracked files may be what git had
  // written for it, which it writes again, rather than the user's own.
  replays?: boolean
  // A rebase stopped before its first commit, part-way through checking out
  // what it rebases onto, with HEAD still on the branch: what the checkout
  // wrote shows as changes, and only Abort puts the branch back.
  notBegun?: boolean
}

export interface GitCommit {
  hash: string
  shortHash: string
  parents?: string[]
  author: string
  email: string
  timestamp: string
  message: string
}

export interface GitCommitFile {
  path: string
  oldPath?: string
  status: string
}

export interface GitFileDiff {
  path: string
  oldPath?: string
  status: string
  oldContent: string
  newContent: string
  oldFileName: string
  newFileName: string
}

export interface GitBranch {
  name: string
  hash: string
  upstream: string
  current: boolean
  remote: boolean
  remoteName?: string
  remoteBranch?: string
}

export interface GitBranches {
  branches: GitBranch[]
  current: string
}

export interface GitRemote {
  name: string
  fetchUrl: string
  pushUrl: string
}

export interface GitSshHostKey {
  host: string
  keyType: string
  fingerprint: string
  rawOutput?: string
}

// What an action did, worked out from the repo before and after it.
export interface GitActionResult {
  success: boolean
  outcome: GitOutcome
  reason?: GitReason
  // Git's own text, for showing only.
  output: string
  error?: string
  headBefore?: string
  headAfter?: string
  // Files on disk changed, so open editors are stale.
  reloadFiles?: boolean
  // The rebase or merge left stopped part-way.
  operation?: GitOperation
  // The commit a commit action made.
  commit?: string
  // What the post-checkout hook said, or how it ended, where it failed once
  // a checkout had switched branches, which is done all the same.
  hookError?: string
  // The conflicted files Stage all left out, or those a conflict_markers
  // refusal names.
  paths?: string[]
  // What a switch to a project branch brought into the workspace.
  checkout?: GitProjectCheckout
  sshHostKey?: GitSshHostKey
}

// What a switch to a project branch brought into the workspace's repo.
export interface GitProjectCheckout {
  branch: string
  // The workspace's copy of the project's branch, devpad/<branch>, and its
  // commit once the bundle is in.
  upstream: string
  upstreamSha?: string
  // The workspace had no such branch, and got one from the project's.
  created?: boolean
}

// done: it did what it was asked. unchanged: a merge, pull, rebase or
// checkout with nothing to do. stopped: a rebase or merge stopped part-way.
// refused: devpad stopped it before git ran. failed: git ran and failed.
export type GitOutcome = 'done' | 'unchanged' | 'stopped' | 'refused' | 'failed'

interface GitLogResponse {
  commits: GitCommit[]
}

interface GitDiffResponse {
  diff: string
}

interface GitCommitFilesResponse {
  files: GitCommitFile[]
}

interface GitRemotesResponse {
  remotes: GitRemote[]
}

export const gitApi = {
  status(workspaceId: number): Promise<GitStatus> {
    return apiClient.get<GitStatus>(`/api/workspaces/${workspaceId}/git/status`)
  },

  log(workspaceId: number, count = 50, opts: { allBranches?: boolean } = {}): Promise<GitLogResponse> {
    const params = new URLSearchParams({ count: String(count) })
    if (opts.allBranches) params.set('all', 'true')
    return apiClient.get<GitLogResponse>(
      `/api/workspaces/${workspaceId}/git/commits?${params}`
    )
  },

  branches(workspaceId: number): Promise<GitBranches> {
    return apiClient.get<GitBranches>(`/api/workspaces/${workspaceId}/git/branches`)
  },

  commitFiles(workspaceId: number, commit: string): Promise<GitCommitFile[]> {
    const params = new URLSearchParams({ commit })
    return apiClient
      .get<GitCommitFilesResponse>(`/api/workspaces/${workspaceId}/git/commit-files?${params}`)
      .then((r) => r.files)
  },

  commitFileDiff(
    workspaceId: number,
    commit: string,
    path: string,
    oldPath?: string
  ): Promise<GitFileDiff> {
    const params = new URLSearchParams({ commit, path })
    if (oldPath) params.set('oldPath', oldPath)
    return apiClient.get<GitFileDiff>(
      `/api/workspaces/${workspaceId}/git/commit-diff?${params}`
    )
  },

  fileDiff(workspaceId: number, path: string, staged = false): Promise<GitFileDiff> {
    const params = new URLSearchParams({ path })
    if (staged) params.set('staged', 'true')
    return apiClient.get<GitFileDiff>(
      `/api/workspaces/${workspaceId}/git/file-diff?${params}`
    )
  },

  remotes(workspaceId: number): Promise<GitRemote[]> {
    return apiClient
      .get<GitRemotesResponse>(`/api/workspaces/${workspaceId}/git/remotes`)
      .then((r) => r.remotes)
  },

  diff(workspaceId: number, path?: string, staged = false): Promise<string> {
    const params = new URLSearchParams()
    if (path) params.set('path', path)
    if (staged) params.set('staged', 'true')
    return apiClient
      .get<GitDiffResponse>(`/api/workspaces/${workspaceId}/git/diff?${params}`)
      .then((r) => r.diff)
  },

  // Starts a git action as the job id, and answers with the job, once it
  // has ended if that is within waitMs. Only the workspace git store calls
  // it, so that every action's result reaches the rest of the IDE.
  startJob(workspaceId: number, id: string, action: GitAction, opts: GitActionOptions = {}, waitMs = 0): Promise<GitJob> {
    return apiClient.post<GitJob>(
      `/api/workspaces/${workspaceId}/git/jobs?wait_ms=${waitMs}`,
      {
        id,
        action,
        files: opts.files ?? [],
        message: opts.message ?? '',
        branch: opts.branch ?? '',
        remote: opts.remote ?? '',
        url: opts.url ?? '',
        newName: opts.newName ?? '',
        userName: opts.userName ?? '',
        userEmail: opts.userEmail ?? '',
        host: opts.host ?? '',
        keyType: opts.keyType ?? '',
        fingerprint: opts.fingerprint ?? '',
        force: opts.force ?? false,
        onBranch: opts.onBranch ?? '',
        // Left out when undefined, as '' expects HEAD to have no commit.
        expectedHead: opts.expectedHead,
        keepPublished: opts.keepPublished ?? false,
      }
    )
  },

  // Reads the job id, first waiting up to waitMs for it to end. A 404 is a
  // workspace that has no such job, as once it has started again.
  job(workspaceId: number, id: string, waitMs = 0): Promise<GitJob> {
    return apiClient.get<GitJob>(`/api/workspaces/${workspaceId}/git/jobs/${encodeURIComponent(id)}?wait_ms=${waitMs}`)
  },

  // Asks the job id to stop, which stops its git as ctrl-C would. The job
  // ends once git has gone.
  stopJob(workspaceId: number, id: string): Promise<GitJob> {
    return apiClient.post<GitJob>(`/api/workspaces/${workspaceId}/git/jobs/${encodeURIComponent(id)}/stop`, {})
  },
}

// A name for a job, which its caller chooses so that it can ask for the job
// by it where starting it got no answer. Not randomUUID, which a page served
// over plain HTTP hasn't got.
export function newGitJobId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return `ide-${Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')}`
}

export function gitSshHostKeyFromError(err: unknown): GitSshHostKey | null {
  if (!(err instanceof ApiError) || !isRecord(err.body)) return null
  const hostKey = err.body.sshHostKey
  return isGitSshHostKey(hostKey) ? hostKey : null
}

function isGitSshHostKey(value: unknown): value is GitSshHostKey {
  return isRecord(value) &&
    typeof value.host === 'string' &&
    typeof value.keyType === 'string' &&
    typeof value.fingerprint === 'string' &&
    (value.rawOutput === undefined || typeof value.rawOutput === 'string')
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}
