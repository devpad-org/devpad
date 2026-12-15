package project

import (
	"context"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
)

// Devpad once had workspaces that belonged to no project, and made projects
// from them. One whose repo was at /workspace became its project's workspace
// where it stood, which took the credentials it held away from it: devpad
// stripped those the user agreed to, removed the SSH keys it had put there,
// restarted the container and replaced the user's devpad SSH key. Such
// workspaces are gone, and with them the converting. What is left is each
// conversion's record, which the project shows its user until they dismiss
// it, and by which devpad knows a workspace that kept the origin remote it
// had (ConvertedInPlace).

// Conversion records what converting a workspace into a project did.
// Stripped credentials are kept by kind and location, never value.
type Conversion struct {
	ProjectID   int64
	UserID      int64
	WorkspaceID int64
	// InPlace is set where the workspace became the project's workspace.
	InPlace  bool
	Stripped []agent.CredentialItem
	// SSHKept lists SSH files left in place because they differed from what
	// devpad wrote.
	SSHKept []string
	// RestartError is why the container could not be restarted, which would
	// have ended every process that kept a credential.
	RestartError string
	// KeyRotated is set where the user's devpad SSH key was replaced, with
	// PublicKey the new one; RotationError says why it could not be.
	KeyRotated    bool
	PublicKey     string
	RotationError string
	// ProgressError is set where devpad could not record a step, which may
	// then have run twice.
	ProgressError string
	Dismissed     bool
	CreatedAt     time.Time
}

// ConversionNotice returns what converting a workspace into the project did,
// until the user dismisses it; nil when there is nothing to show.
func (s *service) ConversionNotice(ctx context.Context, userID, projectID int64) (*Conversion, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	conv, err := s.repo.GetConversion(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if conv == nil || !conv.InPlace || conv.Dismissed {
		return nil, nil
	}
	return conv, nil
}

// DismissConversionNotice stops showing what converting a workspace did.
func (s *service) DismissConversionNotice(ctx context.Context, userID, projectID int64) error {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return err
	}
	return s.repo.DismissConversion(ctx, p.ID)
}

// ConvertedInPlace reports whether the workspace became the project's
// workspace by being converted in place.
func (s *service) ConvertedInPlace(ctx context.Context, userID, projectID, workspaceID int64) (bool, error) {
	p, err := s.Get(ctx, userID, projectID)
	if err != nil {
		return false, err
	}
	conv, err := s.repo.GetConversion(ctx, p.ID)
	if err != nil {
		return false, err
	}
	return conv != nil && conv.InPlace && conv.WorkspaceID == workspaceID, nil
}
