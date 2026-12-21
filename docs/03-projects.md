---
title: Projects and the IDE
summary: Creating a project, your project workspace, environments, setup scripts, the upstream, and previews.
---

A project is one codebase: its repository, the environment its workspaces are made from, and the agents working on it. You work in its **project workspace**; agents work in sandboxes of their own (see [Tasks and agents](/docs/tasks)).

## Creating a project {#creating-a-project}

Press **New project** on the dashboard.

| Field | What it's for |
|---|---|
| **Name** | The project's name. |
| **Description** | Optional. Agents see it with every task, so say what the project is. |
| **Upstream** | Optional. The repository to clone, such as `git@github.com:org/repo.git`, which devpad clones once with your [SSH key](/docs/getting-started#ssh-key) and can push merges back to. Leave it empty for a scratch project that starts from an empty repo. |
| **Default branch** | The branch merges land on. Leave it empty to use the upstream's default, or `main`. |
| **Concurrent sandboxes** | How many task and review sandboxes may run at once (1–20). Tasks beyond it wait in the queue. |
| **Review new merge requests automatically** | Start a review agent on each new merge request. See [Reviews](/docs/branches#reviews). |
| **Environment** | Optional Dockerfile lines for the project's image. See [Environment](#environment). |
| **Setup script** | Optional commands to run in each new workspace. See [Setup script](#setup-script). |

You can change everything but the default branch later with **Edit project** on the IDE's **Project** page; the default and protected branches are set with **Manage branches** (see [Protected branches](/docs/branches#protected-branches)). **Delete project**, at the bottom of the same page, deletes the project, its workspace, its sandboxes and its repository: branches that weren't pushed upstream are lost.

## The IDE {#the-ide}

Opening a project opens its IDE. The activity bar on the left switches between:

- **AI**: the [assistant](/docs/tasks#the-assistant), working in your workspace with you.
- **Explorer**: the files in `/workspace`.
- **Source Control**: changes, commits, branches, and [pushing](/docs/branches#publishing).
- **Tasks**, **Merge requests** and **Agents**: the board, the project's merge requests, and the agents' runs.
- **Pipelines**: the project's [pipelines](/docs/pipelines), each with its jobs and their output, and **Run pipeline** to start one on a protected branch. Devpad also [runs them by itself](/docs/pipelines#automatic-runs) on the branches ticked under **Run pipelines** and on the merge requests into them, which [merge only once their pipeline passes](/docs/pipelines#merge-gate).
- **Workspace Info**: the container's status and processes, with buttons to restart and stop it.
- **Database Services**: the workspace's [services](/docs/services).
- **Project**: a page of its own with the project's open tasks, merge requests and sandboxes at a glance, its protected branches and upstream, how new workspaces are made: its environment, services and setup script, in that order, and its [pipeline setting](/docs/pipelines#project-setting), the jobs a commit without a pipeline file runs.

Files you open from the Explorer or Source Control open as tabs in the editor. The wrap button at the end of its tab bar, or Alt+Z, wraps long lines to the editor's width rather than scrolling sideways to show them; devpad remembers your choice for every project and browser.

The terminal is at the bottom, beside the [Run panel](#run-configurations) under its own tab, and the agents' runs are on the right. The panels sit a small gap apart: where a gap shows a grip, drag it to resize the panels on either side of it. On a phone, the same panels are in the tab bar and its **More** menu.

**AI**, **Explorer**, **Source Control**, **Workspace Info** and **Database Services** need your workspace running. If the project has no workspace yet, or it's stopped, each of them is a single page offering to create or start it, with **Create workspace** or **Start workspace**. Tasks, merge requests, pipelines, agents and the **Project** page work without it. Starting, stopping or restarting the workspace carries on to its end, its services with it, if you close the tab or lose the connection meanwhile.

## Your project workspace {#project-workspace}

Your project workspace is a container with a git checkout of the project in `/workspace`. Work in it as you would locally: edit, run, commit, switch branches. Two git remotes connect it to the project:

- **`devpad`** is the project. `git fetch devpad` brings its branches in as `devpad/<branch>`, and `git push devpad <branch>` [pushes](/docs/branches#publishing) a branch to the project. A plain `git pull` and `git push` use it.
- **`origin`**, when the project has an upstream, is a read-only view of the upstream. See [Upstream](#upstream).

Your workspace has no SSH key and no direct access to the project's repo: devpad moves commits in and out, and applies the project's rules as it does. See [How devpad works](/docs/how-it-works#where-code-lives).

## Environment {#environment}

A project's environment is the body of a Dockerfile, run as root on devpad's workspace image (`FROM devpad-workspace:latest`). Use it for toolchains and system packages, such as `RUN apt-get install -y …` or a language runtime; install the project's own dependencies in the [setup script](#setup-script) instead.

- The base image is Debian 13 with `bash`, `ca-certificates`, `curl`, `git`, `openssh-client`, `sudo`, `tmux` and `procps`. It has no Python, Node, `xz` or C compiler, so install what your project needs, including what its dependencies need to build.
- Workspaces run as the `devpad` user, not root: terminals, commands, agents and the setup script all do. Install into system locations such as `/usr/local` or `/opt`, never root's home (`/root`), which `devpad` can't read. Many installers default to `~/.local`, so point them elsewhere, for example `UV_INSTALL_DIR=/usr/local/bin`.
- `FROM`, `ADD` and `COPY` aren't allowed: devpad supplies the base image, and there are no files to copy. Download what you need with `RUN curl`.
- `ENV` values, `PATH` included, reach terminals, commands, agents and the setup script.
- Devpad builds it in the background whenever it changes. Builds can reach the internet, on a network of their own, and are limited to 4 GB of memory, 2 CPUs and 30 minutes.
- The **Environment** card on the Project page shows the Dockerfile lines and whether they're **Built**, **Building…**, **Out of date** or **Build failed**, with **Show build log**. **Build again** retries a failed build.
- New workspaces get the last version that built, or devpad's plain image if none has.

## Rebuilding your workspace {#rebuilding}

Changing the environment doesn't touch your running workspace. When it's out of date, the Environment card offers **Rebuild workspace**, which replaces its container with one made from the current environment.

Everything in `/workspace` is kept, including uncommitted changes. Everything else is lost: packages you installed by hand, files in your home directory, and running processes. Rebuilding also gives your workspace any [project services](/docs/services#project-services) it doesn't have yet.

Rebuilding doesn't run the [setup script](#setup-script). If your workspace needs it, press **Run setup** or **Run again** afterwards.

## Setup script {#setup-script}

The setup script runs once in each newly made workspace, in `/workspace`, after the repo is checked out: in your project workspace and in every task and review sandbox. Use it for the project's dependencies (`npm ci`, `go mod download`) and anything else a fresh checkout needs.

- It runs as the `devpad` user, who can use `sudo` without a password, in a `bash` login shell. It has the workspace's environment, including its [service variables](/docs/services#connection-variables), and can reach the internet.
- It succeeds if its last command does. Start it with `set -e` to stop at the first failure.
- It waits for the workspace's [services](/docs/services#readiness) to be ready, so it can create tables or load data.
- Agents start once it finishes, and are told if it failed.
- It can run for up to 30 minutes.
- Saving a changed script or [rebuilding](#rebuilding) doesn't run it in a workspace that already exists. The **Setup script** card on the Project page shows the script and how your workspace's run went (**Succeeded**, **Failed**, or **Waiting…** for the services to be ready) with **Show output**. **Run setup**, or **Run again** after a first run, runs the current script, so write it to be safe to run twice.

## Upstream {#upstream}

A project's upstream is the repository on GitHub, GitLab or elsewhere that it was cloned from. Devpad reaches it from the project's repo container with your SSH key; workspaces never do.

- **Syncing** fetches the upstream and fast-forwards the project's protected branches that are strictly behind it. It never creates, deletes or force-moves a branch. Sync with **Sync from upstream** in the **Protected branches** card on the Project page, or with `git fetch origin` in your workspace; `git fetch devpad` syncs too when the last sync is over a minute old, and so does starting a task in a [contribution project](/docs/forges#contribution-projects).
- **Pushing** sends a protected branch upstream: tick **Push … upstream** when merging, or press **Push** beside the branch in the Protected branches card. Any other branch is pushed only when you [open a pull request](/docs/forges#pull-requests) from its merge request, to your fork or to the upstream. A [contribution project](/docs/forges#contribution-projects), whose changes land through pull requests, pushes no protected branch: they move only by syncing.
- In your workspace, `origin` shows the upstream's branches as `origin/<branch>`. Pushing to it is refused: push to `devpad` and let devpad push upstream.
- If a protected branch has diverged from the upstream, merge `origin/<branch>` into a branch in your workspace and open a merge request into it.

You can add, change or remove the upstream with **Edit project**. Changing it forgets what was synced from the old one, and the project's [fork](/docs/forges#fork) unless the new URL names the same repository; removing it makes the project local only. A contribution project keeps an upstream on github.com or gitlab.com until you turn its setting off. If the upstream is your fork, the **Forge repository** card can make the repository it's a fork of the upstream instead: see [Contributing from your fork](/docs/forges#contributing-from-your-fork).

For an upstream on github.com or gitlab.com, the **Forge repository** card on the Project page shows it as the forge has it, such as whether it's a fork and whether you can push to it, once you've connected that forge. The same card sets your fork of it, which [pull requests](/docs/forges#pull-requests) push their branches to. See [Forges](/docs/forges#project-repository).

## Run configurations {#run-configurations}

Run configurations are the commands you start often, such as a build or a dev server, which you then start and stop with a click. List them in your repo, in `.devpad/run.yml` (or `.devpad/run.yaml`, but not both):

```yaml
configurations:
  dev:
    run: npm run dev
    cwd: frontend
    port: 5173
  build:
    run: make build
```

- **Names** are up to 40 lowercase letters, digits, `-` and `_`.
- **`run`** is the command, run by `bash` as a login shell, as a terminal would, with the workspace's environment and its [service variables](/docs/services#connection-variables). Use `|` for a script of several lines.
- **`cwd`**, if given, is the directory it runs in, relative to `/workspace`. Without it, it runs in `/workspace`.
- **`port`**, if given, is the port it serves on, and while it runs the Run panel offers a button above its output that opens a [preview](#previews) of it.

The title bar's **Run** control runs the configuration it shows with its play button, and offers restart and stop buttons in its place while it runs. Its menu chooses which configuration that is, showing which are running, along with **Edit .devpad/run.yml** (or **Create .devpad/run.yml** when there is none). The **Run** tab beside the terminal lists the configurations with their status (**Running**, **Exited**, **Exited with** a code, **Stopped**): pick one to see its output, with the same run, restart and stop buttons above it.

- Devpad reads the file from your workspace as it is each time you run one, so an edit counts as soon as you save it, before you commit it. If the file has a mistake, the Run menu and panel say what and on which line, and nothing runs until it's fixed.
- Each configuration runs once at a time: while one runs, restart stops it and runs it again.
- Each runs in a terminal of its own, so it colours its output and shows progress as it would in yours. It takes no input.
- Stop stops the command and everything it started. A configuration keeps running when you close the tab, until you stop it or the workspace stops.
- The workspace keeps the last megabyte of each one's output, and finished runs' output for half an hour.
- Up to 8 configurations can run at once.
- Long-running commands an agent starts in your workspace, such as a dev server the assistant starts to check its work, show under **Started by agents** while they run, and the stop button above their output stops them.

## Previews {#previews}

To see a web app running in your workspace, press **Open preview in new tab** in the IDE's title bar (**Preview** in the phone's More menu), enter the port it listens on, and press **Open Preview**. Devpad opens it at its own address, `https://<workspace>-<port>.<preview domain>`, through a one-time link that signs your browser in to that preview for 24 hours. Each port is signed in separately, so you can keep several open at once.

A preview is the way to reach a port from your browser: workspaces publish no ports, so `localhost` on your own machine isn't your workspace. Previews need the server to be set up with a preview domain; ask your admin if they don't open. If the new tab doesn't appear, allow pop-ups for devpad.

- **Listening**: your app can listen on `127.0.0.1` or `0.0.0.0`. An app listening only on IPv6 can't be reached.
- **Addresses**: your app sees an internal address as its host. Devpad sends the real one in `X-Forwarded-Host` and `X-Forwarded-Proto`, and corrects redirects to the internal address, but a full URL your app puts in a page is its own to get right.
- **A frontend and an API on different ports**: open a preview of the frontend, and have its dev server proxy API calls to the API's port on `localhost` (`server.proxy` in Vite; other dev servers have an equivalent). The browser then sees one address, so you need no CORS settings and no second sign-in.
- **Other previews**: each preview stands alone. A page in one can't call, embed or load anything from another, even one on another port of the same workspace. A link to one still opens.

## Projects converted from a workspace {#standalone-workspaces}

Devpad once had workspaces that belonged to no project, and could turn one into a project. It has neither now: every workspace is a project's own or one of its agents' sandboxes.

A project made that way, whose workspace was converted where it stood, shows **Converted from a workspace** on its **Project** page until you choose **Done, dismiss**. It lists what the conversion took out of the workspace, which is yours to finish:

- **Your SSH key was replaced**, since an AI could read the one the workspace held. Add the new public key to your Git host and remove the old one. Where devpad couldn't replace it, generate a new key under **Settings > Git** yourself.
- **Credentials stripped from the workspace**, such as a token in a git remote or a `.netrc`: revoke each where it was issued, and any other token or key you used in that workspace.
