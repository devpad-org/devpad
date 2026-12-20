<script setup lang="ts">
import { computed } from 'vue'
import DocLink from '@/components/DocLink.vue'
import MrIcon, { type MrIconName } from '@/components/project/MrIcon.vue'
import { checksText, commits, forgeLabel, pullRequestReviewText } from '@/utils/pullRequests'
import { fullTime, timeAgo } from '@/utils/time'
import MrUpdatePullRequestPopover from './MrUpdatePullRequestPopover.vue'
import type { Tone } from './format'
import { useMergeRequest } from './useMergeRequest'

// The pull request the merge request became, as devpad last read it from
// the forge: open, merged or closed upstream, what the upstream's
// maintainers decided of it, how many comments it has there, which the
// activity shows, and what its checks came to, with a link to them on the
// forge; and how the merge request's branch stands against the pull
// request's. Devpad reads it in the background while it is open, and
// more often while this shows. Updating the pull request is offered here,
// or on the merge card of a contribution project, where it is the main
// action.
const { mr, isOpen, canSendBack, canUpdatePullRequest, mergesLocally, pullRequestBranch, updateWaiting, pullRequestRewritten } = useMergeRequest()
const pr = computed(() => mr.value?.pullRequest ?? null)

interface Row {
  key: string
  tone: Tone
  icon: MrIconName
  title: string
  detail?: string
  spin?: boolean
  link?: { href: string; label: string }
}

const rows = computed<Row[]>(() => {
  const p = pr.value
  if (!p) return []
  const list: Row[] = []
  const ended = p.endedAt ? ` ${timeAgo(p.endedAt)}` : ''
  switch (p.state) {
    case 'merged':
      list.push({
        key: 'state',
        tone: 'success',
        icon: 'merged',
        title: `Merged into ${p.baseBranch} upstream`,
        detail: `${p.merger ? `by ${p.merger}` : ''}${ended}`.trim() || undefined,
      })
      break
    case 'closed':
      list.push({ key: 'state', tone: 'warning', icon: 'closed', title: 'Closed upstream without merging', detail: ended.trim() || undefined })
      break
    default:
      list.push({
        key: 'state',
        tone: p.draft ? 'neutral' : 'active',
        icon: 'open',
        title: p.draft ? `Draft into ${p.baseBranch}` : `Open into ${p.baseBranch}`,
        detail: `from ${p.headBranch} on ${p.headRepo}`,
      })
  }
  if (p.state !== 'merged' || p.review) {
    list.push({
      key: 'review',
      tone: p.review === 'approved' ? 'success' : p.review === 'changes_requested' ? 'warning' : 'neutral',
      icon: p.review === 'approved' ? 'check-circle' : p.review === 'changes_requested' ? 'comment' : 'user',
      title: pullRequestReviewText(p),
    })
  }
  const discussion = mr.value?.pullRequestComments ?? []
  if (discussion.length) {
    const fromMaintainers = discussion.filter((c) => c.maintainer && !c.own && !c.bot).length
    const n = discussion.length
    list.push({
      key: 'discussion',
      tone: 'neutral',
      icon: 'comment',
      title: `${n} ${n === 1 ? 'review or comment' : 'reviews and comments'} on ${forgeLabel(p.host)}${fromMaintainers ? `, ${fromMaintainers} from maintainers` : ''}`,
      detail: canSendBack.value ? "In the activity below, where Send to agent picks them for the task's agent" : 'In the activity below',
    })
  }
  const b = pullRequestBranch.value
  if (b && updateWaiting.value) {
    list.push({
      key: 'branch',
      tone: 'attention',
      icon: 'commit',
      title: `${commits(b.ahead)} waiting to be pushed`,
      detail: `${mr.value?.sourceBranch} has moved on since devpad pushed it`,
    })
  } else if (b && pullRequestRewritten.value) {
    list.push({
      key: 'branch',
      tone: 'warning',
      icon: 'warning',
      title: b.behind
        ? `${mr.value?.sourceBranch} no longer has ${commits(b.behind)} of the pull request's branch`
        : `${mr.value?.sourceBranch} has moved from what devpad pushed`,
      detail: b.behind
        ? 'as after a rebase: Update pull request replaces its branch on the forge'
        : "devpad couldn't compare the two: Update pull request reads its branch first",
    })
  }
  if (b?.forgeMoved) {
    list.push({
      key: 'forge-branch',
      tone: 'attention',
      icon: 'user',
      title: 'Someone pushed to its branch on the forge',
      detail: updateWaiting.value
        ? `${mr.value?.sourceBranch}'s new commits lack theirs, so the two have likely diverged`
        : `Update pull request brings their commits into ${mr.value?.sourceBranch}`,
    })
  }
  const checks = checksText(p.checks)
  if (checks) {
    const tone: Tone = { passed: 'success', failed: 'error', pending: 'active', waiting: 'attention', '': 'neutral' }[p.checks.state] as Tone
    list.push({
      key: 'checks',
      tone,
      icon: p.checks.state === 'failed' ? 'alert' : p.checks.state === 'waiting' ? 'clock' : 'pipeline',
      title: checks,
      spin: p.checks.state === 'pending',
      link: p.checks.url ? { href: p.checks.url, label: 'Checks' } : undefined,
    })
  }
  return list
})

const checkedText = computed(() => {
  const at = pr.value?.checkedAt
  return at ? `checked ${timeAgo(at)}` : 'not checked yet'
})
</script>

<template>
  <section v-if="mr && pr" class="card pr-card" aria-label="Pull request">
    <div class="card-header">
      <span class="card-header-text">
        <strong>Pull request</strong>
        <a class="pr-link" :href="pr.url" target="_blank" rel="noopener noreferrer">
          #{{ pr.number }} on <span class="mono">{{ pr.repo }}</span>
          <MrIcon name="external" :size="11" />
        </a>
        <DocLink topic="followingPullRequests" label="Following pull requests" />
      </span>
      <span
        class="card-header-end muted"
        :title="pr.checkedAt ? `Devpad last read it ${fullTime(pr.checkedAt)}. It reads it every few minutes while it is open, and every 30 seconds while this shows.` : undefined"
      >
        {{ checkedText }}
      </span>
    </div>
    <p v-if="pr.followProblem" class="notice notice-warning pr-notice">Devpad can't follow it right now. {{ pr.followProblem }}</p>
    <p v-if="isOpen && pr.state === 'closed'" class="notice notice-warning pr-notice">
      This merge request stays open: close it here, or open the pull request again on the forge.
    </p>
    <p v-if="isOpen && pr.state === 'merged'" class="notice notice-warning pr-notice">
      It merged without the last {{ commits(pr.unmergedCommits) }} of this merge request, which came after devpad pushed it. They stay on
      <span class="mono">{{ mr.sourceBranch }}</span>, so this merge request stays open for you to decide what happens to them.
    </p>
    <ul class="checks">
      <li v-for="row in rows" :key="row.key" class="check" :class="`tone-${row.tone}`">
        <span class="check-icon">
          <span v-if="row.spin" class="spinner spinner-sm" />
          <MrIcon v-else :name="row.icon" :size="14" />
        </span>
        <span class="check-text">
          <span class="check-title">{{ row.title }}</span>
          <span v-if="row.detail" class="check-detail">{{ row.detail }}</span>
        </span>
        <a v-if="row.link" class="row-link" :href="row.link.href" target="_blank" rel="noopener noreferrer">
          {{ row.link.label }}
          <MrIcon name="external" :size="11" />
        </a>
      </li>
    </ul>
    <div v-if="canUpdatePullRequest && mergesLocally" class="pr-actions">
      <MrUpdatePullRequestPopover />
    </div>
  </section>
</template>

<style scoped src="@/components/project/shared.css"></style>
<style scoped src="./mergerequest.css"></style>
<style scoped>
.pr-card {
  /* The update popover opens below the card's own edge. */
  overflow: visible;
}

.pr-actions {
  display: flex;
  justify-content: flex-end;
  padding: 0 var(--space-4) var(--space-3);
}

.pr-link,
.row-link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--accent);
  text-decoration: none;
}

.pr-link:hover,
.row-link:hover {
  text-decoration: underline;
}

.row-link {
  margin-left: auto;
  align-self: center;
  font-size: var(--font-size-xs);
  white-space: nowrap;
}

.pr-notice {
  margin: var(--space-3) var(--space-4) 0;
}

.muted {
  color: var(--text-tertiary);
}
</style>
