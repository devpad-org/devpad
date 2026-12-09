package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Outcomes of a git action, worked out from the repo before and after it
// rather than from git's output, which is only ever shown.
const (
	// outcomeDone: the action did what it was asked.
	outcomeDone = "done"
	// outcomeUnchanged: a merge, pull, rebase or checkout that had nothing
	// to do, such as a branch already up to date.
	outcomeUnchanged = "unchanged"
	// outcomeStopped: a rebase or merge stopped part-way, on a conflict or
	// at an edit step, and waits in Operation.
	outcomeStopped = "stopped"
	// outcomeRefused: devpad stopped the action before git ran (Reason).
	outcomeRefused = "refused"
	// outcomeFailed: git ran and failed, leaving nothing in progress.
	outcomeFailed = "failed"
)

// gitActionResult is what a git action did. Success, Output, Error and
// SSHHostKey are as before outcomes existed, for clients that predate them.
type gitActionResult struct {
	Success bool   `json:"success"`
	Outcome string `json:"outcome"`
	// Reason says why an action was refused or failed, when devpad knows.
	Reason string `json:"reason,omitempty"`
	// Output is git's own text, for showing only.
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
	// HeadBefore and HeadAfter are HEAD's commit around an action that
	// writes the repo, empty on an unborn branch. A published_commits
	// refusal gives the HEAD it was refused at as both, which the user's
	// go-ahead is for.
	HeadBefore string `json:"headBefore,omitempty"`
	HeadAfter  string `json:"headAfter,omitempty"`
	// ReloadFiles is set when the action rewrote files on disk, or may have:
	// HEAD's tree moved under a checkout, merge or rebase, conflict markers
	// were written, files were reset, or git failed, which can leave the files
	// it had written by then. Open editors are stale until reloaded.
	ReloadFiles bool `json:"reloadFiles"`
	// Operation is the rebase or merge left stopped part-way, if any.
	Operation *gitOperation `json:"operation,omitempty"`
	// Commit is the commit a commit action made.
	Commit string `json:"commit,omitempty"`
	// HookError is what the post-checkout hook said, or how it ended, where
	// it failed once a checkout had switched branches, which is done all the
	// same.
	HookError string `json:"hookError,omitempty"`
	// Paths are the files the outcome is about: those Stage all left out
	// because they conflict, or those a conflict_markers refusal, or an
	// unstage refused for conflicts_unresolved, names.
	Paths []string `json:"paths,omitempty"`
	// Checkout is what a switch to a project branch brought into the repo.
	Checkout   *projectCheckout  `json:"checkout,omitempty"`
	SSHHostKey *sshHostKeyPrompt `json:"sshHostKey,omitempty"`
}

// worktreeActions can rewrite files on disk, so their result says whether
// open editors need reloading.
var worktreeActions = map[string]bool{
	"checkout":        true,
	"merge":           true,
	"merge-abort":     true,
	"rebase":          true,
	"rebase-continue": true,
	"rebase-skip":     true,
	"rebase-abort":    true,
	"pull":            true,
	"discard":         true,
	"clone":           true,
}

// headActions move HEAD only when they have something to do, so one that
// leaves it where it was is unchanged rather than done.
var headActions = map[string]bool{
	"checkout": true,
	"merge":    true,
	"pull":     true,
	"rebase":   true,
}

// repoSnapshot is the part of the repo an action's outcome is read from.
type repoSnapshot struct {
	// ref is the branch HEAD names, empty while it is detached.
	ref, head, tree string
	op              *gitOperation
}

// checkoutActions switch to the branch they name, so one that git failed
// with HEAD on that branch, where it wasn't before, has switched: git writes
// the files, then HEAD, then runs the post-checkout hook and exits as it does.
var checkoutActions = map[string]bool{
	"checkout":     true,
	"checkout-new": true,
}

// rebaseActions replay a rebase's steps, as a pull does where it rebases, so
// git stopped part-way through one may have left a step out of what Continue
// replays (rescheduleStoppedStep).
var rebaseActions = map[string]bool{
	"rebase":          true,
	"rebase-continue": true,
	"rebase-skip":     true,
	"pull":            true,
}

// indexActions write only the index, or the files they name: none moves
// HEAD or starts or ends a rebase or merge, so HEAD and the operation in
// progress are not read again after one.
var indexActions = map[string]bool{
	"stage":   true,
	"unstage": true,
	"discard": true,
}

// readRepoSnapshot reads HEAD, with op the operation in progress, already
// read.
func readRepoSnapshot(ctx context.Context, op *gitOperation) repoSnapshot {
	s := repoSnapshot{op: op}
	if out, err := gitOutput(ctx, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		s.ref = strings.TrimSpace(out)
	}
	s.head = headCommit(ctx)
	if out, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{tree}"); err == nil {
		s.tree = strings.TrimSpace(out)
	}
	return s
}

func readGitRepoState(ctx context.Context) gitRepoState {
	return repoStateOf(gitOperationInProgress(ctx), parseGitStatus(ctx))
}

func sameOperation(a, b *gitOperation) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func refusal(reason string, st gitRepoState, busy *gitBusy) *gitActionResult {
	return &gitActionResult{
		Outcome:   outcomeRefused,
		Reason:    reason,
		Error:     refusalText(reason, st, busy),
		Operation: st.Operation,
	}
}

// stopCause is why ctx, a job's, has ended: the user stopped the job, or the
// agent is stopping, and "" while it hasn't.
func stopCause(ctx context.Context) string {
	switch cause := context.Cause(ctx); {
	case cause == nil:
		return ""
	case errors.Is(cause, errGitJobStopped):
		return reasonCancelled
	default:
		return reasonWorkspaceStopped
	}
}

// invalid is the result of an action whose request names too little to run,
// in the action's own words.
func invalid(err *gitActionError) *gitActionResult {
	return &gitActionResult{Outcome: outcomeRefused, Error: err.msg}
}

// runGitAction runs one git action: refused while other work holds the
// repo or its state blocks the action, else run, and its outcome read from
// the repo before and after. ctx is its job's, which nothing ends for taking
// long: only the user stopping the job does, or the agent stopping, and git
// is then asked to stop where it stands (stopGit).
func runGitAction(ctx context.Context, req gitActionRequest, fn gitActionFunc) *gitActionResult {
	if gitWriteActions[req.Action] {
		unlock, held := lockGitWrites(ctx, req.Action, req.job)
		if held != nil {
			if cause := stopCause(ctx); cause != "" {
				return refusal(cause, gitRepoState{}, nil)
			}
			return refusal(reasonBusy, gitRepoState{}, held)
		}
		defer unlock()
		if busy := terminalGitOperation(); busy != nil {
			return refusal(reasonBusy, gitRepoState{}, busy)
		}
	}

	op := gitOperationInProgress(ctx)
	st := repoStateOf(op, parseGitStatus(ctx))
	// A rebase stopped part-way detaches HEAD and has its own reason below.
	if op == nil && req.OnBranch != "" && checkedOutBranch(ctx) != req.OnBranch {
		return refusal(reasonOtherBranch, st, nil)
	}
	if reason := blockedActions(st)[req.Action]; reason != "" {
		return refusal(reason, st, nil)
	}
	// What the user agreed to for HEAD as it was isn't done to another.
	if req.ExpectedHead != nil && headCommit(ctx) != *req.ExpectedHead {
		return refusal(reasonHeadMoved, st, nil)
	}
	if res := checkPreconditions(ctx, req, st); res != nil {
		return res
	}
	if len(req.Files) == 0 {
		req.unmerged = st.Conflicted
	}

	if !gitWriteActions[req.Action] {
		// Stopped before git ran, there is nothing git left to read.
		if cause := stopCause(ctx); cause != "" {
			return refusal(cause, st, nil)
		}
		out, err := fn(ctx, req)
		return plainResult(ctx, req, out, err)
	}

	before := readRepoSnapshot(ctx, op)
	// Stopped by now, the reads above may have been cut short, and git would
	// not start: nothing has changed, and nothing above is to be trusted.
	if cause := stopCause(ctx); cause != "" {
		return refusal(cause, gitRepoState{}, nil)
	}
	out, err := fn(ctx, req)
	var actionErr *gitActionError
	if errors.As(err, &actionErr) {
		return invalid(actionErr)
	}
	stopped := ""
	if err != nil {
		stopped = stopCause(ctx)
	}
	// An action that was stopped leaves ctx spent, and what it left behind
	// still has to be read.
	ctx, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), gitTimeout)
	defer cancelRead()
	if err != nil && rebaseActions[req.Action] {
		// Git that fails by itself leaves no step part-way, so this puts one
		// back only where git was stopped. Where it can't, Continue tries
		// again.
		if err := rescheduleStoppedStep(ctx); err != nil {
			log.Printf("git %s: %v", req.Action, err)
		}
	}
	after := before
	if !indexActions[req.Action] {
		after = readRepoSnapshot(ctx, gitOperationInProgress(ctx))
	}

	res := &gitActionResult{
		Success:    err == nil,
		Output:     strings.TrimSpace(out),
		HeadBefore: before.head,
		HeadAfter:  after.head,
		Operation:  after.op,
		Checkout:   req.checkout,
	}
	if err != nil {
		res.Error = err.Error()
		if checkoutActions[req.Action] && before.ref != after.ref && after.ref == "refs/heads/"+req.Branch {
			res.HookError = whyGitFailed(out, err, stopped)
		}
	}
	moved := before.ref != after.ref || before.head != after.head || before.tree != after.tree
	switch {
	case after.op != nil && !sameOperation(before.op, after.op):
		// A rebase or merge stopped, or a rebase went on to stop again.
		res.Outcome = outcomeStopped
	case res.HookError != "":
		// It switched, which the hook's failure is said beside.
		res.Outcome = outcomeDone
	case err != nil:
		res.Outcome = outcomeFailed
	case headActions[req.Action] && !moved && after.op == nil:
		res.Outcome = outcomeUnchanged
	default:
		res.Outcome = outcomeDone
	}
	if worktreeActions[req.Action] {
		// Git that fails part-way, as where a filter fails or the action is
		// stopped, leaves the files it had written by then. Their status
		// needn't show it: a merge abort can rewrite a conflicted file and
		// leave it conflicted in the index.
		res.ReloadFiles = err != nil || req.Action == "discard" ||
			before.tree != after.tree || !sameOperation(before.op, after.op)
	}
	if req.Action == "commit" && err == nil {
		res.Commit = after.head
	}
	if req.Action == "stage" && len(req.Files) == 0 && len(req.unmerged) > 0 {
		// Read back, so the result never says a file was left out that wasn't.
		res.Paths = readGitRepoState(ctx).Conflicted
	}
	switch {
	case res.HookError != "":
		// Done, so there is no failure to give a reason for.
	case stopped != "":
		res.Reason = stopped
	case err != nil:
		res.Reason = failureReason(ctx, req, out, res)
	}
	return res
}

// whyGitFailed says why git failed, for showing: that it was stopped, and
// why, else what it printed, or how it ended.
func whyGitFailed(out string, err error, stopped string) string {
	switch stopped {
	case reasonCancelled:
		return "it was stopped"
	case reasonWorkspaceStopped:
		return "the workspace stopped"
	}
	if why := strings.TrimSpace(out); why != "" {
		return why
	}
	return err.Error()
}

// plainResult is the result of an action that only moves refs or config,
// which is done or failed. ctx is the action's.
func plainResult(ctx context.Context, req gitActionRequest, out string, err error) *gitActionResult {
	var actionErr *gitActionError
	if errors.As(err, &actionErr) {
		return invalid(actionErr)
	}
	if err == nil {
		return &gitActionResult{Success: true, Outcome: outcomeDone, Output: strings.TrimSpace(out)}
	}
	res := &gitActionResult{Outcome: outcomeFailed, Output: strings.TrimSpace(out), Error: err.Error()}
	if stopped := stopCause(ctx); stopped != "" {
		res.Reason = stopped
		return res
	}
	// What says why is read on a context of the action's own length.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitTimeout)
	defer cancel()
	res.Reason = failureReason(ctx, req, out, res)
	return res
}

// failureReason says why git failed an action, where devpad can tell from
// the repo, and attaches an SSH host key prompt the failure asks for.
func failureReason(ctx context.Context, req gitActionRequest, out string, res *gitActionResult) string {
	if prompt := sshHostKeyPromptFromGitFailure(ctx, out, req); prompt != nil {
		res.SSHHostKey = prompt
		return reasonSSHHostKey
	}
	if req.Action == "delete-branch" && req.Remote == "" && onlyUnmerged(ctx, req.Branch) {
		return reasonNotFullyMerged
	}
	return ""
}

// onlyUnmerged reports whether git branch -d can have refused branch only
// for commits that aren't merged, so that deleting it anyway would work:
// it exists, no worktree has it checked out or is rebasing it, and it isn't
// merged. Git refuses the others whether or not the branch is merged.
func onlyUnmerged(ctx context.Context, branch string) bool {
	ref := "refs/heads/" + branch
	// A pattern also matches the refs beneath it, so the ref is picked out
	// by name.
	out, err := gitOutput(ctx, "for-each-ref", "--format=%(refname)%00%(worktreepath)", ref)
	if err != nil {
		return false
	}
	found := false
	for _, line := range strings.Split(out, "\n") {
		name, worktree, _ := strings.Cut(line, "\x00")
		if name != ref {
			continue
		}
		if worktree != "" {
			return false
		}
		found = true
	}
	if !found {
		return false
	}
	if op := gitOperationInProgress(ctx); op != nil && op.Kind == "rebase" && op.Branch == branch {
		return false
	}
	return !branchMerged(ctx, branch)
}

// checkPreconditions refuses an action whose outcome is already known to
// be a failure, so the reason comes from the repo rather than from git's
// complaint.
func checkPreconditions(ctx context.Context, req gitActionRequest, st gitRepoState) *gitActionResult {
	switch req.Action {
	case "rebase":
		if req.KeepPublished && rebaseRewritesPublished(ctx, rebaseOnto(req)) {
			res := refusal(reasonPublishedCommits, st, nil)
			res.HeadBefore = headCommit(ctx)
			res.HeadAfter = res.HeadBefore
			return res
		}
	case "unstage":
		// A conflicted file isn't staged: resetting it to HEAD would throw
		// its conflict away, leaving its markers as an ordinary change.
		var conflicted []string
		for _, p := range req.Files {
			if slices.Contains(st.Conflicted, p) {
				conflicted = append(conflicted, p)
			}
		}
		if len(conflicted) > 0 {
			res := refusal(reasonConflictsUnresolved, st, nil)
			res.Paths = conflicted
			return res
		}
	case "stage":
		// Staging a conflicted file marks it resolved, so one still
		// holding conflict markers is staged only once the user says so.
		if len(req.Files) == 0 || req.Force {
			return nil
		}
		conflicted := map[string]bool{}
		for _, p := range st.Conflicted {
			conflicted[p] = true
		}
		var marked []string
		for _, p := range req.Files {
			if conflicted[p] && hasConflictMarkers(filepath.Join(workspaceRoot, p)) {
				marked = append(marked, p)
			}
		}
		if len(marked) > 0 {
			res := refusal(reasonConflictMarkers, st, nil)
			res.Paths = marked
			return res
		}
	}
	return nil
}

// branchMerged reports whether git branch -d would delete branch: its
// commits are all in the branch it tracks, or in HEAD when it tracks none
// or what it tracks is gone. Git reads @{upstream} only after a branch's
// short name, never after refs/heads/.
func branchMerged(ctx context.Context, branch string) bool {
	into := "HEAD"
	if out, err := gitOutput(ctx, "rev-parse", "--symbolic-full-name", "--verify", "--quiet", branch+"@{upstream}"); err == nil && strings.TrimSpace(out) != "" {
		into = strings.TrimSpace(out)
	}
	return gitExec(ctx, "merge-base", "--is-ancestor", "refs/heads/"+branch, into) == nil
}

// hasConflictMarkers reports whether a file has a line starting with the
// marker git writes before or after a conflict's sides. The separator
// (=======) alone is too common in ordinary text to count.
func hasConflictMarkers(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64*1024)
	atLineStart := true
	for {
		line, err := r.ReadSlice('\n')
		if atLineStart && (isConflictMarker(line, '<') || isConflictMarker(line, '>')) {
			return true
		}
		// A line longer than the buffer comes in pieces; only its first
		// piece starts a line.
		atLineStart = !errors.Is(err, bufio.ErrBufferFull)
		if err != nil && atLineStart {
			return false
		}
	}
}

// isConflictMarker reports whether line starts with seven of c followed by
// a space or the end of the line.
func isConflictMarker(line []byte, c byte) bool {
	marker := bytes.Repeat([]byte{c}, 7)
	if !bytes.HasPrefix(line, marker) {
		return false
	}
	rest := line[len(marker):]
	return len(rest) == 0 || rest[0] == ' ' || rest[0] == '\n' || rest[0] == '\r'
}
