package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// gitWriteActions are the actions that write the workspace repo's index,
// HEAD or work tree. They run one at a time, and only once the repo's state
// allows them (blockedActions). Fetch, push, deleting a branch, the remote
// actions and set-config only move refs or config, so they stay outside the
// lock and a slow network never holds up a commit.
var gitWriteActions = map[string]bool{
	"stage":           true,
	"unstage":         true,
	"commit":          true,
	"checkout":        true,
	"checkout-new":    true,
	"merge":           true,
	"merge-abort":     true,
	"rebase":          true,
	"rebase-continue": true,
	"rebase-skip":     true,
	"rebase-abort":    true,
	"pull":            true,
	"discard":         true,
	"init":            true,
	"clone":           true,
}

// Reasons an action is refused or failed, which the IDE puts into words.
const (
	reasonBusy                = "busy"
	reasonOperationInProgress = "operation_in_progress"
	reasonNoOperation         = "no_operation"
	reasonConflictsUnresolved = "conflicts_unresolved"
	reasonConflictMarkers     = "conflict_markers"
	reasonUnstagedChanges     = "unstaged_changes"
	reasonNothingToSkip       = "nothing_to_skip"
	reasonRebaseNotBegun      = "rebase_not_begun"
	reasonNothingToCommit     = "nothing_to_commit"
	reasonDirtyWorktree       = "dirty_worktree"
	reasonOtherBranch         = "other_branch"
	reasonHeadMoved           = "head_moved"
	reasonPublishedCommits    = "published_commits"
	reasonNotFullyMerged      = "not_fully_merged"
	reasonSSHHostKey          = "ssh_host_key"
	// reasonCancelled: the user stopped the action's job.
	reasonCancelled = "cancelled"
	// reasonWorkspaceStopped: the agent stopped as the action ran.
	reasonWorkspaceStopped = "workspace_stopped"
)

// gitBusy is work that holds the workspace repo: one of devpad's own
// actions, or git run outside devpad, such as a rebase in a terminal.
type gitBusy struct {
	// Action is devpad's action, or the git subcommand a terminal runs.
	Action string `json:"action"`
	// Terminal is set when the work is git run outside devpad's actions.
	Terminal bool `json:"terminal,omitempty"`
	// Since is when devpad's action started, absent for a terminal's.
	Since *time.Time `json:"since,omitempty"`
	// Job is the job running devpad's action, by which it can be stopped;
	// absent for a terminal's, and for what devpad itself does to the repo,
	// such as seeding it.
	Job string `json:"job,omitempty"`
}

var gitWrites = struct {
	mu      sync.Mutex
	running *gitBusy
	// freed is closed, and replaced, each time the lock is released.
	freed chan struct{}
}{freed: make(chan struct{})}

// quickGitActions write only the index, the files they name or, for a
// commit, HEAD's branch, and finish in moments. Each waits up to
// gitLockWait for another of them, so staging one file after another never
// trips over the last; none waits behind work that changes what it acts
// on, such as a checkout or a rebase.
var quickGitActions = map[string]bool{
	"stage":   true,
	"unstage": true,
	"discard": true,
	"commit":  true,
}

var gitLockWait = 10 * time.Second

// lockGitWrites claims the workspace repo for action, run by job if by one,
// or reports the work that already holds it. A quick action waits for
// another quick one, until gitLockWait or ctx ends; anything else is refused,
// never queued: an Abort queued behind a rebase would run after the rebase
// it meant to stop. The returned unlock may be called more than once.
func lockGitWrites(ctx context.Context, action, job string) (unlock func(), held *gitBusy) {
	var timeout <-chan time.Time
	for {
		gitWrites.mu.Lock()
		if gitWrites.running == nil {
			now := time.Now().UTC()
			gitWrites.running = &gitBusy{Action: action, Since: &now, Job: job}
			gitWrites.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					gitWrites.mu.Lock()
					gitWrites.running = nil
					close(gitWrites.freed)
					gitWrites.freed = make(chan struct{})
					gitWrites.mu.Unlock()
				})
			}, nil
		}
		b := *gitWrites.running
		freed := gitWrites.freed
		gitWrites.mu.Unlock()
		if !quickGitActions[action] || !quickGitActions[b.Action] {
			return nil, &b
		}
		if timeout == nil {
			t := time.NewTimer(gitLockWait)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-freed:
		case <-timeout:
			return nil, &b
		case <-ctx.Done():
			return nil, &b
		}
	}
}

// waitGitWrites waits until nothing holds the workspace repo, or ctx ends.
func waitGitWrites(ctx context.Context) {
	for {
		gitWrites.mu.Lock()
		held, freed := gitWrites.running != nil, gitWrites.freed
		gitWrites.mu.Unlock()
		if !held {
			return
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return
		}
	}
}

// currentGitBusy reports what holds the workspace repo, or nil. It never
// waits for the lock, so status stays quick while a long action runs.
func currentGitBusy() *gitBusy {
	gitWrites.mu.Lock()
	running := gitWrites.running
	gitWrites.mu.Unlock()
	if running != nil {
		b := *running
		return &b
	}
	return terminalGitOperation()
}

// longGitSubcommands are the git commands that run long enough, or wait on
// an editor long enough, for devpad's actions to trip over them: a
// `git rebase -i` whose todo list is still open looks to status just like a
// rebase stopped as it began.
var longGitSubcommands = map[string]bool{
	"rebase":      true,
	"merge":       true,
	"cherry-pick": true,
	"revert":      true,
	"am":          true,
	"pull":        true,
}

// terminalGitOperation finds git running one of longGitSubcommands in the
// workspace repo outside devpad's actions, or returns nil. Git told to work
// elsewhere, with -C or a work tree, moves there before it runs, so its
// working directory is the repo it works on.
func terminalGitOperation() *gitBusy {
	root, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		return nil
	}
	for _, g := range runningGit() {
		if !longGitSubcommands[g.subcommand] {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(g.pid), "cwd"))
		if err != nil || (cwd != root && !strings.HasPrefix(cwd, root+"/")) {
			continue
		}
		return &gitBusy{Action: g.subcommand, Terminal: true}
	}
	return nil
}

// gitProcess is git running some subcommand.
type gitProcess struct {
	pid        int
	subcommand string
}

// runningGit lists the git that is running. Terminals and the assistant's
// commands run in the agent's container as its user, so procRoot shows their
// command lines and working directories.
func runningGit() []gitProcess {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	var running []gitProcess
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		// Empty for a process that has ended, though nothing has reaped it.
		cmdline, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		if sub := gitSubcommand(strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")); sub != "" {
			running = append(running, gitProcess{pid: pid, subcommand: sub})
		}
	}
	return running
}

// gitSubcommand returns the subcommand of a git command line, skipping
// git's own options, or "" when args isn't git.
func gitSubcommand(args []string) string {
	if len(args) == 0 || filepath.Base(args[0]) != "git" {
		return ""
	}
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-C" || a == "-c" || a == "--git-dir" || a == "--work-tree" || a == "--namespace":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

// gitRepoState is what the guard reads of the workspace repo.
type gitRepoState struct {
	Operation *gitOperation
	// Conflicted are the paths a merge or rebase left unmerged.
	Conflicted []string
	// Staged is set when a tracked file that doesn't conflict has changes
	// staged.
	Staged bool
	// Unstaged is set when one has changes not staged, but for a submodule,
	// which git leaves out of account: a change to a submodule's content
	// can't be staged here.
	Unstaged bool
}

// dirty reports whether there are changes git won't rebase over.
func (st gitRepoState) dirty() bool {
	return st.Staged || st.Unstaged || len(st.Conflicted) > 0
}

func repoStateOf(op *gitOperation, files []gitStatusEntry) gitRepoState {
	st := gitRepoState{Operation: op}
	for _, f := range files {
		switch f.Status {
		case "conflicted":
			st.Conflicted = append(st.Conflicted, f.Path)
		case "untracked":
		default:
			if f.Staged {
				st.Staged = true
			} else if !f.submodule {
				st.Unstaged = true
			}
		}
	}
	return st
}

// operationBlocked are the actions a rebase or merge stopped part-way
// blocks until it is finished or aborted: each would leave it dangling or
// start another on top of it. Staging, discarding, the remote actions and
// the operation's own steps stay open.
var operationBlocked = []string{"checkout", "checkout-new", "merge", "rebase", "pull", "push"}

// blockedActions maps each action the repo's state blocks to the reason.
// Status sends it, and every action is checked against it before git runs,
// so the IDE never needs rules of its own about what git allows when.
func blockedActions(st gitRepoState) map[string]string {
	blocked := map[string]string{}
	op := st.Operation
	if op == nil || op.Kind != "rebase" {
		blocked["rebase-continue"] = reasonNoOperation
		blocked["rebase-skip"] = reasonNoOperation
		blocked["rebase-abort"] = reasonNoOperation
	}
	if op == nil || op.Kind != "merge" {
		blocked["merge-abort"] = reasonNoOperation
	}
	if st.dirty() {
		// Git refuses to rebase over tracked changes, staged or not.
		blocked["rebase"] = reasonDirtyWorktree
	}
	if op != nil && op.Kind == "rebase" {
		// Git won't go on past changes it would have to leave behind.
		if op.CommitFirst && st.dirty() {
			blocked["rebase-continue"] = reasonDirtyWorktree
		} else if st.Unstaged {
			blocked["rebase-continue"] = reasonUnstagedChanges
		} else if op.apply && !op.Paused && !st.Staged {
			// Git won't go on with nothing to commit, and getting past it
			// would leave the commit out, though it may be one git couldn't
			// start on rather than one resolved to nothing.
			blocked["rebase-continue"] = reasonNothingToCommit
		}
		// Git's skip would reset what isn't committed and leave no commit
		// out.
		if op.Paused {
			blocked["rebase-skip"] = reasonNothingToSkip
		}
	}
	if len(st.Conflicted) > 0 {
		// A conflicted file is resolved by staging it; until then git
		// can't commit, nor go on with a rebase.
		blocked["commit"] = reasonConflictsUnresolved
		if op != nil && op.Kind == "rebase" {
			blocked["rebase-continue"] = reasonConflictsUnresolved
		}
	}
	if op != nil {
		for _, a := range operationBlocked {
			blocked[a] = reasonOperationInProgress
		}
		// A stopped rebase commits through Continue, which keeps each
		// commit's own message, but for what Continue won't commit.
		if op.Kind == "rebase" && !op.CommitFirst {
			blocked["commit"] = reasonOperationInProgress
		}
		// Stopped as it checked out what it rebases onto, a commit would put
		// that checkout's changes on the branch, and Continue or a skip would
		// replay the branch's commits onto the branch itself, which drops
		// them as applied already: only Abort puts the branch back.
		if op.NotBegun {
			for _, a := range []string{"commit", "rebase-continue", "rebase-skip"} {
				blocked[a] = reasonRebaseNotBegun
			}
		}
	}
	return blocked
}

// statusBlocked is blockedActions as status sends it, with every action
// the work holding the repo would refuse as busy: each that writes the
// repo, but for a quick action behind another of devpad's quick actions,
// which waits its turn instead. The IDE greys out what this lists and
// needs no rule of its own about busy.
func statusBlocked(st gitRepoState, busy *gitBusy) map[string]string {
	blocked := blockedActions(st)
	if busy == nil {
		return blocked
	}
	for a := range gitWriteActions {
		if !busy.Terminal && quickGitActions[a] && quickGitActions[busy.Action] {
			continue
		}
		blocked[a] = reasonBusy
	}
	return blocked
}

// replayDirtyText is why a rebase won't go on, with changes to tracked
// files, from a step it begins again (gitOperation.Replays): they may be what
// git had written for it, which it writes again, or the user's own.
const replayDirtyText = "You have uncommitted changes. Discard what git had changed for this step, since Continue starts it again, and commit any changes of your own."

// rebaseNotBegunText is why a rebase stopped before its first step won't go
// on (gitOperation.NotBegun).
const rebaseNotBegunText = "The rebase was stopped as it began, before its first commit. Abort it to put the branch back."

// refusalText is the sentence a refusal carries for clients that don't put
// its reason into words themselves.
func refusalText(reason string, st gitRepoState, busy *gitBusy) string {
	kind := "operation"
	if st.Operation != nil {
		kind = st.Operation.Kind
	}
	switch reason {
	case reasonBusy:
		if busy != nil && busy.Terminal {
			return fmt.Sprintf("A git %s is running in the workspace. Try again once it finishes.", busy.Action)
		}
		if busy != nil {
			return fmt.Sprintf("Git is busy with %s. Try again once it finishes.", busy.Action)
		}
		return "Git is busy. Try again once it finishes."
	case reasonOperationInProgress:
		return fmt.Sprintf("A %s is stopped part-way. Finish or abort it first.", kind)
	case reasonNoOperation:
		return "There's nothing in progress to continue or abort."
	case reasonConflictsUnresolved:
		return "Some files still conflict. Resolve each one and stage it first."
	case reasonConflictMarkers:
		return "These files still have conflict markers. Resolve them before staging."
	case reasonUnstagedChanges:
		return "Some changes aren't staged. Stage or discard them first."
	case reasonNothingToSkip:
		return "The rebase has paused with no commit half-applied, so there's none to skip."
	case reasonRebaseNotBegun:
		return rebaseNotBegunText
	case reasonNothingToCommit:
		return "There's nothing staged to commit. Stage what the commit should change, or skip it."
	case reasonDirtyWorktree:
		if op := st.Operation; op != nil && op.Replays {
			return replayDirtyText
		}
		return "You have uncommitted changes. Commit or stash them first."
	case reasonOtherBranch:
		return "Another branch is checked out now."
	case reasonHeadMoved:
		return "The branch has changed since. Look it over, then try again."
	case reasonPublishedCommits:
		return "It would rewrite commits the project already has."
	case reasonCancelled:
		return "It was stopped before it began."
	case reasonWorkspaceStopped:
		return "The workspace stopped before it began."
	}
	return "Git refused the action."
}

// gitWriteRoute runs a repo route that writes the workspace repo's HEAD,
// index or work tree under the same lock and guard as the git actions,
// such as seeding it, refusing it with 409 otherwise. A switch to a project
// branch is not one of these: it is a git action, run as a job.
// A refusal carries its reason, so the host can tell busy, which is worth
// trying again, from the route's own 409s, which are not.
func gitWriteRoute(action string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		unlock, held := lockGitWrites(r.Context(), action, "")
		if held != nil {
			writeRefusal(w, reasonBusy, refusalText(reasonBusy, gitRepoState{}, held))
			return
		}
		defer unlock()
		if busy := terminalGitOperation(); busy != nil {
			writeRefusal(w, reasonBusy, refusalText(reasonBusy, gitRepoState{}, busy))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
		st := readGitRepoState(ctx)
		cancel()
		if reason := blockedActions(st)[action]; reason != "" {
			writeRefusal(w, reason, refusalText(reason, st, nil))
			return
		}
		h(w, r)
	}
}

func writeRefusal(w http.ResponseWriter, reason, message string) {
	writeJSON(w, http.StatusConflict, map[string]string{"error": message, "reason": reason})
}
