package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// validatePath ensures the requested path is under the workspace root,
// preventing path traversal attacks (including via symlinks).
func validatePath(p string) (string, error) {
	return validateWorkspacePath(p, false)
}

func validateWritablePath(p string) (string, error) {
	return validateWorkspacePath(p, true)
}

func validateWorkspacePath(p string, allowMissingParents bool) (string, error) {
	if p == "" {
		return workspaceRoot, nil
	}

	if !filepath.IsAbs(p) {
		p = filepath.Join(workspaceRoot, p)
	}

	cleaned := filepath.Clean(p)

	if cleaned != workspaceRoot && !strings.HasPrefix(cleaned, workspaceRoot+"/") {
		return "", fmt.Errorf("path must be under %s", workspaceRoot)
	}

	// Resolve symlinks to prevent escaping the workspace root via symlink chains.
	// If the path doesn't exist yet (e.g. new file write), resolve the parent.
	resolved := cleaned
	if _, err := os.Lstat(cleaned); err == nil {
		resolved, err = filepath.EvalSymlinks(cleaned)
		if err != nil {
			return "", fmt.Errorf("resolving path: %w", err)
		}
	} else if os.IsNotExist(err) {
		if allowMissingParents {
			resolved, err = resolveWritableMissingPath(cleaned)
			if err != nil {
				return "", err
			}
		} else {
			parentResolved, err := filepath.EvalSymlinks(filepath.Dir(cleaned))
			if err != nil {
				return "", fmt.Errorf("resolving parent path: %w", err)
			}
			resolved = filepath.Join(parentResolved, filepath.Base(cleaned))
		}
	} else {
		return "", fmt.Errorf("checking path: %w", err)
	}

	if resolved != workspaceRoot && !strings.HasPrefix(resolved, workspaceRoot+"/") {
		return "", fmt.Errorf("path must be under %s", workspaceRoot)
	}

	return resolved, nil
}

func resolveWritableMissingPath(cleaned string) (string, error) {
	ancestor := filepath.Dir(cleaned)
	for {
		if _, err := os.Lstat(ancestor); err == nil {
			ancestorResolved, err := filepath.EvalSymlinks(ancestor)
			if err != nil {
				return "", fmt.Errorf("resolving parent path: %w", err)
			}

			info, err := os.Stat(ancestorResolved)
			if err != nil {
				return "", fmt.Errorf("checking parent path: %w", err)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("parent path is not a directory")
			}

			rel, err := filepath.Rel(ancestor, cleaned)
			if err != nil {
				return "", fmt.Errorf("resolving relative path: %w", err)
			}
			return filepath.Join(ancestorResolved, rel), nil
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("checking parent path: %w", err)
		}
		if ancestor == workspaceRoot {
			return "", fmt.Errorf("workspace root does not exist")
		}

		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", fmt.Errorf("resolving parent path: path does not exist")
		}
		ancestor = parent
	}
}

// missing reports whether err is of there being nothing at a path, which a
// directory on the way to it being gone, or being a file now, also makes so.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

func handleListFiles(w http.ResponseWriter, r *http.Request) {
	dirPath, err := validatePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	opts, err := parseListFilesOptions(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	list, err := listFiles(dirPath, opts)
	if err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusNotFound, "directory not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to read directory")
		return
	}

	writeJSON(w, http.StatusOK, list)
}

// handleReadFile answers 404 only when there is no file at the path, which
// the editor closes an open file for.
func handleReadFile(w http.ResponseWriter, r *http.Request) {
	filePath, err := validatePath(r.URL.Query().Get("path"))
	if err != nil {
		if missing(err) {
			writeErr(w, http.StatusNotFound, "file not found")
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	info, err := os.Stat(filePath)
	if err != nil {
		if missing(err) {
			writeErr(w, http.StatusNotFound, "file not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to stat file")
		return
	}

	if info.IsDir() {
		writeErr(w, http.StatusNotFound, "path is a directory")
		return
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to read file")
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(data)
}

func handleWriteFile(w http.ResponseWriter, r *http.Request) {
	filePath, err := validateWritablePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to create parent directory")
		return
	}
	filePath, err = validatePath(filePath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	dst, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to open file")
		return
	}
	defer dst.Close()

	if _, err := io.Copy(dst, http.MaxBytesReader(w, r.Body, 10<<20)); err != nil {
		_ = os.Remove(filePath)
		status, message := writeFileCopyErrorResponse(err)
		writeErr(w, status, message)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writeFileCopyErrorResponse(err error) (int, string) {
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return http.StatusRequestEntityTooLarge, "file exceeds 10MB limit"
	}
	return http.StatusInternalServerError, "failed to write file"
}

func handleDeleteFile(w http.ResponseWriter, r *http.Request) {
	filePath, err := validatePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if filePath == workspaceRoot {
		writeErr(w, http.StatusBadRequest, "cannot delete workspace root")
		return
	}

	if err := os.RemoveAll(filePath); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to delete")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleMkdir(w http.ResponseWriter, r *http.Request) {
	dirPath, err := validateWritablePath(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := os.MkdirAll(dirPath, 0755); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to create directory")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func handleRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OldPath string `json:"oldPath"`
		NewPath string `json:"newPath"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	oldPath, err := validatePath(req.OldPath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid old path: "+err.Error())
		return
	}

	newPath, err := validatePath(req.NewPath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid new path: "+err.Error())
		return
	}

	if err := os.Rename(oldPath, newPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to rename")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
