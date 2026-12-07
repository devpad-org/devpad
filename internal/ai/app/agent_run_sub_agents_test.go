package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devpad-org/devpad/internal/ai/domain"
)

// familyStreams gives the first run started the parent stream and each run
// after it, its sub-agents, a stream of its own, all held open until the
// test sends to or closes them. It keeps the parent's request.
type familyStreams struct {
	mu       sync.Mutex
	parent   chan domain.ClientEvent
	children []chan domain.ClientEvent
	request  *AgentChatRequest
}

func newFamilyStreams() *familyStreams {
	return &familyStreams{parent: make(chan domain.ClientEvent)}
}

func (f *familyStreams) stream(_ context.Context, req AgentChatRequest) (<-chan domain.ClientEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.request == nil {
		f.request = &req
		return f.parent, nil
	}
	child := make(chan domain.ClientEvent)
	f.children = append(f.children, child)
	return child, nil
}

func (f *familyStreams) parentRequest() AgentChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.request
}

func startTestChild(t *testing.T, service *agentRunService, parentID int64) *domain.AgentRun {
	t.Helper()
	child, err := service.StartChildRun(context.Background(), parentID, StartChildAgentRunRequest{
		UserID:      testUserID,
		WorkspaceID: testWorkspaceID,
		Model:       testModel,
		Prompt:      "child",
	})
	if err != nil {
		t.Fatalf("start child: %v", err)
	}
	return child
}

func waitFor(t *testing.T, done func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func runError(t *testing.T, repo *fakeAgentRunRepository, runID int64) string {
	t.Helper()
	run, err := repo.GetRun(context.Background(), runID)
	if err != nil || run == nil {
		t.Fatalf("get run %d: %v", runID, err)
	}
	return run.Error
}

// A sub-agent never outlives the run that started it: however that run
// ends, the sub-agents it left running stop, and say why.
func TestAgentRunService_RunEndStopsItsSubAgents(t *testing.T) {
	for _, tc := range []struct {
		name   string
		end    func(t *testing.T, service *agentRunService, streams *familyStreams, parentID int64)
		parent domain.AgentRunStatus
	}{
		{
			name: "completes",
			end: func(_ *testing.T, _ *agentRunService, streams *familyStreams, _ int64) {
				streams.parent <- domain.ClientEvent{Done: true}
			},
			parent: domain.AgentRunCompleted,
		},
		{
			name: "fails",
			end: func(_ *testing.T, _ *agentRunService, streams *familyStreams, _ int64) {
				streams.parent <- domain.ClientEvent{ErrorMessage: "budget reached"}
				streams.parent <- domain.ClientEvent{Done: true}
			},
			parent: domain.AgentRunFailed,
		},
		{
			name: "is cancelled",
			end: func(t *testing.T, service *agentRunService, _ *familyStreams, parentID int64) {
				if err := service.CancelRun(context.Background(), testUserID, parentID); err != nil {
					t.Fatalf("cancel parent: %v", err)
				}
			},
			parent: domain.AgentRunCancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeAgentRunRepository()
			streams := newFamilyStreams()
			service, _ := newConversationRunner(t, repo, streams.stream)

			parent := startTestRun(t, service, "parent")
			child := startTestChild(t, service, parent.ID)

			tc.end(t, service, streams, parent.ID)

			waitForRunStatus(t, repo, parent.ID, tc.parent)
			waitForRunStatus(t, repo, child.ID, domain.AgentRunCancelled)
			want := "stopped because run #1, which started this sub-agent, ended"
			if got := runError(t, repo, child.ID); got != want {
				t.Fatalf("expected the sub-agent to say why it stopped\n got: %q\nwant: %q", got, want)
			}
		})
	}
}

// A sub-agent's own sub-agents stop with it.
func TestAgentRunService_StoppedSubAgentStopsItsOwn(t *testing.T) {
	repo := newFakeAgentRunRepository()
	streams := newFamilyStreams()
	service, _ := newConversationRunner(t, repo, streams.stream)

	parent := startTestRun(t, service, "parent")
	child := startTestChild(t, service, parent.ID)
	grandchild := startTestChild(t, service, child.ID)

	streams.parent <- domain.ClientEvent{Done: true}

	waitForRunStatus(t, repo, child.ID, domain.AgentRunCancelled)
	waitForRunStatus(t, repo, grandchild.ID, domain.AgentRunCancelled)
	if got := runError(t, repo, grandchild.ID); !strings.Contains(got, "run #2") {
		t.Fatalf("expected the grandchild to name its own parent, got %q", got)
	}
}

// Once a run has ended, nothing starts a sub-agent for it, and no run is made.
func TestAgentRunService_SubAgentRefusedAfterItsParentEnded(t *testing.T) {
	repo := newFakeAgentRunRepository()
	streams := newFamilyStreams()
	service, _ := newConversationRunner(t, repo, streams.stream)

	parent := startTestRun(t, service, "parent")
	streams.parent <- domain.ClientEvent{Done: true}
	waitForRunStatus(t, repo, parent.ID, domain.AgentRunCompleted)

	_, err := service.StartChildRun(context.Background(), parent.ID, StartChildAgentRunRequest{
		UserID:      testUserID,
		WorkspaceID: testWorkspaceID,
		Model:       testModel,
		Prompt:      "too late",
	})
	if !errors.Is(err, domain.ErrAgentRunNotActive) {
		t.Fatalf("expected the sub-agent to be refused, got %v", err)
	}
	runs, err := repo.ListRuns(context.Background(), testUserID, testWorkspaceID)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("expected no run to be made for a refused sub-agent, got %d runs", len(runs))
	}
}

// The parent's run learns which of its sub-agents are still running, and
// only its own.
func TestAgentRunService_RunningSubAgentsListsOnlyTheRunsOwn(t *testing.T) {
	repo := newFakeAgentRunRepository()
	streams := newFamilyStreams()
	service, _ := newConversationRunner(t, repo, streams.stream)

	parent := startTestRun(t, service, "parent")
	running := streams.parentRequest().RunningSubAgents
	if running == nil {
		t.Fatal("expected the run to be told how to list its sub-agents")
	}
	if got := running(); len(got) != 0 {
		t.Fatalf("expected no sub-agents yet, got %v", got)
	}

	first := startTestChild(t, service, parent.ID)
	second := startTestChild(t, service, parent.ID)
	startTestChild(t, service, first.ID)
	if got, want := running(), []int64{first.ID, second.ID}; !slices.Equal(got, want) {
		t.Fatalf("expected the run's own sub-agents %v, got %v", want, got)
	}

	streams.mu.Lock()
	firstStream := streams.children[0]
	streams.mu.Unlock()
	firstStream <- domain.ClientEvent{Done: true}
	waitForRunStatus(t, repo, first.ID, domain.AgentRunCompleted)
	waitFor(t, func() bool { return slices.Equal(running(), []int64{second.ID}) }, "the finished sub-agent to leave the list")
}

// What devpad tells the model mid-run is saved as a user turn of its own,
// marked as devpad's, after the step it follows.
func TestAgentRunService_SavesANoticeAsItsOwnTurn(t *testing.T) {
	repo := newFakeAgentRunRepository()
	events := make(chan domain.ClientEvent, 4)
	service, conversations := newConversationRunner(t, repo, streamFrom(events))

	run := startTestRun(t, service, "do it")
	events <- domain.ClientEvent{TextDelta: "done, I think"}
	events <- domain.ClientEvent{Notice: "your sub-agent is still running"}
	events <- domain.ClientEvent{TextDelta: "waited"}
	events <- domain.ClientEvent{Done: true}
	close(events)
	waitForRunStatus(t, repo, run.ID, domain.AgentRunCompleted)

	history := conversations.history(testConversationID)
	want := "user:do it | assistant:done, I think | user:your sub-agent is still running | assistant:waited"
	if got := strings.Join(turnSummary(history), " | "); got != want {
		t.Fatalf("unexpected history\n got: %s\nwant: %s", got, want)
	}
	for i, turn := range history {
		if turn.Notice != (i == 2) {
			t.Fatalf("expected only the notice to be marked as devpad's, turn %d is %v", i, turn.Notice)
		}
	}
}

// A response with no words and no tool call, which the model was told was
// empty, is not saved: the model is not sent it again, and the saved history
// is what it is sent.
func TestAgentRunService_LeavesOutTheEmptyResponseANoticeAnswers(t *testing.T) {
	repo := newFakeAgentRunRepository()
	events := make(chan domain.ClientEvent, 4)
	service, conversations := newConversationRunner(t, repo, streamFrom(events))

	run := startTestRun(t, service, "do it")
	events <- domain.ClientEvent{ReasoningDelta: "Let me write weapons.js."}
	events <- domain.ClientEvent{Notice: "your last response was empty"}
	events <- domain.ClientEvent{TextDelta: "wrote it"}
	events <- domain.ClientEvent{Done: true}
	close(events)
	waitForRunStatus(t, repo, run.ID, domain.AgentRunCompleted)

	history := conversations.history(testConversationID)
	want := "user:do it | user:your last response was empty | assistant:wrote it"
	if got := strings.Join(turnSummary(history), " | "); got != want {
		t.Fatalf("unexpected history\n got: %s\nwant: %s", got, want)
	}
	if !history[1].Notice {
		t.Fatal("expected the notice to be marked as devpad's")
	}
}
