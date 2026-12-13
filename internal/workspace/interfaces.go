package workspace

import (
	"context"
	"io"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

// LifecycleService defines workspace lifecycle and CRUD operations.
type LifecycleService interface {
	List(ctx context.Context, userID int64) ([]*Workspace, error)
	SetDefaultAgent(ctx context.Context, userID, workspaceID int64, agentID string) (*Workspace, error)
	Delete(ctx context.Context, userID, workspaceID int64) error
	Start(ctx context.Context, userID, workspaceID int64) (*Workspace, error)
	Stop(ctx context.Context, userID, workspaceID int64) (*Workspace, error)
	Restart(ctx context.Context, userID, workspaceID int64) (*Workspace, error)
}

// AccessService checks workspace access and ownership.
type AccessService interface {
	Get(ctx context.Context, userID, workspaceID int64) (*Workspace, error)
}

// RunChecker checks a workspace can take an agent run.
type RunChecker interface {
	// CheckRunning fails unless the workspace is the user's and running.
	CheckRunning(ctx context.Context, userID, workspaceID int64) error
}

// AdminService defines workspace operations used by admin workflows.
type AdminService interface {
	ListAll(ctx context.Context) ([]*Workspace, error)
	UpdateResourceLimits(ctx context.Context, workspaceID, memoryLimit, nanoCPUs int64) (*Workspace, error)
	GitIdentitySyncer
}

// FileContentService defines workspace file content operations.
type FileContentService interface {
	ListFiles(ctx context.Context, userID, workspaceID int64, path string, opts agent.ListFilesOptions) (*agent.FileList, error)
	ReadFile(ctx context.Context, userID, workspaceID int64, path string) ([]byte, error)
	WriteFile(ctx context.Context, userID, workspaceID int64, path string, content []byte) error
	DeleteFile(ctx context.Context, userID, workspaceID int64, path string) error
}

// FileUploadService defines streamed workspace file uploads.
type FileUploadService interface {
	UploadFile(ctx context.Context, userID, workspaceID int64, path string, content io.Reader) error
}

// FileTreeService defines workspace file tree mutation operations.
type FileTreeService interface {
	CreateDirectory(ctx context.Context, userID, workspaceID int64, path string) error
	RenameFile(ctx context.Context, userID, workspaceID int64, oldPath, newPath string) error
}

// FileSearchService defines workspace file search operations.
type FileSearchService interface {
	SearchFiles(ctx context.Context, userID, workspaceID int64, opts agent.SearchOptions) (*agent.SearchResponse, error)
}

// FileService defines all workspace file operations and search.
type FileService interface {
	FileContentService
	FileUploadService
	FileTreeService
	FileSearchService
}

// CommandService defines workspace command execution.
type CommandService interface {
	// StartCommand starts a long-running command, such as a dev server.
	StartCommand(ctx context.Context, userID, workspaceID int64, source agent.CommandSource, command, cwd string) (*agent.ManagedCommand, error)
	// StartForegroundCommand starts a command the caller waits for, which
	// the agent stops once timeout has passed and counts apart from
	// long-running ones.
	StartForegroundCommand(ctx context.Context, userID, workspaceID int64, command, cwd string, timeout time.Duration) (*agent.ManagedCommand, error)
	CommandStatus(ctx context.Context, userID, workspaceID int64, commandID string) (*agent.ManagedCommand, error)
	// WaitCommand returns a command's status once it has finished, or once
	// wait has passed while it still runs.
	WaitCommand(ctx context.Context, userID, workspaceID int64, commandID string, wait time.Duration) (*agent.ManagedCommand, error)
	ReadCommandOutput(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error)
	StopCommand(ctx context.Context, userID, workspaceID int64, commandID string) (*agent.ManagedCommand, error)
}

// RunService defines run configurations, which the user starts from the
// IDE, and the long-running commands that run them and others.
type RunService interface {
	RunConfigurations(ctx context.Context, userID, workspaceID int64) (*RunConfigurations, error)
	StartRunConfiguration(ctx context.Context, userID, workspaceID int64, name string, start RunStart) (*agent.ManagedCommand, error)
	ListCommands(ctx context.Context, userID, workspaceID int64) ([]agent.ManagedCommand, error)
	ReadCommandOutput(ctx context.Context, userID, workspaceID int64, commandID string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error)
	StopCommand(ctx context.Context, userID, workspaceID int64, commandID string) (*agent.ManagedCommand, error)
}

// ProcessService defines workspace process inspection and termination.
type ProcessService interface {
	ListProcesses(ctx context.Context, userID, workspaceID int64) (*agent.ProcessList, error)
	KillProcess(ctx context.Context, userID, workspaceID int64, pid int) error
}

// GitService defines workspace Git operations.
type GitService interface {
	GitStatus(ctx context.Context, userID, workspaceID int64) (*agent.GitStatus, error)
	GitLog(ctx context.Context, userID, workspaceID int64, count int, opts agent.GitLogOptions) ([]agent.GitCommit, error)
	GitCommitFiles(ctx context.Context, userID, workspaceID int64, commit string) ([]agent.GitCommitFile, error)
	GitCommitFileDiff(ctx context.Context, userID, workspaceID int64, commit, path, oldPath string) (*agent.GitFileDiff, error)
	GitFileDiff(ctx context.Context, userID, workspaceID int64, path string, staged bool) (*agent.GitFileDiff, error)
	GitBranches(ctx context.Context, userID, workspaceID int64) (*agent.GitBranches, error)
	GitDiff(ctx context.Context, userID, workspaceID int64, path string, staged bool) (string, error)
	GitRemotes(ctx context.Context, userID, workspaceID int64) ([]agent.GitRemote, error)
	StartGitJob(ctx context.Context, userID, workspaceID int64, id string, req GitActionRequest, wait time.Duration) (*agent.GitJob, error)
	GitJob(ctx context.Context, userID, workspaceID int64, id string, wait time.Duration) (*agent.GitJob, error)
	StopGitJob(ctx context.Context, userID, workspaceID int64, id string) (*agent.GitJob, error)
}

// AgentResolver resolves a running workspace's in-container agent endpoint.
type AgentResolver interface {
	AgentAddr(ctx context.Context, userID, workspaceID int64) (addr, agentToken string, err error)
}

// InfoService returns workspace agent and container information.
type InfoService interface {
	Info(ctx context.Context, userID, workspaceID int64) (*WorkspaceInfo, error)
}

// SandboxService defines project sandbox creation and branch transfer. The
// project service uses it to seed sandboxes and collect their work.
type SandboxService interface {
	CreateSandbox(ctx context.Context, userID int64, spec SandboxSpec) (*Workspace, error)
	ListByProject(ctx context.Context, userID, projectID int64) ([]*Workspace, error)
	SeedSandboxRepo(ctx context.Context, userID, workspaceID int64, base string, bundle io.Reader) (*agent.RepoBranch, error)
	BundleSandboxBranch(ctx context.Context, userID, workspaceID int64) (branch string, bundle io.ReadCloser, err error)
	FetchSandboxBase(ctx context.Context, userID, workspaceID int64, branch string, bundle io.Reader) (*agent.RepoBranch, error)
	// CatchUpSandbox brings the commits of a bundle of the sandbox's own
	// branch into it, as devpad/<branch>, and fast-forwards its checkout
	// of the branch to them where it can.
	CatchUpSandbox(ctx context.Context, userID, workspaceID int64, bundle io.Reader) (*agent.RepoCatchUp, error)
	StartSandbox(ctx context.Context, userID, workspaceID int64) (*Workspace, error)
}

// ProjectWorkspaceService defines a project's own interactive workspace and
// the branch transfers devpad drives for it. Seeding and base refreshes go
// through SandboxService, which serves both.
type ProjectWorkspaceService interface {
	CreateProjectWorkspace(ctx context.Context, userID int64, spec ProjectWorkspaceSpec) (*Workspace, error)
	// CheckoutProjectBranch starts a switch to a project branch as the git
	// job id, which GitJobStarting covers until the workspace has it: what
	// starts the job, the reading of its bundle included, runs on the
	// context it returns, which ends once the job is asked to stop meanwhile
	// (GitJobStartStopped).
	CheckoutProjectBranch(ctx context.Context, userID, workspaceID int64, id, branch string, bundle io.Reader, wait time.Duration) (*agent.GitJob, error)
	GitJobStarting(ctx context.Context, workspaceID int64, id string) (_ context.Context, done func())
	BundleProjectBranch(ctx context.Context, userID, workspaceID int64, branch string) (io.ReadCloser, error)
	ProjectBranchStatus(ctx context.Context, userID, workspaceID int64, branch string) (*agent.RepoBranchStatus, error)
	FetchProjectBranches(ctx context.Context, userID, workspaceID int64, branches []string, bundle io.Reader) ([]agent.RepoBranch, error)
	// FetchProjectUpstreamBranches brings each branch's commits into a
	// project workspace from one bundle of the upstream's copies, for git
	// fetch through the origin remote, which moves origin/<branch> itself.
	FetchProjectUpstreamBranches(ctx context.Context, userID, workspaceID int64, branches []string, bundle io.Reader) ([]agent.RepoBranch, error)
	// RebuildProjectContainer replaces the workspace's container with one
	// made from image, keeping /workspace.
	RebuildProjectContainer(ctx context.Context, userID, workspaceID int64, image string) (*Workspace, error)
}

// GitBridgeService carries git-remote-devpad's requests out of a project
// workspace for devpad to answer. Only a project's own workspace is served.
type GitBridgeService interface {
	GitBridgeAgent(ctx context.Context, userID, workspaceID int64) (*Workspace, GitBridgeAgent, error)
}

// ConversionService turns a standalone workspace into a project's
// workspace. The project service drives it: it reads the workspace's repos,
// moves their branches into a new canonical repo, then attaches the
// workspace to the project.
type ConversionService interface {
	DiscoverRepos(ctx context.Context, userID, workspaceID int64) (*agent.RepoDiscovery, error)
	BeginConversion(ctx context.Context, userID, workspaceID int64) (release func(), err error)
	InitRepoFromContents(ctx context.Context, userID, workspaceID int64, branch string, includeSensitive bool) (*agent.RepoContentsInit, error)
	UndoInitRepoFromContents(ctx context.Context, userID, workspaceID int64, sha string) error
	BundleAllBranches(ctx context.Context, userID, workspaceID int64, dir string) (io.ReadCloser, error)
	AttachToProject(ctx context.Context, userID, workspaceID, projectID int64, strip []string) (*AttachResult, error)
	RestartConverted(ctx context.Context, userID, workspaceID int64) error
}

// ServiceEnvSyncer sends a running workspace's agent the variables of the
// services it has, for the processes it starts from then on.
type ServiceEnvSyncer interface {
	SyncServiceEnv(ctx context.Context, userID, workspaceID int64) error
}

// ProjectServiceProvisioner gives a project workspace the services its
// project has and it lacks.
type ProjectServiceProvisioner interface {
	ProvisionProjectServices(ctx context.Context, userID, workspaceID int64) error
}

// GitIdentitySyncer applies a user's git identity to their running workspaces.
type GitIdentitySyncer interface {
	// SyncGitIdentity returns how many workspaces it updated, and whether
	// it reached every one it should have.
	SyncGitIdentity(ctx context.Context, userID int64) (updated int, complete bool)
}

// SidecarBinder injects the sidecar service lifecycle dependency.
type SidecarBinder interface {
	SetSidecarService(sidecar SidecarService)
}

// StartHook is told each time a workspace's container has started, once its
// agent and services have been started with it.
type StartHook interface {
	WorkspaceStarted(ctx context.Context, ws *Workspace)
}

// StartHookBinder registers the StartHook.
type StartHookBinder interface {
	SetStartHook(h StartHook)
}

// Service is the full workspace capability set implemented by the concrete
// workspace service. Consumers should depend on the smallest capability
// interface they need instead of this aggregate.
type Service interface {
	LifecycleService
	AccessService
	RunChecker
	AdminService
	FileService
	CommandService
	RunService
	ProcessService
	GitService
	AgentResolver
	InfoService
	SandboxService
	ProjectWorkspaceService
	GitBridgeService
	ConversionService
	ServiceEnvSyncer
	GitIdentitySyncer
	ProjectServiceProvisioner
	SidecarBinder
	StartHookBinder
}

// HandlerService is the workspace HTTP handler's required service surface.
type HandlerService interface {
	LifecycleService
	AccessService
	FileContentService
	FileUploadService
	FileTreeService
	RunService
	ProcessService
	GitService
	AgentResolver
	InfoService
}
