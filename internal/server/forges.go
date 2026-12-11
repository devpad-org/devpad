package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/project"
	"github.com/devpad-org/devpad/internal/task"
)

// forgeProjects lets the forge service read a project's upstream without
// importing the project package, which will call forges itself.
type forgeProjects struct {
	projects project.Service
}

func (p forgeProjects) Upstream(ctx context.Context, userID, projectID int64) (string, error) {
	proj, err := p.projects.Get(ctx, userID, projectID)
	if errors.Is(err, project.ErrNotFound) || errors.Is(err, project.ErrForbidden) {
		return "", forge.ErrProjectNotFound
	}
	if err != nil {
		return "", err
	}
	return proj.UpstreamURL, nil
}

// forgeTasks lets the forge service read the issue a task was made from.
// The task service is made after the forge service, which it uses, so it
// is set once it exists.
type forgeTasks struct {
	tasks task.Service
}

func (t *forgeTasks) IssueOf(ctx context.Context, userID, projectID, taskID int64) (*forge.IssueRef, error) {
	tk, err := t.tasks.Get(ctx, userID, projectID, taskID)
	if errors.Is(err, task.ErrNotFound) || errors.Is(err, project.ErrNotFound) || errors.Is(err, project.ErrForbidden) {
		return nil, forge.ErrTaskNotFound
	}
	if err != nil {
		return nil, err
	}
	if tk.Issue == nil {
		return nil, nil
	}
	return &forge.IssueRef{Host: tk.Issue.Host, Repo: tk.Issue.Repo, Number: tk.Issue.Number}, nil
}

// taskIssues lets the task service link a new task to an issue of its
// project's upstream without importing the forge package.
type taskIssues struct {
	forges forge.Service
}

func (t taskIssues) Issue(ctx context.Context, userID, projectID, number int64) (*task.IssueLink, error) {
	read, err := t.forges.ProjectIssue(ctx, userID, projectID, number)
	switch {
	case errors.Is(err, forge.ErrProjectNotFound):
		return nil, project.ErrNotFound
	case errors.Is(err, forge.ErrIssueNotFound):
		return nil, fmt.Errorf("%w: there's no issue #%d", task.ErrIssueUnreadable, number)
	case err != nil:
		return nil, err
	}
	if read.Status != forge.RepoOK || read.Issue == nil {
		return nil, fmt.Errorf("%w #%d: %s", task.ErrIssueUnreadable, number, read.Problem())
	}
	return &task.IssueLink{
		Host:   read.Host,
		Repo:   read.Path,
		Number: read.Issue.Number,
		URL:    read.Issue.URL,
		Title:  read.Issue.Title,
	}, nil
}
