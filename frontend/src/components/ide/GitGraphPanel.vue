<script setup lang="ts">
import { computed, inject, onMounted, ref, toRef, watch } from 'vue'
import {
  gitApi,
  gitSshHostKeyFromError,
  type GitActionOptions,
  type GitBranch,
  type GitCommit,
  type GitCommitFile,
  type GitFileDiff,
} from '@/api/git'
import { useCommitPipelines } from '@/composables/useCommitPipelines'
import { useUserPreferences } from '@/composables/useUserPreferences'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { DEVPAD_REMOTE, followProjectBranch, useProjectBranchStore } from '@/stores/projectBranch'
import { headLabel } from '@/utils/gitCopy'
import { fullTime, timeAgo, unixSecondsToIso } from '@/utils/time'
import PipelineStatusIcon from '@/components/pipeline/PipelineStatusIcon.vue'
import { PIPELINE_STATUS, commitPipelineLabel } from '@/components/pipeline/pipelineFormat'
import MonacoDiffViewer from './MonacoDiffViewer.vue'
import { confirmDiscardKey } from './ideShell'

// The Git Graph: the workspace's history across branches, Push, Pull and
// Fetch, and the diff of a file picked in Source Control. It reads history
// again whenever the workspace git store reads status, and its actions run
// through the store, whose notice says how they went.
const props = defineProps<{
  workspaceId: number
  // The project the workspace belongs to, whose branch pipelines show
  // beside the commits they tested; null for a workspace without one.
  projectId: number | null
  active: boolean
  selectedCommitHash: string | null
  diffRequest: GitDiffRequest | null
}>()

const emit = defineEmits<{
  (e: 'commitSelect', commit: GitCommit): void
  (e: 'closeDiff'): void
}>()

interface GitCommitDiffRequest {
  kind: 'commit'
  commit: GitCommit
  file: GitCommitFile
  requestId: number
}

interface GitWorkingDiffRequest {
  kind: 'working'
  path: string
  staged: boolean
  requestId: number
}

type GitDiffRequest = GitCommitDiffRequest | GitWorkingDiffRequest

const git = useWorkspaceGitStore()
// Asks before reloading files loses unsaved editor changes.
const confirmDiscard = inject(confirmDiscardKey, () => Promise.resolve(true))
const status = computed(() => git.status)
// Commits to push and to pull: in a project's IDE the project's own count,
// which the branch's card shows too, and none while it isn't known.
const projectBranch = useProjectBranchStore()
const sync = computed(() => projectBranch.counts)
followProjectBranch(() => props.active)
const commits = ref<GitCommit[]>([])
const branches = ref<GitBranch[]>([])
const selectedHash = ref<string | null>(null)
const loading = ref(false)
const error = ref('')
const showPullMenu = ref(false)
const diff = ref<GitFileDiff | null>(null)
const diffLoading = ref(false)
const diffError = ref('')
let diffLoadVersion = 0
const {
  preferences,
  loading: preferencesLoading,
  saving: preferencesSaving,
  error: preferencesError,
  loadPreferences,
  setDiffViewSideBySide,
} = useUserPreferences()

const graphLaneSpacing = 18
const graphRailPadding = 10
const graphRowHeight = 50
const graphMiddle = graphRowHeight / 2

interface GraphPath {
  id: string
  d: string
  lane: number
}

interface CommitGraphRow {
  commit: GitCommit
  nodeLane: number
  nodeX: number
  branchNames: string[]
  topPaths: GraphPath[]
  bottomPaths: GraphPath[]
  connectorPaths: GraphPath[]
}

interface CommitGraphLayout {
  rows: CommitGraphRow[]
  width: number
  height: number
}

interface DiffBreadcrumb {
  fullPath: string
  directory: string
  fileName: string
  variant: 'current' | 'previous'
}

let loadVersion = 0

const currentBranch = computed(() => {
  if (!status.value?.isRepo) return 'No repository'
  return headLabel(status.value)
})

const hasWorkingChanges = computed(() => (status.value?.files.length ?? 0) > 0)
const stagedCount = computed(() => (status.value?.files ?? []).filter((f) => f.staged).length)
const unstagedCount = computed(() => (status.value?.files ?? []).filter((f) => !f.staged).length)
const showingDiff = computed(() => props.diffRequest !== null || diff.value !== null || diffLoading.value)
const diffSideBySide = computed(() => preferences.value.diffViewSideBySide)
const diffBreadcrumbs = computed<DiffBreadcrumb[]>(() => {
  if (!props.diffRequest) return []
  if (props.diffRequest.kind === 'working') {
    return [toDiffBreadcrumb(props.diffRequest.path, 'current')]
  }

  const { file } = props.diffRequest
  if (file.oldPath && file.oldPath !== file.path) {
    return [
      toDiffBreadcrumb(file.oldPath, 'previous'),
      toDiffBreadcrumb(file.path, 'current'),
    ]
  }

  return [toDiffBreadcrumb(file.path, 'current')]
})
const graphSubtitle = computed(() => {
  if (showingDiff.value) {
    if (!props.diffRequest) return ''
    return props.diffRequest.kind === 'commit'
      ? props.diffRequest.commit.shortHash
      : props.diffRequest.staged ? 'staged changes' : 'unstaged changes'
  }
  return currentBranch.value
})

type SyncAction = 'push' | 'pull' | 'fetch'

const SYNC_WORDS = {
  push: { done: 'Pushed', failed: "Couldn't push" },
  pull: { done: 'Pulled', unchanged: 'Already up to date', failed: "Couldn't pull" },
  fetch: { done: 'Fetched', failed: "Couldn't fetch" },
}

const syncing = computed(() => git.running('push') || git.running('pull') || git.running('fetch'))

// Why an action's button is greyed, or '' when it can run.
function syncBlocked(action: SyncAction): string {
  if (!status.value?.isRepo) return 'No repository here yet'
  return syncing.value ? '' : git.whyNot(action)
}

const PULL_WARNING = 'Pulling reloads your open files from disk, so their unsaved changes will be lost.'

// A pull takes what the Pull badge counts. In a project's IDE that is the
// project's copy of a branch it has, named, whatever the branch tracks: one
// made here and published from its card may track nothing yet, and one
// checked out from origin tracks origin. For a branch the project hasn't,
// or until that is known, git pulls as the branch is set up to.
function syncOptions(action: SyncAction): GitActionOptions {
  const compared = projectBranch.status
  if (action !== 'pull' || !compared?.published || compared.branch !== projectBranch.branch) return {}
  return { remote: DEVPAD_REMOTE, branch: compared.branch, onBranch: compared.branch }
}

// A pull the repo's state blocks is refused before anything is asked. What
// it pulls is decided as the user asks, and the agent refuses it once
// another branch is checked out.
async function doAction(action: SyncAction) {
  showPullMenu.value = false
  const options = syncOptions(action)
  if (action === 'pull' && !git.whyNot('pull') && !(await confirmDiscard(PULL_WARNING))) return
  await git.run(action, options, SYNC_WORDS[action], { key: action })
  // Each of them may change what is left to publish or pull.
  void projectBranch.load()
}

const graphLayout = computed(() => buildCommitGraph(commits.value))

const commitHashes = computed(() => commits.value.map((commit) => commit.hash))
const { byCommit: commitPipelines } = useCommitPipelines(toRef(props, 'projectId'), commitHashes, toRef(props, 'active'))

// Room beside the hash for the most statuses any commit shows, given to
// every row so that each row's message starts in line; none when no commit
// shows one.
const pipelineIconSize = 16
// As .commit-pipelines' gap between statuses and .commit-id's before them.
const pipelineIconGap = 3
const commitIdGap = 5
const commitPipelinesWidth = computed(() => {
  const most = Math.max(0, ...commits.value.map((commit) => commitPipelines.value[commit.hash]?.length ?? 0))
  return most === 0 ? 0 : commitIdGap + most * pipelineIconSize + (most - 1) * pipelineIconGap
})

const graphTimelineStyle = computed(() => ({
  '--graph-column-width': `${graphLayout.value.width}px`,
  '--commit-pipelines-width': `${commitPipelinesWidth.value}px`,
}))

function branchNamesForCommit(commit: GitCommit): string[] {
  return branches.value
    .filter((branch) => branch.hash === commit.shortHash || branch.hash === commit.hash)
    .map((branch) => branch.name)
}

function buildCommitGraph(commitList: GitCommit[]): CommitGraphLayout {
  const activeLanes: string[] = []
  const rows: CommitGraphRow[] = []
  let maxLaneCount = 1

  commitList.forEach((commit) => {
    const activeBefore = [...activeLanes]
    let nodeLane = activeLanes.indexOf(commit.hash)

    if (nodeLane === -1) {
      nodeLane = firstAvailableLane(activeLanes)
      activeLanes[nodeLane] = commit.hash
    }

    const laneKey = commit.shortHash || commit.hash
    const topPaths = activeBefore
      .map((hash, lane) => hash ? makePath(`top-${laneKey}-${lane}`, lane, 0, graphMiddle) : null)
      .filter((path): path is GraphPath => path !== null)

    const nextLanes = [...activeLanes]
    nextLanes[nodeLane] = ''
    // Lanes a connector opens below this commit, with no line coming down
    // them from above: the connector reaches the row's bottom there, so no
    // straight line is drawn from the middle. A lane already carrying the
    // parent down, as where a release merge's second parent is on another
    // branch's line, keeps its line through the row.
    const openedLanes = new Set<number>()

    const parents = normalizedParents(commit)
    const connectorPaths = parents.flatMap((parent, parentIndex) => {
      let targetLane = nextLanes.indexOf(parent)
      if (targetLane === -1) {
        targetLane = parentIndex === 0 && !nextLanes[nodeLane]
          ? nodeLane
          : firstAvailableLane(nextLanes, nodeLane + 1)
        nextLanes[targetLane] = parent
        if (targetLane !== nodeLane) openedLanes.add(targetLane)
      }

      if (targetLane === nodeLane) return []
      return [{
        id: `connector-${laneKey}-${parentIndex}-${targetLane}`,
        d: makeConnectorPath(nodeLane, targetLane),
        lane: targetLane,
      }]
    })

    trimTrailingEmptyLanes(nextLanes)
    activeLanes.splice(0, activeLanes.length, ...nextLanes)

    const bottomPaths = activeLanes
      .map((hash, lane) => hash && !openedLanes.has(lane)
        ? makePath(`bottom-${laneKey}-${lane}`, lane, graphMiddle, graphRowHeight)
        : null)
      .filter((path): path is GraphPath => path !== null)

    maxLaneCount = Math.max(maxLaneCount, activeBefore.length, activeLanes.length, nodeLane + 1)

    rows.push({
      commit,
      nodeLane,
      nodeX: laneX(nodeLane),
      branchNames: branchNamesForCommit(commit),
      topPaths,
      bottomPaths,
      connectorPaths,
    })
  })

  return {
    rows,
    width: Math.max(42, graphRailPadding * 2 + (maxLaneCount - 1) * graphLaneSpacing),
    height: graphRowHeight,
  }
}

function normalizedParents(commit: GitCommit): string[] {
  const seen = new Set<string>()
  return (commit.parents ?? []).filter((parent) => {
    if (!parent || seen.has(parent)) return false
    seen.add(parent)
    return true
  })
}

function firstAvailableLane(lanes: string[], start = 0): number {
  for (let lane = start; lane < lanes.length; lane += 1) {
    if (!lanes[lane]) return lane
  }
  for (let lane = 0; lane < start && lane < lanes.length; lane += 1) {
    if (!lanes[lane]) return lane
  }
  return lanes.length
}

function trimTrailingEmptyLanes(lanes: string[]) {
  while (lanes.length > 0 && !lanes[lanes.length - 1]) {
    lanes.pop()
  }
}

function laneX(lane: number): number {
  return graphRailPadding + lane * graphLaneSpacing
}

function makePath(id: string, lane: number, startY: number, endY: number): GraphPath {
  const x = laneX(lane)
  return { id, d: `M ${x} ${startY} V ${endY}`, lane }
}

function makeConnectorPath(fromLane: number, toLane: number): string {
  const fromX = laneX(fromLane)
  const toX = laneX(toLane)
  return `M ${fromX} ${graphMiddle} C ${fromX} ${graphMiddle + 10} ${toX} ${graphRowHeight - 10} ${toX} ${graphRowHeight}`
}

function laneColor(lane: number): string {
  return `var(--graph-lane-${lane % 6})`
}

function getErrorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Failed to load git graph'
}

function toDiffBreadcrumb(path: string, variant: DiffBreadcrumb['variant']): DiffBreadcrumb {
  const segments = path.split('/').filter(Boolean)
  const fileName = segments[segments.length - 1] ?? path

  return {
    fullPath: path,
    directory: segments.slice(0, -1).join(' / '),
    fileName,
    variant,
  }
}

// Reads history and branches again, keeping only the latest read.
async function refresh(showLoading = true) {
  if (!props.workspaceId || !status.value?.isRepo) {
    loadVersion++
    commits.value = []
    branches.value = []
    loading.value = false
    return
  }

  const currentWorkspaceId = props.workspaceId
  const currentLoad = ++loadVersion
  if (showLoading) loading.value = true
  error.value = ''

  try {
    const [logResult, branchResult] = await Promise.all([
      gitApi.log(currentWorkspaceId, 200, { allBranches: true }),
      gitApi.branches(currentWorkspaceId),
    ])

    if (props.workspaceId !== currentWorkspaceId || currentLoad !== loadVersion) return

    commits.value = logResult.commits
    branches.value = branchResult.branches

    if (!logResult.commits.some((commit) => commit.hash === selectedHash.value)) {
      selectedHash.value = logResult.commits[0]?.hash ?? null
    }
  } catch (err) {
    if (props.workspaceId !== currentWorkspaceId || currentLoad !== loadVersion) return
    const hostKey = gitSshHostKeyFromError(err)
    if (hostKey) {
      if (await git.askHostKey(hostKey)) void refresh(showLoading)
      return
    }
    error.value = getErrorMessage(err)
  } finally {
    if (props.workspaceId === currentWorkspaceId && currentLoad === loadVersion) {
      loading.value = false
    }
  }
}

function selectCommit(commit: GitCommit) {
  selectedHash.value = commit.hash
  emit('commitSelect', commit)
}

function closeDiff() {
  diff.value = null
  diffError.value = ''
  diffLoading.value = false
  emit('closeDiff')
}

async function toggleDiffLayout() {
  await setDiffViewSideBySide(!diffSideBySide.value)
}

async function loadDiff(request: GitDiffRequest) {
  if (!props.workspaceId) return

  const currentLoad = ++diffLoadVersion
  if (request.kind === 'commit') {
    selectedHash.value = request.commit.hash
  }
  diff.value = null
  diffError.value = ''
  diffLoading.value = true

  try {
    const nextDiff = request.kind === 'commit'
      ? await gitApi.commitFileDiff(
        props.workspaceId,
        request.commit.hash,
        request.file.path,
        request.file.oldPath
      )
      : await gitApi.fileDiff(props.workspaceId, request.path, request.staged)
    if (currentLoad !== diffLoadVersion) return
    diff.value = nextDiff
  } catch (err) {
    if (currentLoad === diffLoadVersion) {
      diffError.value = getErrorMessage(err)
    }
  } finally {
    if (currentLoad === diffLoadVersion) {
      diffLoading.value = false
    }
  }
}

onMounted(() => {
  void loadPreferences()
})

// Status is read again whenever the repo changes, by an action here or in a
// terminal, so history is read with it while the graph shows.
watch(
  () => [props.workspaceId, props.active] as const,
  ([workspaceId, active]) => {
    if (workspaceId && active) void refresh()
  },
  { immediate: true }
)
watch(status, (next, prev) => {
  if (!props.active) return
  void refresh(!prev || prev.isRepo !== next?.isRepo)
})

watch(
  () => props.selectedCommitHash,
  (hash) => {
    if (hash) selectedHash.value = hash
  }
)

watch(
  () => props.diffRequest?.requestId ?? null,
  () => {
    if (!props.diffRequest) {
      diffLoadVersion += 1
      diff.value = null
      diffError.value = ''
      diffLoading.value = false
      return
    }
    void loadDiff(props.diffRequest)
  },
  { immediate: true }
)
</script>

<template>
  <section class="git-graph-panel" aria-label="Git graph">
    <header class="graph-header">
      <div class="graph-title">
        <span class="graph-title-icon">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="18" cy="18" r="3" />
            <circle cx="6" cy="6" r="3" />
            <path d="M6 21V9a9 9 0 0 0 9 9" />
          </svg>
        </span>
        <span class="graph-title-text">{{ showingDiff ? 'Diff' : 'Git Graph' }}</span>
        <div v-if="showingDiff && diffBreadcrumbs.length" class="diff-breadcrumbs" aria-label="Diff file path">
          <template v-for="(breadcrumb, index) in diffBreadcrumbs" :key="`${breadcrumb.variant}-${breadcrumb.fullPath}`">
            <span
              class="diff-path-pill"
              :class="`diff-path-pill--${breadcrumb.variant}`"
              :title="breadcrumb.fullPath"
            >
              <span v-if="breadcrumb.directory" class="diff-path-directory">{{ breadcrumb.directory }}</span>
              <span v-if="breadcrumb.directory" class="diff-path-separator" aria-hidden="true">/</span>
              <span class="diff-path-file">{{ breadcrumb.fileName }}</span>
            </span>
            <span v-if="index < diffBreadcrumbs.length - 1" class="diff-path-arrow" aria-hidden="true">
              <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <path d="M5 12h14" />
                <path d="m13 6 6 6-6 6" />
              </svg>
            </span>
          </template>
        </div>
        <span class="graph-branch">{{ graphSubtitle }}</span>
      </div>

      <div v-if="showingDiff" class="graph-actions">
        <span v-if="preferencesError" class="diff-layout-error" role="alert">{{ preferencesError }}</span>
        <button
          class="graph-action-btn diff-layout-toggle"
          type="button"
          :title="diffSideBySide ? 'Switch diff to inline view' : 'Switch diff to side-by-side view'"
          :aria-pressed="diffSideBySide"
          :disabled="preferencesLoading || preferencesSaving"
          @click="toggleDiffLayout"
        >
          <svg v-if="diffSideBySide" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect x="3" y="4" width="7" height="16" rx="1" />
            <rect x="14" y="4" width="7" height="16" rx="1" />
          </svg>
          <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M4 7h16" />
            <path d="M4 12h16" />
            <path d="M4 17h16" />
          </svg>
          {{ diffSideBySide ? 'Side by side' : 'Inline' }}
        </button>
        <button class="graph-action-btn" type="button" title="Close diff" @click="closeDiff">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M18 6 6 18" /><path d="m6 6 12 12" />
          </svg>
          Close
        </button>
      </div>

      <div v-else class="graph-actions">
        <button
          class="graph-action-btn"
          type="button"
          :title="syncBlocked('push') || 'Push'"
          :disabled="syncing || !!syncBlocked('push')"
          @click="doAction('push')"
        >
          <span v-if="git.running('push')" class="action-spinner" aria-hidden="true" />
          <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M12 19V5M5 12l7-7 7 7" />
          </svg>
          Push
          <span v-if="sync?.ahead" class="action-badge">{{ sync.ahead }}</span>
        </button>

        <div class="pull-split-wrapper">
          <div class="pull-dropdown-container">
            <button
              class="graph-action-btn pull-main-btn"
              type="button"
              :title="syncBlocked('pull') || 'Pull'"
              :disabled="syncing || !!syncBlocked('pull')"
              @click="doAction('pull')"
            >
              <span v-if="git.running('pull') || git.running('fetch')" class="action-spinner" aria-hidden="true" />
              <svg v-else width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M12 5v14M5 12l7 7 7-7" />
              </svg>
              Pull
              <span v-if="sync?.behind" class="action-badge">{{ sync.behind }}</span>
            </button>
            <button
              class="graph-action-btn pull-chevron-btn"
              type="button"
              title="Pull options"
              :disabled="syncing || !!syncBlocked('fetch')"
              @click.stop="showPullMenu = !showPullMenu"
            >
              <svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M6 9l6 6 6-6" />
              </svg>
            </button>

            <div v-if="showPullMenu" class="dropdown-overlay" @click="showPullMenu = false" />
            <div v-if="showPullMenu" class="pull-menu" role="menu">
              <button class="pull-menu-item" role="menuitem" type="button" @click="doAction('fetch')">
                <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                  <polyline points="7 10 12 15 17 10" />
                  <line x1="12" y1="15" x2="12" y2="3" />
                </svg>
                Fetch
              </button>
            </div>
          </div>
        </div>
      </div>

    </header>

    <div v-if="showingDiff" class="diff-shell">
      <div v-if="diffError" class="graph-state graph-state--error" role="status">{{ diffError }}</div>
      <div v-else-if="diffLoading || !diff" class="graph-state" role="status">
        <span class="graph-loader" />
        Loading diff…
      </div>
      <MonacoDiffViewer
        v-else
        :old-content="diff.oldContent"
        :new-content="diff.newContent"
        :old-file-name="diff.oldFileName"
        :new-file-name="diff.newFileName"
        :side-by-side="diffSideBySide"
      />
    </div>

    <div v-else-if="error || (!status && git.error)" class="graph-state graph-state--error" role="status">{{ error || git.error }}</div>

    <div v-else-if="(loading || !status) && commits.length === 0" class="graph-state" role="status">
      <span class="graph-loader" />
      Painting git graph…
    </div>

    <div v-else-if="status && !status.isRepo" class="graph-empty">
      <div class="empty-orb" aria-hidden="true" />
      <h3>No repository initialized</h3>
      <p>Use the Source Control sidebar to initialize or clone a repository, then the graph will bloom here.</p>
    </div>

    <div v-else-if="commits.length === 0" class="graph-empty">
      <div class="empty-orb" aria-hidden="true" />
      <h3>No commits yet</h3>
      <p>Create your first commit and Devpad will render its history here.</p>
    </div>

    <div v-else class="graph-shell">
      <div class="graph-timeline" :style="graphTimelineStyle" aria-label="Commit timeline">
        <div
          v-if="hasWorkingChanges"
          class="commit-row commit-row--ghost"
          aria-label="Uncommitted changes"
        >
          <span class="graph-rail" aria-hidden="true">
            <svg class="rail-svg" :viewBox="`0 0 ${graphLayout.width} ${graphLayout.height}`" focusable="false">
              <path
                class="rail-path rail-path--ghost"
                :d="`M ${graphRailPadding} ${graphMiddle} V ${graphRowHeight}`"
                :style="{ stroke: laneColor(0) }"
              />
              <circle
                class="commit-node commit-node--ghost"
                :cx="graphRailPadding"
                :cy="graphMiddle"
                r="5"
                :style="{ stroke: laneColor(0) }"
              />
            </svg>
          </span>
          <span class="commit-card commit-card--ghost">
            <span class="commit-topline">
              <code>working tree</code>
              <span>now</span>
            </span>
            <strong>Uncommitted changes</strong>
            <span class="commit-meta">
              <span v-if="stagedCount > 0" class="change-pill change-pill--staged">{{ stagedCount }} staged</span>
              <span v-if="unstagedCount > 0" class="change-pill change-pill--unstaged">{{ unstagedCount }} unstaged</span>
            </span>
          </span>
        </div>

        <button
          v-for="row in graphLayout.rows"
          :key="row.commit.hash"
          type="button"
          class="commit-row"
          :class="{ selected: row.commit.hash === selectedHash }"
          @click="selectCommit(row.commit)"
        >
          <span class="graph-rail" aria-hidden="true">
            <svg class="rail-svg" :viewBox="`0 0 ${graphLayout.width} ${graphLayout.height}`" focusable="false">
              <path
                v-for="path in row.topPaths"
                :key="path.id"
                class="rail-path"
                :d="path.d"
                :style="{ stroke: laneColor(path.lane) }"
              />
              <path
                v-for="path in row.bottomPaths"
                :key="path.id"
                class="rail-path"
                :d="path.d"
                :style="{ stroke: laneColor(path.lane) }"
              />
              <path
                v-for="path in row.connectorPaths"
                :key="path.id"
                class="rail-path rail-path--connector"
                :d="path.d"
                :style="{ stroke: laneColor(path.lane) }"
              />
              <circle
                class="commit-node"
                :cx="row.nodeX"
                :cy="graphMiddle"
                r="5"
                :style="{ fill: laneColor(row.nodeLane) }"
              />
            </svg>
          </span>

          <span class="commit-card">
            <span class="commit-topline">
              <span class="commit-id">
                <code>{{ row.commit.shortHash }}</code>
                <span v-if="commitPipelines[row.commit.hash]" class="commit-pipelines">
                  <PipelineStatusIcon
                    v-for="pipeline in commitPipelines[row.commit.hash]"
                    :key="pipeline.id"
                    :look="PIPELINE_STATUS[pipeline.status]"
                    :size="pipelineIconSize"
                    :title="commitPipelineLabel(pipeline)"
                  />
                </span>
              </span>
              <span :title="fullTime(unixSecondsToIso(row.commit.timestamp))">{{ timeAgo(unixSecondsToIso(row.commit.timestamp)) }}</span>
            </span>
            <strong>{{ row.commit.message }}</strong>
            <span class="commit-meta">
              <span>{{ row.commit.author }}</span>
              <span v-for="branch in row.branchNames" :key="branch" class="branch-pill">
                {{ branch }}
              </span>
            </span>
          </span>
        </button>
      </div>
    </div>
  </section>
</template>

<style src="../../assets/styles/git-graph.css" scoped></style>
<style src="../../assets/styles/git-graph-timeline.css" scoped></style>
