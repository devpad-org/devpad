import { apiClient } from './client'

// The forges devpad's API calls reach: GitHub and GitLab.
export type ForgeKind = 'github' | 'gitlab'

// A forge host devpad knows, with the user's account on it. The token is
// never sent back.
export interface ForgeAccount {
  host: string
  label: string
  kind: ForgeKind
  connected: boolean
  // A saved token that can no longer be decrypted, as after the server's
  // encryption key changed.
  tokenUnreadable?: boolean
  login?: string
  profileUrl?: string
  // null where the forge doesn't say a token's scopes (a fine-grained
  // GitHub token).
  scopes: string[] | null
  expiresAt?: string
  checkedAt?: string
}

// What the account can do in the repository.
export type ForgeAccess = 'none' | 'read' | 'write' | 'admin'

export interface ForgeRepo {
  path: string
  url: string
  defaultBranch?: string
  visibility: 'public' | 'private' | 'internal'
  fork: boolean
  // The repository this one is a fork of, when the token can see it.
  parent?: string
  parentUrl?: string
  access: ForgeAccess
}

// How far devpad got reading a project's upstream on its forge.
export type ProjectForgeStatus =
  | 'ok'
  | 'no_upstream'
  | 'unrecognized'
  | 'unsupported_host'
  | 'not_connected'
  | 'token_unreadable'
  | 'token_rejected'
  | 'not_found'
  | 'rate_limited'
  | 'unavailable'

export interface ProjectForge {
  status: ProjectForgeStatus
  host?: string
  // The forge's name, for a host devpad knows.
  label?: string
  path?: string
  // The account whose token read the repository.
  login?: string
  repo?: ForgeRepo
  retryAt?: string
  message?: string
}

export const forgesApi = {
  listAccounts(): Promise<{ accounts: ForgeAccount[] }> {
    return apiClient.get('/api/settings/forges')
  },

  // Checks the token with the forge and saves it.
  connect(host: string, token: string): Promise<{ account: ForgeAccount }> {
    return apiClient.put(`/api/settings/forges/${encodeURIComponent(host)}`, { token })
  },

  // Asks the forge again about the saved token.
  check(host: string): Promise<{ account: ForgeAccount }> {
    return apiClient.post(`/api/settings/forges/${encodeURIComponent(host)}/check`, {})
  },

  disconnect(host: string): Promise<void> {
    return apiClient.delete(`/api/settings/forges/${encodeURIComponent(host)}`)
  },

  projectRepo(projectId: number): Promise<{ forge: ProjectForge }> {
    return apiClient.get(`/api/projects/${projectId}/forge`)
  },
}
