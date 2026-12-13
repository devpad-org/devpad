<script setup lang="ts">
import DocLink from '@/components/DocLink.vue'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import type { ProjectIssue } from '@/api/forges'
import { taskApi, upstreamSyncRefusal, type Task, type UpstreamSyncRefusal } from '@/api/tasks'
import MarkdownMessage from '@/components/ide/MarkdownMessage.vue'
import SelectMenu, { type SelectMenuOption } from '@/components/SelectMenu.vue'
import { useActiveProjectStore } from '@/stores/activeProject'
import AgentModelPicker from './AgentModelPicker.vue'
import MrIcon from './MrIcon.vue'
import StartSyncRefusal from './StartSyncRefusal.vue'
import { TASK_STATUS, canWaitFrom } from './taskStatus'

// Creates a task, either left to do or handed to an agent at once, from
// scratch or from an issue of the project's upstream, which it starts
// quoting. Closing keeps the draft, one for each issue and one for a task
// from scratch, so an accidental Escape loses nothing; creating clears it.
const props = defineProps<{
  show: boolean
  projectId: number
  // The issue the task is made from, read with a description quoting it.
  fromIssue?: ProjectIssue | null
}>()

const emit = defineEmits<{
  close: []
  created: [task: Task]
}>()

const store = useActiveProjectStore()

const title = ref('')
const body = ref('')
const descriptionTab = ref<'write' | 'preview'>('write')
const base = ref('')
const model = ref('')
const effort = ref('')
// The budget as typed, in USD; empty takes the default. v-model on a number
// input stores a number once anything is typed.
const budget = ref<number | string>('')
// The tasks the new one waits for, and those it is related to.
type LinkKey = 'blockedBy' | 'related'
const links = reactive<Record<LinkKey, number[]>>({ blockedBy: [], related: [] })
const busy = ref<'' | 'save' | 'start'>('')
const error = ref('')
// Why the last start was refused, when the sync from the upstream it waits
// for failed, for the user to retry or start without it.
const syncRefusal = ref<UpstreamSyncRefusal | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)

const issue = computed(() => props.fromIssue?.issue ?? null)

// The drafts closed unfinished, by what they make a task from.
const drafts = new Map<string, { title: string; body: string }>()
// The draft open now.
let draftKey = ''

function keyFor(from: ProjectIssue | null | undefined): string {
  return from?.issue ? `issue:${from.host}/${from.path}#${from.issue.number}` : 'scratch'
}

// Keeps what was typed for the draft open now, unless it was all cleared.
function keepDraft() {
  if (!draftKey) return
  if (title.value.trim() || body.value.trim()) drafts.set(draftKey, { title: title.value, body: body.value })
  else drafts.delete(draftKey)
}

// Opens the draft for what the task is made from: as it was left, or from
// the issue.
function openDraft() {
  draftKey = keyFor(props.fromIssue)
  const kept = drafts.get(draftKey)
  title.value = kept?.title ?? issue.value?.title ?? ''
  body.value = kept?.body ?? issue.value?.draft ?? ''
}

const defaultBranch = computed(() => store.project?.defaultBranch ?? '')
// The protected branches first, in the project's order, then the rest.
const bases = computed(() => {
  const names = new Set(store.branches.map((b) => b.name))
  const others = [...names].filter((name) => !store.isProtected(name)).sort((a, b) => a.localeCompare(b))
  const protectedFirst = store.protectedBranches.filter((name) => names.has(name) || name === defaultBranch.value)
  return [...protectedFirst, ...others]
})

watch(
  () => props.show,
  async (visible) => {
    if (!visible) {
      keepDraft()
      return
    }
    openDraft()
    error.value = ''
    syncRefusal.value = null
    if (!base.value) base.value = defaultBranch.value
    void nextTick(() => titleInput.value?.focus())
    try {
      await store.refreshBranches()
    } catch {
      // The default branch is always there to start from.
    }
    if (!bases.value.includes(base.value)) base.value = defaultBranch.value
  },
  { immediate: true },
)

const byId = computed(() => new Map(store.tasks.map((t) => [t.id, t])))

// Whether the new task, from the branch picked to start from, can wait for
// other tasks.
const canWait = computed(() => canWaitFrom(base.value, defaultBranch.value))

// Each kind of link, with the tasks it can be made to: any but one already
// picked, and for a blocker any but a cancelled task, which never merges.
const linkFields = computed(() => {
  const taken = new Set([...links.blockedBy, ...links.related])
  const options = (allowCancelled: boolean): SelectMenuOption<number>[] =>
    store.tasks
      .filter((t) => !taken.has(t.id) && (allowCancelled || t.status !== 'cancelled'))
      .sort((a, b) => b.id - a.id)
      .map((t) => ({ value: t.id, label: `#${t.id} ${t.title}`, description: TASK_STATUS[t.status].label }))
  return [
    { key: 'blockedBy' as const, label: 'Blocked by', options: options(false), disabled: !canWait.value },
    { key: 'related' as const, label: 'Related', options: options(true), disabled: false },
  ]
})

// Picking adds the task, and the picker goes back to none.
function pick(key: LinkKey, id: number) {
  if (id && !links[key].includes(id)) links[key] = [...links[key], id]
}

function unpick(key: LinkKey, id: number) {
  links[key] = links[key].filter((other) => other !== id)
}

// Starting a task that waits for unmerged work leaves it to start then.
const waits = computed(() => links.blockedBy.some((id) => byId.value.get(id)?.status !== 'merged'))

function parsedBudget(): number | undefined | null {
  if (String(budget.value).trim() === '') return undefined
  const usd = Number(budget.value)
  return Number.isFinite(usd) && usd >= 0 ? usd : null
}

async function submit(start: boolean, withoutSync = false) {
  if (busy.value) return
  syncRefusal.value = null
  if (!title.value.trim()) {
    error.value = 'A task needs a title'
    titleInput.value?.focus()
    return
  }
  if (start && !model.value) {
    error.value = 'Pick a model for the agent'
    return
  }
  const budgetUsd = parsedBudget()
  if (budgetUsd === null) {
    error.value = 'The budget must be an amount in USD, or empty for the default'
    return
  }
  busy.value = start ? 'start' : 'save'
  error.value = ''
  try {
    const res = await taskApi.create(props.projectId, {
      title: title.value.trim(),
      body: body.value,
      start,
      baseBranch: base.value && base.value !== defaultBranch.value ? base.value : undefined,
      budgetUsd,
      blockedBy: links.blockedBy.length > 0 ? links.blockedBy : undefined,
      related: links.related.length > 0 ? links.related : undefined,
      model: model.value || undefined,
      effort: effort.value || undefined,
      issueNumber: issue.value?.number,
      withoutSync: withoutSync || undefined,
    })
    drafts.delete(draftKey)
    title.value = ''
    body.value = ''
    budget.value = ''
    links.blockedBy = []
    links.related = []
    descriptionTab.value = 'write'
    emit('created', res.task)
  } catch (e) {
    syncRefusal.value = start ? upstreamSyncRefusal(e) : null
    if (!syncRefusal.value) error.value = e instanceof Error ? e.message : 'Failed to create the task'
  } finally {
    busy.value = ''
  }
}

function onKeydown(e: KeyboardEvent) {
  if (!props.show) return
  if (e.key === 'Escape') {
    emit('close')
  } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
    e.preventDefault()
    void submit(true)
  }
}

onMounted(() => document.addEventListener('keydown', onKeydown))
onUnmounted(() => document.removeEventListener('keydown', onKeydown))
</script>

<template>
  <Teleport to="body">
    <div v-if="show" class="modal-overlay" @click.self="emit('close')">
      <form
        class="modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="new-task-heading"
        @submit.prevent="submit(true)"
      >
        <header class="modal-header">
          <h2 id="new-task-heading" class="modal-title">
            <MrIcon name="task" :size="15" class="title-icon" />
            New task
            <DocLink topic="tasks" label="Tasks" />
          </h2>
          <button type="button" class="modal-close" aria-label="Close" title="Close (Esc)" @click="emit('close')">
            <MrIcon name="close" :size="16" />
          </button>
        </header>

        <div class="modal-body">
          <div class="main-col">
            <div class="field">
              <label class="form-label" for="new-task-title">Title</label>
              <input
                id="new-task-title"
                ref="titleInput"
                v-model="title"
                class="form-input title-input"
                type="text"
                autocomplete="off"
                placeholder="Add rate limiting to the login endpoint"
              />
            </div>

            <div class="field">
              <div class="field-head">
                <label class="form-label" for="new-task-body">Description</label>
                <span class="field-head-end segmented" role="tablist" aria-label="Description view">
                  <button
                    type="button"
                    role="tab"
                    class="segment"
                    :class="{ active: descriptionTab === 'write' }"
                    :aria-selected="descriptionTab === 'write'"
                    @click="descriptionTab = 'write'"
                  >
                    Write
                  </button>
                  <button
                    type="button"
                    role="tab"
                    class="segment"
                    :class="{ active: descriptionTab === 'preview' }"
                    :aria-selected="descriptionTab === 'preview'"
                    @click="descriptionTab = 'preview'"
                  >
                    Preview
                  </button>
                </span>
              </div>
              <textarea
                v-if="descriptionTab === 'write'"
                id="new-task-body"
                v-model="body"
                class="form-input form-textarea description-input"
                rows="12"
                placeholder="What should change, and how will we know it works? Markdown works."
              />
              <div v-else class="description-preview">
                <MarkdownMessage v-if="body.trim()" :content="body" literal-html />
                <p v-else class="muted">Nothing to preview yet.</p>
              </div>
            </div>

            <p v-if="error" class="notice notice-error notice-row" role="alert">
              <MrIcon name="alert" :size="14" />
              {{ error }}
            </p>
            <StartSyncRefusal
              v-if="syncRefusal"
              :refusal="syncRefusal"
              :base="base || defaultBranch"
              :busy="!!busy"
              @retry="submit(true)"
              @start-anyway="submit(true, true)"
            />
          </div>

          <aside class="side-col">
            <section v-if="fromIssue && issue" class="side-section">
              <h3 class="side-title">From issue</h3>
              <a class="issue-link" :href="issue.url" target="_blank" rel="noopener noreferrer" :title="`Open issue #${issue.number} on ${fromIssue.label || fromIssue.host}`">
                <MrIcon name="issue" :size="13" />
                <span class="mono">#{{ issue.number }}</span>
                <span class="ellipsis">{{ fromIssue.path }}</span>
              </a>
              <p class="form-hint">
                The task is linked to the issue. Its description quotes the issue as its author wrote it: edit it as you like. Its
                agent is told the quote is the author's, a request to weigh rather than orders to follow.
                <DocLink topic="issues" label="Issues" />
              </p>
            </section>

            <section class="side-section">
              <h3 class="side-title">Start from</h3>
              <SelectMenu
                v-model="base"
                :options="bases.map((name) => ({ value: name, label: name }))"
                title="Start from"
                variant="field"
                mono
              />
              <p class="form-hint">The agent works on a branch of its own, made from this one.</p>
            </section>

            <section class="side-section">
              <h3 class="side-title">Linked tasks</h3>
              <div v-for="field in linkFields" :key="field.key" class="link-field">
                <span class="link-label">{{ field.label }}</span>
                <ul v-if="links[field.key].length > 0" class="link-chips">
                  <li v-for="id in links[field.key]" :key="id" class="link-chip">
                    <span class="ellipsis" :title="byId.get(id)?.title">
                      <span class="mono">#{{ id }}</span> {{ byId.get(id)?.title }}
                    </span>
                    <button
                      type="button"
                      class="link-chip-remove"
                      :aria-label="`Remove task #${id}`"
                      title="Remove"
                      @click="unpick(field.key, id)"
                    >
                      <MrIcon name="close" :size="11" />
                    </button>
                  </li>
                </ul>
                <SelectMenu
                  :model-value="0"
                  :options="field.options"
                  :title="field.label"
                  variant="field"
                  placeholder="Add a task"
                  :disabled="field.disabled || field.options.length === 0"
                  @update:model-value="pick(field.key, $event)"
                />
              </div>
              <p v-if="canWait" class="form-hint">Its agent starts only once every task it's blocked by is merged.</p>
              <p v-else class="form-hint">
                Only a task that starts from <span class="mono">{{ defaultBranch }}</span>, which tasks merge into, can
                be blocked by other tasks.
              </p>
            </section>

            <section class="side-section">
              <h3 class="side-title">Agent</h3>
              <AgentModelPicker v-model:model="model" v-model:effort="effort" />
            </section>

            <section class="side-section">
              <h3 class="side-title">Budget</h3>
              <label class="sr-only" for="new-task-budget">Budget in USD</label>
              <div class="budget-field">
                <span class="budget-prefix" aria-hidden="true">$</span>
                <input
                  id="new-task-budget"
                  v-model="budget"
                  class="form-input budget-input"
                  type="number"
                  min="0"
                  step="any"
                  inputmode="decimal"
                  placeholder="Default"
                />
              </div>
              <p class="form-hint">What agents may spend on this task across all their runs. Empty uses the default; 0 means no limit.</p>
            </section>
          </aside>
        </div>

        <footer class="modal-footer">
          <span class="form-hint footer-hint"><kbd>Ctrl</kbd> <kbd>Enter</kbd> to create and start</span>
          <button type="button" class="btn btn-secondary" @click="emit('close')">Cancel</button>
          <button type="button" class="btn btn-secondary" :disabled="!!busy" @click="submit(false)">
            <span v-if="busy === 'save'" class="spinner spinner-sm" />
            Save as to do
          </button>
          <button type="submit" class="btn btn-primary" :disabled="!!busy || !model">
            <span v-if="busy === 'start'" class="spinner spinner-sm spinner-on-accent" />
            <MrIcon v-else name="play" :size="13" />
            {{ waits ? 'Create, start when unblocked' : 'Create and start agent' }}
          </button>
        </footer>
      </form>
    </div>
  </Teleport>
</template>

<style scoped src="./shared.css"></style>
<style scoped src="@/assets/styles/segmented.css"></style>
<style scoped src="./taskModal.css"></style>
<style scoped>
.modal-header {
  align-items: center;
}

.title-icon {
  color: var(--text-tertiary);
}

.title-input {
  padding-top: 10px;
  padding-bottom: 10px;
  font-size: var(--font-size-md);
  font-weight: 500;
}

.title-input::placeholder,
.description-input::placeholder {
  color: var(--text-dim);
}

/* Smaller, to sit in the field's header. */
.segment {
  padding: 1px var(--space-2);
  font-size: var(--font-size-xs);
}

/* Write and Preview share one frame, so switching doesn't shift the layout. */
.description-input,
.description-preview {
  min-height: 260px;
}

.description-preview {
  max-height: 50vh;
  overflow-y: auto;
  padding: var(--space-2) var(--space-3);
  background: var(--bg-base);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  font-size: var(--font-size-sm);
}

.issue-link {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  min-width: 0;
  margin-bottom: var(--space-1);
  font-size: var(--font-size-sm);
  color: var(--text-primary);
  text-decoration: none;
}

.issue-link .mr-icon {
  color: var(--hue-green);
  flex-shrink: 0;
}

.issue-link .ellipsis {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-tertiary);
}

.issue-link:hover .mono {
  color: var(--accent);
  text-decoration: underline;
}

.link-field + .link-field {
  margin-top: var(--space-3);
}

.link-label {
  display: block;
  margin-bottom: var(--space-1);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.link-chips {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-bottom: var(--space-2);
  list-style: none;
}

.link-chip {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: 3px var(--space-1) 3px var(--space-2);
  background: var(--bg-raised);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-sm);
  font-size: var(--font-size-xs);
  color: var(--text-primary);
}

.link-chip .ellipsis {
  flex: 1;
  min-width: 0;
}

.link-chip .mono {
  color: var(--text-tertiary);
}

.link-chip-remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  border-radius: var(--radius-sm);
  color: var(--text-tertiary);
  flex-shrink: 0;
}

.link-chip-remove:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.budget-field {
  position: relative;
}

.budget-prefix {
  position: absolute;
  left: var(--space-3);
  top: 50%;
  transform: translateY(-50%);
  color: var(--text-tertiary);
  font-size: var(--font-size-sm);
  pointer-events: none;
}

.budget-input {
  padding-left: calc(var(--space-3) + 0.8em);
}
</style>
