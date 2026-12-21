package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// projectCheckout is what a switch to a project branch brought into the
// workspace repo.
type projectCheckout struct {
	Branch string `json:"branch"`
	// Upstream is the project's copy of the branch here, devpad/<branch>,
	// and UpstreamSHA its commit once the bundle is fetched.
	Upstream    string `json:"upstream"`
	UpstreamSHA string `json:"upstreamSha,omitempty"`
	// Created is set when the workspace had no such branch, and got one
	// from the project's.
	Created bool `json:"created,omitempty"`
}

// handleRepoCheckout runs in a project workspace. It starts a switch to a
// project branch, whose bundle is the request's body, as the job the request
// names, and answers with the job, as starting any git action does. A request
// that goes away before its bundle is here starts nothing; once it is, the
// switch is the job's, and runs to its end. An agent from before jobs has no
// such route, so devpad never has one switch with nothing to follow it by.
func handleRepoCheckout(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	id := r.URL.Query().Get("job")
	if !gitJobIDRE.MatchString(id) {
		writeErr(w, http.StatusBadRequest, "job must be 8 to 64 letters, digits, - or _")
		return
	}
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
	req := gitActionRequest{
		Action:   "checkout",
		Branch:   branch,
		bundle:   bundle,
		checkout: &projectCheckout{Branch: branch, Upstream: sandboxBaseRemote + "/" + branch},
	}
	startGitJob(w, r, id, req, actionProjectCheckout, cleanup)
}

// actionProjectCheckout stores the bundle of a canonical branch as
// devpad/<branch>, creates the local branch from it if the workspace does
// not have one, tracking devpad/<branch>, and switches to the local branch.
// An existing local branch is never moved, so local commits survive; git
// switch refuses rather than overwrite uncommitted changes. It runs as the
// checkout action does, under the same lock and guard, and what it did is
// read from the repo in the same way: a post-checkout hook that fails leaves
// the branch checked out, so it is said beside the switch, never as its
// failure.
func actionProjectCheckout(ctx context.Context, req gitActionRequest) (string, error) {
	branch, co := req.Branch, req.checkout
	ref := "refs/remotes/" + co.Upstream
	if out, err := gitOutput(ctx, "fetch", "--no-tags", "--no-write-fetch-head", "--force", "--", req.bundle, "refs/heads/"+branch+":"+ref); err != nil {
		return "fetching bundle: " + strings.TrimSpace(out), err
	}
	out, err := gitOutput(ctx, "rev-parse", ref)
	if err != nil {
		return "resolving " + ref + ": " + strings.TrimSpace(out), err
	}
	co.UpstreamSHA = strings.TrimSpace(out)

	if gitExec(ctx, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch) != nil {
		if out, err := gitOutput(ctx, "branch", "--no-track", branch, ref); err != nil {
			return "creating branch: " + strings.TrimSpace(out), err
		}
		// Set by hand, since git only tracks a ref of a configured remote and
		// the devpad remote may not be set up yet.
		if err := trackDevpad(ctx, branch); err != nil {
			return "", err
		}
		co.Created = true
	}
	// On it already, there is nothing to switch. Git run anyway could fail
	// for another reason, which HEAD couldn't tell from its hook's failure.
	if headIsBranch(ctx, branch) {
		return "", nil
	}
	// Quiet, so that where its hook fails, what it printed is the hook's.
	return gitOutput(ctx, "switch", "--quiet", "--no-guess", branch)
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

// handleRepoPushed records in a project workspace that devpad took a push of
// one of its branches at sha, leaving the repo as git push does: devpad/<branch>
// moves to the commit pushed, which the workspace has since the push came
// from it, and a branch that tracks nothing starts tracking devpad/<branch>,
// as the remote helper has one do after its first push. A push from the IDE
// goes to devpad without git, so the host asks this after each; git does the
// same itself after a push through the devpad remote, which this then
// leaves as it is. Neither touches HEAD, the index or the work tree.
func handleRepoPushed(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), gitTimeout)
	defer cancel()

	branch := r.URL.Query().Get("branch")
	if err := validateBranchName(ctx, branch, "branch"); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sha := r.URL.Query().Get("sha")
	if !isFullHash(sha) {
		writeErr(w, http.StatusBadRequest, "sha must be a full commit hash")
		return
	}
	if gitExec(ctx, "rev-parse", "--git-dir") != nil {
		writeErr(w, http.StatusConflict, "workspace has no repository")
		return
	}
	if gitExec(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+branch) != nil {
		writeErr(w, http.StatusNotFound, "branch not found: "+branch)
		return
	}
	// A commit the workspace no longer has, as after a reset and a gc, is
	// left for the next comparison with the project to fetch.
	ref := "refs/remotes/" + sandboxBaseRemote + "/" + branch
	if gitExec(ctx, "cat-file", "-e", sha+"^{commit}") == nil {
		if out, err := gitOutput(ctx, "update-ref", "-m", "update by push", ref, sha); err != nil {
			writeErr(w, http.StatusInternalServerError, "moving "+ref+": "+strings.TrimSpace(out))
			return
		}
	}
	if err := trackDevpadIfUntracked(ctx, branch); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, repoBranchResult{Branch: branch, SHA: sha})
}
