package project

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/agent"
	"github.com/devpad-org/devpad/internal/agentbin"
	"github.com/devpad-org/devpad/internal/auth"
	"github.com/devpad-org/devpad/internal/container"
	appdb "github.com/devpad-org/devpad/internal/database"
	"github.com/devpad-org/devpad/internal/pipelineid"
	"github.com/devpad-org/devpad/internal/workspace"
	"github.com/mattn/go-sqlite3"
)

// fakeContainers records the Docker resources a project creates and removes.
type fakeContainers struct {
	mu       sync.Mutex
	ip       string
	created  []string
	networks map[string]bool
	volumes  map[string]bool
	removed  []string
	copied   []string
	// onCopy runs when a file is copied into a container, standing in for
	// the agent binary being replaced.
	onCopy func()

	// Images: baseID is devpad's image; images maps each tag built to its
	// labels. buildErr fails builds, buildGate holds them until closed, and
	// builds and removedImages record what happened.
	baseID        string
	images        map[string]map[string]string
	buildErr      error
	buildOutput   string
	buildGate     chan struct{}
	builds        []fakeBuild
	removedImages []string
	inUse         map[string]bool
}

type fakeBuild struct {
	tag        string
	dockerfile string
	opts       container.BuildOptions
}

func (f *fakeContainers) Rename(context.Context, string, string) error { return nil }

func (f *fakeContainers) BuildProjectImage(ctx context.Context, tag string, dockerfile []byte, opts container.BuildOptions) (string, error) {
	f.mu.Lock()
	f.builds = append(f.builds, fakeBuild{tag: tag, dockerfile: string(dockerfile), opts: opts})
	gate := f.buildGate
	f.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return "Step 1/5 : FROM devpad-workspace:latest\n", ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buildErr != nil {
		return f.buildOutput, f.buildErr
	}
	f.images[tag] = opts.Labels
	return f.buildOutput, nil
}

func (f *fakeContainers) ImageID(_ context.Context, ref string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ref == container.WorkspaceImage {
		return f.baseID, nil
	}
	if _, ok := f.images[ref]; ok {
		return "sha256:" + ref, nil
	}
	return "", errors.New("no such image: " + ref)
}

func (f *fakeContainers) ListImages(_ context.Context, label string) ([]container.ImageInfo, error) {
	key, value, _ := strings.Cut(label, "=")
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []container.ImageInfo
	for tag, labels := range f.images {
		if labels[key] == value {
			out = append(out, container.ImageInfo{ID: "sha256:" + tag, Tags: []string{tag}})
		}
	}
	return out, nil
}

func (f *fakeContainers) RemoveImage(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.inUse[ref] {
		return errors.New("conflict: image is being used by a container")
	}
	delete(f.images, ref)
	f.removedImages = append(f.removedImages, ref)
	return nil
}

func (f *fakeContainers) builtTags() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var tags []string
	for _, b := range f.builds {
		tags = append(tags, b.tag)
	}
	return tags
}

func newFakeContainers(ip string) *fakeContainers {
	return &fakeContainers{ip: ip, networks: map[string]bool{}, volumes: map[string]bool{}, baseID: "sha256:base1", images: map[string]map[string]string{}, inUse: map[string]bool{}}
}

func (f *fakeContainers) Create(_ context.Context, opts container.CreateOptions) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	created := fmt.Sprintf("%s vol=%s net=%s", opts.Name, opts.Volume, opts.Network)
	if opts.Image != container.WorkspaceImage && opts.Image != "" {
		created += " image=" + opts.Image
	}
	f.created = append(f.created, created)
	return "container-" + opts.Name, nil
}
func (f *fakeContainers) Start(context.Context, string) error   { return nil }
func (f *fakeContainers) Stop(context.Context, string) error    { return nil }
func (f *fakeContainers) Restart(context.Context, string) error { return nil }
func (f *fakeContainers) Remove(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	return nil
}
func (f *fakeContainers) UpdateResources(context.Context, string, int64, int64) error { return nil }
func (f *fakeContainers) GetIP(context.Context, string, string) (string, error)       { return f.ip, nil }
func (f *fakeContainers) GetEnv(context.Context, string) ([]string, error)            { return nil, nil }
func (f *fakeContainers) Stats(context.Context, string) (*container.ContainerStats, error) {
	return &container.ContainerStats{}, nil
}
func (f *fakeContainers) CreateNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.networks[name] = true
	return nil
}
func (f *fakeContainers) RemoveNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.networks, name)
	return nil
}
func (f *fakeContainers) ConnectToNetwork(context.Context, string, string) error { return nil }
func (f *fakeContainers) EnsureSelfAttached(context.Context, string) error       { return nil }
func (f *fakeContainers) DetachSelf(context.Context, string) error               { return nil }
func (f *fakeContainers) CreateVolume(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes[name] = true
	return nil
}
func (f *fakeContainers) RemoveVolume(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.volumes, name)
	return nil
}
func (f *fakeContainers) Exec(context.Context, string, []string) (string, error) { return "", nil }
func (f *fakeContainers) ExecAttach(context.Context, string) (container.HijackedResponse, error) {
	return container.HijackedResponse{}, nil
}
func (f *fakeContainers) ExecResize(context.Context, string, uint, uint) error { return nil }
func (f *fakeContainers) CopyFileToContainer(_ context.Context, id, path string, _ []byte, _ int64) error {
	f.mu.Lock()
	f.copied = append(f.copied, id+":"+path)
	onCopy := f.onCopy
	f.mu.Unlock()
	if onCopy != nil {
		onCopy()
	}
	return nil
}
func (f *fakeContainers) BuildImage(context.Context, []byte, []byte, string) error { return nil }
func (f *fakeContainers) CreateSidecar(context.Context, container.SidecarSpec) (string, error) {
	return "", nil
}

func (f *fakeContainers) RemoveSidecar(context.Context, string) error { return nil }

func (f *fakeContainers) SidecarHealth(context.Context, string) (container.SidecarHealth, error) {
	return container.SidecarHealth{Running: true, Status: "healthy"}, nil
}

func (f *fakeContainers) PullImage(context.Context, string) error { return nil }

func (f *fakeContainers) DaemonArch(context.Context) (string, error) {
	return "amd64", nil
}

// fakeRepoAgent stands in for the agent in a project's repo container.
type fakeRepoAgent struct {
	mu       sync.Mutex
	version  string // reported agent version; empty means current
	token    string
	initErr  string
	initReq  map[string]any
	branches []agent.RepoRef
	ahead    map[string]int // head branch -> commits ahead of base
	merges   []agent.RepoMergeRequest
	mergeErr map[string]any // error body returned with 409 when set
	pushed   []string
	// branchPushes records each branch pushed for a pull request.
	branchPushes []agent.RepoPushBranchRequest
	// branchFetches records each pull request's branch read, and
	// fetchedSHAs is the commit each branch is at where it is read.
	branchFetches []agent.RepoFetchBranchRequest
	fetchedSHAs   map[string]string
	// fastForwards records each branch moved forward.
	fastForwards []agent.RepoFastForwardRequest
	bundled      []string // branches requested as bundles
	imported     map[string][]byte
	importErr    string
	// importStatus is the status returned with importErr; 400 when unset.
	importStatus int
	// importedFF lists branches imported fast-forward only.
	importedFF []string
	// importedLeases lists imports with a lease, as branch@lease, with
	// ->sha where the import named the commit to publish.
	importedLeases []string
	// initialImports records each initial import's default branch and bundle.
	initialImports []string
	initialErr     string
	// commands records commands run in the repo container, such as writing
	// SSH keys before a push.
	commands []string
	// heads records each branch made the repo's default branch.
	heads []string
	// deleted records each branch deleted, with the sha it had to point at.
	deleted []string
	// upstream is the upstream's branches as last fetched; upstreamStatus
	// what a fetch or status reports, and upstreamErr fails fetches.
	upstream        []agent.RepoRef
	upstreamStatus  agent.UpstreamStatus
	upstreamErr     string
	upstreamFetches int      // fetches started
	upstreamFFs     []string // the protected branches named by each fast-forward
	pushErr         string   // fails pushes with pushStatus, or 502, when set
	pushStatus      int
	// fetchGate, when set, holds each upstream fetch until closed.
	fetchGate chan struct{}
	// setUpstreams records each upstream URL the repo was pointed at;
	// setUpstreamErr fails the first such request with 409.
	setUpstreams   []string
	setUpstreamErr string
	// origin is the repo's upstream URL. Fetches, fast-forwards and pushes
	// that expect another are refused, as the real repo refuses them.
	origin string
	// pins records each pipeline pinned, and pipelineDeletes each pipeline
	// ref deleted.
	pins            []agent.PipelinePin
	pipelineDeletes []string
}

// expectsOrigin refuses a request that expects another upstream than the
// repo's origin.
func (a *fakeRepoAgent) expectsOrigin(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get(agent.UpstreamHeader) != a.origin {
		w.WriteHeader(http.StatusPreconditionFailed)
		json.NewEncoder(w).Encode(map[string]string{"error": "the repo's upstream is not the project's"})
		return false
	}
	return true
}

func (a *fakeRepoAgent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		w.Write([]byte(`{"status":"ok"}`))
		return
	case "/api/version":
		a.mu.Lock()
		version := a.version
		a.mu.Unlock()
		if version == "" {
			version = agentbin.Version
		}
		json.NewEncoder(w).Encode(map[string]string{"version": version})
		return
	}
	if r.URL.Path == "/api/repo/upstream/fetch" {
		a.mu.Lock()
		gate := a.fetchGate
		a.upstreamFetches++
		a.mu.Unlock()
		if gate != nil {
			<-gate
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token == "" || r.Header.Get("X-Devpad-Agent-Token") != a.token {
		http.Error(w, `{"error":"invalid agent token"}`, http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/repo/init":
		json.NewDecoder(r.Body).Decode(&a.initReq)
		if a.initErr != "" {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{"error": a.initErr})
			return
		}
		branch, _ := a.initReq["defaultBranch"].(string)
		a.origin, _ = a.initReq["upstreamUrl"].(string)
		json.NewEncoder(w).Encode(agent.RepoRefs{DefaultBranch: branch})
	case "/api/repo/refs":
		json.NewEncoder(w).Encode(agent.RepoRefs{DefaultBranch: "main", Branches: a.branches})
	case "/api/repo/bundle":
		branch := strings.Join(r.URL.Query()["branch"], ",")
		if ns := r.URL.Query().Get("ns"); ns != "" {
			for _, b := range r.URL.Query()["branch"] {
				if !slices.ContainsFunc(a.upstream, func(ref agent.RepoRef) bool { return ref.Name == b }) {
					w.WriteHeader(http.StatusNotFound)
					json.NewEncoder(w).Encode(map[string]string{"error": "branch not found: " + b})
					return
				}
			}
			branch = ns + ":" + branch
		}
		a.bundled = append(a.bundled, branch)
		w.Write([]byte("bundle-of-" + branch))
	case "/api/repo/upstream/fetch":
		if !a.expectsOrigin(w, r) {
			return
		}
		if a.upstreamErr != "" {
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(map[string]string{"error": a.upstreamErr})
			return
		}
		json.NewEncoder(w).Encode(agent.UpstreamStatus{FetchedAt: a.upstreamStatus.FetchedAt})
	case "/api/repo/upstream":
		var req struct {
			URL string `json:"url"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if a.setUpstreamErr != "" {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{"error": a.setUpstreamErr})
			a.setUpstreamErr = ""
			return
		}
		a.setUpstreams = append(a.setUpstreams, req.URL)
		a.origin = req.URL
		json.NewEncoder(w).Encode(map[string]string{"url": req.URL})
	case "/api/repo/upstream/fast-forward":
		if !a.expectsOrigin(w, r) {
			return
		}
		a.upstreamFFs = append(a.upstreamFFs, strings.Join(r.URL.Query()["protected"], ","))
		json.NewEncoder(w).Encode(a.upstreamStatus)
	case "/api/repo/upstream/status":
		status := a.upstreamStatus
		status.Branches = nil
		for _, b := range a.upstreamStatus.Branches {
			b.FastForwarded = false
			status.Branches = append(status.Branches, b)
		}
		json.NewEncoder(w).Encode(status)
	case "/api/repo/upstream/refs":
		json.NewEncoder(w).Encode(agent.RepoRefs{DefaultBranch: "main", Branches: a.upstream})
	case "/api/repo/diff":
		q := r.URL.Query()
		json.NewEncoder(w).Encode(agent.RepoDiff{BaseSHA: q.Get("base"), HeadSHA: q.Get("head"), Files: []agent.RepoDiffFile{{Path: "a.txt", Status: "A", Additions: 1}}})
	case "/api/repo/file":
		w.Write([]byte("<script>alert(1)</script> at " + r.URL.Query().Get("rev")))
	case "/api/repo/merge":
		var req agent.RepoMergeRequest
		json.NewDecoder(r.Body).Decode(&req)
		a.merges = append(a.merges, req)
		if a.mergeErr != nil {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(a.mergeErr)
			return
		}
		json.NewEncoder(w).Encode(agent.RepoMergeResult{Target: req.Target, SHA: "merged", Strategy: req.Strategy})
	case "/api/command":
		var req struct {
			Command string `json:"command"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		a.commands = append(a.commands, req.Command)
		json.NewEncoder(w).Encode(map[string]any{"output": "", "exit_code": 0})
	case "/api/repo/branch":
		q := r.URL.Query()
		a.deleted = append(a.deleted, q.Get("branch")+"@"+q.Get("sha"))
		a.branches = slices.DeleteFunc(a.branches, func(ref agent.RepoRef) bool { return ref.Name == q.Get("branch") })
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: q.Get("branch"), SHA: "deleted"})
	case "/api/repo/head":
		a.heads = append(a.heads, r.URL.Query().Get("branch"))
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: r.URL.Query().Get("branch"), SHA: "abc"})
	case "/api/repo/push":
		if !a.expectsOrigin(w, r) {
			return
		}
		a.pushed = append(a.pushed, r.URL.Query().Get("branch"))
		if a.pushErr != "" {
			w.WriteHeader(cmp.Or(a.pushStatus, http.StatusBadGateway))
			json.NewEncoder(w).Encode(map[string]string{"error": a.pushErr})
			return
		}
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: r.URL.Query().Get("branch"), SHA: "pushed"})
	case "/api/repo/push-branch":
		var req agent.RepoPushBranchRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.URL == "" && !a.expectsOrigin(w, r) {
			return
		}
		a.branchPushes = append(a.branchPushes, req)
		if a.pushErr != "" {
			w.WriteHeader(cmp.Or(a.pushStatus, http.StatusBadGateway))
			json.NewEncoder(w).Encode(map[string]string{"error": a.pushErr})
			return
		}
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: req.Branch, SHA: req.SHA})
	case "/api/repo/fetch-branch":
		var req agent.RepoFetchBranchRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.URL == "" && !a.expectsOrigin(w, r) {
			return
		}
		a.branchFetches = append(a.branchFetches, req)
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: req.Branch, SHA: a.fetchedSHAs[req.Branch]})
	case "/api/repo/fast-forward":
		var req agent.RepoFastForwardRequest
		json.NewDecoder(r.Body).Decode(&req)
		a.fastForwards = append(a.fastForwards, req)
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: req.Branch, SHA: req.To})
	case "/api/repo/compare":
		q := r.URL.Query()
		json.NewEncoder(w).Encode(agent.RepoComparison{Base: q.Get("base"), Head: q.Get("head"), Ahead: a.ahead[q.Get("head")]})
	case "/api/repo/pipeline-ref":
		if r.Method == http.MethodDelete {
			a.pipelineDeletes = append(a.pipelineDeletes, r.URL.Query().Get("id"))
			json.NewEncoder(w).Encode(map[string]string{"ref": pipelineid.Ref(r.URL.Query().Get("id"))})
			return
		}
		var pin agent.PipelinePin
		json.NewDecoder(r.Body).Decode(&pin)
		a.pins = append(a.pins, pin)
		json.NewEncoder(w).Encode(agent.PipelinePinResult{Ref: pipelineid.Ref(pin.ID), SHA: strings.Repeat("e", 40)})
	case "/api/repo/pipeline-bundle":
		w.Write([]byte("bundle-of-pipeline-" + r.URL.Query().Get("id")))
	case "/api/repo/import-initial":
		if a.initialErr != "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": a.initialErr})
			return
		}
		body, _ := io.ReadAll(r.Body)
		branch := r.URL.Query().Get("defaultBranch")
		a.initialImports = append(a.initialImports, branch+" <- "+string(body))
		json.NewEncoder(w).Encode(agent.RepoRefs{DefaultBranch: branch, Branches: []agent.RepoRef{{Name: branch, SHA: "abc"}}})
	case "/api/repo/import":
		if a.importErr != "" {
			status := a.importStatus
			if status == 0 {
				status = http.StatusBadRequest
			}
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]string{"error": a.importErr})
			return
		}
		body, _ := io.ReadAll(r.Body)
		branch := r.URL.Query().Get("branch")
		a.imported[branch] = body
		if r.URL.Query().Get("ffOnly") == "true" {
			a.importedFF = append(a.importedFF, branch)
		}
		if lease := r.URL.Query().Get("lease"); lease != "" {
			entry := branch + "@" + lease
			if sha := r.URL.Query().Get("sha"); sha != "" {
				entry += "->" + sha
			}
			a.importedLeases = append(a.importedLeases, entry)
		}
		json.NewEncoder(w).Encode(agent.RepoBranch{Branch: branch, SHA: "abc123"})
	default:
		http.NotFound(w, r)
	}
}

// fakeWorkspaces is an in-memory workspace service for sandboxes.
type fakeWorkspaces struct {
	mu     sync.Mutex
	nextID int64
	byID   map[int64]*workspace.Workspace
	seeds  map[int64]string // workspace ID -> base branch + bundle seen
	// startingJobs are the git jobs noted as starting and not yet started,
	// and stopStarting has each asked to stop as soon as it is noted.
	startingJobs map[string]bool
	stopStarting bool
	seedErr      error
	deleteErr    error
	commands     map[int64]string
	startErr     error
	// commandOutput answers reads of a workspace's command output; unset,
	// every command has exited with status 0.
	commandOutput func(id, cursor int64) (*agent.CommandOutput, error)
	stopped       []int64
	// rebuilt records each project workspace rebuild as "id image".
	rebuilt []string
	// db, when set, mirrors deletes into the workspaces table, so rows
	// that reference a workspace go with it.
	db            *sql.DB
	deleted       []int64
	sandboxBundle string
	bundled       []string // project workspace branches bundled
	// branchStatus is what the project workspace reports per branch; a
	// fetch of the branch moves its devpad/ copy to fetchedSHA.
	branchStatus map[string]agent.RepoBranchStatus
	fetchedSHA   map[string]string

	// Conversion of standalone workspaces.
	converting  map[int64]bool
	convertErr  map[string]error // by step: init, bundle, attach
	discovery   *agent.RepoDiscovery
	initCalls   []string
	bundledAll  []string
	undone      []string
	onBundleAll func()
	stripped    [][]string
	restarted   []int64
	restartErr  error
	// steps records the conversion steps in order.
	steps []string
}

func newFakeWorkspaces() *fakeWorkspaces {
	return &fakeWorkspaces{
		nextID: 100, byID: map[int64]*workspace.Workspace{}, seeds: map[int64]string{}, commands: map[int64]string{},
		converting: map[int64]bool{}, convertErr: map[string]error{},
	}
}

func (f *fakeWorkspaces) add(ws *workspace.Workspace) *workspace.Workspace {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	ws.ID = f.nextID
	f.byID[ws.ID] = ws
	return ws
}

func (f *fakeWorkspaces) Get(_ context.Context, userID, id int64) (*workspace.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ws, ok := f.byID[id]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	if ws.UserID != userID {
		return nil, workspace.ErrForbidden
	}
	// A copy, as a read of the database gives: callers read it unlocked
	// while tests change the stored one.
	clone := *ws
	return &clone, nil
}

func (f *fakeWorkspaces) CreateSandbox(_ context.Context, userID int64, spec workspace.SandboxSpec) (*workspace.Workspace, error) {
	return f.add(&workspace.Workspace{
		UserID: userID, Name: spec.Name, ProjectID: spec.ProjectID, Kind: spec.Kind, Branch: spec.Branch,
		Status: workspace.StatusRunning, Image: spec.Image,
	}), nil
}

func (f *fakeWorkspaces) CreateProjectWorkspace(_ context.Context, userID int64, spec workspace.ProjectWorkspaceSpec) (*workspace.Workspace, error) {
	f.mu.Lock()
	for _, ws := range f.byID {
		if ws.ProjectID == spec.ProjectID && ws.IsProjectWorkspace() {
			f.mu.Unlock()
			return nil, fmt.Errorf("inserting workspace: %w", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintUnique})
		}
	}
	f.mu.Unlock()
	return f.add(&workspace.Workspace{
		UserID: userID, Name: spec.Name, ProjectID: spec.ProjectID, Kind: workspace.KindInteractive,
		Status: workspace.StatusRunning, Image: spec.Image,
	}), nil
}

func (f *fakeWorkspaces) RebuildProjectContainer(_ context.Context, _, id int64, image string) (*workspace.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ws, ok := f.byID[id]
	if !ok {
		return nil, workspace.ErrNotFound
	}
	ws.Image = image
	f.rebuilt = append(f.rebuilt, fmt.Sprintf("%d %s", id, image))
	return ws, nil
}

func (f *fakeWorkspaces) CheckoutProjectBranch(_ context.Context, _, id int64, job, branch string, bundle io.Reader, _ time.Duration) (*agent.GitJob, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds[id] = "checkout " + branch + " <- " + string(body)
	if !f.startingJobs[job] {
		return nil, fmt.Errorf("job %s was never noted as starting", job)
	}
	return &agent.GitJob{ID: job, Action: "checkout", State: agent.GitJobDone, Result: &agent.GitActionResult{
		Success: true, Outcome: "done", Checkout: &agent.GitProjectCheckout{Branch: branch, Upstream: "devpad/" + branch},
	}}, nil
}

func (f *fakeWorkspaces) GitJobStarting(ctx context.Context, _ int64, job string) (context.Context, func()) {
	ctx, giveUp := context.WithCancelCause(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startingJobs == nil {
		f.startingJobs = map[string]bool{}
	}
	f.startingJobs[job] = true
	if f.stopStarting {
		giveUp(workspace.ErrGitJobStopped)
	}
	return ctx, func() {
		giveUp(nil)
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.startingJobs, job)
	}
}

func (f *fakeWorkspaces) BundleProjectBranch(_ context.Context, _, id int64, branch string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bundled = append(f.bundled, branch)
	return io.NopCloser(strings.NewReader("workspace-bundle-of-" + branch)), nil
}

func (f *fakeWorkspaces) ListByProject(_ context.Context, userID, projectID int64) ([]*workspace.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*workspace.Workspace
	for _, ws := range f.byID {
		if ws.ProjectID == projectID && ws.UserID == userID {
			// A copy, as the repository reads each afresh: the caller may
			// change it while another reads its own.
			copied := *ws
			out = append(out, &copied)
		}
	}
	return out, nil
}

func (f *fakeWorkspaces) SeedSandboxRepo(ctx context.Context, _, id int64, base string, bundle io.Reader) (*agent.RepoBranch, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.seedErr != nil {
		return nil, f.seedErr
	}
	f.seeds[id] = base + " <- " + string(body)
	f.byID[id].RepoSeeded = true
	return &agent.RepoBranch{Branch: f.byID[id].Branch}, nil
}

func (f *fakeWorkspaces) BundleSandboxBranch(_ context.Context, _, id int64) (string, io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.byID[id].Branch, io.NopCloser(strings.NewReader(f.sandboxBundle)), nil
}

func (f *fakeWorkspaces) CatchUpSandbox(_ context.Context, _, id int64, bundle io.Reader) (*agent.RepoCatchUp, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds[id] = "catch-up <- " + string(body)
	return &agent.RepoCatchUp{}, nil
}

func (f *fakeWorkspaces) FetchSandboxBase(_ context.Context, _, id int64, branch string, bundle io.Reader) (*agent.RepoBranch, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds[id] = "devpad/" + branch + " <- " + string(body)
	if sha, ok := f.fetchedSHA[branch]; ok {
		st := f.branchStatus[branch]
		st.UpstreamSHA, st.Behind = sha, 0
		f.branchStatus[branch] = st
	}
	return &agent.RepoBranch{Branch: "devpad/" + branch}, nil
}

func (f *fakeWorkspaces) FetchProjectBranches(_ context.Context, _, id int64, branches []string, bundle io.Reader) ([]agent.RepoBranch, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds[id] = "devpad/{" + strings.Join(branches, ",") + "} <- " + string(body)
	out := make([]agent.RepoBranch, len(branches))
	for i, branch := range branches {
		out[i] = agent.RepoBranch{Branch: "devpad/" + branch}
	}
	return out, nil
}

func (f *fakeWorkspaces) FetchProjectUpstreamBranches(_ context.Context, _, id int64, branches []string, bundle io.Reader) ([]agent.RepoBranch, error) {
	body, _ := io.ReadAll(bundle)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seeds[id] = "origin/{" + strings.Join(branches, ",") + "} <- " + string(body)
	out := make([]agent.RepoBranch, len(branches))
	for i, branch := range branches {
		out[i] = agent.RepoBranch{Branch: "origin/" + branch}
	}
	return out, nil
}

func (f *fakeWorkspaces) ProjectBranchStatus(_ context.Context, _, _ int64, branch string) (*agent.RepoBranchStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.branchStatus[branch]
	if !ok {
		return nil, errors.New("repo branch status: branch not found: " + branch)
	}
	return &st, nil
}

func (f *fakeWorkspaces) Delete(_ context.Context, _, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.byID, id)
	f.deleted = append(f.deleted, id)
	if f.db != nil {
		if _, err := f.db.Exec(`DELETE FROM workspaces WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeWorkspaces) StartSandbox(_ context.Context, _, id int64) (*workspace.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[id].Status = workspace.StatusRunning
	return f.byID[id], nil
}

func (f *fakeWorkspaces) setStatus(id int64, status workspace.Status) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.byID[id].Status = status
}

// command returns the command last started in a workspace.
func (f *fakeWorkspaces) command(id int64) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.commands[id]
}

func (f *fakeWorkspaces) StartCommand(_ context.Context, _, id int64, _ agent.CommandSource, command, _ string) (*agent.ManagedCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.commands[id] = command
	return &agent.ManagedCommand{CommandID: fmt.Sprintf("cmd-%d", id), Status: "running"}, nil
}

func (f *fakeWorkspaces) ReadCommandOutput(_ context.Context, _, id int64, _ string, opts agent.CommandOutputOptions) (*agent.CommandOutput, error) {
	cursor := opts.Cursor
	f.mu.Lock()
	read := f.commandOutput
	f.mu.Unlock()
	if read != nil {
		return read(id, cursor)
	}
	code := 0
	if cursor > 0 {
		return &agent.CommandOutput{Status: "exited", Cursor: cursor, NextCursor: cursor, ExitCode: &code}, nil
	}
	return &agent.CommandOutput{Status: "exited", Output: "ok\n", NextCursor: 3, ExitCode: &code}, nil
}

func (f *fakeWorkspaces) StopCommand(_ context.Context, _, id int64, _ string) (*agent.ManagedCommand, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
	return &agent.ManagedCommand{Status: "stopped"}, nil
}

type testEnv struct {
	svc        *service
	db         *appdb.DB
	containers *fakeContainers
	repoAgent  *fakeRepoAgent
	workspaces *fakeWorkspaces
	keys       *fakeKeys
	userID     int64
	otherID    int64
}

// fakeKeys stands in for the settings service that rotates SSH keys.
type fakeKeys struct {
	mu      sync.Mutex
	rotated []int64
	err     error
	// onRotate runs before rotating, to observe the conversion's state.
	onRotate func()
}

func (k *fakeKeys) GenerateSSHKey(_ context.Context, userID int64) (string, error) {
	k.mu.Lock()
	hook := k.onRotate
	k.mu.Unlock()
	if hook != nil {
		hook()
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return "", k.err
	}
	k.rotated = append(k.rotated, userID)
	return "ssh-ed25519 NEWKEY devpad-owner", nil
}

func setupTest(t *testing.T) *testEnv {
	t.Helper()
	db, err := appdb.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ra := &fakeRepoAgent{imported: map[string][]byte{}}
	srv := httptest.NewServer(ra)
	t.Cleanup(srv.Close)
	host, portStr, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	port, _ := strconv.Atoi(portStr)

	containers := newFakeContainers(host)
	workspaces := newFakeWorkspaces()
	keys := &fakeKeys{}
	workspaces.db = db.Conn()
	svc := NewService(NewRepository(db.Conn()), containers, workspaces, auth.NewUserRepository(db.Conn()), nil, keys).(*service)
	svc.agentPort = port
	svc.setupPoll = time.Millisecond
	// Setup runs are followed in the background; let them finish before
	// the database closes.
	t.Cleanup(svc.background.Wait)

	return &testEnv{
		svc: svc, db: db, containers: containers, repoAgent: ra, workspaces: workspaces, keys: keys,
		userID: insertUser(t, db, "owner"), otherID: insertUser(t, db, "other"),
	}
}

func insertUser(t *testing.T, db *appdb.DB, name string) int64 {
	t.Helper()
	res, err := db.Conn().Exec(`INSERT INTO users (username, email, password) VALUES (?, ?, 'x')`, name, name+"@example.com")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

// createProject creates a ready project, wiring the fake repo agent to the
// token the service generated.
func (e *testEnv) createProject(t *testing.T, in CreateInput) *Project {
	t.Helper()
	e.svc.repo = &tokenCapturingRepo{Repository: NewRepository(e.db.Conn()), agent: e.repoAgent, db: e.db.Conn()}
	p, err := e.svc.Create(context.Background(), e.userID, in)
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	return p
}

// tokenCapturingRepo hands the generated repo agent token to the fake agent
// as soon as the project row is inserted, like the env var on a real container.
type tokenCapturingRepo struct {
	Repository
	agent *fakeRepoAgent
	db    *sql.DB
}

func (r *tokenCapturingRepo) Create(ctx context.Context, p *Project) error {
	r.agent.mu.Lock()
	r.agent.token = p.RepoAgentToken
	r.agent.mu.Unlock()
	return r.Repository.Create(ctx, p)
}

// PutSetup stands in for the workspace row the fake workspace service never
// writes, which a setup run references.
func (r *tokenCapturingRepo) PutSetup(ctx context.Context, st *Setup) error {
	if r.db != nil {
		if err := ensureWorkspaceRow(ctx, r.db, st.WorkspaceID, st.UserID); err != nil {
			return err
		}
	}
	return r.Repository.PutSetup(ctx, st)
}

func ensureWorkspaceRow(ctx context.Context, db *sql.DB, id, userID int64) error {
	_, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO workspaces (id, user_id, name) VALUES (?, ?, 'test')`, id, userID)
	return err
}

func (r *tokenCapturingRepo) CreateConverting(ctx context.Context, p *Project, c *Conversion) error {
	r.agent.mu.Lock()
	r.agent.token = p.RepoAgentToken
	r.agent.mu.Unlock()
	return r.Repository.CreateConverting(ctx, p, c)
}

func TestCreateProvisionsIsolatedRepoContainer(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "  Devpad ", UpstreamURL: "https://example.com/repo.git"})

	if p.Status != StatusReady || p.Error != "" {
		t.Fatalf("expected ready project, got %s %q", p.Status, p.Error)
	}
	if p.Name != "Devpad" || p.DefaultBranch != DefaultBranch || p.MaxSandboxes != DefaultMaxSandboxes {
		t.Fatalf("unexpected defaults: %+v", p)
	}
	want := fmt.Sprintf("repo-%d vol=devpad-repo-vol-%d net=devpad-repo-net-%d", p.ID, p.ID, p.ID)
	if len(e.containers.created) != 1 || e.containers.created[0] != want {
		t.Fatalf("created %v, want [%s]", e.containers.created, want)
	}
	if e.repoAgent.initReq["defaultBranch"] != "main" || e.repoAgent.initReq["upstreamUrl"] != "https://example.com/repo.git" {
		t.Fatalf("unexpected init request: %v", e.repoAgent.initReq)
	}

	stored, err := e.svc.Get(context.Background(), e.userID, p.ID)
	if err != nil || stored.Status != StatusReady || stored.RepoContainerID == "" {
		t.Fatalf("stored project not ready: %+v, %v", stored, err)
	}
}

func TestCreateUpdatesOutdatedRepoAgentBeforeInit(t *testing.T) {
	e := setupTest(t)
	e.repoAgent.version = "old"
	e.containers.onCopy = func() {
		e.repoAgent.mu.Lock()
		e.repoAgent.version = ""
		e.repoAgent.mu.Unlock()
	}

	p := e.createProject(t, CreateInput{Name: "proj"})
	if p.Status != StatusReady {
		t.Fatalf("expected ready project, got %s: %s", p.Status, p.Error)
	}
	if len(e.containers.copied) != 1 || !strings.HasSuffix(e.containers.copied[0], ":usr/local/bin/devpad-agent") {
		t.Fatalf("expected the agent binary replaced before init, got %v", e.containers.copied)
	}
	if e.repoAgent.initReq == nil {
		t.Fatal("repo init never reached the updated agent")
	}
}

func TestCreateRecordsRepoInitFailure(t *testing.T) {
	e := setupTest(t)
	e.repoAgent.initErr = "cloning upstream: repository not found"
	p := e.createProject(t, CreateInput{Name: "broken", UpstreamURL: "git@example.com:missing.git"})

	if p.Status != StatusError || !strings.Contains(p.Error, "repository not found") {
		t.Fatalf("expected recorded error, got %s %q", p.Status, p.Error)
	}
	if _, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("expected ErrNotReady for sandbox on broken project, got %v", err)
	}
}

func TestCreateValidation(t *testing.T) {
	tests := []struct {
		name string
		in   CreateInput
	}{
		{"empty name", CreateInput{Name: " "}},
		{"flag branch", CreateInput{Name: "x", DefaultBranch: "-main"}},
		{"bad branch", CreateInput{Name: "x", DefaultBranch: "a..b"}},
		{"flag upstream", CreateInput{Name: "x", UpstreamURL: "--upload-pack=evil"}},
		{"upstream with credentials", CreateInput{Name: "x", UpstreamURL: "https://user:token@github.com/x.git"}},
		{"upstream with a control character", CreateInput{Name: "x", UpstreamURL: "https://github.com/x.git\nevil"}},
		{"too many sandboxes", CreateInput{Name: "x", MaxSandboxes: MaxSandboxesLimit + 1}},
		{"negative sandboxes", CreateInput{Name: "x", MaxSandboxes: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setupTest(t)
			if _, err := e.svc.Create(context.Background(), e.userID, tt.in); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput, got %v", err)
			}
			if len(e.containers.created) != 0 {
				t.Fatalf("invalid input created containers: %v", e.containers.created)
			}
		})
	}
}

func TestGetChecksOwnership(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "mine"})
	if _, err := e.svc.Get(context.Background(), e.otherID, p.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	if _, err := e.svc.Get(context.Background(), e.userID, p.ID+99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestCreateSandboxSeedsFromDefaultBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj", SetupScript: "npm ci"})

	ws, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{})
	if err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	if ws.Kind != workspace.KindTask || !strings.HasPrefix(ws.Branch, "sandbox-") || ws.ProjectID != p.ID {
		t.Fatalf("unexpected sandbox: %+v", ws)
	}
	if got := e.workspaces.seeds[ws.ID]; got != "main <- bundle-of-main" {
		t.Fatalf("seed = %q", got)
	}
	// The script starts in the background, once the services are ready.
	e.awaitSetup(t, p, ws)
	if got := e.workspaces.command(ws.ID); got != "npm ci" {
		t.Fatalf("setup command = %q", got)
	}
}

func TestCreateSandboxResumesExistingBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main"}, {Name: "feature/login"}}

	ws, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{Branch: "feature/login", Kind: "review"})
	if err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	if ws.Kind != workspace.KindReview {
		t.Fatalf("expected review sandbox, got %s", ws.Kind)
	}
	if got := e.workspaces.seeds[ws.ID]; got != "feature/login <- bundle-of-feature/login" {
		t.Fatalf("seed = %q", got)
	}
}

func TestCreateSandboxRejections(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj", MaxSandboxes: 2})
	ctx := context.Background()
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "taken"}); err != nil {
		t.Fatalf("first sandbox: %v", err)
	}

	tests := []struct {
		name string
		in   SandboxInput
		want error
	}{
		{"default branch", SandboxInput{Branch: "main"}, ErrProtectedBranch},
		{"branch in use", SandboxInput{Branch: "taken"}, ErrBranchInUse},
		{"interactive kind", SandboxInput{Kind: "interactive"}, ErrInvalidInput},
		{"unknown kind", SandboxInput{Kind: "root"}, ErrInvalidInput},
		{"flag branch", SandboxInput{Branch: "-D"}, ErrInvalidInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, tt.in); !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
		})
	}

	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{}); err != nil {
		t.Fatalf("second sandbox: %v", err)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{}); !errors.Is(err, ErrSandboxLimit) {
		t.Fatalf("expected ErrSandboxLimit, got %v", err)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.otherID, p.ID, SandboxInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for other user, got %v", err)
	}
}

func TestCreateSandboxLimitHoldsUnderConcurrency(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj", MaxSandboxes: 3})

	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{})
			switch {
			case err == nil:
				mu.Lock()
				created++
				mu.Unlock()
			case !errors.Is(err, ErrSandboxLimit):
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if created != 3 {
		t.Fatalf("created %d sandboxes, limit is 3", created)
	}
}

func TestSandboxBeingCreatedIsCountedOnce(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj", MaxSandboxes: 2})
	ctx := context.Background()

	// The first sandbox's row exists but its creation has not finished, so
	// its reservation is still held.
	if err := e.svc.reserveSandbox(ctx, p, "first", false); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	e.workspaces.add(&workspace.Workspace{UserID: e.userID, ProjectID: p.ID, Kind: workspace.KindTask, Branch: "first", Status: workspace.StatusRunning})

	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "second"}); err != nil {
		t.Fatalf("second sandbox fits the limit of 2: %v", err)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "third"}); !errors.Is(err, ErrSandboxLimit) {
		t.Fatalf("expected ErrSandboxLimit for a third, got %v", err)
	}
	if err := e.svc.reserveSandbox(ctx, p, "first", false); !errors.Is(err, ErrBranchInUse) {
		t.Fatalf("expected ErrBranchInUse for a branch being created, got %v", err)
	}
	e.svc.releaseSandbox(p.ID, "first")
}

func TestStoppedSandboxesDoNotCountTowardLimit(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj", MaxSandboxes: 1})
	ctx := context.Background()

	first, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "one"})
	if err != nil {
		t.Fatalf("first sandbox: %v", err)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "two"}); !errors.Is(err, ErrSandboxLimit) {
		t.Fatalf("expected ErrSandboxLimit while first runs, got %v", err)
	}

	e.workspaces.setStatus(first.ID, workspace.StatusStopped)
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "one"}); !errors.Is(err, ErrBranchInUse) {
		t.Fatalf("a stopped sandbox must keep its branch, got %v", err)
	}
	second, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "two"})
	if err != nil {
		t.Fatalf("second sandbox after first stopped: %v", err)
	}

	if _, err := e.svc.StartSandbox(ctx, e.userID, p.ID, first.ID); !errors.Is(err, ErrSandboxLimit) {
		t.Fatalf("restarting over the limit: expected ErrSandboxLimit, got %v", err)
	}
	e.workspaces.setStatus(second.ID, workspace.StatusStopped)
	ws, err := e.svc.StartSandbox(ctx, e.userID, p.ID, first.ID)
	if err != nil || ws.Status != workspace.StatusRunning {
		t.Fatalf("restart within limit: ws=%+v err=%v", ws, err)
	}
}

func TestStartSandboxRejectsOtherWorkspaces(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	other := e.createProject(t, CreateInput{Name: "other"})
	ctx := context.Background()
	plain := e.workspaces.add(&workspace.Workspace{UserID: e.userID, Kind: workspace.KindInteractive, Status: workspace.StatusStopped})
	foreign := e.workspaces.add(&workspace.Workspace{UserID: e.userID, ProjectID: other.ID, Kind: workspace.KindTask, Branch: "x", Status: workspace.StatusStopped})

	for _, id := range []int64{plain.ID, foreign.ID, 9999} {
		if _, err := e.svc.StartSandbox(ctx, e.userID, p.ID, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("workspace %d: expected ErrNotFound, got %v", id, err)
		}
	}
}

func TestCompareDefaultsBaseToDefaultBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.ahead = map[string]int{"task/1": 2}
	ctx := context.Background()

	cmp, err := e.svc.Compare(ctx, e.userID, p.ID, "", "task/1")
	if err != nil {
		t.Fatalf("compare: %v", err)
	}
	if cmp.Base != "main" || cmp.Head != "task/1" || cmp.Ahead != 2 {
		t.Fatalf("unexpected comparison: %+v", cmp)
	}
	if _, err := e.svc.Compare(ctx, e.userID, p.ID, "", "-x"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestCreateSandboxRemovesSandboxWhenSeedFails(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.workspaces.seedErr = errors.New("clone failed")

	if _, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{}); err == nil {
		t.Fatal("expected seed failure")
	}
	if len(e.workspaces.deleted) != 1 || len(e.workspaces.byID) != 0 {
		t.Fatalf("expected unseeded sandbox removed, deleted=%v remaining=%d", e.workspaces.deleted, len(e.workspaces.byID))
	}
}

func TestPublishSandboxImportsOnlyItsOwnBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	ws, err := e.svc.CreateSandbox(context.Background(), e.userID, p.ID, SandboxInput{Branch: "feature"})
	if err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	e.workspaces.sandboxBundle = "sandbox-bundle"

	result, err := e.svc.PublishSandbox(context.Background(), e.userID, p.ID, ws.ID)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if result.Branch != "feature" || string(e.repoAgent.imported["feature"]) != "sandbox-bundle" || len(e.repoAgent.imported) != 1 {
		t.Fatalf("unexpected import: %+v %v", result, e.repoAgent.imported)
	}
	if len(e.repoAgent.importedFF) != 0 {
		t.Fatalf("a publish moved the branch only forward: %v", e.repoAgent.importedFF)
	}

	// Where commits came to the branch without the sandbox, it only moves
	// forward.
	if _, err := e.svc.PublishSandboxFastForward(context.Background(), e.userID, p.ID, ws.ID); err != nil {
		t.Fatalf("publish fast-forward: %v", err)
	}
	if len(e.repoAgent.importedFF) != 1 || e.repoAgent.importedFF[0] != "feature" {
		t.Fatalf("expected a fast-forward-only import, got %v", e.repoAgent.importedFF)
	}

	// Over a lease, the branch is replaced only from that commit.
	lease := strings.Repeat("a", 40)
	if _, err := e.svc.PublishSandboxOver(context.Background(), e.userID, p.ID, ws.ID, lease); err != nil {
		t.Fatalf("publish over a lease: %v", err)
	}
	if len(e.repoAgent.importedLeases) != 1 || e.repoAgent.importedLeases[0] != "feature@"+lease || len(e.repoAgent.importedFF) != 1 {
		t.Fatalf("expected an import over the lease, got %v (fast-forward %v)", e.repoAgent.importedLeases, e.repoAgent.importedFF)
	}
	if _, err := e.svc.PublishSandboxOver(context.Background(), e.userID, p.ID, ws.ID, "abc"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("an abbreviated lease: %v", err)
	}
}

func TestPublishSandboxRejections(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	other := e.createProject(t, CreateInput{Name: "other"})
	foreign, err := e.svc.CreateSandbox(ctx, e.userID, other.ID, SandboxInput{})
	if err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	interactive := e.workspaces.add(&workspace.Workspace{UserID: e.userID, Kind: workspace.KindInteractive})

	tests := []struct {
		name        string
		workspaceID int64
	}{
		{"sandbox of another project", foreign.ID},
		{"interactive workspace", interactive.ID},
		{"missing workspace", 9999},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := e.svc.PublishSandbox(ctx, e.userID, p.ID, tt.workspaceID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got %v", err)
			}
		})
	}
	// The fake repo agent holds the token of the last project created.
	review, err := e.svc.CreateSandbox(ctx, e.userID, other.ID, SandboxInput{Kind: "review", Branch: "review/1"})
	if err != nil {
		t.Fatalf("create review sandbox: %v", err)
	}
	if _, err := e.svc.PublishSandbox(ctx, e.userID, other.ID, review.ID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("a review sandbox must not publish, got %v", err)
	}
	if len(e.repoAgent.imported) != 0 {
		t.Fatalf("rejected publishes imported: %v", e.repoAgent.imported)
	}
}

func TestCreateSandboxFromAnotherBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main"}, {Name: "task/1"}, {Name: "review/2"}}
	ctx := context.Background()

	ws, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Kind: "review", Branch: "review/1", Base: "task/1"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := e.workspaces.seeds[ws.ID]; got != "task/1 <- bundle-of-task/1" {
		t.Fatalf("seed = %q", got)
	}
	resumed, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Kind: "review", Branch: "review/2", Base: "task/1"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if got := e.workspaces.seeds[resumed.ID]; got != "review/2 <- bundle-of-review/2" {
		t.Fatalf("an existing branch should resume, seed = %q", got)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "review/3", Base: "nope"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for a missing base, got %v", err)
	}
}

func TestSyncSandboxBaseFetchesDefaultBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	ctx := context.Background()
	ws, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "task/1"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := e.svc.SyncSandboxBase(ctx, e.userID, p.ID, ws.ID)
	if err != nil || got.Branch != "devpad/main" || e.workspaces.seeds[ws.ID] != "devpad/main <- bundle-of-main" {
		t.Fatalf("sync: %+v %v seed=%q", got, err, e.workspaces.seeds[ws.ID])
	}
	plain := e.workspaces.add(&workspace.Workspace{UserID: e.userID, Kind: workspace.KindInteractive})
	if _, err := e.svc.SyncSandboxBase(ctx, e.userID, p.ID, plain.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for a non-sandbox, got %v", err)
	}
}

func TestCatchUpSandboxBringsInItsOwnBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	ctx := context.Background()
	ws, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "task/1", Kind: string(workspace.KindTask)})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := e.svc.CatchUpSandbox(ctx, e.userID, p.ID, ws.ID); err != nil || e.workspaces.seeds[ws.ID] != "catch-up <- bundle-of-task/1" {
		t.Fatalf("catch-up: %v seed=%q", err, e.workspaces.seeds[ws.ID])
	}
	review, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "review/2", Kind: string(workspace.KindReview)})
	if err != nil {
		t.Fatalf("create review: %v", err)
	}
	if _, err := e.svc.CatchUpSandbox(ctx, e.userID, p.ID, review.ID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("a review sandbox: %v", err)
	}
}

func TestMergeCommitsAsUserIntoDefaultBranch(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	ctx := context.Background()

	result, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1", Strategy: "squash", ExpectedSourceSHA: "abc", ExpectedTargetSHA: "def"})
	if err != nil || result.SHA != "merged" {
		t.Fatalf("merge: %+v %v", result, err)
	}
	want := agent.RepoMergeRequest{Source: "task/1", Target: "main", Strategy: "squash", ExpectedSourceSHA: "abc", ExpectedTargetSHA: "def", Name: "owner", Email: "owner@example.com"}
	if got := e.repoAgent.merges; len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("merge request = %+v", got)
	}
	// A chosen git identity replaces the account's, one field at a time.
	if _, err := e.db.Conn().Exec(`UPDATE users SET git_name = 'Owner Name', git_identity_saved = 1 WHERE id = ?`, e.userID); err != nil {
		t.Fatalf("setting git identity: %v", err)
	}
	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1"}); err != nil {
		t.Fatalf("merge with a git identity: %v", err)
	}
	if got := e.repoAgent.merges[1]; got.Name != "Owner Name" || got.Email != "owner@example.com" || got.UnchangedPaths != nil {
		t.Fatalf("merge identity = %q <%s>, unchanged paths %v", got.Name, got.Email, got.UnchangedPaths)
	}
	// Keeping the steering paths has the repo check the pipeline files and
	// the agents' instructions on the tree the merge lands.
	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1", KeepSteeringPaths: true}); err != nil {
		t.Fatalf("merge keeping the steering paths: %v", err)
	}
	wantPaths := []string{".devpad/pipeline.yml", ".devpad/pipeline.yaml", "AGENTS.md", ".devpad/skills", ".claude/skills"}
	if got := e.repoAgent.merges[2].UnchangedPaths; !slices.Equal(got, wantPaths) {
		t.Fatalf("unchanged paths = %v, want %v", got, wantPaths)
	}
	for _, source := range []string{"main", "", "-x"} {
		if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: source}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("source %q: expected ErrInvalidInput, got %v", source, err)
		}
	}
	if _, err := e.svc.Merge(ctx, e.otherID, p.ID, MergeInput{Source: "task/1"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for another user, got %v", err)
	}

	e.repoAgent.mergeErr = map[string]any{"error": "task/1 conflicts with main", "conflicts": []string{"a.go"}}
	_, err = e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "task/1"})
	var agentErr *agent.AgentError
	if !errors.As(err, &agentErr) || agentErr.StatusCode != http.StatusConflict || len(agentErr.Conflicts) != 1 {
		t.Fatalf("expected a conflict error listing a.go, got %v", err)
	}
}

func TestPushRequiresUpstream(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	local := e.createProject(t, CreateInput{Name: "local"})
	if _, err := e.svc.Push(ctx, e.userID, local.ID, ""); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("expected ErrNoUpstream without an upstream, got %v", err)
	}
	cloned := e.createProject(t, CreateInput{Name: "cloned", UpstreamURL: "https://example.com/repo.git"})
	if _, err := e.svc.Push(ctx, e.userID, cloned.ID, ""); err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(e.repoAgent.pushed) != 1 || e.repoAgent.pushed[0] != "main" {
		t.Fatalf("pushed = %v", e.repoAgent.pushed)
	}
}

func TestSetBranchesPicksBranchesToMergeIntoAutomatically(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}, {Name: "feature", SHA: "f"}}
	list := func(b ...string) *[]string { return &b }

	if p.AutoMerges("main") {
		t.Fatal("a new project must not merge into anything automatically")
	}
	got, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", ProtectedBranches: []string{"main"}, AutoMergeBranches: list("develop", " develop ")})
	if err != nil {
		t.Fatalf("set branches: %v", err)
	}
	if strings.Join(got.AutoMergeBranches, ",") != "develop" || !got.AutoMerges("develop") || got.AutoMerges("main") {
		t.Fatalf("unexpected automatic merges: %v", got.AutoMergeBranches)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); !stored.AutoMerges("develop") || stored.AutoMerges("main") {
		t.Fatalf("automatic merges not stored: %v", stored.AutoMergeBranches)
	}

	// Leaving them out keeps them.
	if got, err = e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", ProtectedBranches: []string{"main"}}); err != nil || !got.AutoMerges("develop") {
		t.Fatalf("expected develop kept, got %v (%v)", got, err)
	}
	// An unprotected branch is refused.
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", AutoMergeBranches: list("main")}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for an unprotected branch, got %v", err)
	}
	// A branch that stops being protected stops being merged into.
	if got, err = e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "main"}); err != nil || got.AutoMerges("develop") || len(got.AutoMergeBranches) != 0 {
		t.Fatalf("expected develop dropped, got %+v (%v)", got, err)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); len(stored.AutoMergeBranches) != 0 {
		t.Fatalf("expected no automatic merges stored, got %v", stored.AutoMergeBranches)
	}
}

func TestSetBranchesPicksBranchesThatRunThePipeline(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}, {Name: "feature", SHA: "f"}}
	list := func(b ...string) *[]string { return &b }

	if p.RunsPipelines("main") || len(p.PipelineBranches) != 0 {
		t.Fatal("a new project must not run its pipeline anywhere")
	}
	got, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{
		DefaultBranch: "develop", ProtectedBranches: []string{"main"}, AutoMergeBranches: list("develop"), PipelineBranches: list("main", " develop ", "main"),
	})
	if err != nil {
		t.Fatalf("set branches: %v", err)
	}
	if strings.Join(got.PipelineBranches, ",") != "main,develop" || !got.RunsPipelines("develop") || !got.RunsPipelines("main") {
		t.Fatalf("unexpected pipeline branches: %v", got.PipelineBranches)
	}
	stored, _ := e.svc.Get(ctx, e.userID, p.ID)
	if strings.Join(stored.PipelineBranches, ",") != "main,develop" || strings.Join(stored.AutoMergeBranches, ",") != "develop" {
		t.Fatalf("not stored: pipelines %v, automatic merges %v", stored.PipelineBranches, stored.AutoMergeBranches)
	}

	// Leaving them out keeps them.
	if got, err = e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", ProtectedBranches: []string{"main"}}); err != nil || len(got.PipelineBranches) != 2 {
		t.Fatalf("expected both kept, got %v (%v)", got.PipelineBranches, err)
	}
	// An unprotected branch is refused.
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", PipelineBranches: list("feature")}); !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "cannot run the pipeline") {
		t.Fatalf("expected ErrInvalidInput for an unprotected branch, got %v", err)
	}
	// A branch that stops being protected stops running the pipeline.
	if got, err = e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop"}); err != nil || got.RunsPipelines("main") || strings.Join(got.PipelineBranches, ",") != "develop" {
		t.Fatalf("expected main dropped, got %v (%v)", got.PipelineBranches, err)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); strings.Join(stored.PipelineBranches, ",") != "develop" {
		t.Fatalf("expected only develop stored, got %v", stored.PipelineBranches)
	}
	// An empty list clears them.
	if got, err = e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", PipelineBranches: list()}); err != nil || len(got.PipelineBranches) != 0 {
		t.Fatalf("expected none, got %v (%v)", got.PipelineBranches, err)
	}
}

// The project keeps its pipeline setting apart from its other fields, so
// saving them from a stale copy cannot undo it.
func TestSetPipelineConfig(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	const config = "jobs:\n  test:\n    run: make test\n"

	before, _ := e.svc.Get(ctx, e.userID, p.ID)
	time.Sleep(2 * time.Millisecond)
	got, err := e.svc.SetPipelineConfig(ctx, e.userID, p.ID, config)
	if err != nil || got.PipelineConfig != config {
		t.Fatalf("set: %+v (%v)", got, err)
	}
	// It answers with the project as stored, so with when it changed.
	stored, _ := e.svc.Get(ctx, e.userID, p.ID)
	if !got.UpdatedAt.Equal(stored.UpdatedAt) || !got.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated at %v, stored %v, before %v", got.UpdatedAt, stored.UpdatedAt, before.UpdatedAt)
	}
	if _, err := e.svc.Update(ctx, e.userID, p.ID, UpdateInput{Name: "renamed"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); stored.PipelineConfig != config || stored.Name != "renamed" {
		t.Fatalf("stored %q, name %q", stored.PipelineConfig, stored.Name)
	}
	if _, err := e.svc.SetPipelineConfig(ctx, e.otherID, p.ID, ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for another user, got %v", err)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); stored.PipelineConfig != config {
		t.Fatalf("another user changed it to %q", stored.PipelineConfig)
	}
}

// Creating a project records its pipeline settings with the rest of it.
func TestCreateRecordsPipelineSettings(t *testing.T) {
	ctx := context.Background()
	e := setupTest(t)
	repo := NewRepository(e.db.Conn())
	const config = "jobs:\n  test:\n    run: make test\n"
	p := &Project{UserID: e.userID, Name: "proj", DefaultBranch: "main", PipelineBranches: []string{"main"}, PipelineConfig: config, MaxSandboxes: 1, Status: StatusReady}
	if err := repo.Create(ctx, p); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := repo.GetByID(ctx, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if strings.Join(got.PipelineBranches, ",") != "main" || got.PipelineConfig != config {
		t.Fatalf("pipeline branches %v, config %q", got.PipelineBranches, got.PipelineConfig)
	}
}

// The branches endpoint keeps the automatic merges when a request leaves
// them out, and reports them.
func TestSetBranchesHandlerKeepsAutomaticMergesLeftOut(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}}
	id := strconv.FormatInt(p.ID, 10)
	put := func(body string) []any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/projects/"+id+"/branches", strings.NewReader(body))
		req.SetPathValue("id", id)
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.userID}))
		rec := httptest.NewRecorder()
		NewHandler(e.svc).HandleSetBranches(rec, req)
		var out struct {
			Project map[string]any `json:"project"`
		}
		json.NewDecoder(rec.Body).Decode(&out)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d", body, rec.Code)
		}
		list, ok := out.Project["autoMergeBranches"].([]any)
		if !ok {
			t.Fatalf("expected autoMergeBranches as a list, got %v", out.Project["autoMergeBranches"])
		}
		return list
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"]}`); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"],"autoMergeBranches":["develop"]}`); len(got) != 1 || got[0] != "develop" {
		t.Fatalf("expected develop, got %v", got)
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"]}`); len(got) != 1 || got[0] != "develop" {
		t.Fatalf("expected develop kept, got %v", got)
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"],"autoMergeBranches":[]}`); len(got) != 0 {
		t.Fatalf("expected an empty list to clear them, got %v", got)
	}
}

// The branches endpoint takes the branches that run the pipeline, keeps
// them when a request leaves them out, and reports them with the
// project's pipeline setting.
func TestSetBranchesHandlerTakesPipelineBranches(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}}
	id := strconv.FormatInt(p.ID, 10)
	put := func(body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/projects/"+id+"/branches", strings.NewReader(body))
		req.SetPathValue("id", id)
		req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.userID}))
		rec := httptest.NewRecorder()
		NewHandler(e.svc).HandleSetBranches(rec, req)
		var out struct {
			Project map[string]any `json:"project"`
		}
		json.NewDecoder(rec.Body).Decode(&out)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT %s: %d", body, rec.Code)
		}
		return out.Project
	}
	branches := func(project map[string]any) string {
		t.Helper()
		list, ok := project["pipelineBranches"].([]any)
		if !ok {
			t.Fatalf("expected pipelineBranches as a list, got %v", project["pipelineBranches"])
		}
		names := make([]string, 0, len(list))
		for _, b := range list {
			names = append(names, b.(string))
		}
		return strings.Join(names, ",")
	}
	got := put(`{"defaultBranch":"develop","protectedBranches":["main"]}`)
	if branches(got) != "" || got["pipelineConfig"] != "" {
		t.Fatalf("expected none and no setting, got %v", got)
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"],"pipelineBranches":["main"]}`); branches(got) != "main" {
		t.Fatalf("expected main, got %v", got["pipelineBranches"])
	}
	if got := put(`{"defaultBranch":"develop","protectedBranches":["main"]}`); branches(got) != "main" {
		t.Fatalf("expected main kept, got %v", got["pipelineBranches"])
	}
}

func TestSetBranchesProtectsBranches(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj", UpstreamURL: "https://example.com/repo.git"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}, {Name: "feature", SHA: "f"}}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "task/1"}); err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	e.repoAgent.branches = append(e.repoAgent.branches, agent.RepoRef{Name: "task/1", SHA: "t"})

	got, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", ProtectedBranches: []string{"main", "develop", " main "}})
	if err != nil {
		t.Fatalf("set branches: %v", err)
	}
	if got.DefaultBranch != "develop" || strings.Join(got.Protected(), ",") != "develop,main" {
		t.Fatalf("unexpected branches: %q %v", got.DefaultBranch, got.ProtectedBranches)
	}
	if strings.Join(e.repoAgent.heads, ",") != "develop" {
		t.Fatalf("expected the repo's HEAD moved to develop, got %v", e.repoAgent.heads)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); stored.DefaultBranch != "develop" || !stored.IsProtected("main") || stored.IsProtected("feature") {
		t.Fatalf("branches not stored: %+v", stored)
	}

	// The old default branch stays protected because it was listed.
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "main"}); !errors.Is(err, ErrProtectedBranch) {
		t.Fatalf("expected ErrProtectedBranch for a sandbox on main, got %v", err)
	}

	refusals := []struct {
		name string
		in   BranchesInput
		want error
	}{
		{"sandbox branch", BranchesInput{ProtectedBranches: []string{"main", "task/1"}}, ErrBranchInUse},
		{"sandbox branch as default", BranchesInput{DefaultBranch: "task/1", ProtectedBranches: []string{"main"}}, ErrBranchInUse},
		{"missing branch", BranchesInput{ProtectedBranches: []string{"nope"}}, ErrInvalidInput},
		{"invalid name", BranchesInput{ProtectedBranches: []string{"a..b"}}, ErrInvalidInput},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, tt.in); !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
		})
	}
	// The refused default branch was put back.
	if strings.Join(e.repoAgent.heads, ",") != "develop,task/1,develop" {
		t.Fatalf("expected the repo's HEAD restored, got %v", e.repoAgent.heads)
	}
	if stored, _ := e.svc.Get(ctx, e.userID, p.ID); stored.DefaultBranch != "develop" || strings.Join(stored.Protected(), ",") != "develop,main" {
		t.Fatalf("refusals changed the branches: %+v", stored)
	}
	if _, err := e.svc.SetBranches(ctx, e.otherID, p.ID, BranchesInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for another user, got %v", err)
	}

	// Only protected branches are pushed.
	if _, err := e.svc.Push(ctx, e.userID, p.ID, "main"); err != nil {
		t.Fatalf("push main: %v", err)
	}
	if _, err := e.svc.Push(ctx, e.userID, p.ID, ""); err != nil {
		t.Fatalf("push default: %v", err)
	}
	if _, err := e.svc.Push(ctx, e.userID, p.ID, "feature"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput pushing an unprotected branch, got %v", err)
	}
	if strings.Join(e.repoAgent.pushed, ",") != "main,develop" {
		t.Fatalf("pushed = %v", e.repoAgent.pushed)
	}
}

// refusingBranchGuard refuses deleting one branch with err, and records the
// order guards were asked in.
type refusingBranchGuard struct {
	name, branch string
	err          error
	asked        *[]string
}

func (g refusingBranchGuard) GuardDeleteBranch(_ context.Context, _, _ int64, branch string, del func() error) error {
	*g.asked = append(*g.asked, g.name)
	if branch == g.branch {
		return g.err
	}
	return del()
}

func TestDeleteBranch(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}, {Name: "master", SHA: "o"}, {Name: "reviewed", SHA: "r"}}
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{ProtectedBranches: []string{"develop"}}); err != nil {
		t.Fatalf("set branches: %v", err)
	}
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "task/1"}); err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	var asked []string
	e.svc.AddBranchGuard(refusingBranchGuard{name: "mr", branch: "reviewed", err: ErrBranchHasMergeRequest, asked: &asked})
	e.svc.AddBranchGuard(refusingBranchGuard{name: "task", branch: "based", err: ErrBranchHasTask, asked: &asked})

	sha := strings.Repeat("a", 40)
	refusals := []struct {
		name, branch, sha string
		want              error
	}{
		{"default branch", "main", sha, ErrDeleteProtected},
		{"protected branch", "develop", sha, ErrDeleteProtected},
		{"sandbox branch", "task/1", sha, ErrBranchInUse},
		{"open merge request", "reviewed", sha, ErrBranchHasMergeRequest},
		{"task base", "based", sha, ErrBranchHasTask},
		{"invalid name", "a..b", sha, ErrInvalidInput},
		{"short sha", "master", "abc", ErrInvalidInput},
		{"no sha", "master", "", ErrInvalidInput},
	}
	for _, tt := range refusals {
		if _, err := e.svc.DeleteBranch(ctx, e.userID, p.ID, tt.branch, tt.sha); !errors.Is(err, tt.want) {
			t.Fatalf("%s: expected %v, got %v", tt.name, tt.want, err)
		}
	}
	if _, err := e.svc.DeleteBranch(ctx, e.otherID, p.ID, "master", sha); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for another user, got %v", err)
	}
	if len(e.repoAgent.deleted) != 0 {
		t.Fatalf("refused deletions reached the repo: %v", e.repoAgent.deleted)
	}

	asked = nil
	if _, err := e.svc.DeleteBranch(ctx, e.userID, p.ID, "master", sha); err != nil {
		t.Fatalf("delete master: %v", err)
	}
	if got := strings.Join(asked, ","); got != "mr,task" {
		t.Fatalf("guards asked = %s, want mr,task", got)
	}
	if got := strings.Join(e.repoAgent.deleted, ","); got != "master@"+sha {
		t.Fatalf("deleted = %s", got)
	}
	// The branch is free again once deleted.
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{Branch: "master"}); err != nil {
		t.Fatalf("create sandbox on the deleted branch: %v", err)
	}
}

func TestMergeIntoAProtectedTarget(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	e.repoAgent.branches = []agent.RepoRef{{Name: "main", SHA: "m"}, {Name: "develop", SHA: "d"}, {Name: "feature", SHA: "f"}}
	if _, err := e.svc.SetBranches(ctx, e.userID, p.ID, BranchesInput{DefaultBranch: "develop", ProtectedBranches: []string{"main"}}); err != nil {
		t.Fatalf("set branches: %v", err)
	}

	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "feature", Strategy: "squash"}); err != nil {
		t.Fatalf("merge feature: %v", err)
	}
	// Releasing develop into main keeps develop's history.
	if _, err := e.svc.Merge(ctx, e.userID, p.ID, MergeInput{Source: "develop", Target: "main"}); err != nil {
		t.Fatalf("merge release: %v", err)
	}
	if got := e.repoAgent.merges; len(got) != 2 || got[0].Target != "develop" || got[1].Source != "develop" || got[1].Target != "main" {
		t.Fatalf("merge requests = %+v", got)
	}
	refusals := []MergeInput{
		{Source: "develop", Target: "main", Strategy: "squash"},
		{Source: "main", Target: "feature"},
		{Source: "main", Target: "main"},
	}
	for _, in := range refusals {
		if _, err := e.svc.Merge(ctx, e.userID, p.ID, in); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%+v: expected ErrInvalidInput, got %v", in, err)
		}
	}
	if len(e.repoAgent.merges) != 2 {
		t.Fatalf("refused merges reached the repo: %+v", e.repoAgent.merges)
	}
}

func TestFileResponseIsInert(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteFileContent(rec, []byte("<html>"))
	if rec.Header().Get("Content-Type") != "application/octet-stream" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Disposition") != "attachment" {
		t.Fatalf("unexpected headers: %v", rec.Header())
	}
}

func TestDeleteRemovesSandboxesThenRepo(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	for i := 0; i < 2; i++ {
		if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{}); err != nil {
			t.Fatalf("create sandbox: %v", err)
		}
	}

	// A delete hook, such as the pipelines', is told before anything goes.
	hook := &recordingDeleteHook{before: func() bool { return len(e.workspaces.deleted) == 0 && len(e.containers.removed) == 0 }}
	e.svc.AddDeleteHook(hook)
	if err := e.svc.Delete(ctx, e.userID, p.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if len(hook.told) != 1 || hook.told[0] != p.ID || !hook.first {
		t.Fatalf("delete hook told %v, before anything went: %v", hook.told, hook.first)
	}
	if len(hook.ended) != 1 || hook.ended[0] != p.ID {
		t.Fatalf("delete hook told the deletion ended for %v", hook.ended)
	}
	if len(e.workspaces.deleted) != 2 {
		t.Fatalf("expected 2 sandboxes deleted, got %v", e.workspaces.deleted)
	}
	if len(e.containers.volumes) != 0 || len(e.containers.networks) != 0 || len(e.containers.removed) != 1 {
		t.Fatalf("repo resources left: volumes=%v networks=%v removed=%v", e.containers.volumes, e.containers.networks, e.containers.removed)
	}
	if _, err := e.svc.Get(ctx, e.userID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected project gone, got %v", err)
	}
}

func TestDeleteThatFailsTellsItsHooksItEnded(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	if _, err := e.svc.CreateSandbox(ctx, e.userID, p.ID, SandboxInput{}); err != nil {
		t.Fatalf("create sandbox: %v", err)
	}
	hook := &recordingDeleteHook{before: func() bool { return true }}
	e.svc.AddDeleteHook(hook)
	e.workspaces.mu.Lock()
	e.workspaces.deleteErr = errors.New("docker unreachable")
	e.workspaces.mu.Unlock()
	if err := e.svc.Delete(ctx, e.userID, p.ID); err == nil {
		t.Fatal("expected the delete to fail")
	}
	// The project stays, and so may start what its hooks run again.
	if len(hook.told) != 1 || len(hook.ended) != 1 || hook.ended[0] != p.ID {
		t.Fatalf("delete hook told %v, ended %v", hook.told, hook.ended)
	}
	if _, err := e.svc.Get(ctx, e.userID, p.ID); err != nil {
		t.Fatalf("expected the project to stay: %v", err)
	}
}

// recordingDeleteHook records the projects it is told are being deleted,
// and whether before held each time, and those whose deletion ended.
type recordingDeleteHook struct {
	before func() bool
	told   []int64
	first  bool
	ended  []int64
}

func (h *recordingDeleteHook) ProjectDeleting(_ context.Context, projectID int64) {
	h.told = append(h.told, projectID)
	h.first = h.before()
}

func (h *recordingDeleteHook) ProjectDeleteEnded(projectID int64) {
	h.ended = append(h.ended, projectID)
}

func TestMigrationEnforcesSandboxBranchOwnership(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj"})
	repo := workspace.NewRepository(e.db.Conn())

	insert := func(projectID int64, branch string) error {
		return repo.Create(ctx, &workspace.Workspace{UserID: e.userID, Name: "ws", ProjectID: projectID, Kind: workspace.KindTask, Branch: branch, Status: workspace.StatusRunning})
	}
	if err := insert(p.ID, "feature"); err != nil {
		t.Fatalf("first sandbox: %v", err)
	}
	if err := insert(p.ID, "feature"); err == nil {
		t.Fatal("expected duplicate branch in one project to fail")
	}
	// Plain workspaces have no project and no branch; any number may exist.
	for i := 0; i < 2; i++ {
		if err := repo.Create(ctx, &workspace.Workspace{UserID: e.userID, Name: "plain", Status: workspace.StatusRunning}); err != nil {
			t.Fatalf("plain workspace: %v", err)
		}
	}
	// A project with sandboxes cannot be deleted out from under them.
	if err := NewRepository(e.db.Conn()).Delete(ctx, p.ID); err == nil {
		t.Fatal("expected project delete to fail while sandboxes reference it")
	}

	got, err := repo.ListByProjectID(ctx, p.ID)
	if err != nil || len(got) != 1 || got[0].Branch != "feature" || got[0].Kind != workspace.KindTask {
		t.Fatalf("unexpected project workspaces: %+v, %v", got, err)
	}
}

func TestHandlerNeverExposesRepoToken(t *testing.T) {
	e := setupTest(t)
	p := e.createProject(t, CreateInput{Name: "proj"})
	h := NewHandler(e.svc)

	req := httptest.NewRequest(http.MethodGet, "/api/projects/"+strconv.FormatInt(p.ID, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(p.ID, 10))
	req = req.WithContext(context.WithValue(req.Context(), auth.UserContextKey, &auth.User{ID: e.userID}))
	rec := httptest.NewRecorder()
	h.HandleGet(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte(p.RepoAgentToken)) {
		t.Fatal("response leaked the repo agent token")
	}
}

func TestHandlerMapsErrors(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{ErrNotFound, http.StatusNotFound},
		{workspace.ErrForbidden, http.StatusForbidden},
		{invalid("bad"), http.StatusBadRequest},
		{ErrProtectedBranch, http.StatusBadRequest},
		{ErrSandboxLimit, http.StatusConflict},
		{ErrBranchInUse, http.StatusConflict},
		{ErrBranchPublishing, http.StatusConflict},
		{ErrDeleting, http.StatusConflict},
		{fmt.Errorf("%w: wait", ErrBusy), http.StatusConflict},
		{ErrNotReady, http.StatusConflict},
		{workspace.ErrGitJobStopped, http.StatusConflict},
		{&agent.AgentError{StatusCode: 400, Message: "invalid bundle"}, http.StatusBadRequest},
		{&agent.AgentError{StatusCode: 409, Message: "conflicts", Conflicts: []string{"a.go"}}, http.StatusConflict},
		{&agent.AgentError{StatusCode: 500, Message: "git crashed"}, http.StatusBadGateway},
		{errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			rec := httptest.NewRecorder()
			handleServiceError(rec, tt.err)
			if rec.Code != tt.want {
				t.Fatalf("expected %d, got %d", tt.want, rec.Code)
			}
		})
	}
}

func TestWriteAgentErrorSaysHowManyConflictsItLeavesOut(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteAgentError(rec, &agent.AgentError{StatusCode: http.StatusConflict, Message: "task/1 conflicts with main", Conflicts: []string{"a.go", "b.go"}, ConflictCount: 5000})

	var body struct {
		Error     string   `json:"error"`
		Conflicts []string `json:"conflicts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error != "task/1 conflicts with main in 5000 files, of which the first 2 are listed" || len(body.Conflicts) != 2 {
		t.Fatalf("got %+v", body)
	}
}

// The IDE reloads open files where a switch to a project branch failed
// part-way, so devpad says so as the agent did.
func TestWriteAgentErrorSaysWhereGitFailedPartWay(t *testing.T) {
	for _, reload := range []bool{true, false} {
		rec := httptest.NewRecorder()
		WriteAgentError(rec, &agent.AgentError{StatusCode: http.StatusConflict, Message: "switching to x: failed", ReloadFiles: reload})
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if _, said := body["reloadFiles"]; rec.Code != http.StatusConflict || said != reload || (reload && body["reloadFiles"] != true) {
			t.Fatalf("reloadFiles %v: %d %s", reload, rec.Code, rec.Body)
		}
	}
}

func (f *fakeWorkspaces) standalone(userID, id int64) (*workspace.Workspace, error) {
	ws, ok := f.byID[id]
	switch {
	case !ok:
		return nil, workspace.ErrNotFound
	case ws.UserID != userID:
		return nil, workspace.ErrForbidden
	case !ws.ReceivesUserCredentials():
		return nil, workspace.ErrNotStandalone
	case ws.Status != workspace.StatusRunning:
		return nil, workspace.ErrNotRunning
	}
	return ws, nil
}

func (f *fakeWorkspaces) DiscoverRepos(_ context.Context, userID, id int64) (*agent.RepoDiscovery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.standalone(userID, id); err != nil {
		return nil, err
	}
	if f.discovery == nil {
		return &agent.RepoDiscovery{Repos: []agent.DiscoveredRepo{{Path: ".", Branch: "main"}}}, nil
	}
	return f.discovery, nil
}

func (f *fakeWorkspaces) BeginConversion(_ context.Context, userID, id int64) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.standalone(userID, id); err != nil {
		return nil, err
	}
	if f.converting[id] {
		return nil, workspace.ErrConverting
	}
	f.converting[id] = true
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.converting, id)
	}, nil
}

func (f *fakeWorkspaces) InitRepoFromContents(_ context.Context, userID, id int64, branch string, includeSensitive bool) (*agent.RepoContentsInit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.convertErr["init"]; err != nil {
		return nil, err
	}
	f.initCalls = append(f.initCalls, fmt.Sprintf("%s sensitive=%v", branch, includeSensitive))
	return &agent.RepoContentsInit{Branch: branch, SHA: "init-sha", Files: 3}, nil
}

func (f *fakeWorkspaces) UndoInitRepoFromContents(_ context.Context, userID, id int64, sha string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.convertErr["undo"]; err != nil {
		return err
	}
	if _, err := f.standalone(userID, id); err != nil {
		return err
	}
	f.undone = append(f.undone, sha)
	return nil
}

func (f *fakeWorkspaces) BundleAllBranches(_ context.Context, userID, id int64, dir string) (io.ReadCloser, error) {
	f.mu.Lock()
	hook := f.onBundleAll
	err := f.convertErr["bundle"]
	if err == nil {
		f.bundledAll = append(f.bundledAll, dir)
	}
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader("all-of-" + dir)), nil
}

func (f *fakeWorkspaces) AttachToProject(_ context.Context, userID, id, projectID int64, strip []string) (*workspace.AttachResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stripped = append(f.stripped, strip)
	if err := f.convertErr["attach"]; err != nil {
		return nil, err
	}
	ws, err := f.standalone(userID, id)
	if err != nil {
		return nil, err
	}
	ws.ProjectID, ws.RepoSeeded = projectID, true
	f.steps = append(f.steps, "attach")
	var stripped []agent.CredentialItem
	for _, id := range strip {
		stripped = append(stripped, agent.CredentialItem{ID: id})
	}
	return &workspace.AttachResult{
		SSH:      &agent.SSHCleanup{Removed: []string{"~/.ssh/id_ed25519"}, Kept: []string{}, Absent: []string{}},
		Stripped: stripped,
	}, nil
}

func (f *fakeWorkspaces) RestartConverted(_ context.Context, _, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.steps = append(f.steps, "restart")
	if f.restartErr != nil {
		return f.restartErr
	}
	f.restarted = append(f.restarted, id)
	return nil
}

func TestAutoReviewIsKeptAndEditable(t *testing.T) {
	e := setupTest(t)
	ctx := context.Background()
	p := e.createProject(t, CreateInput{Name: "proj", AutoReview: true})
	if got, err := e.svc.Get(ctx, e.userID, p.ID); err != nil || !got.AutoReview {
		t.Fatalf("expected the new project to review automatically: %+v %v", got, err)
	}
	if _, err := e.svc.Update(ctx, e.userID, p.ID, UpdateInput{Name: "proj"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, err := e.svc.Get(ctx, e.userID, p.ID); err != nil || got.AutoReview {
		t.Fatalf("expected automatic review turned off: %+v %v", got, err)
	}
}
