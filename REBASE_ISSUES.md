# Rebase issues

Found by a `/code-review` of `feat/rebase` on 2026-12-02. It covered the two
commits not yet in develop: 1a9083a (Stage all) and 3cd03e7 (rebase). Line
numbers are as of 3cd03e7 and will drift, so each issue also names its
function.

33–39 were found by a second `/code-review` on 2026-12-04, of the fixes since
the first: 3cd03e7..8eceac0. Their line numbers are as of 8eceac0.

## How to use this file

- **Status** is `Open`, `In progress`, `Resolved` or `Won't fix`. Change it in
  the table and in the issue.
- When resolving an issue, fill in its **Resolution**: the commit, what was
  done if it differs from the suggested fix, and the test that covers it or
  how it was checked. For `Won't fix`, say why.
- Keep the numbers as they are, and add anything new at the end.
- **Evidence** is `Reproduced` (the git behaviour was reproduced by the
  reviewer in `devpad-workspace:latest`, git 2.47.3) or `Read` (from reading
  the code, so confirm it before fixing it). Suggested fixes are untested
  unless they say otherwise.
- Run the `cmd/agent` tests in a `devpad-workspace:latest` container as well as
  on the host: the host's git is 2.39 and behaves differently. Update `docs/`
  where a fix changes what the user sees.

## Index

| # | Issue | Severity | Evidence | Session | Status |
|---|-------|----------|----------|---------|--------|
| [1](#1-stage-all-times-out-with-many-untracked-files) | Stage all times out with many untracked files | Important | Reproduced | 1 | Resolved |
| [2](#2-stage-all-reports-failure-for-a-tracked-file-in-an-ignored-directory) | Stage all reports failure for a tracked file in an ignored directory | Important | Reproduced | 1 | Resolved |
| [3](#3-stage-all-stages-nothing-if-a-listed-file-vanishes) | Stage all stages nothing if a listed file vanishes | Important | Reproduced | 1 | Resolved |
| [4](#4-hand-off-can-publish-pre-rebase-commits) | Hand off can publish pre-rebase commits | Important | Read | 2 | Resolved |
| [5](#5-edits-typed-during-the-fetch-are-lost) | Edits typed during the fetch are lost | Important | Read | 2 | Resolved |
| [6](#6-an-update-can-run-on-another-branch) | An update can run on another branch | Important | Read | 2 | Resolved |
| [7](#7-rebase-can-skip-its-published-branch-warning) | Rebase can skip its published-branch warning | Important | Read | 2 | Resolved |
| [8](#8-skip-commit-can-keep-the-commit-it-says-it-drops) | Skip commit can keep the commit it says it drops | Important | Reproduced | 1 | Resolved |
| [9](#9-a-dirty-submodule-blocks-continue-for-good) | A dirty submodule blocks Continue for good | Important | Reproduced | 1 | Resolved |
| [10](#10-an-edit-at-a-break-or-failed-exec-dead-ends) | An edit at a break or failed exec dead-ends | Important | Reproduced | 1 | Resolved |
| [11](#11-a-conflicted-merge-step-is-reported-as-paused) | A conflicted merge step is reported as paused | Important | Reproduced | 1 | Resolved |
| [12](#12-source-control-can-miss-a-change-made-as-an-action-ends) | Source Control can miss a change made as an action ends | Important | Read | 2 | Resolved |
| [13](#13-the-agent-accepts-rebase-skip-on-a-paused-rebase) | The agent accepts rebase-skip on a paused rebase | Nit | Read | 1 | Resolved |
| [14](#14-the-card-says-continue-while-continue-is-disabled) | The card says Continue while Continue is disabled | Nit | Read | 1 | Resolved |
| [15](#15-the-published-branch-warning-shows-when-nothing-is-rewritten) | The published-branch warning shows when nothing is rewritten | Nit | Read | 2 | Resolved |
| [16](#16-the-apply-backend-still-offers-a-skip-that-keeps-the-commit) | The apply backend still offers a Skip that keeps the commit | Nit | Reproduced | 1 | Resolved |
| [17](#17-hand-off-skips-the-publish-after-its-own-commit) | Hand off skips the publish after its own commit | Important | Reproduced | 3 | Resolved |
| [18](#18-a-hand-off-that-fails-part-way-doesnt-say-why) | A hand off that fails part-way doesn't say why | Nit | Reproduced | 3 | Resolved |
| [19](#19-edits-typed-while-an-action-runs-are-lost) | Edits typed while an action runs are lost | Important | Read | 3 | Resolved |
| [20](#20-the-pickers-merge-can-run-on-another-branch) | The picker's Merge can run on another branch | Nit | Read | 3 | Resolved |
| [21](#21-hand-off-acts-on-what-it-read-when-it-opened) | Hand off acts on what it read when it opened | Nit | Reproduced | 3 | Resolved |
| [22](#22-reloading-closes-every-file-it-cant-read) | Reloading closes every file it can't read | Nit | Reproduced | 3 | Resolved |
| [23](#23-a-connection-that-drops-during-an-action-leaves-files-stale) | A connection that drops during an action leaves files stale | Important | Reproduced | 3 | Resolved |
| [24](#24-a-connection-that-drops-kills-git-part-way) | A connection that drops kills git part-way | Important | Reproduced | 3 | Resolved |
| [25](#25-a-switch-whose-post-checkout-hook-fails-leaves-files-stale) | A switch whose post-checkout hook fails leaves files stale | Nit | Reproduced | 3 | Resolved |
| [26](#26-stopping-a-workspace-kills-git-part-way) | Stopping a workspace kills git part-way | Important | Reproduced | 3 | Resolved |
| [27](#27-an-action-stopped-at-its-timeout-leaves-files-stale) | An action stopped at its timeout leaves files stale | Nit | Reproduced | 3 | Resolved |
| [28](#28-a-switch-a-filter-fails-part-way-leaves-files-stale) | A switch a filter fails part-way leaves files stale | Nit | Reproduced | 3 | Resolved |
| [29](#29-a-checkout-whose-post-checkout-hook-fails-says-it-didnt-switch) | A checkout whose post-checkout hook fails says it didn't switch | Nit | Reproduced | 3 | Resolved |
| [30](#30-a-stop-whose-connection-drops-leaves-the-workspace-shown-as-running) | A stop whose connection drops leaves the workspace shown as running | Nit | Read | 3 | Resolved |
| [31](#31-a-rebase-stopped-part-way-drops-the-commit-it-was-replaying) | A rebase stopped part-way drops the commit it was replaying | Important | Reproduced | 3 | Resolved |
| [32](#32-the-card-says-to-commit-what-a-stopped-rebase-half-wrote) | The card says to commit what a stopped rebase half wrote | Nit | Read | 3 | Resolved |
| [33](#33-a-rebase-stopped-before-its-first-commit-reads-as-a-break) | A rebase stopped before its first commit reads as a break | Important | Read | 4 | Resolved |
| [34](#34-a-slow-switch-to-a-project-branch-is-given-up-on-at-six-minutes) | A slow switch to a project branch is given up on at six minutes | Nit | Read | 4 | Open |
| [35](#35-confirming-a-published-rebase-asks-about-unsaved-files-twice) | Confirming a published rebase asks about unsaved files twice | Nit | Read | 4 | Open |
| [36](#36-a-switch-git-refuses-up-front-reloads-open-files) | A switch git refuses up front reloads open files | Nit | Read | 4 | Open |
| [37](#37-skip-commit-is-open-at-a-paused-rebase-on-an-older-agent) | Skip commit is open at a paused rebase on an older agent | Nit | Read | 4 | Resolved |
| [38](#38-hand-off-is-refused-on-a-branch-with-no-commits) | Hand off is refused on a branch with no commits | Nit | Read | 4 | Open |
| [39](#39-stopping-git-drops-the-errors-of-its-signals) | Stopping git drops the errors of its signals | Nit | Read | 4 | Open |

## Suggested sessions

**Session 1, the agent and its card: 1–3, 8–11, 13, 14, 16.** Fix 1–3 together,
in a commit of their own: they are all in `stageAllBut`, whose commit 1a9083a
stands alone and could go to develop first. 8 and 11 are both
`rebasePaused`. 10 and 13 are both `blockedActions`, and 14 shows the reasons
it gives.

**Session 2, the store and the branch card: 4–7, 12, 15.** Fix 4 and 12
together: both come from `refresh` returning early while a HEAD action runs.
5, 6 and 7 are the checks around one action, in `ProjectBranchActions.vue`.

**Session 3, found while fixing 4–7: 17–20, 21, found while fixing 17, 22,
found while fixing 19, 23, found while fixing 22, 24 and 25, found while
fixing 23, 26 and 27, found while fixing 24, 28 and 29, found while fixing
25, 30, found while fixing 26, 31, found while fixing 27, and 32, found while
fixing 31.** All but 31 and 32 are in develop too; they are the rebase's own.
Fix 17 and 18 together: both are in `handoff`, in `HandoffModal.vue`.

**Session 4, from the second review: 33–39.** 33 is `rebaseStop` again, next
to 31 and 32. 34 and 36 are both the switch to a project branch, from the host
to `handleRepoCheckout`. 35 is in `ProjectBranchActions.vue`, 37 is one line in
`GitOperationCard.vue`, 38 is the `onBranch` check in the agent and the store
alike, and 39 is `stopRunningGit` and `stopGit`.

Fix 1–10, 31, 33 and 37 before merging. 1–8, 31 and 33 can fail, mislead or
lose work, 9 and 10 leave the user stuck, and 37 can drop staged changes,
though only with an agent older than the branch.

---

## 1. Stage all times out with many untracked files

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go:1298` (`stageAllBut`)

During a conflict, `stageAllBut` lists every untracked file and passes each as
a pathspec, and git's matching is quadratic in that list. On git 2.47.3, 20k
untracked files took 5.4s against 0.27s for `git add -A`, and 50k passed the
30s `gitTimeout`. The killed git staged nothing and left `.git/index.lock`.

**Scenario:** a merge stops on a conflict in a workspace with an un-ignored
`vendor` or `node_modules`. Stage all fails, and every later action that
writes the index (stage, commit, abort) fails until the lock is removed by
hand.

**Fix:** collapse wholly untracked directories
(`ls-files --others --directory --no-empty-directory`, listed apart from
`--modified --deleted`), since one can't hold a conflicted file. Passing the
single pathspec `v/` took 3s. Or drop pathspecs: feed the paths to
`git update-index --add --remove -z --stdin`, which might also fix 2 and 3.
Check nested repos, and a file replaced by a directory or the reverse, before
choosing it.

**Resolution:** Fixed in "Stage around a conflict by giving update-index the
list", the second suggested fix. `stageAllBut` lists what `git add -A` would
stage (`diff-files` for tracked changes, `ls-files --others` for untracked) and
feeds it to `git update-index -z --stdin`: deletions first with
`--force-remove`, then the rest with `--add --remove`. It is linear: 100k
untracked files take 0.8s on 2.47.3, as `git add -A` does. Compared with `git
add -A` on 2.39 and 2.47, it stages the same for nested repos, moved and
replaced gitlinks, and files, directories and symlinks swapped for one another,
and fails as it does for a nested repo with no commits, except that the
deletions are then already staged. Tests:
`TestStageAllAroundAConflictWithManyUntrackedFiles` (failed before) and
`TestStageAllAroundAConflictStagesAsAddAllDoes`, on the host and in
`devpad-workspace:latest`. A git killed for taking too long still leaves
`index.lock`, as any write action does; this only keeps Stage all from taking
that long.

## 2. Stage all reports failure for a tracked file in an ignored directory

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go:1317` (`stageAllBut`)

Naming such a path to `git add` prints "paths are ignored by one of your
.gitignore files" and exits 1, which `git add -A -- .` did not.

**Scenario:** `.gitignore` has `build/`, `build/x` is tracked (force-added) and
modified, and `a.txt` conflicts. Stage all says "Couldn't stage the changes"
although the files were staged, and again each time `build/x` changes.

**Fix:** stage tracked changes apart from untracked files, with `-f`,
`git add -u` by path, or `update-index`. Don't pass `-f` to the untracked ones
if 1 collapses directories: `git add -f dir/` adds the ignored files in it.

**Resolution:** Fixed with 1, in "Stage around a conflict by giving
update-index the list": `update-index` doesn't consult the ignore rules, and
untracked files are still listed with `--exclude-standard`, so an ignored one
is never staged. Test:
`TestStageAllAroundAConflictStagesATrackedFileInAnIgnoredDirectory` (failed
before), on the host and in `devpad-workspace:latest`.

## 3. Stage all stages nothing if a listed file vanishes

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go:1317` (`stageAllBut`)

Git treats a named path that matches nothing as fatal, where `git add -A -- .`
simply didn't see it.

**Scenario:** a dev server writes and deletes temp files while a merge is
stopped. `ls-files` lists `tmp123`, which is gone when `git add` starts:
"fatal: pathspec did not match any files", exit 128. None of the user's files
are staged.

**Fix:** list again and retry on that failure, or use a form that tolerates
missing paths (see 1). `git add --ignore-missing` is no help: it only works
with `--dry-run`.

**Resolution:** Fixed with 1, in "Stage around a conflict by giving
update-index the list": `--remove` makes `update-index` pass over a path that
has gone, or stage its deletion if it is tracked. Test:
`TestStageAllAroundAConflictPassesOverAFileThatVanishes` (failed before), on
the host and in `devpad-workspace:latest`.

## 4. Hand off can publish pre-rebase commits

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/stores/workspaceGit.ts:153` (`refresh`),
`frontend/src/components/project/HandoffModal.vue` (`load`, `gitBlocked`)

`refresh()` does nothing while a HEAD action runs, so the dialog's
`git.refresh()` leaves the frozen pre-rebase status, with no operation. With a
clean tree `gitSteps` is empty, so nothing blocks the hand off.

**Scenario:** the user rebases an unpublished branch, which takes many
seconds, and opens Hand off meanwhile. `publishBranch` bundles
`refs/heads/feature`, which still names the old commits. Then the rebase
finishes: the branch is published and diverged, and the task starts from the
old commits.

**Fix:** refuse Hand off, and anything else that publishes, while a HEAD action
is in `git.runs`, or have `whyNot('push')` say busy then.

**Resolution:** Fixed in "Check a branch update and a publish where they run",
with 5–7. The scenario was reproduced first, with the real dialog and branch
card in a browser against a stand-in API. The store's `whyNotPublish` is the
first suggested fix: it says busy while a HEAD action runs here, and otherwise
what `push` is blocked by. `whyNot('push')` couldn't say busy, since a push
runs beside a commit. Hand off from the current branch, Publish on the branch
card, and Publish and open wait for it, as does Publish in the merge request
modal, which a stopped rebase didn't hold back either. Graph's Push needs
nothing: the agent refuses a push during a rebase. Refusing alone left another
way to go wrong: the dialog kept the comparison it read before the rebase, so a
published branch was handed off afterwards without the rebased commits. It now
reads the workspace again once a HEAD action ends, and drops a read that a
later one has overtaken. 12, the same early return, is fixed on its own. Checked
in that browser, before and after: the dialog with an unpublished and a published
branch, the card, its merge request form and the modal's banner; and after: the
dialog from the default branch, and a late read. No test covers it: the
frontend has no component tests.

## 5. Edits typed during the fetch are lost

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/components/project/ProjectBranchActions.vue:221`
(`updateFromBase`)

`confirmDiscard` is asked before `syncWorkspace`. After the sync only the
branch is checked again, and then the action reloads every open file. Merge
does this too. The question is also skipped when `whyNot` was non-empty at
that moment.

**Scenario:** no editor has unsaved changes, so `confirmDiscard` resolves at
once. The sync takes several seconds and the user types into an open file.
The rebase finishes, `filesRevision` bumps, every tab is read from disk again,
and what they typed is gone.

**Fix:** ask `confirmDiscard` after the sync, right before `git.run`, and check
`stillOn` again after it.

**Resolution:** Fixed in "Check a branch update and a publish where they run",
as suggested, for Merge and Rebase. The scenario was reproduced first, as in 4,
for both. The card shows its spinner while the question is up, and declining
leaves only the fetch done. Checked in that browser, before and after, with the
question accepted and declined. What is typed while the action itself runs is
still lost: 19.

## 6. An update can run on another branch

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/components/project/ProjectBranchActions.vue:194`
(`stillOn`)

`stillOn` compares with the component's props, but `GitPanel` unmounts the
card whenever an operation stops part-way. That freezes `props.branch`, so the
check passes whatever is checked out.

**Scenario:** on `feat` the user presses Rebase, and the unsaved-files dialog,
which `IdeView` owns, stays open. A terminal or the assistant starts a merge
that conflicts (the card unmounts), aborts it, and checks out `other`. The
user confirms, and `rebase devpad/main` runs on `other`, though the
published-branch warning was decided for `feat`.

**Fix:** compare with `git.status?.branch` and `git.workspaceId`, or record
unmounting and return false. The store's status is itself frozen while a HEAD
action of its own runs, so check it isn't stale here.

**Resolution:** Fixed in "Check a branch update and a publish where they run".
The scenario was reproduced first, as in 4. `stillOn` asks the store, for the
workspace and branch the action was started in. That isn't enough: status
trails the repo by a second, and by longer while something keeps writing files,
and reading it again after the question would reopen 5. So the action also
names its branch (`onBranch`), and the agent refuses it, as `other_branch`,
once another is checked out: it checks under its lock, right before git runs.
Pull has the same checks. What is refused now says "Another branch is checked
out now", where the card's own check said nothing. An agent from before
`onBranch` ignores it, which leaves `stillOn`. Tests:
`TestGitActionRefusedOnAnotherBranch` (its merge and rebase cases fail with the
check taken out), on the host and in `devpad-workspace:latest`, and
`TestGitActionDelegatesAgentRequest`. The card was checked in that browser,
before and after, also with status not yet caught up.

## 7. Rebase can skip its published-branch warning

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/components/project/ProjectBranchActions.vue:256`
(`rebaseOntoBase`, `load`)

`rebaseOntoBase` awaits `load()` and then reads `status.value`. If another
`load()` starts meanwhile (a `headRevision` bump, or the panel becoming
active), `loadSeq` drops the first one's answer, and `status.value` is still
the old comparison.

**Scenario:** the card last saw the branch as unpublished, then the assistant
runs `git push devpad feature`. The user presses Rebase, and a commit that
ends just after starts a second load. `status.value.published` is still false,
so the rebase runs with no warning on a branch that can no longer be
published.

**Fix:** have `load()` return its result, or have `rebaseOntoBase` request
`workspaceBranchStatus` itself and decide from that response.

**Resolution:** Fixed in "Check a branch update and a publish where they run",
as suggested: `load` resolves to its own answer, which `rebaseOntoBase` decides
from, and a comparison that fails refuses the rebase even if a later one
worked. The scenario was reproduced first, as in 4. Checked in that browser,
before and after, and with a comparison that fails.

## 8. Skip commit can keep the commit it says it drops

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go:257` (`rebasePaused`)

After the user commits a conflict's resolution by hand, `rebasePaused` returns
false: `stopped-sha` is still there and there is no `amend` file, though no
commit is half-applied.

**Scenario:** a rebase stops on commit 1 of 2, and the user or the assistant
runs `git add` and `git commit` in a terminal. The card says "Nothing in
commit 1 of 2 conflicts now. Continue to commit it" and offers Skip commit,
whose dialog says the commit's changes are dropped. `git rebase --skip` then
finishes with the hand-made commit still on the branch.

**Fix:** also treat a stop as paused when `CHERRY_PICK_HEAD` is gone, nothing
is unmerged and the index is clean. Check that against merge steps and empty
commits.

**Resolution:** Fixed in "Read a stopped rebase as git's continue and skip do".
The suggested test can't work: git sets no `CHERRY_PICK_HEAD` when a rebase's
pick conflicts, only when it becomes empty. `rebaseStop`, which replaces
`rebasePaused`, reads `MERGE_MSG` instead: git writes it before every step's
commit (a pick, fixup, merge or empty commit, conflicting or not) and
committing removes it, so a step is half-applied only while both it and
`rebase-merge/message` exist. That also covers a fixup or merge step committed
by hand, and a reword whose `commit-msg` hook failed, whose commit is already
made: Skip kept all three. A `git reset` at a conflict counts as paused too,
though Skip would still drop what it left; the card then offers no Skip. Tests:
the new cases of `TestRebasePausedBetweenCommits` (failed before), on the host
and in `devpad-workspace:latest`. The apply backend is 16.

## 9. A dirty submodule blocks Continue for good

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git_guard.go:232` (`repoStateOf`)

`repoStateOf` counts ` M sub` as `Unstaged`, but `git rebase --continue`
ignores submodules, and `git add` can't stage a submodule's uncommitted
content.

**Scenario:** the repo has a submodule with a modified file in it. A rebase
stops on a conflict, and the user resolves and stages it. Status still shows
` M sub`, so `rebase-continue` is blocked as `unstaged_changes`, and neither
Stage nor Discard clears it. `git rebase --continue` itself succeeds.

**Fix:** compute `Unstaged` as git does
(`git diff-files --quiet --ignore-submodules`), or skip submodule entries.

**Resolution:** Fixed in "Read a stopped rebase as git's continue and skip do":
status is read as `--porcelain=v2`, which gives each side's mode, and an
unstaged change to a submodule no longer sets `Unstaged`. The same entries also
blocked Rebase as `dirty_worktree`, though git starts one over them, so `Dirty`
is now derived from `Staged`, `Unstaged` and `Conflicted`, without them.
Skipping every submodule entry would be wrong: git refuses to start over a
submodule staged at another commit, and to go on past one at a break, so staged
ones count. Tests: `TestRebaseLeavesSubmodulesOutOfAccount` (failed before, but
for the staged one) and the submodule case of `TestParseGitStatusOutput`, on
the host and in `devpad-workspace:latest`.

## 10. An edit at a break or failed exec dead-ends

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git_guard.go:264` (`blockedActions`)

`unstaged_changes` tells the user to stage first, but at a `break` or a failed
`exec` git refuses to continue with staged changes, and Commit is blocked and
its box hidden during a rebase.

**Scenario:** `git rebase --exec 'make test'` stops on a failing test. The user
fixes the code: Continue is greyed out with "Stage or discard them first".
They stage it and press Continue, and git fails with "you have staged changes
in your working tree". Only discarding the fix or using a terminal gets past
it.

**Fix:** when paused with no `amend` file, either allow commit, or block
`rebase-continue` on staged changes with a reason that says to commit or amend
first.

**Resolution:** Fixed in "Read a stopped rebase as git's continue and skip do",
with both suggested fixes: status's operation has `commitFirst`, set when git
won't commit what's staged as it goes on. There Commit is allowed and Source
Control shows its box, and Continue is blocked as `dirty_worktree` ("Commit
them first") while a tracked file has changes. "No `amend` file" isn't the
test: git commits a resolved conflict without one, and refuses with one. It is
no `rebase-merge/message` (a break, a failed exec, a commit that couldn't be
made, as when signing fails), or an `amend` that HEAD has moved on from (a
commit made at an edit, an edit being split, a fixup committed by hand) or that
a merge or cherry-pick in progress keeps git from amending. Tests:
`TestRebaseCommitsFirstWhereContinueWont` (failed before, but for the plain
edit; its merge and cherry-pick at an edit were added after, and fail with
their check taken out) and `TestBlockedActions`, on the host and in
`devpad-workspace:latest`; the sentences in `check-git-results`. The commit box
was type-checked, not tried in a browser.

## 11. A conflicted merge step is reported as paused

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go:260` (`rebasePaused`)

`rebasePaused` takes a missing `stopped-sha` to mean nothing is half-applied,
but git writes none when a `merge <label>` todo line without `-C` conflicts.

**Scenario:** an interactive rebase has `merge main` in its todo, and it
conflicts. Status is `UU a` and `Paused` is true. When Continue reaches such a
step, the notice is an error saying the rebase paused with no conflicts, while
the card lists a conflicted file and hides Skip commit.

**Fix:** never set `Paused` while status has unmerged paths, for example by
checking where the operation and the file list are combined.

**Resolution:** Fixed with 8, in "Read a stopped rebase as git's continue and
skip do": such a step has `MERGE_MSG` and `rebase-merge/message`, so it isn't
paused. Looking at unmerged paths, as suggested, would have called it paused
again once they were staged, though Skip still leaves the merge out. Paths can
also be unmerged with nothing half-applied (a stash popped at a break, a merge
an exec ran), where Skip would drop no commit: that stays paused, and its
sentences no longer say nothing conflicts or put it down to a commit. Tests:
the merge step cases of `TestRebasePausedBetweenCommits` (failed before, but
for the untracked file's) and the nested merges of
`TestRebaseCommitsFirstWhereContinueWont`, on the host and in
`devpad-workspace:latest`.

## 12. Source Control can miss a change made as an action ends

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/stores/workspaceGit.ts:153` (`refresh`)

A run stays in `runs` while its final `readStatus` is in flight, so a
file-watcher refresh that fires then is dropped by the early return, and
nothing schedules it again.

**Scenario:** status takes over a second in a large repo. A commit finishes and
its final status read starts, and the user or the assistant saves a file after
git has scanned it. The debounced refresh fires, sees the commit in `runs`,
and returns. Status shows a clean tree, and Rebase or Hand off are offered on
it, until another file event, a Refresh click or re-opening the panel.

**Fix:** record that a refresh was skipped and run it once the HEAD action is
released, or reschedule instead of returning.

**Resolution:** Fixed in "Run the status refresh an action put off", with the
first suggested fix: `refresh` records that it was put off, any status read that
begins clears that, and releasing the action runs the refresh if it is still
owed. So what happens while the action itself runs is covered by its closing
read, as before, and only what comes during that read takes another. The action
isn't held until then: files that keep changing could hold it for good. The
scenario was reproduced first, as in 4, and so were three more ways into it: a
project branch checked out, Refresh pressed, and a push that ends during the
closing read, which left its commits showing as unpushed. Checked in that
browser, before and after, with the store and the real Source Control panel; and
after: no read while the action runs and one when it ends, a push that ends
mid-rebase, files written throughout, another action begun at once, and the store
bound elsewhere meanwhile. No test covers it, as in 4.

## 13. The agent accepts rebase-skip on a paused rebase

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/components/ide/GitOperationCard.vue:127`,
`cmd/agent/git_guard.go:249` (`blockedActions`)

Only the card's `v-if` hides Skip commit on a paused rebase. CLAUDE.md wants
such rules in `blockedActions`: "a new action or state is a line there, not a
rule in each caller".

**Scenario:** a Skip dialog opened on a conflict stays open while a terminal
moves the rebase on to an `edit` stop. Confirming sends `rebase-skip`, which
the agent runs: uncommitted work is reset and no commit is left out.

**Fix:** block `rebase-skip` in `blockedActions` when `op.Paused`, with its own
reason (add it to `GIT_REASON_TEXT`), and have the card ask
`git.can('rebase-skip')`. 8 and 11 decide when `Paused` is set.

**Resolution:** Fixed in "Refuse to skip a commit on a paused rebase", as
suggested: `blockedActions` blocks `rebase-skip` as `nothing_to_skip` while
`op.Paused`, and the card no longer decides for itself. Skip commit is now
always there on a rebase, greyed out with the reason on a paused one, where it
was hidden. The scenario was reproduced first, with git 2.39 and 2.47: the
uncommitted change was lost and the commit kept. A dialog left open still
confirms, and is then refused with the reason. On 2.47 nothing is left out by
skipping at a commit that couldn't be made (signing or a hook failing) or one an
untracked file is in the way of; where it would be, after a `git reset` at a
conflict, discarding the changes and Continue leaves the commit out. Tests: the
new case of `TestRebaseAbortAndSkip` (failed before) and `TestBlockedActions`,
on the host and in `devpad-workspace:latest`. The card's buttons were checked by
rendering the component on its own, not in a browser.

## 14. The card says Continue while Continue is disabled

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/utils/gitCopy.ts:141` (`operationWaitsText`)

`operationWaitsText` knows only the conflict count and `paused`, so with
unstaged changes it still says "Continue to commit it and go on" or "Continue
to go on". The reason is only in the button's title, which touch devices don't
show.

**Scenario:** the user resolves and stages a conflict, then edits the file once
more. The card says to press Continue beside a disabled Continue, with no
visible reason on a phone.

**Fix:** when there are no conflicts and Continue is blocked, show
`git.whyNot('rebase-continue')` as the card's detail.

**Resolution:** Fixed in "Say why Continue waits on a stopped rebase". The
scenario was reproduced first, by rendering the card on its own; a paused rebase
said the same, at an `edit` with unstaged changes and at a `break` with
uncommitted ones. `operationWaitsText` takes the reason and, with no conflicts
left, says it in place of "Continue to …", after where the rebase is. The reason
isn't `whyNot`'s, which also covers actions running here, so the text would
change each time a file is staged: the store's new `whyBlocked` is the part of
`whyNot` that status gives. That also covers a rebase running in a terminal
while a fetch runs here, where the card said to Continue too. While devpad's own
Continue runs, the card says what it said before. Tests: the new cases of
`check-git-results` (failed before). The card was checked by rendering it on its
own, for each reason, not in a browser; the agent is unchanged, and
`TestRebaseContinueWaitsForUnstagedChanges` covers the reason it gives.

## 15. The published-branch warning shows when nothing is rewritten

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/components/project/ProjectBranchActions.vue:265`
(`rebaseOntoBase`)

`rebaseOntoBase` decides on `status.published` alone, so a branch already
contained in its base (a fast-forward), or already on top of it, gets the full
warning.

**Scenario:** a feature branch was merged into main by a merge request, and the
user wants main's latest. Rebase would fast-forward it and publishing would
work, but the dialog says the rebase rewrites the project's commits and the
project's copy must be deleted first.

**Fix:** warn only when the branch has commits its base lacks and isn't already
on top of it, or word the warning conditionally.

**Resolution:** Fixed in "Warn of a rebase only where it rewrites published
commits". The scenario was reproduced first, with git 2.39 and 2.47. The
suggested condition isn't quite what decides it: a branch on top of its base by
a merge commit is rewritten, since rebasing flattens the merge, and one with
commits its base lacks isn't when those are all unpublished. So Rebase is
refused, as `published_commits`, when git would replay commits that
devpad/<branch> has, and the card warns on that refusal only. The agent checks
it under its lock (`rebaseRewritesPublished`), after the fetch, since the fetch
can turn a rebase with nothing to do into one that rewrites: the card asks for
it with `keepPublished`, and leaves that out once the user confirms. It errs
towards asking: where the project's copy can't be read, and where a merge
commit's flattening happens to leave the published ones be. A branch that had
already lost commits the project has, such as one rebased before, isn't asked
about again. The warning now comes after the fetch and after the question about
unsaved files, which is asked again if it is confirmed with files still unsaved.
An agent from before `keepPublished` (develop's has the rebase action) would
ignore it and rebase with no warning, so status says it is understood
(`keepsPublished`), and without that the card warns of any published branch, as
it did. Tests: `TestRebaseKeepsPublishedCommits`, whose
cases that mustn't ask fail with the old rule, on the host and in
`devpad-workspace:latest`, and `TestGitActionDelegatesAgentRequest`. The card
was checked in a headless browser against a fake agent, before and after: no
warning for a fast-forward or a branch already on top, the warning and both its
answers, unsaved files, another refusal, and an agent without `keepsPublished`.

## 16. The apply backend still offers a Skip that keeps the commit

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go` (`gitOperationInProgress`)

Found while fixing 8. `Paused` is only worked out for the merge backend, so a
rebase on the apply backend (`rebase.backend=apply`, `--apply`,
`--whitespace=fix`) is never paused.

**Scenario:** such a rebase stops on a conflict, and the user commits the
resolution in a terminal. The card offers Skip commit, whose dialog says the
commit's changes are dropped, and skipping keeps the hand-made commit. Continue
is no way on: `git rebase --continue` fails with "No changes - did you forget
to use 'git add'?", as it also does for a resolution that leaves nothing to
commit, and only Skip gets past either.

**Fix:** HEAD differs from `rebase-apply/abort-safety` once the user has
committed. Hiding Skip then isn't enough, since Continue fails: have
`rebase-continue` run `git rebase --skip` when nothing is staged there.

**Resolution:** Fixed in "Go on from a commit made by hand on the apply backend".
The scenario was reproduced first, with git 2.39 and 2.47. A rebase on the apply
backend is paused once HEAD differs from `abort-safety`, so Skip commit is
refused, and Continue runs `git rebase --skip` there. The second half of the
suggested fix, doing so whenever nothing is staged, would lose commits: nothing
is staged either when an untracked file is in a commit's way or an
`applypatch-msg` hook fails, where the commit was never applied and git, unlike
on the merge backend, won't try it again. Nothing git keeps tells those from a
resolution that leaves nothing to commit (the index's resolve-undo outlasts the
step it is from). So until HEAD has moved, Continue with nothing staged is
blocked as `nothing_to_commit`, which the card says, and Skip commit, which then
does leave the commit out, is the way on. Skip starts with a reset, so Continue
asks git again, just before, that no tracked file has changes and no merge waits
to be committed; failing that it runs `git rebase --continue`, which refuses.
Submodules' work trees are left alone, with `submodule.recurse` too, but a
change hidden by `update-index --assume-unchanged` is reset, as Skip and Abort
do. Tests: `TestRebaseOnTheApplyBackend` (its cases of a commit made by hand,
then more staged, of a resolution to nothing and of an untracked file failed
before; those of an unstaged change and of a merge fail with their check taken
out) and `TestBlockedActions`, on the host and in `devpad-workspace:latest`; the
sentence in `check-git-results`. Submodules and hidden changes were checked by
hand with git alone, and the card not in a browser.

## 17. Hand off skips the publish after its own commit

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `frontend/src/components/project/HandoffModal.vue` (`handoff`,
`needsPublish`)

Found while fixing 4, and reproduced as it was, on 47fdb0a. `handoff` reads
`needsPublish` after its git steps, and by then the store has read status again:
the tree is clean, while the comparison with the project is the one from before
the commit. So nothing seems left to publish.

**Scenario:** a published branch that is up to date with the project has
uncommitted changes. The plan says commit, publish, start an agent; Hand off
commits and starts the agent, and publishes nothing. The task starts from the
project's copy, without the changes. From a protected branch, the new branch is
never published, so the task is asked to start from a branch the project doesn't
have.

**Fix:** decide the plan's steps once, before the first of them runs.

**Resolution:** Fixed in "Decide a hand off's steps once, and keep why it failed",
with 18, as suggested. The scenario was reproduced first, with the real dialog in a
browser against a stand-in API, from a published branch and from a protected one;
from a branch a sandbox owns it was the same. The dialog's plan followed the store
too, so while it published it no longer listed the commit, and said the work moved
to a branch from that same branch. It is worked out from the status the hand off
began with until that ends, and what it starts from, the new branch's name and the
commit message can't be changed meanwhile. The suggested fix alone wasn't enough
with uncommitted changes on a branch the project's copy has moved on from: the
plan would commit there and then publish, which the repo agent refuses (read, not
run), as the commit makes the two diverge. So that work now moves to a new branch,
as it did where the branch had commits of its own. Checked in that browser, before
and after: those four, a diverged, a detached, an unpublished and a clean branch, a
protected branch with commits and no changes, the default branch, and the dialog
part-way. No test covers it, as in 4.

## 18. A hand off that fails part-way doesn't say why

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `frontend/src/components/project/HandoffModal.vue` (`handoff`, `load`)

Found while fixing 4, and reproduced as it was, on 47fdb0a. When a step fails
after another has run, `handoff` sets `error` and calls `load`, which clears it.

**Scenario:** Hand off commits, and publishing then fails. The dialog goes back
to its form with no message.

**Fix:** have that `load` keep the error.

**Resolution:** Fixed in "Decide a hand off's steps once, and keep why it failed",
with 17. The scenario was reproduced first, as in 17, and so was another way into
it: a hand off from the default branch fails while a rebase runs, and the rebase
ending reads the workspace again. So rather than one `load` keeping the error, what
stopped the hand off and why the workspace couldn't be read are shown separately,
and reading it never clears the first. The dialog also reads the workspace again
after any failure, not only one after a git step: once the publish was done and
starting the agent failed, its plan still said to publish, and an action that moved
HEAD and ended during a failing hand off went unread, as in 4. Checked in that
browser, before and after: a failed publish, commit and start, and handing off again
after them; and after: both errors at once, and that opening the dialog again clears
them. No test covers it, as in 4.

## 19. Edits typed while an action runs are lost

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `frontend/src/views/IdeView.vue` (the `filesRevision` watcher),
`frontend/src/components/ide/EditorPanel.vue` (`reloadFiles`)

Found while fixing 5, which only covers the fetch before the action. Unsaved
changes are asked about before an action starts, and every open file is read from
disk when it ends, whatever was typed between.

**Scenario:** Pull in the Git Graph contacts a slow server, or a rebase replays
many commits. The user types into an open file meanwhile, and what they typed is
gone when it ends.

**Fix:** have `reloadFiles` keep a tab edited since the action began, saying so, or
make the editors read-only while an action that reloads files runs.

**Resolution:** Fixed in "Keep edits typed as git runs, and check merges and hand
offs again", with 20 and 21, by the first suggested fix. The scenario was reproduced
first, with the real IDE and Monaco in a browser against a stand-in API, for a file
the pull changed and for one it left alone. Read-only editors would hold up typing
for as long as a fetch takes, and for actions that change nothing, so edits are kept
instead. The store says when an action began along with what it rewrote (`rewrite`,
in place of `filesRevision` and `rewrittenFiles`), and the editor keeps a file
edited since, until its own read of the disk has ended. Where git left the file as
the edits were made on it there is nothing to say. Where it didn't, the tab is
marked and a bar above the editor says so, that saving replaces what git left, and
offers **Reload from disk**, which asks first. A file git removed stays open too.
The start is the first one's, where the user was asked to trust an SSH host key and
the action ran again. Typing counts even once saved, as git may overwrite what was
saved meanwhile; Save All saves such a file like any other. Which edits are unsaved
was wrong in two ways that would have undone this, so both are fixed: a save marked
the file clean though more was typed while it was sent, and marked another file
clean if its tab was picked meanwhile. Checked in that browser, before and after:
those, typing in one file with another unsaved, during the reload itself and during
a discard, a file removed, saved or overwritten meanwhile, the host key prompt; and
after: the bar's button, its question answered both ways, the next action, closing
and switching tabs, and the bar's look in two themes and on a phone. No test covers
it, as in 4.

## 20. The picker's Merge can run on another branch

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/components/ide/GitBranchPicker.vue` (`runBranchAction`,
`mergeBranch`), `frontend/src/components/ide/GitGraphPanel.vue` (`doAction`)

Found while fixing 6. Both ask about unsaved files and then run whatever the
answer took, checking neither the branch nor the workspace again.

**Scenario:** Merge main into feature is pressed in the branch picker, with
unsaved files. While the question is up, a terminal checks out `other`. The user
confirms, main is merged into `other`, and the notice says feature.

**Fix:** send `onBranch` from `mergeBranch`, and check `git.workspaceId` after the
question in both, as `GitOperationCard` does.

**Resolution:** Fixed in "Keep edits typed as git runs, and check merges and hand
offs again", with 19 and 21. The scenario was reproduced first, as in 19, with
status caught up with the terminal and not; so was Pull in the Git Graph, and the
picker's Merge, running in another workspace the IDE had moved to with the question
up. `mergeBranch` sends `onBranch` as suggested. The store also refuses an action
whose `onBranch` status shows isn't checked out, so an agent from before `onBranch`
is covered once status has caught up. The workspace isn't checked by each caller but
by the question itself: `confirmDiscard` resolves true only while the IDE shows the
workspace it asked about, and moving to another closes it. So the picker's switch to
a project branch, and the checkouts in a task and the Agents panel, which had the
same fault (from reading), are covered, and `GitOperationCard` no longer has a check
of its own. Checked in that browser, before and after, with the question accepted
and declined, and with an agent that ignores `onBranch`.
`TestGitActionRefusedOnAnotherBranch` covers the agent's refusal.

## 21. Hand off acts on what it read when it opened

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `frontend/src/components/project/HandoffModal.vue` (`handoff`, `load`)

Found while fixing 17, and reproduced in the same browser, for the first scenario;
the second is from reading. The comparison with the project is read when the dialog
opens, and again only after a hand off fails, files are saved from it, or an action
of this IDE moves HEAD. Nor do its git steps name the branch they are for.

**Scenario:** the dialog is open on a published, clean branch, and something in a
terminal commits. Its plan still has nothing to publish, so the task starts from the
project's copy, without the commit. Or a terminal checks out `other` just before
Hand off is pressed, within the second that status trails the repo by: the changes
are committed to `other`, and `feature` is published without them.

**Fix:** read the workspace again as Hand off is pressed, and stop to show the plan
if it has changed; send `onBranch` with its git steps.

**Resolution:** Fixed in "Keep edits typed as git runs, and check merges and hand
offs again", with 19 and 20, as suggested. Both scenarios were reproduced first, as
in 17, as was another branch checked out between the dialog's own stage and commit.
Pressing Hand off from the current branch reads the workspace again, and goes on
only if what the dialog says happens, its steps and its notes, is still what it
showed; otherwise it shows the new plan and says so, and one that can't be read
stops it. From the default branch nothing in the workspace is used, so it isn't
read. Every git step names its branch, and the new branch's creation the one it is
made from. Reading again wasn't enough by itself: a status read that a later one
overtook resolved with status still the old one, so one now waits for the read that
overtook it. Checked in that browser, before and after: those, an unseen new file,
commits new on the project, and 17 and 18's cases, whose only difference is the
terminal's commit; and after: a failed read, pressing twice, a rebase that starts or
ends during the read, a merge stopped unseen, and an agent that ignores `onBranch`.
Test: the new cases of `TestGitActionRefusedOnAnotherBranch`, on the host and in
`devpad-workspace:latest`, of which those on another branch fail with the check
taken out.

## 22. Reloading closes every file it can't read

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `frontend/src/components/ide/EditorPanel.vue` (`reloadFiles`)

Found while fixing 19, and reproduced in the same browser. A file that can't be read
once an action ends is taken to be gone, whatever the reason.

**Scenario:** a pull ends and the connection drops, or the agent answers 502, for a
moment. Every open file's tab closes, but for those 19 keeps, which say git may have
removed the file.

**Fix:** close a tab only on a 404, and leave others as they are. `readFile` throws a
plain `Error`, so it needs the status, as `ApiError` has.

**Resolution:** Fixed in "Keep open files a reload can't read, and say so", as
suggested and with two things it doesn't cover. The scenario was reproduced first, as
in 19, with a 502 and with the connection dropped, and for one open file of two.

The agent answered 400, not 404, for a file whose directory is gone too, whose path
leads through what is now a file, that is now a directory itself, or that is a
symlink to nothing, so closing on a 404 alone would have left their tabs open after
a switch of branches. `handleReadFile` answers 404 for those; a path outside
`/workspace` or a symlink loop is still a 400. A running workspace with an older
agent leaves those tabs open, marked as below, until it starts again.

A file left as it was shows what it held before git ran, so editing and saving it
would undo what git did without a word. Its tab is marked, and 19's bar says it
couldn't be read and that saving it replaces what git left, whether it has edits or
not. **Reload from disk** reads it again, asks first only if it has edits, and keeps
what is typed while it reads. A read that fails there leaves the file and the bar,
where it used to put an error in place of the editor, and one that finds the file
gone closes it, or keeps its edits. A read overtaken by a later one of the same file,
or whose tab has been closed, no longer counts, so one that fails late doesn't mark a
file read since, nor does a late success put old content back.

19's bar for a removed file no longer says "may". Checked in that browser, before and
after: the scenario, a removed file, unsaved edits the user agreed to lose, and all
of 19's, whose only differences are the bar's words and the other tab of its failed
read staying open; and after: the button in each case, saving, closing, the next
action, late reads, a failed discard, and the bar's look in two themes and on a
phone. Test: `TestHandleReadFileSaysWhenThereIsNoFile`, on the host and in
`devpad-workspace:latest`, which fails without the agent's change. No test covers the
editor, as in 4.

## 23. A connection that drops during an action leaves files stale

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `frontend/src/utils/gitResult.ts` (`unreachedGitRead`),
`frontend/src/stores/workspaceGit.ts` (`runSince`, `checkoutProjectBranch`)

Found while fixing 22, and reproduced in the same browser, for a pull; the switch to
a project branch is from reading. An action whose request fails is taken not to have
reached the agent, so no file is reloaded and HEAD counts as unmoved, but the
connection may have dropped once git had begun, or finished.

**Scenario:** the connection drops, or a proxy times out, while a pull runs, and the
pull changes an open file. The notice says only that the pull failed, the editor
shows the file as it was with nothing to say so, and editing and saving it undoes
what the pull did to it.

**Fix:** treat a request that failed other than by a 4xx the agent or devpad answered
as one that may have run: reload files and bump `headRevision`, as for an action
that did. `checkoutProjectBranch` needs the same where it throws. With 22 fixed, a
file that can't be read for the same reason stays and says so.

**Resolution:** Fixed in "Reload open files where git's answer was lost, once it's
done". The scenario was reproduced first, as in 22, by a dropped connection, a
proxy's 504, devpad's 500 and an answer cut short, for a pull and, where 23 had only
been read, the switch to a project branch. What may have run is decided as suggested
(`mayHaveRun`), but two things are done otherwise.

Reloading as the request fails isn't enough, since git may still be running. With the
agent in `devpad-workspace:latest`, a pull whose connection was dropped as it merged
went on for three seconds and then moved HEAD, and one dropped as it fetched held the
repo until the fetch ended: killing `git pull` leaves the git it started. Status says
`busy` throughout, so the store waits until status, read every 3 seconds and as files
change, shows no devpad action holds the repo. If status can't be read, files are
reloaded at once too, so that those that can't be read say so, as in 22, and again
once it can. Work for a workspace that stops meanwhile is kept until it's back, as its
open files are.

And nothing unsaved is given up for an action that may never have run, though the user
agreed to lose it for one that did: an edited file keeps its edits, marked as in 19 if
disk no longer holds what they were made on (`FilesRewrite.uncertain`). An action that
then ends with a result, and reloads every file, loses them as ever.

The notice, and the error of a switch to a project branch, now say it may have run all
the same. One case is not covered: a request devpad hasn't yet sent on to the agent
when the connection drops without devpad noticing, as status then shows the repo free.
That is moments for an action, but for a switch to a project branch it is as long as
its bundle takes to make.

Checked in that browser, before and after: those, a 4xx, edits the user agreed to
lose, git ending later, with and without a file event, typing meanwhile, a file gone
part-way, a terminal's git, the connection coming back, a discard, two at once, a
commit, a push, the next action, and the workspace stopping or the IDE moving to
another; and all of 19's and 22's, which are unchanged. Test: the new cases of
`npm run check-git-results` cover what may have run and what is then told; no test
covers the store or the editor, as in 4.

## 24. A connection that drops kills git part-way

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git.go` (`handleGitAction`, `gitCommandIn`),
`internal/workspace/git_handler.go` (`HandleGitAction`)

Found while fixing 23, and reproduced with the agent in `devpad-workspace:latest`. An
action runs under its request's context, so once the connection drops, the agent
kills git where it stands. 1's resolution mentions the same of one that times out.

**Scenario:** a checkout is updating files when the browser's connection drops. Git is
killed: some files are the new branch's, HEAD is still the old one, and
`.git/index.lock` is left, so every later action fails with git's "Unable to create
index.lock" until it is removed in a terminal.

**Fix:** have the agent run the actions that write the repo to their end, under their
own timeout, whatever becomes of the request (`context.WithoutCancel`), and the host
likewise. At a timeout, interrupt git before killing it, which lets it remove its lock.

**Resolution:** Fixed in "Let git finish when its request goes away, and stop it by
asking", as suggested and with more to it. The scenario was reproduced first, with git
2.39 and with the agent in `devpad-workspace:latest`.

Every git action now runs to its end, not only those that write the index or files, as
a killed fetch, branch delete or change of remotes can leave a lock on refs or config.
One still waiting for the repo when its request goes away never runs. A switch to a
project branch runs to its end once its bundle has arrived; a request that goes away
before that does nothing, as before. Seeding a workspace and making a repo from its
files are still given up with their request, since devpad replaces the one and the
agent removes the other. devpad waits for an action or a switch it has sent, so that a
dropped browser doesn't make an older agent, which a running workspace keeps until it
starts again, kill git.

The timeouts turned out not to hold. Only git itself was killed, and what it had
started kept its output, and so the repo, until it ended: a checkout held by a filter
took 60 seconds rather than 30, and a commit whose hook reads from the terminal was
still holding the repo, and every other action off it, after two minutes. With nothing
but the timeout to end an action now, git runs in a process group of its own. When its
time is up the whole group is asked to stop and then, five seconds later, killed, and
output still held by a process that has left the group is let go. That goes for every
git command the agent runs, so one whose request goes away, as reads and the project
repo's routes still do, leaves no lock either.

Files an action had written by its timeout stay as they are, which 27 covers.
Checked with the agent in `devpad-workspace:latest`, before and after: a checkout and
a pull whose connection drops, and a checkout and a hook reading the terminal that run
out of time, each followed by another action. Tests: `TestGitActionOutlivesItsRequest`,
`TestRepoCheckoutOutlivesItsRequest`, `TestStoppedGitRemovesItsLock` and
`TestStoppedGitIsKilledAfterItsGrace`, on the host and in `devpad-workspace:latest`,
and the host's `TestGitActionIsWaitedForOnceSent` and
`TestProjectCheckoutIsWaitedForOnceSent`, all of which fail without it;
`TestGitActionGivesUpWaitingWithItsRequest` passes before too.

## 25. A switch whose post-checkout hook fails leaves files stale

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `cmd/agent/repo_checkout.go` (`handleRepoCheckout`),
`frontend/src/stores/workspaceGit.ts` (`checkoutProjectBranch`)

Found while fixing 23, and reproduced with the agent in `devpad-workspace:latest`.
`git switch` exits with its post-checkout hook's status once it has switched, and the
agent answers any failure of it with a 409, which 23 takes to have done nothing. The
checkout action reads what it did from the repo, so it isn't affected.

**Scenario:** a repo uses Git LFS, whose hook fails where `git-lfs` isn't installed.
Switching to a project branch says it failed, but the branch is checked out, and open
files show the old one's.

**Fix:** after `git switch` fails, read HEAD, and answer as for a switch that worked,
with the hook's output, if it is the branch asked for.

**Resolution:** Fixed in "Say a switch whose post-checkout hook fails has switched", as
suggested. The scenario was reproduced first, in git 2.39 and in
`devpad-workspace:latest`: the agent answered 409, and in the browser the open file
stayed as it was.

A switch git fails is read from HEAD, on a context of its own, as one that ran out of
time while its hook ran has switched too. Where HEAD is the branch asked for, the
answer is as for a switch that worked, with what the hook printed (`hookError`), or how
it ended if it printed nothing. So files reload and views of history refresh as ever.
Git runs with `--quiet`, so that is the hook's output without git's own.

HEAD can only say so where it was on another branch before, so on the branch already
the agent doesn't run git at all: there is nothing to switch, and git could fail there
for reasons that aren't the hook's, such as a leftover `index.lock`, or conflicts a
stash left. Checking out a branch you're on used to run its hook and no longer does.

The store shows "Switched to x, but the post-checkout hook failed.", with the output
beneath, in Source Control until it's dismissed, as that is where the branch picker, a
task and the Agents panel all end up; the last two also say what they said before. A
running workspace's agent from before this still answers 409 until it starts again.

Checked in the headless browser of 23: a failed hook from the store and the picker, a
file with edits the user agreed to lose, a switch with no failure, one that ends once
the IDE is bound to another workspace, and the 409 as before. A task's and the Agents
panel's buttons were not, though they call the same store function. A hook that outlasts
the timeout was checked with the timeout shortened, on the host. Tests:
`TestRepoCheckoutWhosePostCheckoutHookFails`, on the host and in
`devpad-workspace:latest`, and the host's `TestProjectWorkspaceRepoOperations`, both of
which fail without it, and the new cases of `npm run check-git-results`.

## 26. Stopping a workspace kills git part-way

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/main.go` (`main`)

Found while fixing 24, and reproduced with the agent in `devpad-workspace:latest`. The
agent exits as soon as it is told to stop, since `ListenAndServe` returns when
`Shutdown` begins, not when it is done, and Docker kills what is left in the container.

**Scenario:** the user stops, restarts or rebuilds the workspace while a checkout is
updating files. As in 24, some files are the new branch's, HEAD is still the old one,
and once the workspace is back `.git/index.lock` makes every action fail.

**Fix:** on SIGTERM, ask the git the agent runs to stop, as at a timeout, and wait for
it, and so for `Shutdown`, within the 10 seconds Docker allows. Git a terminal runs is
killed the same way and could be asked too.

**Resolution:** Fixed in "Stop git by asking as the agent stops, and wait for it", as
suggested and with more to it. The scenario was reproduced first with the agent in
`devpad-workspace:latest`, as were the same with git run by a command, in a terminal
and in tmux.

Asking git to stop only saves its lock, as git doesn't put back the files it has
switched. So what holds the workspace repo first gets two seconds to finish, and a
checkout that does comes back on the branch asked for with nothing left over. Then every request's context ends, and the contexts of actions that outlive
theirs (`outliveRequest`), which stops their git as a timeout does, and the agent waits
for its requests, and so for what they read and tidy up after git. Nothing new starts:
the agent takes no requests from the moment it is told to stop.

Once those are done it stops the git that is left below it, as in a terminal or an
assistant's command, waiting for no such git to be left rather than for the shells and
servers that run there. The whole group is asked, so a script doesn't go on as if git
had finished. An interactive shell gives each job a group of its own and did go on to
what followed on the line, so what runs git from another group is hung up first. Git
outside the agent's own processes is left alone, as is git run as root, which it can't
ask. Such git gets no time to finish: the agent can't tell a checkout from a `git log`
in a pager.

It all ends within 9.5 seconds. A stop with no git running takes as long as before,
0.2 seconds, and one whose filter ignores being asked takes 7.6. A stop while `git
fetch devpad` waited for devpad used to wait for it without end, so Docker killed the
agent after ten seconds; it now takes 0.25.

Files a stopped checkout had written stay changed, as 27 says of a timeout. A container
keeps its agent until it starts again, so a stop of one from before this still kills git.

Checked with the agent in `devpad-workspace:latest` and `docker stop`, before and after:
a checkout by an action that finishes in time, one that doesn't and one whose filter
ignores being asked, one by a command, in a terminal, followed by another command and in
tmux, a fetch from devpad, and an idle agent with a poll open. Restarting and rebuilding
from the app were not, but ask Docker for the same stop. Tests: `TestStoppingAgent*`, on
the host and in `devpad-workspace:latest`, at least one of which fails with each part of
the fix taken out.

## 27. An action stopped at its timeout leaves files stale

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `cmd/agent/git_result.go` (`runGitAction`)

Found while fixing 24, and reproduced with the agent in `devpad-workspace:latest`. A
result says files changed if HEAD's tree or the operation in progress did, and an
action stopped part-way may have changed only files.

**Scenario:** a checkout takes over 30 seconds, as of a large branch or one with a slow
filter, and is stopped with some files written. The result has `reloadFiles` false, so
open editors show them as they were, and its error is "signal: terminated", which
doesn't say it ran out of time.

**Fix:** where the action's time ran out, set `reloadFiles` for one of
`worktreeActions`, and say so with a reason of its own. A checkout, merge or commit
may want longer than 30 seconds too, as a hook or filter runs within it.

**Resolution:** Fixed in "Reload open files where git fails part-way, and say when it ran out of time", with
28, and with more to it. The scenario was reproduced first with the checkout action, on
the host and in `devpad-workspace:latest`: a filter held past the timeout left HEAD on
the old branch and a file as the new one has it, and the result had `reloadFiles`
false and the error "signal: terminated".

A result now sets `reloadFiles` wherever git failed one of `worktreeActions`, not only
where its time ran out: 28 shows git failing part-way without that, and comparing
status before and after, as 28 suggests, misses some of it. A merge abort that a filter
fails rewrites a conflicted file and leaves it conflicted in the index, so status reads
just as before (reproduced in both gits). A failure that wrote nothing has open files
read again for nothing, but loses nothing: the IDE keeps unsaved changes for an action
that failed with HEAD where it was (`keepUnsaved`, which 23's `uncertain` became), as
the switch, merge or pull the user agreed to lose them for didn't happen, and marks a
file whose edits were made on what is no longer on disk, as in 19. One that moved HEAD
all the same loses them, as agreed.

One stopped as its time ran out has the reason `timed_out`, a fetch or push too, which
reads "It took too long, so devpad stopped it.", and "Some files may have changed
already." where files reload. One that left a rebase or merge stopped says the same,
rather than asking for its conflicts to be resolved.

Every action that writes the repo now gets five minutes, as rebases and those that
reach a server did: a checkout, a merge, a commit, staging and a discard can all run
hooks or filters. So a hook that waits on the terminal, as in 24, holds the repo for
five minutes rather than 30 seconds, unless a terminal or a stop of the workspace ends
it sooner. A running workspace's agent from before this still answers as before until
it starts again.

Found on the way and added as 31: a rebase stopped part-way, at its timeout or as the
workspace stops, drops the commit it was replaying once continued.

Checked in the headless browser of 23, before and after: a checkout that failed part-way
and one that ran out of time, each with an open file typed in and a clean one, a failed
pull that moved HEAD, a failure that wrote nothing, and a result from an agent from
before this. Tests: `TestActionStoppedAtItsTimeout`, on the host and in
`devpad-workspace:latest`, which fails without it, as does the changed case of
`TestGitActionOutcomes`, and the new cases of `npm run check-git-results`.

## 28. A switch a filter fails part-way leaves files stale

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `cmd/agent/git_result.go` (`runGitAction`),
`cmd/agent/repo_checkout.go` (`handleRepoCheckout`)

Found while fixing 25, and reproduced in git 2.39 and in `devpad-workspace:latest`, and
with the checkout action on the host. Git gives up where a required filter fails, and
by then it has written the files before it. HEAD is still the old branch, and those
files are left as changes.

**Scenario:** a repo uses Git LFS, whose filter is required, and its server can't be
reached or wants a password. Checking out a branch fails, rightly, but some files are
the new branch's, one may be gone, and open files show the old one's. The checkout
action's result has `reloadFiles` false, as in 27, and the switch to a project branch
is a 409, which 23 takes to have done nothing.

**Fix:** with 27, set `reloadFiles` where a `worktreeActions` action that failed left
status different from before it, and answer a switch to a project branch that did so
with something other than a 409, such as a result that says it failed.

**Resolution:** Fixed in "Reload open files where git fails part-way, and say when it ran out of time", with
27, and otherwise than suggested. The scenario was reproduced first, in git 2.39 and in
`devpad-workspace:latest`, with `git checkout` and `git switch` alike, and through the
checkout action and the switch to a project branch on the host.

The checkout action's result reloads files wherever git failed, as 27 says, rather than
where status changed. The switch to a project branch that git fails is still a 409, as
an IDE from before this would take any 200 for a switch, but one where git ran carries
`reloadFiles`, which devpad passes on (`AgentError.ReloadFiles`, `WriteAgentError`).
The store then reloads open files, keeping unsaved changes, as for a failed action
(`failedPartWay`). A 409 from before git runs, such as one for busy, doesn't carry it.
One that ran out of time says so in place of git's output, and a post-checkout hook
that does says so as the hook's failure, as 25 shows it.

A switch git refused over local changes, before writing anything, carries it too, so
open files are read again for nothing; they keep their unsaved changes and nothing is
marked.

Checked in the headless browser of 23, before and after: a switch git failed part-way,
one that ran out of time and one git refused over local changes, each with an open file
typed in and a clean one. Tests: `TestFailedActionReloadsFiles` and
`TestRepoCheckoutThatFailsPartWay`, on the host and in `devpad-workspace:latest`, which
fail without it but for the case of a switch refused before git runs, and the host's
`TestParseErrorSaysWhereGitFailedPartWay` and
`TestWriteAgentErrorSaysWhereGitFailedPartWay`.

## 29. A checkout whose post-checkout hook fails says it didn't switch

**Status:** Resolved · **Severity:** Nit · **Evidence:** Reproduced

**Where:** `cmd/agent/git_result.go` (`runGitAction`)

Found while fixing 25, and reproduced with the actions, on the host. 25 is the switch to
a project branch; the `checkout` and `checkout-new` actions also fail as the hook does.
Their results read what they did from the repo, so files reload, but the outcome is
`failed`.

**Scenario:** a repo uses Git LFS without `git-lfs`. Picking a local branch says
"Couldn't switch to x", and creating one "Couldn't create x", and the branch is checked
out. Where the two branches are at the same commit, as a new one is, `headBefore` and
`headAfter` are the same too, so views of history aren't refreshed.

**Fix:** where a checkout failed and HEAD names the branch it was to switch to, and
didn't before, call it done, with a reason or a field that has the notice say the hook
failed, as `projectCheckoutNotice` does.

**Resolution:** Fixed in "Say a checkout whose hook fails has switched, and finish a stop whose request goes away", with 30,
as suggested, with a field. The scenario was reproduced first with the actions on the
host, and in git 2.39 with `git checkout -b` and `--track` as well: each had switched,
and the checkout action's result was `failed`.

Where git fails a `checkout` or `checkout-new` and HEAD names the branch it was to switch
to, as it didn't before, the outcome is `done`, with no reason, and `hookError` has what
the hook printed, or how it ended if it printed nothing, or that it took too long
(`whyGitFailed`, which 25's switch now shares). `success` and `error` stay as git left
them, for an IDE from before outcomes. The checkouts run with `--quiet`, so what they
print is the hook's. As in 25, on the branch already the action doesn't run git at all,
and is unchanged: the picker asks that only of a remote's branch whose local branch is
checked out.

Source Control says "Switched to x, but the post-checkout hook failed.", or "Created x
from y, but …", with the hook's output beneath, until it's dismissed, in the words of
25's switch, which both now use (`hookFailedNotice`). As the outcome is done, views of
history refresh, a new branch's too, and open files reload as after any switch. A hand
off whose new branch's hook fails now goes on, where it stopped, and says so in Source
Control. A running workspace's agent from before this still answers `failed` until it
starts again.

Tests: `TestCheckoutWhosePostCheckoutHookFails`, on the host and in
`devpad-workspace:latest`, which fails without it, `TestHostTypesKeepEveryGitField` for
the new field, and the new cases of `npm run check-git-results`, three of which fail
without it. It wasn't checked in the browser.

## 30. A stop whose connection drops leaves the workspace shown as running

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `internal/workspace/lifecycle.go` (`Stop`), `internal/workspace/handler.go`
(`HandleStop`)

Found while fixing 26. A stop runs under its request's context. Docker finishes a stop
whose request goes away (checked with `curl` and a container that ignores SIGTERM), but
devpad gives up on it, and nothing reads the container's state again later. It isn't
new, but 26 has a stop wait for git, up to 9.5 seconds where it took 0.2.

**Scenario:** the user stops a workspace while git runs there and closes the tab before
it has stopped. The container stops, but the workspace is still shown as running, so
starting it does nothing, and its services keep running. Stopping it again puts it right.

**Fix:** stop on a context of its own, as a rebuild does from `RebuildWorkspace`. A
restart has the same shape: Docker finishes it, but devpad skips what it does after.

**Resolution:** Fixed in "Say a checkout whose hook fails has switched, and finish a stop whose request goes away", with 29,
as suggested, and for a start too. Docker's half was reproduced first, with `curl` giving
up after a second on a stop of a container that ignores SIGTERM: Docker stopped it ten
seconds later. Devpad's half was reproduced with a test whose Docker fake gives up as
its context ends, as Docker's client does: the restart failed before syncing the
services' variables, and the stop left the workspace running, its services too.

A start, stop or restart now runs on a context of its own (`outliveCaller`), with five
minutes. A start had the same shape: it waited for the agent on a context of its own,
but updated the agent, started the services and synced their variables on the request's,
so a tab closed as the agent came up left the workspace running without its services.
The start hook still gets a context that outlives the start, for an agent it resumes.
A sandbox's stop as its task's or review's round ends, and its start, are the same now:
a stop asked on a context that has ended still stops.

Tests: `TestLifecycleOutlivesItsRequest`, which fails without it at the restart, and
without the stop's or the start's part at that part. It wasn't checked against a
running devpad.

## 31. A rebase stopped part-way drops the commit it was replaying

**Status:** Resolved · **Severity:** Important · **Evidence:** Reproduced

**Where:** `cmd/agent/git_result.go` (`runGitAction`), `cmd/agent/git.go`
(`rebaseStop`), `cmd/agent/shutdown.go` (`stopAgent`)

Found while fixing 27, and reproduced with git alone and with the agent's actions, on
the host and in `devpad-workspace:latest`. Git stopped while a rebase replays a commit,
as at the action's timeout or as the workspace stops, leaves that commit at the end of
`rebase-merge/done`, unapplied, with no `message`. Status reads that as a break: paused,
with nothing to resolve, and Continue open. Continue goes on to the next commit, and the
one that was stopped is gone from the branch.

**Scenario:** a rebase of a branch with Git LFS files runs out of time part-way, or the
user stops the workspace as it runs. Source Control shows the rebase paused at commit 3
of 4 with no conflicts, and Continue finishes it without commit 3, saying it rebased.
Only the reflog has the commit.

**Fix:** where devpad stops a rebase part-way, put the commit it was replaying back at
the head of `git-rebase-todo`, so that Continue replays it, as git reschedules a pick it
couldn't start on; or abort the rebase, which writes the files again. A rebase stopped
in a terminal, as by ctrl-C, leaves the same state, so status may need to tell it from a
break too: the last line of `done` is a pick, not a break or exec.

**Resolution:** Fixed in "Replay the commit a rebase was stopped part-way through", as
suggested, by putting the step back, and at Continue as well, for a rebase stopped in a
terminal. The scenario was reproduced first with git alone, in git 2.39 and in
`devpad-workspace:latest`: a rebase whose filter was stopped at commit 3 of 4 left that
pick at the end of `done`, `git-rebase-todo` starting at commit 4, and no `message` or
`REBASE_HEAD`, and `git rebase --continue` finished without commit 3.

Where git fails a rebase, a continue, a skip or a pull (`rebaseActions`), and the last
step in `done` replays a commit or moves HEAD or a ref, with no `message` and no
`REBASE_HEAD`, and isn't already at the head of `git-rebase-todo`, the agent puts it back
there and names its commit in `REBASE_HEAD` (`rescheduleStoppedStep`): what git 2.47
leaves for a step it couldn't start on. So Continue replays it, and so does
`git rebase --continue` in a terminal. Devpad's Continue puts it back first too, for a
rebase stopped by ctrl-C, or by the workspace stopping as it ran in a terminal, where
git's own Continue still leaves it out, which the docs now say. Steps git stopped at or
put back itself are left alone: they have a `message` or `REBASE_HEAD` (2.39 leaves both
for a step it puts back, and repeats the step before it at the end of `done`), and
`REBASE_HEAD` keeps a step the user has dropped from the todo list since from coming
back. An `exec` isn't run again, as git doesn't run one that failed again unless told
to. Status needed no change: a stopped step reads as paused with nothing to resolve,
before it's put back and after, as a step git couldn't start on does, and Continue does
the right thing in both.

A commit git had made before it was stopped, as in its post-commit hook, is replayed on
itself. Checked with git alone in both gits, a rebase drops it as already applied, and
an interactive one stops at it as empty, so nothing is lost or doubled. Once continued,
the steps count one more (step 4 of 5), as after git's own reschedule. Files git had
written for the stopped commit show as changes, and Continue waits until they're gone:
the docs say to discard them, but the card says to commit them, added as 32.

Tests: `TestRebaseStoppedPartWayKeepsItsCommit`, on the host and in
`devpad-workspace:latest`, whose cases for a rebase stopped at its timeout and as the
agent stops fail without the change where git fails, and whose case for ctrl-C in a
terminal fails without the change to Continue; `TestRescheduleLeavesWhatGitStoppedAt`,
for a break, a failed exec, an edit, a conflict, a step git put back and one dropped
since, the last of which fails without the `REBASE_HEAD` check in
`devpad-workspace:latest` (in git 2.39 its `message` keeps it); and `TestStepCommit`. It
wasn't checked in the browser.

## 32. The card says to commit what a stopped rebase half wrote

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `cmd/agent/git_guard.go` (`blockedActions`), `frontend/src/utils/gitCopy.ts`
(`operationWaitsText`)

Found while fixing 31. A rebase stopped part-way through a commit leaves the files git
had written for it by then as changes. It's paused with `commitFirst`, as at a break, so
Continue is refused as `dirty_worktree`, and the card says "You have uncommitted
changes. Commit them first."

**Scenario:** a rebase runs out of time at commit 3 of 4, having written a.txt. The user
commits a.txt, as the card says, then continues: commit 3 is replayed without a.txt's
change, which is now in a commit of the user's own, with their message. Nothing is lost,
but the branch no longer has the commits it had. Discarding a.txt first, as the docs
say, keeps them.

**Fix:** where the step a rebase paused at is one it will replay, as one put back is,
say to discard the changes rather than commit them. Devpad can't tell those files from
the user's own at a break, so the agent would have to say which it is, such as with a
field on the operation.

**Resolution:** Fixed in "Say to discard what a stopped rebase half wrote", as suggested,
with a field on the operation. Confirmed first: in `TestRebaseStoppedPartWayKeepsItsCommit`
a rebase stopped at commit 3 of 4 reads as paused with `commitFirst` and a.txt changed,
Continue is refused as `dirty_worktree`, and `operationWaitsText` then gave "Paused at step
3 of 4, with no conflicts to resolve. You have uncommitted changes. Commit them first."

Status sets `replays` on a paused rebase whose Continue begins its step again: one git
couldn't start on, or was stopped part-way through, whether put back already or still to
be put back by devpad's Continue. It's read by `stoppedStep`, which `rescheduleStoppedStep`
now uses too, so the two can't disagree about which step that is; a break, a failed exec,
an edit, a conflict and a step dropped from the todo list since don't set it. There,
`dirty_worktree` says "You have uncommitted changes. Discard what git had changed for this
step, since Continue starts it again, and commit any changes of your own.", in the IDE and
in the agent's own refusal, and the paused text no longer asks for changes to be committed
once there are none. It doesn't say only to discard: at a step git couldn't start on, git
wrote nothing, so what's changed is the user's own, and devpad can't tell the two apart.
Committing stays open there, as git allows it. The host's `GitOperation` carries the field,
and the docs say what the card does.

Tests: `stoppedAtHeld` in `TestRebaseStoppedPartWayKeepsItsCommit` expects `replays` in all
three cases, and the terminal case the refused Continue's sentence, which all fail without
the change; `TestRescheduleLeavesWhatGitStoppedAt` checks it's not set at a break, a failed
exec, an edit, a conflict or a step dropped since, and is set at a step git put back where
Continue waits for changes to be committed (in git 2.47, not 2.39, which leaves a message
there); `TestHostTypesKeepEveryGitField` covers the field; and `npm run check-git-results`
checks the sentences, two of whose checks fail without the change. The agent tests pass on
the host and in `devpad-workspace:latest`. It wasn't checked in the browser.

## 33. A rebase stopped before its first commit reads as a break

**Status:** Resolved · **Severity:** Important · **Evidence:** Read

**Where:** `cmd/agent/git.go` (`rebaseStop`, `gitOperationInProgress`),
`cmd/agent/git_guard.go` (`blockedActions`)

Found by the second review, which reproduced it with git 2.39, not yet in
`devpad-workspace:latest`. A rebase on the merge backend writes `rebase-merge/` and its
todo list, then checks out the commit it rebases onto, before it begins a step. Git
stopped during that checkout, as at the action's timeout or as the workspace stops while
a filter such as Git LFS's runs, leaves the rebase with no `done`, HEAD still on the
branch, and the files the checkout had written as changes. `rebaseStop` finds no
`message` and reads it as paused with `commitFirst`, as at a break, and `stoppedStep`
finds no step to begin again, so `replays` isn't set. Continue is refused as
`dirty_worktree`, the card says "Commit them first", and the commit box is open.

**Scenario:** a rebase of feature onto main runs out of time while Git LFS checks out
main. Source Control shows the rebase paused, with f.txt deleted and .gitattributes
untracked, and says to commit them. Committing puts the half-finished checkout on
feature, deleting f.txt. Discarding them instead and pressing Continue replays feature's
commits onto feature itself, which git drops as already applied: git says it rebased,
devpad says feature already has the latest main, and feature isn't rebased.

**Fix:** read a rebase with no `done` as one that hasn't begun a step. Block `commit`
and `rebase-continue` there, or let Continue run only where HEAD is detached at
`rebase-merge/onto`, and have the card say to abort it, which puts the branch and its
files back.

**Resolution:** Fixed in "Offer only Abort at a rebase stopped as it began, and no Skip at a paused one", with the first of the suggested fixes, and with
Continue open again once HEAD is at `onto`. Reproduced first with git alone, in git 2.39 and
in `devpad-workspace:latest`: a rebase whose filter was stopped as it checked out main left
`rebase-merge/` with its todo list and no `done`, `msgnum` or `message`, HEAD on feature, a.txt
as main has it, feature's own files deleted and `.gitattributes` untracked. Once those were
discarded, `git rebase --continue` dropped both of feature's commits as already upstream, said
it had rebased, and left feature where it was. `git rebase --abort` put feature and its tracked
files back, and left `.gitattributes` untracked. Git doesn't leave this state by itself: where it
can't check out onto, as with an untracked file in the way, it says so and removes
`rebase-merge/`. Stopped in its post-checkout hook, the rebase has HEAD detached at `onto`
already, since git moves HEAD once the files and the index are written, and Continue rebases it.

`rebaseStop` now reads a rebase with no `message` and no `done`, whose HEAD isn't at `onto`, as
`notBegun` (still `paused`, but not `commitFirst`). There `blockedActions` refuses `commit`,
`rebase-continue` and `rebase-skip` as `rebase_not_begun`, whose sentence says to abort, and
leaves Abort, staging and discarding open. The card says "Stopped as it began, part-way through
checking out what it rebases onto. Abort it to put feature back.", and so does a rebase action's
notice where it left one. A rebase whose HEAD is at `onto` reads as before, paused before its
first step with `commitFirst`. Where `onto` or HEAD can't be read, it reads as not begun, which
leaves only Abort. The docs say what the card does, and that untracked files the checkout added
stay after Abort. A `git rebase -i` whose todo list is still open in an editor reads as not begun
too now, rather than as a break (checked in both gits), but status shows it busy until git ends,
as before.

Tests: `TestRebaseStoppedAsItBeganOnlyAborts`, for a rebase stopped at its timeout and by ctrl-C
in a terminal, which fail without the change, and for one stopped in its post-checkout hook,
which Continue rebases; two cases in `TestBlockedActions`; `TestHostTypesKeepEveryGitField`,
which covers the field; and `npm run check-git-results`, which checks the card's, the notice's
and the refusal's sentences, four of whose checks fail without the change. The agent tests pass
on the host and in `devpad-workspace:latest`. It wasn't checked in the browser.

## 34. A slow switch to a project branch is given up on at six minutes

**Status:** Open · **Severity:** Nit · **Evidence:** Read

**Where:** `internal/agent/client.go` (`NewClient`), `internal/workspace/sandbox.go`
(`CheckoutProjectBranch`), `cmd/agent/repo_checkout.go` (`repoCheckoutTimeout`),
`docs/04-branches.md`

Found by the second review. The agent gives a switch to a project branch ten minutes
(`repoCheckoutTimeout`), as the docs say, but the host's agent client has a six-minute
`http.Client` timeout, which the `context.WithoutCancel` in `CheckoutProjectBranch`
doesn't lift. The host gives up on a switch that takes longer while the agent goes on.

**Scenario:** a switch to a project branch whose Git LFS checkout takes seven minutes.
At six, the host's request times out, and the IDE says devpad can't tell how it ended
rather than that it took too long, while the agent goes on writing files for up to four
minutes more.

**Fix:** keep the switch, with the bundle's transfer and the reads after it, inside the
client's timeout, or give `RepoCheckout` a client with a longer one. Make the docs match.

**Resolution:** —

## 35. Confirming a published rebase asks about unsaved files twice

**Status:** Open · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/components/project/ProjectBranchActions.vue` (`updateFromBase`,
`confirmRebase`)

Found by the second review. `updateFromBase` syncs the base, then asks whether to lose
unsaved changes in open files, then rebases. Where the agent refuses the rebase as
`published_commits` and the user confirms the rewrite, `confirmRebase` calls
`updateFromBase('rebase')` again, which syncs a second time and asks about unsaved
changes again.

**Scenario:** with unsaved changes in an open file, the user rebases a published branch
whose rebase would rewrite published commits. They agree to lose the unsaved changes,
confirm the rewrite, and are asked about unsaved changes again while devpad syncs again.

**Fix:** once the rewrite is confirmed, run the rebase without syncing or asking again,
such as with a flag to `updateFromBase`, keeping its `stillOn` checks.

**Resolution:** —

## 36. A switch git refuses up front reloads open files

**Status:** Open · **Severity:** Nit · **Evidence:** Read

**Where:** `cmd/agent/repo_checkout.go` (`handleRepoCheckout`),
`frontend/src/utils/gitResult.ts` (`failedPartWay`)

Found by the second review. Every switch to a project branch that git fails without
moving HEAD answers 409 with `reloadFiles`, as 28 made it, including where git refuses
before writing anything, as where local changes would be overwritten. The IDE then reads
every open file again, keeping unsaved changes, and treats the switch as one that may
have left files changed.

**Scenario:** the user switches to a project branch with a local change to a file that
the branch changes too. Git refuses before writing anything, but every open file is read
again, and the switch is reported as one that may have left changes.

**Fix:** set `reloadFiles` only where git may have written files, such as where the
index or a tracked file differs from before the switch.

**Resolution:** —

## 37. Skip commit is open at a paused rebase on an older agent

**Status:** Resolved · **Severity:** Nit · **Evidence:** Read

**Where:** `frontend/src/components/ide/GitOperationCard.vue` (the Skip commit button)

Found by the second review. Skip commit was hidden at a paused rebase
(`v-if="!operation.paused"`) until 71cddf2, the fix for 13, which leaves it to the
agent's `nothing_to_skip`. An agent from before then never sends that, and a workspace
keeps its agent until it restarts, so with one, Skip commit is open at an `edit` or a
`break`, and says it leaves out a commit there isn't. Fallbacks for older agents were
put off after the git store, but this one can drop staged changes.

**Scenario:** devpad is updated while a workspace with an older agent waits at an `edit`
step with changes staged. Skip commit is open, and confirming it runs
`git rebase --skip`, which resets the staged changes.

**Fix:** also disable Skip commit where `operation.paused`, as before, or rely on the
agent's reason only where status shows an agent that sends it: `keepsPublished` came
later, in aff6273.

**Resolution:** Fixed in "Offer only Abort at a rebase stopped as it began, and no Skip at a paused one", with neither of the suggested fixes as such: the store
refuses the skip for an older agent, rather than the card. Its `whyBlocked` reads what status
blocks through `blockedReason` (`frontend/src/utils/gitResult.ts`), which gives `nothing_to_skip`
for `rebase-skip` where the operation is a paused rebase and status gives no reason for it. An
agent since 71cddf2 always gives one there, `nothing_to_skip`, `busy` or, since 33,
`rebase_not_begun`, so this changes only what an older agent's status says, and needs no check of
the agent's version. Since `can`, `whyNot` and `run` all read `whyBlocked`, Skip commit is greyed
out with the agent's own sentence, and a Skip dialog left open as a terminal moves the rebase on
to an `edit`, as in 13, is refused too. The docs already say Skip commit is greyed out there.

Tests: `npm run check-git-results` checks `blockedReason`, two of whose checks fail without the
fallback. It wasn't checked in the browser or against an older agent.

## 38. Hand off is refused on a branch with no commits

**Status:** Open · **Severity:** Nit · **Evidence:** Read

**Where:** `cmd/agent/git.go` (`statusBranch`), `cmd/agent/git_result.go`
(`runGitAction`'s `onBranch` check), `frontend/src/stores/workspaceGit.ts` (`whyNotOn`)

Found by the second review. An action sent with `onBranch` is refused as `other_branch`
on a branch with no commits yet. `statusBranch` reads the branch with
`git rev-parse --abbrev-ref HEAD`, which fails on an unborn branch, and returns "", and
the store's `whyNotOn` compares status's `branch`, which is "" there too.

**Scenario:** in a repo with no commits, the user hands off changed files as a task. The
dialog creates `handoff/x`, which has no commits either, then stages with `onBranch` set
to it, and the agent refuses: "Another branch is checked out now."

**Fix:** read the branch with `git symbolic-ref --short HEAD`, which names an unborn
branch, or skip the check while HEAD has no commit, in the agent and the store alike.

**Resolution:** —

## 39. Stopping git drops the errors of its signals

**Status:** Open · **Severity:** Nit · **Evidence:** Read

**Where:** `cmd/agent/shutdown.go` (`stopRunningGit`), `cmd/agent/git.go` (`stopGit`,
`killGroupAfter`, `rescheduleStoppedStep`)

Found by the second review. The signals devpad sends to stop git, and the removal of a
todo list it failed to put in place, drop their errors (`_ = syscall.Kill(...)`,
`_ = signalProcessGroup(...)`, `_ = os.Remove(next)`). CLAUDE.md allows that only on the
best-effort cleanup paths it names: Docker resources, SSH injection, sidecars and agent
readiness. A signal to a process that has already exited fails with ESRCH, which is
expected.

**Scenario:** none the user sees: a signal that fails for another reason, such as EPERM,
goes unlogged, so git that wasn't stopped leaves nothing to say why.

**Fix:** log failures other than ESRCH, and other than a missing file for the removal,
or add stopping git to the paths CLAUDE.md lists.

**Resolution:** —
