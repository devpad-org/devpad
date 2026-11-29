package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// searchTree writes files under a new workspace root, path to content.
func searchTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	withWorkspaceRoot(t, root)
	return root
}

func search(t *testing.T, req searchRequest) *searchResponse {
	t.Helper()
	resp, err := searchFiles(context.Background(), req)
	if err != nil {
		t.Fatalf("search %+v: %v", req, err)
	}
	return resp
}

func resultFiles(resp *searchResponse) []string {
	var files []string
	for _, r := range resp.Results {
		if !slices.Contains(files, r.File) {
			files = append(files, r.File)
		}
	}
	return files
}

func TestSearchInAGitCheckoutReadsWhatGitWouldTrack(t *testing.T) {
	root := searchTree(t, map[string]string{
		".gitignore":            "dist/\n*.log\n",
		"main.go":               "func needle() {}\n",
		".devpad/pipeline.yml":  "run: needle\n",
		".github/workflows/ci":  "needle\n",
		"dist/bundle.js":        "needle\n",
		"debug.log":             "needle\n",
		"new.go":                "needle\n",
		"vendor/lib/lib.go":     "needle\n",
		"web/node_modules/x.js": "needle\n",
	})
	runGit(t, root, "init", "-q")
	runGit(t, root, "add", ".gitignore", "main.go", ".devpad", ".github", "vendor", "web")
	runGit(t, root, "commit", "-q", "-m", "init")

	got := resultFiles(search(t, searchRequest{Pattern: "needle"}))
	want := []string{".devpad/pipeline.yml", ".github/workflows/ci", "main.go", "new.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("searched %q, want %q", got, want)
	}
	if got := resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "vendor/"})); !slices.Equal(got, []string{"vendor/lib/lib.go"}) {
		t.Fatalf("a filter naming vendor searched %q", got)
	}
}

func TestSearchReadsIgnoredDependencyDirectoriesAFilterNames(t *testing.T) {
	root := searchTree(t, map[string]string{
		".gitignore":                          "node_modules/\ndist/\n",
		"main.go":                             "needle\n",
		"node_modules/react/index.js":         "needle\n",
		"node_modules/react/.cache/x.js":      "needle\n",
		"node_modules/react/vendor/v.js":      "needle\n",
		"web/node_modules/lib/lib.js":         "needle\n",
		"dist/node_modules_report.txt":        "needle\n",
		"node_modules_notes/not-a-dependency": "needle\n",
	})
	runGit(t, root, "init", "-q")
	runGit(t, root, "add", ".gitignore", "main.go")
	runGit(t, root, "commit", "-q", "-m", "init")

	if got := resultFiles(search(t, searchRequest{Pattern: "needle"})); !slices.Equal(got, []string{"main.go", "node_modules_notes/not-a-dependency"}) {
		t.Fatalf("without a filter naming node_modules, searched %q", got)
	}
	got := resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "node_modules/"}))
	want := []string{"node_modules/react/index.js", "web/node_modules/lib/lib.js"}
	if !slices.Equal(got, want) {
		t.Fatalf("a filter naming node_modules searched %q, want %q", got, want)
	}
	got = resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "node_modules/react"}))
	if !slices.Equal(got, []string{"node_modules/react/index.js"}) {
		t.Fatalf("a filter naming node_modules/react searched %q", got)
	}
}

// pnpmTree writes a workspace whose node_modules is laid out as pnpm lays
// it out, each package in node_modules/.pnpm and linked in from there, with
// links that lead back up, in a loop and out of the workspace.
func pnpmTree(t *testing.T) string {
	t.Helper()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.js"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := searchTree(t, map[string]string{
		".gitignore":           "node_modules/\n",
		"main.go":              "needle\n",
		"packages/ui/index.ts": "needle\n",
		"node_modules/.pnpm/react@18.3.1/node_modules/react/index.js":        "needle\n",
		"node_modules/.pnpm/react@18.3.1/node_modules/loose-envify/index.js": "needle\n",
		"node_modules/.pnpm/a@1.0.0/node_modules/a/x.js":                     "needle\n",
		"node_modules/.pnpm/b@1.0.0/node_modules/b/y.js":                     "needle\n",
	})
	for link, target := range map[string]string{
		"node_modules/react":    ".pnpm/react@18.3.1/node_modules/react",
		"node_modules/@acme/ui": "../../packages/ui",
		"node_modules/outside":  outside,
		"node_modules/.pnpm/react@18.3.1/node_modules/react/up": "..",
		"node_modules/a": ".pnpm/a@1.0.0/node_modules/a",
		"node_modules/.pnpm/a@1.0.0/node_modules/a/b": "../../../b@1.0.0/node_modules/b",
		"node_modules/.pnpm/b@1.0.0/node_modules/b/a": "../../../a@1.0.0/node_modules/a",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, link)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestSearchReadsThePackagesLinkedIntoADependencyDirectory(t *testing.T) {
	root := pnpmTree(t)
	runGit(t, root, "init", "-q")
	runGit(t, root, "add", ".gitignore", "main.go", "packages")
	runGit(t, root, "commit", "-q", "-m", "init")

	if got := resultFiles(search(t, searchRequest{Pattern: "needle"})); !slices.Equal(got, []string{"main.go", "packages/ui/index.ts"}) {
		t.Fatalf("without a filter naming node_modules, searched %q", got)
	}
	// The packages linked in, by the paths the code imports them by, each
	// once however links loop, and none from outside the workspace.
	got := resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "node_modules/"}))
	want := []string{"node_modules/@acme/ui/index.ts", "node_modules/a/b/y.js", "node_modules/a/x.js", "node_modules/react/index.js"}
	if !slices.Equal(got, want) {
		t.Fatalf("a filter naming node_modules searched %q, want %q", got, want)
	}
	if got := resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "node_modules/react"})); !slices.Equal(got, []string{"node_modules/react/index.js"}) {
		t.Fatalf("a filter naming node_modules/react searched %q", got)
	}
	if resp := search(t, searchRequest{FilesOnly: true, PathFilter: "node_modules/react/**"}); !slices.Equal(resp.Files, []string{"node_modules/react/index.js"}) {
		t.Fatalf("files in node_modules/react: %q", resp.Files)
	}
}

func TestSearchOutsideAGitCheckoutReadsThePackagesLinkedIntoADependencyDirectory(t *testing.T) {
	pnpmTree(t)
	got := resultFiles(search(t, searchRequest{Pattern: "needle", PathFilter: "node_modules/"}))
	want := []string{"node_modules/@acme/ui/index.ts", "node_modules/a/b/y.js", "node_modules/a/x.js", "node_modules/react/index.js"}
	if !slices.Equal(got, want) {
		t.Fatalf("a filter naming node_modules searched %q, want %q", got, want)
	}
}

func TestSearchStopsWalkingWhenTheSearchEnds(t *testing.T) {
	root := searchTree(t, map[string]string{"a.go": "needle\n"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := walkSearchPaths(ctx, root, "", nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("walked a cancelled search, got %v", err)
	}
}

func TestSearchReadsSubmodulesAndNestedRepos(t *testing.T) {
	lib := t.TempDir()
	if err := os.WriteFile(filepath.Join(lib, "lib.go"), []byte("func needle() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, lib, "init", "-q")
	runGit(t, lib, "add", ".")
	runGit(t, lib, "commit", "-q", "-m", "lib")

	root := searchTree(t, map[string]string{
		"main.go":                   "needle\n",
		"nested/.gitignore":         "build/\n",
		"nested/a.go":               "needle\n",
		"nested/new.go":             "needle\n",
		"nested/build/out.js":       "needle\n",
		"nested/node_modules/x.js":  "needle\n",
		"nested/deeper/b.go":        "needle\n",
		"nested/deeper/ignored.log": "needle\n",
	})
	runGit(t, root, "init", "-q")
	runGit(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", lib, "lib")
	runGit(t, root, "add", "main.go")
	runGit(t, root, "commit", "-q", "-m", "init")
	runGit(t, filepath.Join(root, "nested"), "init", "-q")
	runGit(t, filepath.Join(root, "nested"), "add", ".gitignore", "a.go")
	runGit(t, filepath.Join(root, "nested"), "commit", "-q", "-m", "nested")
	if err := os.WriteFile(filepath.Join(root, "nested", "deeper", ".gitignore"), []byte("*.log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Join(root, "nested", "deeper"), "init", "-q")

	got := resultFiles(search(t, searchRequest{Pattern: "needle"}))
	want := []string{"lib/lib.go", "main.go", "nested/a.go", "nested/deeper/b.go", "nested/new.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("searched %q, want %q", got, want)
	}

	// A submodule that is not checked out has nothing to search.
	if err := os.RemoveAll(filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	got = resultFiles(search(t, searchRequest{Pattern: "needle"}))
	if want := []string{"main.go", "nested/a.go", "nested/deeper/b.go", "nested/new.go"}; !slices.Equal(got, want) {
		t.Fatalf("with lib/ empty, searched %q, want %q", got, want)
	}
}

func TestSearchOutsideAGitCheckoutSkipsHiddenAndDependencyDirectories(t *testing.T) {
	searchTree(t, map[string]string{
		"main.go":            "needle\n",
		".cache/x":           "needle\n",
		"node_modules/a.js":  "needle\n",
		"src/.env":           "needle\n",
		"src/__pycache__/x":  "needle\n",
		"src/deep/nested.go": "needle\n",
	})
	got := resultFiles(search(t, searchRequest{Pattern: "needle"}))
	want := []string{"main.go", "src/.env", "src/deep/nested.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("searched %q, want %q", got, want)
	}
}

func TestSearchSkipsBinaryFilesAndSymlinks(t *testing.T) {
	root := searchTree(t, map[string]string{
		"text.txt":  "needle\n",
		"image.bin": "needle\x00\x01",
	})
	if err := os.Symlink(filepath.Join(root, "text.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if got := resultFiles(search(t, searchRequest{Pattern: "needle"})); !slices.Equal(got, []string{"text.txt"}) {
		t.Fatalf("searched %q", got)
	}
}

func TestSearchReturnsContextAroundEachMatch(t *testing.T) {
	searchTree(t, map[string]string{"a.go": "one\ntwo\nneedle\nfour\nfive\nsix\n"})
	resp := search(t, searchRequest{Pattern: "needle", ContextLines: 2})
	if len(resp.Results) != 1 {
		t.Fatalf("results %+v", resp.Results)
	}
	r := resp.Results[0]
	if r.Line != 3 || !slices.Equal(r.Before, []string{"one", "two"}) || !slices.Equal(r.After, []string{"four", "five"}) {
		t.Fatalf("result %+v", r)
	}
	if r := search(t, searchRequest{Pattern: "one", ContextLines: 2}).Results[0]; len(r.Before) != 0 || len(r.After) != 2 {
		t.Fatalf("context at the top of a file %+v", r)
	}
}

func TestSearchFindsNoLineAfterAFilesLastNewline(t *testing.T) {
	searchTree(t, map[string]string{"a.go": "one\nneedle\n", "empty.go": "", "blank.go": "\n"})
	r := search(t, searchRequest{Pattern: "needle", ContextLines: 2}).Results
	if len(r) != 1 || !slices.Equal(r[0].Before, []string{"one"}) || len(r[0].After) != 0 {
		t.Fatalf("context at the end of a file %+v", r)
	}
	// An empty line matches, and a file with no lines has none.
	var found []string
	for _, r := range search(t, searchRequest{Pattern: "^$"}).Results {
		found = append(found, fmt.Sprintf("%s:%d", r.File, r.Line))
	}
	if !slices.Equal(found, []string{"blank.go:1"}) {
		t.Fatalf("empty lines found at %q, want only blank.go:1", found)
	}
}

func TestSearchSaysWhenItStoppedWithMoreToFind(t *testing.T) {
	searchTree(t, map[string]string{"a.go": "x\nx\n", "b.go": "x\n"})
	if resp := search(t, searchRequest{Pattern: "x", MaxResults: 3}); resp.Truncated || resp.Count != 3 {
		t.Fatalf("all of the matches: %+v", resp)
	}
	if resp := search(t, searchRequest{Pattern: "x", MaxResults: 2}); !resp.Truncated || resp.Count != 2 || len(resp.Results) != 2 {
		t.Fatalf("more than the most: %+v", resp)
	}
	if resp := search(t, searchRequest{Pattern: "x", FilesOnly: true, MaxResults: 1}); !resp.Truncated || !slices.Equal(resp.Files, []string{"a.go"}) {
		t.Fatalf("more files than the most: %+v", resp)
	}
}

func TestSearchFilesOnlyFindsFilesByName(t *testing.T) {
	searchTree(t, map[string]string{
		"frontend/src/App.vue":           "<template/>\n",
		"frontend/src/components/A.vue":  "<template/>\n",
		"frontend/src/main.ts":           "import App\n",
		"internal/auth/service.go":       "package auth\n",
		"internal/auth/service_test.go":  "package auth\n",
		"cmd/agent/internal_note.go.txt": "package auth\n",
	})
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{"*.vue", []string{"frontend/src/App.vue", "frontend/src/components/A.vue"}},
		{"src/*.{vue,ts}", []string{"frontend/src/App.vue", "frontend/src/main.ts"}},
		// Each of a {a,b}'s alternatives is a glob, braces inside it too.
		{"{*.ts,*.vue}", []string{"frontend/src/App.vue", "frontend/src/components/A.vue", "frontend/src/main.ts"}},
		{"{components/**,*_test.go}", []string{"frontend/src/components/A.vue", "internal/auth/service_test.go"}},
		{"src/{App,main}.{vue,t?}", []string{"frontend/src/App.vue", "frontend/src/main.ts"}},
		{"{auth/{service,x}.go,main.ts}", []string{"frontend/src/main.ts", "internal/auth/service.go"}},
		{"frontend/**/*.vue", []string{"frontend/src/App.vue", "frontend/src/components/A.vue"}},
		{"internal/**/*_test.go", []string{"internal/auth/service_test.go"}},
		{"internal/", []string{"internal/auth/service.go", "internal/auth/service_test.go"}},
		{"[A-Z]*.vue", []string{"frontend/src/App.vue", "frontend/src/components/A.vue"}},
		// A glob ending in / names directories, whose files it matches.
		{"{auth,components}/", []string{"frontend/src/components/A.vue", "internal/auth/service.go", "internal/auth/service_test.go"}},
		{"frontend/*/", []string{"frontend/src/App.vue", "frontend/src/components/A.vue", "frontend/src/main.ts"}},
	} {
		resp := search(t, searchRequest{FilesOnly: true, PathFilter: tc.filter})
		if !slices.Equal(resp.Files, tc.want) {
			t.Errorf("%s: %q, want %q", tc.filter, resp.Files, tc.want)
		}
	}
	if resp := search(t, searchRequest{Pattern: "package", FilesOnly: true, PathFilter: "*.go"}); !slices.Equal(resp.Files, []string{"internal/auth/service.go", "internal/auth/service_test.go"}) || len(resp.Results) != 0 {
		t.Fatalf("files with matches: %+v", resp)
	}
}

func TestSearchMatchesBracketsInNames(t *testing.T) {
	searchTree(t, map[string]string{
		"app/[id]/page.tsx":          "x\n",
		"app/[id]/layout.tsx":        "x\n",
		"app/i/page.tsx":             "x\n",
		"src/routes/[slug]/+page.ts": "x\n",
		"a.go":                       "x\n",
	})
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		// Route directories named in brackets, as text and in a glob.
		{"app/[id]/", []string{"app/[id]/layout.tsx", "app/[id]/page.tsx"}},
		{"app/[id]/*.tsx", []string{"app/[id]/layout.tsx", "app/[id]/page.tsx"}},
		{"routes/[slug]", []string{"src/routes/[slug]/+page.ts"}},
		// A set of characters still matches as one.
		{"app/[i]/page.tsx", []string{"app/i/page.tsx"}},
		// A [ without a ] is itself.
		{"app/[id", []string{"app/[id]/layout.tsx", "app/[id]/page.tsx"}},
	} {
		resp := search(t, searchRequest{FilesOnly: true, PathFilter: tc.filter})
		if !slices.Equal(resp.Files, tc.want) {
			t.Errorf("%s: %q, want %q", tc.filter, resp.Files, tc.want)
		}
	}
}

func TestSearchRefusesABadFilter(t *testing.T) {
	searchTree(t, map[string]string{"a.go": "x\n"})
	for _, filter := range []string{"*.{go", "{*.go,{a,b}"} {
		if _, err := searchFiles(context.Background(), searchRequest{Pattern: "x", PathFilter: filter}); err == nil || !strings.Contains(err.Error(), "path_filter") {
			t.Fatalf("%s: expected the filter refused, got %v", filter, err)
		}
	}
}

func TestTruncateCutsOnACharacter(t *testing.T) {
	if got := truncate("aé", 2); got != "a…" {
		t.Fatalf("got %q", got)
	}
}
