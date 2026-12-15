import { defineStore } from 'pinia'
import { computed, onUnmounted, ref, watch } from 'vue'
import { projectApi, type WorkspaceBranchStatus } from '@/api/projects'
import { branchActionError } from '@/components/project/branchErrors'
import { useActiveProjectStore } from './activeProject'
import { useWorkspaceGitStore } from './workspaceGit'

const REFRESH_INTERVAL_MS = 10000

// How the branch checked out in the project's workspace stands against the
// project's copy of it: the one comparison every count of commits to publish
// or pull in the project's IDE is read from, so the branch's card, the Git
// graph's Push and Pull and the status bar never disagree. Git's own count
// is against the branch's upstream as last fetched, which lags the project
// and says nothing of a branch the project doesn't have yet.
//
// It compares again when the branch changes and whenever the workspace git
// store says HEAD may have moved, and every few seconds while something that
// shows it is on screen (followProjectBranch).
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

  // Commits to publish and to pull. The project's count where there is one,
  // else git's own: outside a project's IDE, and until the first comparison
  // of a branch is in.
  const counts = computed(() => {
    const compared = status.value
    if (compared && compared.branch === branch.value) return { ahead: compared.ahead, behind: compared.behind }
    const own = git.status
    return own?.isRepo ? { ahead: own.ahead, behind: own.behind } : { ahead: 0, behind: 0 }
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

  watch(subject, () => {
    status.value = null
    error.value = ''
    void load()
  }, { immediate: true })
  watch(() => git.headRevision, () => void load())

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
  // runs, until the function it returns is called. One asked for still runs.
  function pause(): () => void {
    paused++
    let held = true
    return () => {
      if (!held) return
      held = false
      paused--
    }
  }

  return { status, error, branch, counts, load, follow, pause }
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
