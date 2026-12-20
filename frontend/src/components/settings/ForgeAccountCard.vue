<script setup lang="ts">
import { computed, ref } from 'vue'
import { ApiError } from '@/api/client'
import { forgesApi, type ForgeAccount } from '@/api/forges'
import { useToastStore } from '@/stores/toasts'
import { fullTime, timeAgo } from '@/utils/time'

// One forge host and the user's account on it: the token is entered here,
// checked with the forge as it is saved, and never shown again.
const props = defineProps<{ account: ForgeAccount }>()
const emit = defineEmits<{ update: [account: ForgeAccount] }>()

const toasts = useToastStore()

// A token expiring within this many days is pointed out.
const EXPIRY_WARNING_DAYS = 14
const DAY_MS = 24 * 60 * 60 * 1000

const token = ref('')
// Why the token couldn't be saved, beside Save. What checking or removing
// it did is said in a toast.
const saveError = ref('')
const busy = ref<'' | 'save' | 'check' | 'remove'>('')

const toastKey = computed(() => `settings-forge-${props.account.host}`)
const inputId = computed(() => `forge-token-${props.account.host}`)
const hasToken = computed(() => props.account.connected || !!props.account.tokenUnreadable)

// Where to make a token, with what devpad will need of it filled in.
const tokenHelp = computed(() => {
  const host = props.account.host
  if (props.account.kind === 'github') {
    return {
      url: `https://${host}/settings/tokens/new?scopes=public_repo&description=devpad`,
      text: 'a classic personal access token with the public_repo scope, or repo to reach private repositories',
    }
  }
  return {
    url: `https://${host}/-/user_settings/personal_access_tokens?name=devpad&scopes=api`,
    text: 'a personal access token with the api scope',
  }
})

const expiry = computed(() => {
  const at = props.account.expiresAt
  if (!at) return null
  const days = Math.ceil((new Date(at).getTime() - Date.now()) / DAY_MS)
  const date = new Date(at).toLocaleDateString(undefined, { dateStyle: 'medium' })
  if (days <= 0) return { text: `Expired ${date}`, warning: `This token expired on ${date}. Make a new one and save it below.` }
  if (days <= EXPIRY_WARNING_DAYS) {
    return { text: date, warning: `This token expires in ${days} ${days === 1 ? 'day' : 'days'}, on ${date}.` }
  }
  return { text: date, warning: '' }
})

async function save() {
  const value = token.value.trim()
  if (!value) {
    saveError.value = `Paste a ${props.account.label} token`
    return
  }
  saveError.value = ''
  toasts.dismissKey(toastKey.value)
  busy.value = 'save'
  try {
    const { account } = await forgesApi.connect(props.account.host, value)
    token.value = ''
    emit('update', account)
    toasts.show({ tone: 'success', text: `${account.label} connected as ${account.login}`, key: toastKey.value })
  } catch (e) {
    saveError.value = e instanceof Error && e.message ? e.message : 'Failed to save the token'
  } finally {
    busy.value = ''
  }
}

// The card as it is with no token saved.
function disconnected(): ForgeAccount {
  return { host: props.account.host, label: props.account.label, kind: props.account.kind, connected: false, scopes: null }
}

async function check() {
  toasts.dismissKey(toastKey.value)
  busy.value = 'check'
  try {
    const { account } = await forgesApi.check(props.account.host)
    emit('update', account)
    toasts.show({ tone: 'success', text: `${account.label} accepts the token, as ${account.login}`, key: toastKey.value })
  } catch (e) {
    // The token was removed meanwhile, as from another tab.
    if (e instanceof ApiError && e.status === 404) emit('update', disconnected())
    const reason = e instanceof Error && e.message ? e.message : 'the server did not answer'
    toasts.show({ tone: 'error', text: `Couldn't check the ${props.account.label} token: ${reason}`, key: toastKey.value })
  } finally {
    busy.value = ''
  }
}

async function remove() {
  toasts.dismissKey(toastKey.value)
  busy.value = 'remove'
  try {
    await forgesApi.disconnect(props.account.host)
    emit('update', disconnected())
    toasts.show({ tone: 'success', text: `${props.account.label} token removed`, key: toastKey.value })
  } catch (e) {
    const reason = e instanceof Error && e.message ? e.message : 'the server did not answer'
    toasts.show({ tone: 'error', text: `Couldn't remove the ${props.account.label} token: ${reason}`, key: toastKey.value })
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <section class="card">
    <div class="card-header">
      <h3 class="card-name">{{ account.label }} <span class="forge-host">{{ account.host }}</span></h3>
      <span v-if="account.connected" class="badge success"><span class="badge-dot"></span>Connected</span>
      <span v-else-if="account.tokenUnreadable" class="badge warning"><span class="badge-dot"></span>Enter again</span>
      <span v-else class="badge"><span class="badge-dot"></span>Not connected</span>
    </div>

    <dl v-if="account.connected" class="forge-facts">
      <dt>Account</dt>
      <dd>
        <a v-if="account.profileUrl" :href="account.profileUrl" target="_blank" rel="noopener noreferrer">{{ account.login }}</a>
        <span v-else>{{ account.login }}</span>
      </dd>
      <dt>Scopes</dt>
      <dd>
        <template v-if="account.scopes === null">Not said by {{ account.label }}</template>
        <template v-else-if="account.scopes.length === 0">None</template>
        <span v-else class="forge-scopes">
          <code v-for="scope in account.scopes" :key="scope" class="forge-scope">{{ scope }}</code>
        </span>
      </dd>
      <template v-if="expiry">
        <dt>Expires</dt>
        <dd :class="{ 'forge-warning': expiry.warning }">{{ expiry.text }}</dd>
      </template>
      <dt>Checked</dt>
      <dd :title="fullTime(account.checkedAt)">{{ timeAgo(account.checkedAt) }}</dd>
    </dl>

    <p v-if="expiry?.warning" class="card-hint forge-hint">{{ expiry.warning }}</p>
    <p v-if="account.tokenUnreadable" class="card-hint forge-hint">
      The saved token can no longer be read, as happens when the server's encryption key changes. Enter it again to use
      {{ account.label }}.
    </p>

    <form @submit.prevent="save">
      <div class="form-field">
        <label :for="inputId">{{ account.connected ? 'Replace the token' : 'Token' }}</label>
        <input
          :id="inputId"
          v-model="token"
          type="password"
          autocomplete="off"
          spellcheck="false"
          :placeholder="account.connected ? 'Paste a new token to replace it' : `Paste a ${account.label} token`"
        />
        <p class="field-hint">
          Make {{ tokenHelp.text }}
          <a :href="tokenHelp.url" target="_blank" rel="noopener noreferrer">on {{ account.label }}</a>.
        </p>
      </div>
      <div class="card-actions">
        <p v-if="saveError" class="form-error" role="alert">{{ saveError }}</p>
        <div class="card-buttons">
          <button v-if="account.connected" type="button" class="btn-secondary" :disabled="!!busy" @click="check">
            {{ busy === 'check' ? 'Checking...' : 'Check' }}
          </button>
          <button v-if="hasToken" type="button" class="btn-danger-outline" :disabled="!!busy" @click="remove">
            {{ busy === 'remove' ? 'Removing...' : 'Remove' }}
          </button>
          <button type="submit" :class="token.trim() ? 'btn-primary' : 'btn-secondary'" :disabled="!!busy || !token.trim()">
            {{ busy === 'save' ? 'Checking token...' : account.connected ? 'Replace' : 'Connect' }}
          </button>
        </div>
      </div>
    </form>
  </section>
</template>

<style scoped src="./settings.css"></style>

<style scoped>
.forge-host {
  margin-left: var(--space-1);
  font-weight: 400;
  font-size: var(--font-size-sm);
  color: var(--text-tertiary);
}

.forge-facts {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  column-gap: var(--space-4);
  row-gap: var(--space-1);
  margin: 0 0 var(--space-4);
  font-size: var(--font-size-sm);
}

.forge-facts dt {
  color: var(--text-tertiary);
}

.forge-facts dd {
  margin: 0;
  min-width: 0;
  color: var(--text-primary);
  overflow-wrap: anywhere;
}

.forge-facts a {
  color: var(--accent);
  text-decoration: none;
}

.forge-facts a:hover {
  text-decoration: underline;
}

.forge-scopes {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.forge-scope {
  padding: 0 6px;
  border-radius: var(--radius-sm);
  background: var(--bg-neutral);
  border: 0.5px solid var(--border-subtle);
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  color: var(--text-secondary);
}

.forge-facts .forge-warning {
  color: var(--warning);
}

.forge-hint {
  margin: 0 0 var(--space-3);
  line-height: 1.5;
}

.field-hint a {
  color: var(--accent);
}
</style>
