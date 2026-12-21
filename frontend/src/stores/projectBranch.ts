import { defineStore } from 'pinia'
import { computed, onUnmounted, ref, watch } from 'vue'
import { projectApi, type BranchResult, type WorkspaceBranchStatus } from '@/api/projects'
import { branchActionError } from '@/components/project/branchErrors'
import { useActiveProjectStore } from './activeProject'
import { useWorkspaceGitStore } from './workspaceGit'

const REFRESH_INTERVAL_MS = 10000

// The remote a project workspace's repo has the project's branches as.
export const DEVPAD_REMOTE = 'devpad'

// Commits to push, and to pull.
export interface BranchCounts {
  ahead: number
  behind: number
}

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`
}

// How the branch checked out in the project's workspace stands against the
// project's copy of it, devpad/<branch>: the one comparison every count of
// commits to push or pull in the project's IDE is read from, so the branch's
// card, the Git graph's Push and Pull and the status bar never disagree.
// Git's own count is against the branch's upstream as last fetched, which
// lags the project and says nothing of a branch the project doesn't have
// yet.
//
// It also pushes the branch to the devpad remote, for the branch's card and
// the Git graph alike, so the two are one action under one name.
//
// It compares again when the branch changes, whenever the workspace git store
// says HEAD may have moved or git status reads a new HEAD or count (as after
// a commit, push or fetch in a terminal), and every few seconds while
// something that shows it is on screen (followProjectBranch), which is the
// only way it hears of the project's copy moving by itself.
export const useProjectBranchStore = defineStore('projectBranch', () => {
  const project = useActiveProjectStore()
  const git = useWorkspaceGitStore()

  const status = ref<WorkspaceBranchStatus | null>(null)
  const error = ref('')
  // Drops a comparison that finishes after the branch has changed.
  let seq = 0
  let followers = 0
  let paused = 0
  let timer: ReturnType<typeof setInterval> | null = null

  // The branch compared: the one checked out in the project's workspace, or
  // '' outside a project's IDE, without a repo, or when HEAD is detached.
  const branch = computed(() => {
    if (project.projectId === null || !git.status?.isRepo) return ''
    const name = git.status.branch
    return name === 'HEAD' ? '' : name
  })
  // What the comparison is of, which a change of ends.
  const subject = computed(() => `${project.projectId ?? ''}\n${git.workspaceId}\n${branch.value}`)

  // Commits to push and to pull. On a branch in a project's IDE, only
  // ever the project's count, and null until a comparison of the branch is
  // in or when the last one failed (error says why): git's would be wrong
  // there. Elsewhere, and with HEAD detached, git's own.
  const counts = computed<BranchCounts | null>(() => {
    if (branch.value !== '') {
      const compared = status.value
      return compared && compared.branch === branch.value ? { ahead: compared.ahead, behind: compared.behind } : null
    }
    const own = git.status
    return own?.isRepo ? { ahead: own.ahead, behind: own.behind } : { ahead: 0, behind: 0 }
  })
  // What git status says of the branch. It changes without any action of
  // the IDE's, which is all headRevision follows: a commit or push from a
  // terminal or the assistant, say. A comparison that brings in the
  // project's copy moves git's count too, so it is followed by one more
  // comparison, which has nothing to bring in.
  const gitSays = computed(() => {
    const own = git.status
    return own?.isRepo ? `${own.head ?? ''}\n${own.ahead}\n${own.behind}` : ''
  })

  // Compares the branch with the project. Only the latest comparison is
  // kept, but each resolves to its own answer, or null when it has none.
  async function load(): Promise<WorkspaceBranchStatus | null> {
    const id = project.projectId
    const name = branch.value
    const mine = ++seq
    if (id === null || name === '') {
      status.value = null
      error.value = ''
      return null
    }
    try {
      const res = await projectApi.workspaceBranchStatus(id, name)
      if (mine === seq) {
        status.value = res
        error.value = ''
      }
      return res
    } catch (e) {
      if (mine === seq) {
        status.value = null
        error.value = branchActionError(e, 'Failed to compare with the project')
      }
      return null
    }
  }

  // One watcher, so a change of branch, which changes what git says too,
  // compares once.
  watch([subject, gitSays, () => git.headRevision], ([now], before) => {
    if (now !== before?.[0]) {
      status.value = null
      error.value = ''
    }
    void load()
  }, { immediate: true })

  // Keeps the comparison fresh until the function it returns is called.
  function follow(): () => void {
    if (followers++ === 0) {
      void load()
      timer = setInterval(() => {
        if (document.visibilityState === 'visible' && paused === 0) void load()
      }, REFRESH_INTERVAL_MS)
    }
    let following = true
    return () => {
      if (!following) return
      following = false
      if (--followers === 0 && timer !== null) {
        clearInterval(timer)
        timer = null
      }
    }
  }

  // Holds off the timer's comparisons, as while an action on the branch
  // runs, until the function it returns is called. One asked for, or that a
  // change git status reads calls for, still runs.
  function pause(): () => void {
    paused++
    let held = true
    return () => {
      if (!held) return
      held = false
      paused--
    }
  }

  // A push of the checked-out branch is under way, from wherever it was
  // asked.
  const pushing = ref(false)

  // Why the checked-out branch can't be pushed to devpad now, or '' when it
  // can: what devpad would refuse, as far as the comparison shows, and
  // anything at work in the repo. A push takes the branch's commits as they
  // are, so it waits while devpad commits, merges, rebases, pulls or
  // switches branches here. Until the comparison is in, whether there is
  // anything to push is unknown; when it couldn't be had, devpad decides.
  const pushBlocked = computed(() => {
    const name = branch.value
    if (project.projectId === null || name === '') return 'Switch to a branch to push it'
    if (project.isProtected(name)) return `${name} is protected: it changes only through merge requests`
    const busy = git.whyNotPublish()
    if (busy) return busy
    const compared = status.value?.branch === name ? status.value : null
    if (!compared) return error.value ? '' : `Comparing with ${DEVPAD_REMOTE}…`
    if (compared.sandboxOwned) return `An agent owns ${name}: you can pull its commits, but not push to it`
    if (!compared.published) return ''
    if (compared.behind > 0) {
      return `${DEVPAD_REMOTE}/${name} has ${plural(compared.behind, 'commit')} yours doesn't: pull first`
    }
    if (compared.ahead === 0) return `Nothing to push: ${DEVPAD_REMOTE}/${name} has all your commits`
    return ''
  })

  // Pushes the checked-out branch to the devpad remote under its own name,
  // as `git push devpad <branch>` does, and says how it went. Devpad takes
  // it only as a fast-forward, and never to a protected branch or one an
  // agent owns. Resolves to the commit pushed, or null when nothing was.
  async function push(): Promise<BranchResult | null> {
    const id = project.projectId
    const name = branch.value
    if (id === null || name === '' || pushing.value) return null
    const why = pushBlocked.value
    if (why) {
      git.notify({ tone: 'error', text: `Couldn't push ${name} to ${DEVPAD_REMOTE}. ${/[.!?…]$/.test(why) ? why : `${why}.`}` })
      return null
    }
    pushing.value = true
    const resume = pause()
    try {
      const res = await projectApi.publishBranch(id, name)
      git.notify({ tone: 'success', text: `Pushed ${res.branch} to ${DEVPAD_REMOTE} (${res.sha.slice(0, 7)})` })
      void project.refresh()
      return res
    } catch (e) {
      git.notify({ tone: 'error', text: branchActionError(e, `Couldn't push ${name} to ${DEVPAD_REMOTE}`) })
      return null
    } finally {
      pushing.value = false
      resume()
      void load()
    }
  }

  return { status, error, branch, counts, load, follow, pause, pushing, pushBlocked, push }
})

// Keeps the project's comparison fresh while the component that calls it is
// showing, which active says.
export function followProjectBranch(active: () => boolean) {
  const store = useProjectBranchStore()
  let stop: (() => void) | null = null
  watch(active, (on) => {
    if (on && !stop) {
      stop = store.follow()
    } else if (!on && stop) {
      stop()
      stop = null
    }
  }, { immediate: true })
  onUnmounted(() => {
    stop?.()
    stop = null
  })
}
