import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { projectApi, type ConversionNotice, type GitPushEvent, type Project, type RepoBranch, type Sandbox } from '@/api/projects'
import { taskApi, type Task } from '@/api/tasks'
import { mergeRequestApi, type MergeRequest } from '@/api/mergeRequests'
import { MAX_LATEST_SUBJECTS, pipelineApi, type BranchPipelineStanding, type Pipeline } from '@/api/pipelines'
import { useToastStore, type ToastInput } from '@/stores/toasts'

const POLL_INTERVAL_MS = 4000
// How long the toast of a `git push devpad` shows. One that was refused goes
// by itself too: whoever pushed, in a terminal or the assistant, was told
// why there.
const PUSH_SHOWN_MS = 8000
const PUSH_REFUSED_SHOWN_MS = 15000

// The toast for a `git push devpad`, so a push the IDE assistant made is as
// visible as one made with the Publish button. Its key is devpad's epoch and
// the push's sequence number, so a push told twice shows once.
function pushToast(event: GitPushEvent, epoch: string): ToastInput {
  const key = `git-push:${epoch}:${event.seq}`
  if (event.ok) {
    const sha = event.sha ? ` (${event.sha.slice(0, 7)})` : ''
    return { tone: 'success', text: `Published ${event.branch} to the project with git push devpad${sha}`, key, duration: PUSH_SHOWN_MS }
  }
  const why = event.error ? `: ${event.error}` : ''
  return { tone: 'error', text: `Refused git push of ${event.branch}${why}`, key, duration: PUSH_REFUSED_SHOWN_MS }
}

// What keeps a branch from being deleted, as devpad refuses it: a sandbox
// owning it, an open merge request from it, or a task not yet merged or
// cancelled that works on it or starts from it.
export type BranchHolder = { kind: 'sandbox' } | { kind: 'mergeRequest'; id: number } | { kind: 'task'; id: number }

// The project open in the IDE shell: its tasks, merge requests and agent
// sandboxes, polled while the shell is mounted.
export const useActiveProjectStore = defineStore('activeProject', () => {
  const toasts = useToastStore()
  const projectId = ref<number | null>(null)
  const project = ref<Project | null>(null)
  const tasks = ref<Task[]>([])
  const mergeRequests = ref<MergeRequest[]>([])
  const sandboxes = ref<Sandbox[]>([])
  // The canonical repo's branches, loaded on demand by the panels that need
  // them rather than on every poll.
  const branches = ref<RepoBranch[]>([])
  // The newest pipeline of each open merge request, for the badges beside
  // them.
  const latestMergeRequestPipelines = ref<Pipeline[]>([])
  // How each branch that runs pipelines stands for them, as the server
  // says, for the badges beside them.
  const pipelineBranchStandings = ref<Record<string, BranchPipelineStanding>>({})
  const loadError = ref('')
  const selectedTaskId = ref<number | null>(null)
  // The merge request open in its modal, which loads it by id.
  const selectedMergeRequestId = ref<number | null>(null)
  // What converting a workspace into this project did, until dismissed.
  const conversion = ref<ConversionNotice | null>(null)
  let conversionLoaded = false
  // The toasts of pushes made with `git push devpad` since the shell opened,
  // taken down when it moves to another project.
  let pushToasts: number[] = []
  let gitActivitySeq: number | null = null
  let gitActivityEpoch: string | null = null
  // Many panels call refresh; only one activity request runs at a time, so
  // two cannot deliver the same pushes.
  let gitActivityLoading = false

  // Bumped whenever the open project changes, so responses for the previous
  // one are dropped.
  let generation = 0
  let timer: ReturnType<typeof setInterval> | null = null

  const ready = computed(() => project.value?.status === 'ready')
  const selectedTask = computed(() => tasks.value.find((t) => t.id === selectedTaskId.value) ?? null)
  const openMergeRequests = computed(() => mergeRequests.value.filter((mr) => mr.status === 'open'))
  const activeSandboxes = computed(() => sandboxes.value.filter((s) => s.status !== 'stopped').length)
  const branchNames = computed(() => new Set(branches.value.map((b) => b.name)))
  // Branches that change only through merge requests, the default first.
  const protectedBranches = computed(() => {
    const p = project.value
    if (!p) return []
    return p.protectedBranches?.length ? p.protectedBranches : [p.defaultBranch]
  })

  function isProtected(branch: string): boolean {
    return protectedBranches.value.includes(branch)
  }

  // A task's newest merge request, open ones first.
  const mergeRequestByTask = computed(() => {
    const byTask = new Map<number, MergeRequest>()
    for (const mr of mergeRequests.value) {
      if (!mr.taskId) continue
      const current = byTask.get(mr.taskId)
      if (!current || (current.status !== 'open' && (mr.status === 'open' || mr.id > current.id))) {
        byTask.set(mr.taskId, mr)
      }
    }
    return byTask
  })

  function sandboxTask(sandboxId: number): Task | undefined {
    return tasks.value.find((t) => t.workspaceId === sandboxId)
  }

  const mergeRequestPipelines = computed(() => new Map(latestMergeRequestPipelines.value.map((p) => [p.mergeRequestId, p])))

  function openMergeRequestFor(branch: string): MergeRequest | undefined {
    return openMergeRequests.value.find((mr) => mr.sourceBranch === branch)
  }

  function branchHolders(branch: string): BranchHolder[] {
    const out: BranchHolder[] = []
    if (sandboxes.value.some((s) => s.branch === branch)) out.push({ kind: 'sandbox' })
    for (const mr of openMergeRequests.value) {
      if (mr.sourceBranch === branch) out.push({ kind: 'mergeRequest', id: mr.id })
    }
    for (const t of tasks.value) {
      if (t.status !== 'merged' && t.status !== 'cancelled' && (t.branch === branch || t.baseBranch === branch)) out.push({ kind: 'task', id: t.id })
    }
    return out
  }

  async function refresh() {
    const id = projectId.value
    if (id === null) return
    const gen = generation
    try {
      if (!project.value || project.value.status === 'creating') {
        const res = await projectApi.get(id)
        if (gen !== generation) return
        project.value = res.project
      }
      if (project.value?.status === 'ready') {
        const [t, m, s] = await Promise.all([
          taskApi.list(id),
          mergeRequestApi.list(id),
          projectApi.sandboxes(id),
        ])
        if (gen !== generation) return
        tasks.value = t.tasks ?? []
        mergeRequests.value = m.mergeRequests ?? []
        sandboxes.value = s.sandboxes ?? []
        await refreshLatestPipelines()
      }
      if (project.value?.status === 'ready') await refreshGitActivity(id, gen)
      // Load the notice once, then follow it while devpad finishes it.
      if (!conversionLoaded || (conversion.value && !conversion.value.finished)) {
        const res = await projectApi.conversionNotice(id)
        if (gen !== generation) return
        conversion.value = res.conversion
        conversionLoaded = true
      }
      loadError.value = ''
    } catch (e) {
      if (gen === generation) loadError.value = e instanceof Error ? e.message : 'Failed to load project'
    }
  }

  // Reads how each branch that runs pipelines stands, and the newest
  // pipeline of each open merge request. A badge is a convenience: the
  // lists still load without them.
  async function refreshLatestPipelines() {
    const id = projectId.value
    if (id === null || !ready.value) return
    const gen = generation
    const branches = project.value?.pipelineBranches ?? []
    const mergeRequestIds = openMergeRequests.value.map((mr) => mr.id).slice(0, MAX_LATEST_SUBJECTS - branches.length)
    if (branches.length === 0 && mergeRequestIds.length === 0) {
      latestMergeRequestPipelines.value = []
      pipelineBranchStandings.value = {}
      return
    }
    try {
      const res = await pipelineApi.latest(id, { branches, mergeRequestIds })
      if (gen !== generation) return
      latestMergeRequestPipelines.value = res.mergeRequests ?? []
      pipelineBranchStandings.value = res.branches ?? {}
    } catch {
      // Keep the badges as they were.
    }
  }

  async function refreshGitActivity(id: number, gen: number) {
    if (gitActivityLoading) return
    gitActivityLoading = true
    try {
      const res = await projectApi.gitActivity(id, gitActivitySeq ?? undefined, gitActivityEpoch ?? undefined)
      if (gen !== generation) return
      const restarted = gitActivityEpoch !== null && res.epoch !== gitActivityEpoch
      if (gitActivitySeq !== null && res.events.length > 0) {
        for (const event of res.events) pushToasts.push(toasts.show(pushToast(event, res.epoch)))
        if (res.events.some((e) => e.ok) && branches.value.length > 0) void refreshBranches()
      }
      // The cursor only moves forward, except across a devpad restart,
      // where the sequence starts again.
      if (restarted || gitActivitySeq === null || res.latest > gitActivitySeq) gitActivitySeq = res.latest
      gitActivityEpoch = res.epoch
    } catch {
      // Push notices are a convenience; the lists still load without them.
    } finally {
      gitActivityLoading = false
    }
  }

  async function refreshBranches() {
    const id = projectId.value
    if (id === null || !ready.value) return
    const gen = generation
    const res = await projectApi.branches(id)
    if (gen === generation) branches.value = res.branches ?? []
  }

  function startPolling() {
    stopPolling()
    timer = setInterval(() => {
      if (document.visibilityState === 'visible') void refresh()
    }, POLL_INTERVAL_MS)
  }

  function stopPolling() {
    if (timer !== null) {
      clearInterval(timer)
      timer = null
    }
  }

  function reset() {
    generation++
    project.value = null
    tasks.value = []
    mergeRequests.value = []
    sandboxes.value = []
    branches.value = []
    latestMergeRequestPipelines.value = []
    pipelineBranchStandings.value = {}
    loadError.value = ''
    selectedTaskId.value = null
    selectedMergeRequestId.value = null
    conversion.value = null
    conversionLoaded = false
    for (const id of pushToasts) toasts.dismiss(id)
    pushToasts = []
    gitActivitySeq = null
    gitActivityEpoch = null
  }

  // Opens a project and polls it until close.
  async function open(id: number) {
    if (projectId.value !== id) {
      reset()
      projectId.value = id
    }
    startPolling()
    await refresh()
  }

  function close() {
    stopPolling()
    reset()
    projectId.value = null
  }

  function setProject(p: Project) {
    const ticked = project.value?.pipelineBranches?.join('\n')
    project.value = p
    if (p.pipelineBranches?.join('\n') !== ticked) void refreshLatestPipelines()
  }

  async function dismissConversion() {
    const id = projectId.value
    if (id === null) return
    await projectApi.dismissConversionNotice(id)
    if (projectId.value === id) conversion.value = null
  }

  function upsertTask(task: Task) {
    const index = tasks.value.findIndex((t) => t.id === task.id)
    if (index === -1) tasks.value.unshift(task)
    else tasks.value[index] = task
  }

  function removeTask(id: number) {
    tasks.value = tasks.value.filter((t) => t.id !== id)
    if (selectedTaskId.value === id) selectedTaskId.value = null
  }

  return {
    projectId,
    project,
    tasks,
    mergeRequests,
    sandboxes,
    branches,
    latestMergeRequestPipelines,
    pipelineBranchStandings,
    mergeRequestPipelines,
    loadError,
    selectedTaskId,
    selectedMergeRequestId,
    conversion,
    ready,
    selectedTask,
    openMergeRequests,
    activeSandboxes,
    branchNames,
    protectedBranches,
    isProtected,
    mergeRequestByTask,
    sandboxTask,
    openMergeRequestFor,
    branchHolders,
    refresh,
    refreshBranches,
    refreshLatestPipelines,
    open,
    close,
    setProject,
    dismissConversion,
    upsertTask,
    removeTask,
  }
})
