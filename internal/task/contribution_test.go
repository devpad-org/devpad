package task

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/project"
)

// contributionEnv is a project whose changes land through pull requests on
// its upstream, where a task's start syncs from the upstream first.
func contributionEnv(t *testing.T) *env {
	t.Helper()
	e := setup(t)
	e.sandboxes.mu.Lock()
	e.sandboxes.project.UpstreamURL = "git@github.com:acme/widget.git"
	e.sandboxes.project.LandsThroughPullRequests = true
	e.sandboxes.mu.Unlock()
	return e
}

func (e *env) upstreamSyncs() int {
	e.sandboxes.mu.Lock()
	defer e.sandboxes.mu.Unlock()
	return e.sandboxes.upstreamSyncs
}

func (e *env) failSyncs(err error) {
	e.sandboxes.mu.Lock()
	defer e.sandboxes.mu.Unlock()
	e.sandboxes.syncErr = err
}

// The user's start syncs before the task's branch is made, and a sync that
// fails refuses it, saying so, until the user starts it without one.
func TestStartingATaskSyncsFromTheUpstreamFirst(t *testing.T) {
	e := contributionEnv(t)
	ctx := context.Background()
	tk := e.createTask(t)
	if n := e.upstreamSyncs(); n != 0 {
		t.Fatalf("creating a task synced %d times", n)
	}

	e.failSyncs(&project.UpstreamSyncError{Reason: "Permission denied (publickey)"})
	_, err := e.svc.Start(ctx, owner, 1, tk.ID, StartInput{})
	var syncErr *project.UpstreamSyncError
	if !errors.As(err, &syncErr) {
		t.Fatalf("start: %v", err)
	}
	if got, _ := e.repo.GetByID(ctx, tk.ID); got.Status != StatusTodo {
		t.Fatalf("a refused start changed the task: %+v", got)
	}
	rec := httptest.NewRecorder()
	handleServiceError(rec, err)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"upstreamSync":{"reason":"Permission denied (publickey)","running":false}`) {
		t.Fatalf("answered %d %s", rec.Code, rec.Body)
	}

	// Starting anyway starts from the last sync, without another.
	e.start(t, tk.ID, StartInput{WithoutSync: true})
	if n := e.upstreamSyncs(); n != 1 {
		t.Fatalf("expected the one refused sync, got %d", n)
	}
	e.waitTask(t, tk.ID, hasRun)

	// A start that syncs well queues the task.
	e.failSyncs(nil)
	again := e.createTask(t)
	e.start(t, again.ID, StartInput{})
	if n := e.upstreamSyncs(); n != 2 {
		t.Fatalf("expected a second sync, got %d", n)
	}
	e.waitTask(t, again.ID, hasRun)
}

// Only a start whose branch is about to be made from a protected branch,
// now, in a project whose changes land through pull requests, syncs.
func TestStartsThatDoNotSync(t *testing.T) {
	ctx := context.Background()

	t.Run("a project that merges locally", func(t *testing.T) {
		e := setup(t)
		e.sandboxes.project.UpstreamURL = "git@github.com:acme/widget.git"
		e.start(t, e.createTask(t).ID, StartInput{})
		if n := e.upstreamSyncs(); n != 0 {
			t.Fatalf("synced %d times", n)
		}
	})

	t.Run("a task whose branch is made", func(t *testing.T) {
		e := contributionEnv(t)
		tk := e.createTask(t)
		stored, _ := e.repo.GetByID(ctx, tk.ID)
		stored.BaseSHA = "b4se"
		if err := e.repo.Update(ctx, stored); err != nil {
			t.Fatal(err)
		}
		e.start(t, tk.ID, StartInput{})
		if n := e.upstreamSyncs(); n != 0 {
			t.Fatalf("synced %d times", n)
		}
	})

	t.Run("a task from a branch that isn't protected", func(t *testing.T) {
		e := contributionEnv(t)
		e.sandboxes.branches = []string{"feature"}
		tk, err := e.svc.Create(ctx, owner, 1, CreateInput{Title: "On a feature", BaseBranch: "feature", AgentSettings: AgentSettings{Model: "claude-opus-5-5"}})
		if err != nil {
			t.Fatal(err)
		}
		e.start(t, tk.ID, StartInput{})
		if n := e.upstreamSyncs(); n != 0 {
			t.Fatalf("synced %d times", n)
		}
	})

	t.Run("a blocked task, which starts by itself later", func(t *testing.T) {
		e := contributionEnv(t)
		blocker := e.createTask(t)
		tk := e.createTask(t)
		if _, err := e.svc.Link(ctx, owner, 1, tk.ID, LinkBlockedBy, blocker.ID); err != nil {
			t.Fatal(err)
		}
		started, err := e.svc.Start(ctx, owner, 1, tk.ID, StartInput{})
		if err != nil || !started.StartWhenUnblocked {
			t.Fatalf("start: %+v, %v", started, err)
		}
		if n := e.upstreamSyncs(); n != 0 {
			t.Fatalf("synced %d times", n)
		}
	})
}

// Creating a task to start at once syncs before the task is stored, so a
// sync that fails leaves no task behind, and syncs only once.
func TestCreatingATaskToStartSyncsFirst(t *testing.T) {
	e := contributionEnv(t)
	ctx := context.Background()
	in := CreateInput{Title: "Add a cart", Start: true, AgentSettings: AgentSettings{Model: "claude-opus-5-5"}}

	e.failSyncs(&project.UpstreamSyncError{Running: true})
	var syncErr *project.UpstreamSyncError
	if _, err := e.svc.Create(ctx, owner, 1, in); !errors.As(err, &syncErr) || !syncErr.Running {
		t.Fatalf("create: %v", err)
	}
	if tasks, _ := e.repo.ListByProjectID(ctx, 1); len(tasks) != 0 {
		t.Fatalf("a refused start left %d tasks", len(tasks))
	}

	e.failSyncs(nil)
	created, err := e.svc.Create(ctx, owner, 1, in)
	if err != nil || created.Status != StatusQueued {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if n := e.upstreamSyncs(); n != 2 {
		t.Fatalf("expected one sync for each create, got %d", n)
	}

	in.WithoutSync = true
	if _, err := e.svc.Create(ctx, owner, 1, in); err != nil {
		t.Fatal(err)
	}
	if n := e.upstreamSyncs(); n != 2 {
		t.Fatalf("a start without a sync synced: %d", n)
	}
}
