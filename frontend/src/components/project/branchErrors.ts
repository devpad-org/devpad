// Turns a refused branch operation on the project workspace into a message
// that says what to do next.
export function branchActionError(e: unknown, fallback: string): string {
  const message = e instanceof Error && e.message ? e.message : fallback
  if (/would be overwritten|commit your changes or stash/i.test(message)) {
    return 'You have uncommitted changes that this would overwrite. Commit or stash them first.'
  }
  // The repo agent's words for a push that isn't a fast-forward:
  // "<branch> has commits the published branch lacks; merge devpad/<branch> first".
  const nonFastForward = /(\S+) has commits the published branch lacks/i.exec(message)
  if (nonFastForward) {
    const remote = `devpad/${nonFastForward[1]}`
    return `${remote} has commits yours doesn't. Merge ${remote} into your branch first.`
  }
  if (/branch already belongs to a sandbox/i.test(message)) {
    return 'An agent sandbox owns this branch. Wait for it to finish, or check the branch out and push it under a new name.'
  }
  if (/being pushed/i.test(message)) {
    return 'This branch is being pushed right now. Try again in a moment.'
  }
  if (/branch not found/i.test(message)) {
    return "The project doesn't have this branch yet. An agent's branch appears once it pushes its work."
  }
  if (/workspace is not running|not running/i.test(message)) {
    return 'Start the workspace first.'
  }
  return message
}
