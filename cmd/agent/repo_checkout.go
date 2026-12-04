package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

type repoCheckoutResult struct {
	Branch      string `json:"branch"`
	SHA         string `json:"sha"`
	Upstream    string `json:"upstream"`
	UpstreamSHA string `json:"upstreamSha"`
	Created     bool   `json:"created"`
	// HookError is what the post-checkout hook said, or how it ended, where
	// it failed once the branch was checked out.
	HookError string `json:"hookError,omitempty"`
}

// repoCheckoutTimeout is how long a switch to a project branch gets, from
// receiving its bundle to the end of the switch.
var repoCheckoutTimeout = repoTimeout

// handleRepoCheckout runs in a project workspace. It stores a bundle of a
// canonical branch as devpad/<branch>, creates the local branch from it if
// the workspace does not have one, tracking devpad/<branch>, and switches
// to the local branch. An existing local branch is never moved, so local
// commits survive; git switch refuses rather than overwrite uncommitted
// changes. A post-checkout hook that fails leaves the branch checked out, so
// it is reported beside the switch, never as its failure, and one that fails
// part-way says it may have left files changed. Once the bundle is here the
// switch runs to its end, whatever becomes of the request, as a git action
// does; a request that goes away before then fails to send it.
func handleRepoCheckout(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := outliveRequest(r.Context(), repoCheckoutTimeout)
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

	result := repoCheckoutResult{Branch: branch, Upstream: sandboxBaseRemote + "/" + branch}
	ref := "refs/remotes/" + result.Upstream
	if out, err := gitOutput(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--force", "--", bundle, "refs/heads/"+branch+":"+ref); err != nil {
		writeErr(w, http.StatusBadRequest, "fetching bundle: "+strings.TrimSpace(out))
		return
	}
	out, err := gitOutput(ctx, "rev-parse", ref)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "resolving "+ref)
		return
	}
	result.UpstreamSHA = strings.TrimSpace(out)

	if gitExec(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) != nil {
		if out, err := gitOutput(ctx, "branch", "--no-track", branch, ref); err != nil {
			writeErr(w, http.StatusInternalServerError, "creating branch: "+strings.TrimSpace(out))
			return
		}
		// Set by hand, since git only tracks a ref of a configured remote and
		// the devpad remote may not be set up yet.
		if err := trackDevpad(ctx, branch); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		result.Created = true
	}
	// On it already, there is nothing to switch. Git run anyway could fail
	// for another reason, which HEAD couldn't tell from its hook's failure.
	if !headIsBranch(ctx, branch) {
		// Quiet, so that where its hook fails, what it printed is the hook's.
		out, err := gitOutput(ctx, "switch", "--quiet", "--no-guess", branch)
		timedOut := err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)
		// A switch that ran out of time, or that the agent stopped, leaves ctx
		// spent, and what it left behind still has to be read.
		readCtx, cancelRead := context.WithTimeout(context.WithoutCancel(ctx), gitTimeout)
		defer cancelRead()
		ctx = readCtx
		if err != nil {
			why := strings.TrimSpace(out)
			if timedOut {
				why = "it took too long, so devpad stopped it"
			} else if why == "" {
				why = err.Error()
			}
			// Git writes the files, then HEAD, then runs the post-checkout
			// hook and exits as it does, so one that moved HEAD has switched.
			if !headIsBranch(ctx, branch) {
				// Git that failed part-way, as where a filter fails, leaves
				// the files it had switched as changes.
				writeJSON(w, http.StatusConflict, map[string]any{"error": "switching to " + branch + ": " + why, "reloadFiles": true})
				return
			}
			result.HookError = why
		}
	}

	out, err = gitOutput(ctx, "rev-parse", "HEAD")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "resolving HEAD: "+strings.TrimSpace(out))
		return
	}
	result.SHA = strings.TrimSpace(out)
	writeJSON(w, http.StatusOK, result)
}

// headIsBranch reports whether branch is the one checked out.
func headIsBranch(ctx context.Context, branch string) bool {
	out, err := gitOutput(ctx, "symbolic-ref", "--quiet", "HEAD")
	return err == nil && strings.TrimSpace(out) == "refs/heads/"+branch
}

type repoBranchStatus struct {
	Branch      string `json:"branch"`
	SHA         string `json:"sha"`
	UpstreamSHA string `json:"upstreamSha,omitempty"`
	// Ahead counts local commits the project does not have, Behind the
	// project's commits the local branch lacks.
	Ahead  int `json:"ahead"`
	Behind int `json:"behind"`
}

// handleRepoBranchStatus compares a local branch of a project workspace with
// devpad/<branch>, the project's copy as of the last fetch. A branch the
// project does not have is compared with every devpad/* branch, so Ahead
// counts the commits that exist only here.
func handleRepoBranchStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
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
	sha, err := resolveCommit(ctx, "refs/heads/"+branch, branch, "branch")
	if err != nil {
		writeErr(w, http.StatusNotFound, "branch not found: "+branch)
		return
	}
	result := repoBranchStatus{Branch: branch, SHA: sha}
	upstream := "refs/remotes/" + sandboxBaseRemote + "/" + branch
	if up, err := gitOutput(ctx, "rev-parse", "--verify", "--quiet", upstream+"^{commit}"); err == nil {
		result.UpstreamSHA = strings.TrimSpace(up)
		out, err := gitOutput(ctx, "rev-list", "--left-right", "--count", sha+"..."+result.UpstreamSHA)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "comparing "+branch)
			return
		}
		if _, err := fmt.Sscanf(strings.TrimSpace(out), "%d %d", &result.Ahead, &result.Behind); err != nil {
			writeErr(w, http.StatusInternalServerError, "parsing rev-list output")
			return
		}
	} else {
		out, err := gitOutput(ctx, "rev-list", "--count", sha, "--not", "--remotes="+sandboxBaseRemote)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "counting commits on "+branch)
			return
		}
		if _, err := fmt.Sscanf(strings.TrimSpace(out), "%d", &result.Ahead); err != nil {
			writeErr(w, http.StatusInternalServerError, "parsing rev-list output")
			return
		}
	}
	writeJSON(w, http.StatusOK, result)
}
