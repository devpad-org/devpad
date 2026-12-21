package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// RepoRef is a branch and the commit it points at.
type RepoRef struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
}

// RepoRefs lists a repo's branches and its default branch.
type RepoRefs struct {
	DefaultBranch string    `json:"defaultBranch"`
	Branches      []RepoRef `json:"branches"`
}

// RepoBranch is the result of seeding or importing a branch.
type RepoBranch struct {
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
}

// RepoInit turns the container's /workspace into a canonical bare repo,
// cloned from upstreamURL when it is non-empty.
func (c *Client) RepoInit(ctx context.Context, defaultBranch, upstreamURL string) (*RepoRefs, error) {
	payload, err := json.Marshal(map[string]string{"defaultBranch": defaultBranch, "upstreamUrl": upstreamURL})
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/init", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var refs RepoRefs
	if err := c.doRepoJSON(req, "repo init", &refs); err != nil {
		return nil, err
	}
	return &refs, nil
}

// RepoRefs lists the branches of the repo in /workspace.
func (c *Client) RepoRefs(ctx context.Context) (*RepoRefs, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/repo/refs", nil)
	if err != nil {
		return nil, err
	}
	var refs RepoRefs
	if err := c.doRepoJSON(req, "repo refs", &refs); err != nil {
		return nil, err
	}
	return &refs, nil
}

// RepoComparison describes how head has diverged from base.
type RepoComparison struct {
	Base      string `json:"base"`
	Head      string `json:"head"`
	BaseSHA   string `json:"baseSha"`
	HeadSHA   string `json:"headSha"`
	MergeBase string `json:"mergeBase"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
}

// RepoCompare counts the commits head has that base lacks (Ahead) and the
// reverse (Behind).
func (c *Client) RepoCompare(ctx context.Context, base, head string) (*RepoComparison, error) {
	q := url.Values{"base": {base}, "head": {head}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/repo/compare?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var cmp RepoComparison
	if err := c.doRepoJSON(req, "repo compare", &cmp); err != nil {
		return nil, err
	}
	return &cmp, nil
}

// RepoBundle streams a git bundle of one branch. The caller must close it.
func (c *Client) RepoBundle(ctx context.Context, branch string) (io.ReadCloser, error) {
	return c.RepoBundleBranches(ctx, []string{branch})
}

// RepoBundleBranches streams one bundle of several branches. The caller must
// close it.
func (c *Client) RepoBundleBranches(ctx context.Context, branches []string) (io.ReadCloser, error) {
	return c.repoBundle(ctx, "/api/repo/bundle", url.Values{"branch": branches})
}

func (c *Client) repoBundle(ctx context.Context, path string, q url.Values) (io.ReadCloser, error) {
	u := c.baseURL + path + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("repo bundle: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, parseError(resp)
	}
	return resp.Body, nil
}

// RepoSeed clones a bundle of base into an empty /workspace and checks out a
// new branch, setting the commit identity when name or email is non-empty.
func (c *Client) RepoSeed(ctx context.Context, base, branch, name, email string, bundle io.Reader) (*RepoBranch, error) {
	q := url.Values{"base": {base}, "branch": {branch}, "name": {name}, "email": {email}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/seed?"+q.Encode(), bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo seed", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoImport fetches branch from a bundle into the repo in /workspace,
// ignoring every other ref in the bundle.
func (c *Client) RepoImport(ctx context.Context, branch string, bundle io.Reader) (*RepoBranch, error) {
	return c.repoImport(ctx, url.Values{"branch": {branch}}, bundle)
}

// RepoImportFastForward is RepoImport, except that an existing branch only
// moves forward: the import fails with a 409 *AgentError unless the bundle's
// commit descends from the branch's current one.
func (c *Client) RepoImportFastForward(ctx context.Context, branch string, bundle io.Reader) (*RepoBranch, error) {
	return c.repoImport(ctx, url.Values{"branch": {branch}, "ffOnly": {"true"}}, bundle)
}

// RepoImportLease is RepoImport, except that the branch must be at lease,
// the commit devpad looked at, as it moves, and the bundle's branch at sha
// where sha isn't empty: it replaces the branch, rewritten or not, only
// where nothing has moved it since. Either refused is a 409 *AgentError.
func (c *Client) RepoImportLease(ctx context.Context, branch, lease, sha string, bundle io.Reader) (*RepoBranch, error) {
	q := url.Values{"branch": {branch}, "lease": {lease}}
	if sha != "" {
		q.Set("sha", sha)
	}
	return c.repoImport(ctx, q, bundle)
}

func (c *Client) repoImport(ctx context.Context, q url.Values, bundle io.Reader) (*RepoBranch, error) {
	u := c.baseURL + "/api/repo/import?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo import", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoDiffFile is one file changed by a diff.
type RepoDiffFile struct {
	Path      string `json:"path"`
	OldPath   string `json:"oldPath,omitempty"`
	Status    string `json:"status"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
}

// RepoDiff lists the files merging head into base changes: those head
// changed since its merge base with base, or, when the two have more than
// one merge base and head merges cleanly, those the trial merge changes on
// base, since no diff from one merge base is sure to show what the merge
// does.
type RepoDiff struct {
	BaseSHA string `json:"baseSha"`
	HeadSHA string `json:"headSha"`
	// MergeBase is head's merge base with base, the first of them when
	// there are more.
	MergeBase string `json:"mergeBase"`
	// MergeBases counts head's merge bases with base.
	MergeBases int `json:"mergeBases"`
	// From and To are the commits Files compare: MergeBase and HeadSHA, or
	// BaseSHA and the trial merge of head onto it.
	From  string         `json:"from"`
	To    string         `json:"to"`
	Files []RepoDiffFile `json:"files"`
}

// RepoDiff lists the files merging head into base changes. Both are branch
// names or full commit hashes.
func (c *Client) RepoDiff(ctx context.Context, base, head string) (*RepoDiff, error) {
	q := url.Values{"base": {base}, "head": {head}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/repo/diff?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var diff RepoDiff
	if err := c.doRepoJSON(req, "repo diff", &diff); err != nil {
		return nil, err
	}
	return &diff, nil
}

// RepoCommit is a commit a merge request proposes.
type RepoCommit struct {
	SHA     string   `json:"sha"`
	Parents []string `json:"parents"`
	Author  string   `json:"author"`
	// AuthoredAt is the commit's own date, which whoever made it chose.
	AuthoredAt time.Time `json:"authoredAt"`
	Subject    string    `json:"subject"`
}

// RepoLog lists the commits head has that base lacks, newest first.
type RepoLog struct {
	Commits []RepoCommit `json:"commits"`
	// Truncated says there were more commits than the agent lists.
	Truncated bool `json:"truncated"`
}

// RepoLog lists the commits head has that base lacks. Both are branch names
// or full commit hashes.
func (c *Client) RepoLog(ctx context.Context, base, head string) (*RepoLog, error) {
	q := url.Values{"base": {base}, "head": {head}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/repo/log?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var log RepoLog
	if err := c.doRepoJSON(req, "repo log", &log); err != nil {
		return nil, err
	}
	return &log, nil
}

// RepoFile returns a file's contents at a branch or full commit hash.
func (c *Client) RepoFile(ctx context.Context, rev, path string) ([]byte, error) {
	q := url.Values{"rev": {rev}, "path": {path}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/repo/file?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("repo file: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, parseError(resp)
	}
	return io.ReadAll(resp.Body)
}

// RepoTreeEntry is one entry of a directory in the canonical repo. Type is
// blob, tree or commit (a submodule), as git names them.
type RepoTreeEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// MaxRepoReadDirs and MaxRepoReadFiles are the most paths the agent reads in
// one RepoRead; callers with more split them across requests. They match
// the agent's own limits.
const (
	MaxRepoReadDirs  = 16
	MaxRepoReadFiles = 512
)

// RepoReadRequest lists directories and reads files at one rev.
type RepoReadRequest struct {
	Rev   string   `json:"rev"`
	Dirs  []string `json:"dirs,omitempty"`
	Files []string `json:"files,omitempty"`
	// MaxBytes is the most file content to read; files are read in order
	// and those past it skipped. Zero is the agent's own limit.
	MaxBytes int `json:"maxBytes,omitempty"`
}

// RepoRead is what a RepoReadRequest found, in the order asked for.
type RepoRead struct {
	// Commit is what the rev resolved to, which everything was read at.
	Commit string         `json:"commit"`
	Dirs   []RepoReadDir  `json:"dirs"`
	Files  []RepoReadFile `json:"files"`
}

// RepoReadDir is a directory's entries, up to the agent's cap.
type RepoReadDir struct {
	Path      string          `json:"path"`
	Found     bool            `json:"found"`
	Entries   []RepoTreeEntry `json:"entries"`
	Truncated bool            `json:"truncated"`
}

// RepoReadFile is a file's contents. A file that is found but too large to
// read, or past the request's budget, has none.
type RepoReadFile struct {
	Path     string `json:"path"`
	Found    bool   `json:"found"`
	Content  []byte `json:"content,omitempty"`
	TooLarge bool   `json:"tooLarge,omitempty"`
	Skipped  bool   `json:"skipped,omitempty"`
}

// RepoRead lists directories and reads files at a branch or full commit
// hash in one request.
func (c *Client) RepoRead(ctx context.Context, in RepoReadRequest) (*RepoRead, error) {
	// Refused here rather than by the agent, whose 400 callers may take for
	// paths with nothing there.
	if len(in.Dirs) > MaxRepoReadDirs || len(in.Files) > MaxRepoReadFiles {
		return nil, fmt.Errorf("repo read: at most %d dirs and %d files can be read at once, asked for %d and %d", MaxRepoReadDirs, MaxRepoReadFiles, len(in.Dirs), len(in.Files))
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/read", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var result RepoRead
	if err := c.doRepoJSON(req, "repo read", &result); err != nil {
		return nil, err
	}
	// Callers match answers to what they asked by position.
	if len(result.Dirs) != len(in.Dirs) || len(result.Files) != len(in.Files) {
		return nil, fmt.Errorf("repo read: asked for %d dirs and %d files, got %d and %d", len(in.Dirs), len(in.Files), len(result.Dirs), len(result.Files))
	}
	for i, d := range result.Dirs {
		if d.Path != in.Dirs[i] {
			return nil, fmt.Errorf("repo read: asked for %s, got %s", in.Dirs[i], d.Path)
		}
	}
	for i, f := range result.Files {
		if f.Path != in.Files[i] {
			return nil, fmt.Errorf("repo read: asked for %s, got %s", in.Files[i], f.Path)
		}
	}
	return &result, nil
}

// RepoMergeRequest merges Source into Target. ExpectedSourceSHA and
// ExpectedTargetSHA, when set, refuse the merge if Source or Target has
// moved, and ExpectedTree if it would land another tree.
type RepoMergeRequest struct {
	Source            string `json:"source"`
	Target            string `json:"target"`
	Strategy          string `json:"strategy"`
	Message           string `json:"message"`
	ExpectedSourceSHA string `json:"expectedSourceSha"`
	ExpectedTargetSHA string `json:"expectedTargetSha"`
	ExpectedTree      string `json:"expectedTree,omitempty"`
	// UnchangedPaths, when set, refuses the merge if it would land any of
	// these paths otherwise than Target has them.
	UnchangedPaths []string `json:"unchangedPaths,omitempty"`
	Name           string   `json:"name"`
	Email          string   `json:"email"`
}

// RepoMergeResult is where the target branch moved to.
type RepoMergeResult struct {
	Target    string `json:"target"`
	SHA       string `json:"sha"`
	Strategy  string `json:"strategy"`
	MergeBase string `json:"mergeBase"`
}

// RepoMerge merges one branch into another in the canonical repo. A merge
// with conflicts fails with an *AgentError listing them.
func (c *Client) RepoMerge(ctx context.Context, in RepoMergeRequest) (*RepoMergeResult, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/merge", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	var result RepoMergeResult
	if err := c.doRepoJSON(req, "repo merge", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoPush pushes a branch of the canonical repo to upstreamURL, which must
// be the repo's origin.
func (c *Client) RepoPush(ctx context.Context, upstreamURL, branch string) (*RepoBranch, error) {
	u := fmt.Sprintf("%s/api/repo/push?branch=%s", c.baseURL, url.QueryEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(UpstreamHeader, upstreamURL)
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo push", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoPushBranchRequest pushes Branch, which must be at SHA, to URL, or to
// the canonical repo's origin where URL is empty. Lease, where set, is the
// commit the branch must be at there, which the push then replaces.
type RepoPushBranchRequest struct {
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
	URL    string `json:"url,omitempty"`
	Lease  string `json:"lease,omitempty"`
}

// RepoPushBranch pushes a branch of the canonical repo, at the commit it
// must be at, to a URL, such as the project's fork, or to upstreamURL, the
// repo's origin, where in.URL is empty. Without a lease it never forces: a
// branch that moved, or that has commits there it lacks, is refused with
// 409. With one it replaces the branch there, as after a rebase, only while
// it is still at the lease, and is refused with 409 otherwise.
func (c *Client) RepoPushBranch(ctx context.Context, upstreamURL string, in RepoPushBranchRequest) (*RepoBranch, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/push-branch", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(UpstreamHeader, upstreamURL)
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo push branch", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoSetHead makes an existing branch the canonical repo's default branch.
func (c *Client) RepoSetHead(ctx context.Context, branch string) error {
	u := fmt.Sprintf("%s/api/repo/head?branch=%s", c.baseURL, url.QueryEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return err
	}
	var result RepoBranch
	return c.doRepoJSON(req, "repo set head", &result)
}

// RepoDeleteBranch deletes a branch of the canonical repo other than its
// default branch, only while it points at sha, and returns the commit it
// pointed at.
func (c *Client) RepoDeleteBranch(ctx context.Context, branch, sha string) (*RepoBranch, error) {
	q := url.Values{"branch": {branch}, "sha": {sha}}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/api/repo/branch?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo delete branch", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoFetchBase updates a sandbox's devpad/<branch> from a bundle of the
// canonical branch.
func (c *Client) RepoFetchBase(ctx context.Context, branch string, bundle io.Reader) (*RepoBranch, error) {
	u := fmt.Sprintf("%s/api/repo/fetch-base?branch=%s", c.baseURL, url.QueryEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var result RepoBranch
	if err := c.doRepoJSON(req, "repo fetch base", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoFetchBases brings each branch's commits into a project workspace from
// one bundle of them, for the git fetch through the devpad remote that
// asked, which moves devpad/<branch> itself; it returns the bundle's
// commits.
func (c *Client) RepoFetchBases(ctx context.Context, branches []string, bundle io.Reader) ([]RepoBranch, error) {
	return c.repoFetchBases(ctx, url.Values{"branch": branches}, bundle)
}

func (c *Client) repoFetchBases(ctx context.Context, q url.Values, bundle io.Reader) ([]RepoBranch, error) {
	u := c.baseURL + "/api/repo/fetch-bases?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	var result struct {
		Branches []RepoBranch `json:"branches"`
	}
	if err := c.doRepoJSON(req, "repo fetch bases", &result); err != nil {
		return nil, err
	}
	return result.Branches, nil
}

// RepoCheckout starts a switch to a canonical branch in a project
// workspace, as the job id: the agent updates devpad/<branch> from a bundle
// of the branch, creates the local branch from it if it does not exist, and
// switches to it, never discarding local changes. It returns once the bundle
// is there and the job has started, or ended if that is within wait, and the
// job is then read as any git job is: its result's Checkout says what the
// switch brought in. A ctx that ends before the bundle has arrived starts
// nothing. An agent from before jobs is refused with ErrAgentOutdated,
// having switched nothing.
func (c *Client) RepoCheckout(ctx context.Context, id, branch string, bundle io.Reader, wait time.Duration) (*GitJob, error) {
	query := url.Values{"branch": {branch}, "job": {id}}
	if wait > 0 {
		query.Set("wait_ms", strconv.FormatInt(min(wait, MaxGitJobWait).Milliseconds(), 10))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/git/jobs/checkout?"+query.Encode(), bundle)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	return c.doGitJob(req, "repo checkout", true)
}

// RepoBranchStatus compares a project workspace's local branch with its
// devpad/<branch> copy of the project's branch.
type RepoBranchStatus struct {
	Branch      string `json:"branch"`
	SHA         string `json:"sha"`
	UpstreamSHA string `json:"upstreamSha,omitempty"`
	Ahead       int    `json:"ahead"`
	Behind      int    `json:"behind"`
}

// RepoBranchStatus reads how a local branch of a project workspace compares
// with the project's copy as of the workspace's last fetch.
func (c *Client) RepoBranchStatus(ctx context.Context, branch string) (*RepoBranchStatus, error) {
	u := fmt.Sprintf("%s/api/repo/branch-status?branch=%s", c.baseURL, url.QueryEscape(branch))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var result RepoBranchStatus
	if err := c.doRepoJSON(req, "repo branch status", &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// RepoPushed records in a project workspace that devpad took a push of
// branch at sha: devpad/<branch> moves there, and a branch that tracks
// nothing starts tracking it, as git push leaves them. An agent from before
// this answers 404.
func (c *Client) RepoPushed(ctx context.Context, branch, sha string) error {
	q := url.Values{"branch": {branch}, "sha": {sha}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/repo/pushed?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	var result RepoBranch
	return c.doRepoJSON(req, "repo pushed", &result)
}

func (c *Client) doRepoJSON(req *http.Request, op string, out any) error {
	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return parseError(resp)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decoding %s: %w", op, err)
	}
	return nil
}
