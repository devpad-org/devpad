package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	defaultSearchResults = 100
	maxSearchResults     = 500
	maxSearchContext     = 10
	// maxSearchFileBytes is the largest file a search reads.
	maxSearchFileBytes = 1 << 20
	// binarySniffBytes is how much of a file is checked for a NUL byte,
	// which marks it binary, as git does.
	binarySniffBytes = 8000
	maxSearchLineLen = 200
)

// searchSkippedDirs are directories of dependencies and caches a search
// leaves out unless its path filter names them.
var searchSkippedDirs = []string{"node_modules", "vendor", "__pycache__"}

// errListingSearchFiles marks a search that could not list the files it
// reads, which is the workspace's fault rather than the request's.
var errListingSearchFiles = errors.New("listing the files to search")

// searchResult is a matching line, with the lines around it when the
// search asks for context.
type searchResult struct {
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Content string   `json:"content"`
	Before  []string `json:"before,omitempty"`
	After   []string `json:"after,omitempty"`
}

type searchRequest struct {
	Pattern    string `json:"pattern"`
	PathFilter string `json:"path_filter"`
	MaxResults int    `json:"max_results"`
	// ContextLines asks for this many lines before and after each match.
	ContextLines int `json:"context_lines"`
	// FilesOnly asks for the paths of matching files instead of lines. With
	// no pattern, every file the path filter matches does.
	FilesOnly bool `json:"files_only"`
}

type searchResponse struct {
	Results []searchResult `json:"results"`
	Files   []string       `json:"files,omitempty"`
	Count   int            `json:"count"`
	// Truncated says the search stopped at its most results, and more
	// match.
	Truncated bool `json:"truncated,omitempty"`
}

func handleSearchFiles(w http.ResponseWriter, r *http.Request) {
	var req searchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Pattern == "" && !req.FilesOnly {
		writeErr(w, http.StatusBadRequest, "pattern is required")
		return
	}
	resp, err := searchFiles(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errListingSearchFiles) {
			status = http.StatusInternalServerError
		}
		writeErr(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func searchFiles(ctx context.Context, req searchRequest) (*searchResponse, error) {
	if req.MaxResults <= 0 {
		req.MaxResults = defaultSearchResults
	}
	req.MaxResults = min(req.MaxResults, maxSearchResults)
	req.ContextLines = clampInt(req.ContextLines, 0, maxSearchContext)

	var re *regexp.Regexp
	if req.Pattern != "" {
		var err error
		if re, err = regexp.Compile(req.Pattern); err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
	}
	matchers, err := newPathMatcher(req.PathFilter)
	if err != nil {
		return nil, err
	}
	paths, err := searchPaths(ctx, req.PathFilter)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errListingSearchFiles, err)
	}
	matchPath := matchers.choose(paths)

	resp := &searchResponse{Results: []searchResult{}}
	found := 0
	for _, rel := range paths {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !matchPath(rel) {
			continue
		}
		var matches []searchResult
		if re != nil {
			contextLines := req.ContextLines
			if req.FilesOnly {
				contextLines = 0
			}
			if matches = searchFile(rel, re, contextLines); len(matches) == 0 {
				continue
			}
		} else if !isSearchableFile(rel) {
			continue
		}

		if req.FilesOnly {
			if found == req.MaxResults {
				resp.Truncated = true
				break
			}
			resp.Files = append(resp.Files, rel)
			found++
			continue
		}
		if room := req.MaxResults - found; len(matches) > room {
			resp.Results = append(resp.Results, matches[:room]...)
			resp.Truncated = true
			break
		}
		resp.Results = append(resp.Results, matches...)
		found += len(matches)
	}
	resp.Count = found
	return resp, nil
}

// searchPaths lists the files a search reads, relative to the workspace
// root. In a git checkout they are the files git tracks and the new ones it
// does not ignore, so build output is left out and tracked dotfiles such as
// .devpad/ are in; elsewhere they are a walk that skips hidden directories.
// Either way the dependency directories are left out unless the filter
// names them, when they are in even where git ignores them, with the
// packages linked into them, as pnpm links each one in.
func searchPaths(ctx context.Context, filter string) ([]string, error) {
	var skipped, named []string
	for _, dir := range searchSkippedDirs {
		if strings.Contains(filter, dir) {
			named = append(named, dir)
		} else {
			skipped = append(skipped, dir)
		}
	}
	paths, err := gitSearchPaths(ctx, workspaceRoot, skipped, named, maxNestedSearchRepos)
	if err != nil {
		return walkSearchPaths(ctx, workspaceRoot, "", skipped, named)
	}
	return paths, nil
}

// maxNestedSearchRepos is how many repos deep a search follows submodules
// and repos nested in the workspace's.
const maxNestedSearchRepos = 3

// gitSearchPaths lists the files git tracks in the repo at dir and the new
// ones it does not ignore, relative to dir and leaving out the skipped
// directories, and the files on disk in the named ones git ignores. Git
// lists a submodule, or a repo nested in this one, as a single entry; its
// files are those its own repo lists, depth repos down.
func gitSearchPaths(ctx context.Context, dir string, skipped, named []string, depth int) ([]string, error) {
	tracked, err := gitCommandIn(ctx, dir, "ls-files", "-z", "--stage").Output()
	if err != nil {
		return nil, err
	}
	untracked, err := gitCommandIn(ctx, dir, "ls-files", "-z", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, err
	}
	var paths, repos []string
	for _, entry := range nulSeparated(tracked) {
		// Each entry is "<mode> <object> <stage>\t<path>", and a conflicted
		// file has one for each of its stages.
		meta, path, ok := strings.Cut(entry, "\t")
		switch {
		case !ok:
		case strings.HasPrefix(meta, "160000 "):
			repos = append(repos, path)
		default:
			paths = append(paths, path)
		}
	}
	for _, path := range nulSeparated(untracked) {
		if repo, ok := strings.CutSuffix(path, "/"); ok {
			repos = append(repos, repo)
		} else {
			paths = append(paths, path)
		}
	}
	paths = slices.DeleteFunc(paths, func(rel string) bool { return inSkippedDir(rel, skipped) })
	if len(named) > 0 {
		ignored, err := ignoredSearchPaths(ctx, dir, skipped, named)
		if err != nil {
			return nil, err
		}
		paths = append(paths, ignored...)
	}

	for _, repo := range repos {
		if depth == 0 || inSkippedDir(repo, skipped) {
			continue
		}
		full := filepath.Join(dir, repo)
		// A submodule that is not checked out has no files, and git run in
		// its empty directory would list the outer repo's.
		if _, err := os.Lstat(filepath.Join(full, ".git")); err != nil {
			continue
		}
		nested, err := gitSearchPaths(ctx, full, skipped, named, depth-1)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			// The search goes on without the files of a repo git cannot
			// read, such as one it does not trust.
			log.Printf("search: leaving out the repo at %s: %v", repo, err)
			continue
		}
		for _, rel := range nested {
			paths = append(paths, repo+"/"+rel)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

// ignoredSearchPaths lists the files in the repo at dir that git ignores
// and that lie in one of the named directories, such as node_modules,
// which is ignored more often than not, relative to dir. Git lists an
// ignored directory as one entry, whose files are walked on disk.
func ignoredSearchPaths(ctx context.Context, dir string, skipped, named []string) ([]string, error) {
	ignored, err := gitCommandIn(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory").Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, path := range nulSeparated(ignored) {
		if !inSkippedDir(path, named) {
			continue
		}
		sub, isDir := strings.CutSuffix(path, "/")
		if !isDir {
			paths = append(paths, path)
			continue
		}
		walked, err := walkSearchPaths(ctx, dir, sub, skipped, named)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			// The search goes on without a directory gone or unreadable.
			log.Printf("search: leaving out %s: %v", sub, err)
			continue
		}
		paths = append(paths, walked...)
	}
	return paths, nil
}

// nulSeparated splits git's -z output into its entries.
func nulSeparated(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// inSkippedDir reports whether a path lies in one of the skipped
// directories.
func inSkippedDir(rel string, skipped []string) bool {
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if slices.Contains(skipped, part) {
			return true
		}
	}
	return false
}

// walkSearchPaths lists the files on disk under dir's directory sub, or
// all of dir's when sub is empty, relative to dir, leaving out the hidden
// and skipped directories below it. In a named directory it also lists the
// files of a directory a link leads to, under the link's path, as pnpm
// links each package into node_modules from the hidden node_modules/.pnpm.
// It fails only when it cannot read sub itself, or the search ends; a file
// or directory below it that it cannot read is left out.
func walkSearchPaths(ctx context.Context, dir, sub string, skipped, named []string) ([]string, error) {
	root := filepath.Join(dir, sub)
	workspace, err := filepath.EvalSymlinks(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolving %s: %w", workspaceRoot, err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("walking %s: %w", root, err)
	}
	w := &searchWalk{ctx: ctx, workspace: workspace, skipped: skipped, named: named, followed: map[string]bool{}}
	if !w.inWorkspace(real) {
		return nil, nil
	}
	if err := w.walk(real, filepath.ToSlash(sub)); err != nil {
		return nil, fmt.Errorf("walking %s: %w", root, err)
	}
	return w.paths, nil
}

// searchWalk is a walk of the files a search reads.
type searchWalk struct {
	ctx context.Context
	// workspace is the workspace root with its links resolved.
	workspace      string
	skipped, named []string
	// followed holds the directories links have led the walk to.
	followed map[string]bool
	paths    []string
}

// walk lists the files under real, a directory with its links resolved,
// by their paths under rel, the path the search knows real by.
func (w *searchWalk) walk(real, rel string) error {
	return filepath.WalkDir(real, func(path string, d fs.DirEntry, err error) error {
		switch {
		case w.ctx.Err() != nil:
			return w.ctx.Err()
		case err != nil && path == real:
			return err
		case err != nil:
			return nil
		}
		at := rel
		if path != real {
			at = filepath.ToSlash(filepath.Join(rel, strings.TrimPrefix(path, real+string(filepath.Separator))))
		}
		switch {
		case d.IsDir():
			if name := d.Name(); path != real && (strings.HasPrefix(name, ".") || slices.Contains(w.skipped, name)) {
				return filepath.SkipDir
			}
			return nil
		case d.Type()&fs.ModeSymlink != 0 && inSkippedDir(at, w.named):
			if followed, err := w.follow(path, at); followed || err != nil {
				return err
			}
		}
		w.paths = append(w.paths, at)
		return nil
	})
}

// follow walks the directory the link at path leads to, by the link's
// path rel, and reports whether it did. It follows a link only into the
// workspace, as read_file opens a path through a link only there, and to a
// directory no link has led to, which neither holds the link: either would
// walk the same files again, or a loop of links forever.
func (w *searchWalk) follow(path, rel string) (bool, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil || !w.inWorkspace(target) || w.followed[target] || within(filepath.Dir(path), target) {
		return false, nil
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		return false, nil
	}
	w.followed[target] = true
	if err := w.walk(target, rel); err != nil {
		if w.ctx.Err() != nil {
			return true, w.ctx.Err()
		}
		// The walk goes on without a directory it cannot read.
		log.Printf("search: leaving out %s, a link to %s: %v", rel, target, err)
		return false, nil
	}
	return true, nil
}

func (w *searchWalk) inWorkspace(path string) bool {
	return within(path, w.workspace)
}

// within reports whether path is dir or lies under it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// readSearchable reads a regular file small enough to search, reporting
// false for anything else and for a binary file.
func readSearchable(rel string) ([]byte, bool) {
	path := filepath.Join(workspaceRoot, rel)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSearchFileBytes {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data[:min(len(data), binarySniffBytes)], 0) >= 0 {
		return nil, false
	}
	return data, true
}

// isSearchableFile reports whether a search would read the file, for a
// files_only search without a pattern.
func isSearchableFile(rel string) bool {
	info, err := os.Lstat(filepath.Join(workspaceRoot, rel))
	return err == nil && info.Mode().IsRegular()
}

// searchFile returns the lines of a file that match, each with the lines
// around it that contextLines asks for.
func searchFile(rel string, re *regexp.Regexp, contextLines int) []searchResult {
	data, ok := readSearchable(rel)
	if !ok || len(data) == 0 {
		return nil
	}
	// A file's last line ends in a newline, which no line follows.
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	var results []searchResult
	for i, line := range lines {
		if !re.MatchString(line) {
			continue
		}
		result := searchResult{File: filepath.ToSlash(rel), Line: i + 1, Content: truncate(line, maxSearchLineLen)}
		if contextLines > 0 {
			result.Before = truncateAll(lines[max(i-contextLines, 0):i])
			result.After = truncateAll(lines[i+1 : min(i+1+contextLines, len(lines))])
		}
		results = append(results, result)
	}
	return results
}

func truncateAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = truncate(line, maxSearchLineLen)
	}
	return out
}

// truncate cuts s to at most maxLen bytes, on a character.
func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// pathMatchers are the ways a search's path filter may pick paths, of
// which choose takes one.
type pathMatchers struct {
	// names reads brackets as part of names, when the filter has them.
	names func(string) bool
	// glob reads them as sets of characters, or is the one way there is.
	glob func(string) bool
}

// newPathMatcher reads a search's path filter. A filter with glob
// characters is a glob, where * and ? stay within a directory, ** spans
// directories, [abc] is one of its characters and {a,b} is either glob, matched
// against the end of a path from a directory boundary: *.ts matches every
// .ts file, and internal/**/*.go every .go file under any internal/. A glob
// ending in / matches everything below the directories it matches, as
// packages/*/src/ does. Any other filter is text a path contains, such as
// src/. An empty filter matches every path.
//
// Brackets are also part of names, as in the [id] directories of Next.js
// and SvelteKit routes, so a filter with them is also read with them as
// themselves: app/[id]/*.tsx as a glob for app/[id]/page.tsx, and app/[id]/,
// with no other glob characters, as text.
func newPathMatcher(filter string) (pathMatchers, error) {
	switch {
	case filter == "":
		return pathMatchers{glob: func(string) bool { return true }}, nil
	case !strings.ContainsAny(filter, "*?[{"):
		return pathMatchers{glob: func(rel string) bool { return strings.Contains(filepath.ToSlash(rel), filter) }}, nil
	}
	var m pathMatchers
	if re, err := globRegexp(filter, false); err == nil {
		m.glob = func(rel string) bool { return re.MatchString(filepath.ToSlash(rel)) }
	} else if !strings.Contains(filter, "[") {
		return m, fmt.Errorf("invalid path_filter: %w", err)
	}
	if strings.Contains(filter, "[") {
		literal, err := globRegexp(filter, true)
		if err != nil {
			return m, fmt.Errorf("invalid path_filter: %w", err)
		}
		text := !strings.ContainsAny(filter, "*?{")
		m.names = func(rel string) bool {
			rel = filepath.ToSlash(rel)
			return literal.MatchString(rel) || text && strings.Contains(rel, filter)
		}
	}
	return m, nil
}

// choose reads brackets as part of names when any of the paths has them
// so, and otherwise as sets of characters.
func (m pathMatchers) choose(paths []string) func(string) bool {
	if m.names == nil {
		return m.glob
	}
	if m.glob == nil || slices.ContainsFunc(paths, m.names) {
		return m.names
	}
	return m.glob
}

// globRegexp compiles a path filter's glob, with literalBrackets taking
// [ and ] as themselves rather than as a set of characters.
func globRegexp(glob string, literalBrackets bool) (*regexp.Regexp, error) {
	pattern, err := globPattern(glob, literalBrackets)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(glob, "/") {
		// No path ends in /, so a glob that does names directories.
		pattern += `.*`
	}
	return regexp.Compile(`^(?:.*/)?` + pattern + `$`)
}

// globPattern translates a glob into a regular expression, each of the
// alternatives in a {a,b} a glob of its own.
func globPattern(glob string, literalBrackets bool) (string, error) {
	var b strings.Builder
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '*':
			switch {
			case strings.HasPrefix(glob[i:], "**/"):
				b.WriteString(`(?:.*/)?`)
				i += 2
			case strings.HasPrefix(glob[i:], "**"):
				b.WriteString(`.*`)
				i++
			default:
				b.WriteString(`[^/]*`)
			}
		case '?':
			b.WriteString(`[^/]`)
		case '[':
			if literalBrackets {
				b.WriteString(`\[`)
				continue
			}
			end := strings.IndexByte(glob[i+1:], ']')
			if end < 0 {
				return "", fmt.Errorf("%q has a [ without a ]", glob)
			}
			class := glob[i+1 : i+1+end]
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i += end + 1
		case '{':
			alternatives, n, ok := braceAlternatives(glob[i:])
			if !ok {
				return "", fmt.Errorf("%q has a { without a }", glob)
			}
			patterns := make([]string, len(alternatives))
			for j, alternative := range alternatives {
				pattern, err := globPattern(alternative, literalBrackets)
				if err != nil {
					return "", err
				}
				patterns[j] = pattern
			}
			b.WriteString("(?:" + strings.Join(patterns, "|") + ")")
			i += n - 1
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
		}
	}
	return b.String(), nil
}

// braceAlternatives splits the {a,b} that glob starts with into its
// alternatives, and says how long it is, or false when its { is not
// closed. A {} inside it belongs to the alternative that holds it.
func braceAlternatives(glob string) ([]string, int, bool) {
	var alternatives []string
	depth, from := 0, 1
	for i := 0; i < len(glob); i++ {
		switch glob[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return append(alternatives, glob[from:i]), i + 1, true
			}
		case ',':
			if depth == 1 {
				alternatives = append(alternatives, glob[from:i])
				from = i + 1
			}
		}
	}
	return nil, 0, false
}
