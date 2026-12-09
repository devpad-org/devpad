package workspace

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/runconfig"
)

var (
	// ErrRunConfigurationNotFound is a start of a run configuration the
	// workspace's run file doesn't have.
	ErrRunConfigurationNotFound = errors.New("the run file has no such configuration")
	// ErrRunFileInvalid is a start while the workspace's run file can't be
	// read as one; the error wrapping it says why.
	ErrRunFileInvalid = errors.New("the run file is invalid")
)

// RunConfigurations is what a workspace's run file says.
type RunConfigurations struct {
	// File is the run file read, relative to the workspace's root; empty
	// when the workspace has none.
	File string `json:"file"`
	// Configurations are the file's, in its order; empty when it has none
	// or can't be read.
	Configurations []runconfig.Configuration `json:"configurations"`
	// Error says why the file can't be read, empty when it can.
	Error string `json:"error,omitempty"`
}

// RunStart is how a run configuration is started.
type RunStart struct {
	// Size is the size of the terminal it runs in, which the IDE shows.
	Size agent.TTYSize
	// Restart stops the configuration first when it already runs, rather
	// than refusing it.
	Restart bool
}

// RunConfigurations reads the workspace's run file from its working tree,
// so that an edit shows before it is committed. A file that can't be read
// as a run file is no error: the result says what is wrong with it.
func (s *service) RunConfigurations(ctx context.Context, userID, workspaceID int64) (*RunConfigurations, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	return readRunConfigurations(ctx, c)
}

func readRunConfigurations(ctx context.Context, c *agent.Client) (*RunConfigurations, error) {
	result := &RunConfigurations{Configurations: []runconfig.Configuration{}}
	var found []string
	var data []byte
	var unreadable string
	for _, file := range runconfig.Files() {
		content, err := c.ReadFile(ctx, file)
		var agentErr *agent.AgentError
		switch {
		case errors.As(err, &agentErr) && agentErr.StatusCode == http.StatusNotFound:
			continue
		case errors.As(err, &agentErr) && fileUnreadable(agentErr.StatusCode):
			// The file is there, but the agent won't or can't read it:
			// that is the file's problem, which the IDE shows with it.
			unreadable = fmt.Sprintf("can't read %s: %s", file, agentErr.Message)
		case err != nil:
			return nil, fmt.Errorf("reading %s: %w", file, err)
		}
		found = append(found, file)
		data = content
	}
	switch len(found) {
	case 0:
		return result, nil
	case 1:
		result.File = found[0]
		if unreadable != "" {
			result.Error = unreadable
			return result, nil
		}
	default:
		result.File = found[0]
		result.Error = fmt.Sprintf("the workspace has both %s and %s: keep one", found[0], found[1])
		return result, nil
	}
	cfg, err := runconfig.Parse(data)
	if err != nil {
		result.Error = err.Error()
		return result, nil
	}
	result.Configurations = cfg.Configurations
	return result, nil
}

// fileUnreadable is whether the agent's answer to reading a file is about
// the file: it refuses the path (400, such as a link out of the workspace)
// or can't read what is there (500, such as a file it has no permission to
// read). Any other answer, such as one refusing devpad's token, is not.
func fileUnreadable(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusInternalServerError
}

// StartRunConfiguration starts the run configuration name, as the run file
// says it now, in the workspace's agent. One that already runs is refused
// with an *agent.RunningError unless start.Restart, which stops it first.
func (s *service) StartRunConfiguration(ctx context.Context, userID, workspaceID int64, name string, start RunStart) (*agent.ManagedCommand, error) {
	if !runconfig.ValidName(name) {
		return nil, ErrRunConfigurationNotFound
	}
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	// An agent from before run configurations has no list, and would start
	// the command as any other: it is refused before anything runs.
	commands, err := c.ListCommands(ctx)
	if errors.Is(err, agent.ErrAgentOutdated) {
		return nil, ErrAgentOutdated
	}
	if err != nil {
		return nil, err
	}
	configs, err := readRunConfigurations(ctx, c)
	if err != nil {
		return nil, err
	}
	if configs.Error != "" {
		return nil, fmt.Errorf("%w: %s", ErrRunFileInvalid, configs.Error)
	}
	cfg := runconfig.Config{Configurations: configs.Configurations}
	configuration, ok := cfg.Find(name)
	if !ok {
		return nil, ErrRunConfigurationNotFound
	}
	if start.Restart {
		for _, command := range commands {
			if command.Source == agent.CommandSourceRun && command.Name == name && commandActive(command.Status) {
				if _, err := c.StopCommand(ctx, command.CommandID); err != nil {
					return nil, fmt.Errorf("stopping %s to restart it: %w", name, err)
				}
			}
		}
	}
	return c.StartRunCommand(ctx, name, configuration.Run, configuration.CWD, start.Size)
}

// ListCommands lists the workspace's long-running commands: the run
// configurations started from the IDE, and those agents and setup started,
// running or kept since they finished, oldest first.
func (s *service) ListCommands(ctx context.Context, userID, workspaceID int64) ([]agent.ManagedCommand, error) {
	c, err := s.getAgent(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	commands, err := c.ListCommands(ctx)
	if errors.Is(err, agent.ErrAgentOutdated) {
		return nil, ErrAgentOutdated
	}
	return commands, err
}

// commandActive reports whether a command in status still runs.
func commandActive(status string) bool {
	return status == "starting" || status == "running" || status == "stopping"
}
