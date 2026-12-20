<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import DocLink from '@/components/DocLink.vue'
import {
  fixedInSettings,
  forgesApi,
  reachProblem,
  type ForgeIssue,
  type ProjectIssue,
  type ProjectIssues,
} from '@/api/forges'
import type { Task } from '@/api/tasks'
import { useActiveProjectStore } from '@/stores/activeProject'
import { useToastStore } from '@/stores/toasts'
import { fullTime, timeAgo } from '@/utils/time'
import MrIcon from './MrIcon.vue'

// The open issues of the project's upstream, beside its tasks. Devpad's
// server reads them with your token for the forge. Everything an issue says
// was written on the forge by anyone at all, so it shows only as text here;
// "Make task" reads the issue and hands it to the new task form.
const props = defineProps<{
  // The list is on screen. It loads when first shown, and again when the
  // project or its upstream changes.
  active: boolean
}>()

const emit = defineEmits<{
  'make-task': [issue: ProjectIssue]
}>()

const store = useActiveProjectStore()
const toasts = useToastStore()

const search = ref('')
const label = ref('')
const forge = ref<ProjectIssues | null>(null)
const issues = ref<ForgeIssue[]>([])
const loading = ref(false)
// Why the server couldn't be asked. How the forge answered is in forge.
const error = ref('')
// The issue being read to make a task from.
const reading = ref<number | null>(null)
// Bumped for each load, so a slow response can't overwrite a newer one.
let seq = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined
// The project and upstream the list was loaded for.
let loadedFor = ''

const forgeName = computed(() => forge.value?.label || forge.value?.host || 'the forge')
const problem = computed(() => (forge.value ? reachProblem(forge.value) : ''))
const filtered = computed(() => !!search.value.trim() || !!label.value)

// The project's tasks made from each issue listed, by issue number. A task
// keeps the repository it was made in, so one from before the upstream
// changed isn't counted here.
const tasksByIssue = computed(() => {
  const out = new Map<number, Task[]>()
  const host = forge.value?.host
  const path = forge.value?.path?.toLowerCase()
  if (!host || !path) return out
  for (const t of store.tasks) {
    if (!t.issue || t.issue.host !== host || t.issue.repo.toLowerCase() !== path) continue
    out.set(t.issue.number, [...(out.get(t.issue.number) ?? []), t])
  }
  return out
})

async function load(next = false) {
  const id = store.projectId
  if (id === null) return
  const want = next ? forge.value?.next : 1
  if (!want) return
  const mine = ++seq
  loading.value = true
  error.value = ''
  try {
    const res = await forgesApi.projectIssues(id, { search: search.value.trim(), label: label.value, page: want })
    if (mine !== seq) return
    forge.value = res.forge
    if (next) {
      // An issue opened since the last page moves the rest down one.
      const seen = new Set(issues.value.map((i) => i.number))
      issues.value = [...issues.value, ...res.forge.issues.filter((i) => !seen.has(i.number))]
    } else {
      issues.value = res.forge.issues
    }
  } catch (e) {
    if (mine !== seq) return
    if (!next) {
      forge.value = null
      issues.value = []
    }
    error.value = e instanceof Error && e.message ? e.message : 'Failed to read the issues'
  } finally {
    if (mine === seq) loading.value = false
  }
}

const scope = computed(() => `${store.projectId}:${store.project?.upstreamUrl ?? ''}`)

watch(
  [() => props.active, scope],
  ([active]) => {
    if (!active || loadedFor === scope.value) return
    loadedFor = scope.value
    forge.value = null
    issues.value = []
    void load()
  },
  { immediate: true },
)

watch(search, () => {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => void load(), 350)
})

watch(label, () => {
  clearTimeout(searchTimer)
  void load()
})

onUnmounted(() => clearTimeout(searchTimer))

// Reads the issue, with a description quoting it, for the new task form.
async function makeTask(issue: ForgeIssue) {
  const id = store.projectId
  if (id === null || reading.value !== null) return
  reading.value = issue.number
  try {
    const res = await forgesApi.projectIssue(id, issue.number)
    if (res.forge.status !== 'ok' || !res.forge.issue) {
      toasts.show({ tone: 'error', text: `Couldn't read issue #${issue.number}: ${reachProblem(res.forge)}`, key: 'issue-task' })
      return
    }
    emit('make-task', res.forge)
  } catch (e) {
    const message = e instanceof Error && e.message ? e.message : 'the request failed'
    toasts.show({ tone: 'error', text: `Couldn't read issue #${issue.number}: ${message}`, key: 'issue-task' })
  } finally {
    reading.value = null
  }
}

function openTask(id: number) {
  store.selectedTaskId = id
}
</script>

<template>
  <div class="issue-pane">
    <div class="list-toolbar">
      <div class="issue-scope">
        <span v-if="label" class="label-filter">
          Labelled <span class="label-name">{{ label }}</span>
          <button type="button" class="label-clear" aria-label="Show every label" title="Show every label" @click="label = ''">
            <MrIcon name="close" :size="11" />
          </button>
        </span>
        <span v-else-if="forge?.path" class="scope-text">
          Open issues of <span class="mono">{{ forge.path }}</span> on {{ forgeName }}
        </span>
        <DocLink topic="issues" label="Issues" />
        <button type="button" class="refresh" :disabled="loading" title="Read the issues again" aria-label="Read the issues again" @click="load()">
          <MrIcon name="retry" :size="12" />
        </button>
      </div>
      <label class="search">
        <MrIcon name="search" :size="13" />
        <span class="sr-only">Search issues</span>
        <input v-model="search" type="search" placeholder="Search issues" autocomplete="off" />
      </label>
    </div>

    <div class="list-scroll">
      <p v-if="loading && issues.length === 0 && !problem" class="list-empty">Reading issues…</p>
      <div v-else-if="problem" class="list-empty list-empty-first">
        <p>{{ problem }}</p>
        <RouterLink v-if="forge && fixedInSettings(forge)" class="btn btn-secondary btn-sm" :to="{ name: 'settings-forges' }">
          Settings &gt; Forges
        </RouterLink>
      </div>
      <div v-else-if="error && issues.length === 0" class="list-empty list-empty-first">
        <p class="list-error">{{ error }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="load()">Try again</button>
      </div>
      <table v-else-if="issues.length > 0" class="list-table">
        <thead>
          <tr>
            <th class="col-issue">Issue</th>
            <th class="col-task">Task</th>
            <th class="col-comments">Comments</th>
            <th class="col-updated">Opened</th>
            <th class="col-action"><span class="sr-only">Make a task</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="issue in issues" :key="issue.number" class="list-row issue-row">
            <td class="col-issue">
              <a
                class="row-title issue-title"
                :href="issue.url"
                target="_blank"
                rel="noopener noreferrer"
                :title="`Open issue #${issue.number} on ${forgeName}`"
              >{{ issue.title }}</a>
              <div class="row-sub">
                <span class="mono">#{{ issue.number }}</span>
                <span v-if="issue.author" class="ellipsis">by {{ issue.author }}</span>
                <span v-if="issue.confidential" class="issue-tag">confidential</span>
                <button
                  v-for="name in issue.labels"
                  :key="name"
                  type="button"
                  class="label-chip"
                  :class="{ active: name === label }"
                  :title="`Show only issues labelled ${name}`"
                  @click="label = name"
                >{{ name }}</button>
              </div>
            </td>
            <td class="col-task">
              <template v-if="tasksByIssue.get(issue.number)">
                <button
                  v-for="t in tasksByIssue.get(issue.number)"
                  :key="t.id"
                  type="button"
                  class="task-chip"
                  :title="`Open task #${t.id}: ${t.title}`"
                  @click="openTask(t.id)"
                >
                  <MrIcon name="task" :size="11" />
                  #{{ t.id }}
                </button>
              </template>
              <span v-else class="none">&mdash;</span>
            </td>
            <td class="col-comments">
              <span v-if="issue.comments > 0" class="comments" :title="`${issue.comments} ${issue.comments === 1 ? 'comment' : 'comments'}`">
                <MrIcon name="comment" :size="12" />
                {{ issue.comments }}
              </span>
            </td>
            <td class="col-updated">
              <span :title="`Opened ${fullTime(issue.createdAt)}\nUpdated ${fullTime(issue.updatedAt)}`">{{ timeAgo(issue.createdAt) }}</span>
            </td>
            <td class="col-action">
              <button
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="reading !== null"
                :title="tasksByIssue.get(issue.number) ? 'Make another task from this issue' : 'Make a task from this issue'"
                @click="makeTask(issue)"
              >
                {{ reading === issue.number ? 'Reading…' : 'Make task' }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-else-if="forge?.status === 'ok' && forge.next" class="list-empty">No open issues among those read so far.</p>
      <p v-else-if="forge?.status === 'ok'" class="list-empty">{{ filtered ? 'No open issues match.' : 'No open issues.' }}</p>

      <p v-if="error && issues.length > 0" class="list-empty list-error">{{ error }}</p>
      <div v-if="forge?.status === 'ok' && forge.next" class="list-more">
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="load(true)">
          {{ loading ? 'Reading…' : 'Show more' }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped src="./shared.css"></style>
<style scoped src="./listTable.css"></style>
<style scoped>
.issue-pane {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
}

.issue-scope {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.scope-text {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.label-filter {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  white-space: nowrap;
}

.label-name {
  padding: 0 6px;
  border-radius: var(--radius-sm);
  background: var(--accent-glow);
  border: 0.5px solid var(--accent-border);
  color: var(--text-primary);
}

.label-clear,
.refresh {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  border-radius: var(--radius-sm);
  color: var(--text-tertiary);
  flex-shrink: 0;
}

.label-clear:hover,
.refresh:hover:not(:disabled) {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.refresh:disabled {
  opacity: 0.45;
  cursor: default;
}

.issue-row {
  cursor: default;
}

.issue-title {
  text-decoration: none;
}

.issue-title:hover {
  color: var(--accent);
  text-decoration: underline;
}

.issue-tag,
.label-chip {
  padding: 0 6px;
  border-radius: var(--radius-sm);
  background: var(--bg-neutral);
  border: 0.5px solid var(--border-subtle);
  color: var(--text-secondary);
  font-size: var(--font-size-2xs);
  line-height: 16px;
  white-space: nowrap;
}

.issue-tag {
  color: var(--warning);
}

.label-chip:hover,
.label-chip.active {
  color: var(--text-primary);
  border-color: var(--accent-border);
}

.task-chip {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  margin-right: 4px;
  padding: 1px var(--space-2);
  border-radius: var(--radius-sm);
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  color: var(--accent);
  background: var(--accent-glow);
  border: 0.5px solid var(--accent-border);
}

.task-chip:hover {
  border-color: var(--accent);
}

.comments {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-variant-numeric: tabular-nums;
}

.col-task {
  width: 120px;
}

.col-comments {
  width: 96px;
}

.col-action {
  width: 112px;
  text-align: right;
}

.list-error {
  color: var(--error);
}

.list-more {
  display: flex;
  justify-content: center;
  padding: var(--space-3);
}

@container (max-width: 720px) {
  .col-comments {
    display: none;
  }

  .scope-text {
    display: none;
  }
}

/* A phone, or a narrow pane: each issue's title over its task and button. */
@container (max-width: 540px) {
  .list-row {
    grid-template-columns: minmax(0, 1fr) auto;
    grid-template-areas:
      'issue issue'
      'task action';
  }

  .list-table td.col-issue {
    grid-area: issue;
  }

  .list-table td.col-task {
    grid-area: task;
  }

  .list-table td.col-action {
    grid-area: action;
  }

  .list-table td.col-comments {
    display: none;
  }
}
</style>
