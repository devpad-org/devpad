<script setup lang="ts">
import DocLink from '@/components/DocLink.vue'
import { onMounted, ref } from 'vue'
import { forgesApi, type ForgeAccount } from '@/api/forges'
import ForgeAccountCard from './ForgeAccountCard.vue'

const accounts = ref<ForgeAccount[]>([])
const loading = ref(true)
const loadError = ref('')

onMounted(async () => {
  try {
    accounts.value = (await forgesApi.listAccounts()).accounts
  } catch {
    loadError.value = 'Failed to load your forge accounts'
  } finally {
    loading.value = false
  }
})

function update(account: ForgeAccount) {
  accounts.value = accounts.value.map((a) => (a.host === account.host ? account : a))
}
</script>

<template>
  <div>
    <header class="page-header">
      <h2 class="page-title">Forges<DocLink topic="forgeAccounts" label="Forge accounts" /></h2>
      <p class="page-desc">
        Your API tokens for the forges your projects live on. Devpad's server uses them to read your projects'
        repositories there; no workspace or agent ever gets one. Tokens are stored encrypted and never shown again.
      </p>
    </header>

    <div v-if="loadError" class="alert alert-error">{{ loadError }}</div>

    <div v-if="loading" class="loading-state">Loading forges...</div>

    <div v-else class="card-list">
      <ForgeAccountCard v-for="account in accounts" :key="account.host" :account="account" @update="update" />
    </div>
  </div>
</template>

<style scoped src="./settings.css"></style>
