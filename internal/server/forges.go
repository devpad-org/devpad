package server

import (
	"context"
	"errors"

	"github.com/devpad-org/devpad/internal/forge"
	"github.com/devpad-org/devpad/internal/project"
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
