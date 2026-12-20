<script setup lang="ts">
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { passwordProblem } from '@/utils/password'
import AuthPanel from '@/components/auth/AuthPanel.vue'

const auth = useAuthStore()
const router = useRouter()

const username = ref('')
const email = ref('')
const password = ref('')
const confirmPassword = ref('')
const error = ref('')
const submitting = ref(false)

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
    await auth.setup(username.value, email.value, password.value)
    router.push({ name: 'home' })
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Setup failed'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AuthPanel heading="Create your admin account">
    <form @submit.prevent="handleSubmit">
      <p class="auth-text">This is the initial setup. Create the first administrator account to get started.</p>

      <div class="form-field">
        <label for="username">Username</label>
        <input
          id="username"
          v-model="username"
          type="text"
          autocomplete="username"
          required
          autofocus
          placeholder="Choose a username"
        />
      </div>

      <div class="form-field">
        <label for="email">Email</label>
        <input
          id="email"
          v-model="email"
          type="email"
          autocomplete="email"
          required
          placeholder="admin@example.com"
        />
      </div>

      <div class="form-field">
        <label for="password">Password</label>
        <input
          id="password"
          v-model="password"
          type="password"
          autocomplete="new-password"
          required
          placeholder="At least 8 characters"
        />
      </div>

      <div class="form-field">
        <label for="confirm-password">Confirm password</label>
        <input
          id="confirm-password"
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
            {{ submitting ? 'Creating account…' : 'Create admin account' }}
          </button>
        </div>
      </div>
    </form>
  </AuthPanel>
</template>

<style scoped src="@/components/auth/auth.css"></style>
