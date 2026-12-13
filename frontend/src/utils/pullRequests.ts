import type { PullRequest, PullRequestChecks } from '@/api/mergeRequests'

// How devpad words a pull request it follows on its forge: its state, what
// the upstream's maintainers decided of it, what its checks came to, and
// what happened to it that needs you.

// The forge a host is, by name, for the hosts devpad works with.
export function forgeLabel(host: string): string {
  switch (host) {
    case 'github.com':
      return 'GitHub'
    case 'gitlab.com':
      return 'GitLab'
    default:
      return host
  }
}

export function commits(n: number): string {
  return `${n} commit${n === 1 ? '' : 's'}`
}

// What happened to a pull request that needs you, as a row's title; empty
// when nothing does.
export function pullRequestNeedTitle(pr: PullRequest): string {
  switch (pr.needsYou) {
    case 'approved':
      return 'Pull request approved'
    case 'changes_requested':
      return 'Changes requested on a pull request'
    case 'commented':
      return 'Maintainers commented on a pull request'
    case 'closed':
      return 'Pull request closed upstream'
    case 'merged':
      return `Pull request merged without ${commits(pr.unmergedCommits)}`
    default:
      return ''
  }
}

// The pull request's state, as one word.
export function pullRequestStateLabel(pr: PullRequest): string {
  switch (pr.state) {
    case 'merged':
      return 'Merged'
    case 'closed':
      return 'Closed'
    default:
      return pr.draft ? 'Draft' : 'Open'
  }
}

// What the upstream's maintainers decided of it.
export function pullRequestReviewText(pr: PullRequest): string {
  switch (pr.review) {
    case 'approved':
      return 'A maintainer approved it'
    case 'changes_requested':
      return 'A maintainer asked for changes'
    default:
      return 'No maintainer has approved it or asked for changes'
  }
}

// What its checks came to, as a short sentence; empty where it has none.
export function checksText(c: PullRequestChecks): string {
  const many = c.total > 1
  switch (c.state) {
    case 'passed':
      return many ? `All ${c.total} checks passed` : 'Checks passed'
    case 'failed':
      return many ? `${c.failed} of ${c.total} checks failed` : 'Checks failed'
    case 'pending':
      return many ? `${c.pending} of ${c.total} checks still running` : 'Checks still running'
    case 'waiting':
      return 'Checks wait for a maintainer to let them run'
    default:
      return ''
  }
}
