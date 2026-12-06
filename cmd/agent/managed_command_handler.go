package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"
)

func handleStartCommand(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string `json:"command"`
		CWD     string `json:"cwd"`
		// Foreground marks a command the host waits for, as run_command
		// does, which counts apart from long-running ones.
		Foreground bool `json:"foreground"`
		// TimeoutMS is when a foreground command is stopped, at most
		// maxForegroundCommandRuntime.
		TimeoutMS int64 `json:"timeout_ms"`
		// Source says who starts the command (commandSourceRun and the
		// rest), and Name which run configuration, for a run's only.
		Source string `json:"source"`
		Name   string `json:"name"`
		// TTY is the size of the terminal a run configuration's command
		// runs in, which only it has.
		TTY *ttySize `json:"tty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Command == "" {
		writeErr(w, http.StatusBadRequest, "command is required")
		return
	}
	switch req.Source {
	case "", commandSourceAgent, commandSourceSetup, commandSourceRun:
	default:
		writeErr(w, http.StatusBadRequest, "unknown source")
		return
	}
	if !validCommandName(req.Name) {
		writeErr(w, http.StatusBadRequest, "invalid name")
		return
	}

	cwd, err := validatePath(req.CWD)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid cwd: "+err.Error())
		return
	}

	opts := commandStart{
		command:    req.Command,
		cwd:        cwd,
		foreground: req.Foreground,
		source:     req.Source,
		name:       req.Name,
	}
	if req.Foreground {
		opts.timeout = time.Duration(min(max(req.TimeoutMS, 0), maxForegroundCommandRuntime.Milliseconds())) * time.Millisecond
		if opts.timeout <= 0 {
			opts.timeout = maxForegroundCommandRuntime
		}
	}
	if req.Source == commandSourceRun {
		opts.tty = &ttySize{}
		if req.TTY != nil {
			opts.tty = req.TTY
		}
	}
	result, err := commandSessions.start(opts)
	if err != nil {
		var running *runningError
		status := http.StatusInternalServerError
		switch {
		case errors.As(err, &running):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "reason": "running", "running": running.running})
			return
		case errors.Is(err, errTooManyCommandSessions):
			status = http.StatusTooManyRequests
		case errors.Is(err, errNoWorkingDirectory), errors.Is(err, errBadCommandName):
			status = http.StatusBadRequest
		}
		writeErr(w, status, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, result)
}

// maxCommandNameLength bounds a run configuration's name, which the host
// takes from the workspace's run file and checks more closely.
const maxCommandNameLength = 64

func validCommandName(name string) bool {
	if len(name) > maxCommandNameLength || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// handleListCommands lists the commands that are not foreground ones, the
// running and those kept since they finished, oldest first.
func handleListCommands(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"commands": commandSessions.List()})
}

// handleCommandStatus returns a command's status, first waiting up to
// wait_ms for it to finish when that is given.
func handleCommandStatus(w http.ResponseWriter, r *http.Request) {
	waitMS, err := parseIntQuery(r.URL.Query(), "wait_ms", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	result, err := commandSessions.Wait(r.Context(), r.PathValue("id"), time.Duration(waitMS)*time.Millisecond)
	if err != nil {
		writeCommandSessionErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func handleReadCommandOutput(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	cursor, err := parseInt64Query(query, "cursor", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	maxBytes, err := parseIntQuery(query, "max_bytes", defaultCommandReadBytes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	waitMS, err := parseIntQuery(query, "wait_ms", 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	result, err := commandSessions.ReadOutput(r.Context(), r.PathValue("id"), cursor, maxBytes, waitMS)
	if err != nil {
		writeCommandSessionErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func handleStopCommand(w http.ResponseWriter, r *http.Request) {
	result, err := commandSessions.Stop(r.Context(), r.PathValue("id"))
	if err != nil {
		writeCommandSessionErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func writeCommandSessionErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errCommandSessionNotFound) {
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeErr(w, http.StatusInternalServerError, err.Error())
}

func parseIntQuery(query url.Values, key string, fallback int) (int, error) {
	raw := query.Get(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return value, nil
}

func parseInt64Query(query url.Values, key string, fallback int64) (int64, error) {
	raw := query.Get(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer", key)
	}
	return value, nil
}
