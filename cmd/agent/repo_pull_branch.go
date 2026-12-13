package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// A pull request's branch, once devpad has pushed it to the project's fork
// or the upstream, can move there without devpad: the upstream's
// maintainers may push to it. Before devpad pushes it again, it reads where
// the branch is (handleRepoFetchBranch), and where the maintainers' commits
// only add to devpad's, it brings the branch forward to them
// (handleRepoFastForward). The task's sandbox catches up with them before
// its agent's next round (handleRepoCatchUp).

// pullHeadRefPrefix keeps, in the canonical repo, the commit devpad last
// read a pull request's branch at, on the fork or the upstream, so its
// commits stay while devpad decides what to do with them.
const pullHeadRefPrefix = "refs/devpad/pull/"

// handleRepoFetchBranch reads one branch of the URL devpad gives, the
// project's fork, or of origin, the upstream, where it gives none, as a pull
// request's branch is there: it fetches the branch's commits into
// refs/devpad/pull/<branch> and says the commit it is at, empty where there
// is no such branch. Anyone the fork lets push may have pushed them, so
// their objects are checked as they come, and no branch of the repo moves.
func handleRepoFetchBranch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGitRequestBody)
	var req struct {
		Branch string `json:"branch"`
		URL    string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.URL != "" && !pushURLAllowed(req.URL) {
		writeErr(w, http.StatusBadRequest, "url must be an SSH URL")
		return
	}
	// Under devpad's agent client timeout, so devpad hears why a slow fetch
	// failed.
	ctx, cancel := context.WithTimeout(r.Context(), upstreamFetchTimeout)
	defer cancel()
	if err := validateBranchName(ctx, req.Branch, "branch"); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	remote, where := req.URL, "the fork"
	if remote == "" {
		// As a push to the upstream does, this waits for a fetch, so origin
		// holds still.
		select {
		case upstreamBusy <- struct{}{}:
			defer func() { <-upstreamBusy }()
		case <-ctx.Done():
			writeErr(w, http.StatusServiceUnavailable, "a fetch from the upstream is still running")
			return
		}
		if !checkUpstream(ctx, w, r) {
			return
		}
		remote, where = "origin", "the upstream"
	}

	ref := "refs/heads/" + req.Branch
	keep := pullHeadRefPrefix + req.Branch
	out, err := gitOutput(ctx, "ls-remote", "--", remote, ref)
	if err != nil {
		writeRemoteErr(w, where, "reading", strings.TrimSpace(out))
		return
	}
	if lsRemoteSHA(out, ref) == "" {
		// Nothing to keep: the branch isn't there, as once it is deleted.
		gitExec(ctx, "update-ref", "-d", keep)
		writeJSON(w, http.StatusOK, repoBranchResult{Branch: req.Branch})
		return
	}
	if out, err := gitOutput(ctx, "-c", "transfer.fsckObjects=true", "-c", "fetch.fsckObjects=true",
		"fetch", "--no-tags", "--no-write-fetch-head", "--", remote, "+"+ref+":"+keep); err != nil {
		writeRemoteErr(w, where, "fetching from", strings.TrimSpace(out))
		return
	}
	// The branch may have moved since ls-remote read it: what was fetched
	// is where it is now.
	sha, err := resolveCommit(ctx, keep, req.Branch, "branch")
	if err != nil {
		writeRevError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, repoBranchResult{Branch: req.Branch, SHA: sha})
}

// writeRemoteErr says why reading a branch of the fork or the upstream
// failed.
func writeRemoteErr(w http.ResponseWriter, where, doing, msg string) {
	if isSSHHostKeyVerificationFailure(msg) {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("%s %s: its SSH host key is not one devpad trusts: %s", doing, where, msg))
		return
	}
	writeErr(w, http.StatusBadGateway, fmt.Sprintf("%s %s: %s", doing, where, msg))
}

// lsRemoteSHA is the commit git ls-remote's output names for ref, empty
// where it names none. The remote wrote the output, so only a whole hash on
// a line of exactly that ref counts.
func lsRemoteSHA(out, ref string) string {
	for _, line := range strings.Split(out, "\n") {
		sha, name, ok := strings.Cut(strings.TrimRight(line, "\r"), "\t")
		if ok && name == ref && isFullHash(sha) {
			return sha
		}
	}
	return ""
}

// handleRepoFastForward moves a branch of the canonical repo from the
// commit devpad names to a later one the repo has, as to commits pushed to
// a pull request's branch: only forward, only from that commit, which the
// update checks again as it moves the branch, and never the default branch.
func handleRepoFastForward(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxGitRequestBody)
	var req struct {
		Branch string `json:"branch"`
		From   string `json:"from"`
		To     string `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !isFullHash(req.From) || !isFullHash(req.To) {
		writeErr(w, http.StatusBadRequest, "from and to must be full commit hashes")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()
	current, err := resolveBranch(ctx, req.Branch, "branch")
	if err != nil {
		writeRevError(w, err)
		return
	}
	if head, err := gitOutput(ctx, "symbolic-ref", "--short", "HEAD"); err == nil && strings.TrimSpace(head) == req.Branch {
		writeErr(w, http.StatusForbidden, "devpad doesn't fast-forward the default branch this way")
		return
	}
	if current != req.From {
		writeErr(w, http.StatusConflict, fmt.Sprintf("%s has moved since devpad looked at it; look again", req.Branch))
		return
	}
	to, err := resolveCommit(ctx, req.To, req.To, "commit")
	if err != nil {
		writeRevError(w, err)
		return
	}
	if to != current {
		if gitExec(ctx, "merge-base", "--is-ancestor", current, to) != nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("%s has commits %s lacks, so it can't be fast-forwarded to it", req.Branch, to[:12]))
			return
		}
		if out, err := gitOutput(ctx, "update-ref", "refs/heads/"+req.Branch, to, current); err != nil {
			writeErr(w, http.StatusConflict, fmt.Sprintf("%s moved as devpad fast-forwarded it: %s", req.Branch, strings.TrimSpace(out)))
			return
		}
	}
	writeJSON(w, http.StatusOK, repoBranchResult{Branch: req.Branch, SHA: to})
}

// Why a sandbox's branch didn't catch up with devpad's.
const (
	// catchUpDiverged is a branch with commits devpad's lacks, which a
	// fast-forward would lose.
	catchUpDiverged = "diverged"
	// catchUpNotOnBranch is a checkout on another branch, or none.
	catchUpNotOnBranch = "not_on_branch"
	// catchUpOperation is a rebase, merge or other operation stopped
	// part-way.
	catchUpOperation = "operation_in_progress"
	// catchUpFailed is git refusing the fast-forward, as over changes in
	// the work tree it would overwrite.
	catchUpFailed = "failed"
)

// repoCatchUp is what catching a sandbox's branch up with devpad's did.
type repoCatchUp struct {
	Branch string `json:"branch"`
	// Before is the commit the checkout was at, and SHA the one it is at
	// now; Target is devpad's branch, which the checkout reaches where it
	// moved.
	Before string `json:"before"`
	SHA    string `json:"sha"`
	Target string `json:"target"`
	Moved  bool   `json:"moved"`
	// Reason says why it didn't move where devpad's branch has commits it
	// lacks, empty where it moved or had them all.
	Reason string `json:"reason,omitempty"`
}

// handleRepoCatchUp brings a canonical branch's commits into a sandbox from
// a bundle, as devpad/<branch>, and fast-forwards the checkout to them when
// it is on that branch with nothing they lack, so the sandbox's agent
// builds on commits that came to its branch without it, as from a pull
// request's maintainers. A checkout it can't fast-forward stays as it is,
// and the answer says why.
func handleRepoCatchUp(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), repoTimeout)
	defer cancel()

	branch := r.URL.Query().Get("branch")
	if err := validateBranchName(ctx, branch, "branch"); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if gitExec(ctx, "rev-parse", "--git-dir") != nil {
		writeErr(w, http.StatusConflict, "workspace has no repository")
		return
	}
	bundle, cleanup, err := receiveBundle(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defer cleanup()
	ref := "refs/remotes/" + sandboxBaseRemote + "/" + branch
	if out, err := gitOutput(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--force", "--", bundle, "refs/heads/"+branch+":"+ref); err != nil {
		writeErr(w, http.StatusBadRequest, "fetching bundle: "+strings.TrimSpace(out))
		return
	}
	target, err := resolveCommit(ctx, ref, ref, "branch")
	if err != nil {
		writeRevError(w, err)
		return
	}
	res := repoCatchUp{Branch: branch, Target: target}
	if head, err := gitOutput(ctx, "symbolic-ref", "--quiet", "HEAD"); err != nil || strings.TrimSpace(head) != "refs/heads/"+branch {
		res.Reason = catchUpNotOnBranch
		if before, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			res.Before, res.SHA = strings.TrimSpace(before), strings.TrimSpace(before)
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	before, err := resolveCommit(ctx, "HEAD", "HEAD", "HEAD")
	if err != nil {
		writeRevError(w, err)
		return
	}
	res.Before, res.SHA = before, before
	switch {
	case before == target || gitExec(ctx, "merge-base", "--is-ancestor", target, before) == nil:
		// It has every commit of devpad's already.
	case gitExec(ctx, "merge-base", "--is-ancestor", before, target) != nil:
		res.Reason = catchUpDiverged
	case readGitRepoState(ctx).Operation != nil:
		res.Reason = catchUpOperation
	default:
		if _, err := gitOutput(ctx, "merge", "--ff-only", "--quiet", target); err != nil {
			res.Reason = catchUpFailed
			break
		}
		res.SHA, res.Moved = target, true
	}
	writeJSON(w, http.StatusOK, res)
}
