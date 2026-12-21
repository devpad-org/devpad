<script setup lang="ts">
import { computed, inject, nextTick, onUnmounted, ref, watch } from 'vue'
import { storeToRefs } from 'pinia'
import { projectApi } from '@/api/projects'
import { mergeRequestApi } from '@/api/mergeRequests'
import type { GitActionOptions } from '@/api/git'
import ConfirmModal from '@/components/ConfirmModal.vue'
import DocLink from '@/components/DocLink.vue'
import SelectMenu from '@/components/SelectMenu.vue'
import { useActiveProjectStore } from '@/stores/activeProject'
import { DEVPAD_REMOTE, followProjectBranch, useProjectBranchStore } from '@/stores/projectBranch'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { GIT_REASON_TEXT, mergeStoppedText } from '@/utils/gitCopy'
import { gitRefusedNotice, type GitWords } from '@/utils/gitResult'
import { branchActionError } from './branchErrors'
import { confirmDiscardKey } from '@/components/ide/ideShell'

const UNCOMPARED = `Couldn't compare with ${DEVPAD_REMOTE}, so devpad can't tell whether the branch has been pushed.`

// How the project workspace's branch stands against the project's copy,
// devpad/<branch>, and the one thing to do about it: push, pull, or start a
// branch. Its push is the project branch store's, which the Git graph's
// Push runs too. A branch that has diverged from the project's copy, as
// after a rebase, can replace it instead, once you agree to drop what the
// project's copy has. Below it, the branch's merge request and ways to bring
// in the latest of the branch it merges into: merging it in, or rebasing
// onto it. The comparison is the project branch store's, which the Git graph
// and the status bar count from too, and its notices are the workspace git
// store's.
const props = defineProps<{
  workspaceId: number
  // The checked-out branch; '' or 'HEAD' when detached.
  branch: string
  // The Source Control panel is showing, so keep the comparison fresh.
  active: boolean
}>()

const emit = defineEmits<{
  newBranch: []
}>()

const store = useActiveProjectStore()
const git = useWorkspaceGitStore()
const confirmDiscard = inject(confirmDiscardKey, () => Promise.resolve(true))

const compared = useProjectBranchStore()
const { status, error: statusError } = storeToRefs(compared)
const load = compared.load
const busy = ref<'' | 'pull' | 'update' | 'rebase' | 'mr' | 'replace'>('')
// An action of the card's is running, or a push from anywhere.
const working = computed(() => busy.value !== '' || compared.pushing)
// Replacing the project's copy waits for the user to confirm it, with what
// it drops and what else follows the branch. What confirming it replaces:
// where it was asked, the commit to publish, and the project's commit it
// replaces, both as the comparison the user saw had them.
const replaceWarning = ref('')
let pendingReplace: { start: Start; sha: string; lease: string } | null = null
// Rebasing a published branch waits for the user to confirm it, with what
// the project says about the branch's other uses.
const rebaseWarning = ref('')
// What confirming it rebases: where it was refused, onto what, and the HEAD
// it would rewrite, undefined from an agent older than expected heads.
let pendingRewrite: { start: Start; base: string; head: string | undefined } | null = null
const showMrForm = ref(false)
const mrTitle = ref('')
const mrTarget = ref('')
const mrInput = ref<HTMLInputElement | null>(null)

const defaultBranch = computed(() => store.project?.defaultBranch ?? 'main')
// The project's copy of the branch, as the devpad remote names it.
const remoteBranch = computed(() => `${DEVPAD_REMOTE}/${props.branch}`)
const detached = computed(() => props.branch === '' || props.branch === 'HEAD')
// Protected branches, the default among them, change only through merges.
const onProtected = computed(() => store.isProtected(props.branch))
const openMr = computed(() => (detached.value ? undefined : store.openMergeRequestFor(props.branch)))
// The branches a merge request from this one can target.
const mrTargets = computed(() => store.protectedBranches.filter((b) => b !== props.branch))
// The branch this one merges into, whose latest work "Update from" brings in.
const baseBranch = computed(() => openMr.value?.targetBranch ?? defaultBranch.value)
const ahead = computed(() => status.value?.ahead ?? 0)
const behind = computed(() => status.value?.behind ?? 0)
// Why git can't merge the project's commits in now, such as during a
// stopped merge: Pull and Update from wait for it.
const mergeBlocked = computed(() => git.whyNot('merge'))
// Why this branch can't be rebased now. Until the comparison with the project
// has loaded, whether it is published, and so needs a warning, is unknown.
const rebaseBlocked = computed(() => {
  if (!status.value) return statusError.value ? UNCOMPARED : `Comparing with ${DEVPAD_REMOTE}…`
  return git.whyNot('rebase')
})
// Why the branch can't be pushed now, such as while a commit runs.
const pushBlocked = computed(() => compared.pushBlocked)
// Why a push replacing the project's copy can't start now: what holds the
// repo. The comparison already says the branch diverged.
const replaceBlocked = computed(() => git.whyNotPublish())
const primaryBlocked = computed(() => {
  switch (view.value.primary) {
    case 'pull': return mergeBlocked.value
    case 'push': return pushBlocked.value
    default: return ''
  }
})

type Tone = 'neutral' | 'pending' | 'synced' | 'attention'
type Primary = 'push' | 'pull' | 'branch' | null

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`
}

// What the card says, and the one action it offers.
const view = computed<{ tone: Tone; title: string; detail: string; primary: Primary }>(() => {
  if (detached.value) {
    return { tone: 'attention', title: 'Not on a branch', detail: 'Create a branch to keep the commits you make here.', primary: 'branch' }
  }
  const s = status.value
  if (!s) {
    return statusError.value
      ? { tone: 'neutral', title: `Couldn't compare with ${DEVPAD_REMOTE}`, detail: statusError.value, primary: onProtected.value ? 'branch' : 'push' }
      : { tone: 'neutral', title: `Comparing with ${DEVPAD_REMOTE}…`, detail: '', primary: null }
  }
  if (onProtected.value) {
    if (s.behind > 0) {
      return { tone: 'pending', title: `${plural(s.behind, 'new commit')} on ${remoteBranch.value}`, detail: `Pull them into your ${props.branch}.`, primary: 'pull' }
    }
    if (s.ahead > 0) {
      return { tone: 'attention', title: `${plural(s.ahead, 'commit')} only on your ${props.branch}`, detail: `${props.branch} changes only through merge requests, so they can't be pushed. Move them to a new branch.`, primary: 'branch' }
    }
    const kind = props.branch === defaultBranch.value ? 'the default branch' : 'a protected branch'
    return { tone: 'neutral', title: `${props.branch} is ${kind}`, detail: 'It changes through merge requests. Start a branch to make changes.', primary: 'branch' }
  }
  if (s.sandboxOwned) {
    return {
      tone: 'attention',
      title: 'An agent owns this branch',
      detail: s.behind > 0 ? `It has pushed ${plural(s.behind, 'commit')} you don't have yet.` : "You can follow its work here, but you can't push to it.",
      primary: s.behind > 0 ? 'pull' : null,
    }
  }
  if (!s.published) {
    return { tone: 'pending', title: `Not on ${DEVPAD_REMOTE} yet`, detail: 'Push it so the project and its agents can see it.', primary: 'push' }
  }
  if (s.ahead > 0 && s.behind > 0) {
    return { tone: 'attention', title: `Diverged from ${remoteBranch.value}`, detail: `${plural(s.ahead, 'commit')} to push and ${s.behind} to pull. Pull first, unless you rebased it: then replace the project's copy, since pulling brings back the commits the rebase replaced.`, primary: 'pull' }
  }
  if (s.ahead > 0) {
    return { tone: 'pending', title: `${plural(s.ahead, 'commit')} to push`, detail: `${remoteBranch.value} doesn't have ${s.ahead === 1 ? 'it' : 'them'} yet.`, primary: 'push' }
  }
  if (s.behind > 0) {
    return { tone: 'pending', title: `${plural(s.behind, 'new commit')} on ${remoteBranch.value}`, detail: 'Pull them to catch up.', primary: 'pull' }
  }
  return { tone: 'synced', title: `Up to date with ${remoteBranch.value}`, detail: '', primary: null }
})

const canStartMr = computed(() => !detached.value && mrTargets.value.length > 0 && !status.value?.sandboxOwned)
// A protected branch can't be pushed, so its merge request proposes the
// project's copy as it is.
const pushForMr = computed(() => !onProtected.value && (!status.value?.published || ahead.value > 0))
const mrBlocked = computed(() => (pushForMr.value ? pushBlocked.value : ''))
const showUpdate = computed(() => !detached.value && !onProtected.value && !status.value?.sandboxOwned)
// A branch that has diverged from the project's copy, as after a rebase,
// can replace it, which a branch an agent owns or a protected one never
// does.
const canReplace = computed(() => {
  const s = status.value
  return !detached.value && !onProtected.value && !!s && s.published && !s.sandboxOwned && s.ahead > 0 && s.behind > 0 && !!s.canonicalSha
})

function begin(action: typeof busy.value) {
  busy.value = action
}

type Update = 'merge' | 'rebase'

function failedWords(how: Update, branch: string): string {
  return how === 'merge' ? `Couldn't merge ${DEVPAD_REMOTE}/${branch}` : `Couldn't rebase onto ${DEVPAD_REMOTE}/${branch}`
}

// Merges devpad/<branch> into the local branch onBranch; on the default
// branch that fast-forwards it. A merge that stops on conflicts hasn't
// failed: Source Control shows it until the user commits or aborts it.
function mergeFromProject(branch: string, onBranch: string, words: Omit<GitWords, 'stopped' | 'failed'>) {
  return git.run('merge', { branch, remote: DEVPAD_REMOTE, onBranch }, {
    ...words,
    stopped: mergeStoppedText(`Merging ${DEVPAD_REMOTE}/${branch}`),
    failed: failedWords('merge', branch),
  }, { key: 'project-merge' })
}

const PULL_WARNING = 'Pulling reloads your open files from disk, so their unsaved changes will be lost.'
const MERGE_WARNING = 'Merging reloads your open files from disk, so their unsaved changes will be lost.'
const REBASE_WARNING = 'Rebasing reloads your open files from disk, so their unsaved changes will be lost.'

// Where an action was started.
interface Start {
  workspaceId: number
  branch: string
}

function startHere(): Start {
  return { workspaceId: props.workspaceId, branch: props.branch }
}

// Whether the branch an action was started for is still the one checked out,
// checked after each wait, saying so when another is: the IDE may have moved
// to another branch or workspace meanwhile, which the action must not run
// in. It asks the store, since this card goes, its props as they were, when
// something stops part-way. What status hasn't caught up with, the agent
// refuses (onBranch).
function stillOn(start: Start, how: Update, from: string): boolean {
  if (git.workspaceId !== start.workspaceId || !git.status) return false
  if (git.status.branch === start.branch) return true
  git.notify(gitRefusedNotice({ failed: failedWords(how, from) }, git.whyNot(how) || GIT_REASON_TEXT.other_branch({})))
  return false
}

async function pull() {
  const start = startHere()
  const { branch } = start
  if (!mergeBlocked.value && !(await confirmDiscard(PULL_WARNING))) return
  if (!stillOn(start, 'merge', branch)) return
  begin('pull')
  try {
    await mergeFromProject(branch, branch, {
      done: `Pulled the project's ${branch}`,
      unchanged: `${branch} already has the project's commits`,
    })
  } finally {
    busy.value = ''
    void load()
  }
}

// Fetches the project's copy of the branch this one merges into, and merges
// it into this one or replays this one's commits on top of it. One that
// stops part-way Source Control shows in place of this card. With
// keepPublished, a rebase that would rewrite commits the project already has
// asks the user first, once the agent has refused it for that: only there,
// with what was fetched and what is checked out as git is about to run, is
// the answer sure to hold.
async function updateFromBase(how: Update, keepPublished = false) {
  if (store.projectId === null) return
  const start = startHere()
  const { branch } = start
  const base = baseBranch.value
  begin(how === 'merge' ? 'update' : 'rebase')
  try {
    await projectApi.syncWorkspace(store.projectId, base)
    if (!stillOn(start, how, base)) return
    // Asked only once the fetch is done, which can take a while: files
    // edited meanwhile are asked about too.
    if (!git.whyNot(how) && !(await confirmDiscard(how === 'merge' ? MERGE_WARNING : REBASE_WARNING))) return
    if (!stillOn(start, how, base)) return
    if (how === 'merge') {
      await mergeFromProject(base, branch, {
        done: `Merged the latest ${base} into ${branch}`,
        unchanged: `${branch} already has the latest ${base}`,
      })
    } else {
      await rebaseFromProject(start, base, { keepPublished })
    }
  } catch (e) {
    if (git.workspaceId === start.workspaceId) git.notify({ tone: 'error', text: branchActionError(e, `Failed to update from ${base}`) })
  } finally {
    busy.value = ''
    void load()
  }
}

// Replays the branch's commits on top of devpad/<base>, as fetched. Where
// the agent refuses it for rewriting commits the project already has, which
// only keepPublished asks of it, the user is asked.
async function rebaseFromProject(start: Start, base: string, opts: Pick<GitActionOptions, 'keepPublished' | 'expectedHead'>) {
  const { branch } = start
  const { read, result, notice } = await git.run('rebase', { branch: base, remote: DEVPAD_REMOTE, onBranch: branch, ...opts }, {
    done: `Rebased ${branch} onto the latest ${base}`,
    unchanged: `${branch} already has the latest ${base}`,
    failed: failedWords('rebase', base),
  }, { key: 'project-rebase', quiet: true })
  if (read.reason === 'published_commits') {
    await askToRewrite(start, base, result?.headBefore)
  } else if (notice) {
    git.notify(notice)
  }
}

// Rebases onto the base. Publishing only fast-forwards, so once a rebase has
// rewritten commits the project has, the branch publishes only by replacing
// the project's copy, which drops those commits from the project and moves
// its merge request. So on a published branch updateFromBase asks first
// where the rebase would, saying what replacing it then does.
async function rebaseOntoBase() {
  const start = startHere()
  busy.value = 'rebase'
  // A push from the terminal may have published it since it was compared.
  // This comparison's own answer is the one to go by: the card may be waiting
  // for a later one, and still show the one before.
  const compared = await load().finally(() => {
    busy.value = ''
  })
  if (!stillOn(start, 'rebase', baseBranch.value)) return
  if (!compared) {
    git.notify(gitRefusedNotice({ failed: failedWords('rebase', baseBranch.value) }, UNCOMPARED))
    return
  }
  await updateFromBase('rebase', compared.published)
}

// Asks before a rebase that rewrites published commits, naming what else
// uses the branch from the project as it is now. The go-ahead is for head,
// the HEAD the agent refused the rebase at.
async function askToRewrite(start: Start, base: string, head: string | undefined) {
  busy.value = 'rebase'
  try {
    await store.refresh()
  } finally {
    busy.value = ''
  }
  if (!stillOn(start, 'rebase', base)) return
  pendingRewrite = { start, base, head }
  rebaseWarning.value = rebasePublishedText(start.branch, store.loadError !== '')
}

function rebasePublishedText(branch: string, unsure: boolean): string {
  const holders = store.branchHolders(branch)
  const owned = holders.some((h) => h.kind === 'sandbox')
    ? ` An agent's sandbox owns ${branch}, so you can't push it while the sandbox is there.`
    : ''
  const unknown = unsure ? " Devpad couldn't check what else uses the branch." : ''
  return `Rebasing rewrites the commits ${DEVPAD_REMOTE}/${branch} already has. Once rebased, pushing it means replacing the project's copy, which devpad asks you about first.${followers(branch, holders)}${owned}${unknown} Pulling instead brings back the commits the rebase replaced.`
}

// What follows the branch from the project, which replacing its copy
// moves or leaves behind.
function followers(branch: string, holders = store.branchHolders(branch)): string {
  const said: string[] = []
  for (const h of holders) {
    if (h.kind === 'mergeRequest') {
      const mr = store.openMergeRequestFor(branch)
      said.push(` Merge request !${h.id} then shows the rebased branch.`)
      if (mr?.pullRequest) said.push(` Its pull request #${mr.pullRequest.number} keeps the old commits until you update it.`)
    }
  }
  const tasks = holders.filter((h) => h.kind === 'task').map((h) => `#${h.id}`)
  if (tasks.length) said.push(` ${tasks.length === 1 ? 'Task' : 'Tasks'} ${joined(tasks)} ${tasks.length === 1 ? 'uses' : 'use'} it.`)
  return said.join('')
}

// Asks before replacing the project's copy of the branch with this one,
// as after a rebase, naming what it drops, for the commits the comparison
// showed: the server replaces nothing once either has moved.
async function askToReplace() {
  const start = startHere()
  const s = status.value
  if (!s || !s.canonicalSha) return
  busy.value = 'replace'
  try {
    await store.refresh()
  } finally {
    busy.value = ''
  }
  if (git.workspaceId !== start.workspaceId || git.status?.branch !== start.branch) return
  pendingReplace = { start, sha: s.sha, lease: s.canonicalSha }
  const unknown = store.loadError !== '' ? " Devpad couldn't check what else uses the branch." : ''
  // The commit replaced is the project's own; the count is the
  // workspace's, as the card's.
  replaceWarning.value =
    `The project's copy of ${start.branch}, at ${s.canonicalSha.slice(0, 7)}, has ${plural(s.behind, 'commit')} your ${start.branch} lacks, such as those a rebase replaced. ` +
    `Replacing it with yours, at ${s.sha.slice(0, 7)}, drops them from the project.${followers(start.branch)}${unknown}`
}

// Replaces the project's copy as the user agreed: with the commit they saw,
// over the one they saw the project's copy at.
async function confirmReplace() {
  const confirmed = pendingReplace
  cancelReplace()
  if (!confirmed || store.projectId === null) return
  const { start, sha, lease } = confirmed
  if (git.workspaceId !== start.workspaceId || git.status?.branch !== start.branch) return
  begin('replace')
  try {
    if (replaceBlocked.value) throw new Error(replaceBlocked.value)
    const res = await projectApi.publishBranch(store.projectId, start.branch, { sha, lease })
    git.notify({ tone: 'success', text: `Replaced the project's ${res.branch} with yours (${res.sha.slice(0, 7)})` })
    void store.refresh()
  } catch (e) {
    git.notify({ tone: 'error', text: branchActionError(e, "Failed to replace the project's copy") })
  } finally {
    busy.value = ''
    void load()
  }
}

function cancelReplace() {
  pendingReplace = null
  replaceWarning.value = ''
}

// "a", "a and b", "a, b and c".
function joined(list: string[]): string {
  return list.length < 2 ? (list[0] ?? '') : `${list.slice(0, -1).join(', ')} and ${list[list.length - 1]}`
}

// Rebases as the user agreed: onto what was fetched, without fetching or
// asking about unsaved files again, which they have answered, and only at
// the HEAD they were asked about. One that has moved since, as a commit in
// a terminal moves it, the agent refuses (head_moved), and the notice says
// to look again.
async function confirmRebase() {
  const confirmed = pendingRewrite
  cancelRebase()
  if (!confirmed) return
  const { start, base, head } = confirmed
  if (!stillOn(start, 'rebase', base)) return
  begin('rebase')
  try {
    await rebaseFromProject(start, base, { expectedHead: head })
  } catch (e) {
    if (git.workspaceId === start.workspaceId) git.notify({ tone: 'error', text: branchActionError(e, `Failed to update from ${base}`) })
  } finally {
    busy.value = ''
    void load()
  }
}

function cancelRebase() {
  pendingRewrite = null
  rebaseWarning.value = ''
}

function runPrimary() {
  switch (view.value.primary) {
    case 'push': return compared.push()
    case 'pull': return pull()
    case 'branch': return emit('newBranch')
  }
}

function startMr() {
  // A protected branch is usually released into the next one, such as
  // develop into main; any other branch merges into the default branch.
  if (onProtected.value) {
    mrTarget.value = mrTargets.value.find((b) => b !== defaultBranch.value) ?? mrTargets.value[0] ?? ''
    mrTitle.value = `Release ${props.branch} into ${mrTarget.value}`
  } else {
    mrTarget.value = mrTargets.value.includes(defaultBranch.value) ? defaultBranch.value : mrTargets.value[0] ?? ''
    mrTitle.value = props.branch.replace(/^[^/]+\//, '').replace(/[-_]+/g, ' ')
  }
  showMrForm.value = true
  void nextTick(() => mrInput.value?.select())
}

// Pushes the branch if it has commits devpad doesn't, then opens a merge
// request for it. A push that fails says why itself.
async function createMr() {
  if (store.projectId === null || !mrTitle.value.trim() || !mrTarget.value) return
  begin('mr')
  try {
    if (pushForMr.value && !(await compared.push())) return
    const res = await mergeRequestApi.create(store.projectId, {
      title: mrTitle.value.trim(),
      description: '',
      sourceBranch: props.branch,
      targetBranch: mrTarget.value,
    })
    showMrForm.value = false
    void store.refresh()
    store.selectedMergeRequestId = res.mergeRequest.id
  } catch (e) {
    git.notify({ tone: 'error', text: branchActionError(e, 'Failed to open the merge request') })
  } finally {
    busy.value = ''
    void load()
  }
}

const mrSubmitLabel = computed(() => {
  if (busy.value === 'mr') return 'Opening…'
  return pushForMr.value ? 'Push and open' : 'Open'
})

// What the primary action does, in git's words where it is git's.
const primaryTitle = computed(() => {
  switch (view.value.primary) {
    case 'push': return `Push ${props.branch} to ${DEVPAD_REMOTE} (git push ${DEVPAD_REMOTE} ${props.branch})`
    case 'pull': return `Pull ${remoteBranch.value} into ${props.branch}`
    case 'branch': return 'Start a branch from here'
    default: return undefined
  }
})

const primaryLabel = computed(() => {
  switch (view.value.primary) {
    case 'push': return compared.pushing ? 'Pushing…' : `Push to ${DEVPAD_REMOTE}`
    case 'pull': return busy.value === 'pull' ? 'Pulling…' : behind.value > 0 ? `Pull ${behind.value}` : 'Pull'
    case 'branch': return 'New branch'
    default: return ''
  }
})

watch(() => props.branch, () => {
  rebaseWarning.value = ''
  cancelReplace()
  showMrForm.value = false
})

followProjectBranch(() => props.active)
// The timer's comparisons wait while an action of the card's runs.
let resume: (() => void) | null = null
watch(busy, (action) => {
  if (action && !resume) {
    resume = compared.pause()
  } else if (!action && resume) {
    resume()
    resume = null
  }
})
onUnmounted(() => resume?.())
</script>

<template>
  <section class="project-card" :class="`tone-${view.tone}`" aria-label="Branch on the project">
    <div class="project-state">
      <span class="project-state-icon" aria-hidden="true">
        <svg v-if="view.tone === 'synced'" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round">
          <path d="M20 6 9 17l-5-5" />
        </svg>
        <svg v-else-if="view.primary === 'push'" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 19V5" /><path d="m5 12 7-7 7 7" />
        </svg>
        <svg v-else-if="view.primary === 'pull'" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 5v14" /><path d="m19 12-7 7-7-7" />
        </svg>
        <svg v-else-if="view.tone === 'attention'" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="9" /><path d="M12 8v4" /><path d="M12 16h.01" />
        </svg>
        <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
          <path d="m3.3 7 8.7 5 8.7-5" /><path d="M12 22V12" />
        </svg>
      </span>
      <span class="project-state-title">{{ view.title }}</span>
      <button
        v-if="view.primary"
        type="button"
        class="project-primary"
        :class="{ quiet: view.primary === 'branch' }"
        :disabled="working || !!primaryBlocked"
        :title="primaryBlocked || primaryTitle"
        @click="runPrimary"
      >
        <span v-if="view.primary === 'push' ? compared.pushing : busy === view.primary" class="spinner" />
        {{ primaryLabel }}
      </button>
      <span v-if="view.detail" class="project-state-detail">{{ view.detail }}</span>
    </div>

    <form v-if="showMrForm && !openMr" class="mr-form" @submit.prevent="createMr" @keydown.esc="showMrForm = false">
      <label class="mr-label" for="git-mr-title">
        Merge <code>{{ branch }}</code> into
        <SelectMenu
          v-if="mrTargets.length > 1"
          v-model="mrTarget"
          class="mr-target"
          :options="mrTargets.map((b) => ({ value: b, label: b }))"
          title="Target branch"
          mono
        />
        <code v-else>{{ mrTarget }}</code>
      </label>
      <input id="git-mr-title" ref="mrInput" v-model="mrTitle" class="mr-input" type="text" placeholder="Title" />
      <div class="mr-actions">
        <button type="button" class="mr-btn" @click="showMrForm = false">Cancel</button>
        <button
          type="submit"
          class="mr-btn mr-btn--primary"
          :disabled="working || !mrTitle.trim() || !!mrBlocked"
          :title="mrBlocked || undefined"
        >
          {{ mrSubmitLabel }}
        </button>
      </div>
    </form>

    <template v-else>
      <div v-if="openMr || canStartMr" class="project-links">
        <button
          v-if="openMr"
          type="button"
          class="project-link project-link--mr"
          :title="`Open merge request !${openMr.id}`"
          @click="store.selectedMergeRequestId = openMr.id"
        >
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="18" cy="18" r="3" /><circle cx="6" cy="6" r="3" /><path d="M13 6h3a2 2 0 0 1 2 2v7" /><path d="M6 9v12" />
          </svg>
          <span class="mr-id">!{{ openMr.id }}</span>
          <span class="mr-title">{{ openMr.title }}</span>
        </button>
        <button
          v-else
          type="button"
          class="project-link"
          :disabled="working"
          :title="`Ask to merge ${branch} into a protected branch`"
          @click="startMr"
        >
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="18" cy="18" r="3" /><circle cx="6" cy="6" r="3" /><path d="M13 6h3a2 2 0 0 1 2 2v7" /><path d="M6 9v12" />
          </svg>
          Merge request
        </button>
      </div>
      <div v-if="canReplace" class="project-update">
        <span class="project-update-label">
          Rebased it?
          <DocLink topic="rebasingPublished" label="Rebasing a pushed branch" />
        </span>
        <button
          type="button"
          class="project-update-btn"
          :disabled="working || !!replaceBlocked"
          :title="replaceBlocked || `Replace the project's ${branch} with yours, dropping the commits only it has`"
          @click="askToReplace"
        >
          <span v-if="busy === 'replace'" class="spinner" />
          Replace project's copy
        </button>
      </div>
      <div v-if="showUpdate" class="project-update">
        <span class="project-update-label">
          Update from <code>{{ baseBranch }}</code>
          <DocLink topic="updatingBranches" label="Updating a branch" />
        </span>
        <button
          type="button"
          class="project-update-btn"
          :disabled="working || !!mergeBlocked"
          :title="mergeBlocked || `Fetch the project's ${baseBranch} and merge it into ${branch}`"
          @click="updateFromBase('merge')"
        >
          <span v-if="busy === 'update'" class="spinner" />
          Merge
        </button>
        <button
          type="button"
          class="project-update-btn"
          :disabled="working || !!rebaseBlocked"
          :title="rebaseBlocked || `Fetch the project's ${baseBranch} and replay ${branch}'s commits on top of it`"
          @click="rebaseOntoBase"
        >
          <span v-if="busy === 'rebase'" class="spinner" />
          Rebase
        </button>
      </div>
    </template>

    <ConfirmModal
      :show="replaceWarning !== ''"
      title="Replace the project's copy"
      :message="replaceWarning"
      confirm-label="Replace"
      variant="danger"
      @confirm="confirmReplace"
      @cancel="cancelReplace"
    />
    <ConfirmModal
      :show="rebaseWarning !== ''"
      title="Rebase a pushed branch"
      :message="rebaseWarning"
      confirm-label="Rebase anyway"
      @confirm="confirmRebase"
      @cancel="cancelRebase"
    />
  </section>
</template>

<style scoped>
.project-card {
  --tone: var(--text-tertiary);
  --tone-bg: var(--bg-neutral);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-elevated);
  overflow: hidden;
}

.tone-pending {
  --tone: var(--hue-blue);
  --tone-bg: color-mix(in srgb, var(--hue-blue) 16%, transparent);
}

.tone-synced {
  --tone: var(--success);
  --tone-bg: var(--success-bg);
}

.tone-attention {
  --tone: var(--attention);
  --tone-bg: var(--attention-bg);
}

/* The title beside its action, and under both the detail, which names
   branches in full, so it has the card's width. */
.project-state {
  display: grid;
  grid-template-columns: 24px minmax(0, 1fr) auto;
  grid-template-areas:
    'icon title action'
    'icon detail detail';
  align-items: center;
  column-gap: 10px;
  row-gap: 1px;
  padding: var(--space-2) var(--space-2) var(--space-2) 10px;
}

.project-state-icon {
  grid-area: icon;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  flex-shrink: 0;
  border-radius: 50%;
  background: var(--tone-bg);
  color: var(--tone);
}

.project-state-title {
  grid-area: title;
  min-width: 0;
  font-size: var(--font-size-xs);
  font-weight: 500;
  color: var(--text-primary);
}

.project-state-detail {
  grid-area: detail;
  font-size: var(--font-size-2xs);
  line-height: 1.35;
  color: var(--text-tertiary);
  overflow-wrap: anywhere;
}

.project-primary {
  grid-area: action;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  height: 26px;
  padding: 0 10px;
  border-radius: var(--radius-md);
  background: var(--accent);
  color: var(--text-on-accent);
  font-size: var(--font-size-xs);
  font-weight: 600;
  white-space: nowrap;
  transition: background var(--transition-fast), opacity var(--transition-fast);
}

.project-primary:hover:not(:disabled) {
  background: color-mix(in srgb, var(--accent) 85%, var(--fill-hover-mix));
}

.project-primary.quiet {
  border: 0.5px solid var(--border-strong);
  background: transparent;
  color: var(--text-primary);
}

.project-primary.quiet:hover:not(:disabled) {
  background: var(--bg-hover);
}

.project-primary:disabled {
  opacity: 0.55;
  cursor: default;
}

.project-links {
  display: flex;
  align-items: stretch;
  border-top: 0.5px solid var(--border-hairline);
}

.project-link {
  display: inline-flex;
  flex: 1 1 0;
  align-items: center;
  justify-content: center;
  gap: 6px;
  min-width: 0;
  height: 28px;
  padding: 0 var(--space-2);
  color: var(--text-secondary);
  font-size: var(--font-size-2xs);
  white-space: nowrap;
  overflow: hidden;
  transition: color var(--transition-fast), background var(--transition-fast);
}

.project-link + .project-link {
  border-left: 0.5px solid var(--border-hairline);
}

.project-link svg {
  flex-shrink: 0;
  color: var(--text-tertiary);
}

.project-link:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.project-link:disabled {
  opacity: 0.45;
  cursor: default;
}

.project-link--mr {
  flex-grow: 1.6;
  justify-content: flex-start;
}

.project-link--mr svg {
  color: var(--hue-blue);
}

.mr-id {
  flex-shrink: 0;
  font-family: var(--font-mono);
  color: var(--hue-blue);
}

.mr-title {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--text-primary);
}

.project-update {
  display: flex;
  align-items: center;
  gap: 2px;
  min-height: 28px;
  padding: 2px var(--space-1) 2px 10px;
  border-top: 0.5px solid var(--border-hairline);
}

.project-update-label {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--text-tertiary);
  font-size: var(--font-size-2xs);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.project-update-label code {
  font-size: var(--font-size-2xs);
  color: var(--text-secondary);
}

.project-update-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  height: 22px;
  padding: 0 var(--space-2);
  border-radius: var(--radius-sm);
  color: var(--text-secondary);
  font-size: var(--font-size-2xs);
  transition: color var(--transition-fast), background var(--transition-fast);
}

.project-update-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.project-update-btn:disabled {
  opacity: 0.45;
  cursor: default;
}

.mr-form {
  display: flex;
  flex-direction: column;
  gap: 6px;
  padding: var(--space-2) 10px 10px;
  border-top: 0.5px solid var(--border-hairline);
}

.mr-label {
  font-size: var(--font-size-2xs);
  color: var(--text-tertiary);
}

.mr-label code {
  font-size: var(--font-size-2xs);
  color: var(--text-secondary);
}

.mr-target {
  max-width: 100%;
  vertical-align: middle;
}

.mr-input {
  width: 100%;
  height: 28px;
  padding: 0 var(--space-2);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-base);
  color: var(--text-primary);
  font-size: var(--font-size-xs);
  outline: none;
  transition: border-color var(--transition-fast);
}

.mr-input:focus {
  border-color: var(--accent);
}

.mr-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-1);
}

.mr-btn {
  height: 24px;
  padding: 0 10px;
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  font-size: var(--font-size-xs);
  transition: color var(--transition-fast), background var(--transition-fast);
}

.mr-btn:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.mr-btn--primary {
  background: var(--accent);
  color: var(--text-on-accent);
  font-weight: 600;
}

.mr-btn--primary:hover:not(:disabled) {
  background: color-mix(in srgb, var(--accent) 85%, var(--fill-hover-mix));
  color: var(--text-on-accent);
}

.mr-btn:disabled {
  opacity: 0.5;
  cursor: default;
}

.spinner {
  width: 10px;
  height: 10px;
  border: 1.5px solid var(--spinner-track);
  border-top-color: currentColor;
  border-radius: 50%;
  animation: spin 0.6s linear infinite;
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: touch-sized controls. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .project-state-title {
    font-size: var(--font-size-sm);
  }

  .project-state-detail {
    font-size: var(--font-size-xs);
  }

  .project-primary,
  .mr-btn,
  .mr-input {
    height: 40px;
  }

  .project-link {
    height: 44px;
    font-size: var(--font-size-xs);
  }

  .project-update {
    min-height: 44px;
  }

  .project-update-label {
    font-size: var(--font-size-xs);
  }

  .project-update-btn {
    height: 36px;
    font-size: var(--font-size-xs);
  }
}
</style>
