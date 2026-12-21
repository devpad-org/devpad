import { computed, inject, ref, watch, type InjectionKey, type Ref } from 'vue'
import { projectApi, type RepoDiffFile, type WorkspaceBranchStatus } from '@/api/projects'
import {
  gateConfirmation,
  mergeConflictsFromError,
  mergeRequestApi,
  pipelineGateFromError,
  type Commit,
  type CommentInput,
  type CommitLog,
  type LookClosely,
  type MergeRequestChange,
  type MergeRequestDetail,
  type MergeStrategy,
  type GateConfirmation,
  type NewComment,
  type PipelineGateRefusal,
  type PullRequestComment,
  type PullRequestDraft,
  type PullRequestText,
  type PullRequestUpdate,
  type Push,
  type Review,
  type ReviewComment,
  type Verdict,
} from '@/api/mergeRequests'
import type { MrIconName } from '@/components/project/MrIcon.vue'
import type { SpentBudget } from '@/components/project/BudgetReached.vue'
import { taskApi, upstreamSyncRefusal, type UpstreamSyncRefusal } from '@/api/tasks'
import { branchActionError } from '@/components/project/branchErrors'
import { useActiveProjectStore } from '@/stores/activeProject'
import { useAiModelStore } from '@/stores/aiModels'
import { useAttentionStore } from '@/stores/attention'
import { useToastStore } from '@/stores/toasts'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import type { Pipeline } from '@/api/pipelines'
import { PIPELINE_COPY } from '@/components/pipeline/pipelineCopy'
import { sentence } from '@/components/pipeline/pipelineFormat'
import { STRATEGIES, authorName, autoMergeReason, dirName, errorText, plural, tooLong, type Author, type Tone } from './format'
import { createMrPipelines } from './useMrPipelines'

// The key of the toast that says what an action here did, so only the
// latest shows.
const TOAST_KEY = 'merge-request'
// Comparing the workspace's branch reads both repos, so polling does it at
// most this often.
const WORKSPACE_CHECK_MS = 15000

export type Section = 'overview' | 'changes'

// A comment that starts a thread, on a line or on the whole change, and the
// replies to it, oldest first. The first comment carries the resolution.
export interface Thread {
  root: ReviewComment
  replies: ReviewComment[]
}

// A move of the source branch and the commits it added that are still on
// the branch, newest first.
export interface PushEvent {
  push: Push
  commits: Commit[]
}

// A thread of the pull request's discussion on the forge: its first
// comment and the replies to it, oldest first.
export interface ForgeThread {
  root: PullRequestComment
  replies: PullRequestComment[]
}

// A review on the forge, with the threads its line comments start, and
// those started elsewhere that it replied in, which show where they start.
export interface ForgeReview {
  review: PullRequestComment
  threads: ForgeThread[]
  repliedIn: ForgeThread[]
}

// An entry in the activity timeline: a review's verdict, a thread, a push,
// a pipeline, or a review or thread of the pull request on the forge.
export type TimelineItem =
  | { kind: 'review'; at: string; review: Review }
  | { kind: 'thread'; at: string; thread: Thread }
  | { kind: 'push'; at: string; event: PushEvent }
  | { kind: 'pipeline'; at: string; pipeline: Pipeline }
  | { kind: 'forge-review'; at: string; forge: ForgeReview }
  | { kind: 'forge-thread'; at: string; thread: ForgeThread }

// What the activity shows: everything, or only the threads still open.
export type ActivityFilter = 'all' | 'open'

// An agent a spent budget stopped, with the budgets to raise to let it go
// on: the latest agent review, stopped before it submitted, or the task's
// agent.
export interface BudgetStop {
  budgets: SpentBudget[]
  action: string
  hint?: string
}

export interface Check {
  key: string
  tone: Tone
  icon: MrIconName
  title: string
  detail?: string
  spin?: boolean
}

// One merge request's state and actions, shared by the components that make
// up its modal. The modal creates it and provides it to its children.
export function createMergeRequestState(projectId: Ref<number>, mrId: Ref<number>) {
  const projectStore = useActiveProjectStore()
  const git = useWorkspaceGitStore()
  const aiModelStore = useAiModelStore()
  const attention = useAttentionStore()
  const toasts = useToastStore()

  const mr = ref<MergeRequestDetail | null>(null)
  const diff = ref<MergeRequestChange | null>(null)
  // The files of the change devpad marks for a closer look, which come with
  // its diff.
  const lookClosely = computed<LookClosely | null>(() => diff.value?.lookClosely ?? null)
  // The commits the merge request proposes, or null until they load or when
  // the repo can't list them.
  const commitLog = ref<CommitLog | null>(null)
  const loadError = ref('')
  const busy = ref(false)
  const section = ref<Section>('overview')

  const selectedPath = ref('')
  const fileFilter = ref('')
  const oldContent = ref('')
  const newContent = ref('')
  const fileLoading = ref(false)
  const fileError = ref('')
  // Decided from the modal's width the first time the changes are shown.
  const sideBySide = ref<boolean | null>(null)
  const reveal = ref<{ line: number } | null>(null)
  const fileCache = new Map<string, string | null>()

  const reviewOpen = ref(false)
  const reviewError = ref('')
  const verdict = ref<Verdict>('comment')
  const reviewBody = ref('')
  const drafts = ref<CommentInput[]>([])
  const draftLine = ref<number | null>(null)
  const draftBody = ref('')
  const draftError = ref('')
  // Bumped to ask the line comment form to take focus.
  const draftFocus = ref(0)
  const sendToAgent = ref(true)

  // Comments being written outside a review: one on the whole change, and a
  // reply for each thread, by its first comment's id.
  const newComment = ref('')
  const replyDrafts = ref<Record<number, string>>({})
  const activityFilter = ref<ActivityFilter>('all')

  const agentModel = ref('')
  const agentEffort = ref('')
  const autoFix = ref(true)

  // Why continuing a stopped review failed, shown with the budget it needs.
  const continueError = ref('')

  const sendBackOpen = ref(false)
  const sendBackNote = ref('')
  const sendBackError = ref('')
  // Asks the agent to rebase onto the latest of the target, and, where the
  // sync from the upstream that waits for failed, why, for you to try again
  // or send it anyway.
  const sendBackRebase = ref(false)
  const sendBackSync = ref<UpstreamSyncRefusal | null>(null)
  // The pull request's reviews and threads picked to go back with the
  // note, by the id of the review or of the thread's first comment: none
  // until you pick them.
  const sendBackPicks = ref<number[]>([])

  // The Open pull request popover: where the pull request goes and what it
  // starts from, read again each time it opens, the head it pushes, which
  // is the merge request's as it was then, and what you make of it, kept
  // while you look elsewhere in the merge request. pullRequestRead says
  // the draft has been read since the popover last opened, so what it
  // shows goes with the head it pushes.
  const pullRequestOpen = ref(false)
  const pullRequestDraft = ref<PullRequestDraft | null>(null)
  const pullRequestLoading = ref(false)
  const pullRequestRead = ref(false)
  const pullRequestHead = ref('')
  const pullRequestTitle = ref('')
  const pullRequestBody = ref('')
  const pullRequestAsDraft = ref(false)
  const pullRequestError = ref('')

  // The Update pull request popover, in the same way: the pull request's
  // title and description as its forge has them, read again each time it
  // opens, the head it pushes, and what you make of them.
  const updateOpen = ref(false)
  const updateText = ref<PullRequestText | null>(null)
  const updateLoading = ref(false)
  const updateRead = ref(false)
  const updateHead = ref('')
  const updateTitle = ref('')
  const updateBody = ref('')
  const updateError = ref('')

  // The project workspace's copy of the source branch against the project's,
  // or null when the workspace can't say, such as when it is stopped or has
  // no such branch.
  const workspaceBranch = ref<WorkspaceBranchStatus | null>(null)
  let workspaceCheckedAt = 0

  const strategy = ref<MergeStrategy>('merge')
  const pushAfterMerge = ref(true)
  // The files a merge the repo refused found conflicting.
  const mergeConflicts = ref<string[] | null>(null)
  const mergeError = ref('')
  // The pipeline gate's state you are asked to confirm merging over, with
  // why it is shut; null while not asking.
  const overrideAsk = ref<PipelineGateRefusal | null>(null)

  const pipelines = createMrPipelines(projectId, mrId, mr, () => void projectStore.refreshLatestPipelines())
  // The files that keep the branch from merging onto its target: those a
  // refused merge found, or else those the pipeline's trial merge found,
  // which a merge would find too.
  const conflicts = computed(() => mergeConflicts.value ?? pipelines.gateConflicts.value)
  // The pipeline found the branch doesn't merge onto its target as it is
  // now, so merging waits for the conflicts to be resolved.
  const gateConflicted = computed(() => pipelines.gate.value?.state === 'conflict')

  const project = computed(() => projectStore.project)
  const isOpen = computed(() => mr.value?.status === 'open')
  const files = computed(() => diff.value?.files ?? [])
  const pendingAgentReview = computed(() => mr.value?.reviews.some((r) => r.author === 'agent' && r.status === 'pending') ?? false)
  const timelineReviews = computed(() => [...(mr.value?.reviews ?? [])].sort((a, b) => a.id - b.id))

  // Every thread, oldest first.
  const threads = computed<Thread[]>(() => {
    const comments = [...(mr.value?.comments ?? [])].sort((a, b) => a.id - b.id)
    const byRoot = new Map<number, Thread>()
    for (const c of comments) {
      if (!c.replyTo) byRoot.set(c.id, { root: c, replies: [] })
    }
    for (const c of comments) {
      if (c.replyTo) byRoot.get(c.replyTo)?.replies.push(c)
    }
    return [...byRoot.values()]
  })
  const openThreads = computed(() => threads.value.filter((t) => !t.root.resolvedBy))

  // The pull request's discussion on the forge: each review with the
  // threads its line comments start, and the threads left in none.
  const forgeDiscussion = computed(() => {
    const comments = mr.value?.pullRequestComments ?? []
    const byThread = new Map<number, ForgeThread>()
    for (const c of comments) {
      if (c.kind !== 'review' && !c.replyTo) byThread.set(c.id, { root: c, replies: [] })
    }
    for (const c of comments) {
      if (c.kind !== 'review' && c.replyTo) byThread.get(c.replyTo)?.replies.push(c)
    }
    const reviews: ForgeReview[] = comments.filter((c) => c.kind === 'review').map((review) => ({ review, threads: [], repliedIn: [] }))
    const byReview = new Map(reviews.map((r) => [r.review.id, r]))
    const loose: ForgeThread[] = []
    for (const thread of byThread.values()) {
      const review = thread.root.reviewId ? byReview.get(thread.root.reviewId) : undefined
      if (review) review.threads.push(thread)
      else loose.push(thread)
      for (const r of thread.replies) {
        const replied = r.reviewId && r.reviewId !== thread.root.reviewId ? byReview.get(r.reviewId) : undefined
        if (replied && !replied.repliedIn.includes(thread)) replied.repliedIn.push(thread)
      }
    }
    return { reviews, threads: loose }
  })
  // What can be picked to send back: the reviews, and every thread's first
  // comment, by id.
  const forgePickable = computed(() => {
    const ids = new Set<number>()
    for (const r of forgeDiscussion.value.reviews) {
      ids.add(r.review.id)
      for (const t of r.threads) ids.add(t.root.id)
    }
    for (const t of forgeDiscussion.value.threads) ids.add(t.root.id)
    return ids
  })
  // The picks still on the pull request: a comment deleted on the forge
  // since you picked it goes.
  const sendBackPicked = computed(() => sendBackPicks.value.filter((id) => forgePickable.value.has(id)))
  // Every review and thread Send back takes: the picks, and the threads of
  // each review picked, those it started and those it replied in, which go
  // with it.
  const sendBackTaking = computed(() => {
    const picked = new Set(sendBackPicked.value)
    const ids = new Set(picked)
    for (const r of forgeDiscussion.value.reviews) {
      if (picked.has(r.review.id)) for (const t of [...r.threads, ...r.repliedIn]) ids.add(t.root.id)
    }
    return ids
  })

  // Picks a review or thread of the pull request for the task's agent, and
  // opens Send back with it.
  function pickForSendBack(id: number) {
    if (!sendBackPicks.value.includes(id)) sendBackPicks.value = [...sendBackPicks.value, id]
    sendBackOpen.value = true
  }

  function toggleSendBackPick(id: number) {
    sendBackPicks.value = sendBackPicks.value.includes(id) ? sendBackPicks.value.filter((p) => p !== id) : [...sendBackPicks.value, id]
  }

  // Which push added each commit still on the branch: each push takes the
  // commits its head reaches that its old head does not, newest push first
  // so a commit pushed again after a rewrite sits with its latest push. What
  // no push added, the merge request was opened with. Commit dates are left
  // out of it, since whoever made a commit chose its date.
  const commitGroups = computed(() => {
    const commits = commitLog.value?.commits ?? []
    const bySha = new Map(commits.map((c) => [c.sha, c]))
    const reach = (sha: string) => {
      const seen = new Set<string>()
      const stack = [sha]
      while (stack.length) {
        const c = bySha.get(stack.pop() as string)
        if (!c || seen.has(c.sha)) continue
        seen.add(c.sha)
        stack.push(...c.parents)
      }
      return seen
    }
    const assigned = new Set<string>()
    const byPush = new Map<number, Commit[]>()
    for (const push of [...(mr.value?.pushes ?? [])].reverse()) {
      const before = reach(push.beforeSha)
      const added = new Set([...reach(push.headSha)].filter((sha) => !before.has(sha) && !assigned.has(sha)))
      for (const sha of added) assigned.add(sha)
      byPush.set(push.id, commits.filter((c) => added.has(c.sha)))
    }
    return { opened: commits.filter((c) => !assigned.has(c.sha)), byPush }
  })
  const openedCommits = computed(() => commitGroups.value.opened)

  // A review's verdict sits where it was started, and each thread where it
  // was started, so a review agent's threads follow its verdict card. A
  // push sits where devpad saw the branch move.
  const timeline = computed<TimelineItem[]>(() => {
    const items: TimelineItem[] = timelineReviews.value.map((review) => ({ kind: 'review', at: review.createdAt, review }))
    for (const thread of threads.value) items.push({ kind: 'thread', at: thread.root.createdAt, thread })
    for (const push of mr.value?.pushes ?? []) {
      items.push({ kind: 'push', at: push.createdAt, event: { push, commits: commitGroups.value.byPush.get(push.id) ?? [] } })
    }
    for (const pipeline of pipelines.timelinePipelines.value) items.push({ kind: 'pipeline', at: pipeline.createdAt, pipeline })
    for (const forge of forgeDiscussion.value.reviews) items.push({ kind: 'forge-review', at: forge.review.createdAt, forge })
    for (const thread of forgeDiscussion.value.threads) items.push({ kind: 'forge-thread', at: thread.root.createdAt, thread })
    return items.sort((a, b) => Date.parse(a.at) - Date.parse(b.at))
  })

  const task = computed(() => mr.value?.task ?? null)
  const taskWorking = computed(() => task.value?.status === 'queued' || task.value?.status === 'in_progress')
  // The task's agent has rounds still to come: the task isn't merged or
  // cancelled.
  const taskOpen = computed(() => !!task.value && task.value.status !== 'merged' && task.value.status !== 'cancelled')
  // The task's agent can be sent back while the change waits for review, or
  // after its last round failed.
  const canSendBack = computed(
    () => isOpen.value && ['in_review', 'changes_requested', 'failed'].includes(task.value?.status ?? ''),
  )
  // The pull request's title or description, changed from what it started
  // from, which closing the modal would lose.
  const pullRequestEdited = computed(() => {
    const d = pullRequestDraft.value
    return d !== null && (pullRequestTitle.value !== d.title || pullRequestBody.value !== d.body)
  })
  // Why the forge wouldn't be sent the title or the description as it
  // stands: longer than it takes, as one started from a long merge request's
  // can be. Empty when it would.
  const pullRequestTitleProblem = computed(() =>
    tooLong('title', pullRequestTitle.value.trim(), pullRequestDraft.value?.target.titleMax ?? 0),
  )
  const pullRequestBodyProblem = computed(() =>
    tooLong('description', pullRequestBody.value, pullRequestDraft.value?.target.bodyMax ?? 0),
  )
  // The title or description of the pull request, changed from what its
  // forge has, which updating it sends and closing the modal would lose.
  const updateEdited = computed(() => {
    const t = updateText.value
    return t !== null && !t.problem && (updateTitle.value !== t.title || updateBody.value !== t.body)
  })
  const updateTitleProblem = computed(() => tooLong('title', updateTitle.value.trim(), updateText.value?.titleMax ?? 0))
  const updateBodyProblem = computed(() => tooLong('description', updateBody.value, updateText.value?.bodyMax ?? 0))
  // An open merge request's pull request is brought up to date while it is
  // open upstream.
  const canUpdatePullRequest = computed(() => isOpen.value && mr.value?.pullRequest?.state === 'open')
  // How the merge request's branch stands against its pull request's.
  const pullRequestBranch = computed(() => (canUpdatePullRequest.value ? (mr.value?.pullRequestBranch ?? null) : null))
  // Commits of the merge request wait to be pushed to its pull request.
  const updateWaiting = computed(() => {
    const b = pullRequestBranch.value
    return !!b && b.ahead > 0 && b.behind === 0
  })
  // The merge request no longer has commits of its pull request's branch,
  // as after a rebase, or devpad couldn't compare the two: the card and the
  // form warn of it, and an update replaces the pull request's branch once
  // devpad lists what that drops (updateReplaces).
  const pullRequestRewritten = computed(() => {
    const b = pullRequestBranch.value
    return !!b && (b.behind > 0 || b.uncounted)
  })
  // An update replaces the pull request's branch only once devpad has
  // counted and listed the commits that drops, for you to see as you agree.
  // Where it couldn't compare the two, a plain update reads the pull
  // request's branch first and replaces nothing, which lets it compare them
  // next time.
  const updateReplaces = computed(() => {
    const b = pullRequestBranch.value
    return !!b && b.behind > 0 && (b.dropped?.commits.length ?? 0) > 0
  })
  // An open merge request of a project with an upstream can become a pull
  // request there, once.
  const canOpenPullRequest = computed(() => isOpen.value && Boolean(project.value?.upstreamUrl) && !mr.value?.pullRequest)
  // Whether merge requests merge in devpad. In a contribution project, whose
  // changes land through pull requests, they don't: the merge card's main
  // action is the pull request instead.
  const mergesLocally = computed(() => !project.value?.landsThroughPullRequests)
  // The reviews of the current head sent back with the note: all but approvals.
  const sendBackReviews = computed(() =>
    timelineReviews.value.filter((r) => r.status === 'submitted' && r.verdict !== 'approve' && r.headSha === mr.value?.headSha),
  )

  // A protected source, such as develop released into main, is never
  // squashed or published from the workspace: it changes through merges.
  const sourceProtected = computed(() => !!mr.value && projectStore.isProtected(mr.value.sourceBranch))
  const strategies = computed(() => (sourceProtected.value ? STRATEGIES.filter((s) => s.value !== 'squash') : STRATEGIES))
  watch(strategies, (list) => {
    if (!list.some((s) => s.value === strategy.value)) strategy.value = 'merge'
  })

  // Commits on the source branch in the project workspace that this merge
  // request does not have yet. Neither a sandbox's branch nor a protected
  // branch can be published from the workspace, so they never have any.
  const unpublishedCommits = computed(() => {
    const status = workspaceBranch.value
    if (!isOpen.value || !status || status.sandboxOwned || sourceProtected.value || status.branch !== mr.value?.sourceBranch) return 0
    return status.ahead
  })
  // Publishing only fast-forwards, so a workspace branch that also lacks
  // some of the project's commits must merge them first.
  const workspaceDiverged = computed(() => unpublishedCommits.value > 0 && (workspaceBranch.value?.behind ?? 0) > 0)
  // Why the workspace's commits can't be published now, or ''.
  const publishBlocked = computed(() => git.whyNotPublish())

  // The task's budget, when its agent and the reviews of this merge request
  // have spent it.
  const spentTaskBudget = computed<SpentBudget | null>(() => {
    const t = task.value
    if (!t || t.budgetUsd <= 0 || t.costUsd < t.budgetUsd) return null
    return { key: 'task', owner: `Task #${t.id}`, label: `Task #${t.id} budget`, spentUsd: t.costUsd, budgetUsd: t.budgetUsd }
  })
  const taskBudgetHint = 'The task\'s agent and the reviews of its merge request share its budget.'

  // The latest agent review, when it stopped before submitting because a
  // budget it spends from ran out. Only a review of the change as it stands
  // can go on.
  const stoppedReview = computed(() => {
    if (!isOpen.value || pendingAgentReview.value) return null
    const review = [...timelineReviews.value].reverse().find((r) => r.author === 'agent')
    if (!review || review.status !== 'failed' || review.headSha !== mr.value?.headSha) return null
    const budgets: SpentBudget[] = []
    if (spentTaskBudget.value) budgets.push(spentTaskBudget.value)
    if (review.budgetUsd > 0 && review.costUsd >= review.budgetUsd) {
      budgets.push({ key: 'review', owner: 'This review', label: 'Review budget', spentUsd: review.costUsd, budgetUsd: review.budgetUsd })
    }
    if (!budgets.length) return null
    const stop: BudgetStop = {
      budgets,
      // A review that never ran starts afresh; one that ran picks up its
      // transcript.
      action: review.runId ? 'Raise and continue the review' : 'Raise and start the review',
      hint: spentTaskBudget.value ? taskBudgetHint : undefined,
    }
    return { review, stop }
  })

  // The task's agent, when it stopped, or its feedback waits, because the
  // task's budget is spent.
  const taskBudgetStop = computed<BudgetStop | null>(() => {
    const t = task.value
    if (!isOpen.value || stoppedReview.value || !spentTaskBudget.value || !t) return null
    if (t.status !== 'failed' && t.status !== 'changes_requested') return null
    return { budgets: [spentTaskBudget.value], action: "Raise and continue the task's agent", hint: taskBudgetHint }
  })

  const latestAgentReview = computed(() => [...timelineReviews.value].reverse().find((r) => r.author === 'agent' && r.status !== 'pending' && r.model) ?? null)
  // The model to name for a re-review, empty when the last review's can't be
  // used any more and the server will pick another.
  const rereviewModel = computed(() => {
    const model = latestAgentReview.value?.model ?? ''
    return model && aiModelStore.isModelAvailable(model) ? model : ''
  })
  const totals = computed(() =>
    files.value.reduce((sum, f) => ({ additions: sum.additions + f.additions, deletions: sum.deletions + f.deletions }), {
      additions: 0,
      deletions: 0,
    }),
  )

  // Unsubmitted review text, comments or replies, which closing the modal
  // would lose. Only an open merge request can still be commented on.
  const hasDraft = computed(
    () =>
      isOpen.value &&
      (reviewBody.value.trim() !== '' ||
        drafts.value.length > 0 ||
        draftBody.value.trim() !== '' ||
        sendBackNote.value.trim() !== '' ||
        pullRequestEdited.value ||
        updateEdited.value ||
        newComment.value.trim() !== '' ||
        Object.values(replyDrafts.value).some((d) => d.trim() !== '')),
  )

  // Files sorted so each directory's files sit together, as a tree would show them.
  const orderedFiles = computed(() =>
    [...files.value].sort((a, b) => dirName(a.path).localeCompare(dirName(b.path)) || a.path.localeCompare(b.path)),
  )

  const fileGroups = computed(() => {
    const needle = fileFilter.value.trim().toLowerCase()
    const groups: { dir: string; files: RepoDiffFile[] }[] = []
    for (const file of orderedFiles.value) {
      if (needle && !file.path.toLowerCase().includes(needle)) continue
      const dir = dirName(file.path)
      const last = groups[groups.length - 1]
      if (last && last.dir === dir) last.files.push(file)
      else groups.push({ dir, files: [file] })
    }
    return groups
  })

  const selectedIndex = computed(() => orderedFiles.value.findIndex((f) => f.path === selectedPath.value))
  const selectedFile = computed(() => orderedFiles.value[selectedIndex.value] ?? null)

  // Each file's line threads, in line order.
  const threadsByPath = computed(() => {
    const byPath = new Map<string, Thread[]>()
    for (const t of threads.value) {
      if (!t.root.path) continue
      const list = byPath.get(t.root.path) ?? []
      list.push(t)
      byPath.set(t.root.path, list)
    }
    for (const list of byPath.values()) list.sort((a, b) => a.root.line - b.root.line || a.root.id - b.root.id)
    return byPath
  })

  const selectedThreads = computed(() => threadsByPath.value.get(selectedPath.value) ?? [])
  const selectedDrafts = computed(() => drafts.value.filter((d) => d.path === selectedPath.value))
  // Lines of the current version with an open thread or a pending comment.
  // A thread on an older version may point at a line that has moved since.
  const markedLines = computed(() => [
    ...selectedThreads.value.filter((t) => !t.root.resolvedBy && t.root.headSha === mr.value?.headSha).map((t) => t.root.line),
    ...selectedDrafts.value.map((d) => d.line),
  ])

  // The newest review from each kind of reviewer.
  const latestReviews = computed(() => {
    const latest = new Map<Author, Review>()
    for (const review of timelineReviews.value) latest.set(review.author, review)
    return latest
  })

  const checks = computed<Check[]>(() => {
    const m = mr.value
    if (!m) return []
    const list: Check[] = []
    const submitted = [...latestReviews.value.values()].filter((r) => r.status === 'submitted')
    const requested = submitted.filter((r) => r.verdict === 'request_changes')
    const approved = submitted.filter((r) => r.verdict === 'approve')
    if (requested.length > 0) {
      list.push({
        key: 'review',
        tone: 'attention',
        icon: 'alert',
        title: 'Changes requested',
        detail: `${requested.map((r) => authorName(r.author)).join(' and ')} asked for changes.`,
      })
    } else if (approved.some((r) => r.headSha === m.headSha)) {
      list.push({
        key: 'review',
        tone: 'success',
        icon: 'check',
        title: 'Approved',
        detail: `Approved by ${approved.map((r) => authorName(r.author).toLowerCase()).join(' and ')}.`,
      })
    } else if (approved.length > 0) {
      list.push({ key: 'review', tone: 'warning', icon: 'clock', title: 'Approved an older commit', detail: 'New commits landed after the approval.' })
    } else {
      list.push({ key: 'review', tone: 'neutral', icon: 'comment', title: 'Not approved yet', detail: 'Review the changes or ask an agent to.' })
    }
    const open = openThreads.value.length
    if (open > 0) {
      list.push({
        key: 'threads',
        tone: 'warning',
        icon: 'comment',
        title: plural(open, 'open thread'),
        detail: 'Resolve the threads that are addressed, or have a review agent check them.',
      })
    } else if (threads.value.length > 0) {
      list.push({ key: 'threads', tone: 'success', icon: 'check-circle', title: 'All threads resolved' })
    }
    if (pendingAgentReview.value) {
      list.push({ key: 'agent', tone: 'active', icon: 'bot', title: 'Agent review in progress', detail: 'An agent is reading the change.', spin: true })
    }
    if (taskWorking.value) {
      list.push({
        key: 'task',
        tone: 'active',
        icon: 'task',
        title: task.value?.status === 'queued' ? 'Task agent queued' : 'Task agent at work',
        detail: 'The task agent is working on the feedback; its commits update this merge request when it finishes.',
        spin: true,
      })
    } else if (task.value?.status === 'failed') {
      list.push({ key: 'task', tone: 'error', icon: 'warning', title: 'The task agent stopped', detail: task.value.error || undefined })
    }
    const pipeline = pipelines.check.value
    if (pipeline) list.push(pipeline)
    if (conflicts.value) {
      list.push({
        key: 'branch',
        tone: 'error',
        icon: 'warning',
        title: 'Merge conflicts',
        detail: `${m.targetBranch} conflicts with this branch in ${plural(conflicts.value.length, 'file')}.`,
      })
    } else if (m.behind > 0) {
      list.push({
        key: 'branch',
        tone: 'warning',
        icon: 'branch',
        title: `${m.targetBranch} has moved on`,
        detail: `${plural(m.behind, 'new commit')} on ${m.targetBranch} since this branch started.`,
      })
    } else {
      list.push({ key: 'branch', tone: 'success', icon: 'branch', title: `Up to date with ${m.targetBranch}`, detail: `${plural(m.ahead, 'commit')} to merge.` })
    }
    const auto = autoMergeCheck.value
    if (auto) list.push(auto)
    return list
  })

  // A task's merge request into a branch the project merges into
  // automatically merges once a review agent approves it and its run ends,
  // and once its pipeline passes when one guards the branch. The check says
  // so, that the latest approval is about to merge it or waits for its
  // pipeline, or that it did not and why. Without a pipeline guarding the
  // branch the approval is all that stands in the way, and the check warns.
  const autoMerges = computed(() => {
    const m = mr.value
    return !!m && m.openedBy === 'task_agent' && (project.value?.autoMergeBranches ?? []).includes(m.targetBranch)
  })
  const autoMergeCheck = computed<Check | null>(() => {
    const m = mr.value
    if (!m || !autoMerges.value) return null
    const latest = timelineReviews.value[timelineReviews.value.length - 1]
    const notMerged = (why: string): Check => ({
      key: 'auto-merge',
      tone: 'warning',
      icon: 'warning',
      title: 'Not merged automatically',
      detail: `The review agent's approval didn't merge it: ${why}. Merge it yourself, or have a review agent review it again.`,
    })
    if (latest?.autoMergeError) return notMerged(autoMergeReason(latest))
    // A change to the pipeline file is the user's to merge, approved or not,
    // as the server says of the change.
    const pipelineFile = diff.value?.pipelineFile
    if (pipelineFile) {
      return { key: 'auto-merge', tone: 'warning', icon: 'warning', title: "Won't merge automatically", detail: PIPELINE_COPY.autoMergePipelineFile(pipelineFile) }
    }
    // So is a change to the agents' instructions, which review agents read
    // from the target: merged on one's approval, it would instruct every
    // later reviewer.
    const instructionsFile = diff.value?.instructionsFile
    if (instructionsFile) {
      return {
        key: 'auto-merge',
        tone: 'warning',
        icon: 'warning',
        title: "Won't merge automatically",
        detail: `It changes ${instructionsFile}, part of what every agent is told, reviewers included, which devpad never merges by itself: merge it yourself once you've read what it tells them.`,
      }
    }
    if ((diff.value?.mergeBases ?? 1) > 1) {
      return {
        key: 'auto-merge',
        tone: 'warning',
        icon: 'warning',
        title: "Won't merge automatically",
        detail: `It has more than one merge base with ${m.targetBranch}, so its review couldn't read just what merging it does: merge it yourself once you've looked at its changes.`,
      }
    }
    const gate = pipelines.gate.value
    if (latest?.author === 'agent' && latest.status === 'submitted' && latest.verdict === 'approve') {
      if (latest.finishing) {
        const waiting = !!gate?.guarded && !gate.clear && gate.waits
        return {
          key: 'auto-merge',
          tone: 'active',
          icon: 'merged',
          title: waiting ? `Merging into ${m.targetBranch} once the pipeline passes` : `Merging into ${m.targetBranch} automatically`,
          detail: waiting ? PIPELINE_COPY.autoMergeWaiting(m.targetBranch) : 'The review agent approved it; devpad merges it once the agent finishes.',
          spin: true,
        }
      }
      // Devpad settled its run without a merge or a reason: the target was
      // not merged into automatically then.
      return notMerged(`it came before ${m.targetBranch} was merged into automatically`)
    }
    const reviewer = project.value?.autoReview ? 'the automatic review' : 'a review agent you start'
    // Until the server says how the gate stands, nothing claims a pipeline
    // guards the branch.
    const guarded = !!gate?.guarded && gate.state !== 'closed'
    return {
      key: 'auto-merge',
      tone: guarded ? 'neutral' : 'warning',
      icon: guarded ? 'merged' : 'warning',
      title: `Merges into ${m.targetBranch} automatically`,
      detail: guarded ? PIPELINE_COPY.autoMergeGuarded(reviewer, m.targetBranch) : PIPELINE_COPY.autoMergeUnguarded(reviewer, m.targetBranch),
    }
  })

  const strategyHint = computed(() => {
    if (strategy.value === 'fast-forward' && (mr.value?.behind ?? 0) > 0) {
      return `${mr.value?.targetBranch} has new commits, so a fast-forward is not possible.`
    }
    return STRATEGIES.find((s) => s.value === strategy.value)?.hint ?? ''
  })

  const statusIcon = computed<MrIconName>(() => {
    if (mr.value?.status === 'merged') return 'merged'
    if (mr.value?.status === 'closed') return 'closed'
    return 'open'
  })

  // A file's open threads and pending comments.
  function commentCount(path: string): number {
    const open = threadsByPath.value.get(path)?.filter((t) => !t.root.resolvedBy).length ?? 0
    return open + drafts.value.filter((d) => d.path === path).length
  }

  // How many comments a review left, its replies in others' threads included.
  function reviewCommentCount(review: Review): number {
    return (mr.value?.comments ?? []).filter((c) => c.reviewId === review.id).length
  }

  // Says what an action did, as a toast.
  function showNotice(text: string) {
    toasts.show({ tone: 'success', text, key: TOAST_KEY })
  }

  // Says what an action couldn't do, as a toast that stays until dismissed.
  function showError(text: string) {
    toasts.show({ tone: 'error', text, key: TOAST_KEY })
  }

  // Bumped whenever the modal switches to another merge request, so responses
  // for the previous one are dropped.
  let generation = 0

  async function loadDetail(gen: number) {
    const res = await mergeRequestApi.get(projectId.value, mrId.value)
    if (gen !== generation) return
    const headChanged = mr.value?.headSha !== res.mergeRequest.headSha || mr.value?.status !== res.mergeRequest.status
    mr.value = res.mergeRequest
    void markPullRequestSeen()
    if (headChanged || !diff.value) await Promise.all([loadDiff(gen), loadCommits(gen)])
  }

  // You have the merge request in front of you, so what happened to its
  // pull request no longer needs you: once for each thing that happened.
  let seenNeed = ''
  async function markPullRequestSeen() {
    const m = mr.value
    const need = m?.pullRequest?.needsYou ?? ''
    if (!m || !need) {
      seenNeed = ''
      return
    }
    const key = `${m.id}:${need}`
    if (seenNeed === key || document.visibilityState !== 'visible') return
    seenNeed = key
    try {
      await mergeRequestApi.pullRequestSeen(projectId.value, m.id)
      attention.sawPullRequest(m.id)
    } catch {
      // The next refresh tries again.
      seenNeed = ''
    }
  }

  // Merged upstream, the change reaches the project's branches when devpad
  // syncs from the upstream, which takes your SSH key, so you start it.
  const syncing = ref(false)
  async function syncFromUpstream() {
    const id = projectId.value
    syncing.value = true
    try {
      const res = await projectApi.syncUpstream(id)
      const moved = res.branches.filter((b) => b.fastForwarded).map((b) => b.branch)
      showNotice(moved.length ? `Fast-forwarded ${moved.join(', ')} from the upstream.` : 'Synced from the upstream: no protected branch was behind it.')
    } catch (e) {
      showError(errorText(e, 'Sync failed'))
    } finally {
      syncing.value = false
    }
  }

  // The commits only add to the timeline, so it shows without them when
  // the repo can't list them.
  async function loadCommits(gen: number) {
    try {
      const res = await mergeRequestApi.commits(projectId.value, mrId.value)
      if (gen === generation) commitLog.value = res
    } catch {
      if (gen === generation) commitLog.value = null
    }
  }

  async function loadDiff(gen: number) {
    const res = await mergeRequestApi.diff(projectId.value, mrId.value)
    if (gen !== generation) return
    diff.value = res
    if (!res.files.some((f) => f.path === selectedPath.value)) {
      selectedPath.value = orderedFiles.value[0]?.path ?? ''
    } else {
      void loadFile()
    }
  }

  async function refresh() {
    const gen = generation
    void pipelines.load()
    try {
      await loadDetail(gen)
      if (gen === generation) loadError.value = ''
    } catch (e) {
      if (gen === generation) loadError.value = errorText(e, 'Failed to load the merge request')
    }
    void loadWorkspaceBranch(gen)
  }

  async function loadWorkspaceBranch(gen: number, force = false) {
    const m = mr.value
    if (!m || m.status !== 'open') {
      workspaceBranch.value = null
      return
    }
    if (!force && Date.now() - workspaceCheckedAt < WORKSPACE_CHECK_MS) return
    workspaceCheckedAt = Date.now()
    try {
      const status = await projectApi.workspaceBranchStatus(projectId.value, m.sourceBranch)
      if (gen === generation) workspaceBranch.value = status
    } catch {
      if (gen === generation) workspaceBranch.value = null
    }
  }

  async function fileAt(rev: string, path: string): Promise<string | null> {
    const key = `${rev}:${path}`
    if (fileCache.has(key)) return fileCache.get(key) ?? null
    const content = await projectApi.fileAt(projectId.value, rev, path)
    fileCache.set(key, content)
    return content
  }

  let fileRequest = 0
  async function loadFile() {
    const file = selectedFile.value
    const d = diff.value
    if (!file || !d) return
    const request = ++fileRequest
    fileError.value = ''
    if (file.binary) {
      oldContent.value = ''
      newContent.value = ''
      return
    }
    fileLoading.value = true
    try {
      const [before, after] = await Promise.all([
        file.status === 'A' ? Promise.resolve('') : fileAt(d.from, file.oldPath || file.path),
        file.status === 'D' ? Promise.resolve('') : fileAt(d.to, file.path),
      ])
      if (request !== fileRequest) return
      oldContent.value = before ?? ''
      newContent.value = after ?? ''
    } catch (e) {
      if (request === fileRequest) fileError.value = errorText(e, 'Failed to load the file')
    } finally {
      if (request === fileRequest) fileLoading.value = false
    }
  }

  function selectFile(path: string, line?: number) {
    reveal.value = line ? { line } : null
    selectedPath.value = path
  }

  function stepFile(offset: number) {
    const next = orderedFiles.value[selectedIndex.value + offset]
    if (next) selectFile(next.path)
  }

  function jumpToComment(path: string, line: number) {
    section.value = 'changes'
    selectFile(path, line)
  }

  function startComment(line: number) {
    if (!isOpen.value) return
    draftLine.value = line
    draftError.value = ''
    draftFocus.value++
  }

  watch(selectedPath, () => {
    draftLine.value = null
    draftBody.value = ''
    draftError.value = ''
    void loadFile()
  })

  // A merged or closed merge request can't take a review, so its drafts go.
  watch(
    () => mr.value?.status,
    (status) => {
      if (!status || status === 'open') return
      reviewOpen.value = false
      sendBackOpen.value = false
      pullRequestOpen.value = false
      updateOpen.value = false
      updateText.value = null
      reviewBody.value = ''
      drafts.value = []
      draftLine.value = null
      draftBody.value = ''
      draftError.value = ''
      newComment.value = ''
      replyDrafts.value = {}
    },
  )

  watch([projectId, mrId], () => {
    generation++
    pipelines.reset()
    mr.value = null
    diff.value = null
    commitLog.value = null
    workspaceBranch.value = null
    workspaceCheckedAt = 0
    fileCache.clear()
    drafts.value = []
    reviewBody.value = ''
    mergeConflicts.value = null
    overrideAsk.value = null
    reviewOpen.value = false
    sendBackOpen.value = false
    sendBackNote.value = ''
    sendBackPicks.value = []
    sendBackRebase.value = false
    sendBackSync.value = null
    pullRequestOpen.value = false
    pullRequestDraft.value = null
    pullRequestRead.value = false
    pullRequestTitle.value = ''
    pullRequestBody.value = ''
    pullRequestAsDraft.value = false
    updateOpen.value = false
    updateText.value = null
    updateRead.value = false
    updateTitle.value = ''
    updateBody.value = ''
    newComment.value = ''
    replyDrafts.value = {}
    activityFilter.value = 'all'
    void refresh()
  })

  function addDraft() {
    const line = Number(draftLine.value)
    if (!selectedPath.value || !Number.isInteger(line) || line < 1) {
      draftError.value = 'Pick a line in the new version of the file'
      return
    }
    if (!draftBody.value.trim()) {
      draftError.value = 'A comment needs some text'
      return
    }
    draftError.value = ''
    drafts.value.push({ path: selectedPath.value, line, body: draftBody.value.trim() })
    draftLine.value = null
    draftBody.value = ''
  }

  function removeDraft(draft: CommentInput) {
    drafts.value = drafts.value.filter((d) => d !== draft)
  }

  // Leaves a comment at once, outside a review. It throws, so the form that
  // sent it can say what went wrong where it is.
  async function postComment(input: NewComment) {
    await mergeRequestApi.comment(projectId.value, mrId.value, input)
    await refresh()
  }

  // Posts the line comment being written on the Changes tab at once,
  // instead of holding it for the review.
  async function commentNow() {
    const line = Number(draftLine.value)
    if (!selectedPath.value || !Number.isInteger(line) || line < 1) {
      draftError.value = 'Pick a line in the new version of the file'
      return
    }
    if (!draftBody.value.trim()) {
      draftError.value = 'A comment needs some text'
      return
    }
    draftError.value = ''
    try {
      await postComment({ path: selectedPath.value, line, body: draftBody.value.trim() })
      draftLine.value = null
      draftBody.value = ''
    } catch (e) {
      draftError.value = errorText(e, 'Failed to comment')
    }
  }

  // Replies in a thread, resolving it or opening it again after when
  // toggle is set. The reply stands even if the toggle fails.
  async function reply(thread: Thread, toggle: boolean) {
    const id = thread.root.id
    const body = (replyDrafts.value[id] ?? '').trim()
    if (body) {
      await mergeRequestApi.comment(projectId.value, mrId.value, { replyTo: id, body })
      delete replyDrafts.value[id]
    }
    try {
      if (toggle) await mergeRequestApi.resolveThread(projectId.value, mrId.value, id, !thread.root.resolvedBy)
    } finally {
      await refresh()
    }
  }

  async function setResolved(thread: Thread, resolved: boolean) {
    await mergeRequestApi.resolveThread(projectId.value, mrId.value, thread.root.id, resolved)
    await refresh()
  }

  // Runs an action. One with a form of its own says why it failed there, in
  // error; any other says it in a toast, which goes as the action is tried
  // again.
  async function act(action: () => Promise<void>, error?: Ref<string>) {
    busy.value = true
    if (error) error.value = ''
    else toasts.dismissKey(TOAST_KEY)
    try {
      await action()
    } catch (e) {
      const text = errorText(e, 'Request failed')
      if (error) error.value = text
      else showError(text)
    } finally {
      busy.value = false
    }
  }

  // Refreshes this merge request and the project's lists, whose tables
  // reflect what just happened.
  async function refreshAll() {
    void projectStore.refresh()
    await refresh()
  }

  function submitReview() {
    if (!reviewBody.value.trim() && drafts.value.length === 0 && verdict.value !== 'approve') {
      reviewError.value = 'Write a summary or add a line comment'
      return
    }
    void act(async () => {
      await mergeRequestApi.review(projectId.value, mrId.value, {
        verdict: verdict.value,
        body: reviewBody.value.trim(),
        comments: drafts.value,
        sendToAgent: verdict.value === 'request_changes' && sendToAgent.value && Boolean(mr.value?.taskId),
      })
      reviewBody.value = ''
      drafts.value = []
      verdict.value = 'comment'
      reviewOpen.value = false
      showNotice('Review submitted.')
      await refreshAll()
    }, reviewError)
  }

  function startAgentReview() {
    void act(async () => {
      await mergeRequestApi.startAgentReview(projectId.value, mrId.value, {
        model: agentModel.value || undefined,
        effort: agentEffort.value || undefined,
        autoFix: autoFix.value && Boolean(mr.value?.taskId),
      })
      showNotice('A review agent is reading the change.')
      await refreshAll()
    })
  }

  // Starts the review agent that stopped again, with the budgets that
  // stopped it raised.
  function continueReview(raised: Record<string, number>) {
    const review = stoppedReview.value?.review
    if (!review) return
    void act(async () => {
      await mergeRequestApi.continueReview(projectId.value, mrId.value, review.id, {
        budgetUsd: raised.review,
        taskBudgetUsd: raised.task,
      })
      showNotice(review.runId ? 'The review agent is picking up where it stopped.' : 'A review agent is reading the change.')
      await refreshAll()
    }, continueError)
  }

  // Raises the task's budget and starts its agent again, on any feedback
  // waiting for it.
  function continueTask(raised: Record<string, number>) {
    const t = task.value
    if (!t || raised.task === undefined) return
    void act(async () => {
      await taskApi.setBudget(projectId.value, t.id, raised.task)
      await taskApi.start(projectId.value, t.id)
      showNotice("The task's agent is picking up where it stopped.")
      await refreshAll()
    }, continueError)
  }

  // Reviews the change again with the last review agent's settings, or the
  // review agent's defaults when there was none.
  function rereview() {
    void act(async () => {
      await startRereview()
      showNotice('A review agent is reading the change again.')
      await refreshAll()
    })
  }

  async function startRereview() {
    const last = latestAgentReview.value
    await mergeRequestApi.startAgentReview(projectId.value, mrId.value, {
      agentId: last?.agentId || undefined,
      model: last?.model || undefined,
      effort: last?.effort || undefined,
      autoFix: Boolean(last?.autoFix && mr.value?.taskId),
    })
  }

  // Pushes the workspace's commits on the source branch to devpad, which
  // moves this merge request to them, and optionally has a review agent look again.
  function publishWorkspaceCommits(thenRereview: boolean) {
    const branch = mr.value?.sourceBranch
    if (!branch) return
    void act(async () => {
      let sha: string
      if (publishBlocked.value) throw new Error(publishBlocked.value)
      try {
        sha = (await projectApi.publishBranch(projectId.value, branch)).sha
      } catch (e) {
        throw new Error(branchActionError(e, `Couldn't push ${branch} to devpad`))
      }
      workspaceBranch.value = null
      // The push stands even when the review can't start, so the modal
      // catches up with it either way and the error says it went through.
      let reviewError: unknown = null
      if (thenRereview) {
        try {
          await startRereview()
        } catch (e) {
          reviewError = e
        }
      }
      await refreshAll()
      await loadWorkspaceBranch(generation, true)
      if (reviewError) {
        throw new Error(`Pushed ${sha.slice(0, 8)}, but the review could not start: ${errorText(reviewError, 'request failed')}`)
      }
      showNotice(
        thenRereview
          ? `Pushed ${sha.slice(0, 8)}. A review agent is reading the change again.`
          : `Pushed ${sha.slice(0, 8)}. This merge request now shows it.`,
      )
    })
  }

  // Sends the merge request back with your note, the feedback on this
  // commit and what you picked. Asking for a rebase in a contribution
  // project waits for a sync from the upstream first: where that fails,
  // sendBackSync says why, and withoutSync sends it anyway, for a rebase
  // onto the target as devpad last synced it.
  function sendBack(withoutSync = false) {
    const picked = sendBackPicked.value
    const rebase = sendBackRebase.value
    if (!rebase && !sendBackNote.value.trim() && sendBackReviews.value.length === 0 && openThreads.value.length === 0 && picked.length === 0) {
      sendBackError.value = 'There is no feedback on this commit yet: tell the agent what to change'
      return
    }
    sendBackSync.value = null
    void act(async () => {
      try {
        await mergeRequestApi.sendBack(projectId.value, mrId.value, {
          message: sendBackNote.value.trim(),
          pullRequestComments: picked,
          ...(rebase ? { rebase, withoutSync } : {}),
        })
      } catch (e) {
        sendBackSync.value = upstreamSyncRefusal(e)
        if (sendBackSync.value) return
        throw e
      }
      sendBackNote.value = ''
      sendBackPicks.value = []
      sendBackRebase.value = false
      sendBackOpen.value = false
      showNotice(rebase ? "Sent back to the task's agent to rebase." : "Sent back to the task's agent.")
      await refreshAll()
    }, sendBackError)
  }

  // What would hold a local merge back, which doesn't hold a pull request
  // back but is worth knowing before the maintainers see it.
  const pullRequestWarnings = computed(() => {
    const warnings: string[] = []
    const gate = pipelines.gate.value
    if (gate && !gate.clear) warnings.push(`Its pipeline hasn't let it merge here: ${sentence(gate.reason)}`)
    if ([...latestReviews.value.values()].some((r) => r.status === 'submitted' && r.verdict === 'request_changes')) {
      warnings.push('A review asked for changes to it.')
    }
    return warnings
  })

  // Opening the popover reads where the pull request goes and what it
  // starts from. A title or description you haven't changed follows the
  // merge request's, which each round of its task rewrites, so it goes with
  // the head the popover pushes; one you have changed is kept.
  watch(pullRequestOpen, (open) => {
    if (!open) return
    pullRequestHead.value = mr.value?.headSha ?? ''
    void loadPullRequestDraft()
  })

  async function loadPullRequestDraft() {
    const gen = generation
    pullRequestLoading.value = true
    pullRequestRead.value = false
    pullRequestError.value = ''
    try {
      const res = await mergeRequestApi.pullRequestDraft(projectId.value, mrId.value)
      if (gen !== generation) return
      const was = pullRequestDraft.value
      if (!was || pullRequestTitle.value === was.title) pullRequestTitle.value = res.draft.title
      if (!was || pullRequestBody.value === was.body) pullRequestBody.value = res.draft.body
      pullRequestDraft.value = res.draft
      pullRequestRead.value = true
    } catch (e) {
      if (gen === generation) pullRequestError.value = errorText(e, 'Failed to read where the pull request goes')
    } finally {
      if (gen === generation) pullRequestLoading.value = false
    }
  }

  // Pushes the branch at the head the popover opened on and opens the pull
  // request; the server refuses it if the merge request has moved since.
  // Not before the draft is read for that head, nor with a title or
  // description the forge wouldn't be sent, which would push the branch for
  // a pull request that couldn't open.
  function openPullRequest() {
    if (!pullRequestRead.value) return
    if (!pullRequestTitle.value.trim()) {
      pullRequestError.value = 'Give the pull request a title'
      return
    }
    if (pullRequestTitleProblem.value || pullRequestBodyProblem.value) return
    void act(async () => {
      const res = await mergeRequestApi.openPullRequest(projectId.value, mrId.value, {
        title: pullRequestTitle.value.trim(),
        body: pullRequestBody.value,
        draft: pullRequestAsDraft.value,
        headSha: pullRequestHead.value,
      })
      pullRequestOpen.value = false
      pullRequestDraft.value = null
      const pr = res.pullRequest
      const named = `${pr.draft ? 'draft ' : ''}pull request #${pr.number} on ${pr.repo}`
      showNotice(
        res.existing
          ? `Linked your ${named}, which was open from ${pr.headBranch} already. Its title and description are as they were.`
          : `Opened ${named}.`,
      )
      await refreshAll()
    }, pullRequestError)
  }

  // Opening the Update pull request popover reads the pull request's title
  // and description from its forge. Ones you have changed since it last
  // read them are kept; the rest follow the forge's, which a maintainer can
  // edit too.
  watch(updateOpen, (open) => {
    if (!open) return
    updateHead.value = mr.value?.headSha ?? ''
    void loadPullRequestText()
  })

  async function loadPullRequestText() {
    const gen = generation
    updateLoading.value = true
    updateRead.value = false
    updateError.value = ''
    try {
      const res = await mergeRequestApi.pullRequestText(projectId.value, mrId.value)
      if (gen !== generation) return
      const was = updateText.value
      if (!was || was.problem || updateTitle.value === was.title) updateTitle.value = res.text.title
      if (!was || was.problem || updateBody.value === was.body) updateBody.value = res.text.body
      updateText.value = res.text
      updateRead.value = true
    } catch (e) {
      if (gen === generation) updateError.value = errorText(e, "Failed to read the pull request's title and description")
    } finally {
      if (gen === generation) updateLoading.value = false
    }
  }

  // Fills in the merge request's title and description, as opening the pull
  // request now would start from, for you to edit before sending.
  function fillMergeRequestText() {
    const t = updateText.value
    if (!t) return
    updateTitle.value = t.mergeRequestTitle
    updateBody.value = t.mergeRequestBody
  }

  // Brings the pull request up to date at the head the popover opened on,
  // sending its title and description only where you changed them; the
  // server refuses it if the merge request has moved since.
  function updatePullRequest() {
    const pr = mr.value?.pullRequest
    if (!pr || !updateRead.value) return
    const sendText = updateEdited.value
    if (sendText) {
      if (!updateTitle.value.trim()) {
        updateError.value = 'Give the pull request a title'
        return
      }
      if (updateTitleProblem.value || updateBodyProblem.value) return
    }
    // Where the merge request no longer has commits devpad pushed, as after
    // a rebase, the update replaces the pull request's branch, from the
    // commit the popover showed it at, with what that drops listed.
    const replace = updateReplaces.value ? pr.headSha : undefined
    void act(async () => {
      let res: PullRequestUpdate
      try {
        res = await mergeRequestApi.updatePullRequest(projectId.value, mrId.value, {
          headSha: updateHead.value,
          ...(sendText ? { title: updateTitle.value.trim(), body: updateBody.value } : {}),
          ...(replace ? { replace } : {}),
        })
      } catch (e) {
        // The update read the pull request's branch before it refused, so
        // devpad may now compare the two, and list what replacing drops.
        void refresh()
        throw e
      }
      updateOpen.value = false
      updateText.value = null
      showNotice(updateSummary(res, pr.number))
      await refreshAll()
    }, updateError)
  }

  // What updating pull request number did, as a toast says it.
  function updateSummary(res: PullRequestUpdate, number: number): string {
    const { pushed, broughtIn, replaced, textUpdated } = res
    const said: string[] = []
    if (replaced) {
      const branch = mr.value?.sourceBranch ?? 'the merge request'
      // A branch that went back to an older commit pushes none of its own.
      said.push(
        pushed
          ? `Replaced the branch of pull request #${number} with ${branch}'s: ${plural(pushed, 'commit')} in place of ${replaced}.`
          : `Replaced the branch of pull request #${number} with ${branch}'s, dropping ${plural(replaced, 'commit')}.`,
      )
    } else if (pushed) said.push(`Pushed ${plural(pushed, 'commit')} to pull request #${number}.`)
    if (broughtIn) {
      const branch = mr.value?.sourceBranch ?? 'the branch'
      said.push(
        `Brought ${plural(broughtIn, 'commit')} pushed to pull request #${number} into ${branch}.` +
          (taskOpen.value ? " The task's agent starts from them in its next round." : ''),
      )
    }
    if (textUpdated) said.push(`Updated the title and description of pull request #${number}.`)
    return said.length ? said.join(' ') : `Pull request #${number} has this merge request's commits already.`
  }

  // Merges the merge request. While its pipeline keeps it from merging,
  // it asks first (overrideAsk), and merges over the gate only as you saw
  // it, its state, pipeline, head and target, which the server refuses,
  // asking again, once any of them has moved on.
  function merge(override?: GateConfirmation) {
    const gate = pipelines.gate.value
    if (!override && gate && !gate.clear && gate.overridable) {
      overrideAsk.value = { ...gateConfirmation(gate), reason: gate.reason, overridable: true, changed: false }
      return
    }
    void act(async () => {
      mergeConflicts.value = null
      try {
        const res = await mergeRequestApi.merge(projectId.value, mrId.value, {
          strategy: strategy.value,
          push: pushAfterMerge.value && Boolean(project.value?.upstreamUrl),
          overridePipeline: override,
        })
        overrideAsk.value = null
        if (res.pushError) {
          showError(`Merged, but the push failed: ${res.pushError}`)
        } else {
          showNotice(res.pushed ? 'Merged and pushed upstream.' : 'Merged.')
        }
        await refreshAll()
      } catch (e) {
        const files = mergeConflictsFromError(e)
        if (files) {
          overrideAsk.value = null
          mergeConflicts.value = files
          return
        }
        const refusal = pipelineGateFromError(e)
        if (refusal) {
          void pipelines.load()
          if (refusal.overridable) {
            overrideAsk.value = { ...refusal, changed: refusal.changed || override !== undefined }
            return
          }
          overrideAsk.value = null
        }
        throw e
      }
    }, mergeError)
  }

  function cancelOverride() {
    overrideAsk.value = null
  }

  function resolveConflicts() {
    const files = conflicts.value ?? []
    void act(async () => {
      await mergeRequestApi.resolveConflicts(projectId.value, mrId.value, files)
      mergeConflicts.value = null
      showNotice(`The task agent is merging ${mr.value?.targetBranch ?? 'the target branch'} in and resolving the conflicts.`)
      await refreshAll()
    }, mergeError)
  }

  function close() {
    void act(async () => {
      await mergeRequestApi.close(projectId.value, mrId.value)
      await refreshAll()
    })
  }

  function dispose() {
    generation++
    pipelines.reset()
  }

  return {
    projectId,
    mrId,
    project,
    mr,
    diff,
    lookClosely,
    commitLog,
    loadError,
    busy,
    section,
    selectedPath,
    fileFilter,
    oldContent,
    newContent,
    fileLoading,
    fileError,
    sideBySide,
    reveal,
    reviewOpen,
    reviewError,
    verdict,
    reviewBody,
    drafts,
    draftLine,
    draftBody,
    draftError,
    draftFocus,
    sendToAgent,
    newComment,
    replyDrafts,
    activityFilter,
    agentModel,
    agentEffort,
    autoFix,
    sendBackOpen,
    sendBackNote,
    sendBackError,
    sendBackRebase,
    sendBackSync,
    sendBackPicks,
    sendBackPicked,
    sendBackTaking,
    forgeDiscussion,
    pickForSendBack,
    toggleSendBackPick,
    pullRequestOpen,
    pullRequestDraft,
    pullRequestLoading,
    pullRequestRead,
    pullRequestHead,
    pullRequestTitle,
    pullRequestBody,
    pullRequestAsDraft,
    pullRequestError,
    pullRequestTitleProblem,
    pullRequestBodyProblem,
    pullRequestWarnings,
    canOpenPullRequest,
    mergesLocally,
    openPullRequest,
    updateOpen,
    updateText,
    updateLoading,
    updateRead,
    updateHead,
    updateTitle,
    updateBody,
    updateError,
    updateTitleProblem,
    updateBodyProblem,
    canUpdatePullRequest,
    taskOpen,
    pullRequestBranch,
    updateWaiting,
    pullRequestRewritten,
    updateReplaces,
    fillMergeRequestText,
    updatePullRequest,
    syncing,
    syncFromUpstream,
    strategy,
    pushAfterMerge,
    conflicts,
    mergeError,
    overrideAsk,
    cancelOverride,
    gateConflicted,
    isOpen,
    files,
    pendingAgentReview,
    timelineReviews,
    timeline,
    openedCommits,
    threads,
    openThreads,
    task,
    taskWorking,
    canSendBack,
    sendBackReviews,
    workspaceBranch,
    publishBlocked,
    unpublishedCommits,
    workspaceDiverged,
    latestAgentReview,
    rereviewModel,
    totals,
    hasDraft,
    orderedFiles,
    fileGroups,
    selectedIndex,
    selectedFile,
    selectedThreads,
    selectedDrafts,
    markedLines,
    latestReviews,
    checks,
    pipelines,
    strategyHint,
    strategies,
    statusIcon,
    commentCount,
    reviewCommentCount,
    refresh,
    selectFile,
    stepFile,
    jumpToComment,
    startComment,
    addDraft,
    removeDraft,
    postComment,
    commentNow,
    reply,
    setResolved,
    submitReview,
    startAgentReview,
    continueReview,
    continueTask,
    continueError,
    stoppedReview,
    taskBudgetStop,
    rereview,
    publishWorkspaceCommits,
    sendBack,
    merge,
    resolveConflicts,
    close,
    dispose,
  }
}

export type MergeRequestState = ReturnType<typeof createMergeRequestState>

export const mergeRequestKey: InjectionKey<MergeRequestState> = Symbol('mergeRequest')

// The state of the merge request whose modal this component sits in.
export function useMergeRequest(): MergeRequestState {
  const state = inject(mergeRequestKey)
  if (!state) throw new Error('useMergeRequest needs a MergeRequestModal ancestor')
  return state
}
