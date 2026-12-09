import { computed, onUnmounted, ref, watch } from 'vue'
import { useWorkspaceGitStore, type GitJobRow } from '@/stores/workspaceGit'

// How long a git action runs before the IDE shows it as taking its time,
// with how long it has run and a way to stop it. Most end well inside this,
// and a row that came and went with each would only flicker.
export const SLOW_GIT_JOB_MS = 3000

// The git jobs running in the workspace that have run long enough to show,
// and a clock for how long each has, which ticks only while one runs.
export function useGitJobClock() {
  const git = useWorkspaceGitStore()
  const now = ref(Date.now())
  let timer: ReturnType<typeof setInterval> | null = null

  function stop() {
    if (timer) clearInterval(timer)
    timer = null
  }

  watch(
    () => git.jobs.length > 0,
    (running) => {
      stop()
      if (!running) return
      now.value = Date.now()
      timer = setInterval(() => {
        now.value = Date.now()
      }, 1000)
    },
    { immediate: true }
  )
  onUnmounted(stop)

  // A job from elsewhere began by the workspace's clock, which may be a
  // little off this one's, so it can show a little early or late.
  const slow = computed<GitJobRow[]>(() => git.jobs.filter((job) => now.value - job.startedAt >= SLOW_GIT_JOB_MS))

  return { now, slow }
}
