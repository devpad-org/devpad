package minimax

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/ai/domain"
	aiprovider "github.com/devpad-org/devpad/internal/ai/provider"
	"github.com/devpad-org/devpad/internal/ai/testkit"
)

func TestAdapterContract(t *testing.T) {
	testkit.RunAdapterContract(t, testkit.AdapterContract{
		NewAdapter: func() aiprovider.Adapter {
			return NewAdapter()
		},
		Configure: func(adapter aiprovider.Adapter, serverURL string, client *http.Client) {
			tested := adapter.(*Adapter)
			tested.baseURL = serverURL
			tested.client = client
		},
		ExpectedProviderID:   "minimax",
		ExpectedProviderName: "MiniMax",
		ExpectedProtocol:     aiprovider.ProtocolOpenAIChat,
		ExpectedModelIDs:     []string{"MiniMax-M3.1-Flash", "MiniMax-M4", "MiniMax-M3"},
		Request: aiprovider.StreamRequest{
			Model: "MiniMax-M3",
			Turns: []domain.Turn{domain.NewTextTurn(domain.RoleUser, "hello")},
		},
	})
}

func TestBuildChatRequest_UsesReasoningSplitAndReasoningDetails(t *testing.T) {
	thinkingState := json.RawMessage(`[
		{
			"type":"reasoning.text",
			"id":"reasoning-text-9",
			"format":"MiniMax-response-v1",
			"index":0,
			"text":"I should inspect the current files before editing."
		}
	]`)

	model, ok := domain.ModelByID(NewAdapter().Models(), "MiniMax-M3")
	if !ok {
		t.Fatal("expected MiniMax-M3 model")
	}

	req := aiprovider.StreamRequest{
		Model: "MiniMax-M3",
		Turns: []domain.Turn{
			domain.NewTextTurn(domain.RoleUser, "Check the repo."),
			{
				Role: domain.RoleAssistant,
				Parts: []domain.Part{
					{Kind: domain.PartThinking, Thinking: &domain.ThinkingPart{Text: "I should inspect the current files before editing.", State: thinkingState}},
					{Kind: domain.PartToolCall, ToolCall: &domain.ToolCall{
						ID:   "call_1",
						Type: "function",
						Function: domain.ToolCallFunction{
							Name:      "read_file",
							Arguments: `{"path":"README.md"}`,
						},
					}},
				},
			},
			domain.NewToolResultTurn("call_1", "read_file", "README contents", false),
		},
		Tools: []domain.ToolDefinition{{
			Type: "function",
			Function: domain.ToolFunction{
				Name:        "read_file",
				Description: "Read a file",
			},
		}},
	}

	body := buildChatRequest(req, model)

	if !body.ReasoningSplit {
		t.Fatal("expected reasoning_split to be enabled for MiniMax")
	}
	if len(body.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(body.Messages))
	}
	if len(body.Messages[0].ReasoningDetails) != 0 {
		t.Fatal("expected user message to omit reasoning_details")
	}
	if len(body.Messages[1].ReasoningDetails) != 1 {
		t.Fatalf("expected assistant message to include one reasoning detail, got %d", len(body.Messages[1].ReasoningDetails))
	}
	detail := body.Messages[1].ReasoningDetails[0]
	if detail.Type != "reasoning.text" {
		t.Fatalf("expected reasoning detail type reasoning.text, got %q", detail.Type)
	}
	if detail.ID != "reasoning-text-9" {
		t.Fatalf("expected preserved reasoning detail id, got %q", detail.ID)
	}
	if detail.Format != "MiniMax-response-v1" {
		t.Fatalf("expected MiniMax reasoning format, got %q", detail.Format)
	}
	if detail.Text != "I should inspect the current files before editing." {
		t.Fatalf("expected preserved reasoning text, got %q", detail.Text)
	}
	if body.Messages[1].ToolCalls[0].Function.Name != "read_file" {
		t.Fatalf("expected tool call name read_file, got %q", body.Messages[1].ToolCalls[0].Function.Name)
	}
}

func TestBuildChatRequest_SetsOutputLimit(t *testing.T) {
	for _, model := range NewAdapter().Models() {
		body := buildChatRequest(aiprovider.StreamRequest{
			Model: model.ID,
			Turns: []domain.Turn{domain.NewTextTurn(domain.RoleUser, "hello")},
		}, model)
		if body.MaxCompletionTokens != maxCompletionTokens {
			t.Fatalf("%s: expected max_completion_tokens %d, got %d", model.ID, maxCompletionTokens, body.MaxCompletionTokens)
		}
	}
}

func TestReasoningDetailsFromTurn_LeavesOutOtherProvidersState(t *testing.T) {
	turn := domain.Turn{Role: domain.RoleAssistant, Parts: []domain.Part{{
		Kind: domain.PartThinking,
		Thinking: &domain.ThinkingPart{
			Text:  "Check the files.",
			State: json.RawMessage(`[{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"enc"}]`),
		},
	}}}

	details := reasoningDetailsFromTurn(turn)
	if len(details) != 1 || details[0].Type != "reasoning.text" || details[0].Text != "Check the files." {
		t.Fatalf("expected a detail built from the reasoning's text, got %+v", details)
	}
}

func TestBuildChatRequest_M3AdaptiveThinking(t *testing.T) {
	model, ok := domain.ModelByID(NewAdapter().Models(), "MiniMax-M3")
	if !ok {
		t.Fatal("expected MiniMax-M3 model")
	}

	body := buildChatRequest(aiprovider.StreamRequest{
		Model: "MiniMax-M3",
		Turns: []domain.Turn{domain.NewTextTurn(domain.RoleUser, "hello")},
	}, model)

	if !body.ReasoningSplit {
		t.Fatal("expected reasoning_split to be enabled for MiniMax M3")
	}
	if body.Thinking == nil {
		t.Fatal("expected MiniMax M3 thinking configuration")
	}
	if body.Thinking.Type != "adaptive" {
		t.Fatalf("expected adaptive thinking, got %q", body.Thinking.Type)
	}
}

func TestBuildChatRequest_M3DisabledThinking(t *testing.T) {
	model, ok := domain.ModelByID(NewAdapter().Models(), "MiniMax-M3")
	if !ok {
		t.Fatal("expected MiniMax-M3 model")
	}

	body := buildChatRequest(aiprovider.StreamRequest{
		Model:    "MiniMax-M3",
		Turns:    []domain.Turn{domain.NewTextTurn(domain.RoleUser, "hello")},
		Thinking: &domain.ThinkingConfig{Enabled: boolPtr(false)},
	}, model)

	if body.ReasoningSplit {
		t.Fatal("expected reasoning_split to be disabled when MiniMax M3 thinking is disabled")
	}
	if body.Thinking == nil {
		t.Fatal("expected MiniMax M3 thinking configuration")
	}
	if body.Thinking.Type != "disabled" {
		t.Fatalf("expected disabled thinking, got %q", body.Thinking.Type)
	}
}

func TestBuildChatRequest_AlwaysReasoningModelsUseReasoningContentAndEffort(t *testing.T) {
	for _, modelID := range []string{"MiniMax-M4", "MiniMax-M3.1-Flash"} {
		t.Run(modelID, func(t *testing.T) {
			model, ok := domain.ModelByID(NewAdapter().Models(), modelID)
			if !ok {
				t.Fatalf("expected %s model", modelID)
			}
			if model.Thinking.CanDisable {
				t.Fatalf("expected %s thinking to be always on", modelID)
			}

			req := aiprovider.StreamRequest{
				Model: modelID,
				Turns: []domain.Turn{
					domain.NewTextTurn(domain.RoleUser, "Check the repo."),
					{
						Role: domain.RoleAssistant,
						Parts: []domain.Part{
							{Kind: domain.PartThinking, Thinking: &domain.ThinkingPart{Text: "Inspect files first."}},
							{Kind: domain.PartText, Text: "Looking now."},
						},
					},
					domain.NewTextTurn(domain.RoleUser, "Thanks."),
				},
			}

			body := buildChatRequest(req, model)

			if !body.ReasoningSplit {
				t.Fatalf("expected reasoning_split to be enabled for %s", modelID)
			}
			if body.Thinking == nil || body.Thinking.Type != "adaptive" {
				t.Fatalf("expected adaptive thinking, got %+v", body.Thinking)
			}
			if body.ReasoningEffort != "high" {
				t.Fatalf("expected default reasoning_effort high, got %q", body.ReasoningEffort)
			}
			if body.Messages[1].ReasoningContent != "Inspect files first." {
				t.Fatalf("expected assistant reasoning_content to be preserved, got %q", body.Messages[1].ReasoningContent)
			}
			if len(body.Messages[1].ReasoningDetails) != 0 {
				t.Fatalf("expected %s to omit reasoning_details", modelID)
			}

			req.Thinking = &domain.ThinkingConfig{Effort: "low"}
			if effort := buildChatRequest(req, model).ReasoningEffort; effort != "low" {
				t.Fatalf("expected requested reasoning_effort low, got %q", effort)
			}
		})
	}
}

func TestBuildChatRequest_M3OmitsReasoningEffort(t *testing.T) {
	model, ok := domain.ModelByID(NewAdapter().Models(), "MiniMax-M3")
	if !ok {
		t.Fatal("expected MiniMax-M3 model")
	}

	body := buildChatRequest(aiprovider.StreamRequest{
		Model: "MiniMax-M3",
		Turns: []domain.Turn{domain.NewTextTurn(domain.RoleUser, "hello")},
	}, model)

	if body.ReasoningEffort != "" {
		t.Fatalf("expected MiniMax M3 to omit reasoning_effort, got %q", body.ReasoningEffort)
	}
}

func TestReadSSEStream_ReasoningContentUsesIncrementalDeltas(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Plan\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"Plan more\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"Hello\"}}]}\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 64)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}

	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}
	if events[0].ReasoningDelta != "Plan" {
		t.Fatalf("expected first reasoning fragment Plan, got %q", events[0].ReasoningDelta)
	}
	if events[1].ReasoningDelta != "Plan more" {
		t.Fatalf("expected second reasoning fragment to pass through unchanged, got %q", events[1].ReasoningDelta)
	}
	if events[2].TextDelta != "Hello" {
		t.Fatalf("expected content delta Hello, got %q", events[2].TextDelta)
	}
	if !events[3].Done {
		t.Fatal("expected final Done event")
	}
}

func TestReadSSEStream_ReasoningSplitUsesCumulativeDeltas(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"reasoning_details\":[{\"type\":\"reasoning.text\",\"id\":\"reasoning-text-1\",\"format\":\"MiniMax-response-v1\",\"index\":0,\"text\":\"Plan\"}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning_details\":[{\"type\":\"reasoning.text\",\"id\":\"reasoning-text-1\",\"format\":\"MiniMax-response-v1\",\"index\":0,\"text\":\"Plan more\"}],\"content\":\"Hello\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"Hello world\"}}]}\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 64)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}

	if len(events) != 5 {
		t.Fatalf("expected 5 events, got %d", len(events))
	}
	if events[0].ReasoningDelta != "Plan" {
		t.Fatalf("expected first reasoning chunk Plan, got %q", events[0].ReasoningDelta)
	}
	if string(events[0].ReasoningState) != `[{"type":"reasoning.text","id":"reasoning-text-1","format":"MiniMax-response-v1","index":0,"text":"Plan"}]` {
		t.Fatalf("expected first thinking state payload to be preserved, got %s", string(events[0].ReasoningState))
	}
	if events[1].ReasoningDelta != " more" {
		t.Fatalf("expected second reasoning delta ' more', got %q", events[1].ReasoningDelta)
	}
	if events[2].TextDelta != "Hello" {
		t.Fatalf("expected first content delta Hello, got %q", events[2].TextDelta)
	}
	if events[3].TextDelta != " world" {
		t.Fatalf("expected second content delta ' world', got %q", events[3].TextDelta)
	}
	if !events[4].Done {
		t.Fatal("expected final Done event")
	}
}

func TestReadSSEStream_ToolCallIDRepeatedOnEveryFragment(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"list_files\",\"arguments\":\"\"}}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"arguments\":\"{\\\"max_depth\\\":\"}}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"function\":{\"arguments\":\"2}\"}}]}}]}\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 8)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var calls []domain.ToolCall
	for event := range ch {
		calls = append(calls, event.ToolCalls...)
	}
	if len(calls) != 1 {
		t.Fatalf("got %d tool calls, want 1: %+v", len(calls), calls)
	}
	if calls[0].Function.Name != "list_files" || calls[0].Function.Arguments != `{"max_depth":2}` {
		t.Errorf("call = %q %q, want list_files with its whole arguments", calls[0].Function.Name, calls[0].Function.Arguments)
	}
}

func TestReadSSEStream_ToolCallsStillAccumulate(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"arguments\":\"{\\\"path\\\":\\\"a.txt\\\"\"}}]}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"}\"}}]}}]}\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 64)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}

	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d", len(events))
	}
	if len(events[0].ToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(events[0].ToolCalls))
	}
	if events[0].ToolCalls[0].Function.Arguments != `{"path":"a.txt"}` {
		t.Fatalf("expected accumulated tool arguments, got %q", events[0].ToolCalls[0].Function.Arguments)
	}
	if !events[1].Done {
		t.Fatal("expected final Done event")
	}
}

func TestReadSSEStream_ReportsFailures(t *testing.T) {
	toolCallChunk := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}` + "\n\n"

	tests := []struct {
		name    string
		sse     string
		wantErr string
	}{
		{
			name:    "cut off at the output token limit",
			sse:     toolCallChunk + "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n",
			wantErr: "MiniMax stopped the response because it reached the output token limit",
		},
		{
			name:    "base_resp error",
			sse:     toolCallChunk + "data: {\"choices\":[],\"base_resp\":{\"status_code\":1002,\"status_msg\":\"rate limit exceeded\"}}\n\n",
			wantErr: "MiniMax returned an error: rate limit exceeded",
		},
		{
			name:    "stream closes mid tool call",
			sse:     toolCallChunk,
			wantErr: "MiniMax response stream ended before the response finished",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ch := make(chan domain.ProviderEvent, 64)
			go readSSEStream(io.NopCloser(strings.NewReader(tt.sse)), ch)

			var events []domain.ProviderEvent
			for event := range ch {
				events = append(events, event)
			}

			last := events[len(events)-1]
			if last.Err == nil || last.Err.Error() != tt.wantErr {
				t.Fatalf("expected final error %q, got %+v", tt.wantErr, last)
			}
			for _, event := range events {
				if event.Done || len(event.ToolCalls) > 0 {
					t.Fatalf("a failed stream must not report Done or tool calls, got %+v", event)
				}
			}
		})
	}
}

func TestReadSSEStream_SuccessfulBaseRespIsNotAnError(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"Hi\"},\"finish_reason\":\"stop\"}],\"base_resp\":{\"status_code\":0,\"status_msg\":\"\"}}\n\n"

	ch := make(chan domain.ProviderEvent, 64)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}
	if !events[len(events)-1].Done {
		t.Fatalf("expected final Done event, got %+v", events[len(events)-1])
	}
}

func TestReadSSEStream_ReportsUsageOfATruncatedResponse(t *testing.T) {
	events := readSSEEvents("data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"},\"finish_reason\":\"length\"}]}\n\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":50,\"completion_tokens\":7}}\n\n" +
		"data: [DONE]\n\n")

	if len(events) != 3 || events[1].Usage == nil || events[2].Err == nil {
		t.Fatalf("expected text, usage, then an error, got %+v", events)
	}
	if events[1].Usage.OutputTokens != 7 {
		t.Fatalf("expected the truncated response's output tokens, got %+v", *events[1].Usage)
	}
}

func boolPtr(v bool) *bool { return &v }

// A tool call MiniMax sends without an id still reaches the run, under an id
// of devpad's, rather than vanish and end the run as if the model were done.
func TestReadSSEStream_ToolCallWithoutAnIDIsKept(t *testing.T) {
	sse := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"type":"function","function":{"name":"write_file","arguments":"{\"path\":\"a.js\"}"}}]},"finish_reason":"tool_calls"}]}` + "\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 8)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var calls []domain.ToolCall
	done := false
	for event := range ch {
		if event.Err != nil {
			t.Fatalf("unexpected error: %v", event.Err)
		}
		calls = append(calls, event.ToolCalls...)
		done = done || event.Done
	}
	if len(calls) != 1 || calls[0].Function.Name != "write_file" || calls[0].Function.Arguments != `{"path":"a.js"}` {
		t.Fatalf("expected the write_file call, got %+v", calls)
	}
	if !strings.HasPrefix(calls[0].ID, "call_devpad_") {
		t.Fatalf("expected the call to get an id of devpad's, got %q", calls[0].ID)
	}
	if !done {
		t.Fatal("expected the response to finish")
	}
}

// A response that finished to call a tool but holds none devpad can read
// fails, rather than end the run as if the model were done.
func TestReadSSEStream_ToolCallsFinishWithoutACallFails(t *testing.T) {
	sse := `data: {"choices":[{"delta":{"reasoning_content":"Let me write weapons.js."}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
		"data: [DONE]\n\n"

	ch := make(chan domain.ProviderEvent, 8)
	go readSSEStream(io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}
	last := events[len(events)-1]
	want := "MiniMax ended its response to call a tool but sent no tool call devpad could read"
	if last.Err == nil || last.Err.Error() != want {
		t.Fatalf("expected final error %q, got %+v", want, last)
	}
	for _, event := range events {
		if event.Done {
			t.Fatalf("a failed response must not report Done, got %+v", event)
		}
	}
}
