import { defineStore } from 'pinia'
import { computed, ref, shallowRef } from 'vue'
import {
  REPO_WRITE_ACTIONS,
  gitApi,
  gitSshHostKeyFromError,
  type GitAction,
  type GitActionOptions,
  type GitActionResult,
  type GitSshHostKey,
  type GitStatus,
} from '@/api/git'
import { projectApi, type CheckoutResult } from '@/api/projects'
import { useFileWatcher } from '@/composables/useFileWatcher'
import { GIT_REASON_TEXT, MAY_HAVE_RUN_TEXT, gitReasonText } from '@/utils/gitCopy'
import {
  HEAD_ACTIONS,
  blockedReason,
  failedPartWay,
  gitErrorNotice,
  gitNoticeFor,
  gitRefusedNotice,
  mayHaveRun,
  projectCheckoutNotice,
  readGitResult,
  unansweredGitRead,
  type GitNotice,
  type GitRead,
  type GitWords,
} from '@/utils/gitResult'

// How long a notice that isn't an error stays up.
const NOTICE_MS = 5000
// How long the repo stays quiet before status is read again.
const REFRESH_DEBOUNCE_MS = 1000
// How long until status is read again to see whether an action whose answer
// was lost has ended.
const UNANSWERED_RETRY_MS = 3000

// An action this browser is running.
export interface GitRun {
  action: GitAction
  // The control that started it, such as a branch's row, for its spinner.
  key: string
  // The file a per-file action acts on.
  path?: string
}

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

// An action whose request failed with no result, which git may have run, or
// be running still.
interface Unanswered {
  workspaceId: number
  // What it may have rewritten, or null when it rewrites nothing.
  rewrite: FilesRewrite | null
  headMoved: boolean
  // The IDE was told once, while status couldn't be read.
  told: boolean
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
  const notice = ref<GitNotice | null>(null)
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
  // Told to the rest of the IDE once status shows the repo is free.
  let unanswered: Unanswered | null = null
  let refreshTimer: ReturnType<typeof setTimeout> | null = null
  let noticeTimer: ReturnType<typeof setTimeout> | null = null
  let hostKeyAnswer: ((trusted: boolean) => void) | null = null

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
    // The editor keeps its files while the workspace is down, so what an
    // action there may have done still matters once it's back.
    if (id && unanswered?.workspaceId !== id) unanswered = null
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
      settleUnanswered(next)
    } catch (e) {
      if (seq !== statusSeq) return
      error.value = e instanceof Error ? e.message : 'Failed to load git status'
      settleUnanswered(null)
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
  // have moved. One that surely rewrote files reloads all that an earlier
  // one whose answer was lost could have.
  function tell(rewritten: FilesRewrite | null, headMoved: boolean) {
    if (rewritten) {
      rewrite.value = rewritten
      if (unanswered && !rewritten.files && !rewritten.keepUnsaved) unanswered.rewrite = null
    }
    if (headMoved) headRevision.value++
  }

  // Notes an action that failed with no result, which the rest of the IDE is
  // told of once status shows the repo is free: until then git may still be
  // rewriting files.
  function noteUnanswered(id: number, files: readonly string[] | undefined, since: number, read: GitRead) {
    if (!id || (!read.reloadFiles && !read.headMoved)) return
    if (workspaceId.value && workspaceId.value !== id) return
    const last = unanswered?.workspaceId === id ? unanswered : null
    let next: FilesRewrite | null = read.reloadFiles ? { files, since, keepUnsaved: true } : null
    if (next && last?.rewrite) {
      next = {
        files: next.files && last.rewrite.files && [...last.rewrite.files, ...next.files],
        since: Math.min(since, last.rewrite.since),
        keepUnsaved: true,
      }
    }
    unanswered = {
      workspaceId: id,
      rewrite: next ?? last?.rewrite ?? null,
      headMoved: read.headMoved || !!last?.headMoved,
      told: false,
    }
    scheduleRefresh()
  }

  // Tells the rest of the IDE of an action whose result was lost, once
  // status, just read, shows none of devpad's actions holds the repo. While
  // one does, status is read again in a moment. So it is where it couldn't
  // be read, but the IDE is told then too, so that open files it can't read
  // either say so.
  function settleUnanswered(read: GitStatus | null) {
    const lost = unanswered
    if (!lost) return
    const over = !!read && (!read.busy || !!read.busy.terminal)
    if (over) unanswered = null
    else scheduleRefresh(UNANSWERED_RETRY_MS)
    if (!over && (read || lost.told)) return
    lost.told = true
    tell(lost.rewrite && { ...lost.rewrite }, lost.headMoved)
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
    // An agent from before status said which actions busy blocks only says
    // the repo is busy.
    if (s.busy && !Object.values(s.blocked ?? {}).includes('busy')) return GIT_REASON_TEXT.busy({ busy: s.busy })
    return ''
  }

  // Why an action started for branch can't run now, or '' when it can:
  // status shows another checked out. The agent refuses it too, for what
  // status hasn't caught up with, but one from before onBranch doesn't.
  function whyNotOn(branch: string | undefined): string {
    const s = status.value
    if (!branch || !s || error.value || s.operation || s.branch === branch) return ''
    return GIT_REASON_TEXT.other_branch({})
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

  // Marks an action running until the returned release is called, which
  // runs a refresh the action put off, and does nothing once the store is
  // bound elsewhere.
  function begin(run: GitRun): () => void {
    const gen = generation
    runs.value = [...runs.value, run]
    // A read already under way could answer half-way through the action.
    if (status.value && HEAD_ACTIONS.has(run.action)) statusSeq++
    return () => {
      if (gen !== generation) return
      runs.value = runs.value.filter((r) => r !== run)
      if (refreshOwed) void refresh()
    }
  }

  // Runs a git action in the bound workspace, says what it came to in the
  // notice, and tells the rest of the IDE: open files reload when it
  // rewrote them, and views of history when HEAD moved, or once it's over
  // where it failed with no result. Status is read again before it resolves,
  // so a next action sees the state this one left. An action status says
  // can't run is refused here, with the reason. One that ends after the store
  // is bound to another workspace tells its caller nothing (unboundResult).
  function run(action: GitAction, opts: GitActionOptions, words: GitWords, ro: GitRunOptions = {}): Promise<GitRunResult> {
    return runSince(performance.now(), action, opts, words, ro)
  }

  // Runs an action first begun at since, which may be running again.
  async function runSince(since: number, action: GitAction, opts: GitActionOptions, words: GitWords, ro: GitRunOptions): Promise<GitRunResult> {
    const id = workspaceId.value
    const gen = generation
    const why = id ? whyNot(action, ro.path) || whyNotOn(opts.onBranch) : "The workspace isn't running."
    if (why) {
      const refused = gitRefusedNotice(words, why)
      if (!ro.quiet) notify(refused)
      return { read: { outcome: 'refused', reloadFiles: false, headMoved: false }, result: null, notice: refused }
    }

    // The action holds its controls until status shows what it left.
    const release = begin({
      action,
      key: ro.key ?? (ro.path === undefined ? action : `${action}:${ro.path}`),
      path: ro.path,
    })

    let result: GitActionResult | null = null
    let read: GitRead
    let note: GitNotice | null
    let prompt: GitSshHostKey | null = null
    // A discard rewrites only the files it names, and an editor open on any
    // other file keeps its unsaved changes.
    const files = action === 'discard' && opts.files?.length ? [...opts.files] : undefined
    try {
      try {
        result = await gitApi.action(id, action, opts)
        read = readGitResult(action, result)
        note = gitNoticeFor(read, result, words)
        prompt = result.sshHostKey ?? null
      } catch (e) {
        read = unansweredGitRead(action, e)
        note = gitErrorNotice(words, e)
        prompt = gitSshHostKeyFromError(e)
        noteUnanswered(id, files, since, read)
      }
      if (gen !== generation) return unboundResult()
      if (result) tell(read.reloadFiles ? { files, since, keepUnsaved: read.keepUnsaved } : null, read.headMoved)
      // A fetch or push that ends while a rebase runs leaves status to it.
      await (HEAD_ACTIONS.has(action) ? readStatus() : refresh())
    } finally {
      release()
    }
    if (gen !== generation) return unboundResult()

    // Git couldn't reach a server whose key it doesn't know yet: once the
    // user trusts it, the action runs again.
    if (prompt) {
      if (await askHostKey(prompt)) return runSince(since, action, opts, words, ro)
      return gen === generation ? { read, result, notice: null } : unboundResult()
    }
    if (note && !ro.quiet) notify(note)
    return { read, result, notice: note }
  }

  // Switches the project workspace to a project branch through devpad,
  // which writes the workspace repo as a checkout does. Callers say what it
  // did themselves, but for a hook that failed, which the notice says. One
  // git failed part-way reloads open files, as git may have switched some.
  async function checkoutProjectBranch(projectId: number, branch: string, key = 'project-checkout'): Promise<CheckoutResult> {
    const why = whyNot('checkout')
    if (why) throw new Error(why)
    const id = workspaceId.value
    const gen = generation
    const since = performance.now()
    const release = begin({ action: 'checkout', key })
    try {
      const res = await projectApi.checkoutBranch(projectId, branch)
      if (gen === generation) {
        tell({ since }, true)
        if (res.hookError) notify(projectCheckoutNotice(res))
      }
      return res
    } catch (e) {
      if (!mayHaveRun(e)) {
        if (gen === generation && failedPartWay(e)) tell({ since, keepUnsaved: true }, false)
        throw e
      }
      noteUnanswered(id, undefined, since, unansweredGitRead('checkout', e))
      const message = e instanceof Error && e.message ? `: ${e.message}` : ''
      throw new Error(`Couldn't switch to ${branch}${message}. ${MAY_HAVE_RUN_TEXT}`)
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
      const result = await gitApi.acceptSshHostKey(id, key)
      if (hostKey.value !== key) return
      if (!result.success) {
        hostKeyError.value = result.error || 'Failed to accept the SSH host key'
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

  // Shows a notice in Source Control; one that isn't an error goes after a
  // few seconds.
  function notify(next: GitNotice) {
    if (noticeTimer) clearTimeout(noticeTimer)
    notice.value = next
    noticeTimer = next.tone === 'error' ? null : setTimeout(() => (notice.value = null), NOTICE_MS)
  }

  function dismissNotice() {
    if (noticeTimer) clearTimeout(noticeTimer)
    noticeTimer = null
    notice.value = null
  }

  return {
    workspaceId,
    status,
    loading,
    error,
    runs,
    headRun,
    busyPaths,
    notice,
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
    checkoutProjectBranch,
    askHostKey,
    acceptHostKey,
    declineHostKey,
    notify,
    dismissNotice,
  }
})
