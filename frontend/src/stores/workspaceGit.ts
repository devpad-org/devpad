import { defineStore } from 'pinia'
import { computed, ref, shallowRef } from 'vue'
import {
  REPO_WRITE_ACTIONS,
  gitApi,
  newGitJobId,
  type GitAction,
  type GitActionOptions,
  type GitActionResult,
  type GitJob,
  type GitSshHostKey,
  type GitStatus,
} from '@/api/git'
import { projectApi, type CheckoutResult } from '@/api/projects'
import { useFileWatcher } from '@/composables/useFileWatcher'
import { useToastStore } from '@/stores/toasts'
import { GIT_REASON_TEXT, gitReasonText, lostJobText } from '@/utils/gitCopy'
import {
  HEAD_ACTIONS,
  blockedReason,
  checkoutFailedText,
  checkoutResultOf,
  gitErrorNotice,
  gitLostNotice,
  gitNoticeFor,
  gitRefusedNotice,
  jobIsLost,
  mayHaveRun,
  projectCheckoutNotice,
  readGitResult,
  unreadGitRead,
  type GitNotice,
  type GitRead,
  type GitWords,
} from '@/utils/gitResult'

// The key of the toast that shows a notice, so only the latest shows.
const NOTICE_KEY = 'git'
// How long the repo stays quiet before status is read again.
const REFRESH_DEBOUNCE_MS = 1000
// How long one request waits for a job to end, inside what a proxy in front
// of devpad lets a request take. A job that takes longer is asked for again.
const JOB_WAIT_MS = 25_000
// How long until a job is asked for again after a request for it failed, as
// while the connection is down, and the longest that grows to.
const JOB_RETRY_MS = 2000
const JOB_RETRY_MAX_MS = 10_000
// How often status is read while a job from elsewhere runs, to see it end.
const ELSEWHERE_POLL_MS = 3000

// An action this browser is running, as a job in the workspace.
export interface GitRun {
  action: GitAction
  // The control that started it, such as a branch's row, for its spinner.
  key: string
  // The file a per-file action acts on.
  path?: string
  // The job running it, which this browser named.
  job: string
  // When it began, by Date.now().
  startedAt: number
  // It has been asked to stop.
  stopping?: boolean
}

// A job running in the workspace, started here or elsewhere, such as in
// another tab or before this page loaded, as the row that offers to stop it
// shows it.
export interface GitJobRow {
  id: string
  action: string
  // When it began, by Date.now().
  startedAt: number
  stopping: boolean
}

// How a job this browser followed came out: its result, or that the
// workspace has no such job: lost, where it had answered for it before, as
// once it has started again, and unseen, where it never did, the request
// that would have started it included.
type JobEnd = { result: GitActionResult } | 'lost' | 'unseen'

export interface GitRunOptions {
  // The control that starts it; the action's name when absent.
  key?: string
  // The file a per-file action acts on. Other files' actions go on
  // meanwhile, and the agent runs them one after another.
  path?: string
  // The caller shows the result itself, so the store sets no notice.
  quiet?: boolean
}

// What an action rewrote on disk, for open editors to read again.
export interface FilesRewrite {
  // The files, as git names them (from the repo's root), such as those
  // discarded; absent when it may have rewritten any.
  files?: readonly string[]
  // When the action began, by performance.now(): the user agreed to lose
  // the unsaved changes there were then, and none they have made since.
  since: number
  // No unsaved changes are given up for it: it failed, or it isn't known
  // to have run.
  keepUnsaved?: boolean
}

// What actions may have done in a workspace the store was no longer bound
// to when they ended, which the IDE is told once it is bound there again.
interface Owed {
  workspaceId: number
  // What they may have rewritten, or null when they rewrite nothing.
  rewrite: FilesRewrite | null
  headMoved: boolean
}

// What an action came to.
export interface GitRunResult {
  read: GitRead
  // The agent's result, or null when the request failed before one.
  result: GitActionResult | null
  // What the action's notice says, set even when the run was quiet; null
  // when there is nothing to say, such as a declined SSH host key.
  notice: GitNotice | null
}

// What a run comes to for its caller once the store is bound to another
// workspace before it ends: the run was the last workspace's, so there is
// nothing to act on or say in this one.
function unboundResult(): GitRunResult {
  return { read: { outcome: 'refused', reloadFiles: false, headMoved: false }, result: null, notice: null }
}

// Whether run, running here, holds up action. Actions that write the repo
// run one at a time, as the agent runs them, but per-file actions on
// different files, which it runs one after another; a file's own actions
// wait for one another; and no action runs twice at once. Anything else,
// such as a push or a fetch, only moves refs or config, so it runs beside
// whatever else is running, as the agent lets it.
function holds(run: GitRun, action: GitAction, path?: string): boolean {
  if (run.path !== undefined && path !== undefined) return run.path === path
  if (run.action === action) return true
  return REPO_WRITE_ACTIONS.has(run.action) && REPO_WRITE_ACTIONS.has(action)
}

// The IDE's git for the workspace it shows: the only caller of git status
// and git actions. Components read status from it and run actions through
// it, so an action's result is handled, and the rest of the IDE told, even
// when the control that started it has gone. The IDE binds it to its
// workspace while that workspace runs.
export const useWorkspaceGitStore = defineStore('workspaceGit', () => {
  // The workspace bound, 0 when none is.
  const workspaceId = ref(0)
  const status = ref<GitStatus | null>(null)
  const loading = ref(false)
  // Why status couldn't be read.
  const error = ref('')
  // The actions running, each list replaced rather than changed.
  const runs = shallowRef<readonly GitRun[]>([])
  // The files per-file actions are running on.
  const busyPaths = computed<ReadonlySet<string>>(() => new Set(runs.value.flatMap((r) => (r.path === undefined ? [] : [r.path]))))
  // The action running here that can move HEAD, or null.
  const headRun = computed(() => runs.value.find((r) => HEAD_ACTIONS.has(r.action)) ?? null)
  // What an action last rewrote on disk, a new one each time, so open
  // editors reload it.
  const rewrite = shallowRef<FilesRewrite | null>(null)
  // Bumped when HEAD, or the branch it names, may have moved.
  const headRevision = ref(0)
  // An SSH host key the user is asked to trust before an action goes on.
  const hostKey = ref<GitSshHostKey | null>(null)
  const acceptingHostKey = ref(false)
  const hostKeyError = ref('')

  // Bumped by each bind, so work for a workspace no longer bound ends
  // quietly.
  let generation = 0
  // Bumped by each status read, so only the latest is kept.
  let statusSeq = 0
  let latestRead: Promise<void> | null = null
  // A refresh was put off by an action that moves HEAD running here, and no
  // read has begun since.
  let refreshOwed = false
  let owed: Owed | null = null
  // The jobs status last listed that this browser doesn't follow, with the
  // action each runs.
  let elsewhere = new Map<string, string>()
  let refreshTimer: ReturnType<typeof setTimeout> | null = null
  let hostKeyAnswer: ((trusted: boolean) => void) | null = null

  const toasts = useToastStore()
  // Pinia makes the store inside whichever component first asks for it, and
  // the watcher must not close with that component.
  const watcher = useFileWatcher(() => workspaceId.value, { closeOnUnmount: false })
  watcher.onEvent(() => scheduleRefresh())
  watcher.onResync(() => scheduleRefresh())

  // Binds the store to a workspace, or with 0 to none, dropping everything
  // it knew of the last one.
  function bind(id: number) {
    if (id === workspaceId.value) return
    generation++
    statusSeq++
    workspaceId.value = id
    status.value = null
    error.value = ''
    loading.value = false
    runs.value = []
    refreshOwed = false
    elsewhere = new Map()
    // The editor keeps its files while the workspace is down, so what an
    // action there may have done still matters once it's back.
    if (id && owed?.workspaceId !== id) owed = null
    clearRefreshTimer()
    dismissNotice()
    answerHostKey(false)
    if (id) {
      watcher.connect()
      void refresh(true)
    } else {
      watcher.disconnect()
    }
  }

  // Reads status again. While an action that moves HEAD runs here, status
  // stays as it was until the action reads what it left: half-way through a
  // rebase HEAD is detached and its files come and go, and nothing would be
  // right for long. A refresh asked for once that last read is under way may
  // be for something it missed, so it runs when the action is released.
  async function refresh(showLoading = false) {
    if (status.value && headRun.value) {
      refreshOwed = true
      return
    }
    await readStatus(showLoading)
  }

  // Reads status, keeping only the latest read's answer, which one that is
  // overtaken waits for, so status is as new as the call once it resolves.
  async function readStatus(showLoading = false) {
    const read = (latestRead = fetchStatus(showLoading))
    await read
    if (latestRead !== read) await latestRead
  }

  async function fetchStatus(showLoading: boolean) {
    const id = workspaceId.value
    if (!id) return
    clearRefreshTimer()
    refreshOwed = false
    const seq = ++statusSeq
    if (showLoading) loading.value = true
    try {
      const next = await gitApi.status(id)
      if (seq !== statusSeq) return
      status.value = next
      error.value = ''
      settleOwed()
      noteElsewhere(next)
    } catch (e) {
      if (seq !== statusSeq) return
      error.value = e instanceof Error ? e.message : 'Failed to load git status'
      settleOwed()
    } finally {
      if (seq === statusSeq) loading.value = false
    }
  }

  function scheduleRefresh(delay = REFRESH_DEBOUNCE_MS) {
    clearRefreshTimer()
    refreshTimer = setTimeout(() => void refresh(), delay)
  }

  function clearRefreshTimer() {
    if (refreshTimer) clearTimeout(refreshTimer)
    refreshTimer = null
  }

  // Tells the rest of the IDE what an action rewrote, and whether HEAD may
  // have moved.
  function tell(rewritten: FilesRewrite | null, headMoved: boolean) {
    if (rewritten) rewrite.value = rewritten
    if (headMoved) headRevision.value++
  }

  // Notes what an action that ended once the store was bound elsewhere, or
  // to nothing, may have done in its workspace, for when it is bound there
  // again: the editor keeps its files meanwhile.
  function owe(id: number, files: readonly string[] | undefined, since: number, read: GitRead) {
    if (!id || (!read.reloadFiles && !read.headMoved)) return
    if (workspaceId.value && workspaceId.value !== id) return
    const last = owed?.workspaceId === id ? owed : null
    let next: FilesRewrite | null = read.reloadFiles ? { files, since, keepUnsaved: true } : null
    if (next && last?.rewrite) {
      next = {
        files: next.files && last.rewrite.files && [...last.rewrite.files, ...next.files],
        since: Math.min(since, last.rewrite.since),
        keepUnsaved: true,
      }
    }
    owed = { workspaceId: id, rewrite: next ?? last?.rewrite ?? null, headMoved: read.headMoved || !!last?.headMoved }
    if (workspaceId.value === id) scheduleRefresh()
  }

  // Tells the rest of the IDE what is owed for the workspace now bound, once
  // its status has been read, or couldn't be: open files that can't be read
  // either then say so.
  function settleOwed() {
    const o = owed
    if (!o || o.workspaceId !== workspaceId.value) return
    owed = null
    tell(o.rewrite && { ...o.rewrite }, o.headMoved)
  }

  // Whether this browser follows the job id.
  function follows(id: string): boolean {
    return runs.value.some((r) => r.job === id)
  }

  // Looks, in status just read, for jobs this browser doesn't follow, which
  // another tab started, or this one before the page loaded. One that status
  // listed last time and no longer does has ended, with nothing here to read
  // what it did, so the IDE is told all it may have done. While any runs,
  // status is read again in a moment, since a fetch that ends changes no
  // file for the watcher to see.
  function noteElsewhere(next: GitStatus) {
    const now = new Map<string, string>()
    for (const job of next.jobs ?? []) {
      if (!follows(job.id)) now.set(job.id, job.action)
    }
    for (const [id, action] of elsewhere) {
      if (now.has(id) || follows(id)) continue
      const read = unreadGitRead(action)
      tell(read.reloadFiles ? { since: performance.now(), keepUnsaved: true } : null, read.headMoved)
    }
    elsewhere = now
    if (now.size > 0) scheduleRefresh(ELSEWHERE_POLL_MS)
  }

  // The jobs running in the workspace: this browser's own, then those from
  // elsewhere, as status last listed them.
  const jobs = computed<GitJobRow[]>(() => {
    const listed = new Map((status.value?.jobs ?? []).map((job) => [job.id, job]))
    const own = runs.value.map((r) => ({ id: r.job, action: r.action, startedAt: r.startedAt, stopping: !!r.stopping || !!listed.get(r.job)?.stopping }))
    const others = [...listed.values()]
      .filter((job) => !follows(job.id))
      .map((job) => ({ id: job.id, action: job.action, startedAt: Date.parse(job.startedAt) || Date.now(), stopping: !!job.stopping }))
    return [...own, ...others]
  })

  // Starts a job with start, which is given how long its request may wait
  // for the job to end, and follows it to its end, however long that takes
  // and whatever becomes of the requests meanwhile: the workspace keeps the
  // job, so one whose answer is lost is asked for again by its ID. It throws
  // only where start was turned down, so that there is no job.
  async function followJob(id: number, jobId: string, start: (waitMs: number) => Promise<GitJob>): Promise<JobEnd> {
    const gen = generation
    let job: GitJob | null = null
    try {
      job = await start(JOB_WAIT_MS)
    } catch (e) {
      if (!mayHaveRun(e)) throw e
    }
    let retry = JOB_RETRY_MS
    while (job?.state !== 'done') {
      try {
        job = await gitApi.job(id, jobId, JOB_WAIT_MS)
        retry = JOB_RETRY_MS
      } catch (e) {
        const gone = job ? 'lost' : 'unseen'
        if (jobIsLost(e)) return gone
        // Once the store is bound elsewhere, a job devpad won't answer for,
        // as after signing out, is given up rather than asked for for good.
        if (gen !== generation && !mayHaveRun(e)) return gone
        await new Promise((resolve) => setTimeout(resolve, retry))
        retry = Math.min(retry * 2, JOB_RETRY_MAX_MS)
      }
    }
    return job.result ? { result: job.result } : 'lost'
  }

  // Asks a job running in the workspace to stop, which stops its git as
  // ctrl-C would in a terminal. The job then ends as any does, saying what
  // it had done by then, to whoever follows it.
  async function stopJob(jobId: string) {
    const id = workspaceId.value
    if (!id) return
    setStopping(jobId, true)
    try {
      await gitApi.stopJob(id, jobId)
    } catch (e) {
      // Gone already, there is nothing to stop.
      if (jobIsLost(e) || id !== workspaceId.value) return
      setStopping(jobId, false)
      notify({ tone: 'error', text: "Couldn't stop it.", detail: e instanceof Error ? e.message : undefined })
      return
    }
    // One from elsewhere says it is stopping in status.
    if (id === workspaceId.value && !follows(jobId)) void refresh()
  }

  function setStopping(jobId: string, stopping: boolean) {
    runs.value = runs.value.map((r) => (r.job === jobId ? { ...r, stopping } : r))
  }

  // Why action can't run now, or '' when it can: an action running here
  // holds it up, or status says it's blocked. A per-file action names its
  // file.
  function whyNot(action: GitAction, path?: string): string {
    const holder = runs.value.find((r) => holds(r, action, path))
    if (holder) return GIT_REASON_TEXT.busy({ busy: { action: holder.action } })
    return whyBlocked(action)
  }

  // Why the agent's status says the repo's state, or the work holding it,
  // blocks action, or '' when neither does. Text that stays up reads this,
  // so that it doesn't come and go with each action running here.
  function whyBlocked(action: GitAction): string {
    const s = status.value
    if (!s) return ''
    const reason = blockedReason(s, action)
    if (reason) return gitReasonText(reason, { operation: s.operation, busy: s.busy }) ?? "Git can't do that right now."
    return ''
  }

  // Why an action started for a branch (onBranch), or for HEAD at a commit
  // (expectedHead), can't run now, or '' when it can: status shows another
  // branch checked out, or HEAD at another commit. The agent refuses it
  // too, for what status hasn't caught up with, and knows the branch where
  // status names none, before the first commit.
  function whyNotOn(opts: GitActionOptions): string {
    const s = status.value
    if (!s || error.value) return ''
    // A rebase stopped part-way detaches HEAD, and the agent gives its own
    // reason.
    if (opts.onBranch && !s.operation && s.branch && s.branch !== opts.onBranch) return GIT_REASON_TEXT.other_branch({})
    // Status from an agent older than expected heads gives none.
    if (opts.expectedHead !== undefined && s.head !== undefined && s.head !== opts.expectedHead) return GIT_REASON_TEXT.head_moved({})
    return ''
  }

  // Why none of the workspace's branches can be published now, or '' when
  // they can. Publishing takes a branch's commits as they are, and while an
  // action that moves HEAD runs here they may be about to change, such as
  // those a rebase is replacing, with status not yet saying so. A stopped
  // operation holds it back as it does a push.
  function whyNotPublish(): string {
    if (headRun.value) return GIT_REASON_TEXT.busy({ busy: { action: headRun.value.action } })
    return whyBlocked('push')
  }

  function can(action: GitAction, path?: string): boolean {
    return whyNot(action, path) === ''
  }

  // Whether the action started by key is running.
  function running(key: string): boolean {
    return runs.value.some((r) => r.key === key)
  }

  // Marks an action running, as a job it names, until the returned release
  // is called, which runs a refresh the action put off, and does nothing
  // once the store is bound elsewhere.
  function begin(action: GitAction, key: string, path?: string): { job: string; release: () => void } {
    const gen = generation
    const job = newGitJobId()
    runs.value = [...runs.value, { action, key, path, job, startedAt: Date.now() }]
    // A read already under way could answer half-way through the action.
    if (status.value && HEAD_ACTIONS.has(action)) statusSeq++
    return {
      job,
      release: () => {
        if (gen !== generation) return
        runs.value = runs.value.filter((r) => r.job !== job)
        if (refreshOwed) void refresh()
      },
    }
  }

  // Runs a git action in the bound workspace, as a job it follows to its
  // end, says what it came to in a notice, and tells the rest of the IDE:
  // open files reload when it rewrote them, and views of history when HEAD
  // moved, or all it may have done where its job was lost. Status is read
  // again before it resolves, so a next action sees the state this one left.
  // An action status says can't run is refused here, with the reason. One
  // that ends after the store is bound to another workspace tells its caller
  // nothing (unboundResult).
  function run(action: GitAction, opts: GitActionOptions, words: GitWords, ro: GitRunOptions = {}): Promise<GitRunResult> {
    return runSince(performance.now(), action, opts, words, ro)
  }

  // Runs an action first begun at since, which may be running again.
  async function runSince(since: number, action: GitAction, opts: GitActionOptions, words: GitWords, ro: GitRunOptions): Promise<GitRunResult> {
    const id = workspaceId.value
    const gen = generation
    const why = id ? whyNot(action, ro.path) || whyNotOn(opts) : "The workspace isn't running."
    if (why) {
      const refused = gitRefusedNotice(words, why)
      if (!ro.quiet) notify(refused)
      return { read: { outcome: 'refused', reloadFiles: false, headMoved: false }, result: null, notice: refused }
    }

    // The action holds its controls until status shows what it left.
    const { job, release } = begin(action, ro.key ?? (ro.path === undefined ? action : `${action}:${ro.path}`), ro.path)

    let result: GitActionResult | null = null
    let read: GitRead
    let note: GitNotice | null
    // A discard rewrites only the files it names, and an editor open on any
    // other file keeps its unsaved changes.
    const files = action === 'discard' && opts.files?.length ? [...opts.files] : undefined
    try {
      try {
        const end = await followJob(id, job, (waitMs) => gitApi.startJob(id, job, action, opts, waitMs))
        if (typeof end === 'string') {
          read = unreadGitRead(action)
          note = gitLostNotice(words, end === 'lost')
        } else {
          result = end.result
          read = readGitResult(action, result)
          note = gitNoticeFor(read, result, words)
        }
      } catch (e) {
        // Turned down before it started, so nothing ran.
        read = { outcome: 'refused', reloadFiles: false, headMoved: false }
        note = gitErrorNotice(words, e)
      }
      if (gen !== generation) {
        owe(id, files, since, read)
        return unboundResult()
      }
      tell(read.reloadFiles ? { files, since, keepUnsaved: read.keepUnsaved } : null, read.headMoved)
      // A fetch or push that ends while a rebase runs leaves status to it.
      await (HEAD_ACTIONS.has(action) ? readStatus() : refresh())
    } finally {
      release()
    }
    if (gen !== generation) return unboundResult()

    // Git couldn't reach a server whose key it doesn't know yet: once the
    // user trusts it, the action runs again.
    if (result?.sshHostKey) {
      if (await askHostKey(result.sshHostKey)) return runSince(since, action, opts, words, ro)
      return gen === generation ? { read, result, notice: null } : unboundResult()
    }
    if (note && !ro.quiet) notify(note)
    return { read, result, notice: note }
  }

  // Switches the project workspace to a project branch through devpad,
  // which writes the workspace repo as a checkout does, and is a job like
  // one. Callers say what it did themselves, but for a hook that failed,
  // which the notice says; a switch that didn't happen throws, with why.
  // Either way open files reload where git rewrote them, or may have.
  async function checkoutProjectBranch(projectId: number, branch: string, key = 'project-checkout'): Promise<CheckoutResult> {
    const why = whyNot('checkout')
    if (why) throw new Error(why)
    const id = workspaceId.value
    const gen = generation
    const since = performance.now()
    const { job, release } = begin('checkout', key)
    try {
      // Turned down before it started, this throws what devpad said.
      const end = await followJob(id, job, (waitMs) => projectApi.checkoutBranch(projectId, branch, job, waitMs))
      const read = typeof end === 'string' ? unreadGitRead('checkout') : readGitResult('checkout', end.result)
      if (gen !== generation) owe(id, undefined, since, read)
      else tell(read.reloadFiles ? { since, keepUnsaved: read.keepUnsaved } : null, read.headMoved)
      if (typeof end === 'string') throw new Error(`Couldn't switch to ${branch}. ${lostJobText(end === 'lost')}`)
      if (read.outcome !== 'done' && read.outcome !== 'unchanged') throw new Error(checkoutFailedText(read, end.result))
      const res = checkoutResultOf(end.result, branch)
      if (gen === generation && res.hookError) notify(projectCheckoutNotice(res))
      return res
    } finally {
      if (gen === generation) await readStatus()
      release()
    }
  }

  // Asks the user to trust an SSH host key, resolving true once they have.
  // A new question answers the last one no.
  function askHostKey(key: GitSshHostKey): Promise<boolean> {
    answerHostKey(false)
    hostKey.value = key
    hostKeyError.value = ''
    return new Promise((resolve) => {
      hostKeyAnswer = resolve
    })
  }

  async function acceptHostKey() {
    const key = hostKey.value
    const id = workspaceId.value
    if (!key || !id || acceptingHostKey.value) return
    acceptingHostKey.value = true
    hostKeyError.value = ''
    try {
      const job = newGitJobId()
      const end = await followJob(id, job, (waitMs) =>
        gitApi.startJob(id, job, 'accept-ssh-host-key', { host: key.host, keyType: key.keyType, fingerprint: key.fingerprint }, waitMs)
      )
      if (hostKey.value !== key) return
      if (typeof end === 'string' || !end.result.success) {
        hostKeyError.value = (typeof end !== 'string' && end.result.error) || 'Failed to accept the SSH host key'
        return
      }
      answerHostKey(true)
    } catch (e) {
      if (hostKey.value === key) hostKeyError.value = e instanceof Error ? e.message : 'Failed to accept the SSH host key'
    } finally {
      acceptingHostKey.value = false
    }
  }

  function declineHostKey() {
    answerHostKey(false)
  }

  function answerHostKey(trusted: boolean) {
    const answer = hostKeyAnswer
    hostKeyAnswer = null
    hostKey.value = null
    hostKeyError.value = ''
    answer?.(trusted)
  }

  // Shows a notice as a toast, in place of the last one: an error stays
  // until dismissed, and anything else goes after a few seconds.
  function notify(next: GitNotice) {
    toasts.show({ ...next, key: NOTICE_KEY })
  }

  // Takes down the notice of a workspace no longer bound.
  function dismissNotice() {
    toasts.dismissKey(NOTICE_KEY)
  }

  return {
    workspaceId,
    status,
    loading,
    error,
    runs,
    jobs,
    headRun,
    busyPaths,
    rewrite,
    headRevision,
    hostKey,
    acceptingHostKey,
    hostKeyError,
    bind,
    refresh,
    whyNot,
    whyBlocked,
    whyNotPublish,
    can,
    running,
    run,
    stopJob,
    checkoutProjectBranch,
    askHostKey,
    acceptHostKey,
    declineHostKey,
    notify,
  }
})
