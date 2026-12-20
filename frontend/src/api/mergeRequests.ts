import { apiClient, ApiError } from './client'
import type { AgentSettings, PipelineRounds, TaskStatus } from './tasks'
import type { MergeGateState } from './pipelines'
import type { RepoDiff } from './projects'

export type MergeRequestStatus = 'open' | 'merged' | 'closed'
export type Verdict = 'approve' | 'request_changes' | 'comment'
export type MergeStrategy = 'merge' | 'squash' | 'fast-forward'

export interface MergeRequest {
  id: number
  projectId: number
  taskId: number
  // Who opened it: the user, devpad for a task, or the assistant with the
  // user's approval.
  openedBy: 'user' | 'task_agent' | 'assistant'
  title: string
  description: string
  sourceBranch: string
  targetBranch: string
  status: MergeRequestStatus
  headSha: string
  baseSha: string
  mergeSha: string
  mergedAt: string | null
  // Who merged it: the user, devpad once a review agent approved it, or
  // the upstream, where its pull request merged. Empty until it is merged.
  mergedBy: 'user' | 'auto' | 'upstream' | ''
  // You merged it although its pipeline hadn't let it through: how the
  // merge gate stood then, and the pipeline that stood. Null otherwise.
  pipelineOverride: PipelineOverride | null
  // The project's automatic review waits for the pipeline to pass.
  reviewAwaitsPipeline: boolean
  // How many files of its change devpad marks for a closer look, for each
  // reason; null while it hasn't worked them out for the head. The files
  // come with the change.
  lookClosely: LookCloselySummary | null
  createdAt: string
  updatedAt: string
  // A review agent is at work on it. Only the list sets it.
  agentReviewing: boolean
  // The pull request it became on the project's upstream, null for none.
  pullRequest: PullRequest | null
}

// The pull request a merge request became on the project's upstream, which
// you opened from it.
export interface PullRequest {
  // The upstream's forge host and path.
  host: string
  repo: string
  number: number
  // Built by devpad from the forge's own address.
  url: string
  // Where devpad pushed its branch: your fork, or the upstream itself; the
  // branch, and the commit it pushed.
  headRepo: string
  headBranch: string
  headSha: string
  // The upstream's branch it goes into.
  baseBranch: string
  draft: boolean
  openedAt: string
  // What follows is as devpad last read it from the forge, which it does
  // every few minutes while the pull request is open, and more often while
  // its merge request is on screen.
  state: PullRequestState
  // The commit its branch is at on the forge, which a maintainer's push can
  // move past headSha.
  forgeHeadSha: string
  // Once it merged: the commit the forge merged it as, and who merged it.
  mergeSha: string
  merger: string
  // When it merged or closed.
  endedAt: string | null
  review: PullRequestReview
  checks: PullRequestChecks
  // When devpad last read it, null before it has.
  checkedAt: string | null
  // Why devpad couldn't read it last time it tried, as a sentence.
  followProblem: string
  // The merge request's commits it merged without: they came after devpad
  // pushed it, so the merge request stayed open.
  unmergedCommits: number
  // What happened to it that you haven't seen, until you open the merge
  // request.
  needsYou: PullRequestNeed
}

export type PullRequestState = 'open' | 'closed' | 'merged'
// What the upstream's maintainers decided of it, '' for neither.
export type PullRequestReview = '' | 'approved' | 'changes_requested'
// What happened to it that needs you: a maintainer approved it, asked for
// changes or left new comments, or it closed, or merged without commits of
// its merge request.
export type PullRequestNeed = '' | 'approved' | 'changes_requested' | 'commented' | 'closed' | 'merged'

// A review or comment of a pull request, as devpad last read it from the
// forge. Everything in it but its ids, kind, flags and times was written by
// someone on the forge, so it shows only as text, and reaches the task's
// agent only where you send it back.
export interface PullRequestComment {
  id: number
  // A review's verdict and summary (GitHub's), a comment on a line or file
  // of the change, or one on the pull request as a whole.
  kind: 'review' | 'line' | 'conversation'
  // A review's verdict, '' for other comments.
  reviewState: '' | 'approved' | 'changes_requested' | 'commented' | 'dismissed'
  // The review a line comment was left in, and the first comment of the
  // thread a reply answers; 0 for none.
  reviewId: number
  replyTo: number
  // Who wrote it, as a login; empty where the forge gave none.
  author: string
  // One of the upstream's own people, your own account (which opened the
  // pull request), or an app's account.
  maintainer: boolean
  own: boolean
  bot: boolean
  body: string
  // Its body goes on past what devpad keeps.
  bodyCut: boolean
  // Where a line comment is: line counts in the old version of the file
  // where oldSide says so, and is 0 for a whole file.
  path: string
  line: number
  oldSide: boolean
  // The lines it was left on have changed since.
  outdated: boolean
  // Its thread is resolved, where the forge says so (GitLab).
  resolved: boolean
  commitSha: string
  // Its place on the forge, built by devpad from the forge's own address.
  url: string
  createdAt: string
  updatedAt: string
  // When devpad first read it.
  readAt: string
  // When you last sent it to the task's agent, null before.
  sentAt: string | null
}

// What a pull request's checks came to: never their output, which is on
// the forge. '' where it has none; waiting where they wait for a
// maintainer to let them run.
export interface PullRequestChecks {
  state: '' | 'pending' | 'waiting' | 'passed' | 'failed'
  total: number
  failed: number
  pending: number
  // The forge's page of them.
  url: string
}

// A merge request, in any project, whose pull request needs you.
export interface PullRequestAttention {
  projectId: number
  mergeRequestId: number
  taskId: number
  title: string
  status: MergeRequestStatus
  pullRequest: PullRequest
}

// Where a pull request from the project goes, and whether one can open.
export interface PullRequestTarget {
  ready: boolean
  // Why one can't open, as a sentence; empty when it can.
  problem: string
  host: string
  // The forge's name.
  label: string
  // The upstream's path, as its URL has it, and its page.
  repo: string
  repoUrl: string
  // Where the branch is pushed: your fork, or the upstream itself.
  headRepo: string
  headRepoUrl: string
  viaFork: boolean
  // Your account on the forge, whose token opens it.
  login: string
  // The most characters of a title and of a description devpad sends the
  // forge; 0 where it reaches none.
  titleMax: number
  bodyMax: number
}

// How an open merge request's branch stands against its open pull
// request's, as devpad last pushed it and read it.
export interface PullRequestBranch {
  // The merge request's commits devpad hasn't pushed to the pull request,
  // and those of the pull request's branch, as devpad last pushed or read
  // it, that the merge request no longer has, as after a rebase: an update
  // is waiting where ahead is more than 0 and behind is 0.
  ahead: number
  behind: number
  // The merge request has moved from where devpad pushed it, but devpad
  // couldn't count how.
  uncounted: boolean
  // Someone pushed to the pull request's branch on the forge, as the
  // upstream's maintainers can, as devpad last read it.
  forgeMoved: boolean
  // Where behind is more than 0, the commits of the pull request's branch
  // the merge request no longer has, which replacing the branch drops,
  // whoever made them; null otherwise or where devpad couldn't list them.
  dropped: CommitLog | null
}

// A pull request's title and description as its forge has them now, for
// you to edit when updating it.
export interface PullRequestText {
  // Why devpad couldn't read them, as a sentence; the rest is empty then.
  problem: string
  title: string
  body: string
  // The description was cut to the most devpad sends.
  bodyCut: boolean
  draft: boolean
  // The most characters of a title and of a description devpad sends.
  titleMax: number
  bodyMax: number
  // The merge request's title and description, as opening the pull request
  // now would start from.
  mergeRequestTitle: string
  mergeRequestBody: string
}

// What bringing a pull request up to date did.
export interface PullRequestUpdate {
  pullRequest: PullRequest
  // The merge request's commits devpad pushed to the pull request's branch,
  // and those of the pull request's branch it brought into the merge
  // request's. Replaced counts the pull request's commits a rewritten
  // branch, as after a rebase, replaced.
  pushed: number
  broughtIn: number
  replaced: number
  textUpdated: boolean
}

// What opening a pull request from a merge request starts from.
export interface PullRequestDraft {
  title: string
  body: string
  // The upstream's issue the description says it fixes, from the task.
  issue: number | null
  target: PullRequestTarget
}

// Why devpad marks a file of a change for a closer look: it deletes a test,
// or changes the pipeline file, a file the target's jobs run, another CI
// system's configuration, a lint, type-check or test setting, or a build
// script, dependency list, lockfile or toolchain pin. In the order the mark
// shows them, as the server's MarkReasons.
export type LookCloselyReason = 'tests_deleted' | 'pipeline' | 'job_file' | 'ci' | 'checks' | 'build'

// How many files the mark lists for a reason.
export interface ReasonCount {
  reason: LookCloselyReason
  files: number
}

// A file the mark lists. Its paths are the change's, which its author chose.
export interface MarkedFile {
  path: string
  oldPath?: string
  reason: LookCloselyReason
}

// The look-closely mark: files a passing pipeline can't vouch for, at most
// 50 of them, those of the first reasons first, and how many there are of
// each reason, every reason present. It never keeps a merge request from
// merging.
export interface LookClosely {
  files: MarkedFile[]
  reasons: ReasonCount[]
}

// What a merge request keeps of its mark, for the list.
export interface LookCloselySummary {
  reasons: ReasonCount[]
}

// What a merge request changes, and the files of it devpad marks.
export interface MergeRequestChange extends RepoDiff {
  lookClosely: LookClosely
  // The pipeline file the change adds, changes, renames or deletes, empty
  // when it touches none: devpad never merges such a change by itself.
  pipelineFile: string
  // The first file of agent instructions (AGENTS.md or a skill's) the
  // change adds, changes, renames or deletes, empty when it touches none:
  // devpad never merges such a change by itself either.
  instructionsFile: string
}

export interface PipelineOverride {
  state: MergeGateState
  pipelineId: number | null
}

export interface Review {
  id: number
  author: 'user' | 'agent'
  status: 'pending' | 'submitted' | 'failed'
  verdict: Verdict | ''
  body: string
  headSha: string
  workspaceId: number
  runId: number
  agentId: string
  model: string
  effort: string
  autoFix: boolean
  // round is which review of the code and review loop this is, from 1.
  round: number
  // What an agent review may spend, zero for no limit, and has spent. A
  // review of a task's merge request spends from the task's budget too.
  budgetUsd: number
  costUsd: number
  error: string
  // Why the review's approval did not merge the change into a branch the
  // project merges into automatically, in a few lowercase words.
  autoMergeError: string
  // The review agent's run has not ended, or devpad is still settling it,
  // so its approval may yet merge the change.
  finishing: boolean
  createdAt: string
  updatedAt: string
}

// REVIEW_ROUNDS is how many reviews an auto-fixing review agent makes, each
// of the task agent's fixes, before requested changes wait for the user.
// It matches maxReviewRounds on the server.
export const REVIEW_ROUNDS = 3

// task_agent is the agent working on the merge request's task, and
// assistant the assistant in the project's own workspace.
export type CommentAuthor = Review['author'] | 'task_agent' | 'assistant'

export interface ReviewComment {
  id: number
  reviewId: number
  // The first comment of the thread this one answers, or 0 when this one
  // starts a thread.
  replyTo: number
  author: CommentAuthor
  path: string
  line: number
  body: string
  headSha: string
  // The thread this comment starts must be addressed before the change can
  // merge; always false on a reply.
  blocking: boolean
  createdAt: string
  // Who resolved the thread this comment starts, and when; empty while it
  // is open, and always on a reply.
  resolvedBy: CommentAuthor | ''
  resolvedAt: string | null
}

// What moved a merge request's source branch: a task's agent finishing a
// round, a publish from the project workspace, a merge into the branch, a
// sync from the upstream, or commits brought in from its pull request's
// branch.
export type PushSource = 'task' | 'workspace' | 'merge' | 'upstream' | 'pull_request'

// The source branch moving from beforeSha to headSha, at the time devpad
// saw it.
export interface Push {
  id: number
  source: PushSource
  beforeSha: string
  headSha: string
  createdAt: string
}

// A commit the merge request proposes. authoredAt is the commit's own date,
// which whoever made it chose.
export interface Commit {
  sha: string
  parents: string[]
  author: string
  authoredAt: string
  subject: string
}

// The commits a merge request proposes, newest first. truncated says there
// were more than listed: the oldest are left out.
export interface CommitLog {
  commits: Commit[]
  truncated: boolean
}

// What a merge request shows of its task.
export interface MergeRequestTask {
  id: number
  status: TaskStatus
  workspaceId: number
  error: string
  // What the task's agent and the reviews of its merge request may spend in
  // all, zero for no limit, and have spent.
  budgetUsd: number
  costUsd: number
  pipelineRounds: PipelineRounds
}

export interface MergeRequestDetail extends MergeRequest {
  reviews: Review[]
  comments: ReviewComment[]
  // The moves of the source branch since it was opened, oldest first.
  pushes: Push[]
  ahead: number
  behind: number
  // How the branch stands against its pull request's, null unless both are
  // open.
  pullRequestBranch: PullRequestBranch | null
  // Its pull request's reviews and comments, as devpad last read them from
  // the forge, oldest first.
  pullRequestComments: PullRequestComment[]
  task: MergeRequestTask | null
}

export interface CommentInput {
  path: string
  line: number
  body: string
}

// A comment left at once, outside a review: a reply in the thread of
// replyTo, else a new thread on a line of path, or on the whole change.
export interface NewComment {
  body: string
  replyTo?: number
  path?: string
  line?: number
}

export interface MergeResult {
  mergeRequest: MergeRequest
  pushed: boolean
  pushError: string
}

export const mergeRequestApi = {
  list(projectId: number): Promise<{ mergeRequests: MergeRequest[] }> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests`)
  },

  // Opens a merge request for a published branch into a protected branch,
  // the default branch unless targetBranch says otherwise.
  create(
    projectId: number,
    input: { title: string; description: string; sourceBranch: string; targetBranch?: string },
  ): Promise<{ mergeRequest: MergeRequest }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests`, input)
  },

  get(projectId: number, id: number): Promise<{ mergeRequest: MergeRequestDetail }> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests/${id}`)
  },

  diff(projectId: number, id: number): Promise<MergeRequestChange> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests/${id}/diff`)
  },

  commits(projectId: number, id: number): Promise<CommitLog> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests/${id}/commits`)
  },

  review(projectId: number, id: number, input: { verdict: Verdict; body: string; comments: CommentInput[]; sendToAgent: boolean }): Promise<{ review: Review }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/reviews`, input)
  },

  comment(projectId: number, id: number, input: NewComment): Promise<{ comment: ReviewComment }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/comments`, input)
  },

  // Resolves the thread a comment is in, or opens it again, and returns the
  // thread's first comment.
  resolveThread(projectId: number, id: number, commentId: number, resolved: boolean): Promise<{ comment: ReviewComment }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/comments/${commentId}/resolve`, { resolved })
  },

  startAgentReview(projectId: number, id: number, input: AgentSettings & { autoFix: boolean }): Promise<{ review: Review }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/agent-reviews`, input)
  },

  // Starts an agent review that stopped before submitting again, raising
  // its own budget or its task's first when given. A review that ran picks
  // up where it stopped; one that never started starts as a new review.
  continueReview(
    projectId: number,
    id: number,
    reviewId: number,
    input: { budgetUsd?: number; taskBudgetUsd?: number },
  ): Promise<{ review: Review }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/agent-reviews/${reviewId}/continue`, input)
  },

  // overridePipeline merges although the pipeline gate is shut: the gate
  // as you saw it when you confirmed merging over it. The server refuses
  // it, with the gate as it stands (pipelineGateFromError), when the state,
  // the pipeline, the head or the target has moved on.
  merge(
    projectId: number,
    id: number,
    input: { strategy: MergeStrategy; message?: string; push: boolean; overridePipeline?: GateConfirmation },
  ): Promise<MergeResult> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/merge`, input)
  },

  close(projectId: number, id: number): Promise<{ mergeRequest: MergeRequest }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/close`, {})
  },

  resolveConflicts(projectId: number, id: number, files: string[]): Promise<void> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/resolve-conflicts`, { files })
  },

  // Where a pull request from the merge request goes, whether one can
  // open, and the title and description it starts from.
  pullRequestDraft(projectId: number, id: number): Promise<{ draft: PullRequestDraft }> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests/${id}/pull-request`)
  },

  // Pushes the branch, at headSha, which must still be the merge request's
  // head, to your fork or the upstream, and opens a pull request from it on
  // the upstream. Where your own pull request was open from the branch
  // already, the merge request keeps that one as it is, and existing says
  // so: its title, description and draft state are the forge's, not input's.
  openPullRequest(
    projectId: number,
    id: number,
    input: { title: string; body: string; draft: boolean; headSha: string },
  ): Promise<{ pullRequest: PullRequest; existing: boolean }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/pull-request`, input)
  },

  // The title and description of the merge request's open pull request as
  // its forge has them, for you to edit.
  pullRequestText(projectId: number, id: number): Promise<{ text: PullRequestText }> {
    return apiClient.get(`/api/projects/${projectId}/merge-requests/${id}/pull-request/text`)
  },

  // Brings the merge request's open pull request up to date: pushes the
  // merge request's new commits, at headSha, which must still be its head,
  // or brings in commits pushed to the pull request's branch that only add
  // to the merge request's; with replace, the commit the pull request's
  // branch is at that you agreed to replace, replaces it with the merge
  // request's rewritten branch, as after a rebase; and replaces the pull
  // request's title and description where both are given.
  updatePullRequest(
    projectId: number,
    id: number,
    input: { headSha: string; title?: string; body?: string; replace?: string },
  ): Promise<PullRequestUpdate> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/pull-request/update`, input)
  },

  // Says you've seen what happened to the merge request's pull request,
  // which then no longer needs you.
  pullRequestSeen(projectId: number, id: number): Promise<void> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/pull-request/seen`, {})
  },

  // Your merge requests, in every project, whose pull request needs you.
  pullRequestAttention(): Promise<{ items: PullRequestAttention[] }> {
    return apiClient.get('/api/pull-requests/attention')
  },

  // Starts the task's agent on the feedback for the current commit, with
  // your note and the pull request's comments you picked, by id. With
  // rebase, it asks the agent to rebase onto the latest of the target, which
  // in a contribution project devpad syncs from the upstream first: a sync
  // that fails or is still running refuses it (upstreamSyncRefusal),
  // unless withoutSync.
  sendBack(
    projectId: number,
    id: number,
    input: { message: string; pullRequestComments?: number[]; rebase?: boolean; withoutSync?: boolean },
  ): Promise<{ task: MergeRequestTask }> {
    return apiClient.post(`/api/projects/${projectId}/merge-requests/${id}/send-back`, input)
  },
}

// Returns the conflicting files of a merge the repo refused, or null.
export function mergeConflictsFromError(err: unknown): string[] | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null
  const body = err.body
  if (typeof body !== 'object' || body === null || !('conflicts' in body)) return null
  const conflicts = (body as { conflicts: unknown }).conflicts
  return Array.isArray(conflicts) ? conflicts.filter((c): c is string => typeof c === 'string') : null
}

// The pipeline gate as you saw it when you confirmed merging over it.
export interface GateConfirmation {
  state: MergeGateState
  pipelineId: number | null
  headSha: string
  targetSha: string
}

// How the pipeline gate stood when it refused a merge: what to ask the user
// to confirm merging over.
export interface PipelineGateRefusal extends GateConfirmation {
  reason: string
  overridable: boolean
  // You had confirmed merging over the gate as it stood before.
  changed: boolean
}

// What merging over the gate g confirms.
export function gateConfirmation(g: GateConfirmation): GateConfirmation {
  return { state: g.state, pipelineId: g.pipelineId, headSha: g.headSha, targetSha: g.targetSha }
}

// Returns how the pipeline gate stood when it refused a merge, or null.
export function pipelineGateFromError(err: unknown): PipelineGateRefusal | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null
  const body = err.body
  if (typeof body !== 'object' || body === null || !('pipelineGate' in body)) return null
  const gate = (body as { pipelineGate: unknown }).pipelineGate
  if (typeof gate !== 'object' || gate === null || typeof (gate as { state?: unknown }).state !== 'string') return null
  return gate as PipelineGateRefusal
}
