import { defineStore } from 'pinia'
import { ref } from 'vue'
import { workspaceApi, type Workspace } from '@/api/workspaces'

export const useWorkspaceStore = defineStore('workspaces', () => {
  const workspaces = ref<Workspace[]>([])
  const error = ref<string | null>(null)

  // A failed fetch keeps the last list and reports the error until a fetch
  // succeeds, so background polls don't flicker the page.
  async function fetchWorkspaces() {
    try {
      const response = await workspaceApi.list()
      workspaces.value = response.workspaces
      error.value = null
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'Failed to load workspaces'
      throw e
    }
  }

  return {
    workspaces,
    error,
    fetchWorkspaces,
  }
})
