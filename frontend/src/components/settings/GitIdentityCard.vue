<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import DocLink from '@/components/DocLink.vue'
import { settingsApi, type GitIdentity, type SavedGitIdentity } from '@/api/settings'
import { useToastStore } from '@/stores/toasts'

// The key of the toast that says the identity was saved, and where.
const TOAST_KEY = 'settings-git-identity'

const toasts = useToastStore()

const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
// Why the identity couldn't be saved, beside Save. That it was, and where,
// is said in a toast.
const error = ref('')
const saved = ref<GitIdentity | null>(null)
const name = ref('')
const email = ref('')

// The first save counts even with nothing typed: it is what applies the
// account's name and email to repos devpad has so far left alone.
const canSave = computed(
  () =>
    !!saved.value &&
    (!saved.value.saved || name.value.trim() !== saved.value.name || email.value.trim() !== saved.value.email),
)

function show(identity: GitIdentity) {
  saved.value = identity
  name.value = identity.name
  email.value = identity.email
}

onMounted(async () => {
  try {
    show(await settingsApi.getGitIdentity())
  } catch {
    loadError.value = 'Failed to load your Git identity'
  } finally {
    loading.value = false
  }
})

function savedMessage(result: SavedGitIdentity): string {
  if (result.syncIncomplete) {
    return "Saved, but some running workspaces couldn't be reached. They'll update when they next start."
  }
  const n = result.workspacesUpdated
  if (n === 0) return 'Saved. Your workspaces will use it when they next start.'
  const running = n === 1 ? '1 running workspace' : `${n} running workspaces`
  return `Saved and applied to ${running}. Stopped ones update when they next start.`
}

async function save() {
  error.value = ''
  toasts.dismissKey(TOAST_KEY)
  saving.value = true
  try {
    const result = await settingsApi.saveGitIdentity(name.value, email.value)
    show(result)
    toasts.show({ tone: 'success', text: savedMessage(result), key: TOAST_KEY })
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Failed to save your Git identity'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="card">
    <div class="card-header">
      <h3 class="card-name">Identity<DocLink topic="gitIdentity" label="Your Git identity" /></h3>
    </div>
    <p class="card-desc">
      The name and email on your commits, your agents' commits and your merges. Anything pushed upstream shows them.
      Saving replaces any identity set by hand in your project workspaces and sandboxes, and they get it again each time
      they start.
    </p>

    <div v-if="loadError" class="alert alert-error">{{ loadError }}</div>

    <div v-if="loading" class="loading-state">Loading Git identity...</div>

    <form v-else-if="saved" @submit.prevent="save">
      <div class="card-fields">
        <div class="form-field">
          <label for="git-name">Name</label>
          <input id="git-name" v-model="name" type="text" autocomplete="name" :placeholder="saved.accountName" />
          <p class="field-hint">Leave empty to use your username.</p>
        </div>
        <div class="form-field">
          <label for="git-email">Email</label>
          <input
            id="git-email"
            v-model="email"
            type="text"
            inputmode="email"
            autocomplete="email"
            spellcheck="false"
            :placeholder="saved.accountEmail"
          />
          <p class="field-hint">Leave empty to use your account email.</p>
        </div>
      </div>
      <div class="card-actions">
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="card-buttons">
          <button type="submit" class="btn-primary" :disabled="saving || !canSave">
            {{ saving ? 'Saving...' : 'Save' }}
          </button>
        </div>
      </div>
    </form>
  </section>
</template>

<style scoped src="./settings.css"></style>
