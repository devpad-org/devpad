package settings

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/devpad-org/devpad/internal/auth"
)

// Handler holds HTTP handlers for settings endpoints.
type Handler struct {
	service Service
}

// NewHandler creates a new settings Handler.
func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

// HandleChangePassword updates the authenticated user's password.
func (h *Handler) HandleChangePassword(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.CurrentPassword == "" || req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "current password and new password are required")
		return
	}

	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.service.ChangePassword(r.Context(), user.ID, req.CurrentPassword, req.NewPassword); err != nil {
		if errors.Is(err, ErrInvalidCurrentPassword) {
			writeError(w, http.StatusUnauthorized, "current password is incorrect")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to change password")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleGetMFAStatus returns whether TOTP is enabled for the user.
func (h *Handler) HandleGetMFAStatus(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	enabled, err := h.service.GetMFAStatus(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get MFA status")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"totpEnabled": enabled})
}

// HandleTOTPSetup generates a new TOTP secret and returns the provisioning URL
// and a QR code of it.
func (h *Handler) HandleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	secret, url, err := h.service.GenerateTOTPSetup(r.Context(), user.ID)
	if err != nil {
		if errors.Is(err, ErrTOTPAlreadyEnabled) {
			writeError(w, http.StatusConflict, "TOTP is already enabled")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to generate TOTP setup")
		return
	}
	qrCode, err := totpQRCode(url)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate TOTP setup")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"secret": secret,
		"url":    url,
		"qrCode": qrCode,
	})
}

// HandleTOTPEnable verifies a TOTP code and enables MFA.
func (h *Handler) HandleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.Code == "" {
		writeError(w, http.StatusBadRequest, "TOTP code is required")
		return
	}

	if err := h.service.EnableTOTP(r.Context(), user.ID, req.Code); err != nil {
		if errors.Is(err, ErrInvalidTOTPCode) {
			writeError(w, http.StatusBadRequest, "invalid TOTP code")
			return
		}
		if errors.Is(err, ErrTOTPAlreadyEnabled) {
			writeError(w, http.StatusConflict, "TOTP is already enabled")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to enable TOTP")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleTOTPDisable disables TOTP MFA after password verification.
func (h *Handler) HandleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.Password == "" {
		writeError(w, http.StatusBadRequest, "password is required")
		return
	}

	if err := h.service.DisableTOTP(r.Context(), user.ID, req.Password); err != nil {
		if errors.Is(err, ErrInvalidCurrentPassword) {
			writeError(w, http.StatusUnauthorized, "incorrect password")
			return
		}
		if errors.Is(err, ErrTOTPNotEnabled) {
			writeError(w, http.StatusConflict, "TOTP is not enabled")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to disable TOTP")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// HandleGetSSHKey returns the user's SSH public key.
func (h *Handler) HandleGetSSHKey(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	publicKey, err := h.service.GetSSHPublicKey(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get SSH key")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"publicKey": publicKey})
}

// HandleGenerateSSHKey generates a new SSH key pair for the user.
func (h *Handler) HandleGenerateSSHKey(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	publicKey, err := h.service.GenerateSSHKey(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate SSH key")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"publicKey": publicKey})
}

// HandleGetGitIdentity returns what the authenticated user commits as.
func (h *Handler) HandleGetGitIdentity(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	identity, err := h.service.GetGitIdentity(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get Git identity")
		return
	}

	writeJSON(w, http.StatusOK, identity)
}

// HandleUpdateGitIdentity saves what the authenticated user commits as.
func (h *Handler) HandleUpdateGitIdentity(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	saved, err := h.service.SaveGitIdentity(r.Context(), user.ID, req.Name, req.Email)
	if err != nil {
		if auth.IsValidationError(err) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to save Git identity")
		return
	}

	writeJSON(w, http.StatusOK, saved)
}

// HandleGetPreferences returns the authenticated user's UI preferences.
func (h *Handler) HandleGetPreferences(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	preferences, err := h.service.GetPreferences(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to get preferences")
		return
	}

	writeJSON(w, http.StatusOK, preferences)
}

// HandleUpdatePreferences updates the authenticated user's UI preferences.
// Only the preferences in the request change, so one page saving its own
// preference never overwrites another's, even when both save at once.
func (h *Handler) HandleUpdatePreferences(w http.ResponseWriter, r *http.Request) {
	user := auth.UserFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, "not authenticated")
		return
	}

	var req struct {
		DiffViewSideBySide *bool   `json:"diffViewSideBySide"`
		EditorWordWrap     *bool   `json:"editorWordWrap"`
		Theme              *string `json:"theme"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	preferences, err := h.service.UpdatePreferences(r.Context(), user.ID, PreferencesUpdate{
		DiffViewSideBySide: req.DiffViewSideBySide,
		EditorWordWrap:     req.EditorWordWrap,
		Theme:              req.Theme,
	})
	if err != nil {
		if errors.Is(err, ErrNoPreferenceChange) || errors.Is(err, ErrUnknownTheme) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update preferences")
		return
	}

	writeJSON(w, http.StatusOK, preferences)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
