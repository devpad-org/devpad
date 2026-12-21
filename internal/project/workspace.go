package project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/workspace"
)

// The project workspace is the user's own IDE for a project. It is as
// untrusted as a sandbox, since the IDE assistant runs in it: it never
// reaches the canonical repo, and devpad moves every commit with bundles.
// Unlike a sandbox it owns no branch. It can check out any canonical branch,
// and publish any local branch except protected branches and branches owned
// by sandboxes. Publishing only fast-forwards, so it can add commits to an
// agent's or merge request's branch but never rewrite them; protected
// branches still move only through a merge. Only the user, from the IDE,
// replaces a branch the project has with one they rewrote, as by a rebase,
// naming both commits (ReplaceWorkspaceBranch).

// Workspace returns the project's workspace, or ErrNoWorkspace before it has
// been opened.
func (s *service) Workspace(ctx context.Context, userID, projectID int64) (*workspace.Workspace, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	return s.projectWorkspace(ctx, p)
}

func (s *service) projectWorkspace(ctx context.Context, p *Project) (*workspace.Workspace, error) {
	all, err := s.workspaces.ListByProject(ctx, p.UserID, p.ID)
	if err != nil {
		return nil, err
	}
	for _, ws := range all {
		if ws.IsProjectWorkspace() {
			return ws, nil
		}
	}
	return nil, ErrNoWorkspace
}

// runningWorkspace returns the project's workspace if it is running.
func (s *service) runningWorkspace(ctx context.Context, p *Project) (*workspace.Workspace, error) {
	ws, err := s.projectWorkspace(ctx, p)
	if err != nil {
		return nil, err
	}
	if ws.Status != workspace.StatusRunning {
		return nil, workspace.ErrNotRunning
	}
	return ws, nil
}

// workspaceOpenTimeout bounds creating and seeding a project workspace,
// which runs on after the request that asked for it goes away.
const workspaceOpenTimeout = 15 * time.Minute

// OpenWorkspace returns the project's workspace, creating it on first use
// with the default branch checked out and the setup script started. created
// reports whether it is new. The workspace does not count against the
// sandbox limit.
//
// Creating and seeding outlive the request, so a client that goes away
// cannot leave a half-made workspace behind. One left unseeded anyway, by a
// crash or a failed cleanup, holds nothing of the user's yet, so it is
// replaced.
func (s *service) OpenWorkspace(ctx context.Context, userID, projectID int64) (ws *workspace.Workspace, created bool, err error) {
	detached := context.WithoutCancel(ctx)
	// A new workspace should not start on an image about to be replaced.
	// The wait is bounded, and comes before the time making the workspace
	// gets; after it, the workspace gets the last image that built, and can
	// be rebuilt once the build ends.
	waitCtx, cancelWait := context.WithTimeout(detached, environmentOpenWait)
	if p, err := s.getReady(waitCtx, userID, projectID); err == nil {
		if existing, err := s.projectWorkspace(waitCtx, p); errors.Is(err, ErrNoWorkspace) || (err == nil && !existing.RepoSeeded) {
			if err := s.awaitBuild(waitCtx, p.ID); err != nil {
				log.Printf("project %d: making its workspace without waiting longer for its environment build: %v", p.ID, err)
			}
		}
	}
	cancelWait()

	ctx, cancel := context.WithTimeout(detached, workspaceOpenTimeout)
	defer cancel()
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, false, err
	}
	unlock := s.lockWorkspace(p.ID)
	defer unlock()
	if s.isDeleting(p.ID) {
		return nil, false, ErrDeleting
	}

	existing, err := s.projectWorkspace(ctx, p)
	switch {
	case err == nil && existing.RepoSeeded:
		return existing, false, nil
	case err == nil:
		log.Printf("project %d: replacing unseeded workspace %d", p.ID, existing.ID)
		if err := s.workspaces.Delete(ctx, userID, existing.ID); err != nil {
			return nil, false, fmt.Errorf("removing unseeded workspace: %w", err)
		}
	case !errors.Is(err, ErrNoWorkspace):
		return nil, false, err
	}

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, false, err
	}
	ws, err = s.workspaces.CreateProjectWorkspace(ctx, userID, workspace.ProjectWorkspaceSpec{
		ProjectID:   p.ID,
		Name:        p.Name,
		Description: p.Description,
		Image:       imageFor(p),
	})
	if err != nil {
		return nil, false, err
	}
	if err := s.seedSandbox(ctx, c, userID, ws.ID, p.DefaultBranch); err != nil {
		if delErr := s.workspaces.Delete(ctx, userID, ws.ID); delErr != nil {
			log.Printf("project %d: removing unseeded workspace %d: %v", p.ID, ws.ID, delErr)
		}
		return nil, false, fmt.Errorf("seeding workspace: %w", err)
	}
	ws.RepoSeeded = true
	// Its services were started with it, and the script may need them, so
	// it waits for them as a sandbox's does.
	if err := s.queueSetup(ctx, p, ws); err != nil {
		log.Printf("project %d: queueing the setup script in workspace %d: %v", p.ID, ws.ID, err)
	}
	s.prepare(userID, ws.ID)
	return ws, true, nil
}

func (s *service) isDeleting(projectID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleting[projectID]
}

// lockWorkspace serializes opening a project's workspace, so concurrent
// opens create it once, and Delete waits for an open in flight.
func (s *service) lockWorkspace(projectID int64) func() {
	s.mu.Lock()
	l, ok := s.workspaceLocks[projectID]
	if !ok {
		l = &sync.Mutex{}
		s.workspaceLocks[projectID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// CheckoutWorkspaceBranch starts bringing a canonical branch into the
// project workspace as devpad/<branch> and switching to it, creating the
// local branch if the workspace does not have one; an existing local branch
// keeps its commits. The switch is the workspace's git job id, which the
// caller chooses and reads as it does any of the workspace's git jobs: it is
// returned once the branch's bundle is in the workspace, ended if that is
// within wait. Asked to stop before then, the switch is given up
// (workspace.ErrGitJobStopped).
func (s *service) CheckoutWorkspaceBranch(ctx context.Context, userID, projectID int64, id, branch string, wait time.Duration) (*agent.GitJob, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	if !validGitJobID.MatchString(id) {
		return nil, invalid("job must be 8 to 64 letters, digits, - or _")
	}
	ws, err := s.runningWorkspace(ctx, p)
	if err != nil {
		return nil, err
	}
	// From before the bundle is made, so that asking for the job meanwhile
	// says it is on its way, and stopping it gives the bundle up.
	ctx, started := s.workspaces.GitJobStarting(ctx, ws.ID, id)
	defer started()
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, stoppedStart(ctx, err)
	}
	bundle, err := c.RepoBundle(ctx, branch)
	if err != nil {
		return nil, stoppedStart(ctx, err)
	}
	defer bundle.Close()
	return s.workspaces.CheckoutProjectBranch(ctx, userID, ws.ID, id, branch, bundle, wait)
}

// stoppedStart is err, the failure of a step towards starting a git job on
// ctx, from GitJobStarting, or workspace.ErrGitJobStopped where the step
// failed because the job was asked to stop meanwhile: the workspace was
// never sent it, so nothing ran.
func stoppedStart(ctx context.Context, err error) error {
	if workspace.GitJobStartStopped(ctx) {
		return workspace.ErrGitJobStopped
	}
	return err
}

// validGitJobID is what a workspace's agent takes for a git job's ID.
var validGitJobID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// SyncWorkspaceBase refreshes devpad/<branch> in the project workspace, the
// default branch unless given, so the user can merge in work that has
// landed since.
func (s *service) SyncWorkspaceBase(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		branch = p.DefaultBranch
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	ws, err := s.runningWorkspace(ctx, p)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	bundle, err := c.RepoBundle(ctx, branch)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	return s.workspaces.FetchSandboxBase(ctx, userID, ws.ID, branch, bundle)
}

// maxFetchBranches bounds one fetch through the devpad remote.
const maxFetchBranches = 256

// FetchWorkspaceBranches brings canonical branches' commits into the project
// workspace, for git fetch through the devpad remote, which then moves
// devpad/<branch> itself. The names come from the workspace, so each is
// checked and must exist in the canonical repo; only those branches travel.
func (s *service) FetchWorkspaceBranches(ctx context.Context, userID, projectID int64, branches []string) error {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return err
	}
	unique, err := uniqueBranches(branches)
	if err != nil {
		return err
	}
	ws, err := s.runningWorkspace(ctx, p)
	if err != nil {
		return err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return err
	}
	refs, err := c.RepoRefs(ctx)
	if err != nil {
		return err
	}
	exists := make(map[string]bool, len(refs.Branches))
	for _, ref := range refs.Branches {
		exists[ref.Name] = true
	}
	for _, branch := range unique {
		if !exists[branch] {
			return invalid("branch %q does not exist", branch)
		}
	}
	// One bundle carries every branch, so a wide fetch costs the repo
	// container one bundle rather than one per branch.
	bundle, err := c.RepoBundleBranches(ctx, unique)
	if err != nil {
		return err
	}
	defer bundle.Close()
	if _, err := s.workspaces.FetchProjectBranches(ctx, userID, ws.ID, unique, bundle); err != nil {
		return err
	}
	return nil
}

// uniqueBranches checks the branch names of one fetch from the workspace
// and drops repeats.
func uniqueBranches(branches []string) ([]string, error) {
	if len(branches) == 0 || len(branches) > maxFetchBranches {
		return nil, invalid("fetch between 1 and %d branches", maxFetchBranches)
	}
	unique := make([]string, 0, len(branches))
	seen := make(map[string]bool, len(branches))
	for _, branch := range branches {
		if !validBranchName(branch) {
			return nil, invalid("branch is not a valid branch name")
		}
		if !seen[branch] {
			seen[branch] = true
			unique = append(unique, branch)
		}
	}
	return unique, nil
}

// ReplaceBranchInput is a branch of the project workspace that replaces the
// project's copy, as after the user rebased it.
type ReplaceBranchInput struct {
	Branch string
	// SHA is the commit of the workspace's branch the user saw, which must
	// still be the one it is at.
	SHA string
	// Lease is the commit of the project's copy the user agreed to replace,
	// which it must still be at.
	Lease string
}

// PublishWorkspaceBranch copies a local branch of the project workspace into
// the canonical repo under the same name. The name comes from the request and
// is checked here, never taken from the workspace. Protected branches and
// branches owned by sandboxes are refused, and the import only
// fast-forwards an existing branch. An open merge request for the branch
// then follows the new commit.
func (s *service) PublishWorkspaceBranch(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error) {
	return s.publishWorkspaceBranch(ctx, userID, projectID, branch, func(c *agent.Client, bundle io.Reader) (*agent.RepoBranch, error) {
		return c.RepoImportFastForward(ctx, branch, bundle)
	})
}

// ReplaceWorkspaceBranch is PublishWorkspaceBranch for a branch that may no
// longer have the project's commits, as after a rebase, at the user's
// request: the import replaces the project's copy, provided it is still at
// the commit the user agreed to replace and the workspace's branch at the
// one they saw. Only the IDE asks it, never the devpad remote, which the
// workspace's assistant can push through too.
func (s *service) ReplaceWorkspaceBranch(ctx context.Context, userID, projectID int64, in ReplaceBranchInput) (*agent.RepoBranch, error) {
	if !IsCommitHash(in.SHA) || !IsCommitHash(in.Lease) {
		return nil, invalid("name the commit to publish and the one it replaces by their full hashes")
	}
	return s.publishWorkspaceBranch(ctx, userID, projectID, in.Branch, func(c *agent.Client, bundle io.Reader) (*agent.RepoBranch, error) {
		return c.RepoImportLease(ctx, in.Branch, in.Lease, in.SHA, bundle)
	})
}

// publishWorkspaceBranch copies a branch of the project workspace into the
// canonical repo with publish, then tells the branch listeners.
func (s *service) publishWorkspaceBranch(ctx context.Context, userID, projectID int64, branch string, publish func(c *agent.Client, bundle io.Reader) (*agent.RepoBranch, error)) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	if p.IsProtected(branch) {
		return nil, ErrPublishProtected
	}
	ws, err := s.runningWorkspace(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := s.reservePublish(ctx, p, branch); err != nil {
		return nil, err
	}
	defer s.releasePublish(p.ID, branch)

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	bundle, err := s.workspaces.BundleProjectBranch(ctx, userID, ws.ID, branch)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	published, err := publish(c, bundle)
	if err != nil {
		return nil, err
	}
	// Told while the branch is still held for this publish, so its
	// publishes are told in order.
	s.branchMoved(ctx, BranchMove{UserID: userID, ProjectID: p.ID, Branch: branch, SHA: published.SHA, Cause: MovePublished})
	s.recordPush(ctx, p.ID, userID, ws.ID, branch, published.SHA)
	return published, nil
}

// recordPush leaves the workspace's devpad/<branch>, and what the branch
// tracks, as git push would: the IDE's push doesn't go through git, so
// without it a later git pull in a terminal finds nothing to pull from. A
// push through the devpad remote does the same itself. Only what the
// workspace shows depends on it, so the push stands whatever happens here,
// and an agent from before it (404) is left as it is.
func (s *service) recordPush(ctx context.Context, projectID, userID, workspaceID int64, branch, sha string) {
	err := s.workspaces.RecordProjectPush(ctx, userID, workspaceID, branch, sha)
	var agentErr *agent.AgentError
	if err == nil || (errors.As(err, &agentErr) && agentErr.StatusCode == http.StatusNotFound) {
		return
	}
	log.Printf("project %d: recording the push of %s in workspace %d: %v", projectID, branch, workspaceID, err)
}

// WorkspaceBranchStatus compares a branch of the project workspace with the
// project's. The workspace's devpad/<branch> copy is refreshed first when it
// is stale, so the counts reflect the project as it is now. The counts come
// from the workspace and are only fit for showing the user.
func (s *service) WorkspaceBranchStatus(ctx context.Context, userID, projectID int64, branch string) (*WorkspaceBranchStatus, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	ws, err := s.runningWorkspace(ctx, p)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	refs, err := c.RepoRefs(ctx)
	if err != nil {
		return nil, err
	}
	canonical := ""
	for _, ref := range refs.Branches {
		if ref.Name == branch {
			canonical = ref.SHA
		}
	}

	local, err := s.workspaces.ProjectBranchStatus(ctx, userID, ws.ID, branch)
	if err != nil {
		return nil, err
	}
	if canonical != "" && local.UpstreamSHA != canonical {
		bundle, err := c.RepoBundle(ctx, branch)
		if err != nil {
			return nil, err
		}
		_, err = s.workspaces.FetchSandboxBase(ctx, userID, ws.ID, branch, bundle)
		bundle.Close()
		if err != nil {
			return nil, err
		}
		if local, err = s.workspaces.ProjectBranchStatus(ctx, userID, ws.ID, branch); err != nil {
			return nil, err
		}
	}

	status := &WorkspaceBranchStatus{
		Branch:       branch,
		Published:    canonical != "",
		SHA:          local.SHA,
		CanonicalSHA: canonical,
		Ahead:        local.Ahead,
		Behind:       local.Behind,
	}
	sandboxes, err := s.workspaces.ListByProject(ctx, userID, p.ID)
	if err != nil {
		return nil, err
	}
	for _, sb := range sandboxes {
		if sb.IsSandbox() && sb.Branch == branch {
			status.SandboxOwned = true
		}
	}
	return status, nil
}

// reservePublish refuses a protected branch, or one that a sandbox owns or
// is being created for, and holds it until releasePublish so no sandbox can claim it while the
// import is in flight. A sandbox force-publishes its branch, so it would
// otherwise discard what the user published.
func (s *service) reservePublish(ctx context.Context, p *Project, branch string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.deleting[p.ID] {
		return ErrDeleting
	}
	if err := s.checkUnprotected(ctx, p.ID, branch, ErrPublishProtected); err != nil {
		return err
	}
	if s.pending[p.ID][branch] {
		return ErrBranchInUse
	}
	if s.publishing[p.ID][branch] {
		return ErrBranchPublishing
	}
	existing, err := s.workspaces.ListByProject(ctx, p.UserID, p.ID)
	if err != nil {
		return err
	}
	for _, ws := range existing {
		if ws.IsSandbox() && ws.Branch == branch {
			return ErrBranchInUse
		}
	}
	if s.publishing[p.ID] == nil {
		s.publishing[p.ID] = make(map[string]bool)
	}
	s.publishing[p.ID][branch] = true
	return nil
}

func (s *service) releasePublish(projectID int64, branch string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.publishing[projectID], branch)
	if len(s.publishing[projectID]) == 0 {
		delete(s.publishing, projectID)
	}
}
