package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// v2 is one record of `git status --porcelain=v2 -z`, an ordinary change of
// path, with code as it comes there: a dot for the side with no change.
func v2(code, path string) string {
	return "1 " + code + " N... 100644 100644 100644 1111111 2222222 " + path + "\x00"
}

func v2Renamed(code, path, from string) string {
	return "2 " + code + " N... 100644 100644 100644 1111111 2222222 R100 " + path + "\x00" + from + "\x00"
}

func v2Unmerged(code, path string) string {
	return "u " + code + " N... 100644 100644 100644 100644 1111111 2222222 3333333 " + path + "\x00"
}

// v2Submodule is a change of a submodule, with what it is of and the modes
// of HEAD, the index and the work tree.
func v2Submodule(code, what, modes, path string) string {
	return "1 " + code + " " + what + " " + modes + " 1111111 2222222 " + path + "\x00"
}

func TestParseGitStatusOutput(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []gitStatusEntry
	}{
		{
			name:     "empty output",
			input:    "",
			expected: []gitStatusEntry{},
		},
		{
			name:  "untracked file",
			input: "? newfile.txt\x00",
			expected: []gitStatusEntry{
				{Path: "newfile.txt", StatusCode: "??", Status: "untracked", Staged: false},
			},
		},
		{
			name:  "staged new file",
			input: v2("A.", "main.go"),
			expected: []gitStatusEntry{
				{Path: "main.go", StatusCode: "A ", Status: "added", Staged: true},
			},
		},
		{
			name:  "unstaged modification",
			input: v2(".M", "readme.md"),
			expected: []gitStatusEntry{
				{Path: "readme.md", StatusCode: " M", Status: "modified", Staged: false},
			},
		},
		{
			name:  "staged modification",
			input: v2("M.", "readme.md"),
			expected: []gitStatusEntry{
				{Path: "readme.md", StatusCode: "M ", Status: "modified", Staged: true},
			},
		},
		{
			name:  "dual-status MM emits two entries",
			input: v2("MM", "readme.md"),
			expected: []gitStatusEntry{
				{Path: "readme.md", StatusCode: "MM", Status: "modified", Staged: true},
				{Path: "readme.md", StatusCode: "MM", Status: "modified", Staged: false},
			},
		},
		{
			name:  "staged add then modified in worktree (AM)",
			input: v2("AM", "newfile.go"),
			expected: []gitStatusEntry{
				{Path: "newfile.go", StatusCode: "AM", Status: "added", Staged: true},
				{Path: "newfile.go", StatusCode: "AM", Status: "modified", Staged: false},
			},
		},
		{
			name:  "staged deletion",
			input: v2("D.", "old.go"),
			expected: []gitStatusEntry{
				{Path: "old.go", StatusCode: "D ", Status: "deleted", Staged: true},
			},
		},
		{
			name:  "unstaged deletion",
			input: v2(".D", "old.go"),
			expected: []gitStatusEntry{
				{Path: "old.go", StatusCode: " D", Status: "deleted", Staged: false},
			},
		},
		{
			name:  "renamed file",
			input: v2Renamed("R.", "new.go", "old.go"),
			expected: []gitStatusEntry{
				{Path: "new.go", StatusCode: "R ", Status: "renamed", Staged: true},
			},
		},
		{
			name:  "ignored file",
			input: "! vendor/lib.so\x00",
			expected: []gitStatusEntry{
				{Path: "vendor/lib.so", StatusCode: "!!", Status: "ignored", Staged: false},
			},
		},
		{
			name: "multiple files mixed statuses",
			input: v2("M.", "staged.go") +
				v2(".M", "unstaged.go") +
				v2("MM", "both.go") +
				v2("A.", "added.go") +
				"? new.txt\x00",
			expected: []gitStatusEntry{
				{Path: "staged.go", StatusCode: "M ", Status: "modified", Staged: true},
				{Path: "unstaged.go", StatusCode: " M", Status: "modified", Staged: false},
				{Path: "both.go", StatusCode: "MM", Status: "modified", Staged: true},
				{Path: "both.go", StatusCode: "MM", Status: "modified", Staged: false},
				{Path: "added.go", StatusCode: "A ", Status: "added", Staged: true},
				{Path: "new.txt", StatusCode: "??", Status: "untracked", Staged: false},
			},
		},
		{
			name:  "staged add then deleted in worktree (AD)",
			input: v2("AD", "newfile.go"),
			expected: []gitStatusEntry{
				{Path: "newfile.go", StatusCode: "AD", Status: "added", Staged: true},
				{Path: "newfile.go", StatusCode: "AD", Status: "deleted", Staged: false},
			},
		},
		{
			name:  "conflicted paths are one unstaged entry each",
			input: v2Unmerged("UU", "both.go") + v2Unmerged("AA", "added.go") + v2Unmerged("DU", "gone.go") + v2Unmerged("UD", "kept.go"),
			expected: []gitStatusEntry{
				{Path: "both.go", StatusCode: "UU", Status: "conflicted", Staged: false},
				{Path: "added.go", StatusCode: "AA", Status: "conflicted", Staged: false},
				{Path: "gone.go", StatusCode: "DU", Status: "conflicted", Staged: false},
				{Path: "kept.go", StatusCode: "UD", Status: "conflicted", Staged: false},
			},
		},
		{
			name:  "a rename keeps the new path and skips the old",
			input: v2Renamed("R.", "new name.go", "old name.go") + v2(".M", "after.go"),
			expected: []gitStatusEntry{
				{Path: "new name.go", StatusCode: "R ", Status: "renamed", Staged: true},
				{Path: "after.go", StatusCode: " M", Status: "modified", Staged: false},
			},
		},
		{
			// Without -z, git quotes these: "my file.txt", "caf\303\251.md".
			name:  "paths with spaces, quotes and accents come as they are",
			input: v2Unmerged("UU", "my file.txt") + v2(".M", "caf\u00e9.md") + "? say \"hi\".txt\x00",
			expected: []gitStatusEntry{
				{Path: "my file.txt", StatusCode: "UU", Status: "conflicted", Staged: false},
				{Path: "caf\u00e9.md", StatusCode: " M", Status: "modified", Staged: false},
				{Path: `say "hi".txt`, StatusCode: "??", Status: "untracked", Staged: false},
			},
		},
		{
			// A rename's old path, as a field of its own, is never an entry
			// however it reads.
			name:  "a rename from a path that looks like a status line",
			input: v2Renamed("R.", "b.go", "? a.go"),
			expected: []gitStatusEntry{
				{Path: "b.go", StatusCode: "R ", Status: "renamed", Staged: true},
			},
		},
		{
			name:  "a header, which status.showStash asks for, is no entry",
			input: "# stash 1\x00" + v2(".M", "a.go"),
			expected: []gitStatusEntry{
				{Path: "a.go", StatusCode: " M", Status: "modified", Staged: false},
			},
		},
		{
			name: "changes to submodules, marked where they aren't staged",
			input: v2Submodule(".M", "S.M.", "160000 160000 160000", "content") +
				v2Submodule(".D", "S...", "160000 160000 000000", "gone") +
				v2Submodule("M.", "S...", "160000 160000 160000", "staged") +
				v2Submodule("MM", "SC..", "160000 160000 160000", "both") +
				v2Submodule("D.", "S...", "160000 000000 000000", "removed"),
			expected: []gitStatusEntry{
				{Path: "content", StatusCode: " M", Status: "modified", submodule: true},
				{Path: "gone", StatusCode: " D", Status: "deleted", submodule: true},
				{Path: "staged", StatusCode: "M ", Status: "modified", Staged: true},
				{Path: "both", StatusCode: "MM", Status: "modified", Staged: true},
				{Path: "both", StatusCode: "MM", Status: "modified", submodule: true},
				{Path: "removed", StatusCode: "D ", Status: "deleted", Staged: true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseGitStatusOutput(tt.input)
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %d entries, got %d: %+v", len(tt.expected), len(got), got)
			}
			for i, want := range tt.expected {
				g := got[i]
				if g.Path != want.Path {
					t.Errorf("[%d] Path: got %q, want %q", i, g.Path, want.Path)
				}
				if g.StatusCode != want.StatusCode {
					t.Errorf("[%d] StatusCode: got %q, want %q", i, g.StatusCode, want.StatusCode)
				}
				if g.Status != want.Status {
					t.Errorf("[%d] Status: got %q, want %q", i, g.Status, want.Status)
				}
				if g.Staged != want.Staged {
					t.Errorf("[%d] Staged: got %v, want %v", i, g.Staged, want.Staged)
				}
				if g.submodule != want.submodule {
					t.Errorf("[%d] submodule: got %v, want %v", i, g.submodule, want.submodule)
				}
			}
		})
	}
}

func TestParseGitRemoteOutput(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []gitRemoteEntry
	}{
		{
			name:     "empty output",
			input:    "",
			expected: []gitRemoteEntry{},
		},
		{
			name:  "single remote",
			input: "origin\thttps://github.com/user/repo.git (fetch)\norigin\thttps://github.com/user/repo.git (push)\n",
			expected: []gitRemoteEntry{
				{Name: "origin", FetchURL: "https://github.com/user/repo.git", PushURL: "https://github.com/user/repo.git"},
			},
		},
		{
			name: "multiple remotes",
			input: "origin\thttps://github.com/user/repo.git (fetch)\n" +
				"origin\thttps://github.com/user/repo.git (push)\n" +
				"upstream\thttps://github.com/org/repo.git (fetch)\n" +
				"upstream\thttps://github.com/org/repo.git (push)\n",
			expected: []gitRemoteEntry{
				{Name: "origin", FetchURL: "https://github.com/user/repo.git", PushURL: "https://github.com/user/repo.git"},
				{Name: "upstream", FetchURL: "https://github.com/org/repo.git", PushURL: "https://github.com/org/repo.git"},
			},
		},
		{
			name: "different fetch and push URLs",
			input: "origin\thttps://github.com/user/repo.git (fetch)\n" +
				"origin\tgit@github.com:user/repo.git (push)\n",
			expected: []gitRemoteEntry{
				{Name: "origin", FetchURL: "https://github.com/user/repo.git", PushURL: "git@github.com:user/repo.git"},
			},
		},
		{
			name:  "ssh URL",
			input: "origin\tgit@github.com:user/repo.git (fetch)\norigin\tgit@github.com:user/repo.git (push)\n",
			expected: []gitRemoteEntry{
				{Name: "origin", FetchURL: "git@github.com:user/repo.git", PushURL: "git@github.com:user/repo.git"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseGitRemoteOutput(tt.input)
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %d entries, got %d: %+v", len(tt.expected), len(got), got)
			}
			for i, want := range tt.expected {
				g := got[i]
				if g.Name != want.Name {
					t.Errorf("[%d] Name: got %q, want %q", i, g.Name, want.Name)
				}
				if g.FetchURL != want.FetchURL {
					t.Errorf("[%d] FetchURL: got %q, want %q", i, g.FetchURL, want.FetchURL)
				}
				if g.PushURL != want.PushURL {
					t.Errorf("[%d] PushURL: got %q, want %q", i, g.PushURL, want.PushURL)
				}
			}
		})
	}
}

func TestParseGitRemoteNames(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:     "empty output",
			input:    "",
			expected: []string{},
		},
		{
			name:     "single remote",
			input:    "origin\n",
			expected: []string{"origin"},
		},
		{
			name:     "multiple remotes",
			input:    "origin\nupstream\nfork\n",
			expected: []string{"origin", "upstream", "fork"},
		},
		{
			name:     "ignores blank lines",
			input:    "\norigin\n\nupstream\n",
			expected: []string{"origin", "upstream"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseGitRemoteNames(tt.input)
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %d remotes, got %d: %+v", len(tt.expected), len(got), got)
			}
			for i, want := range tt.expected {
				if got[i] != want {
					t.Errorf("[%d] remote: got %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

func TestParseGitBranchRefs(t *testing.T) {
	input := strings.Join([]string{
		"refs/heads/main\tmain\tabc123\torigin/main",
		"refs/heads/origin/local\torigin/local\tdef456\t",
		"refs/remotes/origin/HEAD\torigin/HEAD\tabc123\t",
		"refs/remotes/origin/main\torigin/main\tabc123\t",
		"refs/remotes/upstream/feature/api\tupstream/feature/api\tfed789\t",
	}, "\n")

	got := parseGitBranchRefs(input, "main", []string{"origin", "upstream"})
	if len(got) != 4 {
		t.Fatalf("expected 4 branches, got %d: %+v", len(got), got)
	}

	if got[0].Name != "main" || !got[0].Current || got[0].Remote || got[0].Upstream != "origin/main" {
		t.Fatalf("unexpected local main branch: %+v", got[0])
	}
	if got[1].Name != "origin/local" || got[1].Remote {
		t.Fatalf("local branch with remote-like prefix should stay local: %+v", got[1])
	}
	if got[2].Name != "origin/main" || !got[2].Remote || got[2].RemoteName != "origin" || got[2].RemoteBranch != "main" {
		t.Fatalf("unexpected origin remote branch: %+v", got[2])
	}
	if got[3].Name != "upstream/feature/api" || !got[3].Remote || got[3].RemoteName != "upstream" || got[3].RemoteBranch != "feature/api" {
		t.Fatalf("unexpected upstream remote branch: %+v", got[3])
	}
}

func TestGitLogArgs(t *testing.T) {
	tests := []struct {
		name        string
		count       string
		allBranches bool
		expected    []string
	}{
		{
			name:        "current branch log",
			count:       "50",
			allBranches: false,
			expected:    []string{"log", "--topo-order", "--format=%H%n%h%n%P%n%an%n%ae%n%at%n%s", "-n", "50"},
		},
		{
			name:        "all branches log",
			count:       "200",
			allBranches: true,
			expected:    []string{"log", "--topo-order", "--format=%H%n%h%n%P%n%an%n%ae%n%at%n%s", "-n", "200", "--all"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gitLogArgs(tt.count, tt.allBranches)
			if len(got) != len(tt.expected) {
				t.Fatalf("expected %d args, got %d: %+v", len(tt.expected), len(got), got)
			}
			for i, want := range tt.expected {
				if got[i] != want {
					t.Errorf("[%d] arg: got %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

func TestParseGitLogOutput(t *testing.T) {
	input := "aaa111\naaa111\nbbb222 ccc333\nAda Lovelace\nada@example.com\n1710000000\nMerge feature\n" +
		"bbb222\nbbb222\n\nGrace Hopper\ngrace@example.com\n1709990000\nInitial commit\n"

	got := parseGitLogOutput(input)
	if len(got) != 2 {
		t.Fatalf("expected 2 commits, got %d: %+v", len(got), got)
	}

	if got[0].Hash != "aaa111" || got[0].ShortHash != "aaa111" || got[0].Message != "Merge feature" {
		t.Fatalf("unexpected first commit: %+v", got[0])
	}
	if len(got[0].Parents) != 2 || got[0].Parents[0] != "bbb222" || got[0].Parents[1] != "ccc333" {
		t.Fatalf("unexpected parents for first commit: %+v", got[0].Parents)
	}
	if len(got[1].Parents) != 0 {
		t.Fatalf("expected root commit to have no parents, got %+v", got[1].Parents)
	}
}

func TestParseSSHHostKeyPrompt(t *testing.T) {
	tests := []struct {
		name        string
		output      string
		wantHost    string
		wantKeyType string
		wantFP      string
		wantPrompt  bool
	}{
		{
			name: "standard host",
			output: "The authenticity of host 'git.example.com (203.0.113.10)' can't be established.\n" +
				"ED25519 key fingerprint is SHA256:abc123/def456.\n" +
				"Are you sure you want to continue connecting (yes/no/[fingerprint])?",
			wantHost:    "git.example.com",
			wantKeyType: "ED25519",
			wantFP:      "SHA256:abc123/def456",
			wantPrompt:  true,
		},
		{
			name: "custom port host",
			output: "The authenticity of host '[git.example.com]:2222 ([203.0.113.10]:2222)' can't be established.\n" +
				"ECDSA key fingerprint is SHA256:xyz789.\n",
			wantHost:    "[git.example.com]:2222",
			wantKeyType: "ECDSA",
			wantFP:      "SHA256:xyz789",
			wantPrompt:  true,
		},
		{
			name:       "unrelated git failure",
			output:     "fatal: not a git repository",
			wantPrompt: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseSSHHostKeyPrompt(tt.output)
			if !tt.wantPrompt {
				if got != nil {
					t.Fatalf("expected no prompt, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected prompt, got nil")
			}
			if got.Host != tt.wantHost || got.KeyType != tt.wantKeyType || got.Fingerprint != tt.wantFP {
				t.Fatalf("unexpected prompt: %+v", got)
			}
			if got.RawOutput == "" {
				t.Fatal("expected raw output to be preserved")
			}
		})
	}
}

func TestParseSSHHostTarget(t *testing.T) {
	tests := []struct {
		name      string
		host      string
		scanHost  string
		port      string
		knownHost string
		wantErr   bool
	}{
		{
			name:      "plain host",
			host:      "git.example.com",
			scanHost:  "git.example.com",
			knownHost: "git.example.com",
		},
		{
			name:      "custom port",
			host:      "[git.example.com]:2222",
			scanHost:  "git.example.com",
			port:      "2222",
			knownHost: "[git.example.com]:2222",
		},
		{name: "flag injection", host: "-oProxyCommand=bad", wantErr: true},
		{name: "space", host: "git example.com", wantErr: true},
		{name: "bad port", host: "[git.example.com]:99999", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSSHHostTarget(tt.host)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if got.ScanHost != tt.scanHost || got.Port != tt.port || got.KnownHost != tt.knownHost {
				t.Fatalf("unexpected target: %+v", got)
			}
		})
	}
}

func TestParseGitSSHRemoteTarget(t *testing.T) {
	tests := []struct {
		name      string
		remoteURL string
		scanHost  string
		port      string
		knownHost string
		wantOK    bool
	}{
		{
			name:      "scp-like git remote",
			remoteURL: "git@git.example.com:org/repo.git",
			scanHost:  "git.example.com",
			knownHost: "git.example.com",
			wantOK:    true,
		},
		{
			name:      "ssh url",
			remoteURL: "ssh://git@git.example.com/org/repo.git",
			scanHost:  "git.example.com",
			knownHost: "git.example.com",
			wantOK:    true,
		},
		{
			name:      "ssh url with custom port",
			remoteURL: "ssh://git@git.example.com:2222/org/repo.git",
			scanHost:  "git.example.com",
			port:      "2222",
			knownHost: "[git.example.com]:2222",
			wantOK:    true,
		},
		{
			name:      "git ssh url with custom port",
			remoteURL: "git+ssh://git@git.example.com:2222/org/repo.git",
			scanHost:  "git.example.com",
			port:      "2222",
			knownHost: "[git.example.com]:2222",
			wantOK:    true,
		},
		{
			name:      "https remote ignored",
			remoteURL: "https://git.example.com/org/repo.git",
			wantOK:    false,
		},
		{
			name:      "flag-like remote ignored",
			remoteURL: "-oProxyCommand=bad",
			wantOK:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseGitSSHRemoteTarget(tt.remoteURL)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v, target=%+v", ok, tt.wantOK, got)
			}
			if !tt.wantOK {
				return
			}
			if got.ScanHost != tt.scanHost || got.Port != tt.port || got.KnownHost != tt.knownHost {
				t.Fatalf("unexpected target: %+v", got)
			}
		})
	}
}

func TestIsSSHHostKeyVerificationFailure(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{
			name: "host key verification failed",
			out:  "Host key verification failed.\nfatal: Could not read from remote repository.",
			want: true,
		},
		{
			name: "case insensitive",
			out:  "host key verification failed",
			want: true,
		},
		{
			name: "unrelated auth failure",
			out:  "Permission denied (publickey).",
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSSHHostKeyVerificationFailure(tt.out); got != tt.want {
				t.Fatalf("isSSHHostKeyVerificationFailure() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGitCommandIsNonInteractive(t *testing.T) {
	cmd := gitCommand(context.Background(), "pull")

	if cmd.Dir != workspaceRoot {
		t.Fatalf("Dir = %q, want %q", cmd.Dir, workspaceRoot)
	}

	env := map[string]string{}
	for _, entry := range cmd.Env {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}

	want := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_SSH_COMMAND":     gitSSHCommand,
		"GIT_MERGE_AUTOEDIT":  "no",
		"GIT_EDITOR":          "true",
	}
	for key, value := range want {
		if got := env[key]; got != value {
			t.Fatalf("%s = %q, want %q", key, got, value)
		}
	}
}

func TestValidateGitCommitHash(t *testing.T) {
	tests := []struct {
		name    string
		hash    string
		wantErr bool
	}{
		{name: "short sha", hash: "abc1234", wantErr: false},
		{name: "full sha", hash: "0123456789abcdef0123456789abcdef01234567", wantErr: false},
		{name: "empty", hash: "", wantErr: true},
		{name: "too short", hash: "abc123", wantErr: true},
		{name: "flag-like", hash: "-abc1234", wantErr: true},
		{name: "non hex", hash: "abc123g", wantErr: true},
		{name: "too long", hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateGitCommitHash(tt.hash)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
		})
	}
}

func TestParseGitCommitFilesOutput(t *testing.T) {
	input := "M\tREADME.md\n" +
		"A\tnew.go\n" +
		"D\told.go\n" +
		"R100\told/name.go\tnew/name.go\n" +
		"C075\tsrc/base.go\tsrc/copy.go\n"

	got := parseGitCommitFilesOutput(input)
	expected := []gitCommitFileEntry{
		{Path: "README.md", Status: "modified"},
		{Path: "new.go", Status: "added"},
		{Path: "old.go", Status: "deleted"},
		{Path: "new/name.go", OldPath: "old/name.go", Status: "renamed"},
		{Path: "src/copy.go", OldPath: "src/base.go", Status: "copied"},
	}

	if len(got) != len(expected) {
		t.Fatalf("expected %d files, got %d: %+v", len(expected), len(got), got)
	}
	for i, want := range expected {
		if got[i].Path != want.Path {
			t.Errorf("[%d] Path: got %q, want %q", i, got[i].Path, want.Path)
		}
		if got[i].OldPath != want.OldPath {
			t.Errorf("[%d] OldPath: got %q, want %q", i, got[i].OldPath, want.OldPath)
		}
		if got[i].Status != want.Status {
			t.Errorf("[%d] Status: got %q, want %q", i, got[i].Status, want.Status)
		}
	}
}

func TestDeleteBranchAsksBeforeLosingUnmergedCommits(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "a.txt", "a")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "b.txt", "b")
	runGit(t, repo, "checkout", "-q", "main")
	withWorkspaceRoot(t, repo)

	// The IDE offers to delete the branch anyway, and shows what git said.
	if res := doGitAction(t, `{"action":"delete-branch","branch":"feature"}`); res.Success ||
		res.Outcome != outcomeFailed || res.Reason != reasonNotFullyMerged || !strings.Contains(res.Output, "not fully merged") {
		t.Fatalf("delete-branch of an unmerged branch: %+v", res)
	}
	runGit(t, repo, "rev-parse", "--verify", "refs/heads/feature")

	// A request that names too little, or too much, is refused in the
	// action's own words.
	if res := doGitAction(t, `{"action":"force-delete-branch","branch":"feature","remote":"origin"}`); res.Outcome != outcomeRefused ||
		res.Reason != "" || res.Error != "only a local branch can be force-deleted" {
		t.Fatalf("force-delete-branch of a remote branch: %+v", res)
	}
	runGit(t, repo, "rev-parse", "--verify", "refs/heads/feature")

	if res := doGitAction(t, `{"action":"force-delete-branch","branch":"feature"}`); !res.Success {
		t.Fatalf("force-delete-branch: %+v", res)
	}
	if got := runGit(t, repo, "branch", "--list", "feature"); got != "" {
		t.Fatalf("feature still exists: %q", got)
	}
}

// Git compares a branch it deletes with the branch it tracks rather than
// with HEAD, so one HEAD has but its upstream lacks is unmerged, and the IDE
// asks before deleting it.
func TestDeleteBranchComparesWithItsUpstream(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "a.txt", "a")
	runGit(t, repo, "branch", "old")
	commitFile(t, repo, "c.txt", "c")
	runGit(t, repo, "branch", "stale")
	runGit(t, repo, "branch", "--set-upstream-to=old", "stale")
	withWorkspaceRoot(t, repo)

	if res := postGitAction(t, `{"action":"delete-branch","branch":"stale"}`); res["outcome"] != outcomeFailed || res["reason"] != reasonNotFullyMerged {
		t.Fatalf("delete-branch of a branch its upstream lacks: %v", res)
	}
	runGit(t, repo, "rev-parse", "--verify", "refs/heads/stale")
}

// The IDE offers to delete a branch anyway only when git refused it for its
// unmerged commits alone: deleting it anyway couldn't fix anything else.
func TestDeleteBranchSaysUnmergedOnlyWhenForcingWouldWork(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "a.txt", "a")
	runGit(t, repo, "checkout", "-q", "-b", "elsewhere")
	commitFile(t, repo, "b.txt", "b")
	// An unmerged branch whose name starts with the deleted one's and a
	// slash, which a ref pattern matches too.
	runGit(t, repo, "branch", "gone/child")
	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "worktree", "add", "-q", filepath.Join(t.TempDir(), "wt"), "elsewhere")
	withWorkspaceRoot(t, repo)

	for _, tt := range []struct{ name, branch string }{
		{"a branch already deleted, from a stale list", "gone"},
		{"an unmerged branch another worktree has checked out", "elsewhere"},
	} {
		res := postGitAction(t, `{"action":"delete-branch","branch":"`+tt.branch+`"}`)
		if res["outcome"] != outcomeFailed || res["reason"] != nil {
			t.Errorf("%s: %v", tt.name, res)
		}
	}
	if res := postGitAction(t, `{"action":"delete-branch","branch":"gone/child"}`); res["reason"] != reasonNotFullyMerged {
		t.Fatalf("delete-branch of an unmerged branch: %v", res)
	}
}

// A rebase that has stopped holds the branch it rebases, which git won't
// delete merged or not.
func TestDeleteBranchBeingRebasedIsNotUnmerged(t *testing.T) {
	conflictingRepo(t)
	if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped {
		t.Fatalf("rebase: %+v", res)
	}
	if res := doGitAction(t, `{"action":"delete-branch","branch":"feature"}`); res.Outcome != outcomeFailed || res.Reason != "" {
		t.Fatalf("delete-branch of the branch being rebased: %+v", res)
	}
}

// conflictingRepo makes a repo checked out on feature, whose two commits
// change a.txt, which main's newer commit conflicts with, and add b.txt.
func conflictingRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	commitFile(t, repo, "a.txt", "base\n")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "a.txt", "feature\n")
	commitFile(t, repo, "b.txt", "b\n")
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "a.txt", "main\n")
	runGit(t, repo, "checkout", "-q", "feature")
	withWorkspaceRoot(t, repo)
	return repo
}

// postGitAction runs body's action to its end, and returns its result as
// its JSON says it.
func postGitAction(t *testing.T, body string) map[string]any {
	t.Helper()
	data, err := json.Marshal(doGitAction(t, body))
	if err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("decoding %s: %v", data, err)
	}
	return res
}

type testGitStatus struct {
	Branch    string            `json:"branch"`
	Head      *string           `json:"head"`
	Files     []gitStatusEntry  `json:"files"`
	Operation *gitOperation     `json:"operation"`
	Blocked   map[string]string `json:"blocked"`
	Busy      *gitBusy          `json:"busy"`
	Jobs      []gitJobView      `json:"jobs"`
}

func readGitStatus(t *testing.T) testGitStatus {
	t.Helper()
	rec := httptest.NewRecorder()
	handleGitStatus(rec, httptest.NewRequest(http.MethodGet, "/api/git/status", nil))
	var st testGitStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decoding status %s: %v", rec.Body, err)
	}
	return st
}

// Status lists the jobs running where there is no repo too. Devpad takes a
// status that lists none, not even an empty list, for an agent from before
// jobs, and runs no action on it: Initialize and Clone would be refused in
// the one place they are for.
func TestStatusListsJobsWhereThereIsNoRepo(t *testing.T) {
	withWorkspaceRoot(t, t.TempDir())
	rec := httptest.NewRecorder()
	handleGitStatus(rec, httptest.NewRequest(http.MethodGet, "/api/git/status", nil))
	var st struct {
		IsRepo bool            `json:"isRepo"`
		Jobs   json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decoding status %s: %v", rec.Body, err)
	}
	if st.IsRepo || string(st.Jobs) != "[]" {
		t.Fatalf("status with no repo: %s", rec.Body)
	}

	if res := doGitAction(t, `{"action":"init"}`); res.Outcome != outcomeDone {
		t.Fatalf("init: %+v", res)
	}
	if st := readGitStatus(t); st.Jobs == nil || len(st.Jobs) != 0 {
		t.Fatalf("status once there is a repo lists %+v", st.Jobs)
	}
}

func TestRebaseStopsOnAConflictUntilContinued(t *testing.T) {
	repo := conflictingRepo(t)
	mainTip := runGit(t, repo, "rev-parse", "main")

	if res := postGitAction(t, `{"action":"rebase","branch":"main"}`); res["success"] != false || res["outcome"] != outcomeStopped || res["reloadFiles"] != true {
		t.Fatalf("rebase onto a conflicting main: %v", res)
	}
	st := readGitStatus(t)
	if want := (gitOperation{Kind: "rebase", Branch: "feature", Step: 1, Total: 2}); st.Operation == nil || *st.Operation != want {
		t.Fatalf("operation = %+v, want %+v", st.Operation, want)
	}
	if want := []gitStatusEntry{{Path: "a.txt", StatusCode: "UU", Status: "conflicted"}}; len(st.Files) != 1 || st.Files[0] != want[0] {
		t.Fatalf("files = %+v, want %+v", st.Files, want)
	}
	// Picking the conflicted file shows its markers against HEAD.
	if diff, err := gitWorkingFileDiff(context.Background(), "a.txt", false); err != nil || diff.OldContent != "main\n" || !strings.Contains(diff.NewContent, "<<<<<<<") {
		t.Fatalf("diff of the conflicted file: %+v, %v", diff, err)
	}

	// Nothing goes on while a path is still unmerged.
	if res := postGitAction(t, `{"action":"rebase-continue"}`); res["outcome"] != outcomeRefused || res["reason"] != reasonConflictsUnresolved {
		t.Fatalf("rebase-continue with a conflict left: %v", res)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("both\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := postGitAction(t, `{"action":"stage","files":["a.txt"]}`); res["success"] != true {
		t.Fatalf("stage: %v", res)
	}
	if res := postGitAction(t, `{"action":"rebase-continue"}`); res["success"] != true || res["outcome"] != outcomeDone {
		t.Fatalf("rebase-continue: %v", res)
	}

	st = readGitStatus(t)
	if st.Operation != nil || st.Branch != "feature" || len(st.Files) != 0 {
		t.Fatalf("after the rebase: %+v", st)
	}
	if got := runGit(t, repo, "rev-parse", "feature~2"); got != mainTip {
		t.Fatalf("feature~2 = %s, want main's tip %s", got, mainTip)
	}
	if got := runGit(t, repo, "show", "feature:a.txt"); got != "both" {
		t.Fatalf("a.txt = %q, want the resolution", got)
	}
	// Continuing keeps the commit's own message.
	if got := runGit(t, repo, "log", "-1", "--format=%s", "feature~1"); got != "add a.txt" {
		t.Fatalf("message = %q", got)
	}
}

// A conflicted file is compared with HEAD's side, which a file HEAD deleted
// or never had lacks, and the work tree may lack it too: each still has a
// diff.
func TestDiffOfAConflictedFileOneSideLacks(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	// Enough lines for git to see a rename.
	renamed := "one\ntwo\nthree\nfour\nfive\n"
	commitFile(t, repo, "ours-gone.txt", "base\n")
	commitFile(t, repo, "theirs-gone.txt", "base\n")
	commitFile(t, repo, "renamed.txt", renamed)
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "ours-gone.txt", "feature\n")
	runGit(t, repo, "rm", "-q", "theirs-gone.txt")
	runGit(t, repo, "mv", "renamed.txt", "theirs name.txt")
	runGit(t, repo, "commit", "-q", "-m", "feature")
	runGit(t, repo, "checkout", "-q", "main")
	runGit(t, repo, "rm", "-q", "ours-gone.txt")
	commitFile(t, repo, "theirs-gone.txt", "main\n")
	runGit(t, repo, "mv", "renamed.txt", "ours name.txt")
	runGit(t, repo, "commit", "-q", "-m", "main")
	withWorkspaceRoot(t, repo)
	if res := doGitAction(t, `{"action":"merge","branch":"feature"}`); res.Outcome != outcomeStopped {
		t.Fatalf("merge: %+v", res)
	}

	codes := map[string]string{}
	for _, f := range readGitStatus(t).Files {
		if f.Status == "conflicted" {
			codes[f.Path] = f.StatusCode
		}
	}
	for _, tt := range []struct{ code, path, old, new string }{
		{"DU", "ours-gone.txt", "", "feature\n"},
		{"UD", "theirs-gone.txt", "main\n", "main\n"},
		{"AU", "ours name.txt", renamed, renamed},
		{"UA", "theirs name.txt", "", renamed},
		// Neither side has it, so what they both removed shows.
		{"DD", "renamed.txt", renamed, ""},
	} {
		if codes[tt.path] != tt.code {
			t.Fatalf("%s is %q, want %s: %v", tt.path, codes[tt.path], tt.code, codes)
		}
		diff, err := gitWorkingFileDiff(context.Background(), tt.path, false)
		if err != nil {
			t.Errorf("%s %s: %v", tt.code, tt.path, err)
			continue
		}
		if diff.Path != tt.path || diff.Status != "conflicted" || diff.OldContent != tt.old || diff.NewContent != tt.new {
			t.Errorf("%s %s: %+v", tt.code, tt.path, diff)
		}
	}

	// A file the user resolves by deleting it shows that it goes.
	if err := os.Remove(filepath.Join(repo, "ours-gone.txt")); err != nil {
		t.Fatal(err)
	}
	if diff, err := gitWorkingFileDiff(context.Background(), "ours-gone.txt", false); err != nil || diff.OldContent != "base\n" || diff.NewContent != "" {
		t.Errorf("a conflicted file deleted from the work tree: %+v, %v", diff, err)
	}
}

// Git won't go on with a rebase past changes not staged, and says it's the
// conflicts, so devpad refuses it with the reason itself.
func TestRebaseContinueWaitsForUnstagedChanges(t *testing.T) {
	repo := conflictingRepo(t)
	postGitAction(t, `{"action":"rebase","branch":"main"}`)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("both\n")
	postGitAction(t, `{"action":"stage","files":["a.txt"]}`)
	write("both, better\n")

	if st := readGitStatus(t); st.Blocked["rebase-continue"] != reasonUnstagedChanges {
		t.Fatalf("blocked = %v", st.Blocked)
	}
	if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonUnstagedChanges {
		t.Fatalf("rebase-continue with a change not staged: %+v", res)
	}
	postGitAction(t, `{"action":"stage","files":["a.txt"]}`)
	if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
		t.Fatalf("rebase-continue: %+v", res)
	}
	if got := runGit(t, repo, "show", "feature:a.txt"); got != "both, better" {
		t.Fatalf("a.txt = %q", got)
	}
}

// interactiveRebase runs an interactive rebase in the workspace repo, its
// list of steps changed by sequenceEditor, and returns what it stopped as.
func interactiveRebase(t *testing.T, sequenceEditor string, args ...string) *gitOperation {
	t.Helper()
	cmd := exec.Command("git", append([]string{"rebase", "-i"}, args...)...)
	cmd.Dir = workspaceRoot
	cmd.Env = append(os.Environ(), "GIT_SEQUENCE_EDITOR="+sequenceEditor, "GIT_EDITOR=true")
	// An exec that fails or a conflict ends the command with an error.
	out, _ := cmd.CombinedOutput()
	st := readGitStatus(t)
	if st.Operation == nil {
		t.Fatalf("the rebase didn't stop: %s", out)
	}
	return st.Operation
}

func writeWorkspaceFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(workspaceRoot, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// linearRepo makes a repo on main whose four commits each set a.txt to
// their number, so that reordering them conflicts.
func linearRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	for _, content := range []string{"1\n", "2\n", "3\n", "4\n"} {
		commitFile(t, repo, "a.txt", content)
	}
	withWorkspaceRoot(t, repo)
	return repo
}

// fixupEarly is a sequence editor for the last three commits of linearRepo:
// the last becomes a fixup of the first, before the second it was made on.
const fixupEarly = "sed -i -e '3s/^pick/fixup/' -e '2{h;d}' -e '3{G}'"

// A rebase stopped with no commit half-applied says so: there is nothing to
// resolve, and git's skip would leave no commit out.
func TestRebasePausedBetweenCommits(t *testing.T) {
	for _, tt := range []struct {
		name, editor string
		paused       bool
	}{
		{"an edit", "sed -i '1s/^pick/edit/'", true},
		{"a break", "sed -i '1a break'", true},
		{"an exec that failed", "sed -i '1a exec false'", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			branchedRepo(t)
			if op := interactiveRebase(t, tt.editor, "HEAD~1"); op.Kind != "rebase" || op.Paused != tt.paused {
				t.Fatalf("operation = %+v", op)
			}
		})
	}

	t.Run("a conflict, resolved or not", func(t *testing.T) {
		repo := conflictingRepo(t)
		if op := interactiveRebase(t, "true", "main"); op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		runGit(t, repo, "checkout", "--theirs", "a.txt")
		runGit(t, repo, "add", "a.txt")
		if op := readGitStatus(t).Operation; op == nil || op.Paused {
			t.Fatalf("operation once resolved = %+v", op)
		}
	})

	t.Run("a conflict, then an edit", func(t *testing.T) {
		repo := conflictingRepo(t)
		interactiveRebase(t, "sed -i '2s/^pick/edit/'", "main")
		runGit(t, repo, "checkout", "--theirs", "a.txt")
		runGit(t, repo, "add", "a.txt")
		res := doGitAction(t, `{"action":"rebase-continue"}`)
		if want := (gitOperation{Kind: "rebase", Branch: "feature", Step: 2, Total: 2, Paused: true}); res.Outcome != outcomeStopped || res.Operation == nil || *res.Operation != want {
			t.Fatalf("rebase-continue to an edit: %+v, operation %+v", res, res.Operation)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone || res.Operation != nil {
			t.Fatalf("rebase-continue past the edit: %+v", res)
		}
	})

	t.Run("an untracked file in a commit's way", func(t *testing.T) {
		repo := branchedRepo(t)
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "rm", "-q", "c.txt")
		runGit(t, repo, "commit", "-q", "-m", "drop c.txt")
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "m.txt", "m\n")
		runGit(t, repo, "checkout", "-q", "feature")
		inTheWay := filepath.Join(repo, "c.txt")
		if err := os.WriteFile(inTheWay, []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res := doGitAction(t, `{"action":"rebase","branch":"main"}`)
		if res.Success || res.Outcome != outcomeStopped || res.Operation == nil || !res.Operation.Paused {
			t.Fatalf("rebase: %+v, operation %+v", res, res.Operation)
		}
		// Moved away, the commit is tried again.
		if err := os.Remove(inTheWay); err != nil {
			t.Fatal(err)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := runGit(t, repo, "log", "--format=%s", "main..feature"); got != "drop c.txt\nadd c.txt\nadd b.txt" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})

	t.Run("a fixup that conflicts, resolved or not", func(t *testing.T) {
		repo := linearRepo(t)
		if op := interactiveRebase(t, fixupEarly, "HEAD~3"); op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		runGit(t, repo, "checkout", "--theirs", "a.txt")
		runGit(t, repo, "add", "a.txt")
		if op := readGitStatus(t).Operation; op == nil || op.Paused {
			t.Fatalf("operation once resolved = %+v", op)
		}
		// Committed by hand, it is no longer half-applied.
		runGit(t, repo, "commit", "-q", "-m", "by hand")
		if op := readGitStatus(t).Operation; op == nil || !op.Paused {
			t.Fatalf("operation once committed = %+v", op)
		}
	})

	t.Run("a conflict resolved to nothing", func(t *testing.T) {
		repo := conflictingRepo(t)
		interactiveRebase(t, "true", "main")
		runGit(t, repo, "checkout", "--ours", "a.txt")
		runGit(t, repo, "add", "a.txt")
		if st := readGitStatus(t); len(st.Files) != 0 || st.Operation == nil || st.Operation.Paused {
			t.Fatalf("status = %+v", st)
		}
	})

	t.Run("a conflict committed by hand", func(t *testing.T) {
		repo := conflictingRepo(t)
		interactiveRebase(t, "true", "main")
		runGit(t, repo, "checkout", "--theirs", "a.txt")
		runGit(t, repo, "add", "a.txt")
		runGit(t, repo, "commit", "-q", "-m", "by hand")
		if op := readGitStatus(t).Operation; op == nil || !op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		// Nor is there a commit to leave out once there is more to commit.
		writeWorkspaceFile(t, "c.txt", "c\n")
		runGit(t, repo, "add", "c.txt")
		if op := readGitStatus(t).Operation; op == nil || !op.Paused {
			t.Fatalf("operation with more staged = %+v", op)
		}
		runGit(t, repo, "rm", "-q", "-f", "c.txt")
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := runGit(t, repo, "log", "--format=%s", "main..feature"); got != "add b.txt\nby hand" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})

	t.Run("a commit that became empty, until committed by hand", func(t *testing.T) {
		repo := conflictingRepo(t)
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "a.txt", "feature\n")
		runGit(t, repo, "checkout", "-q", "feature")
		// A commit that stays empty stops an interactive rebase.
		if op := interactiveRebase(t, "true", "--reapply-cherry-picks", "main"); op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		runGit(t, repo, "commit", "-q", "--allow-empty", "-m", "by hand")
		if op := readGitStatus(t).Operation; op == nil || !op.Paused {
			t.Fatalf("operation once committed = %+v", op)
		}
	})

	// The commit is made before its new message is asked for.
	t.Run("a reword whose hook failed", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "checkout", "-q", "feature")
		hook := filepath.Join(repo, ".git", "hooks", "commit-msg")
		if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if op := interactiveRebase(t, "sed -i '1s/^pick/reword/'", "main"); !op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		if got := runGit(t, repo, "log", "-1", "--format=%s"); got != "add b.txt" {
			t.Fatalf("HEAD is %q", got)
		}
	})

	t.Run("a merge step that conflicts, resolved or not", func(t *testing.T) {
		repo := mergeStepRepo(t)
		if op := interactiveRebase(t, "sed -i '1a merge side'", "HEAD~1"); op.Paused {
			t.Fatalf("operation = %+v", op)
		}
		writeWorkspaceFile(t, "a.txt", "both\n")
		runGit(t, repo, "add", "a.txt")
		// Skipping it still leaves the merge out.
		if op := readGitStatus(t).Operation; op == nil || op.Paused {
			t.Fatalf("operation once resolved = %+v", op)
		}
		runGit(t, repo, "commit", "-q", "-m", "by hand")
		if op := readGitStatus(t).Operation; op == nil || !op.Paused {
			t.Fatalf("operation once committed = %+v", op)
		}
	})

	t.Run("Continue reaching a merge step that conflicts", func(t *testing.T) {
		repo := mergeStepRepo(t)
		interactiveRebase(t, "sed -i '1a break\\nmerge side'", "HEAD~1")
		res := doGitAction(t, `{"action":"rebase-continue"}`)
		if want := (gitOperation{Kind: "rebase", Branch: "main", Step: 3, Total: 3}); res.Outcome != outcomeStopped || res.Operation == nil || *res.Operation != want {
			t.Fatalf("rebase-continue: %+v, operation %+v", res, res.Operation)
		}
		if res := doGitAction(t, `{"action":"rebase-skip"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-skip: %+v", res)
		}
		if got := runGit(t, repo, "log", "-1", "--format=%s", "main"); got != "add c.txt" {
			t.Fatalf("main's tip is %q, want the merge left out", got)
		}
	})

	t.Run("a merge step an untracked file is in the way of", func(t *testing.T) {
		repo := mergeStepRepo(t)
		runGit(t, repo, "checkout", "-q", "side")
		commitFile(t, repo, "new.txt", "new\n")
		runGit(t, repo, "checkout", "-q", "main")
		writeWorkspaceFile(t, "new.txt", "mine\n")
		if op := interactiveRebase(t, "sed -i '1a merge side'", "HEAD~1"); !op.Paused {
			t.Fatalf("operation = %+v", op)
		}
	})
}

// mergeStepRepo makes a repo on main, whose last two commits change a.txt,
// which side's one commit conflicts with, and add c.txt.
func mergeStepRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	commitFile(t, repo, "a.txt", "base\n")
	runGit(t, repo, "checkout", "-q", "-b", "side")
	commitFile(t, repo, "a.txt", "side\n")
	runGit(t, repo, "checkout", "-q", "main")
	commitFile(t, repo, "a.txt", "main\n")
	commitFile(t, repo, "c.txt", "c\n")
	withWorkspaceRoot(t, repo)
	return repo
}

// Git won't commit what's staged as it goes on from a stop with no commit to
// put it in, so the user commits it first, from Source Control or not.
func TestRebaseCommitsFirstWhereContinueWont(t *testing.T) {
	for _, tt := range []struct {
		name, editor, onto string
		// do gets from the stop to where Continue won't commit.
		do func(t *testing.T, repo string)
		// outcome is Continue's once the change is committed, and commits
		// what HEAD then has, newest first.
		outcome, commits string
	}{
		{"a break", "sed -i '1a break'", "HEAD~2", nil,
			outcomeDone, "add a.txt\nfix\nadd a.txt\nadd a.txt\nadd a.txt"},
		{"an exec that failed", "sed -i '1a exec false'", "HEAD~2", nil,
			outcomeDone, "add a.txt\nfix\nadd a.txt\nadd a.txt\nadd a.txt"},
		{"an edit with a commit of the user's own", "sed -i '1s/^pick/edit/'", "HEAD~2", func(t *testing.T, repo string) {
			commitFile(t, repo, "b.txt", "b\n")
		}, outcomeDone, "add a.txt\nfix\nadd b.txt\nadd a.txt\nadd a.txt\nadd a.txt"},
		{"an edit being split", "sed -i '1s/^pick/edit/'", "HEAD~2", func(t *testing.T, repo string) {
			runGit(t, repo, "reset", "-q", "HEAD~1")
		}, outcomeDone, "add a.txt\nfix\nadd a.txt\nadd a.txt"},
		// The commit the fixup went before conflicts in its turn.
		{"a fixup committed by hand", fixupEarly, "HEAD~3", func(t *testing.T, repo string) {
			runGit(t, repo, "checkout", "--theirs", "a.txt")
			runGit(t, repo, "add", "a.txt")
			runGit(t, repo, "commit", "-q", "-m", "by hand")
		}, outcomeStopped, "fix\nby hand\nadd a.txt\nadd a.txt"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := linearRepo(t)
			interactiveRebase(t, tt.editor, tt.onto)
			if tt.do != nil {
				tt.do(t, repo)
			}
			if st := readGitStatus(t); st.Blocked["commit"] != "" || !st.Operation.CommitFirst || !st.Operation.Paused {
				t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
			}

			// A change goes on uncommitted neither before it is staged nor
			// after.
			refused := func(when string) {
				t.Helper()
				if st := readGitStatus(t); st.Blocked["rebase-continue"] != reasonDirtyWorktree {
					t.Fatalf("blocked with a change %s = %v", when, st.Blocked)
				}
				if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonDirtyWorktree {
					t.Fatalf("rebase-continue with a change %s: %+v", when, res)
				}
			}
			was, err := os.ReadFile(filepath.Join(repo, "a.txt"))
			if err != nil {
				t.Fatal(err)
			}
			writeWorkspaceFile(t, "a.txt", "fixed\n")
			refused("not staged")
			writeWorkspaceFile(t, "a.txt", string(was))
			writeWorkspaceFile(t, "fix.txt", "fix\n")
			doGitAction(t, `{"action":"stage"}`)
			refused("staged")

			if res := doGitAction(t, `{"action":"commit","message":"fix"}`); res.Outcome != outcomeDone || res.Commit == "" {
				t.Fatalf("commit: %+v", res)
			}
			if st := readGitStatus(t); st.Blocked["rebase-continue"] != "" {
				t.Fatalf("blocked once committed = %v", st.Blocked)
			}
			if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != tt.outcome {
				t.Fatalf("rebase-continue: %+v", res)
			}
			if got := runGit(t, repo, "log", "--format=%s"); got != tt.commits {
				t.Fatalf("commits:\n%s\nwant\n%s", got, tt.commits)
			}
		})
	}

	t.Run("not at an edit, whose changes Continue adds to its commit", func(t *testing.T) {
		repo := linearRepo(t)
		interactiveRebase(t, "sed -i '1s/^pick/edit/'", "HEAD~2")
		writeWorkspaceFile(t, "fix.txt", "fix\n")
		doGitAction(t, `{"action":"stage"}`)
		if st := readGitStatus(t); st.Blocked["commit"] != reasonOperationInProgress || st.Blocked["rebase-continue"] != "" {
			t.Fatalf("blocked = %v", st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := runGit(t, repo, "show", "--format=", "--name-only", "HEAD~1"); got != "a.txt\nfix.txt" {
			t.Fatalf("the edited commit changes %q", got)
		}
	})

	// A merge or cherry-pick that conflicts beside the rebase isn't a step of
	// its own: there is nothing to skip, and the user's commit finishes it.
	for _, tt := range []struct {
		name, editor, git string
		parents           int
	}{
		{"a merge that an exec ran", "sed -i '1a exec git merge side'", "", 2},
		{"a merge at an edit", "sed -i '1s/^pick/edit/'", "merge", 2},
		{"a cherry-pick at an edit", "sed -i '1s/^pick/edit/'", "cherry-pick", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := mergeStepRepo(t)
			interactiveRebase(t, tt.editor, "HEAD~1")
			if tt.git != "" {
				cmd := exec.Command("git", tt.git, "side")
				cmd.Dir = repo
				if out, err := cmd.CombinedOutput(); err == nil {
					t.Fatalf("git %s didn't conflict: %s", tt.git, out)
				}
			}
			st := readGitStatus(t)
			if !st.Operation.Paused || st.Blocked["commit"] != reasonConflictsUnresolved || st.Blocked["rebase-continue"] != reasonConflictsUnresolved {
				t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
			}
			writeWorkspaceFile(t, "a.txt", "both\n")
			doGitAction(t, `{"action":"stage","files":["a.txt"]}`)
			if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonDirtyWorktree {
				t.Fatalf("rebase-continue: %+v", res)
			}
			if res := doGitAction(t, `{"action":"commit","message":"resolved"}`); res.Outcome != outcomeDone {
				t.Fatalf("commit: %+v", res)
			}
			if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
				t.Fatalf("rebase-continue: %+v", res)
			}
			if got := strings.Fields(runGit(t, repo, "log", "-1", "--format=%s %p", "main")); got[0] != "resolved" || len(got) != 1+tt.parents {
				t.Fatalf("main's tip = %q, want %d parents", got, tt.parents)
			}
		})
	}
}

// Git neither counts a submodule's changes as ones a rebase would lose nor
// can stage its content, so only a submodule staged at another commit holds
// a rebase up.
func TestRebaseLeavesSubmodulesOutOfAccount(t *testing.T) {
	source := t.TempDir()
	runGit(t, source, "init", "-q", "-b", "main")
	commitFile(t, source, "s.txt", "1\n")
	commitFile(t, source, "s.txt", "2\n")
	withSubmodule := func(t *testing.T) string {
		t.Helper()
		repo := conflictingRepo(t)
		runGit(t, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "sub")
		runGit(t, repo, "commit", "-q", "-m", "add sub")
		return repo
	}

	for _, tt := range []struct {
		name   string
		change func(t *testing.T, repo string)
	}{
		{"its content", func(t *testing.T, repo string) { writeWorkspaceFile(t, "sub/s.txt", "changed\n") }},
		{"an untracked file in it", func(t *testing.T, repo string) { writeWorkspaceFile(t, "sub/new.txt", "new\n") }},
		{"its commit", func(t *testing.T, repo string) {
			runGit(t, filepath.Join(repo, "sub"), "checkout", "-q", "HEAD~1")
		}},
		{"its absence", func(t *testing.T, repo string) {
			if err := os.RemoveAll(filepath.Join(repo, "sub")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := withSubmodule(t)
			tt.change(t, repo)
			changed := false
			for _, f := range readGitStatus(t).Files {
				changed = changed || f.Path == "sub" && !f.Staged
			}
			if !changed {
				t.Fatal("status doesn't list the submodule as changed")
			}
			if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped {
				t.Fatalf("rebase: %+v", res)
			}
			writeWorkspaceFile(t, "a.txt", "both\n")
			doGitAction(t, `{"action":"stage","files":["a.txt"]}`)
			if st := readGitStatus(t); st.Blocked["rebase-continue"] != "" {
				t.Fatalf("blocked = %v", st.Blocked)
			}
			if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
				t.Fatalf("rebase-continue: %+v", res)
			}
		})
	}

	t.Run("but for a commit staged", func(t *testing.T) {
		repo := withSubmodule(t)
		runGit(t, filepath.Join(repo, "sub"), "checkout", "-q", "HEAD~1")
		runGit(t, repo, "add", "sub")
		if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeRefused || res.Reason != reasonDirtyWorktree {
			t.Fatalf("rebase: %+v", res)
		}
	})
}

// A rebase on git's apply backend goes on only by committing what's staged,
// so where nothing is, git rebase --continue fails and only its skip gets
// past the stop. Devpad's Continue does that for a commit made by hand, and
// never where it would leave one out.
func TestRebaseOnTheApplyBackend(t *testing.T) {
	// stopped rebases feature, whose first commit conflicts.
	stopped := func(t *testing.T) string {
		t.Helper()
		repo := conflictingRepo(t)
		runGit(t, repo, "config", "rebase.backend", "apply")
		if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped || res.Operation == nil || res.Operation.Paused {
			t.Fatalf("rebase: %+v, operation %+v", res, res.Operation)
		}
		return repo
	}
	resolve := func(t *testing.T, repo, content string) {
		t.Helper()
		writeWorkspaceFile(t, "a.txt", content)
		runGit(t, repo, "add", "a.txt")
	}
	commitByHand := func(t *testing.T) string {
		t.Helper()
		repo := stopped(t)
		resolve(t, repo, "both\n")
		runGit(t, repo, "commit", "-q", "-m", "by hand")
		return repo
	}
	commits := func(t *testing.T, repo string) string {
		t.Helper()
		return runGit(t, repo, "log", "--format=%s", "main..feature")
	}

	t.Run("a conflict resolved", func(t *testing.T) {
		repo := stopped(t)
		resolve(t, repo, "both\n")
		if st := readGitStatus(t); st.Operation == nil || st.Operation.Paused || st.Blocked["rebase-continue"] != "" || st.Blocked["rebase-skip"] != "" {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := commits(t, repo); got != "add b.txt\nadd a.txt" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})

	t.Run("a conflict committed by hand", func(t *testing.T) {
		repo := commitByHand(t)
		if st := readGitStatus(t); st.Operation == nil || !st.Operation.Paused || st.Blocked["rebase-skip"] != reasonNothingToSkip || st.Blocked["rebase-continue"] != "" {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-skip"}`); res.Outcome != outcomeRefused || res.Reason != reasonNothingToSkip {
			t.Fatalf("rebase-skip: %+v", res)
		}
		writeWorkspaceFile(t, "untracked.txt", "mine\n")
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone || !res.Success || res.Operation != nil {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := commits(t, repo); got != "add b.txt\nby hand" {
			t.Fatalf("feature's commits:\n%s", got)
		}
		if b, err := os.ReadFile(filepath.Join(repo, "untracked.txt")); err != nil || string(b) != "mine\n" {
			t.Fatalf("untracked.txt = %q, %v", b, err)
		}
	})

	t.Run("a conflict committed by hand, then more staged", func(t *testing.T) {
		repo := commitByHand(t)
		writeWorkspaceFile(t, "c.txt", "c\n")
		runGit(t, repo, "add", "c.txt")
		if st := readGitStatus(t); st.Operation == nil || !st.Operation.Paused || st.Blocked["rebase-continue"] != "" {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		// Git commits it with the message of the commit it stopped at.
		if got := commits(t, repo); got != "add b.txt\nadd a.txt\nby hand" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})

	// Git's skip resets what isn't committed.
	t.Run("a conflict committed by hand, then a change not staged", func(t *testing.T) {
		repo := commitByHand(t)
		writeWorkspaceFile(t, "a.txt", "both, better\n")
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonUnstagedChanges {
			t.Fatalf("rebase-continue: %+v", res)
		}
		// Nor does the action skip over a change made since it was checked.
		if out, err := actionRebaseContinue(context.Background(), gitActionRequest{}); err == nil {
			t.Fatalf("rebase went on: %s", out)
		}
		if b, err := os.ReadFile(filepath.Join(repo, "a.txt")); err != nil || string(b) != "both, better\n" {
			t.Fatalf("a.txt = %q, %v", b, err)
		}
	})

	// Skipping would drop the merge, which git has yet to commit.
	t.Run("a conflict committed by hand, then a merge resolved to nothing", func(t *testing.T) {
		repo := commitByHand(t)
		runGit(t, repo, "merge", "-q", "--no-commit", "--no-ff", "-s", "ours", "feature")
		if len(readGitStatus(t).Files) != 0 {
			t.Fatal("the merge changed something")
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Success {
			t.Fatalf("rebase-continue: %+v", res)
		}
		runGit(t, repo, "rev-parse", "--verify", "MERGE_HEAD")
	})

	t.Run("a conflict resolved to nothing", func(t *testing.T) {
		repo := stopped(t)
		runGit(t, repo, "checkout", "--ours", "a.txt")
		runGit(t, repo, "add", "a.txt")
		if st := readGitStatus(t); st.Operation == nil || st.Operation.Paused || st.Blocked["rebase-continue"] != reasonNothingToCommit || st.Blocked["rebase-skip"] != "" {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonNothingToCommit || res.Error == "" {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if res := doGitAction(t, `{"action":"rebase-skip"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-skip: %+v", res)
		}
		if got := commits(t, repo); got != "add b.txt" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})

	// Nothing is staged here either, though nothing has been resolved:
	// going on would leave the commit out without a word.
	t.Run("an untracked file in a commit's way", func(t *testing.T) {
		repo := branchedRepo(t)
		runGit(t, repo, "config", "rebase.backend", "apply")
		commitFile(t, repo, "c.txt", "c\n")
		runGit(t, repo, "rm", "-q", "c.txt")
		runGit(t, repo, "commit", "-q", "-m", "drop c.txt")
		runGit(t, repo, "checkout", "-q", "main")
		commitFile(t, repo, "m.txt", "m\n")
		runGit(t, repo, "checkout", "-q", "feature")
		writeWorkspaceFile(t, "c.txt", "mine\n")
		if res := doGitAction(t, `{"action":"rebase","branch":"main"}`); res.Outcome != outcomeStopped {
			t.Fatalf("rebase: %+v", res)
		}
		if err := os.Remove(filepath.Join(repo, "c.txt")); err != nil {
			t.Fatal(err)
		}
		if st := readGitStatus(t); st.Operation == nil || st.Operation.Paused || st.Blocked["rebase-continue"] != reasonNothingToCommit || st.Blocked["rebase-skip"] != "" {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeRefused || res.Reason != reasonNothingToCommit {
			t.Fatalf("rebase-continue: %+v", res)
		}
		// Applied by hand, the commit keeps its own message.
		runGit(t, repo, "cherry-pick", "--no-commit", "REBASE_HEAD")
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
		if got := commits(t, repo); got != "drop c.txt\nadd c.txt\nadd b.txt" {
			t.Fatalf("feature's commits:\n%s", got)
		}
	})
}

func TestRebaseAbortAndSkip(t *testing.T) {
	t.Run("abort puts the branch back", func(t *testing.T) {
		repo := conflictingRepo(t)
		before := runGit(t, repo, "rev-parse", "feature")
		postGitAction(t, `{"action":"rebase","branch":"main"}`)
		if res := postGitAction(t, `{"action":"rebase-abort"}`); res["outcome"] != outcomeDone || res["reloadFiles"] != true {
			t.Fatalf("rebase-abort: %v", res)
		}
		if st := readGitStatus(t); st.Operation != nil || st.Branch != "feature" {
			t.Fatalf("after aborting: %+v", st)
		}
		if got := runGit(t, repo, "rev-parse", "feature"); got != before {
			t.Fatalf("feature = %s, want %s", got, before)
		}
	})

	t.Run("skip leaves the conflicting commit out", func(t *testing.T) {
		repo := conflictingRepo(t)
		mainTip := runGit(t, repo, "rev-parse", "main")
		postGitAction(t, `{"action":"rebase","branch":"main"}`)
		if res := postGitAction(t, `{"action":"rebase-skip"}`); res["success"] != true {
			t.Fatalf("rebase-skip: %v", res)
		}
		if st := readGitStatus(t); st.Operation != nil {
			t.Fatalf("after skipping: %+v", st)
		}
		if got := runGit(t, repo, "rev-parse", "feature~1"); got != mainTip {
			t.Fatalf("feature~1 = %s, want main's tip %s", got, mainTip)
		}
		if got := runGit(t, repo, "show", "feature:a.txt"); got != "main" {
			t.Fatalf("a.txt = %q, want main's", got)
		}
	})

	// A Skip asked for on a conflict can reach the agent once a terminal has
	// moved the rebase on. Git would reset what isn't committed and leave no
	// commit out.
	t.Run("skip is refused once a terminal has moved on to an edit", func(t *testing.T) {
		repo := conflictingRepo(t)
		interactiveRebase(t, "sed -i '2s/^pick/edit/'", "main")
		if st := readGitStatus(t); st.Blocked["rebase-skip"] != "" {
			t.Fatalf("blocked on the conflict = %v", st.Blocked)
		}
		runGit(t, repo, "checkout", "--theirs", "a.txt")
		runGit(t, repo, "add", "a.txt")
		runGit(t, repo, "-c", "core.editor=true", "rebase", "--continue")
		writeWorkspaceFile(t, "b.txt", "mine\n")
		head := runGit(t, repo, "rev-parse", "HEAD")

		if st := readGitStatus(t); st.Operation == nil || !st.Operation.Paused || st.Blocked["rebase-skip"] != reasonNothingToSkip {
			t.Fatalf("operation = %+v, blocked = %v", st.Operation, st.Blocked)
		}
		if res := doGitAction(t, `{"action":"rebase-skip"}`); res.Outcome != outcomeRefused || res.Reason != reasonNothingToSkip || res.Error == "" {
			t.Fatalf("rebase-skip: %+v", res)
		}
		if got := runGit(t, repo, "rev-parse", "HEAD"); got != head {
			t.Fatalf("HEAD moved to %s", got)
		}
		if b, err := os.ReadFile(filepath.Join(repo, "b.txt")); err != nil || string(b) != "mine\n" {
			t.Fatalf("b.txt = %q, %v", b, err)
		}
		runGit(t, repo, "checkout", "b.txt")
		if res := doGitAction(t, `{"action":"rebase-continue"}`); res.Outcome != outcomeDone {
			t.Fatalf("rebase-continue: %+v", res)
		}
	})
}

func TestRebaseOfABranchAlreadyOnTop(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	commitFile(t, repo, "a.txt", "a\n")
	runGit(t, repo, "checkout", "-q", "-b", "feature")
	commitFile(t, repo, "b.txt", "b\n")
	withWorkspaceRoot(t, repo)

	if res := postGitAction(t, `{"action":"rebase","branch":"main"}`); res["success"] != true || res["outcome"] != outcomeUnchanged || res["reloadFiles"] != false {
		t.Fatalf("rebase onto an ancestor: %v", res)
	}
}

// An action names the branch it was started for, which a terminal can switch
// away from before the action reaches the agent.
func TestGitActionRefusedOnAnotherBranch(t *testing.T) {
	refused := func(t *testing.T, repo, body, reason string) {
		t.Helper()
		head := runGit(t, repo, "rev-parse", "HEAD")
		if res := doGitAction(t, body); res.Outcome != outcomeRefused || res.Reason != reason || res.Error == "" {
			t.Fatalf("%s: %+v", body, res)
		}
		if got := runGit(t, repo, "rev-parse", "HEAD"); got != head {
			t.Fatalf("%s: HEAD moved to %s", body, got)
		}
	}
	for _, action := range []string{"rebase", "merge"} {
		body := `{"action":"` + action + `","branch":"main","onBranch":"feature"}`
		t.Run(action, func(t *testing.T) {
			repo := branchedRepo(t)
			withWorkspaceRoot(t, repo)
			runGit(t, repo, "checkout", "-q", "main")
			commitFile(t, repo, "c.txt", "c\n")
			runGit(t, repo, "checkout", "-q", "-b", "other", "feature")
			refused(t, repo, body, reasonOtherBranch)

			// What's uncommitted on the other branch isn't the reason.
			writeWorkspaceFile(t, "a.txt", "changed\n")
			refused(t, repo, body, reasonOtherBranch)
			runGit(t, repo, "checkout", "-q", "a.txt")

			runGit(t, repo, "checkout", "-q", "--detach")
			refused(t, repo, body, reasonOtherBranch)

			runGit(t, repo, "checkout", "-q", "feature")
			if res := doGitAction(t, body); res.Outcome != outcomeDone {
				t.Fatalf("on its own branch: %+v", res)
			}
			runGit(t, repo, "merge-base", "--is-ancestor", "main", "feature")
		})
	}

	// The steps of a hand off, which commits and publishes for its user.
	for _, action := range []string{
		`"action":"checkout-new","branch":"handoff/x"`,
		`"action":"stage"`,
		`"action":"commit","message":"m"`,
	} {
		t.Run(action, func(t *testing.T) {
			repo := branchedRepo(t)
			withWorkspaceRoot(t, repo)
			runGit(t, repo, "checkout", "-q", "-b", "other", "feature")
			writeWorkspaceFile(t, "a.txt", "changed\n")
			runGit(t, repo, "add", "a.txt")
			writeWorkspaceFile(t, "a.txt", "changed again\n")
			index := runGit(t, repo, "write-tree")
			refused(t, repo, `{`+action+`,"onBranch":"feature"}`, reasonOtherBranch)
			refused(t, repo, `{`+action+`,"onBranch":"HEAD"}`, reasonOtherBranch)
			if got := runGit(t, repo, "write-tree"); got != index {
				t.Fatalf("the index moved to %s", got)
			}
			if got := runGit(t, repo, "branch", "--list", "handoff/x"); got != "" {
				t.Fatalf("made %s", got)
			}

			if res := doGitAction(t, `{`+action+`,"onBranch":"other"}`); res.Outcome != outcomeDone {
				t.Fatalf("on its own branch: %+v", res)
			}
		})
		// Detached, which status calls HEAD.
		t.Run("detached "+action, func(t *testing.T) {
			repo := branchedRepo(t)
			withWorkspaceRoot(t, repo)
			runGit(t, repo, "checkout", "-q", "--detach")
			writeWorkspaceFile(t, "a.txt", "changed\n")
			runGit(t, repo, "add", "a.txt")
			if res := doGitAction(t, `{`+action+`,"onBranch":"HEAD"}`); res.Outcome != outcomeDone {
				t.Fatalf("on no branch: %+v", res)
			}
		})
	}

	t.Run("an action that names none runs on any branch", func(t *testing.T) {
		repo := branchedRepo(t)
		withWorkspaceRoot(t, repo)
		runGit(t, repo, "checkout", "-q", "-b", "other", "main")
		if res := doGitAction(t, `{"action":"merge","branch":"feature"}`); res.Outcome != outcomeDone {
			t.Fatalf("merge: %+v", res)
		}
	})

	t.Run("a branch named as a tag is matched as status names it", func(t *testing.T) {
		repo := branchedRepo(t)
		withWorkspaceRoot(t, repo)
		runGit(t, repo, "tag", "feature", "main")
		branch := readGitStatus(t).Branch
		if res := doGitAction(t, `{"action":"merge","branch":"main","onBranch":"`+branch+`"}`); res.Outcome == outcomeRefused {
			t.Fatalf("merge on %s: %+v", branch, res)
		}
	})

	t.Run("a stopped rebase is the reason", func(t *testing.T) {
		repo := conflictingRepo(t)
		postGitAction(t, `{"action":"rebase","branch":"main"}`)
		refused(t, repo, `{"action":"merge","branch":"main","onBranch":"feature"}`, reasonOperationInProgress)
	})
}

// An action the user agreed to for HEAD as it was names that commit, which
// a terminal can move on from before the action reaches the agent: a
// commit, a reset or an amend on the same branch.
func TestGitActionRefusedOnceHeadMoved(t *testing.T) {
	for _, action := range []string{
		`"action":"checkout-new","branch":"handoff/x"`,
		`"action":"stage"`,
		`"action":"commit","message":"m"`,
		`"action":"rebase","branch":"main"`,
	} {
		t.Run(action, func(t *testing.T) {
			repo := branchedRepo(t)
			runGit(t, repo, "checkout", "-q", "main")
			commitFile(t, repo, "m.txt", "m\n")
			runGit(t, repo, "checkout", "-q", "feature")
			seen := runGit(t, repo, "rev-parse", "HEAD")
			commitFile(t, repo, "c.txt", "c\n")
			// A change for stage and commit to act on, which would keep a
			// rebase from starting.
			if !strings.Contains(action, "rebase") {
				writeWorkspaceFile(t, "a.txt", "changed\n")
			}
			if strings.Contains(action, "commit") {
				runGit(t, repo, "add", "a.txt")
			}
			head := runGit(t, repo, "rev-parse", "HEAD")
			index := runGit(t, repo, "write-tree")

			for _, expected := range []string{seen, ""} {
				body := `{` + action + `,"onBranch":"feature","expectedHead":"` + expected + `"}`
				res := doGitAction(t, body)
				if res.Outcome != outcomeRefused || res.Reason != reasonHeadMoved || res.Error == "" {
					t.Fatalf("%s: %+v", body, res)
				}
				if got := runGit(t, repo, "rev-parse", "HEAD"); got != head {
					t.Fatalf("%s: HEAD moved to %s", body, got)
				}
				if got := runGit(t, repo, "write-tree"); got != index {
					t.Fatalf("%s: the index moved to %s", body, got)
				}
				if got := runGit(t, repo, "branch", "--list", "handoff/x"); got != "" {
					t.Fatalf("%s: made %s", body, got)
				}
			}

			if res := doGitAction(t, `{`+action+`,"onBranch":"feature","expectedHead":"`+head+`"}`); res.Outcome != outcomeDone {
				t.Fatalf("at the HEAD it expects: %+v", res)
			}
		})
	}

	t.Run("status gives the HEAD to expect", func(t *testing.T) {
		repo := branchedRepo(t)
		if st := readGitStatus(t); st.Head == nil || *st.Head != runGit(t, repo, "rev-parse", "HEAD") {
			t.Fatalf("status: %+v", st)
		}
	})

	t.Run("a stopped rebase is the reason", func(t *testing.T) {
		repo := conflictingRepo(t)
		seen := runGit(t, repo, "rev-parse", "HEAD")
		postGitAction(t, `{"action":"rebase","branch":"main"}`)
		res := doGitAction(t, `{"action":"rebase","branch":"main","onBranch":"feature","expectedHead":"`+seen+`"}`)
		if res.Reason != reasonOperationInProgress {
			t.Fatalf("%+v", res)
		}
	})
}

// A hand off can start from a branch with no commits yet: it makes the
// branch for the work, which has none either, then stages and commits on
// it. Status names no branch there, but the agent knows the one HEAD is on,
// and that HEAD has no commit.
func TestHandOffStepsBeforeTheFirstCommit(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-q", "-b", "main")
	runGit(t, repo, "config", "user.name", "test")
	runGit(t, repo, "config", "user.email", "test@example.com")
	withWorkspaceRoot(t, repo)
	writeWorkspaceFile(t, "a.txt", "a\n")

	st := readGitStatus(t)
	if st.Branch != "" || st.Head == nil || *st.Head != "" {
		t.Fatalf("status before the first commit: %+v", st)
	}
	if res := doGitAction(t, `{"action":"stage","onBranch":"other"}`); res.Reason != reasonOtherBranch {
		t.Fatalf("on another branch: %+v", res)
	}
	for _, step := range []string{
		`{"action":"checkout-new","branch":"handoff/x","expectedHead":""}`,
		`{"action":"stage","onBranch":"handoff/x","expectedHead":""}`,
		`{"action":"commit","message":"m","onBranch":"handoff/x","expectedHead":""}`,
	} {
		if res := doGitAction(t, step); res.Outcome != outcomeDone {
			t.Fatalf("%s: %+v", step, res)
		}
	}
	if got := runGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); got != "handoff/x" {
		t.Fatalf("committed on %s", got)
	}
	if res := doGitAction(t, `{"action":"stage","onBranch":"handoff/x","expectedHead":""}`); res.Reason != reasonHeadMoved {
		t.Fatalf("once committed: %+v", res)
	}
}

// A rebase that would rewrite what the project has of the branch is refused
// until the user confirms it, and one that wouldn't isn't. Each case also
// runs the rebase, to hold the refusal to what git does.
func TestRebaseKeepsPublishedCommits(t *testing.T) {
	publish := func(t *testing.T, repo, branch, commit string) {
		t.Helper()
		runGit(t, repo, "update-ref", "refs/remotes/devpad/"+branch, commit)
	}
	commitOn := func(t *testing.T, repo, branch, file string) {
		t.Helper()
		runGit(t, repo, "checkout", "-q", branch)
		commitFile(t, repo, file, file+"\n")
	}
	tests := []struct {
		name string
		// setup is given a repo on feature, which adds a commit to main.
		setup   func(t *testing.T, repo string)
		refused bool
		// diverged: feature lacks commits the project has, so it wouldn't
		// publish whatever the rebase does.
		diverged bool
	}{
		{"the base has gone on", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			commitOn(t, repo, "main", "m.txt")
		}, true, false},
		{"published, then committed to, and the base has gone on", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			commitOn(t, repo, "feature", "c.txt")
			commitOn(t, repo, "main", "m.txt")
		}, true, false},
		{"merged into the base, which has gone on", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			runGit(t, repo, "checkout", "-q", "main")
			runGit(t, repo, "merge", "-q", "--no-ff", "-m", "mr", "feature")
			commitOn(t, repo, "main", "m.txt")
		}, false, false},
		{"merged into the base, then committed to", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			runGit(t, repo, "checkout", "-q", "main")
			runGit(t, repo, "merge", "-q", "--no-ff", "-m", "mr", "feature")
			commitOn(t, repo, "feature", "c.txt")
		}, false, false},
		{"published before its first commit", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "main")
			commitOn(t, repo, "main", "m.txt")
		}, false, false},
		{"already on top of the base", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
		}, false, false},
		{"already on top of the base, with a commit not published", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			commitOn(t, repo, "feature", "c.txt")
		}, false, false},
		{"on top of the base, by a merge rebasing flattens", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			commitOn(t, repo, "main", "m.txt")
			runGit(t, repo, "checkout", "-q", "feature")
			runGit(t, repo, "merge", "-q", "--no-ff", "-m", "update", "main")
			publish(t, repo, "feature", "feature")
		}, true, false},
		{"reset to before what the project has", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			runGit(t, repo, "reset", "-q", "--hard", "main")
			commitOn(t, repo, "main", "m.txt")
		}, false, true},
		{"rebased before", func(t *testing.T, repo string) {
			publish(t, repo, "feature", "feature")
			commitOn(t, repo, "main", "m.txt")
			runGit(t, repo, "rebase", "-q", "main", "feature")
			commitOn(t, repo, "main", "n.txt")
		}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := branchedRepo(t)
			tt.setup(t, repo)
			runGit(t, repo, "checkout", "-q", "feature")
			publish(t, repo, "main", "main")
			before := runGit(t, repo, "rev-parse", "feature")

			res := doGitAction(t, `{"action":"rebase","branch":"main","remote":"devpad","onBranch":"feature","keepPublished":true}`)
			if refused := res.Outcome == outcomeRefused; refused != tt.refused {
				t.Fatalf("refused = %v, want %v: %+v", refused, tt.refused, res)
			}
			if tt.refused {
				if res.Reason != reasonPublishedCommits || res.Error == "" {
					t.Fatalf("refusal: %+v", res)
				}
				if got := runGit(t, repo, "rev-parse", "feature"); got != before {
					t.Fatalf("a refused rebase moved feature to %s", got)
				}
				if res.HeadBefore != before || res.HeadAfter != before {
					t.Fatalf("the refusal gives HEAD as %q and %q, not %s", res.HeadBefore, res.HeadAfter, before)
				}
				// Once confirmed, it runs, at the HEAD the user was asked
				// about.
				res = doGitAction(t, `{"action":"rebase","branch":"main","remote":"devpad","onBranch":"feature","expectedHead":"`+before+`"}`)
			}
			if res.Outcome != outcomeDone && res.Outcome != outcomeUnchanged {
				t.Fatalf("rebase: %+v", res)
			}
			err := gitExec(context.Background(), "merge-base", "--is-ancestor", "refs/remotes/devpad/feature", "feature")
			if publishable := err == nil; publishable == (tt.refused || tt.diverged) {
				t.Fatalf("publishable = %v after the rebase", publishable)
			}
		})
	}

	t.Run("the go-ahead is for the HEAD it was asked about", func(t *testing.T) {
		repo := branchedRepo(t)
		publish(t, repo, "feature", "feature")
		commitOn(t, repo, "main", "m.txt")
		runGit(t, repo, "checkout", "-q", "feature")
		publish(t, repo, "main", "main")
		res := doGitAction(t, `{"action":"rebase","branch":"main","remote":"devpad","onBranch":"feature","keepPublished":true}`)
		if res.Reason != reasonPublishedCommits {
			t.Fatalf("%+v", res)
		}
		// Committed to, and published, as the user reads the warning.
		moved := commitFile(t, repo, "c.txt", "c\n")
		publish(t, repo, "feature", "feature")
		res = doGitAction(t, `{"action":"rebase","branch":"main","remote":"devpad","onBranch":"feature","expectedHead":"`+res.HeadBefore+`"}`)
		if res.Reason != reasonHeadMoved {
			t.Fatalf("confirmed for the HEAD before: %+v", res)
		}
		if got := runGit(t, repo, "rev-parse", "feature"); got != moved {
			t.Fatalf("feature moved to %s", got)
		}
	})

	t.Run("the project's copy can't be read", func(t *testing.T) {
		repo := branchedRepo(t)
		publish(t, repo, "main", "main")
		res := doGitAction(t, `{"action":"rebase","branch":"main","remote":"devpad","onBranch":"feature","keepPublished":true}`)
		if res.Reason != reasonPublishedCommits {
			t.Fatalf("%+v", res)
		}
	})

	t.Run("a base that isn't there is git's to refuse", func(t *testing.T) {
		repo := branchedRepo(t)
		publish(t, repo, "feature", "feature")
		res := doGitAction(t, `{"action":"rebase","branch":"gone","remote":"devpad","onBranch":"feature","keepPublished":true}`)
		if res.Outcome != outcomeFailed {
			t.Fatalf("%+v", res)
		}
	})
}

func TestMergeInProgressCanBeAborted(t *testing.T) {
	repo := conflictingRepo(t)
	before := runGit(t, repo, "rev-parse", "feature")

	if res := postGitAction(t, `{"action":"merge","branch":"main"}`); res["success"] != false {
		t.Fatalf("merging a conflicting main: %v", res)
	}
	st := readGitStatus(t)
	if st.Operation == nil || *st.Operation != (gitOperation{Kind: "merge"}) || st.Branch != "feature" {
		t.Fatalf("during the merge: %+v", st)
	}
	if res := postGitAction(t, `{"action":"merge-abort"}`); res["outcome"] != outcomeDone || res["reloadFiles"] != true {
		t.Fatalf("merge-abort: %v", res)
	}
	if st := readGitStatus(t); st.Operation != nil || len(st.Files) != 0 {
		t.Fatalf("after aborting: %+v", st)
	}
	if got := runGit(t, repo, "rev-parse", "feature"); got != before {
		t.Fatalf("feature = %s, want %s", got, before)
	}
}
