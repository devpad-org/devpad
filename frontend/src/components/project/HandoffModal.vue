<script setup lang="ts">
import { computed, inject, ref, shallowRef, watch } from 'vue'
import type { GitAction, GitActionOptions, GitStatus } from '@/api/git'
import { projectApi, type WorkspaceBranchStatus } from '@/api/projects'
import { taskApi, upstreamSyncRefusal, type Task, type UpstreamSyncRefusal } from '@/api/tasks'
import { useActiveProjectStore } from '@/stores/activeProject'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { GIT_REASON_TEXT } from '@/utils/gitCopy'
import type { GitWords } from '@/utils/gitResult'
import { ideShellKey } from '@/components/ide/ideShell'
import AgentModelPicker from './AgentModelPicker.vue'
import { branchActionError } from './branchErrors'
import StartSyncRefusal from './StartSyncRefusal.vue'

// Hands the assistant conversation off to a background task. The agent's
// sandbox starts from a project branch, so work that only exists in the
// project workspace is committed and published first, with the user's say,
// through the workspace git store.
const props = defineProps<{
  show: boolean
  projectId: number
  workspaceId: number
  conversationId: number
  defaultTitle: string
  defaultModel?: string
  defaultEffort?: string
}>()

const emit = defineEmits<{
  close: []
  created: [task: Task]
}>()

const store = useActiveProjectStore()
const git = useWorkspaceGitStore()
const shell = inject(ideShellKey, null)

const title = ref('')
const instructions = ref('')
const model = ref('')
const effort = ref('')
const base = ref<'current' | 'default'>('current')
const commitMessage = ref('')
const newBranch = ref('')

const loading = ref(false)
// Handing off is under way: reading the workspace again, then the plan.
const busy = ref(false)
// The plan's own steps are running.
const running = ref(false)
const saving = ref(false)
const step = ref('')
// Why handing off failed, which stays while the workspace is read again.
const error = ref('')
// Why the agent's start was refused, when the sync from the upstream it
// waits for failed, for the user to retry or start without it, and the
// branch the task was to start from.
const syncRefusal = ref<UpstreamSyncRefusal | null>(null)
const refusedBase = ref('')
// Why the workspace couldn't be read.
const readError = ref('')
// Drops a read of the workspace that ends after a later one has begun.
let loadSeq = 0

// git's status as handing off began. The plan is worked out from it until
// that ends, so it doesn't change as its own steps run.
const startStatus = shallowRef<GitStatus | null>(null)
const gitStatus = computed(() => (busy.value ? startStatus.value : git.status))
const currentBranch = computed(() => branchOf(gitStatus.value))
const changedFiles = computed(() => gitStatus.value?.files.length ?? 0)
const status = ref<WorkspaceBranchStatus | null>(null)

const defaultBranch = computed(() => store.project?.defaultBranch ?? 'main')
// Protected branches, the default among them, only change by merging.
const onProtected = computed(() => !!currentBranch.value && store.isProtected(currentBranch.value))
// Not on a branch at all, such as after checking out a commit.
const detached = computed(() => !currentBranch.value)
const dirty = computed(() => changedFiles.value > 0)
// Local commits the project doesn't have, and the project's commits the
// workspace doesn't have, as the server counted them.
const ahead = computed(() => status.value?.ahead ?? 0)
const behind = computed(() => status.value?.behind ?? 0)
const published = computed(() => status.value?.published ?? false)
const sandboxOwned = computed(() => status.value?.sandboxOwned ?? false)
const localWork = computed(() => dirty.value || ahead.value > 0)
// Work still to be committed counts: its commit is one the project lacks.
const diverged = computed(() => published.value && localWork.value && behind.value > 0)
const unsaved = computed(() => !!shell?.unsavedFiles.value)

// Work that can't be published to the branch it's on moves to a new one:
// protected branches only change by merging, an agent's sandbox owns its
// branch, and a branch the project moved on can't be fast-forwarded.
const needsNewBranch = computed(
  () => base.value === 'current' && localWork.value && (onProtected.value || detached.value || sandboxOwned.value || diverged.value),
)
const handoffBranch = computed(() => {
  if (base.value === 'default') return defaultBranch.value
  return needsNewBranch.value ? newBranch.value.trim() : currentBranch.value
})
const needsCommit = computed(() => base.value === 'current' && dirty.value)
// A clean branch the project already has is handed off as it is.
const needsPublish = computed(
  () =>
    base.value === 'current' &&
    !store.isProtected(handoffBranch.value) &&
    (needsNewBranch.value || localWork.value || !published.value),
)
const ready = computed(() => !loading.value && (base.value === 'default' || status.value !== null || detached.value))

const plan = computed(() => {
  const steps: string[] = []
  if (needsNewBranch.value) steps.push(`Create the branch ${handoffBranch.value || '…'} from your ${currentBranch.value || 'checkout'}`)
  if (needsCommit.value) steps.push(`Commit your ${changedFiles.value} changed ${changedFiles.value === 1 ? 'file' : 'files'} to ${handoffBranch.value || '…'}`)
  if (needsPublish.value) steps.push(`Publish ${handoffBranch.value || '…'} to the project`)
  const from = handoffBranch.value === defaultBranch.value ? `the project's ${defaultBranch.value}` : handoffBranch.value || '…'
  steps.push(`Start an agent on a new task branch made from ${from}`)
  return steps
})

// Why the plan looks the way it does, when it isn't obvious.
const notes = computed(() => {
  const out: string[] = []
  if (base.value === 'default') {
    if (localWork.value) {
      out.push(`Your uncommitted or unpublished work on ${currentBranch.value || 'your checkout'} stays in your workspace; the agent starts from ${defaultBranch.value} without it.`)
    }
    return out
  }
  if (needsNewBranch.value) {
    if (onProtected.value) out.push(`${currentBranch.value} only changes by merging, so your work moves to a branch first.`)
    else if (detached.value) out.push("Your workspace isn't on a branch, so your work moves to one first.")
    else if (sandboxOwned.value) out.push(`An agent's sandbox owns ${currentBranch.value}, so your work moves to a branch of its own.`)
    else if (diverged.value) out.push(`The project's ${currentBranch.value} has ${behind.value} ${behind.value === 1 ? 'commit' : 'commits'} yours doesn't, so your work moves to a new branch rather than overwrite them.`)
  } else if (behind.value > 0) {
    out.push(`The project's ${currentBranch.value} has ${behind.value} ${behind.value === 1 ? 'commit' : 'commits'} your workspace doesn't. The agent starts from the project's copy, with them.`)
  }
  if (unsaved.value) out.push("Open files have unsaved changes. They stay in your editor and aren't handed off unless you save them first.")
  return out
})

// What the dialog says handing off does, to tell whether it has changed.
const shownPlan = computed(() => [...plan.value, ...notes.value].join('\n'))

// The git actions the plan runs in the workspace.
const gitSteps = computed<GitAction[]>(() => [
  ...(needsNewBranch.value ? ['checkout-new' as const] : []),
  ...(needsCommit.value ? ['stage' as const, 'commit' as const] : []),
])

// Why git won't do the plan's steps now, which the dialog says. Its own
// steps hold git while they run.
const gitBlocked = computed(() => {
  if (running.value) return ''
  // A commit would finish a stopped merge with whatever is staged, or
  // commit over a stopped rebase.
  const operation = git.status?.operation
  if (base.value === 'current' && operation) {
    return `${GIT_REASON_TEXT.operation_in_progress({ operation })} Or start from the project's ${defaultBranch.value}.`
  }
  // Whatever the plan publishes, an action running here may be about to
  // replace, such as a rebase, and the dialog reads the workspace again
  // once it has.
  if (base.value === 'current') {
    const why = git.whyNotPublish()
    if (why) return why
  }
  for (const action of gitSteps.value) {
    const why = git.whyNot(action)
    if (why) return why
  }
  return ''
})

const blocked = computed(() => {
  if (gitBlocked.value) return gitBlocked.value
  if (base.value === 'current' && detached.value && !localWork.value) return "Your workspace isn't on a branch. Start from the project's branch instead."
  if (needsNewBranch.value && !newBranch.value.trim()) return 'Name the branch for your work'
  if (!handoffBranch.value) return 'Pick the branch to start from'
  return ''
})

function slug(text: string): string {
  return text.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40) || 'work'
}

// The branch git is on; it reports HEAD when none is checked out.
function branchOf(s: GitStatus | null): string {
  return !s || s.branch === 'HEAD' ? '' : s.branch
}

// Reads git's status, which the store keeps, and the project's branches, and
// resolves to how the branch stands against the project's copy, or null when
// none is checked out.
async function readWorkspace(): Promise<WorkspaceBranchStatus | null> {
  await Promise.all([git.refresh(), store.refreshBranches()])
  if (!git.status || git.error) throw new Error(git.error || 'Failed to read your workspace')
  const branch = branchOf(git.status)
  return branch ? projectApi.workspaceBranchStatus(props.projectId, branch) : null
}

async function load() {
  const seq = ++loadSeq
  loading.value = true
  readError.value = ''
  status.value = null
  try {
    const res = await readWorkspace()
    if (seq === loadSeq) status.value = res
  } catch (e) {
    if (seq === loadSeq) readError.value = branchActionError(e, 'Failed to read your workspace')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

// Reads the workspace again as handing off begins, since something in a
// terminal, or another window, may have changed it since the dialog read it.
// Resolves to whether the plan is still the one shown and nothing blocks it.
// Otherwise the dialog now shows the plan as it has become, or why the
// workspace couldn't be read, and the user decides.
async function stillPlanned(): Promise<boolean> {
  const shown = shownPlan.value
  const seq = ++loadSeq
  readError.value = ''
  try {
    const res = await readWorkspace()
    if (seq === loadSeq) {
      startStatus.value = git.status
      status.value = res
      if (shownPlan.value === shown) return !blocked.value
    }
  } catch (e) {
    if (seq === loadSeq) {
      readError.value = branchActionError(e, 'Failed to read your workspace')
      return false
    }
  }
  error.value = 'Your workspace or the project has changed, and so has what handing off does. Look it over, then hand off again.'
  return false
}

async function saveFiles() {
  if (!shell || saving.value) return
  saving.value = true
  error.value = ''
  try {
    if (!(await shell.saveAllFiles())) {
      error.value = 'Some files could not be saved'
      return
    }
  } finally {
    saving.value = false
  }
  // Saved files can change what needs committing.
  await load()
}

watch(
  () => props.show,
  (visible) => {
    if (!visible) return
    title.value = props.defaultTitle
    instructions.value = 'Pick up where we left off in the conversation and finish the work.'
    model.value = props.defaultModel ?? ''
    effort.value = props.defaultEffort ?? ''
    base.value = 'current'
    commitMessage.value = `WIP: ${props.defaultTitle}`
    newBranch.value = `handoff/${slug(props.defaultTitle)}`
    step.value = ''
    error.value = ''
    void load()
  },
  { immediate: true },
)

// An action that moved HEAD has ended, and the workspace isn't as the dialog
// read it: the commits a rebase made are not those it found. The plan's own
// steps are left to the plan.
watch(
  () => git.headRun,
  (run) => {
    if (!run && props.show && !running.value) void load()
  },
)

// Runs one of the plan's git steps, throwing what stopped it. A step done
// with something to say, as a branch created whose post-checkout hook
// failed, says it in a toast, as the hand off goes on.
async function gitStep(action: GitAction, opts: GitActionOptions, words: GitWords) {
  const { read, notice } = await git.run(action, opts, words, { quiet: true, key: 'handoff' })
  if (read.outcome !== 'done') throw new Error(notice ? (notice.detail ? `${notice.text}: ${notice.detail}` : notice.text) : words.failed)
  if (notice?.tone === 'error') git.notify(notice)
}

async function handoff(withoutSync = false) {
  if (busy.value || !ready.value) return
  syncRefusal.value = null
  if (!title.value.trim()) {
    error.value = 'Title is required'
    return
  }
  if (!model.value) {
    error.value = 'Pick a model for the agent'
    return
  }
  if (blocked.value) {
    error.value = blocked.value
    return
  }
  if (needsCommit.value && !commitMessage.value.trim()) {
    error.value = 'A commit message is required'
    return
  }
  startStatus.value = git.status
  busy.value = true
  error.value = ''
  try {
    if (base.value === 'current') {
      step.value = 'Reading your workspace…'
      if (!(await stillPlanned())) return
    }
    running.value = true
    // The plan as it is now: a step that has run leaves nothing to say the
    // next is needed, as a commit does of publishing it.
    const branch = handoffBranch.value
    const create = needsNewBranch.value
    const commit = needsCommit.value
    const publish = needsPublish.value
    const message = commitMessage.value.trim()
    // Each git step runs only at HEAD as the plan was read: a new branch
    // starts there, and only the plan's own commit moves it. The agent
    // refuses one once HEAD has moved, as a commit in a terminal moves it,
    // and the dialog reads the workspace again.
    const head = startStatus.value?.head
    if (create) {
      step.value = `Creating ${branch}…`
      await gitStep('checkout-new', { branch, onBranch: startStatus.value?.branch, expectedHead: head }, { done: `Created ${branch}`, failed: "Couldn't create the branch" })
    }
    if (commit) {
      step.value = 'Committing your changes…'
      await gitStep('stage', { onBranch: branch, expectedHead: head }, { failed: "Couldn't stage your changes" })
      await gitStep('commit', { message, onBranch: branch, expectedHead: head }, { failed: "Couldn't commit your changes" })
    }
    if (publish) {
      step.value = `Publishing ${branch}…`
      const why = git.whyNotPublish()
      if (why) throw new Error(why)
      try {
        await projectApi.publishBranch(props.projectId, branch)
      } catch (e) {
        throw new Error(branchActionError(e, `Failed to publish ${branch}`))
      }
    }
    step.value = 'Starting the agent…'
    const res = await taskApi.handoff(props.projectId, {
      conversationId: props.conversationId,
      title: title.value.trim(),
      instructions: instructions.value.trim(),
      baseBranch: branch,
      model: model.value,
      effort: effort.value || undefined,
      withoutSync: withoutSync || undefined,
    })
    store.upsertTask(res.task)
    emit('created', res.task)
  } catch (e) {
    syncRefusal.value = upstreamSyncRefusal(e)
    refusedBase.value = handoffBranch.value
    if (!syncRefusal.value) error.value = e instanceof Error ? e.message : 'Failed to hand off'
    // Whatever finished stays done; going again picks up from there.
    void load()
  } finally {
    busy.value = false
    running.value = false
    step.value = ''
  }
}
</script>

<template>
  <Teleport to="body">
    <div v-if="show" class="modal-overlay" @click.self="!busy && emit('close')">
      <div class="modal">
        <div class="modal-header">
          <h2 class="modal-title">Hand off as a task</h2>
          <button class="modal-close" aria-label="Close" :disabled="busy" @click="emit('close')">&times;</button>
        </div>
        <form class="modal-body" @submit.prevent="handoff()">
          <p class="form-hint intro">
            A new task's agent picks this conversation up and finishes the work in its own sandbox, on a branch of its own, then opens a merge request for you to review. This chat stays here, and you can keep using it.
          </p>
          <div class="form-group">
            <label class="form-label" for="handoff-title">Task title</label>
            <input id="handoff-title" v-model="title" class="form-input" type="text" autocomplete="off" />
          </div>
          <div class="form-group">
            <label class="form-label" for="handoff-instructions">Instructions</label>
            <textarea id="handoff-instructions" v-model="instructions" class="form-input form-textarea" rows="3" />
            <p class="form-hint">The agent also gets the conversation so far, without tool output.</p>
          </div>
          <div class="form-group">
            <span class="form-label">Agent</span>
            <AgentModelPicker v-model:model="model" v-model:effort="effort" />
          </div>

          <div class="form-group">
            <span class="form-label">Start from</span>
            <p v-if="loading" class="form-hint">Reading your workspace…</p>
            <template v-else>
              <label class="form-check">
                <input v-model="base" type="radio" value="current" :disabled="busy" />
                <template v-if="currentBranch">Your work on <span class="mono">{{ currentBranch }}</span></template>
                <template v-else>Your work in this checkout</template>
                <span v-if="dirty" class="badge">{{ changedFiles }} uncommitted</span>
                <span v-if="ahead > 0" class="badge">{{ ahead }} unpublished {{ ahead === 1 ? 'commit' : 'commits' }}</span>
                <span v-else-if="status && !status.published && currentBranch" class="badge">not published</span>
              </label>
              <label class="form-check">
                <input v-model="base" type="radio" value="default" :disabled="busy" />
                The project's latest <span class="mono">{{ defaultBranch }}</span>
              </label>
            </template>
          </div>

          <div v-if="unsaved && base === 'current'" class="form-group unsaved">
            <p class="form-hint">Open files have unsaved changes.</p>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="saving || busy" @click="saveFiles">
              {{ saving ? 'Saving…' : 'Save them first' }}
            </button>
          </div>

          <div v-if="needsNewBranch" class="form-group">
            <label class="form-label" for="handoff-branch">New branch for your work</label>
            <input id="handoff-branch" v-model="newBranch" class="form-input form-mono" type="text" autocomplete="off" :disabled="busy" />
          </div>
          <div v-if="needsCommit" class="form-group">
            <label class="form-label" for="handoff-commit">Commit message</label>
            <input id="handoff-commit" v-model="commitMessage" class="form-input" type="text" autocomplete="off" :disabled="busy" />
            <p class="form-hint">All {{ changedFiles }} changed {{ changedFiles === 1 ? 'file is' : 'files are' }} committed, including new ones, so the agent sees them.</p>
          </div>

          <div v-if="!loading" class="plan">
            <span class="form-label">What happens</span>
            <ol class="plan-steps">
              <li v-for="item in plan" :key="item">{{ item }}</li>
            </ol>
            <p v-for="note in notes" :key="note" class="form-hint">{{ note }}</p>
            <p v-if="gitBlocked" class="form-error">{{ gitBlocked }}</p>
          </div>

          <p v-if="error" class="form-error">{{ error }}</p>
          <StartSyncRefusal
            v-if="syncRefusal"
            :refusal="syncRefusal"
            :base="refusedBase"
            :busy="busy"
            @retry="handoff()"
            @start-anyway="handoff(true)"
          />
          <p v-if="readError" class="form-error">{{ readError }}</p>
          <div class="modal-actions">
            <span v-if="step" class="step">{{ step }}</span>
            <button type="button" class="btn btn-secondary" :disabled="busy" @click="emit('close')">Cancel</button>
            <button type="submit" class="btn btn-primary" :disabled="busy || !ready || saving || !!blocked" :title="blocked || undefined">
              {{ busy ? 'Working…' : needsCommit ? 'Commit and hand off' : 'Hand off' }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </Teleport>
</template>

<style scoped src="./shared.css"></style>
<style scoped>
.modal {
  background: var(--bg-surface);
  border: 0.5px solid var(--border-default);
  border-radius: var(--radius-lg);
  width: 100%;
  max-width: 540px;
  box-shadow: var(--shadow-strong);
}

.modal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-4) var(--space-5);
  border-bottom: 0.5px solid var(--border-default);
}

.modal-title {
  font-size: var(--font-size-lg);
  letter-spacing: var(--tracking-lg);
  font-weight: 600;
}

.modal-close {
  font-size: var(--font-size-xl);
  color: var(--text-muted);
  padding: var(--space-1);
  transition: color var(--transition-fast);
}

.modal-close:hover:not(:disabled) {
  color: var(--text-primary);
}

.modal-body {
  padding: var(--space-5);
}

.intro {
  margin-top: 0;
  margin-bottom: var(--space-4);
}

.badge {
  margin-left: var(--space-1);
  padding: 0 6px;
  border: 0.5px solid var(--warning-border);
  border-radius: var(--radius-sm);
  background: var(--warning-bg);
  color: var(--accent-amber);
  font-size: var(--font-size-2xs);
}

.unsaved {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.unsaved .form-hint {
  margin: 0;
}

.plan {
  margin-bottom: var(--space-3);
  padding: var(--space-3);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  background: var(--bg-neutral);
}

.plan-steps {
  margin: var(--space-1) 0 0;
  padding-left: var(--space-5);
  font-size: var(--font-size-sm);
  line-height: 1.6;
  color: var(--text-secondary);
}

.modal-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding-top: var(--space-2);
}

.step {
  margin-right: auto;
  font-size: var(--font-size-xs);
  color: var(--text-muted);
}
</style>
