<script setup lang="ts">
import DocLink from '@/components/DocLink.vue'
import { ref, onMounted } from 'vue'
import { settingsApi } from '@/api/settings'
import { useToastStore } from '@/stores/toasts'

// The key of the toast that says what generating or copying the key did.
const TOAST_KEY = 'settings-ssh-key'

const toasts = useToastStore()

const loading = ref(true)
const publicKey = ref('')
const loadError = ref('')
const submitting = ref(false)
const showRegenerateConfirm = ref(false)
const copied = ref(false)

onMounted(async () => {
  try {
    publicKey.value = (await settingsApi.getSSHKey()).publicKey
  } catch {
    loadError.value = 'Failed to load SSH key'
  } finally {
    loading.value = false
  }
})

async function generate() {
  toasts.dismissKey(TOAST_KEY)
  submitting.value = true
  try {
    const regenerating = showRegenerateConfirm.value
    publicKey.value = (await settingsApi.generateSSHKey()).publicKey
    toasts.show({ tone: 'success', text: regenerating ? 'SSH key regenerated' : 'SSH key generated', key: TOAST_KEY })
    showRegenerateConfirm.value = false
  } catch (e) {
    const reason = e instanceof Error && e.message ? e.message : 'the server did not answer'
    toasts.show({ tone: 'error', text: `Couldn't generate the SSH key: ${reason}`, key: TOAST_KEY })
  } finally {
    submitting.value = false
  }
}

async function copy() {
  try {
    await navigator.clipboard.writeText(publicKey.value)
    copied.value = true
    setTimeout(() => {
      copied.value = false
    }, 2000)
  } catch {
    toasts.show({ tone: 'error', text: 'Failed to copy to clipboard', key: TOAST_KEY })
  }
}

function openRegenerateConfirm() {
  toasts.dismissKey(TOAST_KEY)
  showRegenerateConfirm.value = true
}
</script>

<template>
  <section class="card">
    <div class="card-header">
      <h3 class="card-name">SSH key<DocLink topic="sshKey" label="Your SSH key" /></h3>
      <template v-if="!loading">
        <span v-if="publicKey" class="badge success"><span class="badge-dot"></span>Configured</span>
        <span v-else class="badge"><span class="badge-dot"></span>Not generated</span>
      </template>
    </div>
    <p class="card-desc">
      The key devpad uses to reach Git hosting services (GitHub, GitLab, Bitbucket) for you. Add the public key below to
      your Git provider's SSH key settings.
    </p>

    <div v-if="loadError" class="alert alert-error">{{ loadError }}</div>

    <div v-if="loading" class="loading-state">Loading SSH key...</div>

    <div v-else-if="showRegenerateConfirm" class="confirm-box">
      <p class="confirm-text">
        Regenerating your SSH key will invalidate the current key. You will need to update your public key in any Git
        hosting services where it is configured. Existing workspaces will receive the new key on their next start.
      </p>
      <div class="card-actions">
        <div class="card-buttons">
          <button class="btn-secondary" @click="showRegenerateConfirm = false">Cancel</button>
          <button class="btn-danger" :disabled="submitting" @click="generate">
            {{ submitting ? 'Regenerating...' : 'Regenerate SSH key' }}
          </button>
        </div>
      </div>
    </div>

    <template v-else-if="publicKey">
      <code class="mono-value ssh-key">{{ publicKey }}</code>
      <div class="card-actions">
        <div class="card-buttons">
          <button class="btn-danger-outline" @click="openRegenerateConfirm">Regenerate</button>
          <button class="btn-primary" @click="copy">{{ copied ? 'Copied!' : 'Copy public key' }}</button>
        </div>
      </div>
    </template>

    <div v-else class="card-actions">
      <div class="card-buttons">
        <button class="btn-primary" :disabled="submitting" @click="generate">
          {{ submitting ? 'Generating...' : 'Generate SSH key' }}
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped src="./settings.css"></style>

<style scoped>
.ssh-key {
  margin-bottom: var(--space-4);
  font-size: var(--font-size-xs);
}
</style>
