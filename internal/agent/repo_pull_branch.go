package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// RepoFetchBranchRequest reads Branch of URL, or of the canonical repo's
// origin where URL is empty.
type RepoFetchBranchRequest struct {
	Branch string `json:"branch"`
	URL    string `json:"url,omitempty"`
}

// RepoFetchBranch reads a branch of a URL, such as the project's fork, or
// of upstreamURL, the canonical repo's origin, where in.URL is empty, as a
// pull request's branch is there: it brings the branch's commits into the
// canonical repo, moving none of its branches, and returns the commit the
// branch is at, with an empty SHA where there is no such branch.
func (c *Client) RepoFetchBranch(ctx context.Context, upstreamURL string, in RepoFetchBranchRequest) (*RepoBranch, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/fetch-branch", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(UpstreamHeader, upstreamURL)
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo fetch branch", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoFastForwardRequest moves Branch from From to To, a commit that
// descends from it.
type RepoFastForwardRequest struct {
	Branch string `json:"branch"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// RepoFastForward moves a branch of the canonical repo other than its
// default branch forward, from the commit it must be at to a later one the
// repo has. A branch elsewhere, or a commit that doesn't descend from it,
// is refused with 409.
func (c *Client) RepoFastForward(ctx context.Context, in RepoFastForwardRequest) (*RepoBranch, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/fast-forward", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo fast-forward", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// Why a sandbox's branch didn't catch up with devpad's.
const (
	// CatchUpDiverged is a branch with commits devpad's lacks.
	CatchUpDiverged = "diverged"
	// CatchUpNotOnBranch is a checkout on another branch, or none.
	CatchUpNotOnBranch = "not_on_branch"
	// CatchUpOperation is a rebase, merge or other operation stopped
	// part-way.
	CatchUpOperation = "operation_in_progress"
	// CatchUpFailed is git refusing the fast-forward, as over changes in the
	// work tree it would overwrite.
	CatchUpFailed = "failed"
)

// RepoCatchUp is what catching a sandbox's branch up with devpad's did.
type RepoCatchUp struct {
	Branch string `json:"branch"`
	// Before is the commit the checkout was at, and SHA the one it is at
	// now; Target is devpad's branch.
	Before string `json:"before"`
	SHA    string `json:"sha"`
	Target string `json:"target"`
	Moved  bool   `json:"moved"`
	// Reason says why it didn't move where devpad's branch has commits it
	// lacks, empty where it moved or had them all.
	Reason string `json:"reason,omitempty"`
}

// RepoCatchUp brings a canonical branch's commits into a sandbox from a
// bundle of it, as devpad/<branch>, and fast-forwards the sandbox's
// checkout of the branch to them where it can. The answer comes from the
// sandbox, so it is only fit for telling its agent, and for deciding what
// the agent's own round may do to its branch.
func (c *Client) RepoCatchUp(ctx context.Context, branch string, bundle io.Reader) (*RepoCatchUp, error) {
	u := fmt.Sprintf("%s/api/repo/catch-up?branch=%s", c.baseURL, url.QueryEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var result RepoCatchUp
	if err := c.doRepoJSON(req, "repo catch up", &result); err != nil {
		return nil, err
	}
	return &result, nil
}
