---
title: Forges
summary: Connecting your GitHub and GitLab accounts, what devpad reads from them, and making tasks from issues.
---

A forge is the service a project's upstream is hosted on, such as GitHub or GitLab. Devpad reaches the upstream's git repository with your [SSH key](/docs/getting-started#ssh-key). With an API token for the forge, it can also read what the forge knows about the repository: whether it's a fork and of what, what your account may do there, and its open issues, which you can make tasks from.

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

## How devpad uses your token {#token-use}

- Your token is stored encrypted with the server's encryption key and never shown again, not even to you. If an admin changes that key, the card says to enter your token again.
- Only devpad's server calls the forge, and only github.com's and gitlab.com's APIs. No workspace, sandbox, agent or pipeline job ever gets your token.
- Devpad uses it only to read: who you are, the project's repository when you open the **Project** page, its issues when you open the **Issues** view or make a task from one, and a task's issue when you open the task. Devpad keeps what it read of an issue for a minute, then asks the forge whether it changed.
