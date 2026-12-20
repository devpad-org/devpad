package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// publish imports a sandbox branch into the canonical repo.
func publish(t *testing.T, canonical, sandbox, branch string) {
	t.Helper()
	bundle := bundleFrom(t, sandbox, branch)
	rec := repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch="+branch, bytes.NewReader(bundle))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status %d: %s", rec.Code, rec.Body)
	}
}

// advanceMain commits a file to the canonical main branch, as an earlier
// merge would have.
func advanceMain(t *testing.T, canonical, name, content string) string {
	t.Helper()
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", canonical, ".")
	sha := commitFile(t, clone, name, content)
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:main")
	return sha
}

func mergeRequest(t *testing.T, canonical string, req repoMergeRequest) *httptest.ResponseRecorder {
	t.Helper()
	if req.Target == "" {
		req.Target = "main"
	}
	body, _ := json.Marshal(req)
	return repoRequest(t, canonical, handleRepoMerge, http.MethodPost, "/api/repo/merge", bytes.NewReader(body))
}

func TestRepoDiffListsChangesSinceMergeBase(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	commitFile(t, sandbox, "a.txt", "one\ntwo\n")
	if err := os.WriteFile(filepath.Join(sandbox, "logo.bin"), []byte{0, 1, 2, 0, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, sandbox, "add", "logo.bin")
	runGit(t, sandbox, "commit", "-qm", "add logo")
	runGit(t, sandbox, "mv", "a.txt", "b.txt")
	runGit(t, sandbox, "commit", "-qm", "rename")
	publish(t, canonical, sandbox, "task/1")
	// Work merged to main after the branch was cut is not part of its diff.
	advanceMain(t, canonical, "other.txt", "main work")

	rec := repoRequest(t, canonical, handleRepoDiff, http.MethodGet, "/api/repo/diff?base=main&head=task/1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status %d: %s", rec.Code, rec.Body)
	}
	var diff repoDiff
	if err := json.Unmarshal(rec.Body.Bytes(), &diff); err != nil {
		t.Fatalf("decoding diff: %v", err)
	}
	want := []repoDiffFile{
		{Path: "b.txt", Status: "A", Additions: 2},
		{Path: "logo.bin", Status: "A", Binary: true},
	}
	if !slices.Equal(diff.Files, want) {
		t.Fatalf("files = %+v, want %+v", diff.Files, want)
	}
	if diff.MergeBase == diff.BaseSHA || diff.HeadSHA != runGit(t, canonical, "rev-parse", "task/1") {
		t.Fatalf("unexpected shas: %+v", diff)
	}

	// Against its own parent, the rename shows as one.
	parent := runGit(t, canonical, "rev-parse", "task/1~1")
	rec = repoRequest(t, canonical, handleRepoDiff, http.MethodGet, "/api/repo/diff?base="+parent+"&head=task/1", nil)
	json.Unmarshal(rec.Body.Bytes(), &diff)
	if len(diff.Files) != 1 || diff.Files[0] != (repoDiffFile{Path: "b.txt", OldPath: "a.txt", Status: "R"}) {
		t.Fatalf("expected one rename, got %+v", diff.Files)
	}
}

func TestRepoLogListsCommitsBaseLacks(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	first := commitFile(t, sandbox, "a.txt", "one")
	second := commitFile(t, sandbox, "b.txt", "two")
	publish(t, canonical, sandbox, "task/1")
	// Work merged to main after the branch was cut is not listed.
	advanceMain(t, canonical, "other.txt", "main work")

	get := func(query string) (int, repoLog) {
		rec := repoRequest(t, canonical, handleRepoLog, http.MethodGet, "/api/repo/log?"+query, nil)
		var log repoLog
		json.Unmarshal(rec.Body.Bytes(), &log)
		return rec.Code, log
	}
	code, log := get("base=main&head=task/1")
	if code != http.StatusOK || log.Truncated || len(log.Commits) != 2 {
		t.Fatalf("log: %d %+v", code, log)
	}
	if c := log.Commits[0]; c.SHA != second || c.Subject != "add b.txt" || !slices.Equal(c.Parents, []string{first}) || c.Author == "" || c.AuthoredAt.IsZero() {
		t.Fatalf("unexpected newest commit: %+v", c)
	}
	if log.Commits[1].SHA != first {
		t.Fatalf("expected the older commit last, got %+v", log.Commits[1])
	}

	// A commit hash pins either side.
	if code, log := get("base=" + first + "&head=" + second); code != http.StatusOK || len(log.Commits) != 1 || log.Commits[0].SHA != second {
		t.Fatalf("log between commits: %d %+v", code, log)
	}
	if code, log := get("base=task/1&head=task/1"); code != http.StatusOK || log.Commits == nil || len(log.Commits) != 0 {
		t.Fatalf("expected an empty list, got %d %+v", code, log)
	}
	for _, query := range []string{"base=main&head=nope", "base=--all&head=task/1"} {
		if code, _ := get(query); code == http.StatusOK {
			t.Errorf("%s: expected an error", query)
		}
	}
}

func TestParseRepoLogCapsSubjects(t *testing.T) {
	long := strings.Repeat("é", maxCommitSubjectBytes)
	out := "abc\x1fp1 p2\x1fAda\x1f1700000000\x1f" + long + "\x00\ndef\x1f\x1fBo\x1fnot-a-time\x1fsubject\x00"
	log := parseRepoLog(out)
	if len(log.Commits) != 2 {
		t.Fatalf("expected two commits, got %+v", log.Commits)
	}
	if c := log.Commits[0]; len(c.Subject) > maxCommitSubjectBytes || !utf8.ValidString(c.Subject) || !slices.Equal(c.Parents, []string{"p1", "p2"}) || c.AuthoredAt.Unix() != 1700000000 {
		t.Fatalf("unexpected first commit: %+v", c)
	}
	if c := log.Commits[1]; c.SHA != "def" || c.Parents == nil || len(c.Parents) != 0 || !c.AuthoredAt.IsZero() {
		t.Fatalf("unexpected root commit: %+v", c)
	}
}

func TestRepoFileReturnsContentAtRevision(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	if err := os.Mkdir(filepath.Join(sandbox, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	first := commitFile(t, sandbox, "notes/a.txt", "v1")
	commitFile(t, sandbox, "notes/a.txt", "v2")
	publish(t, canonical, sandbox, "task/1")

	get := func(query string) (int, string) {
		rec := repoRequest(t, canonical, handleRepoFile, http.MethodGet, "/api/repo/file?"+query, nil)
		return rec.Code, rec.Body.String()
	}
	if code, body := get("rev=task/1&path=notes/a.txt"); code != http.StatusOK || body != "v2" {
		t.Fatalf("at branch: %d %q", code, body)
	}
	if code, body := get("rev=" + first + "&path=notes/a.txt"); code != http.StatusOK || body != "v1" {
		t.Fatalf("at commit: %d %q", code, body)
	}

	tests := []struct {
		query string
		want  int
	}{
		{"rev=task/1&path=missing.txt", http.StatusNotFound},
		{"rev=nope&path=notes/a.txt", http.StatusNotFound},
		{"rev=" + strings.Repeat("0", 40) + "&path=notes/a.txt", http.StatusNotFound},
		{"rev=--all&path=notes/a.txt", http.StatusBadRequest},
		{"rev=task/1&path=../etc/passwd", http.StatusBadRequest},
		{"rev=task/1&path=/etc/passwd", http.StatusBadRequest},
		{"rev=task/1&path=notes/../notes/a.txt", http.StatusBadRequest},
		{"rev=task/1&path=", http.StatusBadRequest},
	}
	for _, tt := range tests {
		if code, body := get(tt.query); code != tt.want {
			t.Errorf("%s: expected %d, got %d %s", tt.query, tt.want, code, body)
		}
	}
}

func TestRepoMergeCreatesMergeCommit(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	head := commitFile(t, sandbox, "feature.txt", "feature")
	publish(t, canonical, sandbox, "task/1")
	mainBefore := advanceMain(t, canonical, "other.txt", "main work")

	// A merge expecting main somewhere else is refused.
	rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", ExpectedSourceSHA: head, ExpectedTargetSHA: strings.Repeat("b", 40)})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "since the change was reviewed against it") {
		t.Fatalf("expected 409 for a moved target, got %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "main"); got != mainBefore {
		t.Fatal("a merge refused for a moved target moved main")
	}

	rec = mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", ExpectedSourceSHA: head, ExpectedTargetSHA: mainBefore, Name: "Reviewer", Email: "reviewer@example.com", Message: "Merge task 1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("merge status %d: %s", rec.Code, rec.Body)
	}
	var result repoMergeResult
	json.Unmarshal(rec.Body.Bytes(), &result)
	if got := runGit(t, canonical, "rev-parse", "main"); got != result.SHA {
		t.Fatalf("main = %s, merge result %s", got, result.SHA)
	}
	if parents := runGit(t, canonical, "log", "-1", "--format=%P", "main"); parents != mainBefore+" "+head {
		t.Fatalf("merge parents = %q", parents)
	}
	if files := runGit(t, canonical, "ls-tree", "--name-only", "main"); files != "feature.txt\nother.txt" {
		t.Fatalf("merged tree = %q", files)
	}
	if author := runGit(t, canonical, "log", "-1", "--format=%an <%ae>|%s", "main"); author != "Reviewer <reviewer@example.com>|Merge task 1" {
		t.Fatalf("merge commit = %q", author)
	}
	if got := runGit(t, canonical, "rev-parse", "task/1"); got != head {
		t.Fatal("merge moved the source branch")
	}

	rec = mergeRequest(t, canonical, repoMergeRequest{Source: "task/1"})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "nothing to merge") {
		t.Fatalf("expected nothing to merge, got %d %s", rec.Code, rec.Body)
	}
}

func TestRepoMergeSquashAndFastForward(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	commitFile(t, sandbox, "a.txt", "a")
	head := commitFile(t, sandbox, "b.txt", "b")
	publish(t, canonical, sandbox, "task/1")
	mainBefore := runGit(t, canonical, "rev-parse", "main")

	rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", Strategy: "fast-forward"})
	if rec.Code != http.StatusOK || runGit(t, canonical, "rev-parse", "main") != head {
		t.Fatalf("fast-forward: %d %s", rec.Code, rec.Body)
	}

	other := seedSandbox(t, canonical, "task/2")
	commitFile(t, other, "c.txt", "c")
	commitFile(t, other, "d.txt", "d")
	publish(t, canonical, other, "task/2")
	advanceMain(t, canonical, "e.txt", "e")
	if rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/2", Strategy: "fast-forward"}); rec.Code != http.StatusConflict {
		t.Fatalf("diverged fast-forward: expected 409, got %d %s", rec.Code, rec.Body)
	}
	mainBefore = runGit(t, canonical, "rev-parse", "main")
	rec = mergeRequest(t, canonical, repoMergeRequest{Source: "task/2", Strategy: "squash", Message: "Squash task 2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("squash: %d %s", rec.Code, rec.Body)
	}
	if parents := runGit(t, canonical, "log", "-1", "--format=%P", "main"); parents != mainBefore {
		t.Fatalf("squash commit should have one parent, got %q", parents)
	}
	if files := runGit(t, canonical, "ls-tree", "--name-only", "main"); files != "a.txt\nb.txt\nc.txt\nd.txt\ne.txt" {
		t.Fatalf("squashed tree = %q", files)
	}
}

func TestRepoMergeRefusesConflictsAndMovedSource(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	head := commitFile(t, sandbox, "shared.txt", "from the task")
	publish(t, canonical, sandbox, "task/1")
	advanceMain(t, canonical, "shared.txt", "from main")
	mainBefore := runGit(t, canonical, "rev-parse", "main")

	rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for a conflict, got %d %s", rec.Code, rec.Body)
	}
	var body struct {
		Error         string   `json:"error"`
		Conflicts     []string `json:"conflicts"`
		ConflictCount int      `json:"conflict_count"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if !slices.Equal(body.Conflicts, []string{"shared.txt"}) || body.Error != "task/1 conflicts with main" || body.ConflictCount != 0 {
		t.Fatalf("got %+v", body)
	}

	rec = mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", ExpectedSourceSHA: strings.Repeat("a", 40)})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "since it was reviewed") {
		t.Fatalf("expected 409 for a moved source, got %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "rev-parse", "main"); got != mainBefore {
		t.Fatal("a refused merge moved main")
	}
	_ = head

	tests := []struct {
		name string
		req  repoMergeRequest
		want int
	}{
		{"same branch", repoMergeRequest{Source: "main"}, http.StatusBadRequest},
		{"flag source", repoMergeRequest{Source: "--all"}, http.StatusBadRequest},
		{"unknown source", repoMergeRequest{Source: "nope"}, http.StatusNotFound},
		{"hash source", repoMergeRequest{Source: head}, http.StatusNotFound},
		{"bad strategy", repoMergeRequest{Source: "task/1", Strategy: "octopus"}, http.StatusBadRequest},
		{"newline in name", repoMergeRequest{Source: "task/1", Name: "x\ny"}, http.StatusBadRequest},
		{"brackets in email", repoMergeRequest{Source: "task/1", Email: "a>b@example.com"}, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if rec := mergeRequest(t, canonical, tt.req); rec.Code != tt.want {
				t.Fatalf("expected %d, got %d %s", tt.want, rec.Code, rec.Body)
			}
		})
	}
}

func TestRepoPushUpdatesUpstreamWithoutForcing(t *testing.T) {
	upstream := t.TempDir()
	runGit(t, upstream, "init", "--quiet", "--bare", "--initial-branch=main")
	seed := t.TempDir()
	runGit(t, seed, "clone", "--quiet", upstream, ".")
	commitFile(t, seed, "README.md", "hello")
	runGit(t, seed, "push", "--quiet", "origin", "HEAD:main")

	canonical := t.TempDir()
	rec := repoRequest(t, canonical, handleRepoInit, http.MethodPost, "/api/repo/init", strings.NewReader(`{"defaultBranch":"main","upstreamUrl":"`+upstream+`"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("init: %d %s", rec.Code, rec.Body)
	}
	merged := advanceMain(t, canonical, "merged.txt", "merged")

	rec = upstreamRequest(t, canonical, handleRepoPush, http.MethodPost, "/api/repo/push?branch=main", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("push: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, upstream, "rev-parse", "main"); got != merged {
		t.Fatalf("upstream main = %s, want %s", got, merged)
	}

	// Someone else pushes upstream; devpad must not overwrite their work.
	commitFile(t, seed, "theirs.txt", "theirs")
	runGit(t, seed, "pull", "--quiet", "--no-rebase", "origin", "main")
	runGit(t, seed, "push", "--quiet", "origin", "HEAD:main")
	theirs := runGit(t, upstream, "rev-parse", "main")
	advanceMain(t, canonical, "ours.txt", "ours")
	rec = upstreamRequest(t, canonical, handleRepoPush, http.MethodPost, "/api/repo/push?branch=main", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("diverged push: expected 409, got %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, upstream, "rev-parse", "main"); got != theirs {
		t.Fatal("push overwrote upstream work")
	}

	local := initCanonical(t)
	if rec := upstreamRequest(t, local, handleRepoPush, http.MethodPost, "/api/repo/push?branch=main", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("push without upstream: expected 400, got %d %s", rec.Code, rec.Body)
	}
}

func TestPushRejectedReadsPorcelainStatus(t *testing.T) {
	ref := "refs/heads/main"
	for out, want := range map[string]bool{
		"To up\n!\trefs/heads/main:refs/heads/main\t[rejected] (fetch first)\nDone":                true,
		"Fehler\nTo up\n!\trefs/heads/main:refs/heads/main\t[rejected] (non-fast-forward)\nDone":   true,
		"To up\n!\trefs/heads/main:refs/heads/main\t[remote rejected] (pre-receive hook declined)": false,
		"To up\n!\trefs/heads/dev:refs/heads/dev\t[rejected] (fetch first)":                        false,
		"fatal: Could not read from remote repository. [rejected] non-fast-forward":                false,
	} {
		if got := pushRejected(out, ref); got != want {
			t.Errorf("pushRejected(%q) = %v, want %v", out, got, want)
		}
	}
}

func TestRepoSetHeadMovesTheDefaultBranch(t *testing.T) {
	canonical := initCanonical(t)
	head := runGit(t, canonical, "rev-parse", "main")
	runGit(t, canonical, "branch", "develop", head)

	rec := repoRequest(t, canonical, handleRepoSetHead, http.MethodPost, "/api/repo/head?branch=develop", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("set head: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "symbolic-ref", "--short", "HEAD"); got != "develop" {
		t.Fatalf("HEAD = %s, want develop", got)
	}
	// Imports into the new default branch are refused.
	rec = repoRequest(t, canonical, handleRepoImport, http.MethodPost, "/api/repo/import?branch=develop", strings.NewReader(""))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("import into develop: expected 403, got %d %s", rec.Code, rec.Body)
	}

	for _, branch := range []string{"nope", "-x", "a..b"} {
		rec := repoRequest(t, canonical, handleRepoSetHead, http.MethodPost, "/api/repo/head?branch="+branch, nil)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Fatalf("branch %q: expected 400 or 404, got %d %s", branch, rec.Code, rec.Body)
		}
	}
	if got := runGit(t, canonical, "symbolic-ref", "--short", "HEAD"); got != "develop" {
		t.Fatalf("refused requests moved HEAD to %s", got)
	}
}

func TestRepoDeleteBranch(t *testing.T) {
	canonical := initCanonical(t)
	head := runGit(t, canonical, "rev-parse", "main")
	runGit(t, canonical, "branch", "master", head)
	runGit(t, canonical, "branch", "feature", head)

	for _, tt := range []struct {
		name, query string
		want        int
	}{
		{"default branch", "branch=main&sha=" + head, http.StatusConflict},
		{"missing branch", "branch=nope&sha=" + head, http.StatusNotFound},
		{"bad name", "branch=-x&sha=" + head, http.StatusBadRequest},
		{"short sha", "branch=master&sha=" + head[:7], http.StatusBadRequest},
		{"no sha", "branch=master", http.StatusBadRequest},
		{"moved branch", "branch=master&sha=" + strings.Repeat("0", len(head)), http.StatusConflict},
	} {
		rec := repoRequest(t, canonical, handleRepoDeleteBranch, http.MethodDelete, "/api/repo/branch?"+tt.query, nil)
		if rec.Code != tt.want {
			t.Fatalf("%s: expected %d, got %d %s", tt.name, tt.want, rec.Code, rec.Body)
		}
	}
	if got := runGit(t, canonical, "branch", "--format=%(refname:short)"); got != "feature\nmain\nmaster" {
		t.Fatalf("refused requests changed the branches: %q", got)
	}

	rec := repoRequest(t, canonical, handleRepoDeleteBranch, http.MethodDelete, "/api/repo/branch?branch=master&sha="+head, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), head) {
		t.Fatalf("delete master: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, canonical, "branch", "--format=%(refname:short)"); got != "feature\nmain" {
		t.Fatalf("branches after deleting = %q, want feature and main", got)
	}
}

func TestRepoFetchBaseRefreshesSandboxCopy(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	work := commitFile(t, sandbox, "work.txt", "work")
	latest := advanceMain(t, canonical, "merged.txt", "merged")

	rec := repoRequest(t, sandbox, handleRepoFetchBase, http.MethodPost, "/api/repo/fetch-base?branch=main", bytes.NewReader(bundleFrom(t, canonical, "main")))
	if rec.Code != http.StatusOK {
		t.Fatalf("fetch-base: %d %s", rec.Code, rec.Body)
	}
	if got := runGit(t, sandbox, "rev-parse", "devpad/main"); got != latest {
		t.Fatalf("devpad/main = %s, want %s", got, latest)
	}
	if got := runGit(t, sandbox, "rev-parse", "HEAD"); got != work || runGit(t, sandbox, "branch", "--show-current") != "task/1" {
		t.Fatal("fetch-base touched the sandbox's own branch")
	}
	if remotes := runGit(t, sandbox, "remote"); remotes != "" {
		t.Fatalf("fetch-base added a remote: %q", remotes)
	}

	empty := t.TempDir()
	if rec := repoRequest(t, empty, handleRepoFetchBase, http.MethodPost, "/api/repo/fetch-base?branch=main", bytes.NewReader(nil)); rec.Code != http.StatusConflict {
		t.Fatalf("fetch-base without a repo: expected 409, got %d %s", rec.Code, rec.Body)
	}
}

// gitAt runs git in dir with its commits dated at unix seconds, so which
// of two merge bases git names first is the same on every run.
func gitAt(t *testing.T, dir string, unix int64, args ...string) string {
	t.Helper()
	date := fmt.Sprintf("%d +0000", unix)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// crissCross publishes, as task/2, a change whose merge bases with main
// hide that merging it removes main's pipeline file. A task cut before the
// file was added merges into main, and the change merges that task's commit
// with main's commit from before that merge: both are in main's history, so
// both are merge bases, and the newer, the task's, has no pipeline file,
// nor has the change. Merging starts from both, and so deletes the file.
// It returns main and the change's head.
func crissCross(t *testing.T, canonical string) (main, head string) {
	t.Helper()
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", canonical, ".")
	cut := runGit(t, clone, "rev-parse", "HEAD")
	when := int64(1_700_000_000)
	commit := func(name, content string) string {
		when += 100
		if err := os.MkdirAll(filepath.Join(clone, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(clone, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		gitAt(t, clone, when, "add", name)
		gitAt(t, clone, when, "commit", "-qm", "add "+name)
		return runGit(t, clone, "rev-parse", "HEAD")
	}
	commit(".devpad/pipeline.yml", "jobs: {}\n")
	before := commit("work.txt", "main work\n")
	gitAt(t, clone, when, "checkout", "-q", "-b", "task", cut)
	task := commit("helper.txt", "help\n")
	gitAt(t, clone, when, "checkout", "-q", "main")
	when += 100
	gitAt(t, clone, when, "merge", "-q", "--no-ff", "-m", "Merge task", "task")
	main = runGit(t, clone, "rev-parse", "HEAD")

	// The change: main's work and the task's, and a file of its own, but
	// not the pipeline file.
	gitAt(t, clone, when, "checkout", "-q", task)
	gitAt(t, clone, when, "checkout", before, "--", "work.txt")
	if err := os.WriteFile(filepath.Join(clone, "change.txt"), []byte("change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitAt(t, clone, when, "add", "change.txt")
	tree := gitAt(t, clone, when, "write-tree")
	when += 100
	head = gitAt(t, clone, when, "commit-tree", tree, "-p", task, "-p", before, "-m", "Bring in main's work")
	runGit(t, clone, "push", "--quiet", "origin", "main:main", head+":refs/heads/task/2")

	bases := strings.Fields(runGit(t, canonical, "merge-base", "--all", main, head))
	if len(bases) != 2 || bases[0] != task {
		t.Fatalf("merge bases = %v, want the task's commit then main's earlier one", bases)
	}
	if hidden := runGit(t, canonical, "diff", "--name-only", task, head); strings.Contains(hidden, "pipeline") {
		t.Fatalf("the diff from the first merge base shows the pipeline file: %q", hidden)
	}
	return main, head
}

// With more than one merge base, a diff from any one of them can hide what
// merging the change does, so the diff is of what the trial merge changes on
// the base, with the contents of both sides at hand.
func TestRepoDiffWithSeveralMergeBasesListsWhatTheMergeChanges(t *testing.T) {
	canonical := initCanonical(t)
	main, head := crissCross(t, canonical)

	rec := repoRequest(t, canonical, handleRepoDiff, http.MethodGet, "/api/repo/diff?base=main&head=task/2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status %d: %s", rec.Code, rec.Body)
	}
	var diff repoDiff
	if err := json.Unmarshal(rec.Body.Bytes(), &diff); err != nil {
		t.Fatalf("decoding diff: %v", err)
	}
	body, _ := json.Marshal(repoTrialMerge{Source: head, Target: main})
	trial := repoRequest(t, canonical, handleRepoTrialMerge, http.MethodPost, "/api/repo/pipeline/trial-merge", bytes.NewReader(body))
	var merged repoTrialMergeResult
	json.Unmarshal(trial.Body.Bytes(), &merged)
	if diff.MergeBases != 2 || diff.From != main || diff.To != merged.SHA || merged.SHA == "" || diff.HeadSHA != head {
		t.Fatalf("diff = %+v, trial merge %+v", diff, merged)
	}
	want := []repoDiffFile{
		{Path: ".devpad/pipeline.yml", Status: "D", Deletions: 1},
		{Path: "change.txt", Status: "A", Additions: 1},
	}
	if !slices.Equal(diff.Files, want) {
		t.Fatalf("files = %+v, want %+v", diff.Files, want)
	}
	rec = repoRequest(t, canonical, handleRepoFile, http.MethodGet, "/api/repo/file?rev="+diff.To+"&path=change.txt", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "change\n" {
		t.Fatalf("file at the trial merge: %d %q", rec.Code, rec.Body)
	}
}

// A merge told to leave paths unchanged compares the target with the very
// tree it would land, so a change that removes the pipeline file through
// its history is refused, as one that changes it directly is.
func TestRepoMergeLeavesUnchangedPathsAsTheTargetHasThem(t *testing.T) {
	pipeline := []string{".devpad/pipeline.yml", ".devpad/pipeline.yaml"}
	t.Run("through several merge bases", func(t *testing.T) {
		canonical := initCanonical(t)
		main, _ := crissCross(t, canonical)
		for _, strategy := range []string{"merge", "squash"} {
			rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/2", Strategy: strategy, UnchangedPaths: pipeline})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "would change .devpad/pipeline.yml") || runGit(t, canonical, "rev-parse", "main") != main {
				t.Fatalf("%s: expected 409 leaving main alone, got %d %s", strategy, rec.Code, rec.Body)
			}
		}
		// The user may merge it.
		if rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/2"}); rec.Code != http.StatusOK {
			t.Fatalf("merge without unchanged paths: %d %s", rec.Code, rec.Body)
		}
		if files := runGit(t, canonical, "ls-tree", "-r", "--name-only", "main"); strings.Contains(files, "pipeline") {
			t.Fatalf("expected the merge to remove the pipeline file, main has %q", files)
		}
	})

	t.Run("directly", func(t *testing.T) {
		canonical := initCanonical(t)
		sandbox := seedSandbox(t, canonical, "task/1")
		if err := os.Mkdir(filepath.Join(sandbox, ".devpad"), 0o755); err != nil {
			t.Fatal(err)
		}
		commitFile(t, sandbox, ".devpad/pipeline.yaml", "jobs: {}\n")
		publish(t, canonical, sandbox, "task/1")
		other := seedSandbox(t, canonical, "task/2")
		commitFile(t, other, "work.txt", "work")
		publish(t, canonical, other, "task/2")
		main := runGit(t, canonical, "rev-parse", "main")

		for _, strategy := range []string{"fast-forward", "merge", "squash"} {
			rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", Strategy: strategy, UnchangedPaths: pipeline})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "would change .devpad/pipeline.yaml") || runGit(t, canonical, "rev-parse", "main") != main {
				t.Fatalf("%s: expected 409 leaving main alone, got %d %s", strategy, rec.Code, rec.Body)
			}
		}
		// A change that leaves them alone merges.
		if rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/2", UnchangedPaths: pipeline}); rec.Code != http.StatusOK {
			t.Fatalf("merge leaving the paths alone: %d %s", rec.Code, rec.Body)
		}
	})

	// A directory stands for everything inside it, as the skills' roots
	// do for an automatic merge.
	t.Run("inside a directory", func(t *testing.T) {
		canonical := initCanonical(t)
		sandbox := seedSandbox(t, canonical, "task/1")
		if err := os.MkdirAll(filepath.Join(sandbox, ".devpad", "skills", "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		commitFile(t, sandbox, ".devpad/skills/x/SKILL.md", "---\nname: x\ndescription: x\n---\n")
		publish(t, canonical, sandbox, "task/1")
		main := runGit(t, canonical, "rev-parse", "main")
		keep := []string{"AGENTS.md", ".devpad/skills"}
		for _, strategy := range []string{"fast-forward", "merge", "squash"} {
			rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", Strategy: strategy, UnchangedPaths: keep})
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "would change .devpad/skills/x/SKILL.md") || runGit(t, canonical, "rev-parse", "main") != main {
				t.Fatalf("%s: expected 409 leaving main alone, got %d %s", strategy, rec.Code, rec.Body)
			}
		}
		// A directory whose name only starts the same is another.
		if rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", UnchangedPaths: []string{".devpad/skill"}}); rec.Code != http.StatusOK {
			t.Fatalf("merge leaving .devpad/skill alone: %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("paths that aren't clean", func(t *testing.T) {
		canonical := initCanonical(t)
		for _, paths := range [][]string{{"../x"}, {"/etc/passwd"}, {"-x"}, {""}, slices.Repeat([]string{"a"}, maxUnchangedPaths+1)} {
			if rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1", UnchangedPaths: paths}); rec.Code != http.StatusBadRequest {
				t.Errorf("%q: expected 400, got %d %s", paths, rec.Code, rec.Body)
			}
		}
	})
}

func TestReportedConflictsKeepAMergesErrorSmall(t *testing.T) {
	many := make([]string, 5000)
	for i := range many {
		many[i] = fmt.Sprintf("src/file%04d.go", i)
	}
	if got := reportedConflicts(many); len(got) != maxReportedConflicts || got[0] != many[0] {
		t.Fatalf("named %d of 5000 paths, want %d", len(got), maxReportedConflicts)
	}
	long := []string{strings.Repeat("a", maxReportedConflictBytes/2), strings.Repeat("b", maxReportedConflictBytes/2), "c"}
	if got := reportedConflicts(long); len(got) != 2 {
		t.Fatalf("named %d long paths, want the 2 that fit", len(got))
	}
	few := []string{"a.go", "b.go"}
	if got := reportedConflicts(few); !slices.Equal(got, few) {
		t.Fatalf("named %q, want %q", got, few)
	}
	// However its bytes are escaped, the most a merge names fits in what
	// devpad reads of an error, a megabyte.
	escaping := make([]string, 2*maxReportedConflicts)
	for i := range escaping {
		escaping[i] = strings.Repeat("\x01", maxReportedConflictBytes/maxReportedConflicts)
	}
	reported := reportedConflicts(escaping)
	body, err := json.Marshal(map[string]any{"error": "task/1 conflicts with main", "conflicts": reported})
	if err != nil {
		t.Fatal(err)
	}
	if len(reported) != maxReportedConflicts || len(body) >= 1<<20 {
		t.Fatalf("%d paths escape to %d bytes", len(reported), len(body))
	}
}

func TestRepoMergeCountsTheConflictsItLeavesOut(t *testing.T) {
	canonical := initCanonical(t)
	sandbox := seedSandbox(t, canonical, "task/1")
	clone := t.TempDir()
	runGit(t, clone, "clone", "--quiet", canonical, ".")
	conflicting := maxReportedConflicts + 1
	for _, side := range []struct{ dir, content string }{{sandbox, "from the task"}, {clone, "from main"}} {
		for i := range conflicting {
			if err := os.WriteFile(filepath.Join(side.dir, fmt.Sprintf("file%04d.txt", i)), []byte(side.content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		runGit(t, side.dir, "add", "-A")
		runGit(t, side.dir, "commit", "--quiet", "-m", side.content)
	}
	publish(t, canonical, sandbox, "task/1")
	runGit(t, clone, "push", "--quiet", "origin", "HEAD:main")

	rec := mergeRequest(t, canonical, repoMergeRequest{Source: "task/1"})
	var body struct {
		Error         string   `json:"error"`
		Conflicts     []string `json:"conflicts"`
		ConflictCount int      `json:"conflict_count"`
	}
	if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("expected 409 for a conflict, got %d", rec.Code)
	}
	if body.Error != "task/1 conflicts with main" || len(body.Conflicts) != maxReportedConflicts || body.ConflictCount != conflicting {
		t.Fatalf("got error %q, %d conflicts named and a count of %d", body.Error, len(body.Conflicts), body.ConflictCount)
	}
}
