package workspace

import (
	"errors"
	"sync"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/container"
	"github.com/devpad-org/devpad/internal/encrypt"
)

var (
	ErrNotFound             = errors.New("workspace not found")
	ErrForbidden            = errors.New("access denied")
	ErrNotRunning           = errors.New("workspace is not running")
	ErrDefaultAgentNotFound = errors.New("default agent not found")

	// ErrSandboxStart refuses starting a sandbox outside its project, which
	// counts it against the project's sandbox limit.
	ErrSandboxStart = errors.New("a sandbox can only be started from its project")
)

type service struct {
	repo      Repository
	container container.Manager
	users     auth.UserRepository
	cipher    *encrypt.Cipher
	agentPort int
	sidecar   SidecarService
	startHook StartHook

	// converting holds the workspaces being converted into a project, and
	// busy counts the starts, stops and deletes in flight for each; one
	// excludes the other. rebuilding holds the project workspaces whose
	// container is being replaced, which excludes both.
	convertMu  sync.Mutex
	converting map[int64]bool
	busy       map[int64]int
	rebuilding map[int64]bool

	// agentSyncLocks serialise what devpad syncs to each workspace's agent
	// (lockAgentSync).
	agentSyncMu    sync.Mutex
	agentSyncLocks map[int64]chan struct{}

	// gitJobsStarting are the git jobs devpad is starting (GitJobStarting).
	gitJobsMu       sync.Mutex
	gitJobsStarting map[gitJobKey]*startingGitJob
}

// NewService creates a new workspace Service.
func NewService(repo Repository, cm container.Manager, users auth.UserRepository, cipher *encrypt.Cipher) Service {
	return &service{repo: repo, container: cm, users: users, cipher: cipher, agentPort: agent.DefaultPort}
}

func (s *service) SetSidecarService(sidecar SidecarService) {
	s.sidecar = sidecar
}

func (s *service) SetStartHook(h StartHook) {
	s.startHook = h
}
