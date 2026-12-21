---
title: Branches and merge requests
summary: Pushing branches, protected branches, merge requests, reviews by you and by agents, and merging.
---

Every change reaches a project's protected branches through a merge request. Branches move between your workspace and the project only when you push or pull them, and devpad checks each move.

## The project's branches {#project-branches}

The project's branches are those in its canonical repo: the ones you've pushed, the ones agents work on (`task/<id>`), and the protected branches. In your workspace, `git fetch devpad` shows them as `devpad/<branch>`. The branch picker in **Source Control** groups branches as **Local**, **Project** and **Remote**, and tags each one the project or an agent has. If your repo's post-checkout hook fails as you switch to a branch or create one, as Git LFS's does where `git-lfs` isn't installed, the branch is checked out all the same, and a notice says so and shows what the hook printed, until you dismiss it.

## Protected branches {#protected-branches}

The default branch is always protected, and you can protect others with **Manage branches** on the Project page, such as `main` in a project that works on `develop`. A protected branch:

- changes only through a merge request: your workspace can't push to it, and no agent can own it;
- is what merge requests target, so features can merge into `develop` and releases from `develop` into `main`;
- is the only kind of branch devpad pushes [upstream](/docs/projects#upstream) when merging, and the only kind a sync fast-forwards (another branch goes upstream, or to your fork, only for its merge request's [pull request](/docs/forges#pull-requests), and takes commits back from there only when you [update the pull request](/docs/forges#updating-pull-requests));
- can't be deleted.

The **Branches** dialog sets the **Default branch**, which tasks and your workspace start from and merge requests target unless you pick another. Changing it keeps the old default protected. Under **Protected branches** it lists the default and every other protected branch, each with **Unprotect** but the default; **Protect** beside a branch under **Other branches** adds it. A project can protect up to 20 branches besides its default. Each protected branch has two ticks: **Merge automatically** for the branches devpad [merges into automatically](#automatic-merges), and **Run pipelines** for those devpad [runs pipelines on](/docs/pipelines#automatic-runs) by itself, on each new commit and on each merge request into them, whose latest result the Project page shows, and whose merge requests [merge only once their pipeline passes](/docs/pipelines#merge-gate). A branch's row says when a pipeline guards it, and warns when it merges on a review agent's approval alone. Changes take effect when you press **Save**; until then the dialog marks each branch whose protection would change as **unsaved**.

If you're on a protected branch in your workspace, Source Control says so and offers **New branch**: start a branch, push it, and open a merge request.

## Pushing {#publishing}

Your workspace's repo has the project as a remote named `devpad`, and pushing a branch to it sends the branch to the project, where merge requests and agents can see it. Press **Push to devpad** on your branch's card in Source Control or in the **Git Graph**, which push the branch you're on as `git push devpad <branch>` does, or run that in a terminal (a plain `git push` does the same, since `devpad` is the workspace's default push remote). Either way, a branch that tracked nothing tracks `devpad/<branch>` once pushed, as `git push -u` would leave it, so a plain `git pull` in a terminal pulls from the project's copy. The IDE shows a [notice](/docs/getting-started#notices) for every push, whether you, a script or the assistant made it.

Your branch's card says how it stands against the project's copy, `devpad/<branch>`: **Not on devpad yet**, how many commits there are to push, or that it's up to date. **Push to devpad** is greyed out, and says why when you point at it, while there's nothing to push or devpad would refuse the push. Devpad refuses a push:

- **to a protected branch**: merge into it through a merge request;
- **to a branch an agent's sandbox owns**: you can pull and follow an agent's branch, but not push to it; check it out under a new name to take it over;
- **that isn't a fast-forward**: if `devpad/<branch>` has commits yours lacks, merge it first. Force-pushes are refused; after a rebase, replace the project's copy from Source Control instead (see [Rebasing a pushed branch](#rebasing-a-published-branch));
- **of a branch already being pushed**: try again in a moment.

When a branch with an open merge request is pushed, the merge request moves to the new commit. Source Control's card also says when `devpad/<branch>` has commits you don't (**Pull**), and under it **Update from &lt;base&gt;** brings in the latest of the branch you're merging into: see [Updating a branch](#updating-a-branch).

The **Git Graph**'s **Push to devpad** and **Pull** and the status bar count the same commits as the card, against the project's copy, not against what git last fetched: the status bar says **Comparing…** until devpad has compared your branch with the project, and **Not compared** when it couldn't. The graph's **Pull** brings in the project's copy of a branch the project has, whatever your branch tracks.

`git push origin` is refused: `origin` is a read-only view of the upstream. `git push devpad :<branch>` is refused too: branches are deleted in the Branches dialog.

## Reading the Git graph {#git-graph}

The **Git Graph** shows your workspace's history across all its branches, newest first. Each branch has a line of its own, in one colour, from its latest commit down to the commit it started from, and a band behind the commits made on it.

- The leftmost line is the project's default branch. A copy of it that is ahead of yours, such as `devpad/main` when your `main` is behind, has its own line in the same colour until you pull.
- A ring is a merge: the line that leaves it to the side leads to the branch it merged.
- The commit you have checked out has a halo. Uncommitted changes show above the commits, with a dashed line down to it.

## Updating a branch {#updating-a-branch}

When the branch you're merging into has moved on, **Update from &lt;base&gt;**, under your branch's card in Source Control, fetches the project's latest copy of it (your merge request's target, or else the default branch) and brings it into your branch in one of two ways:

- **Merge** merges it into your branch. Your commits stay as they are, so the branch pushes as usual.
- **Rebase** replays your branch's commits on top of it, as `git rebase devpad/<base>` does, so the branch reads as if you'd started it from the latest &lt;base&gt;. The replayed commits are new ones: read [Rebasing a pushed branch](#rebasing-a-published-branch) before you rebase a branch the project already has. Rebase needs your changes committed first, and waits until devpad has compared your branch with the project.

Both reload your open files, so if any has unsaved changes once the fetch is done, devpad asks before it goes on. Neither runs if another branch has been checked out meanwhile.

What you type in an open file while git works, here or in a pull, a merge from the branch picker or a switch of branches, is kept. If git changed that file too, its tab is marked and the editor says so above it: saving it replaces what git left, and **Reload from disk** gives up your unsaved changes for it. An open file devpad can't read again once git is done, such as when the connection drops, stays open as it was and says so in the same way; one that git removed closes, unless you've typed in it meanwhile.

Devpad never stops git for taking long: a pull over a slow connection, or a checkout with hooks and filters such as Git LFS's, runs until it's done. Once git has worked for a few seconds, Source Control shows what it's doing and for how long, with **Stop**, and so does the status bar along the foot of the IDE. **Stop** stops git where it is, as ctrl-C does in a terminal; a switch to one of the project's branches stopped while devpad is still bringing the branch into your workspace never begins. Git works in your workspace, not in your browser, so it carries on if the connection drops or you close the tab, and devpad says what it did once the connection is back. Another tab open on the same workspace shows it too, and can stop it. Stopping, restarting or rebuilding the workspace gives what git is doing for you here a couple of seconds to finish, then stops it, and stops git in a terminal or an assistant's command straight after. If the workspace starts again while git works, devpad can't tell you how it ended, and says so: it reloads your open files, keeping every unsaved change, whether or not you'd agreed to lose it. A checkout or merge that git gives up on part-way, as where Git LFS can't reach its server, or that is stopped, can leave some files already changed, which show under **Changes**, but nothing that keeps git from working once it's over or the workspace is back. Devpad reloads your open files after git fails or is stopped, as it does after a switch, but keeps your unsaved changes, since what you agreed to lose them for didn't happen.

A workspace that was running when devpad was updated keeps the older version of devpad's agent until it starts again. Source Control says so there and greys out its actions until you restart the workspace, from **Workspace Info**, which updates it.

Either can stop on a conflict: see [Conflicts](#conflicts).

### Rebasing a pushed branch {#rebasing-a-published-branch}

A branch you haven't pushed pushes as usual once rebased. One you have can't simply be pushed again: a push only adds to the project's copy, so once a rebase has rewritten commits the project's copy has, the branch has diverged from it, and **Pull** would merge the old commits back in. So once it has fetched, **Rebase** asks before it starts if it would rewrite commits the project's copy has, and says what replacing the project's copy would then do. **Rebase anyway** rebases at once, onto what it fetched, without asking about unsaved files again. Your yes is for your branch as it was asked about: if it has changed meanwhile, such as by a commit in a terminal, devpad doesn't rebase and says the branch has changed, so look it over and rebase again. It doesn't ask where none would be, since the rebase then leaves the branch no harder to push: when the base already has everything the project's copy has, as after a merge request merged it, so that at most commits you haven't pushed are replayed, or when your branch is already on top of the base.

To push it, press **Replace project's copy**, which the branch's card offers once your branch and the project's copy have diverged. Devpad asks first, saying how many commits only the project's copy has, which replacing drops from the project, and what follows the branch:

- its open merge request moves to your rebased branch, as after any push;
- its [pull request](/docs/forges#rebasing-pull-requests) keeps the old commits until you update it, which then replaces its branch on the forge too.

Devpad replaces the project's copy only with the commit you saw, and only while the project's copy is still at the commit it was when you agreed: if either has moved since, as when someone pushed to it meanwhile, it refuses, and you look again. It never replaces a protected branch, or a branch a task's agent owns: the agent rebases those itself, when you [send it back](/docs/forges#rebasing-pull-requests) asking for a rebase. A rebase you pushed from a terminal with `git push --force devpad` is refused; replace the project's copy from Source Control instead, so only you decide what it drops.

## Conflicts {#conflicts}

When a merge or rebase stops on a conflict, whether you started it from **Update from &lt;base&gt;**, the branch picker or the terminal, Source Control says what stopped, and how far a rebase got, in place of your branch's card. Each conflicted file is listed once under **Changes**, marked **!**. Resolve it in the editor, then stage it to mark it resolved. Staging a file that still has conflict markers (lines starting `<<<<<<<` or `>>>>>>>`) asks first, since it would mark the conflict resolved with them in it: **Stage anyway** stages it as it is. **Stage all** and **Commit all** leave conflicted files out, so nothing is committed until each one is resolved. **Unstage all** leaves conflicted files as they are, and a conflicted file can't be unstaged on its own: resolve it and stage it instead.

Once every conflict is resolved:

- for a merge, commit to finish it, even when the files you kept leave nothing that differs from your branch, or **Abort merge** to put your branch back as it was before the merge;
- for a rebase, **Continue** commits the commit with its own message and goes on to the next one, which may conflict too. **Skip commit** leaves the commit out, and drops what you've changed since the rebase stopped. **Abort** puts the branch back as it was before the rebase. Continue waits until every change to a tracked file is staged or discarded, and Source Control says so while it does. Changes in a submodule don't count unless you've staged them, for **Continue** or for starting a **Rebase**. A commit whose resolution leaves nothing to commit is left out. A rebase on git's `apply` backend (`git rebase --apply`, or `rebase.backend` set to `apply`) is the exception: it won't go on with nothing staged, nor try a commit again once an untracked file is out of its way. Continue is greyed out there: stage what the commit should change, or use **Skip commit** to leave it out.

A rebase can also pause with nothing to resolve: at an `edit` or `break` step of one you started in the terminal, after an `exec` that failed, when an untracked file is in a commit's way, when git was stopped part-way through a commit, or once you've committed a conflict's resolution yourself in the terminal. **Continue** goes on from there. There's no commit to skip, so **Skip commit** is greyed out.

Git is stopped part-way through a commit where you stop a rebase with **Stop**, the workspace stops while it runs, or you press ctrl-C in the terminal. **Continue** replays that commit. `git rebase --continue` does too after a rebase devpad ran, but would leave the commit out after one you ran in the terminal. Files git had already changed for the commit show under **Changes**: discard them first, since the commit brings them back, and commit any changes of your own. Continue is greyed out until you have, and Source Control says so. The same goes for a commit an untracked file was in the way of, which Continue tries again.

A rebase stopped in the same ways before its first commit, while it was still checking out the commit it rebases onto, which can take a while with Git LFS, has left your branch where it was, but the files it had checked out by then show under **Changes**. **Continue** would replay your branch's commits onto the branch itself and change nothing, and committing would put those files on your branch, so Source Control greys out **Continue**, **Skip commit** and committing, and says to **Abort**, which puts the branch and its files back. Files the checkout had added that your branch doesn't have stay, untracked: delete them if they aren't yours.

At an `edit`, Continue adds what you've staged to that commit. After a `break` or a failed `exec`, or once you've made a commit of your own at an `edit`, git has no commit to put your changes in and won't go on with them uncommitted, so Source Control lets you commit: commit the changes to tracked files there, or discard them, then **Continue**.

Until the merge or rebase is finished or aborted, devpad won't switch branches, start a new branch, merge, rebase, pull or push: each would leave it half done, or miss what it's about to change. During a rebase you can't commit from Source Control either, since Continue does, except where a paused rebase needs your changes committed first. Their buttons are greyed out, and say why when you point at them. The same goes for a cherry-pick or revert that stops part-way in a terminal, including one of several commits whose stopped commit you've committed: finish it (`git cherry-pick --continue` or `git revert --continue`) or abort it there first.

Devpad also runs one git action at a time in your workspace. Staging, unstaging, discarding and committing wait a few seconds for one another, so you can stage one file after another. Anything else that would change your files waits while another action runs, or while a rebase, merge, cherry-pick, revert, `am` or pull runs in a terminal: its button is greyed out until that finishes. Fetching and deleting branches don't change your files, so they go on beside other actions, and git running in a terminal doesn't hold them up. A push takes your branch's commits as they are, so **Push to devpad**, wherever it's offered, waits while devpad commits, merges, rebases, pulls or switches branches in your workspace.

## Deleting branches {#deleting-branches}

Only you delete branches, from the **Branches** dialog: the bin beside a branch under **Other branches**, then **Delete**, deletes it at once, without Save. A branch can't be deleted while it's:

- protected, or the default branch;
- owned by a sandbox (**used by a sandbox**);
- the source of an open merge request (**used by merge request !N**): merge or close it first;
- worked on, or started from, by a task that isn't merged or cancelled (**used by task #N**): cancel or delete the task first.

Devpad also refuses if the branch has moved since the dialog showed it, so you never delete commits you haven't seen.

The bin beside a **Local** branch in Source Control's branch picker deletes only your workspace's copy, never the project's. If the branch has commits that aren't merged into the branch it tracks (or, when it tracks none, the branch you're on), git refuses, and the dialog asks again: **Delete anyway** deletes it and those commits with it.

## Merge requests {#merge-requests}

A merge request asks to merge one branch into a protected branch. Open one:

- from **Source Control**, with **Merge request** under the branch's card (**Push and open** pushes it first);
- from the **Merge requests** list, with **New merge request**: pick the branch to merge and the protected branch to merge it **Into**;
- by asking the [assistant](/docs/tasks#the-assistant), which names the branch to merge into and waits for your approval; the merge request's activity says the assistant opened it;
- automatically, when a [task's agent](/docs/tasks#how-a-task-runs) finishes with new commits: devpad opens a merge request from the task's branch into the default branch.

A branch has at most one open merge request. The source can itself be protected, as when releasing `develop` into `main`.

The merge request's **Overview** has its description, the merge card, the [pull request](/docs/forges#following-pull-requests) it became if you opened one, its [pipeline](/docs/pipelines#merge-requests) and, when the change touches the pipeline file, the [pipeline it proposes](/docs/pipelines#proposed), and its **Activity**: reviews, comment threads, and each push to the branch. When the change deletes tests or changes the files its jobs depend on, a **Look closely** card lists them, and the list of merge requests marks it with an eye: see [The look-closely mark](/docs/pipelines#look-closely). **Changes** shows the diff file by file; click a line number to comment on that line. When the branch and its target have more than one merge base, as when the branch brought in work that later merged into the target too, a diff from any one of them can miss work of the target that merging the branch would undo, so **Changes** shows what merging the branch changes on the target instead, and says so.

## Threads {#threads}

Each comment starts a thread that can be replied to and resolved. Resolved threads fold away. A thread marked **blocking** must be addressed before the change can merge: comments in a review that requests changes are blocking. The review agent resolves the threads a later commit addresses, and you can resolve or reopen any thread.

So that an agent can't hide text from you that another agent would still read, HTML in a merge request's description, reviews and comments shows as the text it is, not rendered, and so does Markdown that would otherwise show nothing, such as a `[//]: # (...)` comment, or show only on hover, such as a link's title.

## Reviews {#reviews}

**Review** on a merge request opens your review: a summary, the line comments you've added to it, and a verdict, **Comment**, **Approve** or **Request changes**. On a task's merge request, requesting changes records your feedback on the task, and **Send the feedback to the task's agent now** sends it straight away; otherwise use **Send back to agent** later. Where the merge request became a pull request, **Send back** also takes the maintainers' reviews and comments you pick from it (see [Maintainer feedback](/docs/forges#maintainer-feedback)).

A **review agent** reads the change in a sandbox of its own, leaves comments and a verdict, and resolves the threads the change addresses. Start one under **Agent review** in the sidebar, or let the project start one on each new merge request (**Review new merge requests automatically**, on by default). Where a [pipeline guards](/docs/pipelines#merge-gate) the merge request, the automatic review starts once its pipeline passes, and the review agent is told how each job went, but never what a job printed. **Re-review** runs the last agent review again on the latest commit. If devpad no longer offers that review's model, the new review uses your default model for the agent, or else the task's.

The review agent takes its instructions, `AGENTS.md` and [skills](/docs/tasks#skills), from the branch the change would merge into, at the commit it compares against, never from the change itself: a change can't tell its reviewer how to review it.

## Auto-fixing reviews {#auto-fixing-reviews}

On a task's merge request, a review can send the changes it requests to the task's agent and review the commits it answers with: tick **Send requested changes to the task's agent, and review its fixes**, as automatic reviews of task merge requests do. Where a pipeline guards the merge request, the next review waits until the pipeline passes on those commits; a failure goes back to the task's agent first (see [When a pipeline fails](/docs/pipelines#failures)). That goes on for up to three reviews. The third review's requested changes are recorded on the task but wait for you, and a review of yours ends the loop.

A review spends from its own budget and, on a task's merge request, from the task's too. If a review stops because a budget ran out, **Raise and continue the review** resumes it where it stopped, in the same sandbox, on the same model unless devpad no longer offers it. See [Budgets](/docs/ai#budgets).

## Merging {#merging}

The merge card lists where the merge request stands: approvals, open threads, reviews or agents still at work, conflicts, and its latest [pipeline](/docs/pipelines#merge-requests). These are for you to weigh, but for the pipeline of a merge request into a branch ticked under **Run pipelines**: that one has to pass before it merges, unless you confirm **Merge anyway**, which the merge request records (see [The merge gate](/docs/pipelines#merge-gate)). Only you can merge, since agents and the assistant have no way to, unless the target is a branch devpad [merges into automatically](#automatic-merges). Pick a **Merge strategy**:

- **Merge commit** keeps every commit and records a merge commit.
- **Squash** combines the branch into a single commit. It isn't offered when the source is a protected branch.
- **Fast-forward** moves the target forward with no new commit, if the target hasn't moved on.

With an upstream, **Push &lt;target&gt; upstream** (on by default) pushes the target after the merge. Only the commit that was reviewed merges: if the branch has moved since, review the new commits first.

If the branch conflicts with its target, the card lists the conflicting files; on a task's merge request, **Ask the task's agent to resolve them** has the agent merge the target in. Merging a task's merge request marks the task **Merged**.

**Close merge request** closes it without merging. It can't be reopened, and the branch stays.

In a project with an upstream on GitHub or GitLab, **Open pull request** at the top of an open merge request proposes the change to the upstream instead: devpad pushes the branch to your fork, or to the upstream, and opens a pull request there. See [Pull requests](/docs/forges#pull-requests).

In a [contribution project](/docs/forges#contribution-projects), whose changes land through pull requests, nothing merges in devpad: the merge card's main action is **Open pull request** in place of **Merge**, and the merge request merges when the upstream's maintainers merge its pull request.

## Automatic merges {#automatic-merges}

Under **Merge automatically** in the **Branches** dialog, tick the protected branches whose task merge requests should merge without you. None are ticked until you tick them, and a branch that stops being protected drops off the list. When a review agent approves a task's merge request into one of them, devpad merges it at once, with a merge commit, and marks the task **Merged**. It never pushes upstream: that stays with you. A [contribution project](/docs/forges#contribution-projects) merges nothing automatically: turning on **Changes land through pull requests** unticks every branch, and none can be ticked while it's on.

If you want to look at merge requests before they merge, don't tick their branch. Never tick a release branch such as `main`. Unless a [pipeline guards the branch](/docs/pipelines#merge-gate), the review agent's approval is the only thing standing between a change and the branch, and a change can carry text that tries to talk its reviewer into approving it; the Branches dialog warns about each branch merged into automatically that no pipeline guards. The review agent is told that approving merges the change, so it approves only what it could check. Even with a pipeline, its judgment still counts: a pipeline can't tell a weakened test from a sound one.

When a pipeline guards the branch, an approval merges only once the merge request's pipeline has passed on the change merged onto the branch as it is then. An approval that comes while the pipeline is still queued or running waits for it, and the merge card says **Merging into &lt;target&gt; once the pipeline passes**; devpad merges when it passes. The pipeline tests what the review couldn't, the change together with what landed since, so a branch that moved after the review no longer stops the merge once the pipeline passed on its new commit. A pipeline that fails, couldn't run or was cancelled is the reason the review gives for not merging. Devpad never merges automatically over the pipeline.

Devpad merges only what the review saw, so the approval doesn't merge the change when, by the time the review ends, or the pipeline it waits for:

- the branch has new commits, or, unless a pipeline guards it, the target has moved since the review read the change, even by another merge landing at the same moment;
- another review, yours or an agent's, has started since;
- a blocking thread is open;
- the task isn't **In review**, for instance because it was sent back to its agent;
- it adds, changes, renames or deletes the pipeline file, `.devpad/pipeline.yml` or `.devpad/pipeline.yaml`: a change to the jobs that grade merge requests, or to whether any do, is yours to merge, and the merge card says **Won't merge automatically** from the start. Devpad checks this again on the very files the merge would land, so no history can change the pipeline file unseen;
- it adds, changes, renames or deletes `AGENTS.md` or anything under `.devpad/skills/` or `.claude/skills/`: review agents take their [instructions](/docs/tasks#skills) from the target, so a change to them would tell every later reviewer how to review, and text that talked one reviewer into approving it would then speak to all of them. The merge card says **Won't merge automatically** from the start, and devpad checks this again on the very files the merge would land;
- it has more than one merge base with the target: **Changes** shows what merging it does, but the review agent can't read that in its sandbox, so it may have missed work of the target the merge undoes, and the merge card says **Won't merge automatically** from the start;
- the review agent failed or was stopped after approving, or devpad restarted before it finished;
- the pipeline that guards the branch failed, found the change doesn't merge, couldn't run or was cancelled;
- the merge fails, for instance on conflicts.

Devpad merges once the review agent has finished, and its pipeline passed where one guards the branch, and until then the merge card says **Merging into &lt;target&gt; automatically**. If devpad stops after the agent finished but before it merged, or while the merge waits for its pipeline, it decides again as it starts. Changing the **Merge automatically** or **Run pipelines** ticks, or the pipeline setting, decides again at once under the new rules, and closing or merging the merge request yourself ends the wait. When the approval doesn't merge the change, the review says **Not merged automatically** and why, and so does the merge card while that review is the latest: merge it yourself, or have a review agent review it again. An approval that came before you ticked its branch doesn't merge the change either. Only merge requests devpad opens for tasks merge automatically; your own and the assistant's never do, and neither does your own approval, since you can merge it yourself. A merge request that devpad merged says **Merged automatically**, and so does its merge commit.
