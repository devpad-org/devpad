// A message the Source Control panel shows after a git action: what
// happened, and for a failure the output git printed.
export interface GitNotice {
  tone: 'success' | 'error' | 'info'
  text: string
  detail?: string
}

// The notice for a merge that stopped on conflicts (outcome 'stopped'),
// which hasn't failed: Source Control's Merging banner takes it from there.
export function mergeStoppedNotice(merge: string): GitNotice {
  return { tone: 'info', text: `${merge} stopped on conflicts. Resolve each conflicted file and stage it, then commit to finish.` }
}
