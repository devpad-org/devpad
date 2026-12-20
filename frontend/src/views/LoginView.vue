<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore, TOTPRequiredError } from '@/stores/auth'
import AuthPanel from '@/components/auth/AuthPanel.vue'

const auth = useAuthStore()
const router = useRouter()

const username = ref('')
const password = ref('')
const totpCode = ref('')
const error = ref('')
const submitting = ref(false)
const needsTOTP = ref(false)

const passwordInput = ref<HTMLInputElement | null>(null)
const codeInput = ref<HTMLInputElement | null>(null)

// autofocus only works for what the page loads with, so each step focuses
// its field as it appears.
async function showStep(totp: boolean) {
  needsTOTP.value = totp
  totpCode.value = ''
  error.value = ''
  await nextTick()
  const field = totp ? codeInput.value : passwordInput.value
  field?.focus()
}

async function handleSubmit() {
  error.value = ''
  submitting.value = true
  try {
    await auth.login(username.value, password.value, needsTOTP.value ? totpCode.value : undefined)
    router.push({ name: 'home' })
  } catch (e) {
    if (e instanceof TOTPRequiredError) {
      await showStep(true)
    } else {
      error.value = e instanceof Error ? e.message : 'Login failed'
    }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthPanel :heading="needsTOTP ? 'Two-factor authentication' : 'Sign in to your account'">
    <form @submit.prevent="handleSubmit">
      <template v-if="!needsTOTP">
        <div class="form-field">
          <label for="username">Username</label>
          <input
            id="username"
            v-model="username"
            type="text"
            autocomplete="username"
            required
            autofocus
            placeholder="Enter your username"
          />
        </div>

        <div class="form-field">
          <label for="password">Password</label>
          <input
            id="password"
            ref="passwordInput"
            v-model="password"
            type="password"
            autocomplete="current-password"
            required
            placeholder="Enter your password"
          />
        </div>
      </template>

      <template v-else>
        <p class="auth-text">Enter the 6-digit code from your authenticator app.</p>
        <div class="form-field">
          <label for="totp">Authentication code</label>
          <input
            id="totp"
            ref="codeInput"
            v-model="totpCode"
            class="code-input"
            type="text"
            inputmode="numeric"
            autocomplete="one-time-code"
            required
            placeholder="000000"
            maxlength="6"
          />
        </div>
      </template>

      <div class="form-actions">
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="form-buttons">
          <button v-if="needsTOTP" type="button" class="btn-secondary" @click="showStep(false)">Back</button>
          <button type="submit" class="btn-primary" :disabled="submitting">
            {{ submitting ? 'Signing in…' : 'Sign in' }}
          </button>
        </div>
      </div>
    </form>
  </AuthPanel>
</template>

<style scoped src="@/components/auth/auth.css"></style>
