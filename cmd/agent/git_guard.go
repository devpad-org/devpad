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
	reasonDirtyWorktree       = "dirty_worktree"
	reasonNotFullyMerged      = "not_fully_merged"
	reasonSSHHostKey          = "ssh_host_key"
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

// lockGitWrites claims the workspace repo for action, or reports the work
// that already holds it. A quick action waits for another quick one, until
// gitLockWait or ctx ends; anything else is refused, never queued: an Abort
// queued behind a rebase would run after the rebase it meant to stop. The
// returned unlock may be called more than once.
func lockGitWrites(ctx context.Context, action string) (unlock func(), held *gitBusy) {
	var timeout <-chan time.Time
	for {
		gitWrites.mu.Lock()
		if gitWrites.running == nil {
			now := time.Now().UTC()
			gitWrites.running = &gitBusy{Action: action, Since: &now}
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
// rebase stopped on a conflict.
var longGitSubcommands = map[string]bool{
	"rebase":      true,
	"merge":       true,
	"cherry-pick": true,
	"revert":      true,
	"am":          true,
	"pull":        true,
}

// terminalGitOperation finds git running one of longGitSubcommands on the
// workspace repo outside devpad's actions, or returns nil. Terminals and
// the assistant's commands run in the agent's container as its user, so
// procRoot shows their command lines, environments and working
// directories.
func terminalGitOperation() *gitBusy {
	root, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		proc := filepath.Join(procRoot, e.Name())
		cmdline, err := os.ReadFile(filepath.Join(proc, "cmdline"))
		if err != nil || len(cmdline) == 0 {
			continue
		}
		cmd := parseGitCommandLine(nulFields(cmdline))
		if !longGitSubcommands[cmd.sub] {
			continue
		}
		cwd, err := os.Readlink(filepath.Join(proc, "cwd"))
		if err != nil {
			continue
		}
		// Git reads its repo from these when the command line doesn't
		// name one.
		if environ, err := os.ReadFile(filepath.Join(proc, "environ")); err == nil {
			for _, v := range nulFields(environ) {
				if dir, ok := strings.CutPrefix(v, "GIT_DIR="); ok && cmd.gitDir == "" {
					cmd.gitDir = dir
				} else if tree, ok := strings.CutPrefix(v, "GIT_WORK_TREE="); ok && cmd.workTree == "" {
					cmd.workTree = tree
				}
			}
		}
		if !withinDir(cmd.target(cwd), root) {
			continue
		}
		return &gitBusy{Action: cmd.sub, Terminal: true}
	}
	return nil
}

// nulFields splits a /proc file of NUL-terminated strings.
func nulFields(b []byte) []string {
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}

// gitCommandLine is what a git command line runs, and the options that
// say where.
type gitCommandLine struct {
	// sub is the subcommand, "" when the command isn't git.
	sub string
	// dirs are the -C directories, in order: git moves into each, relative
	// to the last, before it looks for a repo.
	dirs []string
	// gitDir and workTree are --git-dir and --work-tree, when given.
	gitDir, workTree string
}

// gitOptionsWithValue are git's own options that take their value as the
// next argument, which isn't the subcommand.
var gitOptionsWithValue = map[string]bool{
	"-C":            true,
	"-c":            true,
	"--git-dir":     true,
	"--work-tree":   true,
	"--namespace":   true,
	"--config-env":  true,
	"--attr-source": true,
}

// parseGitCommandLine reads a git command line's subcommand and the
// options before it that move git to another repo.
func parseGitCommandLine(args []string) gitCommandLine {
	var c gitCommandLine
	if len(args) == 0 || filepath.Base(args[0]) != "git" {
		return c
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if gitOptionsWithValue[a] {
			if i+1 == len(args) {
				break
			}
			i++
			switch a {
			case "-C":
				c.dirs = append(c.dirs, args[i])
			case "--git-dir":
				c.gitDir = args[i]
			case "--work-tree":
				c.workTree = args[i]
			}
			continue
		}
		if v, ok := strings.CutPrefix(a, "--git-dir="); ok {
			c.gitDir = v
		} else if v, ok := strings.CutPrefix(a, "--work-tree="); ok {
			c.workTree = v
		} else if !strings.HasPrefix(a, "-") {
			c.sub = a
			break
		}
	}
	return c
}

// target is the directory git works on when run from cwd: the work tree it
// names, else the git dir, else the directory each -C took it to. Git
// resolves a relative --git-dir or --work-tree once it has followed every
// -C, so they are read from there too.
func (c gitCommandLine) target(cwd string) string {
	dir := cwd
	for _, d := range c.dirs {
		dir = resolveDir(dir, d)
	}
	switch {
	case c.workTree != "":
		return resolveDir(dir, c.workTree)
	case c.gitDir != "":
		return resolveDir(dir, c.gitDir)
	}
	return dir
}

// resolveDir is path read from dir, with symlinks resolved where it exists.
func resolveDir(dir, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// withinDir reports whether path is dir or inside it.
func withinDir(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+"/")
}

// gitRepoState is what the guard reads of the workspace repo.
type gitRepoState struct {
	Operation *gitOperation
	// Conflicted are the paths a merge or rebase left unmerged.
	Conflicted []string
	// Dirty is set when a tracked file has changes, staged or not.
	Dirty bool
}

func repoStateOf(op *gitOperation, files []gitStatusEntry) gitRepoState {
	st := gitRepoState{Operation: op}
	for _, f := range files {
		switch f.Status {
		case "conflicted":
			st.Conflicted = append(st.Conflicted, f.Path)
			st.Dirty = true
		case "untracked":
		default:
			st.Dirty = true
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
	if st.Dirty {
		// Git refuses to rebase over tracked changes, staged or not.
		blocked["rebase"] = reasonDirtyWorktree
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
		// commit's own message.
		if op.Kind == "rebase" {
			blocked["commit"] = reasonOperationInProgress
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
	case reasonDirtyWorktree:
		return "You have uncommitted changes. Commit or stash them first."
	}
	return "Git refused the action."
}

// gitWriteRoute runs a repo route that writes the workspace repo's HEAD,
// index or work tree under the same lock and guard as the git actions,
// such as switching to a project branch, refusing it with 409 otherwise.
// A refusal carries its reason, so the host can tell busy, which is worth
// trying again, from the route's own 409s, which are not.
func gitWriteRoute(action string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		unlock, held := lockGitWrites(r.Context(), action)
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
