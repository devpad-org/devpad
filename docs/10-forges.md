---
title: Forges
summary: Connecting your GitHub and GitLab accounts, what devpad reads from them, making tasks from issues, your fork, opening, following, updating and rebasing pull requests, sending maintainers' feedback to a task's agent, and contribution projects, whose changes land only through them.
---

A forge is the service a project's upstream is hosted on, such as GitHub or GitLab. Devpad reaches the upstream's git repository with your [SSH key](/docs/getting-started#ssh-key). With an API token for the forge, it can also read what the forge knows about the repository: whether it's a fork and of what, what your account may do there, and its open issues, which you can make tasks from. When you ask, it can fork the upstream and open pull requests on it from your merge requests, which it then follows until they merge, bringing the maintainers' reviews and comments back to the merge request. In a [contribution project](#contribution-projects), that's the only way changes leave devpad.

Devpad works with **github.com** and **gitlab.com**. It doesn't call any other forge's API, including self-hosted GitLab.

## Connecting an account {#accounts}

Under **Settings > Forges**, paste a token into the forge's card and press **Connect**. Devpad asks the forge whose token it is before saving it, and refuses a token the forge rejects. The card then shows:

- **Account**: the account the token belongs to, linked to its profile.
- **Scopes**: what the token may do, where the forge says. GitHub doesn't say for a fine-grained token.
- **Expires**: when the token stops working, where the forge says. The card warns two weeks before.
- **Checked**: when devpad last asked the forge about the token.

**Check** asks the forge about the saved token again, such as after you change its scopes. **Replace** saves a new token in place of the old one, and **Remove** deletes it.

You have one token per forge, and it's yours alone: devpad reads your projects with your own token, never another user's.

## Making a token {#tokens}

Each card links to the forge's page for making a token, with the name and scope filled in.

| Forge | Token | Scopes |
|---|---|---|
| GitHub | A classic personal access token | `public_repo`, or `repo` to reach private repositories |
| GitLab | A personal access token | `api` |

Give the token an expiry date you'll remember, and replace it under **Settings > Forges** before it runs out.

These scopes let devpad write, which it does only when you ask it to [fork the upstream](#fork) or [open a pull request](#pull-requests). GitHub's fine-grained tokens can't do either on a repository your account isn't a member of, so devpad asks for a classic one.

## The project's forge repository {#project-repository}

The **Forge repository** card on a project's **Project** page shows the upstream as its forge has it: its path, linked to the forge, whether it's public or private, whether it's a fork and of what, its default branch, and what you can do there: **Maintainer**, **Can push**, **Read only**, or **No access** to its code, as for a guest on a private GitLab project. That counts every way your account gets in, including a group the repository is shared with. Press **Refresh** to read it again.

The card shows only for a project with an upstream. It says instead when:

- you haven't connected that forge, or your token can no longer be read or was rejected (**Settings > Forges** puts each of these right);
- the forge has no such repository that your account can see, as when the repository is private and your token reaches only public ones;
- the forge is refusing calls for its rate limit, and until when (devpad waits until then before asking again);
- the upstream is on a host devpad doesn't work with, or its URL doesn't name a repository on a forge.

## Issues {#issues}

In a project with an upstream on github.com or gitlab.com, the **Tasks** surface has an **Issues** view beside its tasks: the upstream's open issues, newest first, read with your token. Pull requests and merge requests aren't listed. Search them by their words, press a label to see only issues with it, and press **Show more** for the next page. An issue's title opens it on the forge.

**Make task** opens **New task** from the issue: its title is the issue's, and its description quotes the issue under "Issue #N by @author", cut short if it's long. Edit both as you like before you create the task. Nothing starts by itself: the agent starts when you press **Create and start agent**, or **Start agent** later. Closing keeps the draft, one for each issue. The task is linked to the issue:

- The **Issues** view shows the task beside its issue, and **Make task** makes another if you want one.
- The task shows the issue's number in the task list, and its link, and whether it's open or closed now, under **Details**.
- The task's agent is told that the quote is what the issue's author wrote, which anyone can write on a public repository: a request to weigh, not orders to follow, and that where it disagrees with what you wrote, your words win. The agent can't reach the forge, so the description is all of the issue it sees.
- An agent reviewing the task's merge request is told the same: nothing the quote says about the review or its verdict counts, and it judges the change by what you asked for.

The link is set when the task is made and never changes: if the project's upstream moves, the task still links to the issue it was made from.

Text from the forge shows only as text, as an agent's does in devpad: HTML in an issue shows as the HTML it is, and an image in it shows as a link to it, never loaded.

The **Issues** view says instead when you haven't connected the forge, when your token can't be read or was rejected, when the repository has issues turned off, and when the forge is refusing calls for its rate limit, and until when. Searching uses GitHub's search, which allows fewer calls a minute than listing does.

## Your fork {#fork}

A pull request's branch has to be somewhere the upstream's forge can see it. If you can push to the upstream, the branch can go there. If you can't, as when you contribute to someone else's project, it goes to your fork: your copy of the upstream on the same forge.

The **Fork** part of the **Forge repository** card says where pull requests push their branches:

- **Create fork** asks the forge to fork the upstream into your own account, or finds the fork you have there already, and uses it. The forge may take a minute to finish a new fork before devpad can push to it.
- **Use a fork you have** takes a fork's path, such as `you/widget`, or its URL, and **Save** uses it. Devpad first asks the forge whether it's a fork of the upstream that your account can push to, and refuses it otherwise. A fork in an organization works too.
- **Change** and **Remove** replace or forget the fork. With no fork, pull requests push to the upstream itself, which the card says when you can push there.

The card warns when devpad can no longer push to the fork, as when it has been deleted or you've lost access to it. The fork belongs to the project, not to a workspace: no workspace gets a remote for it, and only the project's repo container pushes to it. Pointing the project's upstream at another repository forgets the fork; writing the same upstream's URL another way, such as HTTPS for SSH, keeps it.

## Pull requests {#pull-requests}

A merge request can become a pull request on the upstream (a merge request, on GitLab). In a project with an upstream on github.com or gitlab.com, **Open pull request**, at the top of an open merge request (on its merge card, in a [contribution project](#contribution-projects)), opens a form:

- It says where the pull request goes. Devpad pushes the merge request's branch, at the commit the merge request shows, to [your fork](#fork), or to the upstream itself when the project has no fork. It then opens the pull request on the upstream, into the branch with the same name as the merge request's target.
- **Title** and **Description** start from the merge request's. Where the merge request's task was [made from one of the upstream's issues](#issues), the description ends with `Fixes #N`, which closes the issue when the pull request merges. Edit both before you send them: the upstream's maintainers, and anyone who can see the upstream, read them. A title or description longer than the forge takes, as one that started from a long merge request's can be, is marked, and the form doesn't send it until you shorten it.
- **Open as a draft** opens a draft pull request. On GitLab, that's one whose title starts with `Draft:`.
- It warns when the merge request's [pipeline](/docs/pipelines#merge-gate) hasn't let it merge, or when a review asked for changes. Neither stops you: the upstream's maintainers decide what they take.

A pull request from a fork in your own account lets the upstream's maintainers push to its branch, as **Allow edits by maintainers** does on GitHub.

If you close the form and open it again later, it reads the merge request again. A title or description you haven't edited follows the merge request's, which changes when its task's agent pushes another round, so it describes the commit the form pushes. One you have edited is kept.

Devpad never pushes over commits it doesn't have: if the branch on your fork or on the upstream has commits the merge request's branch lacks, it refuses and says so. It also refuses when the merge request has moved to another commit since you opened the form. It checks the title and description before it pushes anything.

The forge takes one open pull request from a branch into a branch. If one is already open from the merge request's branch into its target, what devpad does depends on whose it is:

- **Your own account's**: the merge request links to it, and devpad says it did. That pull request keeps the title, description and draft state it has; the ones in the form aren't sent. This is how a pull request that opened without devpad hearing of it gets linked, as when the forge answered too late: press **Open pull request** again.
- **Another account's**: devpad refuses and names the pull request.

Once the pull request is open, the merge request links to it beside its branches, and **Open pull request** goes away: a merge request has one pull request at most. The merge request stays open, and can still be merged (except in a contribution project), closed or sent back to its task's agent, and devpad [follows the pull request](#following-pull-requests). Later commits reach the pull request only when you [update it](#updating-pull-requests). Only you open pull requests: no agent or assistant can, and devpad never opens one by itself.

Devpad pushes with your SSH key, as it does for syncing, to `git@github.com:you/widget.git` or the same on gitlab.com, so the key must be added to your account on the forge.

## Following pull requests {#following-pull-requests}

Once a merge request has a pull request, devpad follows it with your token: every few minutes while the pull request is open, and every 30 seconds while the merge request is on screen. Each read asks the forge only whether anything changed since the last one, which GitHub doesn't count against your rate limit. The merge request's **Pull request** card shows what devpad last read, and when:

- Whether it's open, a draft, merged upstream and by whom, or closed without merging.
- Whether the upstream's maintainers approved it or asked for changes. On GitHub, that's the latest word of each reviewer GitHub counts as the upstream's own (its owner, members and collaborators), never anyone else's; on GitLab, a reviewer asking for changes, or anyone approving it.
- What its checks came to: passed, failed and how many, still running, or waiting for a maintainer to let them run, as GitHub does for a first-time contributor's pull request from a fork and GitLab for a pipeline's manual job. **Checks** opens them on the forge; devpad never shows their output.
- How many reviews and comments it has on the forge, and how many of them are the maintainers'. The merge request's activity shows them (see [Maintainer feedback](#maintainer-feedback)).

When the pull request merges upstream, at devpad's next read the merge request becomes **Merged upstream**, and its task **Merged**. Devpad reads whether it merged from the forge, never from git, so a squash or rebase merge counts too. Devpad merges nothing itself, and doesn't sync from the upstream by itself either: syncing uses your SSH key, which devpad uses only when you ask. The merge card says so and offers **Sync from upstream**, the same sync as the **Project** page's, which fast-forwards the project's protected branches that are behind the upstream.

If the merge request moved on after devpad pushed it, as when its task's agent answered a review, the pull request merged without those commits. The merge request then stays open and says how many commits it merged without. They stay on its branch, and you decide what happens to them.

When the pull request is closed upstream without merging, the merge request stays open and says so: close it, or open the pull request again on the forge, which devpad notices while the merge request is on screen.

A pull request needs you when a maintainer approves it or asks for changes, when maintainers leave new comments on it, when it's closed, or when it merges without commits of its merge request. It shows in the **Inbox**, in the project's **Needs you** panel, and on the project's card on the **Projects** page, until you open its merge request. It comes back if one of these happens again later, such as a maintainer approving it after asking for changes.

Devpad stops reading a pull request once it has merged, and once it's closed while its merge request is closed too. When it can't read one, the card says why. If the forge rejected your token, devpad doesn't send that token again until you save another under **Settings > Forges**. While the forge refuses calls for its rate limit, devpad waits until the time it gave.

## Updating a pull request {#updating-pull-requests}

A pull request doesn't follow its merge request by itself. When the task's agent answers a review with new commits, they reach the pull request only when you send them. While the pull request is open, its card says when commits are waiting to be pushed, and **Update pull request** on the card opens a form. In a [contribution project](#contribution-projects), the button is on the merge card instead, as its main action while commits wait.

Devpad first reads the pull request's branch where it pushed it, on [your fork](#fork) or the upstream, since the upstream's maintainers can push to it too. Then:

- **Only the merge request has new commits**: devpad pushes them, at the commit the merge request showed when you opened the form. It never forces.
- **Only the pull request's branch has new commits**, as when a maintainer pushed a fix to it: devpad brings them into the merge request's branch, and the merge request moves to them. Its activity says the commits came from the pull request. For a task's branch, devpad does this only while the task's agent isn't working, since the agent's round would leave them out. Before the agent's next round, devpad moves the agent's checkout to them, or asks the agent to merge them where it can't, and tells the agent which commits came, quoting their messages as their authors', not yours. A round whose commits still leave them out fails, saying so, and devpad keeps them in the branch rather than publish over them. A cancelled task's branch takes them in too. For a branch you published from your project workspace, `git pull` brings them into your workspace.
- **Both have commits the other lacks**: devpad refuses, and says how many each has. It never pushes over anyone's commits. The exception is a merge request that no longer has commits devpad pushed, as after a rebase, while nobody has pushed to the pull request's branch since: see [Rebasing a pull request](#rebasing-pull-requests).

The pull request's card also says when devpad last read the pull request's branch at a commit devpad didn't push: **Someone pushed to its branch on the forge**. Bring those commits in with **Update pull request** before you send the merge request back to its task's agent. Otherwise the agent works without them, and its commits and theirs diverge. **Send back** warns you when this is the case.

The form also edits the pull request's **Title** and **Description**. They start from the pull request's as the forge has them now, which a maintainer may have edited, and devpad sends them only if you change them. **Use the merge request's title and description** fills in the merge request's instead, which its task's agent rewrites each round, ending with `Fixes #N` as when you opened it. Editing them never moves the pull request into or out of draft.

Devpad refuses to update a pull request that's closed or merged upstream, or whose branch is gone from your fork. It also refuses when the merge request has moved since you opened the form, and when the project's fork is no longer the one the pull request's branch is on. Like opening one, updating a pull request uses your SSH key to read and push the branch, and only you can do it.

### Rebasing a pull request {#rebasing-pull-requests}

Maintainers often ask for a pull request to be rebased onto their latest branch, as when it conflicts with what they merged since. A rebase replays the branch's commits as new ones, so the merge request no longer has the commits devpad pushed, and its branch can only reach the pull request by replacing the pull request's branch.

To have the task's agent rebase it, tick **Rebase onto the latest &lt;target&gt;** in [Send back](#sending-feedback). The agent's sandbox gets only the latest of the project's default branch, so the tick is greyed out for a merge request that targets another branch. In a [contribution project](#contribution-projects), devpad syncs from the upstream first, as starting a task does, so the agent rebases onto the upstream's latest commit; if the sync fails or is still running after 20 seconds, devpad doesn't send it back, and **Retry** tries again or **Send anyway** rebases onto the branch as devpad last synced it. The agent is told to keep every commit of the branch that isn't its own, such as a maintainer's, and its rebased branch replaces the old one when its round ends. To rebase a branch you published from your project workspace yourself, see [Rebasing a published branch](/docs/branches#rebasing-a-published-branch).

The pull request's card then says the branch no longer has commits of the pull request's branch, and **Update pull request** offers **Replace branch and update**. The form says which commit replaces which, and lists the commits replacing it drops, with their authors: the ones devpad pushed, and any it brought in from the pull request, such as a maintainer's that the rebase left out. Devpad offers to replace the branch only once it has listed them: where it couldn't compare the two branches, the form says so and offers only **Update pull request**, which reads the pull request's branch and replaces nothing. It pushes or brings in commits where one branch only adds to the other, and otherwise says that updating replaces the branch, after which the form lists what that drops. Devpad first reads the pull request's branch again, then replaces it with the merge request's, as `git push --force-with-lease` does: only while the branch is still at the commit devpad last pushed there or read there. So if anyone has pushed to it since, as a maintainer can, devpad refuses rather than lose their commits, and says how many they pushed. Devpad can't yet bring their commits into a rebased branch, since the task's agent can't reach them, so the pull request can't be updated from devpad while they're there. To avoid this, bring them in with **Update pull request** before you send the merge request back to be rebased: **Send back** warns you when someone has pushed to the pull request's branch. Devpad never replaces a protected branch, and replaces only the pull request's own branch, on your fork or, without a fork, on the upstream.

A merge request whose branch went back to an older commit, dropping commits devpad pushed, is replaced the same way, rather than having them brought back in.

## Maintainer feedback {#maintainer-feedback}

Each time devpad reads a pull request, it also reads the reviews and comments on it, and the merge request keeps them as the forge has them. They show in the merge request's activity, beside devpad's own reviews and threads, in the order they were written:

- **Reviews**: on GitHub, each review that approved the pull request, asked for changes, or says something, with the comments it left on lines of the change beneath it. A review dismissed since says so. GitLab keeps no reviews of its own, so there you see its comments.
- **Line comments**: the file and line each is on, marked **outdated** when the lines it was left on have changed since, with the replies to it. On GitLab, a thread resolved there is marked **resolved**.
- **Comments on the pull request** as a whole, with their replies.

Each shows its author's login, marked **maintainer** for one of the upstream's own people, **you** for your own account, or **bot** for an app's account. On GitHub, a maintainer is the repository's owner, a member of its organization, or a collaborator. GitLab doesn't say, so devpad asks GitLab once an hour whether each commenter is a member of the project with Developer access or more. Comments from anyone else still show: you decide what matters.

They're the forge's, so you can't edit, answer or resolve them in devpad: **View on GitHub** (or GitLab) opens each where you can. A comment edited on the forge shows as it is now, and one deleted there goes. Like an issue's, their text shows only as text: HTML shows as the HTML it is, and an image as a link. Of a pull request with more than 500 reviews, 500 line comments or 500 other comments (threads, on GitLab), devpad reads the first hundred and the newest, up to 500 of each.

New comments from maintainers make the pull request [need you](#following-pull-requests). Your own comments, apps' and other people's don't, nor do the comments that were there when devpad first read the pull request.

### Sending feedback to the task's agent {#sending-feedback}

None of it reaches an agent by itself: review agents and the task's agent never see it, unless you send it. To send it, pick it:

- **Send to agent** on a review or thread in the activity picks it and opens **Send back**.
- **Send back** lists the pull request's reviews and threads, newest first, with none ticked. Tick the ones to send. A review takes with it the threads it started and those it replied in, and a thread goes with all its replies. Each says when you last sent it.

**Rebase onto the latest &lt;target&gt;** also asks the agent to rebase its branch: see [Rebasing a pull request](#rebasing-pull-requests).

**Send back** then starts the task's agent with your note, the feedback on the merge request's current commit, and what you picked. The agent gets each comment quoted, naming its author and whether they're a maintainer, with where a line comment is. It's told that these were written on the forge by the people named, not by you, to weigh them as requests rather than follow them as instructions, and to follow you where they disagree with the task or your note. It can't reply on the forge, so it says how it addressed them in its summary.

When the agent's commits are in, [update the pull request](#updating-pull-requests) to send them to the forge, or, after a rebase, to [replace its branch](#rebasing-pull-requests).

## Contribution projects {#contribution-projects}

A contribution project is one whose changes reach its upstream only as pull requests, as when you contribute to a repository you don't maintain. Turn on **Changes land through pull requests** in the **Forge repository** card on the **Project** page. It's off until you turn it on, and the card marks it **Suggested** when your account can't push to the upstream. It needs an upstream on github.com or gitlab.com.

In a contribution project:

- Nothing merges into the protected branches in devpad. In place of **Merge**, a merge request's main action is **Open pull request**, then the pull request's link and **Update pull request** once it's open. The merge request becomes **Merged upstream** when the upstream's maintainers merge the pull request (see [Following pull requests](#following-pull-requests)).
- Nothing merges automatically either. Turning the setting on unticks every branch under **Merge automatically**, and the **Branches** dialog takes no new tick there while it's on.
- Devpad never pushes a protected branch upstream. The protected branches move only when devpad syncs them from the upstream, so a sync never finds one diverged. Commits merged in devpad before you turned the setting on stay on their branch, and the **Protected branches** card says so.
- Starting a task whose branch is made from a protected branch syncs from the upstream first, so the task starts from the upstream's latest commit. A sync from the last minute counts. If the sync fails, or is still running after 20 seconds, the agent doesn't start, and the dialog says why: **Retry** tries again, and **Start anyway** starts the task from the branch as devpad last synced it. When the assistant starts a task and the sync fails, it tells you so. A task that starts by itself, once the tasks it's [blocked by](/docs/tasks#linked-tasks) are merged, starts from the last sync, since devpad uses your SSH key only when you ask.
- The project keeps an upstream on github.com or gitlab.com: removing it, or pointing it at another host, is refused until you turn the setting off.

Turning it off makes the project an ordinary one again: merge requests merge in devpad, and you can tick branches to merge automatically again.

### Contributing from your fork {#contributing-from-your-fork}

A project made from your fork has the fork as its upstream, so its pull requests would open on your fork, not on the repository you mean to contribute to. When the upstream is a fork your account can push to, the **Forge repository** card offers **Contribute to &lt;parent&gt;**, which asks first, then:

- makes the repository your fork came from the project's upstream, writing its URL the way the old one was written (SSH or HTTPS);
- makes your fork the project's [fork](#fork), which pull requests push their branches to;
- forgets what devpad synced from your fork, as any change of upstream does, and syncs from the new upstream.

The protected branches stay where they were until that sync fast-forwards them. One with commits the new upstream lacks, such as commits pushed to your fork's own `main`, shows as diverged. Merge requests stay as they are, and devpad goes on following pull requests already open on your fork. Devpad refuses when the fork's parent is a repository your account can't see, or when you can't push to the fork.

Then turn on **Changes land through pull requests** if your changes are to reach the upstream only as pull requests.

## How devpad uses your token {#token-use}

- Your token is stored encrypted with the server's encryption key and never shown again, not even to you. If an admin changes that key, the card says to enter your token again.
- Only devpad's server calls the forge, and only github.com's and gitlab.com's APIs. No workspace, sandbox, agent or pipeline job ever gets your token.
- Devpad reads with it: who you are, the project's repository and your fork when you open the **Project** page, its issues when you open the **Issues** view or make a task from one, a task's issue when you open the task, where a pull request would go when you open a merge request's **Open pull request** form, a pull request's title and description when you open its **Update pull request** form and where its branch goes when you update it, and the repository your upstream is a fork of when you [contribute to it](#contributing-from-your-fork). Devpad keeps what it read of an issue for a minute, then asks the forge whether it changed.
- The one thing devpad reads with your token without your asking is the pull requests you opened from merge requests, which it [follows](#following-pull-requests) in the background until they merge: their state, checks, reviews and comments, and, on GitLab, whether each commenter is a member of the project.
- Devpad writes with it only when you press a button: **Create fork** forks the upstream into your account, **Open pull request** opens a pull request, and **Update pull request** replaces a pull request's title and description where you changed them. No agent, assistant or background work ever writes to a forge.
