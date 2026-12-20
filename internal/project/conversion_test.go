package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/auth"
)

// convertedProject makes a project with the record a conversion from before
// devpad stopped converting workspaces left: of workspace 7, in place or not.
func (e *testEnv) convertedProject(t *testing.T, inPlace bool) *Project {
	t.Helper()
	p := e.createProject(t, CreateInput{Name: "App"})
	if _, err := e.db.Conn().Exec(
		`INSERT INTO project_conversions (project_id, user_id, workspace_id, in_place, state, stripped, ssh_kept, key_rotated, public_key, restart_error, dismissed)
		 VALUES (?, ?, 7, ?, 'done', ?, ?, 1, 'ssh-ed25519 NEWKEY devpad-owner', 'restart failed', ?)`,
		p.ID, e.userID, inPlace,
		`[{"id":"netrc:~/.netrc","kind":"netrc","location":"~/.netrc"}]`, `["~/.ssh/config"]`, !inPlace,
	); err != nil {
		t.Fatalf("recording conversion: %v", err)
	}
	return p
}

func TestConversionNoticeShowsWhatWasDoneUntilDismissed(t *testing.T) {
	e := setupTest(t)
	p := e.convertedProject(t, true)
	h := NewHandler(e.svc)
	call := func(handler http.HandlerFunc, method string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/", nil)
		req.SetPathValue("id", fmt.Sprint(p.ID))
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.userID}))
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	rec := call(h.HandleConversionNotice, http.MethodGet)
	var body struct {
		Conversion *struct {
			Stripped     []agent.CredentialItem `json:"stripped"`
			SSHKept      []string               `json:"sshKept"`
			RestartError string                 `json:"restartError"`
			KeyRotated   bool                   `json:"keyRotated"`
			PublicKey    string                 `json:"publicKey"`
		} `json:"conversion"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.Conversion == nil {
		t.Fatalf("notice: %d %s", rec.Code, rec.Body)
	}
	c := body.Conversion
	if !c.KeyRotated || c.PublicKey != "ssh-ed25519 NEWKEY devpad-owner" || c.RestartError != "restart failed" ||
		len(c.Stripped) != 1 || c.Stripped[0].Location != "~/.netrc" || len(c.SSHKept) != 1 {
		t.Fatalf("unexpected notice: %s", rec.Body)
	}

	// Another user sees nothing, and dismisses nothing.
	if _, err := e.svc.ConversionNotice(context.Background(), e.otherID, p.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if err := e.svc.DismissConversionNotice(context.Background(), e.otherID, p.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}

	if rec := call(h.HandleDismissConversionNotice, http.MethodPost); rec.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h.HandleConversionNotice, http.MethodGet); !strings.Contains(rec.Body.String(), `"conversion":null`) {
		t.Fatalf("notice after dismissing: %s", rec.Body)
	}
}

func TestConversionNoticeIsEmptyWithoutAConversionInPlace(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	for name, p := range map[string]*Project{
		"never converted":          e.createProject(t, CreateInput{Name: "Plain"}),
		"made from a subdirectory": e.convertedProject(t, false),
	} {
		if conv, err := e.svc.ConversionNotice(ctx, e.userID, p.ID); err != nil || conv != nil {
			t.Fatalf("%s: notice = %+v %v", name, conv, err)
		}
		// Dismissing what isn't there is no error.
		if err := e.svc.DismissConversionNotice(ctx, e.userID, p.ID); err != nil {
			t.Fatalf("%s: dismiss: %v", name, err)
		}
	}
}

func TestConvertedInPlaceNamesOnlyTheWorkspaceThatWas(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	inPlace, subdirectory, plain := e.convertedProject(t, true), e.convertedProject(t, false), e.createProject(t, CreateInput{Name: "Plain"})
	for _, tc := range []struct {
		name      string
		project   *Project
		workspace int64
		want      bool
	}{
		{"the workspace converted in place", inPlace, 7, true},
		{"another workspace of that project", inPlace, 8, false},
		{"a project made from a subdirectory", subdirectory, 7, false},
		{"a project never converted", plain, 7, false},
	} {
		got, err := e.svc.ConvertedInPlace(ctx, e.userID, tc.project.ID, tc.workspace)
		if err != nil || got != tc.want {
			t.Fatalf("%s: %v %v, want %v", tc.name, got, err, tc.want)
		}
	}
}
