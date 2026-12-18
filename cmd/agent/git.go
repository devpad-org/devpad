package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// gitTimeout is how long git gets to read the repo for a request. A git
// action gets as long as it takes (git_job.go).
const gitTimeout = 30 * time.Second

const maxGitRequestBody = 1 << 20 // 1 MB
const gitSSHCommand = "ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o NumberOfPasswordPrompts=0 -o ConnectTimeout=15"

var sshHostAuthenticityRE = regexp.MustCompile(`(?is)The authenticity of host '([^']+)' can't be established\.\s*([A-Za-z0-9_-]+) key fingerprint is ([^\s.]+)`)

func validateGitRef(name, field string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("%s must not start with '-'", field)
	}
	return nil
}

func validateGitCommitHash(hash string) error {
	if hash == "" {
		return fmt.Errorf("commit is required")
	}
	if len(hash) < 7 || len(hash) > 64 {
		return fmt.Errorf("commit must be a 7-64 character hex hash")
	}
	for _, r := range hash {
		if !unicode.Is(unicode.ASCII_Hex_Digit, r) {
			return fmt.Errorf("commit must be a hex hash")
		}
	}
	return nil
}

// validateFilePaths rejects file paths that could escape the workspace or inject flags.
func validateFilePaths(files []string) error {
	for _, f := range files {
		if strings.HasPrefix(f, "-") {
			return fmt.Errorf("file path must not start with '-': %s", f)
		}
		if strings.Contains(f, "..") {
			return fmt.Errorf("file path must not contain '..': %s", f)
		}
		if strings.HasPrefix(f, "/") {
			return fmt.Errorf("file path must not be absolute: %s", f)
		}
	}
	return nil
}

// validateUserIdentity rejects user.name/user.email values that could inject flags.
func validateUserIdentity(value, field string) error {
	if strings.HasPrefix(value, "-") {
		return fmt.Errorf("%s must not start with '-'", field)
	}
	return nil
}

func parseGitRemoteNames(out string) []string {
	remotes := []string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line != "" {
			remotes = append(remotes, line)
		}
	}
	return remotes
}

// gitStatusEntry represents a single file in git status output.
type gitStatusEntry struct {
	Path       string `json:"path"`
	StatusCode string `json:"statusCode"`
	Status     string `json:"status"`
	Staged     bool   `json:"staged"`
	// submodule is set for a change to a submodule that isn't staged, which
	// git leaves out of account when asked to start or go on with a rebase.
	submodule bool
}

// statusBranch is the checked-out branch as status names it: "HEAD" while
// HEAD is detached, and empty before the first commit.
func statusBranch(ctx context.Context) string {
	out, err := gitOutput(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// checkedOutBranch is the branch an action started for one (onBranch) is
// compared with: as status names it, and before the first commit, where
// status names none, the branch HEAD is to make it on.
func checkedOutBranch(ctx context.Context) string {
	if branch := statusBranch(ctx); branch != "" {
		return branch
	}
	out, err := gitOutput(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// headCommit is HEAD's commit, empty before the first commit.
func headCommit(ctx context.Context) string {
	out, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func handleGitStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	// Check if we're in a git repo
	if err := gitExec(ctx, "rev-parse", "--git-dir"); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"isRepo":  false,
			"branch":  "",
			"files":   []gitStatusEntry{},
			"ahead":   0,
			"behind":  0,
			"remotes": []string{},
			// Listed here too, as below: a status with none is an agent
			// from before jobs, on which devpad runs no action, and
			// Initialize and Clone are actions.
			"jobs": gitJobs.runningJobs(),
		})
		return
	}

	branch := statusBranch(ctx)

	// Ahead/behind
	ahead, behind := 0, 0
	if out, err := gitOutput(ctx, "rev-list", "--left-right", "--count", "HEAD...@{upstream}"); err == nil {
		fmt.Sscanf(strings.TrimSpace(out), "%d\t%d", &ahead, &behind)
	}

	// Status
	files := parseGitStatus(ctx)

	// Remotes
	remotes := []string{}
	if out, err := gitOutput(ctx, "remote"); err == nil {
		remotes = parseGitRemoteNames(out)
	}

	// User config
	userName := ""
	if out, err := gitOutput(ctx, "config", "user.name"); err == nil {
		userName = strings.TrimSpace(out)
	}
	userEmail := ""
	if out, err := gitOutput(ctx, "config", "user.email"); err == nil {
		userEmail = strings.TrimSpace(out)
	}

	op := gitOperationInProgress(ctx)
	busy := currentGitBusy()
	writeJSON(w, http.StatusOK, map[string]any{
		"isRepo": true,
		"branch": branch,
		// HEAD's commit, which an action the user agreed to for HEAD as it
		// was names (expectedHead).
		"head":      headCommit(ctx),
		"files":     files,
		"ahead":     ahead,
		"behind":    behind,
		"remotes":   remotes,
		"userName":  userName,
		"userEmail": userEmail,
		"operation": op,
		"blocked":   statusBlocked(repoStateOf(op, files), busy),
		"busy":      busy,
		// The actions running as jobs, which an agent from before jobs
		// doesn't list: devpad runs no action on one that doesn't.
		"jobs": gitJobs.runningJobs(),
	})
}

// gitOperation is a rebase, merge, cherry-pick or revert that has stopped
// part-way, usually on a conflict, for the user to finish or abort.
type gitOperation struct {
	// Kind is "rebase", "merge", "cherry-pick" or "revert".
	Kind string `json:"kind"`
	// Branch is the branch being rebased, since HEAD is detached meanwhile.
	Branch string `json:"branch,omitempty"`
	// Step is the commit a rebase stopped at, counting from 1, of Total.
	Step  int `json:"step,omitempty"`
	Total int `json:"total,omitempty"`
	// Paused is set when a rebase waits with no commit half-applied: at an
	// edit or break step of an interactive one, after an exec that failed,
	// before a commit it couldn't start on or was stopped part-way through,
	// or once the one it stopped at has been committed by hand. Git's skip
	// would leave no commit out.
	Paused bool `json:"paused,omitempty"`
	// CommitFirst is set when git won't commit what's staged as a rebase
	// goes on, and refuses to go on until it has been committed: at a break
	// or a failed exec, or where Continue would amend a commit that HEAD has
	// moved on from, or in the middle of a merge or cherry-pick.
	CommitFirst bool `json:"commitFirst,omitempty"`
	// Replays is set when a rebase paused before a step it will begin again
	// on Continue: one git couldn't start on, or one it was stopped part-way
	// through (stoppedStep). Changes to tracked files may be what git had
	// written for that step, which it writes again.
	Replays bool `json:"replays,omitempty"`
	// NotBegun is set when a rebase was stopped before its first step, part
	// way through checking out the commit it rebases onto, with HEAD still
	// where it was: what the checkout wrote shows as changes, and Continue
	// would replay the branch's commits onto the branch itself. Only Abort
	// puts the branch and its files back.
	NotBegun bool `json:"notBegun,omitempty"`
	// apply is set for a rebase on git's apply backend, which goes on only
	// by committing what's staged.
	apply bool
}

// gitOperationInProgress reads the state git keeps while a rebase, merge,
// cherry-pick or revert is under way, or returns nil when there is none.
// Devpad starts only rebases and merges, but any of them can be started in
// a terminal, and a rebase counts interactive or not; git am, which shares
// the apply backend's directory, does not. A rebase is read first: an
// interactive one can leave CHERRY_PICK_HEAD behind as it picks.
func gitOperationInProgress(ctx context.Context) *gitOperation {
	out, err := gitOutput(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil
	}
	gitDir := strings.TrimSpace(out)
	for _, backend := range []struct{ dir, step, total string }{
		{"rebase-merge", "msgnum", "end"},
		{"rebase-apply", "next", "last"},
	} {
		dir := filepath.Join(gitDir, backend.dir)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "applying")); err == nil {
			continue
		}
		op := &gitOperation{
			Kind:  "rebase",
			Step:  readGitStateInt(filepath.Join(dir, backend.step)),
			Total: readGitStateInt(filepath.Join(dir, backend.total)),
		}
		if backend.dir == "rebase-merge" {
			rebaseStop(ctx, gitDir, dir, op)
		} else {
			op.apply = true
			op.Paused = headMovedInApply(ctx, dir)
		}
		if head, err := os.ReadFile(filepath.Join(dir, "head-name")); err == nil {
			op.Branch = strings.TrimPrefix(strings.TrimSpace(string(head)), "refs/heads/")
			if op.Branch == "detached HEAD" {
				op.Branch = ""
			}
		}
		return op
	}
	for _, stopped := range []struct{ ref, kind string }{
		{"MERGE_HEAD", "merge"},
		{"CHERRY_PICK_HEAD", "cherry-pick"},
		{"REVERT_HEAD", "revert"},
	} {
		if gitExec(ctx, "rev-parse", "--quiet", "--verify", stopped.ref) == nil {
			return &gitOperation{Kind: stopped.kind}
		}
	}
	if kind := sequencerKind(filepath.Join(gitDir, "sequencer", "todo")); kind != "" {
		return &gitOperation{Kind: kind}
	}
	return nil
}

// rebaseStop reads how the rebase whose state dir holds has stopped into
// op's Paused, CommitFirst, Replays and NotBegun.
//
// Git writes the todo list, then checks out the commit the rebase is onto,
// moving HEAD there once the files and the index are written, then moves
// each step to done as it begins it. Git stopped during that checkout, as by
// a signal while a filter such as Git LFS's runs, leaves no done and HEAD
// where it was: only abort puts that right (NotBegun). Once HEAD is at onto,
// Continue begins the first step, as after a break.
//
// Git keeps the message of the step it stopped at in message, and needs it
// to commit what's staged. A break, a failed exec, a step it couldn't start
// on, such as one an untracked file is in the way of, and one it was stopped
// part-way through (stoppedStep) have none, and Continue begins only the last
// two again. From when a step starts to change the index until it is
// committed, by git or by hand, its message is in MERGE_MSG too, whether or
// not it conflicts: only what is half-applied has both. At an edit the commit
// is already made, and amend names it, for Continue to add to while HEAD is
// still there; a fixup that conflicts leaves amend too, with the fixups it is
// one of.
func rebaseStop(ctx context.Context, gitDir, dir string, op *gitOperation) {
	exists := func(path ...string) bool {
		_, err := os.Stat(filepath.Join(path...))
		return err == nil
	}
	if !exists(dir, "message") {
		op.Paused = true
		if !exists(dir, "done") && !headAtOnto(ctx, dir) {
			op.NotBegun = true
			return
		}
		op.CommitFirst = true
		step, _, err := stoppedStep(ctx, dir)
		op.Replays = err == nil && step != ""
		return
	}
	op.Paused = !exists(gitDir, "MERGE_MSG")
	if amend, err := os.ReadFile(filepath.Join(dir, "amend")); err == nil {
		if !exists(dir, "current-fixups") {
			op.Paused = true
		}
		head, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
		op.CommitFirst = err == nil && strings.TrimSpace(head) != strings.TrimSpace(string(amend)) ||
			exists(gitDir, "MERGE_HEAD") ||
			gitExec(ctx, "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD") == nil
	}
}

// headAtOnto reports whether HEAD is at the commit that the rebase on the
// merge backend whose state dir holds rebases onto, as it is once the
// rebase's checkout of that commit has finished. Where either can't be read,
// it reports false, which leaves the rebase only to abort.
func headAtOnto(ctx context.Context, dir string) bool {
	onto, err := os.ReadFile(filepath.Join(dir, "onto"))
	if err != nil {
		return false
	}
	head, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil && strings.TrimSpace(head) == strings.TrimSpace(string(onto))
}

// headMovedInApply reports whether HEAD has moved since the rebase on the
// apply backend whose state dir holds started on the commit it stopped at:
// the user has committed it by hand. Git notes HEAD in abort-safety before
// each commit. This backend runs no interactive steps to pause at, so until
// HEAD moves, skipping leaves that commit out, whether or not git could
// start on it.
func headMovedInApply(ctx context.Context, dir string) bool {
	before, err := os.ReadFile(filepath.Join(dir, "abort-safety"))
	if err != nil {
		return false
	}
	head, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return err == nil && strings.TrimSpace(head) != strings.TrimSpace(string(before))
}

// rescheduledSteps are the steps of a rebase that git puts back at the head
// of its todo list when it can't start one, as where an untracked file is in
// a commit's way: those that replay a commit, or move HEAD or a ref. Git
// doesn't run an exec that failed again unless told to, and a break has
// nothing to do again.
var rescheduledSteps = map[string]bool{
	"pick": true, "p": true,
	"reword": true, "r": true,
	"edit": true, "e": true,
	"fixup": true, "f": true,
	"squash": true, "s": true,
	"merge": true, "m": true,
	"reset": true, "t": true,
	"label": true, "l": true,
	"update-ref": true, "u": true,
}

// stoppedStep reads the step that the rebase on the merge backend whose
// state dir holds will begin again on Continue, having been stopped
// part-way through it or been unable to start on it, or returns "" where
// there's none. back reports that the step is at the head of the todo list
// already, as git puts back a step it couldn't start on, and
// rescheduleStoppedStep one it was stopped part-way through; otherwise
// devpad's Continue puts it back first.
//
// Git moves each step to done as it begins it. Where it stops at one, it
// leaves the step's message, as at a conflict or an edit, or puts it back,
// and a break or an exec has nothing more to do. Git stopped by a signal, as
// where the user stops the action's job or the workspace stops, or as ctrl-C
// does in a terminal, leaves the step done with no message, and
// git's own Continue goes on to the next one, leaving out the commit it was
// replaying. Git removes REBASE_HEAD as it begins each step, and names in it
// the commit of a step it stops at or puts back, as rescheduleStoppedStep
// does too: where it names one, a step not at the head of the todo list has
// been dropped from it since.
func stoppedStep(ctx context.Context, dir string) (step string, back bool, err error) {
	if _, err := os.Stat(filepath.Join(dir, "message")); err == nil {
		return "", false, nil
	}
	done, err := os.ReadFile(filepath.Join(dir, "done"))
	if err != nil {
		// No rebase on the merge backend, or none that has begun a step.
		return "", false, nil
	}
	lines := strings.Split(strings.TrimRight(string(done), "\n"), "\n")
	step = lines[len(lines)-1]
	if fields := strings.Fields(step); len(fields) == 0 || !rescheduledSteps[fields[0]] {
		return "", false, nil
	}
	todo, err := os.ReadFile(filepath.Join(dir, "git-rebase-todo"))
	if err != nil {
		return "", false, fmt.Errorf("reading the rebase's todo list: %w", err)
	}
	if next, _, _ := strings.Cut(string(todo), "\n"); strings.TrimSpace(next) == strings.TrimSpace(step) {
		return step, true, nil
	}
	var exitErr *exec.ExitError
	switch err := gitExec(ctx, "rev-parse", "--verify", "--quiet", "REBASE_HEAD"); {
	case err == nil:
		return "", false, nil
	case !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || ctx.Err() != nil:
		return "", false, fmt.Errorf("reading REBASE_HEAD: %w", err)
	}
	return step, false, nil
}

// rescheduleStoppedStep puts the step that a rebase in the workspace repo
// was stopped part-way through back at the head of its todo list, as git
// does with a step it couldn't start on, and names its commit in
// REBASE_HEAD, as git does too, so that Continue replays it, git's as well
// as devpad's, and it is put back only once (stoppedStep). A commit git had
// made before it was stopped, as in its post-commit hook, is replayed on
// itself, which leaves nothing out: a rebase drops it as already applied, and
// an interactive one stops at it as empty. Git mustn't be running in the repo.
func rescheduleStoppedStep(ctx context.Context) error {
	out, err := gitOutput(ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		// No repo has no rebase.
		return nil
	}
	dir := filepath.Join(strings.TrimSpace(out), "rebase-merge")
	step, back, err := stoppedStep(ctx, dir)
	if err != nil || step == "" || back {
		return err
	}

	todoPath := filepath.Join(dir, "git-rebase-todo")
	todo, err := os.ReadFile(todoPath)
	if err != nil {
		return fmt.Errorf("reading the rebase's todo list: %w", err)
	}
	info, err := os.Stat(todoPath)
	if err != nil {
		return fmt.Errorf("reading the rebase's todo list: %w", err)
	}
	// Written beside it and renamed over it, as git writes it, so that it is
	// never read half written.
	next := todoPath + ".devpad"
	if err := os.WriteFile(next, append([]byte(step+"\n"), todo...), info.Mode().Perm()); err != nil {
		return fmt.Errorf("putting %q back in the rebase's todo list: %w", step, err)
	}
	if err := os.Rename(next, todoPath); err != nil {
		_ = os.Remove(next)
		return fmt.Errorf("putting %q back in the rebase's todo list: %w", step, err)
	}
	// Named once the step is back, which is enough by itself to leave it be.
	if commit := stepCommit(strings.Fields(step)); commit != "" {
		if err := gitExec(ctx, "update-ref", "REBASE_HEAD", commit); err != nil {
			return fmt.Errorf("naming %s in REBASE_HEAD: %w", commit, err)
		}
	}
	return nil
}

// stepCommit is the commit that a step of a rebase's todo list, split into
// fields, replays, or "" where it names none, or none as git writes one: a
// commit ID in hex, which update-ref can't take for an option. A fixup may
// have -C or -c before it, and a merge names one only after them.
func stepCommit(fields []string) string {
	args := fields[1:]
	switch fields[0] {
	case "fixup", "f", "merge", "m":
		if len(args) > 0 && (args[0] == "-C" || args[0] == "-c") {
			args = args[1:]
		} else if fields[0] == "merge" || fields[0] == "m" {
			// A merge commit made anew, from no other.
			return ""
		}
	case "reset", "t", "label", "l", "update-ref", "u":
		return ""
	}
	if len(args) == 0 || validateGitCommitHash(args[0]) != nil {
		return ""
	}
	return args[0]
}

// sequencerKind reads what a cherry-pick or revert of several commits still
// has to do, which outlasts CHERRY_PICK_HEAD or REVERT_HEAD: once the
// commit it stopped at is committed, git cherry-pick --continue goes on to
// the rest. It returns "" when there is no such list, as git status does
// for one whose first line is neither a pick nor a revert.
func sequencerKind(todo string) string {
	b, err := os.ReadFile(todo)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	command, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	switch command {
	case "pick", "p":
		return "cherry-pick"
	case "revert":
		return "revert"
	}
	return ""
}

func readGitStateInt(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func handleGitLog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	count := r.URL.Query().Get("count")
	if count == "" {
		count = "50"
	}

	out, err := gitOutput(ctx, gitLogArgs(count, r.URL.Query().Get("all") == "true")...)
	if err != nil {
		if prompt := parseSSHHostKeyPrompt(out); prompt != nil {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      "ssh host key is not trusted",
				"sshHostKey": prompt,
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"commits": []any{}})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"commits": parseGitLogOutput(out)})
}

type gitCommitFileEntry struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
}

type gitFileDiffEntry struct {
	Path        string `json:"path"`
	OldPath     string `json:"oldPath,omitempty"`
	Status      string `json:"status"`
	OldContent  string `json:"oldContent"`
	NewContent  string `json:"newContent"`
	OldFileName string `json:"oldFileName"`
	NewFileName string `json:"newFileName"`
}

func handleGitCommitFiles(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	commit := r.URL.Query().Get("commit")
	if err := validateGitCommitHash(commit); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	files, err := gitCommitFiles(ctx, commit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to load commit files")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func handleGitCommitDiff(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	commit := r.URL.Query().Get("commit")
	path := r.URL.Query().Get("path")
	oldPath := r.URL.Query().Get("oldPath")

	if err := validateGitCommitHash(commit); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if path == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	paths := []string{path}
	if oldPath != "" {
		paths = append(paths, oldPath)
	}
	if err := validateFilePaths(paths); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	diff, err := gitCommitFileDiff(ctx, commit, path, oldPath)
	if err != nil {
		if errors.Is(err, errGitCommitFileNotFound) {
			writeErr(w, http.StatusNotFound, "file not found in commit")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to load commit diff")
		return
	}

	writeJSON(w, http.StatusOK, diff)
}

func handleGitFileDiff(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	path := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "true"
	if path == "" {
		writeErr(w, http.StatusBadRequest, "path is required")
		return
	}
	if err := validateFilePaths([]string{path}); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	diff, err := gitWorkingFileDiff(ctx, path, staged)
	if err != nil {
		if errors.Is(err, errGitCommitFileNotFound) {
			writeErr(w, http.StatusNotFound, "file not found in git changes")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to load file diff")
		return
	}

	writeJSON(w, http.StatusOK, diff)
}

func gitCommitFiles(ctx context.Context, commit string) ([]gitCommitFileEntry, error) {
	if err := gitExec(ctx, "rev-parse", "--verify", commit+"^{commit}"); err != nil {
		return nil, fmt.Errorf("verifying commit: %w", err)
	}

	parent, hasParent, err := firstCommitParent(ctx, commit)
	if err != nil {
		return nil, err
	}

	args := []string{"diff-tree", "--no-commit-id", "--name-status", "-r", "-M", "--root", commit}
	if hasParent {
		args = []string{"diff", "--name-status", "-M", parent, commit, "--"}
	}

	out, err := gitOutput(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("listing commit files: %w", err)
	}
	return parseGitCommitFilesOutput(out), nil
}

func parseGitCommitFilesOutput(out string) []gitCommitFileEntry {
	files := []gitCommitFileEntry{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}

		entry := gitCommitFileEntry{Status: commitFileStatus(parts[0])}
		if strings.HasPrefix(parts[0], "R") || strings.HasPrefix(parts[0], "C") {
			if len(parts) < 3 {
				continue
			}
			entry.OldPath = parts[1]
			entry.Path = parts[2]
		} else {
			entry.Path = parts[1]
		}
		files = append(files, entry)
	}
	return files
}

func gitWorkingFileDiff(ctx context.Context, path string, staged bool) (*gitFileDiffEntry, error) {
	if !staged {
		stages, err := gitConflictStages(ctx, path)
		if err != nil {
			return nil, err
		}
		if len(stages) > 0 {
			return gitConflictedFileDiff(ctx, path, stages)
		}
	}

	info, err := gitWorkingFileDiffInfo(ctx, path, staged)
	if err != nil {
		return nil, err
	}

	oldPath := info.OldPath
	if oldPath == "" {
		oldPath = path
	}

	diff := &gitFileDiffEntry{
		Path:        info.Path,
		OldPath:     info.OldPath,
		Status:      info.Status,
		OldFileName: oldPath,
		NewFileName: info.Path,
	}

	if staged {
		if info.Status != "added" && gitHasHead(ctx) {
			oldContent, err := gitShowFile(ctx, "HEAD", oldPath)
			if err != nil {
				return nil, fmt.Errorf("reading HEAD file content: %w", err)
			}
			diff.OldContent = oldContent
		}
		if info.Status != "deleted" {
			newContent, err := gitShowIndexFile(ctx, info.Path)
			if err != nil {
				return nil, fmt.Errorf("reading staged file content: %w", err)
			}
			diff.NewContent = newContent
		}
		return diff, nil
	}

	if info.Status != "untracked" {
		oldContent, err := gitShowIndexFile(ctx, oldPath)
		if err != nil {
			if !gitHasHead(ctx) {
				return nil, fmt.Errorf("reading index file content: %w", err)
			}
			oldContent, err = gitShowFile(ctx, "HEAD", oldPath)
			if err != nil {
				return nil, fmt.Errorf("reading HEAD file content: %w", err)
			}
		}
		diff.OldContent = oldContent
	}
	if info.Status != "deleted" {
		newContent, err := readWorkspaceFile(info.Path)
		if err != nil {
			return nil, fmt.Errorf("reading working file content: %w", err)
		}
		diff.NewContent = newContent
	}

	return diff, nil
}

// The versions of a conflicted file the index keeps until it is resolved:
// the one both sides started from, HEAD's, and the one being merged in or
// replayed. A side that lacks the file has none.
const (
	conflictStageBase = "1"
	conflictStageOurs = "2"
)

// gitConflictStages returns the blob of each of path's conflict stages,
// none when it isn't conflicted.
func gitConflictStages(ctx context.Context, path string) (map[string]string, error) {
	out, err := gitCommand(ctx, "--literal-pathspecs", "ls-files", "--unmerged", "-z", "--", path).Output()
	if err != nil {
		return nil, fmt.Errorf("reading conflict stages: %w", err)
	}
	stages := map[string]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		// Each entry is "<mode> <blob> <stage>\t<path>".
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		// A directory's path lists the files beneath it too.
		if !ok || name != path || len(fields) != 3 {
			continue
		}
		stages[fields[2]] = fields[1]
	}
	return stages, nil
}

// gitConflictedFileDiff compares HEAD's version of a conflicted file with
// the work tree's, markers and all. Either may be missing, when a side
// deleted or renamed the file; with neither, the version both sides started
// from shows what was removed.
func gitConflictedFileDiff(ctx context.Context, path string, stages map[string]string) (*gitFileDiffEntry, error) {
	diff := &gitFileDiffEntry{
		Path:        path,
		Status:      "conflicted",
		OldFileName: path,
		NewFileName: path,
	}

	newContent, err := readWorkspaceFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, fmt.Errorf("reading working file content: %w", err)
	}
	diff.NewContent = newContent

	old := stages[conflictStageOurs]
	if old == "" && missing {
		old = stages[conflictStageBase]
	}
	if old != "" {
		content, err := gitCommand(ctx, "cat-file", "blob", old).Output()
		if err != nil {
			return nil, fmt.Errorf("reading conflicted file content: %w", err)
		}
		diff.OldContent = string(content)
	}
	return diff, nil
}

func gitWorkingFileDiffInfo(ctx context.Context, path string, staged bool) (*gitCommitFileEntry, error) {
	args := []string{"diff", "--name-status", "-M", "--", path}
	if staged {
		args = []string{"diff", "--cached", "--name-status", "-M", "--", path}
	}
	if out, err := gitOutput(ctx, args...); err == nil {
		files := parseGitCommitFilesOutput(out)
		for i := range files {
			if files[i].Path == path {
				return &files[i], nil
			}
		}
	}

	for _, file := range parseGitStatus(ctx) {
		if file.Path == path && file.Staged == staged {
			return &gitCommitFileEntry{
				Path:   file.Path,
				Status: file.Status,
			}, nil
		}
	}
	return nil, errGitCommitFileNotFound
}

func commitFileStatus(code string) string {
	switch {
	case strings.HasPrefix(code, "A"):
		return "added"
	case strings.HasPrefix(code, "D"):
		return "deleted"
	case strings.HasPrefix(code, "R"):
		return "renamed"
	case strings.HasPrefix(code, "C"):
		return "copied"
	case strings.HasPrefix(code, "M"):
		return "modified"
	default:
		return "modified"
	}
}

var errGitCommitFileNotFound = errors.New("file not found in commit")

func gitCommitFileDiff(ctx context.Context, commit, path, oldPath string) (*gitFileDiffEntry, error) {
	files, err := gitCommitFiles(ctx, commit)
	if err != nil {
		return nil, err
	}

	var selected *gitCommitFileEntry
	for i := range files {
		if files[i].Path != path {
			continue
		}
		if oldPath != "" && files[i].OldPath != oldPath {
			continue
		}
		selected = &files[i]
		break
	}
	if selected == nil {
		return nil, errGitCommitFileNotFound
	}

	parent, hasParent, err := firstCommitParent(ctx, commit)
	if err != nil {
		return nil, err
	}

	if selected.OldPath != "" {
		oldPath = selected.OldPath
	}
	if oldPath == "" {
		oldPath = path
	}

	diff := &gitFileDiffEntry{
		Path:        selected.Path,
		OldPath:     selected.OldPath,
		Status:      selected.Status,
		OldFileName: oldPath,
		NewFileName: selected.Path,
	}

	if selected.Status != "added" && hasParent {
		oldContent, err := gitShowFile(ctx, parent, oldPath)
		if err != nil {
			return nil, fmt.Errorf("reading old file content: %w", err)
		}
		diff.OldContent = oldContent
	}
	if selected.Status != "deleted" {
		newContent, err := gitShowFile(ctx, commit, selected.Path)
		if err != nil {
			return nil, fmt.Errorf("reading new file content: %w", err)
		}
		diff.NewContent = newContent
	}

	return diff, nil
}

func firstCommitParent(ctx context.Context, commit string) (string, bool, error) {
	out, err := gitOutput(ctx, "rev-list", "--parents", "-n", "1", commit)
	if err != nil {
		return "", false, fmt.Errorf("reading commit parents: %w", err)
	}
	parts := strings.Fields(out)
	if len(parts) < 2 {
		return "", false, nil
	}
	return parts[1], true, nil
}

func gitShowFile(ctx context.Context, commit, path string) (string, error) {
	out, err := gitOutput(ctx, "show", commit+":"+path)
	if err != nil {
		return "", err
	}
	return out, nil
}

func gitShowIndexFile(ctx context.Context, path string) (string, error) {
	out, err := gitOutput(ctx, "show", ":"+path)
	if err != nil {
		return "", err
	}
	return out, nil
}

func gitHasHead(ctx context.Context) bool {
	return gitExec(ctx, "rev-parse", "--verify", "HEAD") == nil
}

func readWorkspaceFile(path string) (string, error) {
	fullPath, err := validatePath(path)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func gitLogArgs(count string, allBranches bool) []string {
	// Across branches, newest first, so that work on one shows among the
	// work on others at the time it was done; a commit never comes after its
	// parents in either order.
	order := "--topo-order"
	if allBranches {
		order = "--date-order"
	}
	args := []string{"log", order, "--format=%H%n%h%n%P%n%an%n%ae%n%at%n%s", "-n", count}
	if allBranches {
		args = append(args, "--all")
	}
	return args
}

type gitCommitEntry struct {
	Hash      string   `json:"hash"`
	ShortHash string   `json:"shortHash"`
	Parents   []string `json:"parents"`
	Author    string   `json:"author"`
	Email     string   `json:"email"`
	Timestamp string   `json:"timestamp"`
	Message   string   `json:"message"`
}

func parseGitLogOutput(out string) []gitCommitEntry {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	commits := []gitCommitEntry{}
	for i := 0; i+6 < len(lines); i += 7 {
		parents := strings.Fields(lines[i+2])
		if parents == nil {
			parents = []string{}
		}
		commits = append(commits, gitCommitEntry{
			Hash:      lines[i],
			ShortHash: lines[i+1],
			Parents:   parents,
			Author:    lines[i+3],
			Email:     lines[i+4],
			Timestamp: lines[i+5],
			Message:   lines[i+6],
		})
	}
	return commits
}

func parseSSHHostKeyPrompt(out string) *sshHostKeyPrompt {
	match := sshHostAuthenticityRE.FindStringSubmatch(out)
	if len(match) != 4 {
		return nil
	}

	host := strings.TrimSpace(match[1])
	if idx := strings.Index(host, " ("); idx != -1 {
		host = host[:idx]
	}
	keyType := strings.ToUpper(strings.TrimSpace(match[2]))
	fingerprint := strings.TrimSpace(match[3])
	if host == "" || fingerprint == "" {
		return nil
	}

	return &sshHostKeyPrompt{
		Host:        host,
		KeyType:     keyType,
		Fingerprint: fingerprint,
		RawOutput:   strings.TrimSpace(out),
	}
}

func sshHostKeyPromptFromGitFailure(ctx context.Context, out string, req gitActionRequest) *sshHostKeyPrompt {
	if prompt := parseSSHHostKeyPrompt(out); prompt != nil {
		return prompt
	}
	if !isSSHHostKeyVerificationFailure(out) {
		return nil
	}

	target, ok := sshHostTargetForGitAction(ctx, req)
	if !ok {
		return nil
	}
	prompt, err := scanSSHHostKeyPrompt(ctx, target, out)
	if err != nil {
		log.Printf("git ssh host key prompt: %v", err)
		return nil
	}
	return prompt
}

func isSSHHostKeyVerificationFailure(out string) bool {
	return strings.Contains(strings.ToLower(out), "host key verification failed")
}

func sshHostTargetForGitAction(ctx context.Context, req gitActionRequest) (*sshHostTarget, bool) {
	switch req.Action {
	case "clone":
		return parseGitSSHRemoteTarget(req.URL)
	case "push", "pull", "fetch":
		remote := req.Remote
		if remote == "" {
			remote = "origin"
		}
		out, err := gitOutput(ctx, "remote", "get-url", remote)
		if err != nil {
			return nil, false
		}
		return parseGitSSHRemoteTarget(strings.TrimSpace(out))
	case "delete-branch":
		if req.Remote == "" {
			return nil, false
		}
		out, err := gitOutput(ctx, "remote", "get-url", req.Remote)
		if err != nil {
			return nil, false
		}
		return parseGitSSHRemoteTarget(strings.TrimSpace(out))
	default:
		return nil, false
	}
}

func parseGitSSHRemoteTarget(remoteURL string) (*sshHostTarget, bool) {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" || strings.HasPrefix(remoteURL, "-") {
		return nil, false
	}

	if strings.Contains(remoteURL, "://") {
		u, err := url.Parse(remoteURL)
		if err != nil {
			return nil, false
		}
		if u.Scheme != "ssh" && u.Scheme != "git+ssh" {
			return nil, false
		}
		host := u.Hostname()
		if host == "" {
			return nil, false
		}
		if port := u.Port(); port != "" {
			host = "[" + host + "]:" + port
		}
		target, err := parseSSHHostTarget(host)
		return target, err == nil
	}

	colon := strings.Index(remoteURL, ":")
	if colon <= 0 || strings.Contains(remoteURL[:colon], "/") {
		return nil, false
	}
	hostPart := remoteURL[:colon]
	if at := strings.LastIndex(hostPart, "@"); at != -1 {
		hostPart = hostPart[at+1:]
	}
	target, err := parseSSHHostTarget(hostPart)
	return target, err == nil
}

func scanSSHHostKeyPrompt(ctx context.Context, target *sshHostTarget, rawOutput string) (*sshHostKeyPrompt, error) {
	scanOut, err := scanSSHHostKeys(ctx, target, "")
	if err != nil {
		return nil, err
	}
	line, fingerprint, keyType, err := preferredScannedHostKey(ctx, scanOut)
	if err != nil {
		return nil, err
	}
	if line == "" {
		return nil, fmt.Errorf("scanned SSH host key was empty")
	}
	return &sshHostKeyPrompt{
		Host:        target.KnownHost,
		KeyType:     strings.ToUpper(keyType),
		Fingerprint: fingerprint,
		RawOutput:   strings.TrimSpace(rawOutput),
	}, nil
}

func handleGitBranches(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	current := ""
	if out, err := gitOutput(ctx, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		current = strings.TrimSpace(out)
	}

	remotes := []string{}
	if out, err := gitOutput(ctx, "remote"); err == nil {
		remotes = parseGitRemoteNames(out)
	}

	branches := []gitBranchEntry{}
	if out, err := gitOutput(ctx, "for-each-ref", "--format=%(refname)%09%(refname:short)%09%(objectname:short)%09%(upstream:short)", "refs/heads", "refs/remotes"); err == nil {
		branches = parseGitBranchRefs(out, current, remotes)
	}
	writeJSON(w, http.StatusOK, map[string]any{"branches": branches, "current": current})
}

type gitBranchEntry struct {
	Name         string `json:"name"`
	Hash         string `json:"hash"`
	Upstream     string `json:"upstream"`
	Current      bool   `json:"current"`
	Remote       bool   `json:"remote"`
	RemoteName   string `json:"remoteName,omitempty"`
	RemoteBranch string `json:"remoteBranch,omitempty"`
}

func parseGitBranchRefs(out, current string, remotes []string) []gitBranchEntry {
	branches := []gitBranchEntry{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 2 {
			continue
		}

		fullRef := parts[0]
		name := parts[1]
		shortHash := ""
		upstream := ""
		if len(parts) > 2 {
			shortHash = parts[2]
		}
		if len(parts) > 3 {
			upstream = parts[3]
		}

		remoteName, remoteBranch, remote := remoteBranchFromRef(fullRef, remotes)
		if remote && (remoteBranch == "" || remoteBranch == "HEAD") {
			continue
		}

		branches = append(branches, gitBranchEntry{
			Name:         name,
			Hash:         shortHash,
			Upstream:     upstream,
			Current:      !remote && name == current,
			Remote:       remote,
			RemoteName:   remoteName,
			RemoteBranch: remoteBranch,
		})
	}
	return branches
}

func remoteBranchFromRef(fullRef string, remotes []string) (string, string, bool) {
	const prefix = "refs/remotes/"
	remoteRef, ok := strings.CutPrefix(fullRef, prefix)
	if !ok {
		return "", "", false
	}

	sortedRemotes := append([]string(nil), remotes...)
	sort.SliceStable(sortedRemotes, func(i, j int) bool {
		return len(sortedRemotes[i]) > len(sortedRemotes[j])
	})
	for _, remote := range sortedRemotes {
		if remoteRef == remote {
			return remote, "", true
		}
		if branch, ok := strings.CutPrefix(remoteRef, remote+"/"); ok {
			return remote, branch, true
		}
	}

	remoteName, branch, ok := strings.Cut(remoteRef, "/")
	if !ok {
		return remoteRef, "", true
	}
	return remoteName, branch, true
}

// gitRemoteEntry represents a single git remote with its fetch/push URLs.
type gitRemoteEntry struct {
	Name     string `json:"name"`
	FetchURL string `json:"fetchUrl"`
	PushURL  string `json:"pushUrl"`
}

func handleGitRemotes(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	out, err := gitOutput(ctx, "remote", "-v")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"remotes": []gitRemoteEntry{}})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"remotes": parseGitRemoteOutput(out)})
}

// parseGitRemoteOutput parses the output of `git remote -v` into structured entries.
func parseGitRemoteOutput(out string) []gitRemoteEntry {
	// Parse "origin\thttps://... (fetch)" and "origin\thttps://... (push)" lines.
	seen := map[string]*gitRemoteEntry{}
	var order []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 3 {
			continue
		}
		name := parts[0]
		url := parts[1]
		kind := parts[2] // "(fetch)" or "(push)"

		entry, ok := seen[name]
		if !ok {
			entry = &gitRemoteEntry{Name: name}
			seen[name] = entry
			order = append(order, name)
		}
		if kind == "(fetch)" {
			entry.FetchURL = url
		} else if kind == "(push)" {
			entry.PushURL = url
		}
	}

	remotes := make([]gitRemoteEntry, 0, len(order))
	for _, name := range order {
		remotes = append(remotes, *seen[name])
	}
	return remotes
}

func handleGitDiff(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	path := r.URL.Query().Get("path")
	staged := r.URL.Query().Get("staged") == "true"

	if path != "" {
		if err := validateFilePaths([]string{path}); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	args := []string{"diff", "--no-color"}
	if staged {
		args = append(args, "--cached")
	}
	if path != "" {
		args = append(args, "--", path)
	}

	out, err := gitOutput(ctx, args...)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"diff": ""})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"diff": out})
}

// gitActionRequest holds the decoded and validated request body for a git action.
type gitActionRequest struct {
	Action      string   `json:"action"`
	Files       []string `json:"files"`
	Msg         string   `json:"message"`
	Branch      string   `json:"branch"`
	Remote      string   `json:"remote"`
	URL         string   `json:"url"`
	NewName     string   `json:"newName"`
	UserName    string   `json:"userName"`
	UserEmail   string   `json:"userEmail"`
	Host        string   `json:"host"`
	KeyType     string   `json:"keyType"`
	Fingerprint string   `json:"fingerprint"`
	// Force stages conflicted files that still hold conflict markers,
	// once the user has confirmed it.
	Force bool `json:"force"`
	// OnBranch is the branch the action was started for, as status names
	// it: the action is refused once another is checked out. One without it
	// acts on whatever is checked out.
	OnBranch string `json:"onBranch"`
	// ExpectedHead, when set, is the commit HEAD must be at, as status
	// gives it, empty for none yet: the action is refused (head_moved) once
	// HEAD has moved. It is for what the user agreed to for HEAD as it was,
	// such as a rebase confirmed to rewrite published commits, or a hand
	// off's steps; most actions act on the branch as it is.
	ExpectedHead *string `json:"expectedHead"`
	// KeepPublished refuses a rebase that would rewrite commits the
	// project's copy of the branch, devpad/<branch>, already has, until the
	// user has confirmed it.
	KeepPublished bool `json:"keepPublished"`

	// unmerged are the conflicted paths Stage all and Unstage all leave
	// out, filled in from the repo's state, never from the request.
	unmerged []string
	// job is the job running the action.
	job string
	// bundle and checkout are a switch to a project branch's: the bundle of
	// the branch devpad sent, and what the switch brought in, filled in as
	// it goes.
	bundle   string
	checkout *projectCheckout
}

type sshHostKeyPrompt struct {
	Host        string `json:"host"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	RawOutput   string `json:"rawOutput,omitempty"`
}

// gitActionError says an action's request names too little to run it, which
// refuses the action in these words.
type gitActionError struct {
	msg string
}

func (e *gitActionError) Error() string { return e.msg }

// gitActionFunc executes a single git action and returns its output.
// Returning a *gitActionError refuses the action.
type gitActionFunc func(ctx context.Context, req gitActionRequest) (string, error)

// gitActions maps action names to their handler functions.
var gitActions = map[string]gitActionFunc{
	"stage":               actionStage,
	"unstage":             actionUnstage,
	"set-config":          actionSetConfig,
	"commit":              actionCommit,
	"push":                actionPush,
	"pull":                actionPull,
	"fetch":               actionFetch,
	"checkout":            actionCheckout,
	"checkout-new":        actionCheckoutNew,
	"merge":               actionMerge,
	"merge-abort":         actionMergeAbort,
	"rebase":              actionRebase,
	"rebase-continue":     actionRebaseContinue,
	"rebase-skip":         actionRebaseSkip,
	"rebase-abort":        actionRebaseAbort,
	"delete-branch":       actionDeleteBranch,
	"force-delete-branch": actionForceDeleteBranch,
	"discard":             actionDiscard,
	"init":                actionInit,
	"clone":               actionClone,
	"accept-ssh-host-key": actionAcceptSSHHostKey,
	"remote-add":          actionRemoteAdd,
	"remote-remove":       actionRemoteRemove,
	"remote-rename":       actionRemoteRename,
	"remote-set-url":      actionRemoteSetURL,
}

// validateGitActionInputs performs shared input sanitization to prevent flag injection
// and path traversal. Field-specific validation lives in each action function.
func validateGitActionInputs(req gitActionRequest) error {
	if req.Branch != "" {
		if err := validateGitRef(req.Branch, "branch"); err != nil {
			return err
		}
	}
	if req.Remote != "" {
		if err := validateGitRef(req.Remote, "remote"); err != nil {
			return err
		}
	}
	if len(req.Files) > 0 {
		if err := validateFilePaths(req.Files); err != nil {
			return err
		}
	}
	if req.URL != "" {
		if err := validateGitRef(req.URL, "url"); err != nil {
			return err
		}
	}
	if req.NewName != "" {
		if err := validateGitRef(req.NewName, "newName"); err != nil {
			return err
		}
	}
	if req.UserName != "" {
		if err := validateUserIdentity(req.UserName, "userName"); err != nil {
			return err
		}
	}
	if req.UserEmail != "" {
		if err := validateUserIdentity(req.UserEmail, "userEmail"); err != nil {
			return err
		}
	}
	return nil
}

// actionStage stages the named files, or with none every change but the
// conflicted files, which are staged one by one to mark each resolved:
// staging one wholesale would commit its conflict markers.
func actionStage(ctx context.Context, req gitActionRequest) (string, error) {
	if len(req.Files) == 0 {
		if len(req.unmerged) > 0 {
			return stageAllBut(ctx, req.unmerged)
		}
		return gitOutput(ctx, "add", "-A")
	}
	args := append([]string{"add", "--"}, req.Files...)
	return gitOutput(ctx, args...)
}

// stageAllBut stages every change but the conflicted files. Git add -A can't
// leave them out: git 2.47, which workspaces run, stages a conflicted file
// even when a pathspec excludes it. Nor can git add name all the rest, which
// takes time quadratic in how many there are and fails for a path that has
// gone or that is tracked in an ignored directory. So what git add -A would
// stage is listed, and update-index given the list.
func stageAllBut(ctx context.Context, unmerged []string) (string, error) {
	changed, err := gitCommand(ctx, "diff-files", "-z", "--name-status", "--no-renames", "--ignore-submodules=dirty").Output()
	if err != nil {
		return "", fmt.Errorf("listing changes: %w", err)
	}
	untracked, err := gitCommand(ctx, "ls-files", "-z", "--others", "--exclude-standard").Output()
	if err != nil {
		return "", fmt.Errorf("listing untracked files: %w", err)
	}

	skip := map[string]bool{}
	for _, p := range unmerged {
		skip[p] = true
	}
	var gone, present []string
	fields := strings.Split(string(changed), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		status, p := fields[i], fields[i+1]
		switch {
		case skip[p]:
		case status == "D":
			gone = append(gone, p)
		default:
			present = append(present, p)
		}
	}
	for _, p := range strings.Split(string(untracked), "\x00") {
		// A nested repo is listed with a slash after it, and staged by name.
		if p = strings.TrimSuffix(p, "/"); p != "" {
			present = append(present, p)
		}
	}

	// What has gone goes first, since a directory or symlink may have taken
	// its place, and by --force-remove, since update-index refuses to look
	// for a path beyond a symlink.
	out, err := updateIndex(ctx, gone, "--force-remove")
	if err != nil {
		return out, err
	}
	// --remove passes over a path that has gone since it was listed.
	added, err := updateIndex(ctx, present, "--add", "--remove")
	return out + added, err
}

// updateIndex runs git update-index with options on paths, if there are any.
func updateIndex(ctx context.Context, paths []string, options ...string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	args := append([]string{"update-index"}, options...)
	cmd := gitCommand(ctx, append(args, "-z", "--stdin")...)
	cmd.Stdin = strings.NewReader(strings.Join(paths, "\x00") + "\x00")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// actionUnstage resets the named files, or with none every staged change, to
// HEAD. Unstage all names paths too, leaving out the conflicted ones: a
// reset without paths would end a merge or cherry-pick in progress
// (MERGE_HEAD goes) and throw every conflict away, leaving its markers as
// an ordinary change for the next commit.
func actionUnstage(ctx context.Context, req gitActionRequest) (string, error) {
	// On an empty repo with no commits, HEAD doesn't exist so "git reset HEAD" fails.
	// Use "git rm --cached" in that case.
	hasHead := gitExec(ctx, "rev-parse", "HEAD") == nil
	if hasHead {
		if len(req.Files) == 0 {
			args := []string{"reset", "HEAD", "--", "."}
			for _, p := range req.unmerged {
				args = append(args, ":(exclude,literal)"+p)
			}
			return gitOutput(ctx, args...)
		}
		args := append([]string{"reset", "HEAD", "--"}, req.Files...)
		return gitOutput(ctx, args...)
	}
	if len(req.Files) == 0 {
		return gitOutput(ctx, "rm", "--cached", "-r", ".")
	}
	args := append([]string{"rm", "--cached", "--"}, req.Files...)
	return gitOutput(ctx, args...)
}

func actionSetConfig(ctx context.Context, req gitActionRequest) (string, error) {
	if req.UserName != "" {
		if _, err := gitOutput(ctx, "config", "user.name", req.UserName); err != nil {
			return "", fmt.Errorf("setting user.name: %w", err)
		}
	}
	if req.UserEmail != "" {
		if _, err := gitOutput(ctx, "config", "user.email", req.UserEmail); err != nil {
			return "", fmt.Errorf("setting user.email: %w", err)
		}
	}
	return "Git config updated", nil
}

func actionCommit(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Msg == "" {
		return "", &gitActionError{"commit message is required"}
	}
	return gitOutput(ctx, "commit", "-m", req.Msg)
}

// defaultRemote is the remote git itself would use for the current branch:
// for a push, remote.pushDefault or the branch's push remote first; then
// the remote the branch tracks; then origin. In a project workspace that
// sends pushes to devpad while origin, the upstream, is read-only.
func defaultRemote(ctx context.Context, push bool) string {
	branch := ""
	if out, err := gitOutput(ctx, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		branch = strings.TrimSpace(out)
	}
	var keys []string
	if push {
		if branch != "" {
			keys = append(keys, "branch."+branch+".pushRemote")
		}
		keys = append(keys, "remote.pushDefault")
	}
	if branch != "" {
		keys = append(keys, "branch."+branch+".remote")
	}
	for _, key := range keys {
		out, err := gitOutput(ctx, "config", "--get", key)
		// "." means the local repo, which a remote action has no use for.
		if remote := strings.TrimSpace(out); err == nil && remote != "" && remote != "." && validateGitRef(remote, "remote") == nil {
			return remote
		}
	}
	return "origin"
}

func actionPush(ctx context.Context, req gitActionRequest) (string, error) {
	remote := req.Remote
	if remote == "" {
		remote = defaultRemote(ctx, true)
	}
	args := []string{"push", remote}
	if req.Branch != "" {
		args = append(args, req.Branch)
	}
	return gitOutput(ctx, args...)
}

func actionPull(ctx context.Context, req gitActionRequest) (string, error) {
	remote := req.Remote
	if remote == "" {
		remote = defaultRemote(ctx, false)
	}
	args := []string{"pull", remote}
	if req.Branch != "" {
		args = append(args, req.Branch)
	}
	return gitOutput(ctx, args...)
}

func actionFetch(ctx context.Context, req gitActionRequest) (string, error) {
	remote := req.Remote
	if remote == "" {
		remote = defaultRemote(ctx, false)
	}
	args := []string{"fetch", remote}
	if req.Branch != "" {
		args = append(args, req.Branch)
	}
	return gitOutput(ctx, args...)
}

// actionCheckout switches to a local branch, or to a remote's through a new
// local branch tracking it. Checkouts run quiet, so that where the
// post-checkout hook fails, what they printed is the hook's.
func actionCheckout(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	// On it already, there is nothing to switch. Git run anyway could fail
	// for another reason, which HEAD couldn't tell from its hook's failure.
	if headIsBranch(ctx, req.Branch) {
		return "", nil
	}
	if req.Remote != "" && gitExec(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+req.Branch) != nil {
		return gitOutput(ctx, "checkout", "--quiet", "--track", req.Remote+"/"+req.Branch)
	}
	return gitOutput(ctx, "checkout", "--quiet", req.Branch)
}

func actionCheckoutNew(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	return gitOutput(ctx, "checkout", "--quiet", "-b", req.Branch)
}

func actionMerge(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	target := req.Branch
	if req.Remote != "" {
		target = req.Remote + "/" + req.Branch
	}
	return gitOutput(ctx, "merge", "--no-edit", target)
}

func actionMergeAbort(ctx context.Context, _ gitActionRequest) (string, error) {
	return gitOutput(ctx, "merge", "--abort")
}

// actionRebase replays the current branch's commits on top of another, such
// as the project's latest devpad/main. Only a plain rebase: picking,
// squashing or rewording commits is left to the terminal. A conflict stops
// it part-way, which status reports, until rebase-continue, rebase-skip or
// rebase-abort.
func actionRebase(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	return gitOutput(ctx, "rebase", rebaseOnto(req))
}

// rebaseOnto is what a rebase replays the current branch's commits onto, as
// git is given it.
func rebaseOnto(req gitActionRequest) string {
	if req.Remote != "" {
		return req.Remote + "/" + req.Branch
	}
	return req.Branch
}

// rebaseRewritesPublished reports whether rebasing the checked-out branch
// onto another would replace commits that devpad/<branch>, the project's
// copy of it, has. It wouldn't when onto already has all of those, as after
// a merge request merged them, so that git replays only what the project
// doesn't have or fast-forwards, nor when the branch is already on top of
// onto, which git leaves as it is unless it has merge commits to flatten.
// Where it can't tell it says it would.
func rebaseRewritesPublished(ctx context.Context, onto string) bool {
	out, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", onto+"^{commit}")
	if err != nil {
		// Git says so itself.
		return false
	}
	base := strings.TrimSpace(out)
	out, err = gitOutput(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		// A detached HEAD is no branch the project has.
		return false
	}
	branch := strings.TrimPrefix(strings.TrimSpace(out), "refs/heads/")
	out, err = gitOutput(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/"+sandboxBaseRemote+"/"+branch+"^{commit}")
	if err != nil {
		return true
	}
	published := strings.TrimSpace(out)

	count := func(args ...string) (int, bool) {
		out, err := gitOutput(ctx, append([]string{"rev-list", "--count"}, args...)...)
		if err != nil {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(out))
		return n, err == nil
	}
	replayed, ok := count("HEAD", "^"+base)
	if !ok {
		return true
	}
	ours, ok := count("HEAD", "^"+base, "^"+published)
	if !ok {
		return true
	}
	if replayed == ours {
		return false
	}
	merges, ok := count("--merges", "HEAD", "^"+base)
	onTop := gitExec(ctx, "merge-base", "--is-ancestor", base, "HEAD") == nil
	return !ok || merges > 0 || !onTop
}

// actionRebaseContinue commits the stopped commit as the user resolved it,
// with its own message (GIT_EDITOR is true), and replays the rest. The apply
// backend won't go on from a commit made by hand with nothing more staged,
// and skipping is git's only way past it, which then leaves nothing out. A
// step git was stopped part-way through, as by ctrl-C in a terminal, is put
// back first, or git would go on without it.
func actionRebaseContinue(ctx context.Context, _ gitActionRequest) (string, error) {
	if op := gitOperationInProgress(ctx); op != nil && op.apply && op.Paused && nothingToLose(ctx) {
		return gitOutput(ctx, "rebase", "--skip")
	}
	if err := rescheduleStoppedStep(ctx); err != nil {
		return "", err
	}
	return gitOutput(ctx, "rebase", "--continue")
}

// nothingToLose reports whether the reset a rebase's skip starts with has
// nothing to drop: no change to a tracked file, staged or not, and no merge
// still to be committed. It leaves submodules' work trees as they are. The
// state was checked before the action ran, but git is asked again, since
// files can have been saved since and a check that fails must not skip.
func nothingToLose(ctx context.Context) bool {
	return gitExec(ctx, "diff", "--no-ext-diff", "--quiet", "--cached", "--ignore-submodules=none") == nil &&
		gitExec(ctx, "diff", "--no-ext-diff", "--quiet", "--ignore-submodules=all") == nil &&
		gitExec(ctx, "rev-parse", "--quiet", "--verify", "MERGE_HEAD") != nil
}

func actionRebaseSkip(ctx context.Context, _ gitActionRequest) (string, error) {
	return gitOutput(ctx, "rebase", "--skip")
}

func actionRebaseAbort(ctx context.Context, _ gitActionRequest) (string, error) {
	return gitOutput(ctx, "rebase", "--abort")
}

func actionDeleteBranch(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	if req.Remote != "" {
		return gitOutput(ctx, "push", req.Remote, "--delete", req.Branch)
	}
	return gitOutput(ctx, "branch", "-d", req.Branch)
}

// actionForceDeleteBranch deletes a local branch that git branch -d refuses
// because it isn't merged, once the user has confirmed losing its commits.
func actionForceDeleteBranch(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Branch == "" {
		return "", &gitActionError{"branch is required"}
	}
	if req.Remote != "" {
		return "", &gitActionError{"only a local branch can be force-deleted"}
	}
	return gitOutput(ctx, "branch", "-D", req.Branch)
}

func actionDiscard(ctx context.Context, req gitActionRequest) (string, error) {
	if len(req.Files) == 0 {
		return "", &gitActionError{"files are required for discard"}
	}
	args := append([]string{"checkout", "--"}, req.Files...)
	return gitOutput(ctx, args...)
}

func actionInit(ctx context.Context, _ gitActionRequest) (string, error) {
	return gitOutput(ctx, "init")
}

func actionClone(ctx context.Context, req gitActionRequest) (string, error) {
	if req.URL == "" {
		return "", &gitActionError{"url is required for clone"}
	}
	// Try a direct clone first. This works when /workspace is empty.
	out, err := gitOutput(ctx, "clone", req.URL, ".")
	if err == nil {
		return out, nil
	}
	// If the directory is not empty, fall back to init + fetch + checkout.
	if !strings.Contains(out, "not an empty directory") &&
		!strings.Contains(out, "not empty") {
		return out, err
	}
	if initOut, initErr := gitOutput(ctx, "init"); initErr != nil {
		return initOut, initErr
	}
	if addOut, addErr := gitOutput(ctx, "remote", "add", "origin", req.URL); addErr != nil {
		return addOut, addErr
	}
	if fetchOut, fetchErr := gitOutput(ctx, "fetch", "origin"); fetchErr != nil {
		return fetchOut, fetchErr
	}
	// Determine the default remote branch.
	refOut, refErr := gitOutput(ctx, "symbolic-ref", "refs/remotes/origin/HEAD", "--short")
	defaultBranch := strings.TrimSpace(refOut)
	if refErr != nil || defaultBranch == "" {
		// Fallback: try common default branch names.
		for _, candidate := range []string{"origin/main", "origin/master"} {
			if gitExec(ctx, "rev-parse", "--verify", candidate) == nil {
				defaultBranch = candidate
				break
			}
		}
	}
	if defaultBranch == "" {
		return "Cloned but could not determine default branch. Use checkout to select one.", nil
	}
	// Strip "origin/" prefix for the local branch name.
	localBranch := strings.TrimPrefix(defaultBranch, "origin/")
	return gitOutput(ctx, "checkout", "-B", localBranch, defaultBranch)
}

func actionAcceptSSHHostKey(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Host == "" {
		return "", &gitActionError{"host is required"}
	}
	if req.Fingerprint == "" {
		return "", &gitActionError{"fingerprint is required"}
	}

	target, err := parseSSHHostTarget(req.Host)
	if err != nil {
		return "", &gitActionError{err.Error()}
	}
	keyType, err := normalizeSSHKeyType(req.KeyType)
	if err != nil {
		return "", &gitActionError{err.Error()}
	}

	scanOut, err := scanSSHHostKeys(ctx, target, keyType)
	if err != nil {
		return scanOut, fmt.Errorf("scanning ssh host key: %w", err)
	}

	line, err := matchingScannedHostKey(ctx, scanOut, req.Fingerprint, keyType)
	if err != nil {
		return scanOut, err
	}
	if err := appendKnownHostLine(line); err != nil {
		return scanOut, fmt.Errorf("writing known_hosts: %w", err)
	}

	displayKeyType := strings.ToUpper(keyType)
	if displayKeyType == "" {
		displayKeyType = "SSH"
	}
	return fmt.Sprintf("Accepted %s host key for %s", displayKeyType, target.KnownHost), nil
}

func scanSSHHostKeys(ctx context.Context, target *sshHostTarget, keyType string) (string, error) {
	args := []string{}
	if keyType != "" {
		args = append(args, "-t", keyType)
	}
	if target.Port != "" {
		args = append(args, "-p", target.Port)
	}
	args = append(args, target.ScanHost)

	cmd := exec.CommandContext(ctx, "ssh-keyscan", args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

type sshHostTarget struct {
	ScanHost  string
	Port      string
	KnownHost string
}

func parseSSHHostTarget(host string) (*sshHostTarget, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("host is required")
	}
	if strings.HasPrefix(host, "-") || strings.ContainsFunc(host, unicode.IsSpace) {
		return nil, fmt.Errorf("host is invalid")
	}

	if strings.HasPrefix(host, "[") {
		end := strings.Index(host, "]")
		if end <= 1 || end == len(host)-1 || host[end+1] != ':' {
			return nil, fmt.Errorf("host is invalid")
		}
		port := host[end+2:]
		if err := validateSSHPort(port); err != nil {
			return nil, err
		}
		scanHost := host[1:end]
		if scanHost == "" || strings.HasPrefix(scanHost, "-") || strings.ContainsFunc(scanHost, unicode.IsSpace) {
			return nil, fmt.Errorf("host is invalid")
		}
		return &sshHostTarget{ScanHost: scanHost, Port: port, KnownHost: host}, nil
	}

	if strings.Contains(host, "]") {
		return nil, fmt.Errorf("host is invalid")
	}
	return &sshHostTarget{ScanHost: host, KnownHost: host}, nil
}

func validateSSHPort(port string) error {
	if port == "" {
		return fmt.Errorf("port is required")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port is invalid")
	}
	return nil
}

func normalizeSSHKeyType(keyType string) (string, error) {
	keyType = strings.ToLower(strings.TrimSpace(keyType))
	if keyType == "" {
		return "", nil
	}
	switch keyType {
	case "rsa", "dsa", "ecdsa", "ed25519":
		return keyType, nil
	default:
		return "", fmt.Errorf("keyType is unsupported")
	}
}

func matchingScannedHostKey(ctx context.Context, scanOut, expectedFingerprint, expectedKeyType string) (string, error) {
	expectedFingerprint = strings.TrimSpace(expectedFingerprint)
	for _, line := range strings.Split(scanOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fingerprint, keyType, err := fingerprintKnownHostLine(ctx, line)
		if err != nil {
			continue
		}
		if fingerprint != expectedFingerprint {
			continue
		}
		if expectedKeyType != "" {
			normalizedExpected, err := normalizeSSHKeyType(expectedKeyType)
			if err != nil {
				return "", err
			}
			normalizedScanned, err := normalizeSSHKeyType(keyType)
			if err != nil || normalizedScanned != normalizedExpected {
				continue
			}
		}
		return line, nil
	}
	return "", fmt.Errorf("scanned SSH host key did not match expected fingerprint")
}

func preferredScannedHostKey(ctx context.Context, scanOut string) (line, fingerprint, keyType string, err error) {
	type scannedKey struct {
		line        string
		fingerprint string
		keyType     string
	}
	keys := []scannedKey{}
	for _, line := range strings.Split(scanOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fingerprint, keyType, err := fingerprintKnownHostLine(ctx, line)
		if err != nil {
			continue
		}
		keys = append(keys, scannedKey{line: line, fingerprint: fingerprint, keyType: keyType})
	}
	if len(keys) == 0 {
		return "", "", "", fmt.Errorf("no SSH host keys found")
	}

	for _, preferred := range []string{"ed25519", "ecdsa", "rsa", "dsa"} {
		for _, key := range keys {
			normalized, err := normalizeSSHKeyType(key.keyType)
			if err == nil && normalized == preferred {
				return key.line, key.fingerprint, normalized, nil
			}
		}
	}

	key := keys[0]
	normalized, err := normalizeSSHKeyType(key.keyType)
	if err != nil {
		normalized = strings.ToLower(key.keyType)
	}
	return key.line, key.fingerprint, normalized, nil
}

func fingerprintKnownHostLine(ctx context.Context, line string) (fingerprint, keyType string, err error) {
	cmd := exec.CommandContext(ctx, "ssh-keygen", "-lf", "-")
	cmd.Stdin = strings.NewReader(line + "\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", "", fmt.Errorf("fingerprinting ssh host key: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 4 {
		return "", "", fmt.Errorf("unexpected ssh-keygen output")
	}
	keyType = strings.Trim(fields[len(fields)-1], "()")
	return fields[1], keyType, nil
}

func appendKnownHostLine(line string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolving home directory: %w", err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0700); err != nil {
		return fmt.Errorf("creating .ssh directory: %w", err)
	}

	knownHostsPath := filepath.Join(sshDir, "known_hosts")
	existing, err := os.ReadFile(knownHostsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading known_hosts: %w", err)
	}
	for _, existingLine := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(existingLine) == line {
			return nil
		}
	}

	f, err := os.OpenFile(knownHostsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("opening known_hosts: %w", err)
	}
	defer f.Close()
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		if _, err := f.WriteString("\n"); err != nil {
			return fmt.Errorf("separating known_hosts entry: %w", err)
		}
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("appending known_hosts entry: %w", err)
	}
	return nil
}

func actionRemoteAdd(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Remote == "" || req.URL == "" {
		return "", &gitActionError{"remote name and url are required"}
	}
	return gitOutput(ctx, "remote", "add", req.Remote, req.URL)
}

func actionRemoteRemove(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Remote == "" {
		return "", &gitActionError{"remote name is required"}
	}
	return gitOutput(ctx, "remote", "remove", req.Remote)
}

func actionRemoteRename(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Remote == "" || req.NewName == "" {
		return "", &gitActionError{"remote name and new name are required"}
	}
	return gitOutput(ctx, "remote", "rename", req.Remote, req.NewName)
}

func actionRemoteSetURL(ctx context.Context, req gitActionRequest) (string, error) {
	if req.Remote == "" || req.URL == "" {
		return "", &gitActionError{"remote name and url are required"}
	}
	return gitOutput(ctx, "remote", "set-url", req.Remote, req.URL)
}

// parseGitStatus runs git status and returns structured entries. Its
// paths come NUL-terminated (-z), so a name with a space, a quote or a
// character outside ASCII arrives as it is, not quoted. Status takes no
// optional locks, so refreshing the index never holds .git/index.lock
// while an action under the agent's lock needs it.
func parseGitStatus(ctx context.Context) []gitStatusEntry {
	cmd := gitCommand(ctx, "--no-optional-locks", "status", "--porcelain=v2", "-z")
	out, err := cmd.Output()
	if err != nil {
		return []gitStatusEntry{}
	}
	return parseGitStatusOutput(string(out))
}

// statusLabel maps a single porcelain status byte to a human-readable string.
func statusLabel(b byte) string {
	switch b {
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'M':
		return "modified"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	default:
		return "modified"
	}
}

// submoduleMode is the mode git gives a submodule, which it keeps as the
// commit checked out in it.
const submoduleMode = "160000"

// parseGitStatusOutput parses the output of `git status --porcelain=v2 -z`
// into structured entries. When a file has changes in both the index and the
// work-tree (e.g. "MM"), two entries are emitted: one staged and one unstaged.
// StatusCode is the code as version 1 of the format and git status --short
// write it, with a space for the side that has no change.
func parseGitStatusOutput(out string) []gitStatusEntry {
	entries := []gitStatusEntry{}
	records := strings.Split(out, "\x00")
	for i := 0; i < len(records); i++ {
		kind, rest, ok := strings.Cut(records[i], " ")
		if !ok {
			continue
		}
		// What comes before the path, which may have spaces of its own:
		// XY, submodule state, modes of HEAD, the index and the work tree,
		// names of HEAD's and the index's blobs, and a rename's score. An
		// unmerged path has the modes and blobs of three stages instead.
		var before int
		switch kind {
		case "?":
			entries = append(entries, gitStatusEntry{Path: rest, StatusCode: "??", Status: "untracked"})
			continue
		case "!":
			entries = append(entries, gitStatusEntry{Path: rest, StatusCode: "!!", Status: "ignored"})
			continue
		case "1":
			before = 7
		case "2":
			before = 8
			// A rename or copy names the new path, then the one it came
			// from as a record of its own.
			i++
		case "u":
			before = 9
		default:
			continue
		}
		fields := strings.SplitN(rest, " ", before+1)
		if len(fields) != before+1 || len(fields[0]) != 2 {
			continue
		}
		xy := strings.ReplaceAll(fields[0], ".", " ")
		path := fields[before]

		// An unmerged path is one entry, unstaged until the user stages
		// it to mark it resolved.
		if kind == "u" {
			entries = append(entries, gitStatusEntry{Path: path, StatusCode: xy, Status: "conflicted"})
			continue
		}
		// Emit a staged entry for the index change
		if xy[0] != ' ' {
			entries = append(entries, gitStatusEntry{
				Path:       path,
				StatusCode: xy,
				Status:     statusLabel(xy[0]),
				Staged:     true,
			})
		}
		// Emit an unstaged entry for the work-tree change
		if xy[1] != ' ' {
			entries = append(entries, gitStatusEntry{
				Path:       path,
				StatusCode: xy,
				Status:     statusLabel(xy[1]),
				submodule:  fields[3] == submoduleMode,
			})
		}
	}
	return entries
}

// gitExec runs a git command and returns an error if it fails.
func gitExec(ctx context.Context, args ...string) error {
	cmd := gitCommand(ctx, args...)
	return cmd.Run()
}

// gitOutput runs a git command and returns its combined stdout+stderr.
func gitOutput(ctx context.Context, args ...string) (string, error) {
	cmd := gitCommand(ctx, args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func gitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return gitCommandIn(ctx, workspaceRoot, args...)
}

// gitCommandIn is gitCommand for a repo in dir instead of the workspace root.
func gitCommandIn(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// A group of its own, so that what git started stops with it.
	cmd.SysProcAttr = commandSysProcAttr()
	cmd.Cancel = func() error { return stopGit(cmd) }
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_SSH_COMMAND="+gitSSHCommand,
		"GIT_MERGE_AUTOEDIT=no",
		"GIT_EDITOR=true",
	)
	return cmd
}

// gitStopGrace is how long git, and what it started, get to stop once asked
// to, before they are killed.
var gitStopGrace = 5 * time.Second

// stopGit stops a git command whose context has ended, and what it started,
// such as a fetch, a hook or a filter, which killing git alone would leave
// running. They are asked to first, as ctrl-C does in a terminal: git then
// removes its lock files, where one that is killed leaves them behind for
// every later command to fail on.
func stopGit(cmd *exec.Cmd) error {
	// For what left the group with git's output open, which would keep the
	// command from ending. Not set until now, as it also bounds how long a
	// hook's background process may hold the output of a git that has ended.
	cmd.WaitDelay = gitStopGrace + time.Second

	pgid := cmd.Process.Pid
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	// A hook that reads from the container's terminal, where the agent's
	// group is in the foreground, has its whole group stopped, and a stopped
	// process acts on no signal but this and SIGKILL.
	_ = signalProcessGroup(pgid, syscall.SIGCONT)
	go killGroupAfter(pgid, gitStopGrace)
	return nil
}

// killGroupAfter kills what is left of a process group after grace. It looks
// throughout, so as to be done with the group as soon as it is gone and never
// signal another that has been given its ID since.
func killGroupAfter(pgid int, grace time.Duration) {
	for deadline := time.Now().Add(grace); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) {
			return
		}
	}
	_ = signalProcessGroup(pgid, syscall.SIGKILL)
}
