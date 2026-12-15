package workspace

import "errors"

var (
	// ErrLifecycleBusy refuses rebuilding a workspace, or giving it its
	// project's services, while it is being started, stopped or deleted.
	ErrLifecycleBusy = errors.New("workspace is being started, stopped or deleted; try again when it settles")
	// ErrRebuilding refuses starting, stopping or deleting a workspace while
	// its container is being replaced.
	ErrRebuilding = errors.New("workspace is being rebuilt; try again when it is back")
	// ErrAgentOutdated refuses what a workspace's running agent is too old
	// to do; restarting the workspace updates the agent.
	ErrAgentOutdated = errors.New("the workspace's agent is out of date; restart the workspace and try again")
)

// beginLifecycle marks a start, stop or delete of a workspace in flight,
// refusing it while the workspace's container is being replaced; beginRebuild
// refuses while one is in flight. The caller must call done.
func (s *service) beginLifecycle(workspaceID int64) (done func(), err error) {
	s.holdMu.Lock()
	defer s.holdMu.Unlock()
	if s.rebuilding[workspaceID] {
		return nil, ErrRebuilding
	}
	if s.busy == nil {
		s.busy = make(map[int64]int)
	}
	s.busy[workspaceID]++
	return func() {
		s.holdMu.Lock()
		defer s.holdMu.Unlock()
		if s.busy[workspaceID]--; s.busy[workspaceID] <= 0 {
			delete(s.busy, workspaceID)
		}
	}, nil
}
