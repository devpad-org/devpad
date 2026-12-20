<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { authApi, type InviteInfo } from '@/api/auth'
import { ApiError } from '@/api/client'
import { passwordProblem } from '@/utils/password'
import AuthPanel from '@/components/auth/AuthPanel.vue'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()

// The token rides in the fragment (/invite#<token>), which browsers never
// send to a server, so it stays out of logs and Referer headers.
const token = computed(() => route.hash.replace(/^#/, ''))

type State = 'loading' | 'signed-in' | 'invalid' | 'ready'
const state = ref<State>('loading')
const invite = ref<InviteInfo | null>(null)

const username = ref('')
const email = ref('')
const password = ref('')
const confirmPassword = ref('')
const error = ref('')
const submitting = ref(false)
const signingOut = ref(false)

const HEADINGS: Record<State, string> = {
  loading: 'Checking your invite…',
  'signed-in': "You're already signed in",
  invalid: "This invite can't be used",
  ready: 'Create your account',
}

const expiresOn = computed(() =>
  invite.value ? new Date(invite.value.expiresAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '',
)

async function checkInvite() {
  if (auth.isAuthenticated) {
    state.value = 'signed-in'
    return
  }
  if (!token.value) {
    state.value = 'invalid'
    return
  }
  state.value = 'loading'
  try {
    const response = await authApi.checkInvite(token.value)
    invite.value = response.invite
    state.value = 'ready'
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) {
      markInvalid()
    } else {
      state.value = 'ready'
      error.value = e instanceof Error ? e.message : 'Could not check this invite'
    }
  }
}

// The server refused the token, so it is dead: take it out of the address
// bar and the browser's history.
function markInvalid() {
  state.value = 'invalid'
  void router.replace({ hash: '' })
}

async function signOut() {
  signingOut.value = true
  error.value = ''
  try {
    await auth.logout()
    await checkInvite()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Sign out failed'
  } finally {
    signingOut.value = false
  }
}

async function handleSubmit() {
  error.value = ''
  if (password.value !== confirmPassword.value) {
    error.value = 'Passwords do not match'
    return
  }
  const problem = passwordProblem(password.value)
  if (problem) {
    error.value = problem
    return
  }

  submitting.value = true
  try {
    await auth.acceptInvite({
      token: token.value,
      username: username.value,
      email: email.value,
      password: password.value,
    })
    router.replace({ name: 'home' })
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) {
      markInvalid()
      return
    }
    error.value = e instanceof Error ? e.message : 'Could not create your account'
  } finally {
    submitting.value = false
  }
}

onMounted(checkInvite)
</script>

<template>
  <AuthPanel :heading="HEADINGS[state]">
    <template v-if="state === 'signed-in'">
      <p class="auth-text">
        You're signed in as <strong>{{ auth.user?.username }}</strong>. Sign out to accept this invite and create a
        new account.
      </p>
      <div class="form-actions">
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="form-buttons">
          <RouterLink :to="{ name: 'home' }" class="btn-secondary">Go to Devpad</RouterLink>
          <button type="button" class="btn-primary" :disabled="signingOut" @click="signOut">
            {{ signingOut ? 'Signing out…' : 'Sign out' }}
          </button>
        </div>
      </div>
    </template>

    <template v-else-if="state === 'invalid'">
      <p class="auth-text">
        The link is incomplete, has expired, was revoked, or has already been used. Ask whoever invited you for a new
        one.
      </p>
      <div class="form-actions">
        <div class="form-buttons">
          <RouterLink :to="{ name: 'login' }" class="btn-secondary">Sign in</RouterLink>
        </div>
      </div>
    </template>

    <form v-else-if="state === 'ready'" @submit.prevent="handleSubmit">
      <p v-if="invite" class="auth-text">
        <strong>{{ invite.invitedBy }}</strong> invited you to Devpad<template
          v-if="invite.isAdmin"
        > as an administrator</template>. This invite works once and expires {{ expiresOn }}.
      </p>

      <div class="form-field">
        <label for="invite-username">Username</label>
        <input
          id="invite-username"
          v-model="username"
          type="text"
          autocomplete="username"
          required
          autofocus
          placeholder="Choose a username"
        />
      </div>

      <div class="form-field">
        <label for="invite-email">Email</label>
        <input
          id="invite-email"
          v-model="email"
          type="email"
          autocomplete="email"
          required
          placeholder="you@example.com"
        />
      </div>

      <div class="form-field">
        <label for="invite-password">Password</label>
        <input
          id="invite-password"
          v-model="password"
          type="password"
          autocomplete="new-password"
          required
          placeholder="At least 8 characters"
        />
      </div>

      <div class="form-field">
        <label for="invite-confirm">Confirm password</label>
        <input
          id="invite-confirm"
          v-model="confirmPassword"
          type="password"
          autocomplete="new-password"
          required
          placeholder="Repeat your password"
        />
      </div>

      <div class="form-actions">
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="form-buttons">
          <button type="submit" class="btn-primary" :disabled="submitting">
            {{ submitting ? 'Creating account…' : 'Create account' }}
          </button>
        </div>
      </div>
    </form>
  </AuthPanel>
</template>

<style scoped src="@/components/auth/auth.css"></style>
