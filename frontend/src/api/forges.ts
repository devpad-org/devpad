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

// How far devpad got reading a repository on its forge: the project's
// upstream, or the repository a task's issue is in.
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
  | 'issues_disabled'
  | 'issue_not_found'
  | 'no_push_access'
  | 'fork_invalid'
  | 'pull_request_exists'
  | 'refused'

export interface ForgeReach {
  status: ProjectForgeStatus
  host?: string
  // The forge's name, for a host devpad knows.
  label?: string
  path?: string
  // The account whose token read the repository.
  login?: string
  retryAt?: string
  message?: string
}

// Your fork of the project's upstream, which pull requests push their
// branches to.
export interface ForgeFork {
  path: string
  url: string
  // Why devpad can't push a pull request's branch there, as what follows
  // its name; absent when it can.
  problem?: string
}

export interface ProjectForge extends ForgeReach {
  repo?: ForgeRepo
  // The project's fork, once devpad has read the upstream.
  fork?: ForgeFork
}

// An issue on a forge. Its title, author and labels were written there by
// anyone at all: show them only as text.
export interface ForgeIssue {
  number: number
  title: string
  // Built by devpad from the forge's own address.
  url: string
  state: 'open' | 'closed'
  author?: string
  authorUrl?: string
  labels: string[]
  comments: number
  // A GitLab issue only the project's members can see.
  confidential?: boolean
  createdAt: string
  updatedAt: string
  // A new task's description quoting the issue, when it's read to make a
  // task from.
  draft?: string
}

// A page of the open issues of a project's upstream.
export interface ProjectIssues extends ForgeReach {
  issues: ForgeIssue[]
  // The page to ask for next, absent when none follows. A page can be short,
  // even empty, and still have one: a forge's list can count pull requests,
  // which devpad leaves out.
  next?: number
}

// One issue, as asked for by number.
export interface ProjectIssue extends ForgeReach {
  number: number
  issue?: ForgeIssue
}

export interface IssueQuery {
  search?: string
  label?: string
  // 1, or the next of the page before.
  page?: number
}

// Says why devpad got no further reading from a forge, for a place too small
// for the Project page's forge card; empty when it got all the way.
export function reachProblem(r: ForgeReach): string {
  const name = r.label || r.host || 'the forge'
  switch (r.status) {
    case 'ok':
      return ''
    case 'no_upstream':
      return 'The project has no upstream.'
    case 'unrecognized':
      return "The upstream URL doesn't name a repository on a forge."
    case 'unsupported_host':
      return `Devpad works with the forges on github.com and gitlab.com, not ${r.host}.`
    case 'not_connected':
      return `Connect your ${name} account under Settings > Forges for devpad to read it.`
    case 'token_unreadable':
      return `Your ${name} token can no longer be read. Enter it again under Settings > Forges.`
    case 'token_rejected':
      return `${name} rejected your token. Replace it under Settings > Forges.`
    case 'not_found':
      return `${name} has no repository ${r.path} that your account can see.`
    case 'issues_disabled':
      return `${r.path} has issues turned off.`
    case 'issue_not_found':
      return `${r.path} has no such issue that your account can see.`
    case 'rate_limited': {
      const at = r.retryAt ? new Date(r.retryAt).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) : ''
      return at ? `${name} is refusing devpad's calls for its rate limit until ${at}.` : `${name} is refusing devpad's calls for its rate limit.`
    }
    case 'unavailable':
      return `Couldn't read it from ${name}: ${r.message ?? ''}`
    case 'no_push_access':
      return `You can't push to ${r.path}, so a pull request needs a fork.`
    case 'fork_invalid':
    case 'pull_request_exists':
      return r.message ?? ''
    case 'refused':
      return `${name} refused: ${r.message ?? ''}`
  }
}

// Whether what's wrong is put right under Settings > Forges.
export function fixedInSettings(r: ForgeReach): boolean {
  return r.status === 'not_connected' || r.status === 'token_unreadable' || r.status === 'token_rejected' || r.status === 'not_found'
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

  // Makes a repository, given as its path or URL, the project's fork once
  // the forge says it's a fork of the upstream you can push to; an empty
  // one leaves the project with none.
  setFork(projectId: number, fork: string): Promise<{ forge: ProjectForge }> {
    return apiClient.put(`/api/projects/${projectId}/forge/fork`, { fork })
  },

  // Forks the upstream into your own account, or finds the fork you have,
  // and makes it the project's fork.
  createFork(projectId: number): Promise<{ forge: ProjectForge }> {
    return apiClient.post(`/api/projects/${projectId}/forge/fork`, {})
  },

  // Makes the repository the upstream is a fork of the project's upstream,
  // and the upstream, your fork, the project's fork. Devpad then syncs from
  // the new upstream.
  useParent(projectId: number): Promise<{ forge: ProjectForge }> {
    return apiClient.post(`/api/projects/${projectId}/forge/parent`, {})
  },

  // A page of the open issues of the project's upstream, newest first, or
  // best match first for a search.
  projectIssues(projectId: number, query: IssueQuery = {}): Promise<{ forge: ProjectIssues }> {
    const params = new URLSearchParams()
    if (query.search) params.set('search', query.search)
    if (query.label) params.set('label', query.label)
    if (query.page && query.page > 1) params.set('page', String(query.page))
    const qs = params.toString()
    return apiClient.get(`/api/projects/${projectId}/forge/issues${qs ? `?${qs}` : ''}`)
  },

  // One issue of the project's upstream, with a new task's description
  // quoting it.
  projectIssue(projectId: number, number: number): Promise<{ forge: ProjectIssue }> {
    return apiClient.get(`/api/projects/${projectId}/forge/issues/${number}`)
  },

  // The issue a task was made from, as it is now.
  taskIssue(projectId: number, taskId: number): Promise<{ forge: ProjectIssue }> {
    return apiClient.get(`/api/projects/${projectId}/tasks/${taskId}/issue`)
  },
}
