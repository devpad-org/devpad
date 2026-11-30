import { defineStore } from 'pinia'
import { ref } from 'vue'
import {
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
import { GIT_REASON_TEXT, gitReasonText } from '@/utils/gitCopy'
import {
  gitErrorNotice,
  gitNoticeFor,
  gitRefusedNotice,
  readGitResult,
  unreachedGitRead,
  type GitNotice,
  type GitRead,
  type GitWords,
} from '@/utils/gitResult'

// How long a notice that isn't an error stays up.
const NOTICE_MS = 5000
// How long the repo stays quiet before status is read again.
const REFRESH_DEBOUNCE_MS = 1000

// An action this browser is running.
export interface GitRun {
  action: GitAction
  // The control that started it, such as a branch's row, for its spinner.
  key: string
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

// What an action came to.
export interface GitRunResult {
  read: GitRead
  // The agent's result, or null when the request failed before one.
  result: GitActionResult | null
  // What the action's notice says, set even when the run was quiet; null
  // when there is nothing to say, such as a declined SSH host key.
  notice: GitNotice | null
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
  // The action running, other than per-file ones.
  const inFlight = ref<GitRun | null>(null)
  // The files per-file actions are running on.
  const busyPaths = ref<ReadonlySet<string>>(new Set())
  const notice = ref<GitNotice | null>(null)
  // Bumped when an action rewrote files on disk, so open editors reload.
  const filesRevision = ref(0)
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
  let refreshTimer: ReturnType<typeof setTimeout> | null = null
  let noticeTimer: ReturnType<typeof setTimeout> | null = null
  let hostKeyAnswer: ((trusted: boolean) => void) | null = null

  // Pinia makes the store inside whichever component first asks for it, and
  // the watcher must not close with that component.
  const watcher = useFileWatcher(() => workspaceId.value, { closeOnUnmount: false })
  watcher.onEvent(scheduleRefresh)
  watcher.onResync(scheduleRefresh)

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
    inFlight.value = null
    busyPaths.value = new Set()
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

  // Reads status again, keeping only the latest read's answer.
  async function refresh(showLoading = false) {
    const id = workspaceId.value
    if (!id) return
    clearRefreshTimer()
    const seq = ++statusSeq
    if (showLoading) loading.value = true
    try {
      const next = await gitApi.status(id)
      if (seq !== statusSeq) return
      status.value = next
      error.value = ''
    } catch (e) {
      if (seq !== statusSeq) return
      error.value = e instanceof Error ? e.message : 'Failed to load git status'
    } finally {
      if (seq === statusSeq) loading.value = false
    }
  }

  function scheduleRefresh() {
    clearRefreshTimer()
    refreshTimer = setTimeout(() => void refresh(), REFRESH_DEBOUNCE_MS)
  }

  function clearRefreshTimer() {
    if (refreshTimer) clearTimeout(refreshTimer)
    refreshTimer = null
  }

  // Why action can't run now, or '' when it can: another action is running
  // here, or the agent's status says the repo's state or the work holding
  // it blocks the action. A per-file action names its file.
  function whyNot(action: GitAction, path?: string): string {
    const running = inFlight.value
    if (running) return GIT_REASON_TEXT.busy({ busy: { action: running.action } })
    if (path === undefined ? busyPaths.value.size > 0 : busyPaths.value.has(path)) {
      return GIT_REASON_TEXT.busy({ busy: { action } })
    }
    const s = status.value
    if (!s) return ''
    const reason = s.blocked?.[action]
    if (reason) return gitReasonText(reason, { operation: s.operation, busy: s.busy }) ?? "Git can't do that right now."
    // An agent from before status said which actions busy blocks only says
    // the repo is busy.
    if (s.busy && !Object.values(s.blocked ?? {}).includes('busy')) return GIT_REASON_TEXT.busy({ busy: s.busy })
    return ''
  }

  function can(action: GitAction, path?: string): boolean {
    return whyNot(action, path) === ''
  }

  // Whether the action started by key is running.
  function running(key: string): boolean {
    return inFlight.value?.key === key
  }

  // Runs a git action in the bound workspace, says what it came to in the
  // notice, and tells the rest of the IDE: open files reload when it
  // rewrote them, and views of history when HEAD moved. Status is read
  // again before it resolves, so a next action sees the state this one
  // left. An action status says can't run is refused here, with the reason.
  async function run(action: GitAction, opts: GitActionOptions, words: GitWords, ro: GitRunOptions = {}): Promise<GitRunResult> {
    const id = workspaceId.value
    const gen = generation
    const why = id ? whyNot(action, ro.path) : "The workspace isn't running."
    if (why) {
      const refused = gitRefusedNotice(words, why)
      if (!ro.quiet) notify(refused)
      return { read: { outcome: 'refused', reloadFiles: false, headMoved: false }, result: null, notice: refused }
    }

    // The action holds its controls until status shows what it left.
    if (ro.path !== undefined) busyPaths.value = new Set(busyPaths.value).add(ro.path)
    else inFlight.value = { action, key: ro.key ?? action }
    const release = () => {
      if (gen !== generation) return
      if (ro.path !== undefined) {
        const next = new Set(busyPaths.value)
        next.delete(ro.path)
        busyPaths.value = next
      } else {
        inFlight.value = null
      }
    }

    let result: GitActionResult | null = null
    let read: GitRead
    let note: GitNotice | null
    let prompt: GitSshHostKey | null = null
    try {
      try {
        result = await gitApi.action(id, action, opts)
        read = readGitResult(action, result)
        note = gitNoticeFor(read, result, words)
        prompt = result.sshHostKey ?? null
      } catch (e) {
        read = unreachedGitRead()
        note = gitErrorNotice(words, e)
        prompt = gitSshHostKeyFromError(e)
      }
      if (gen !== generation) return { read, result, notice: note }
      if (read.reloadFiles) filesRevision.value++
      if (read.headMoved) headRevision.value++
      await refresh()
    } finally {
      release()
    }
    if (gen !== generation) return { read, result, notice: note }

    // Git couldn't reach a server whose key it doesn't know yet: once the
    // user trusts it, the action runs again.
    if (prompt) {
      if (await askHostKey(prompt)) return run(action, opts, words, ro)
      return { read, result, notice: null }
    }
    if (note && !ro.quiet) notify(note)
    return { read, result, notice: note }
  }

  // Switches the project workspace to a project branch through devpad,
  // which writes the workspace repo as a checkout does. Callers say what it
  // did themselves.
  async function checkoutProjectBranch(projectId: number, branch: string, key = 'project-checkout'): Promise<CheckoutResult> {
    const why = whyNot('checkout')
    if (why) throw new Error(why)
    const gen = generation
    inFlight.value = { action: 'checkout', key }
    try {
      const res = await projectApi.checkoutBranch(projectId, branch)
      if (gen === generation) {
        filesRevision.value++
        headRevision.value++
      }
      return res
    } finally {
      if (gen === generation) {
        await refresh()
        if (gen === generation) inFlight.value = null
      }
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
    inFlight,
    busyPaths,
    notice,
    filesRevision,
    headRevision,
    hostKey,
    acceptingHostKey,
    hostKeyError,
    bind,
    refresh,
    whyNot,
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
