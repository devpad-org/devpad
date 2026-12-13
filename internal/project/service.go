package project

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/container"
	"github.com/devpad-org/devpad/internal/database"
	"github.com/devpad-org/devpad/internal/encrypt"
	"github.com/devpad-org/devpad/internal/workspace"
)

// Service defines project and sandbox operations.
type Service interface {
	Create(ctx context.Context, userID int64, in CreateInput) (*Project, error)
	List(ctx context.Context, userID int64) ([]*Project, error)
	// Overviews summarizes every project's activity for the launcher.
	Overviews(ctx context.Context, userID int64) ([]*Overview, []*WorkspaceLink, error)
	Get(ctx context.Context, userID, projectID int64) (*Project, error)
	Update(ctx context.Context, userID, projectID int64, in UpdateInput) (*Project, error)
	// SetBranches changes the project's default branch, the other branches
	// it protects, those merge requests merge into automatically, and those
	// that run the pipeline.
	SetBranches(ctx context.Context, userID, projectID int64, in BranchesInput) (*Project, error)
	// SetPipelineConfig records the project's pipeline for commits without
	// a pipeline file. It stores the text as it is: the caller checks it
	// parses, and a pipeline that runs it fails if it does not.
	SetPipelineConfig(ctx context.Context, userID, projectID int64, config string) (*Project, error)
	// DeleteBranch deletes a branch that is not protected and that nothing
	// is using, only while it still points at sha.
	DeleteBranch(ctx context.Context, userID, projectID int64, branch, sha string) (*agent.RepoBranch, error)
	Delete(ctx context.Context, userID, projectID int64) error
	Branches(ctx context.Context, userID, projectID int64) (*agent.RepoRefs, error)
	ListSandboxes(ctx context.Context, userID, projectID int64) ([]*workspace.Workspace, error)
	CreateSandbox(ctx context.Context, userID, projectID int64, in SandboxInput) (*workspace.Workspace, error)
	StartSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*workspace.Workspace, error)
	PublishSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error)
	// PublishSandboxFastForward is PublishSandbox for a branch that got
	// commits its sandbox's agent didn't make, as ones devpad brought in
	// from a pull request's branch: the branch only moves forward, so a
	// sandbox that left them out is refused, and told to merge
	// devpad/<branch> first.
	PublishSandboxFastForward(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error)
	// PublishSandboxOver is PublishSandbox for a branch that must be at
	// lease, the commit devpad looked at, as it moves: the sandbox's branch
	// replaces it, rewritten or not, only where nothing moved it since.
	PublishSandboxOver(ctx context.Context, userID, projectID, workspaceID int64, lease string) (*agent.RepoBranch, error)
	SyncSandboxBase(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error)
	Compare(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoComparison, error)
	Diff(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoDiff, error)
	Log(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoLog, error)
	FileAt(ctx context.Context, userID, projectID int64, rev, path string) ([]byte, error)
	ReadAt(ctx context.Context, userID, projectID int64, in agent.RepoReadRequest) (*agent.RepoRead, error)
	// PinPipeline pins what a pipeline tests in the canonical repo, never
	// moving a branch; PipelineBundle writes a bundle of it, and
	// DeletePipelineRef forgets it. TrialMerge reads the commit a pin of a
	// source onto a target tests, without pinning it. See pipeline_ref.go.
	PinPipeline(ctx context.Context, userID, projectID int64, pin agent.PipelinePin) (*agent.PipelinePinResult, error)
	TrialMerge(ctx context.Context, userID, projectID int64, source, target string) (*agent.TrialMerge, error)
	PipelineBundle(ctx context.Context, userID, projectID int64, pipelineID string, w io.Writer) (int64, error)
	DeletePipelineRef(ctx context.Context, userID, projectID int64, pipelineID string) error
	Merge(ctx context.Context, userID, projectID int64, in MergeInput) (*agent.RepoMergeResult, error)
	Push(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error)
	// PushBranch pushes a branch that isn't protected, at the commit it
	// must be at, to the project's fork, or to its upstream where in.Fork
	// is empty, for a pull request. It never forces, except over in.Lease,
	// the commit devpad last pushed or read the branch at there.
	PushBranch(ctx context.Context, userID, projectID int64, in PushBranchInput) (*agent.RepoBranch, error)
	// FetchBranch reads a branch that isn't protected from the project's
	// fork, or its upstream where in.Fork is empty, where devpad pushed it
	// for a pull request, bringing its commits into the canonical repo
	// without moving any branch, and says the commit it is at there: empty
	// where it isn't there.
	FetchBranch(ctx context.Context, userID, projectID int64, in FetchBranchInput) (*agent.RepoBranch, error)
	// FastForwardBranch moves a branch that isn't protected forward, from
	// the commit it must be at to a later one the canonical repo has,
	// telling no branch listener.
	FastForwardBranch(ctx context.Context, userID, projectID int64, in FastForwardInput) (*agent.RepoBranch, error)
	// CatchUpSandbox fast-forwards a task sandbox's checkout of its branch
	// to the canonical branch where it can, bringing the canonical branch
	// in as devpad/<branch> either way.
	CatchUpSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoCatchUp, error)
	// SetFork records fork, which the forge service has checked is a fork
	// of upstream the user can push to, as the project's fork, or none when
	// it's empty. It fails with ErrUpstreamChanged where the project's
	// upstream is no longer upstream.
	SetFork(ctx context.Context, userID, projectID int64, upstream, fork string) (*Project, error)
	// SetLandsThroughPullRequests makes the project a contribution
	// project, whose changes reach its upstream only as pull requests
	// (Project.MergesLocally), or an ordinary one again. Turning it on
	// drops the branches it merges into automatically, and needs an
	// upstream on a forge devpad works with. The settings listeners are
	// told.
	SetLandsThroughPullRequests(ctx context.Context, userID, projectID int64, on bool) (*Project, error)
	// MoveUpstream points the project at upstreamURL with fork as its fork,
	// provided its upstream is still from, as when a project whose upstream
	// is the user's fork moves to the fork's parent, which the forge
	// service has checked; then it starts a sync from the new upstream. It
	// forgets what was synced from the old one, as SetUpstream does, and
	// fails with ErrUpstreamChanged where the upstream isn't from.
	MoveUpstream(ctx context.Context, userID, projectID int64, from, upstreamURL, fork string) (*Project, error)
	// SyncBeforeTask syncs from the upstream before a task's branch is made
	// from a protected branch, so it starts from the upstream's tip. A sync
	// under a minute old does; otherwise it waits up to wait for one, and
	// fails with an UpstreamSyncError when the sync fails or is still
	// running then.
	SyncBeforeTask(ctx context.Context, userID, projectID int64, wait time.Duration) error
	Workspace(ctx context.Context, userID, projectID int64) (*workspace.Workspace, error)
	OpenWorkspace(ctx context.Context, userID, projectID int64) (ws *workspace.Workspace, created bool, err error)
	CheckoutWorkspaceBranch(ctx context.Context, userID, projectID int64, id, branch string, wait time.Duration) (*agent.GitJob, error)
	PublishWorkspaceBranch(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error)
	// ReplaceWorkspaceBranch is PublishWorkspaceBranch for a branch the
	// user rewrote, as by a rebase, which replaces the project's copy at
	// the user's request: only the commit they saw replaces the one they
	// agreed to replace.
	ReplaceWorkspaceBranch(ctx context.Context, userID, projectID int64, in ReplaceBranchInput) (*agent.RepoBranch, error)
	SyncWorkspaceBase(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error)
	// FetchWorkspaceBranches brings canonical branches' commits into the
	// project workspace, for git fetch through the devpad remote, which
	// moves devpad/<branch> itself.
	FetchWorkspaceBranches(ctx context.Context, userID, projectID int64, branches []string) error
	// SyncUpstream fetches the upstream and fast-forwards the protected
	// branches it can; UpstreamStatus reports how they stand without
	// fetching.
	SyncUpstream(ctx context.Context, userID, projectID int64) (*UpstreamStatus, error)
	UpstreamStatus(ctx context.Context, userID, projectID int64) (*UpstreamStatus, error)
	// SetUpstream points the project at another upstream, or at none when
	// the URL is empty.
	SetUpstream(ctx context.Context, userID, projectID int64, upstreamURL string) (*Project, error)
	// SyncUpstreamIfStale syncs when the last sync is stale, for git fetch
	// through the devpad remote, and returns a warning for git to show.
	SyncUpstreamIfStale(ctx context.Context, userID, projectID int64, wait time.Duration) string
	// UpstreamBranches lists the upstream's branches as last fetched, and
	// FetchWorkspaceUpstreamBranches brings their commits into the project
	// workspace, for git fetch through the origin remote, which moves
	// origin/<branch> itself.
	UpstreamBranches(ctx context.Context, userID, projectID int64) (*agent.RepoRefs, error)
	FetchWorkspaceUpstreamBranches(ctx context.Context, userID, projectID int64, branches []string) error
	WorkspaceBranchStatus(ctx context.Context, userID, projectID int64, branch string) (*WorkspaceBranchStatus, error)
	// WorkspaceSetup returns the latest setup run in the project workspace,
	// or nil; RunWorkspaceSetup runs the setup script there again.
	WorkspaceSetup(ctx context.Context, userID, projectID int64) (*Setup, error)
	RunWorkspaceSetup(ctx context.Context, userID, projectID int64) (*Setup, error)
	// AwaitSetup readies a sandbox for its agent: it waits for the
	// sandbox's services to be ready, starts its setup script if that has
	// yet to run, and waits for the run to finish. It returns the run, or
	// nil when none runs there, and an error wrapping ErrServicesNotReady
	// when a service is not ready.
	AwaitSetup(ctx context.Context, userID, projectID, workspaceID int64) (*Setup, error)
	// ProjectEnvironment returns how the project's environment stands, or
	// nil when it has none; BuildEnvironment builds it again.
	ProjectEnvironment(ctx context.Context, userID, projectID int64) (*Environment, error)
	BuildEnvironment(ctx context.Context, userID, projectID int64) (*Environment, error)
	// AwaitEnvironment waits for a build of the project's environment in
	// progress, then returns how it stands, or nil when it has none.
	AwaitEnvironment(ctx context.Context, userID, projectID int64) (*Environment, error)
	// RebuildWorkspace remakes the project workspace's container from the
	// image new workspaces get. Only /workspace survives.
	RebuildWorkspace(ctx context.Context, userID, projectID int64) (*workspace.Workspace, error)
	// DiscoverConversion lists what a standalone workspace holds that could
	// become a project.
	DiscoverConversion(ctx context.Context, userID, workspaceID int64) (*agent.RepoDiscovery, error)
	ConvertWorkspace(ctx context.Context, userID, workspaceID int64, in ConvertInput) (*ConvertResult, error)
	// ConversionNotice returns what converting a workspace into the project
	// did, until dismissed; nil when there is nothing to show.
	ConversionNotice(ctx context.Context, userID, projectID int64) (*Conversion, error)
	DismissConversionNotice(ctx context.Context, userID, projectID int64) error
	// ConvertedInPlace reports whether the workspace became the project's
	// workspace by being converted in place, and so held the upstream URL
	// before devpad did.
	ConvertedInPlace(ctx context.Context, userID, projectID, workspaceID int64) (bool, error)
	// Reconcile finishes conversions devpad stopped part way through.
	Reconcile(ctx context.Context) error
	// AddBranchListener adds one of those told each time a branch of a
	// project's canonical repo moves.
	AddBranchListener(l BranchListener)
	// AddSettingsListener adds one of those told each time the user changes
	// a project's branches or pipeline setting.
	AddSettingsListener(l SettingsListener)
	// ListPipelineProjects lists every project that ticks a branch to run
	// pipelines, whoever's it is, for devpad to catch up on as it starts.
	// It is never for a request.
	ListPipelineProjects(ctx context.Context) ([]*Project, error)
	// SetUpstreamHook registers who is told when a project's upstream
	// changes.
	SetUpstreamHook(h UpstreamHook)
	// AddBranchGuard adds one of those asked before a branch is deleted.
	AddBranchGuard(g BranchGuard)
	// AddDeleteHook adds one of those told before a project is deleted.
	AddDeleteHook(h DeleteHook)
	// SetSidecarServices registers the services of the project's
	// workspaces, which a sandbox waits for before its setup script.
	SetSidecarServices(svc SidecarServices)
	// The project is told each time a workspace starts, to start a setup
	// run left pending in its project workspace.
	workspace.StartHook
}

// SidecarServices is what a project needs of its workspaces' services.
type SidecarServices interface {
	// AdoptWorkspaceServices makes the services a workspace has its
	// project's, so that a workspace converted into a project's workspace
	// gives the project's sandboxes the services it already uses. It is
	// idempotent.
	AdoptWorkspaceServices(ctx context.Context, workspaceID, projectID int64) error
	// PullImages pulls the images of the project's services that are not
	// local yet.
	PullImages(ctx context.Context, projectID int64) error
	// AwaitReady waits until each running service of a workspace is ready.
	AwaitReady(ctx context.Context, workspaceID int64) error
}

// MoveCause is what moved a branch of a project's canonical repo.
type MoveCause string

const (
	// MovePublished is the project workspace publishing an unprotected
	// branch, by the Publish button or git push devpad.
	MovePublished MoveCause = "published"
	// MoveFastForwarded is a sync from the upstream fast-forwarding a
	// protected branch.
	MoveFastForwarded MoveCause = "fast_forwarded"
	// MoveMerged is a merge request merging into a protected branch.
	MoveMerged MoveCause = "merged"
)

// BranchMove is a branch of a project's canonical repo moving to a new
// commit.
type BranchMove struct {
	UserID    int64
	ProjectID int64
	Branch    string
	// SHA is the commit the branch now points at.
	SHA   string
	Cause MoveCause
	// Source is the branch merged into Branch, for MoveMerged.
	Source string
}

// BranchListener is told each time devpad moves a branch of a project's
// canonical repo: a publish from the project workspace, a fast-forward from
// the upstream, or a merge. These are the only ways a protected branch
// moves. A sandbox publishing its task's branch is not told: the task
// reports its round, and its merge request follows.
//
// Listeners are told in the order they were added, on the goroutine that
// moved the branch, once the project's own locks are released. A
// branch's publishes are told one at a time, in order. A merge is told
// before Merge returns, while its caller, the merge request service, holds
// that merge request's lock, so a listener only takes note of a move, and
// hands any work that could wait on another merge request to a goroutine
// of its own.
type BranchListener interface {
	BranchMoved(ctx context.Context, m BranchMove)
}

// SettingsListener is told each time the user changes which of a project's
// branches it protects, merges into automatically or runs pipelines on
// (SetBranches), or its pipeline setting (SetPipelineConfig), with the
// project as it was and as it now is, once the change is recorded and the
// project's locks are released. A listener only takes note, as a
// BranchListener does.
type SettingsListener interface {
	ProjectSettingsChanged(ctx context.Context, before, after *Project)
}

// UpstreamHook is told each time a project's upstream URL changes, so the
// project workspace's remotes can follow it.
type UpstreamHook interface {
	UpstreamChanged(projectID int64)
}

// BranchGuard is asked before a branch is deleted. It refuses a branch
// something still needs, such as an open merge request from it, and
// otherwise runs del while holding off whatever could start needing the
// branch, so its answer still holds when the branch is gone.
type BranchGuard interface {
	GuardDeleteBranch(ctx context.Context, userID, projectID int64, branch string, del func() error) error
}

// DeleteHook is told when a project is being deleted, before its
// workspaces and its repo go, so that it can stop what it runs for the
// project, such as its pipelines, and start nothing more for it. It returns
// once that has stopped, or it gave up waiting. It is told again once the
// deletion has ended, whether the project went or the deletion failed and
// the project stays.
type DeleteHook interface {
	ProjectDeleting(ctx context.Context, projectID int64)
	ProjectDeleteEnded(projectID int64)
}

// KeyRotator replaces a user's devpad SSH key, returning the new public key.
// Converting a workspace in place rotates the key the workspace held.
type KeyRotator interface {
	GenerateSSHKey(ctx context.Context, userID int64) (publicKey string, err error)
}

// Workspaces is the workspace service surface projects need to run sandboxes
// and the project workspace.
type Workspaces interface {
	workspace.AccessService
	workspace.SandboxService
	workspace.ProjectWorkspaceService
	workspace.ConversionService
	Delete(ctx context.Context, userID, workspaceID int64) error
	StartCommand(ctx context.Context, userID, workspaceID int64, source agent.CommandSource, command, cwd string) (*agent.ManagedCommand, error)
	ReadCommandOutput(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error)
	StopCommand(ctx context.Context, userID, workspaceID int64, commandID string) (*agent.ManagedCommand, error)
}

type service struct {
	repo       Repository
	container  container.Manager
	workspaces Workspaces
	users      auth.UserRepository
	cipher     *encrypt.Cipher
	keys       KeyRotator
	agentPort  int
	// convertTimeout bounds converting a workspace into a project.
	convertTimeout time.Duration
	// setupTimeout bounds a setup run; setupPoll paces reads of its output.
	setupTimeout time.Duration
	setupPoll    time.Duration
	// buildTimeout bounds a build of a project's environment.
	buildTimeout time.Duration

	// pending holds, per project, the branches of sandboxes being created or
	// started, so concurrent requests cannot overshoot MaxSandboxes while
	// Docker work is in flight.
	mu      sync.Mutex
	pending map[int64]map[string]bool
	// publishing holds, per project, the branches being published from the
	// project workspace, which no sandbox may claim meanwhile.
	publishing map[int64]map[string]bool
	// deleting holds the projects being deleted, which take no new
	// sandboxes, publishes or project workspace.
	deleting map[int64]bool
	// converting holds the projects being made from a workspace, which
	// cannot be deleted until the conversion settles.
	converting map[int64]bool
	// workspaceLocks serialize opening each project's workspace.
	workspaceLocks map[int64]*sync.Mutex
	// setupWatches holds the setup runs being followed, each closed once
	// it is no longer.
	setupWatches map[setupWatch]chan struct{}
	// builds holds, per project, the environment build running in this
	// process. buildMu orders starting builds, so the recorded build is
	// always the one that runs.
	builds            map[int64]*environmentBuild
	buildMu           sync.Mutex
	branchListeners   []BranchListener
	settingsListeners []SettingsListener
	upstreamHook      UpstreamHook
	branchGuards      []BranchGuard
	deleteHooks       []DeleteHook
	sidecars          SidecarServices
	// preparations holds the sandboxes being readied for their agent:
	// waiting for their services, then starting their setup script.
	preparations map[int64]*preparation
	// branchLocks serialize changes to each project's branches, which may
	// move its canonical repo's HEAD, and syncs from the upstream.
	branchLocks map[int64]*sync.Mutex
	// upstreamSyncs holds each project's running or last sync from the
	// upstream.
	upstreamSyncs map[int64]*upstreamSync
	// background tracks conversions being finished and setup runs being
	// followed in the background.
	background sync.WaitGroup
}

// NewService creates a new project Service.
func NewService(repo Repository, cm container.Manager, workspaces Workspaces, users auth.UserRepository, cipher *encrypt.Cipher, keys KeyRotator) Service {
	return &service{
		repo:       repo,
		container:  cm,
		workspaces: workspaces,
		users:      users,
		cipher:     cipher,
		keys:       keys,
		agentPort:  agent.DefaultPort,

		convertTimeout: workspaceOpenTimeout,
		setupTimeout:   defaultSetupTimeout,
		setupPoll:      defaultSetupPoll,
		buildTimeout:   defaultBuildTimeout,
		pending:        make(map[int64]map[string]bool),

		publishing:     make(map[int64]map[string]bool),
		deleting:       make(map[int64]bool),
		converting:     make(map[int64]bool),
		workspaceLocks: make(map[int64]*sync.Mutex),
		branchLocks:    make(map[int64]*sync.Mutex),
		upstreamSyncs:  make(map[int64]*upstreamSync),
		setupWatches:   make(map[setupWatch]chan struct{}),
		preparations:   make(map[int64]*preparation),
		builds:         make(map[int64]*environmentBuild),
	}
}

func (s *service) AddBranchListener(l BranchListener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.branchListeners = append(s.branchListeners, l)
}

func (s *service) AddSettingsListener(l SettingsListener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsListeners = append(s.settingsListeners, l)
}

// branchMoved tells the branch listeners a branch moved. The caller holds
// none of the project's locks.
func (s *service) branchMoved(ctx context.Context, m BranchMove) {
	s.mu.Lock()
	listeners := slices.Clone(s.branchListeners)
	s.mu.Unlock()
	for _, l := range listeners {
		l.BranchMoved(ctx, m)
	}
}

// settingsChanged tells the settings listeners the user changed a
// project's settings. The caller holds none of the project's locks.
func (s *service) settingsChanged(ctx context.Context, before, after *Project) {
	s.mu.Lock()
	listeners := slices.Clone(s.settingsListeners)
	s.mu.Unlock()
	for _, l := range listeners {
		l.ProjectSettingsChanged(ctx, before, after)
	}
}

func (s *service) SetUpstreamHook(h UpstreamHook) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.upstreamHook = h
}

func (s *service) SetSidecarServices(svc SidecarServices) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sidecars = svc
}

// sidecarServices returns the registered SidecarServices, or nil.
func (s *service) sidecarServices() SidecarServices {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sidecars
}

func (s *service) AddBranchGuard(g BranchGuard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.branchGuards = append(s.branchGuards, g)
}

func (s *service) AddDeleteHook(h DeleteHook) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteHooks = append(s.deleteHooks, h)
}

var branchNamePattern = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// validBranchName is a conservative pre-check; the agent runs git's own
// check-ref-format before using any name.
// ValidBranchName reports whether name is a branch name devpad accepts.
func ValidBranchName(name string) bool {
	return validBranchName(name)
}

func validBranchName(name string) bool {
	return branchNamePattern.MatchString(name) &&
		!strings.HasPrefix(name, "-") && !strings.HasPrefix(name, "/") &&
		!strings.HasSuffix(name, "/") && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, ".lock") &&
		!strings.Contains(name, "..") && !strings.Contains(name, "//")
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

func normalizeMaxSandboxes(n int) (int, error) {
	if n == 0 {
		return DefaultMaxSandboxes, nil
	}
	if n < 1 || n > MaxSandboxesLimit {
		return 0, invalid("maxSandboxes must be between 1 and %d", MaxSandboxesLimit)
	}
	return n, nil
}

func (s *service) Create(ctx context.Context, userID int64, in CreateInput) (*Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, invalid("name is required")
	}
	branch := strings.TrimSpace(in.DefaultBranch)
	if branch == "" {
		branch = DefaultBranch
	}
	if !validBranchName(branch) {
		return nil, invalid("defaultBranch is not a valid branch name")
	}
	upstream, err := upstreamURL(in.UpstreamURL)
	if err != nil {
		return nil, err
	}
	maxSandboxes, err := normalizeMaxSandboxes(in.MaxSandboxes)
	if err != nil {
		return nil, err
	}
	if err := validateEnvironment(in.Environment); err != nil {
		return nil, err
	}
	token, err := randomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generating repo agent token: %w", err)
	}

	p := &Project{
		UserID:         userID,
		Name:           name,
		Description:    in.Description,
		DefaultBranch:  branch,
		UpstreamURL:    upstream,
		SetupScript:    in.SetupScript,
		Environment:    in.Environment,
		MaxSandboxes:   maxSandboxes,
		AutoReview:     in.AutoReview,
		Status:         StatusCreating,
		RepoAgentToken: token,
	}
	// Insert first so Docker resource names can use the stable project ID.
	if err := s.repo.Create(ctx, p); err != nil {
		return nil, fmt.Errorf("creating project: %w", err)
	}
	if err := s.provisionRepoContainer(ctx, p); err != nil {
		_ = s.repo.Delete(ctx, p.ID)
		return nil, err
	}

	// From here on the Docker resources exist, so failures are recorded on
	// the project instead of rolled back; the user can inspect and delete it.
	p.Status, p.Error = StatusReady, ""
	if err := s.initRepo(ctx, p, false); err != nil {
		log.Printf("project %d: repo init failed: %v", p.ID, err)
		p.Status, p.Error = StatusError, err.Error()
	}
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, fmt.Errorf("updating project: %w", err)
	}
	if p.Status == StatusReady {
		s.ensureEnvironment(ctx, p)
	}
	return p, nil
}

// initRepo sets up the canonical repo, cloned from the upstream if there is
// one. With empty set it clones nothing and makes no commit, so a converted
// workspace's branches can be imported into it.
func (s *service) initRepo(ctx context.Context, p *Project, empty bool) error {
	if _, err := s.waitForRepoAgent(ctx, p); err != nil {
		return err
	}
	// The image's agent can predate this server's; repoAgent replaces it.
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return err
	}
	// Only the repo container gets the user's SSH key, and only when it has
	// to clone a private upstream. It never runs project code.
	if p.UpstreamURL != "" {
		if err := s.writeUpstreamKeys(ctx, c, p); err != nil {
			return err
		}
	}
	if empty {
		_, err = c.RepoInitEmpty(ctx, p.DefaultBranch, p.UpstreamURL)
	} else {
		_, err = c.RepoInit(ctx, p.DefaultBranch, p.UpstreamURL)
	}
	if err != nil {
		return fmt.Errorf("initializing repo: %w", err)
	}
	return nil
}

func (s *service) List(ctx context.Context, userID int64) ([]*Project, error) {
	projects, err := s.repo.ListByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	return projects, nil
}

func (s *service) Get(ctx context.Context, userID, projectID int64) (*Project, error) {
	p, err := s.repo.GetByID(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("getting project: %w", err)
	}
	if p == nil {
		return nil, ErrNotFound
	}
	if p.UserID != userID {
		return nil, ErrForbidden
	}
	// A converted project left "creating" by a failed step is finished in
	// the background; the caller sees it ready on a later read.
	if p.Status == StatusCreating {
		s.healConversion(ctx, p)
	}
	return p, nil
}

func (s *service) getReady(ctx context.Context, userID, projectID int64) (*Project, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if p.Status != StatusReady {
		return nil, ErrNotReady
	}
	return p, nil
}

func (s *service) Update(ctx context.Context, userID, projectID int64, in UpdateInput) (*Project, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, invalid("name is required")
	}
	maxSandboxes, err := normalizeMaxSandboxes(in.MaxSandboxes)
	if err != nil {
		return nil, err
	}
	if err := validateEnvironment(in.Environment); err != nil {
		return nil, err
	}
	environmentChanged := in.Environment != p.Environment
	p.Name = name
	p.Description = in.Description
	p.SetupScript = in.SetupScript
	p.Environment = in.Environment
	p.MaxSandboxes = maxSandboxes
	p.AutoReview = in.AutoReview
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, fmt.Errorf("updating project: %w", err)
	}
	if environmentChanged {
		s.ensureEnvironment(ctx, p)
	}
	return p, nil
}

// SetBranches changes the project's default branch and the other branches
// it protects; every one must exist in the canonical repo. A branch only
// becomes protected while no sandbox owns it and nothing is publishing it,
// and from then on no sandbox can claim it and the project workspace cannot
// publish it. Open merge requests keep their targets; one whose target is no
// longer protected cannot be merged. A branch that stops being protected
// stops being merged into automatically and running the pipeline. The
// settings listeners are told once the branch lock is released.
func (s *service) SetBranches(ctx context.Context, userID, projectID int64, in BranchesInput) (*Project, error) {
	before, after, err := s.setBranches(ctx, userID, projectID, in)
	if err != nil {
		return nil, err
	}
	s.settingsChanged(ctx, before, after)
	return after, nil
}

// setBranches does SetBranches' work under the project's branch lock,
// returning the project as it was and as it now is.
func (s *service) setBranches(ctx context.Context, userID, projectID int64, in BranchesInput) (before, after *Project, err error) {
	unlock := s.lockBranches(projectID)
	defer unlock()
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, nil, err
	}
	defaultBranch := strings.TrimSpace(in.DefaultBranch)
	if defaultBranch == "" {
		defaultBranch = p.DefaultBranch
	}
	if !validBranchName(defaultBranch) {
		return nil, nil, invalid("defaultBranch is not a valid branch name")
	}
	protected := []string{}
	seen := map[string]bool{defaultBranch: true}
	for _, b := range in.ProtectedBranches {
		b = strings.TrimSpace(b)
		if b == "" || seen[b] {
			continue
		}
		if !validBranchName(b) {
			return nil, nil, invalid("%q is not a valid branch name", b)
		}
		seen[b] = true
		protected = append(protected, b)
	}
	if len(protected) > MaxProtectedBranches {
		return nil, nil, invalid("a project can protect at most %d branches besides its default branch", MaxProtectedBranches)
	}

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	refs, err := c.RepoRefs(ctx)
	if err != nil {
		return nil, nil, err
	}
	exists := make(map[string]bool, len(refs.Branches))
	for _, ref := range refs.Branches {
		exists[ref.Name] = true
	}
	next := &Project{DefaultBranch: defaultBranch, ProtectedBranches: protected}
	for _, b := range next.Protected() {
		if !exists[b] {
			return nil, nil, invalid("branch %q does not exist in the project", b)
		}
	}
	if next.AutoMergeBranches, err = protectedSubset(p.AutoMergeBranches, next, in.AutoMergeBranches, "merge requests cannot merge into it automatically"); err != nil {
		return nil, nil, err
	}
	if !p.MergesLocally() && len(next.AutoMergeBranches) > 0 {
		if in.AutoMergeBranches != nil {
			return nil, nil, fmt.Errorf("%w, so no merge request merges into %s automatically", ErrNoLocalMerges, next.AutoMergeBranches[0])
		}
		next.AutoMergeBranches = []string{}
	}
	if next.PipelineBranches, err = protectedSubset(p.PipelineBranches, next, in.PipelineBranches, "it cannot run the pipeline"); err != nil {
		return nil, nil, err
	}

	// HEAD moves first: until the new branches are recorded, the repo
	// refuses imports into the new default branch as well as the old.
	moveHead := defaultBranch != p.DefaultBranch
	if moveHead {
		if err := c.RepoSetHead(ctx, defaultBranch); err != nil {
			return nil, nil, fmt.Errorf("setting the repo's default branch: %w", err)
		}
	}
	if err := s.protectBranches(ctx, p, next); err != nil {
		if moveHead {
			if headErr := c.RepoSetHead(context.WithoutCancel(ctx), p.DefaultBranch); headErr != nil {
				log.Printf("project %d: restoring the repo's default branch: %v", p.ID, headErr)
			}
		}
		return nil, nil, err
	}
	was := *p
	p.DefaultBranch, p.ProtectedBranches = next.DefaultBranch, next.ProtectedBranches
	p.AutoMergeBranches, p.PipelineBranches = next.AutoMergeBranches, next.PipelineBranches
	return &was, p, nil
}

// protectedSubset works out a list of next's protected branches, such as
// those merge requests merge into automatically: those asked for, each of
// which must be protected in next, or when none are asked for, those of
// current that still are. refusal says why an unprotected branch can't be
// on the list.
func protectedSubset(current []string, next *Project, asked *[]string, refusal string) ([]string, error) {
	if asked == nil {
		kept := []string{}
		for _, b := range current {
			if next.IsProtected(b) {
				kept = append(kept, b)
			}
		}
		return kept, nil
	}
	out := []string{}
	for _, b := range *asked {
		b = strings.TrimSpace(b)
		if b == "" || slices.Contains(out, b) {
			continue
		}
		if !next.IsProtected(b) {
			return nil, invalid("%q is not protected, so %s", b, refusal)
		}
		out = append(out, b)
	}
	return out, nil
}

// DeleteBranch deletes a branch of the canonical repo, refusing a protected
// branch, one a sandbox owns or is being created for, one being published,
// and one the branch guards refuse, such as an open merge request's source
// or a task's base. It holds the branch as a publish does, so nothing claims
// or publishes it meanwhile, and the branch lock, so it cannot become
// protected. A branch that moved from sha since the user looked at it is
// kept. Only the user deletes branches: git push devpad refuses to, and
// agents have no way to.
func (s *service) DeleteBranch(ctx context.Context, userID, projectID int64, branch, sha string) (*agent.RepoBranch, error) {
	unlock := s.lockBranches(projectID)
	defer unlock()
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	if !IsCommitHash(sha) {
		return nil, invalid("sha must be the full commit hash the branch is deleted at")
	}
	if p.IsProtected(branch) {
		return nil, ErrDeleteProtected
	}
	if err := s.reservePublish(ctx, p, branch); err != nil {
		return nil, err
	}
	defer s.releasePublish(p.ID, branch)

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	var result *agent.RepoBranch
	del := func() error {
		var err error
		result, err = c.RepoDeleteBranch(ctx, branch, sha)
		return err
	}
	// Each guard deletes the branch through the next, so all of them hold
	// off what they guard until it is gone.
	s.mu.Lock()
	guards := slices.Clone(s.branchGuards)
	s.mu.Unlock()
	for _, g := range slices.Backward(guards) {
		next := del
		del = func() error { return g.GuardDeleteBranch(ctx, userID, p.ID, branch, next) }
	}
	if err := del(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *service) lockBranches(projectID int64) func() {
	s.mu.Lock()
	l, ok := s.branchLocks[projectID]
	if !ok {
		l = &sync.Mutex{}
		s.branchLocks[projectID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// protectBranches records next's branches as p's, refusing a newly
// protected branch that a sandbox owns, or that a sandbox is being created
// for or the project workspace is publishing. It holds s.mu, as
// reserveSandbox and reservePublish do, so neither can claim a branch while
// it becomes protected.
func (s *service) protectBranches(ctx context.Context, p *Project, next *Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleting[p.ID] {
		return ErrDeleting
	}
	existing, err := s.workspaces.ListByProject(ctx, p.UserID, p.ID)
	if err != nil {
		return err
	}
	for _, b := range next.Protected() {
		if p.IsProtected(b) {
			continue
		}
		if s.publishing[p.ID][b] {
			return fmt.Errorf("%w: %s", ErrBranchPublishing, b)
		}
		if s.pending[p.ID][b] {
			return fmt.Errorf("%w: %s", ErrBranchInUse, b)
		}
		for _, ws := range existing {
			if ws.IsSandbox() && ws.Branch == b {
				return fmt.Errorf("%w: %s; finish its task or delete the sandbox first", ErrBranchInUse, b)
			}
		}
	}
	return s.repo.SetBranches(ctx, p.ID, Branches{
		Default: next.DefaultBranch, Protected: next.ProtectedBranches, AutoMerge: next.AutoMergeBranches, Pipelines: next.PipelineBranches,
	})
}

// SetPipelineConfig records the project's pipeline setting, then tells the
// settings listeners.
func (s *service) SetPipelineConfig(ctx context.Context, userID, projectID int64, config string) (*Project, error) {
	before, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.SetPipelineConfig(ctx, before.ID, config); err != nil {
		return nil, err
	}
	after, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	s.settingsChanged(ctx, before, after)
	return after, nil
}

func (s *service) ListPipelineProjects(ctx context.Context) ([]*Project, error) {
	return s.repo.ListWithPipelineBranches(ctx)
}

// Delete tells its delete hooks, then removes every sandbox and the project
// workspace through the workspace lifecycle, then the repo container and the
// project. Published branches are lost with the repo. Sandbox creations and
// publishes in flight make it fail; once it starts, new ones are refused,
// and it waits for an open of the project workspace to finish, so the list
// of workspaces it removes is final before the repo goes.
func (s *service) Delete(ctx context.Context, userID, projectID int64) error {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return err
	}
	if err := s.beginDelete(p.ID); err != nil {
		return err
	}
	defer s.endDelete(p.ID)
	unlock := s.lockWorkspace(p.ID)
	defer unlock()
	// Re-read under the lock: an open or conversion that held it may have
	// changed the project, such as recording its repo container.
	if p, err = s.Get(ctx, userID, projectID); err != nil {
		return err
	}
	s.mu.Lock()
	hooks := append([]DeleteHook(nil), s.deleteHooks...)
	s.mu.Unlock()
	for _, h := range hooks {
		h.ProjectDeleting(ctx, p.ID)
	}
	defer func() {
		for _, h := range hooks {
			h.ProjectDeleteEnded(p.ID)
		}
	}()

	sandboxes, err := s.workspaces.ListByProject(ctx, userID, p.ID)
	if err != nil {
		return err
	}
	for _, ws := range sandboxes {
		if err := s.workspaces.Delete(ctx, userID, ws.ID); err != nil {
			return fmt.Errorf("deleting sandbox %d: %w", ws.ID, err)
		}
	}
	if err := s.removeRepoContainer(ctx, p); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, p.ID); err != nil {
		return fmt.Errorf("deleting project: %w", err)
	}
	// With its workspaces gone, nothing uses the project's images.
	select {
	case <-s.cancelBuild(p.ID):
	case <-time.After(buildCleanupTimeout):
		log.Printf("project %d: its environment build did not stop", p.ID)
	}
	s.pruneImages(ctx, p.ID)
	return nil
}

// beginDelete marks a project as being deleted, unless sandboxes are being
// created or branches published, which would add to what Delete removes.
func (s *service) beginDelete(projectID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleting[projectID] {
		return ErrDeleting
	}
	if s.converting[projectID] {
		return fmt.Errorf("%w: wait for the workspace conversion to finish", ErrBusy)
	}
	if len(s.pending[projectID]) > 0 || len(s.publishing[projectID]) > 0 {
		return fmt.Errorf("%w: wait for sandboxes being created and branches being published", ErrBusy)
	}
	s.deleting[projectID] = true
	return nil
}

func (s *service) endDelete(projectID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.deleting, projectID)
}

func (s *service) Branches(ctx context.Context, userID, projectID int64) (*agent.RepoRefs, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoRefs(ctx)
}

func (s *service) ListSandboxes(ctx context.Context, userID, projectID int64) ([]*workspace.Workspace, error) {
	if _, err := s.Get(ctx, userID, projectID); err != nil {
		return nil, err
	}
	all, err := s.workspaces.ListByProject(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	sandboxes := make([]*workspace.Workspace, 0, len(all))
	for _, ws := range all {
		if ws.IsSandbox() {
			sandboxes = append(sandboxes, ws)
		}
	}
	return sandboxes, nil
}

// CreateSandbox starts a sandbox that owns one branch of the project, never
// a protected one. A branch that already exists in the canonical repo is
// resumed; otherwise it starts from the default branch. The setup script,
// if any, starts once the repo is seeded and the sandbox's services are
// ready; AwaitSetup waits for both.
func (s *service) CreateSandbox(ctx context.Context, userID, projectID int64, in SandboxInput) (*workspace.Workspace, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}

	kind := workspace.Kind(in.Kind)
	if kind == "" {
		kind = workspace.KindTask
	}
	if kind == workspace.KindInteractive || !kind.Valid() {
		return nil, invalid("kind must be %q or %q", workspace.KindTask, workspace.KindReview)
	}
	branch := strings.TrimSpace(in.Branch)
	if branch == "" {
		suffix, err := randomHex(3)
		if err != nil {
			return nil, err
		}
		branch = "sandbox-" + suffix
	}
	if !validBranchName(branch) {
		return nil, invalid("branch is not a valid branch name")
	}
	if p.IsProtected(branch) {
		return nil, ErrProtectedBranch
	}

	if err := s.reserveSandbox(ctx, p, branch, false); err != nil {
		return nil, err
	}
	defer s.releaseSandbox(p.ID, branch)

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	refs, err := c.RepoRefs(ctx)
	if err != nil {
		return nil, err
	}
	exists := make(map[string]bool, len(refs.Branches))
	for _, ref := range refs.Branches {
		exists[ref.Name] = true
	}
	base := p.DefaultBranch
	switch {
	case exists[branch]:
		base = branch
	case in.Base != "":
		if !validBranchName(in.Base) || !exists[in.Base] {
			return nil, invalid("base branch %q does not exist", in.Base)
		}
		base = in.Base
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = p.Name + ": " + branch
	}
	ws, err := s.workspaces.CreateSandbox(ctx, userID, workspace.SandboxSpec{
		ProjectID: p.ID,
		Kind:      kind,
		Branch:    branch,
		Name:      name,
		Image:     imageFor(p),
	})
	if err != nil {
		if database.IsUniqueViolation(err) {
			return nil, ErrBranchInUse
		}
		return nil, err
	}

	if err := s.seedSandbox(ctx, c, userID, ws.ID, base); err != nil {
		if delErr := s.workspaces.Delete(ctx, userID, ws.ID); delErr != nil {
			log.Printf("project %d: removing unseeded sandbox %d: %v", p.ID, ws.ID, delErr)
		}
		return nil, fmt.Errorf("seeding sandbox: %w", err)
	}

	// The setup script waits for the sandbox's services, which can take
	// minutes, so it starts in the background rather than under the locks
	// the caller may hold while the sandbox is made.
	if err := s.queueSetup(ctx, p, ws); err != nil {
		log.Printf("project %d: queueing the setup script in sandbox %d: %v", p.ID, ws.ID, err)
	}
	s.prepare(userID, ws.ID)
	return ws, nil
}

// seedSandbox streams a bundle of base from the repo container straight into
// the sandbox; devpad never buffers it.
func (s *service) seedSandbox(ctx context.Context, repo *agent.Client, userID, workspaceID int64, base string) error {
	bundle, err := repo.RepoBundle(ctx, base)
	if err != nil {
		return err
	}
	defer bundle.Close()
	_, err = s.workspaces.SeedSandboxRepo(ctx, userID, workspaceID, base, bundle)
	return err
}

// reserveSandbox checks the sandbox limit and branch ownership for a sandbox
// about to be created, or restarted when starting is set. The limit counts
// sandboxes that are not stopped plus creations and starts still in flight;
// stopped sandboxes keep their branch but use no CPU or memory.
func (s *service) reserveSandbox(ctx context.Context, p *Project, branch string, starting bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	existing, err := s.workspaces.ListByProject(ctx, p.UserID, p.ID)
	if err != nil {
		return err
	}
	if s.deleting[p.ID] {
		return ErrDeleting
	}
	// SetBranches protects a branch under the same lock, so read the
	// project's branches again: they may have changed since p was read.
	if !starting {
		if err := s.checkUnprotected(ctx, p.ID, branch, ErrProtectedBranch); err != nil {
			return err
		}
	}
	pending := s.pending[p.ID]
	if pending[branch] {
		return ErrBranchInUse
	}
	if s.publishing[p.ID][branch] {
		return ErrBranchPublishing
	}
	active := 0
	for _, ws := range existing {
		// The project workspace owns no branch and has no limit.
		if !ws.IsSandbox() {
			continue
		}
		if !starting && ws.Branch == branch {
			return ErrBranchInUse
		}
		// A sandbox whose creation or start is in flight is counted once,
		// through pending, even after its row appears.
		if ws.Status != workspace.StatusStopped && !pending[ws.Branch] {
			active++
		}
	}
	if active+len(pending) >= p.MaxSandboxes {
		return ErrSandboxLimit
	}
	if pending == nil {
		pending = make(map[string]bool)
		s.pending[p.ID] = pending
	}
	pending[branch] = true
	return nil
}

// checkUnprotected returns refusal when branch is protected now. The caller
// holds s.mu.
func (s *service) checkUnprotected(ctx context.Context, projectID int64, branch string, refusal error) error {
	current, err := s.repo.GetByID(ctx, projectID)
	if err != nil {
		return err
	}
	if current == nil {
		return ErrNotFound
	}
	if current.IsProtected(branch) {
		return refusal
	}
	return nil
}

func (s *service) releaseSandbox(projectID int64, branch string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending[projectID], branch)
	if len(s.pending[projectID]) == 0 {
		delete(s.pending, projectID)
	}
}

// StartSandbox restarts a stopped sandbox, counting it against the project's
// sandbox limit.
func (s *service) StartSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*workspace.Workspace, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	ws, err := s.getSandbox(ctx, userID, p, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Status != workspace.StatusStopped {
		return ws, nil
	}
	if err := s.reserveSandbox(ctx, p, ws.Branch, true); err != nil {
		return nil, err
	}
	defer s.releaseSandbox(p.ID, ws.Branch)
	return s.workspaces.StartSandbox(ctx, userID, ws.ID)
}

// getSandbox loads a workspace and checks that it is a sandbox of p.
func (s *service) getSandbox(ctx context.Context, userID int64, p *Project, workspaceID int64) (*workspace.Workspace, error) {
	ws, err := s.workspaces.Get(ctx, userID, workspaceID)
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) || errors.Is(err, workspace.ErrForbidden) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if ws.ProjectID != p.ID || !ws.IsSandbox() {
		return nil, ErrNotFound
	}
	return ws, nil
}

// SyncSandboxBase refreshes a sandbox's devpad/<default branch> from the
// canonical repo, so its agent can merge in work that has landed since.
func (s *service) SyncSandboxBase(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	ws, err := s.getSandbox(ctx, userID, p, workspaceID)
	if err != nil {
		return nil, err
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	bundle, err := c.RepoBundle(ctx, p.DefaultBranch)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	return s.workspaces.FetchSandboxBase(ctx, userID, ws.ID, p.DefaultBranch, bundle)
}

// PublishSandbox copies the sandbox's branch into the canonical repo. Devpad
// pulls a bundle of the branch it recorded for the sandbox and imports only
// that branch, so a sandbox cannot write any other ref.
func (s *service) PublishSandbox(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error) {
	return s.publishSandbox(ctx, userID, projectID, workspaceID, sandboxPublish{})
}

func (s *service) PublishSandboxFastForward(ctx context.Context, userID, projectID, workspaceID int64) (*agent.RepoBranch, error) {
	return s.publishSandbox(ctx, userID, projectID, workspaceID, sandboxPublish{fastForward: true})
}

func (s *service) PublishSandboxOver(ctx context.Context, userID, projectID, workspaceID int64, lease string) (*agent.RepoBranch, error) {
	if !IsCommitHash(lease) {
		return nil, invalid("lease must be a full commit hash")
	}
	return s.publishSandbox(ctx, userID, projectID, workspaceID, sandboxPublish{lease: lease})
}

// sandboxPublish is how a sandbox's publish may move the canonical branch:
// only forward where fastForward is set, only from lease where it isn't
// empty, and any way otherwise.
type sandboxPublish struct {
	fastForward bool
	lease       string
}

// publishSandbox copies the sandbox's branch into the canonical repo, as
// how lets it.
func (s *service) publishSandbox(ctx context.Context, userID, projectID, workspaceID int64, how sandboxPublish) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	ws, err := s.getSandbox(ctx, userID, p, workspaceID)
	if err != nil {
		return nil, err
	}
	if ws.Kind != workspace.KindTask {
		return nil, invalid("only task sandboxes publish their branch")
	}
	if ws.Branch == "" || p.IsProtected(ws.Branch) {
		return nil, ErrProtectedBranch
	}

	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	branch, bundle, err := s.workspaces.BundleSandboxBranch(ctx, userID, ws.ID)
	if err != nil {
		return nil, err
	}
	defer bundle.Close()
	if branch != ws.Branch {
		return nil, fmt.Errorf("sandbox branch changed from %q to %q", ws.Branch, branch)
	}
	switch {
	case how.fastForward:
		return c.RepoImportFastForward(ctx, ws.Branch, bundle)
	case how.lease != "":
		return c.RepoImportLease(ctx, ws.Branch, how.lease, "", bundle)
	}
	return c.RepoImport(ctx, ws.Branch, bundle)
}

// Compare reports how far head has diverged from base in the canonical repo.
// Each is a branch name or a full commit hash; base defaults to the default
// branch.
func (s *service) Compare(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoComparison, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if base == "" {
		base = p.DefaultBranch
	}
	if !validRev(base) || !validRev(head) {
		return nil, invalid("base and head must be branch names or commit hashes")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoCompare(ctx, base, head)
}

// Diff lists the files head changed since it diverged from base, the default
// branch unless given. Both are branch names or full commit hashes.
func (s *service) Diff(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoDiff, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if base == "" {
		base = p.DefaultBranch
	}
	if !validRev(base) || !validRev(head) {
		return nil, invalid("base and head must be branch names or commit hashes")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoDiff(ctx, base, head)
}

// Log lists the commits head has that base lacks in the canonical repo. Both
// are branch names or full commit hashes.
func (s *service) Log(ctx context.Context, userID, projectID int64, base, head string) (*agent.RepoLog, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validRev(base) || !validRev(head) {
		return nil, invalid("base and head must be branch names or commit hashes")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoLog(ctx, base, head)
}

// FileAt returns a file's contents at a branch or commit of the canonical repo.
func (s *service) FileAt(ctx context.Context, userID, projectID int64, rev, path string) ([]byte, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validRev(rev) || path == "" {
		return nil, invalid("rev and path are required")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoFile(ctx, rev, path)
}

// ReadAt lists directories and reads files at a branch or commit of the
// canonical repo in one request, at the one commit it resolves the rev to.
func (s *service) ReadAt(ctx context.Context, userID, projectID int64, in agent.RepoReadRequest) (*agent.RepoRead, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if !validRev(in.Rev) || len(in.Dirs)+len(in.Files) == 0 {
		return nil, invalid("rev and paths are required")
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	return c.RepoRead(ctx, in)
}

// Merge merges a branch into a protected branch, committing as the user,
// in a project that merges locally (Project.MergesLocally). The source can
// itself be protected, as when develop is released into main, but then it
// is never squashed: its commits would be left out of the target's
// history, and every later merge of the two would conflict. The branch
// listeners are told of the target's move before it returns.
func (s *service) Merge(ctx context.Context, userID, projectID int64, in MergeInput) (*agent.RepoMergeResult, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	target := in.Target
	if target == "" {
		target = p.DefaultBranch
	}
	if !p.IsProtected(target) {
		return nil, invalid("%s is not a protected branch, so nothing merges into it", target)
	}
	if !p.MergesLocally() {
		return nil, fmt.Errorf("%w, so nothing merges into %s in devpad: open a pull request on the upstream instead", ErrNoLocalMerges, target)
	}
	if !validBranchName(in.Source) || in.Source == target {
		return nil, invalid("source must be a branch other than %s", target)
	}
	if in.Strategy == "squash" && p.IsProtected(in.Source) {
		return nil, invalid("%s is a protected branch, so it merges with a merge commit or a fast-forward, never a squash", in.Source)
	}
	user, err := s.users.GetByID(ctx, userID)
	if err != nil || user == nil {
		return nil, fmt.Errorf("looking up user: %w", err)
	}
	name, email := user.GitIdentity()
	var unchanged []string
	if in.KeepSteeringPaths {
		unchanged = SteeringPaths()
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	merged, err := c.RepoMerge(ctx, agent.RepoMergeRequest{
		Source:            in.Source,
		Target:            target,
		Strategy:          in.Strategy,
		Message:           in.Message,
		ExpectedSourceSHA: in.ExpectedSourceSHA,
		ExpectedTargetSHA: in.ExpectedTargetSHA,
		ExpectedTree:      in.ExpectedTree,
		UnchangedPaths:    unchanged,
		Name:              name,
		Email:             email,
	})
	if err != nil {
		return nil, err
	}
	s.branchMoved(ctx, BranchMove{UserID: userID, ProjectID: p.ID, Branch: target, SHA: merged.SHA, Cause: MoveMerged, Source: in.Source})
	return merged, nil
}

// Push pushes a protected branch, the default branch unless given, to the
// project's upstream. It never forces, so a branch that moved upstream is
// refused, and the user is told how to bring the upstream's work in. A
// project whose changes land through pull requests pushes none.
func (s *service) Push(ctx context.Context, userID, projectID int64, branch string) (*agent.RepoBranch, error) {
	p, err := s.getReady(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	if p.UpstreamURL == "" {
		return nil, ErrNoUpstream
	}
	if branch == "" {
		branch = p.DefaultBranch
	}
	if !p.IsProtected(branch) {
		return nil, invalid("only protected branches are pushed upstream")
	}
	if !p.MergesLocally() {
		return nil, fmt.Errorf("%w, so devpad doesn't push %s upstream: it moves only by syncing from the upstream", ErrNoLocalMerges, branch)
	}
	c, err := s.repoAgent(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := s.writeUpstreamKeys(ctx, c, p); err != nil {
		return nil, err
	}
	pushed, err := c.RepoPush(ctx, p.UpstreamURL, branch)
	// The repo answers 409 when the upstream has commits the branch lacks.
	var agentErr *agent.AgentError
	if errors.As(err, &agentErr) && agentErr.StatusCode == http.StatusConflict {
		return nil, invalid("the upstream's %s has commits the project lacks; sync from the upstream, then merge origin/%s into a branch and open a merge request into %s", branch, branch, branch)
	}
	return pushed, err
}

var hashPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// IsCommitHash reports whether s is a full commit hash, SHA-1 or SHA-256,
// in lowercase hex.
func IsCommitHash(s string) bool {
	return hashPattern.MatchString(s)
}

// validRev accepts a branch name or a full commit hash.
func validRev(rev string) bool {
	return IsCommitHash(rev) || validBranchName(rev)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
