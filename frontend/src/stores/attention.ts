import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { aiApi, type AttentionItem } from '@/api/ai'
import { mergeRequestApi, type PullRequestAttention } from '@/api/mergeRequests'

const POLL_INTERVAL_MS = 5000

// A stable key for an item, across polls.
export function attentionItemKey(item: AttentionItem): string {
  return item.approval?.id ?? item.question?.id ?? `run-${item.run.id}`
}

// A stable key for a pull request that needs you, across polls.
export function pullRequestAttentionKey(item: PullRequestAttention): string {
  return `pr-${item.mergeRequestId}`
}

// What waits for the user, in any workspace or project: agent runs waiting
// for an answer, and pull requests something happened to on their forge.
// Polled while anything is watching, so the header can show a count.
export const useAttentionStore = defineStore('attention', () => {
  const items = ref<AttentionItem[]>([])
  const pullRequests = ref<PullRequestAttention[]>([])
  const loaded = ref(false)
  // Whether the inbox is open over the page, so a link anywhere can open it.
  const panelOpen = ref(false)
  const count = computed(() => items.value.length + pullRequests.value.length)
  let timer: ReturnType<typeof setInterval> | null = null
  let watchers = 0

  async function refresh() {
    // Each list keeps what it last read when its own read fails.
    const [runs, prs] = await Promise.allSettled([aiApi.listAttention(), mergeRequestApi.pullRequestAttention()])
    if (runs.status === 'fulfilled') items.value = runs.value.items ?? []
    if (prs.status === 'fulfilled') pullRequests.value = prs.value.items ?? []
    if (runs.status === 'fulfilled' || prs.status === 'fulfilled') loaded.value = true
  }

  // Drops a pull request you've just seen, without waiting for the poll.
  function sawPullRequest(mergeRequestId: number) {
    pullRequests.value = pullRequests.value.filter((item) => item.mergeRequestId !== mergeRequestId)
  }

  function watch() {
    watchers++
    if (timer === null) {
      void refresh()
      timer = setInterval(refresh, POLL_INTERVAL_MS)
    }
  }

  function unwatch() {
    watchers = Math.max(0, watchers - 1)
    if (watchers === 0 && timer !== null) {
      clearInterval(timer)
      timer = null
    }
  }

  return { items, pullRequests, loaded, panelOpen, count, refresh, sawPullRequest, watch, unwatch }
})
