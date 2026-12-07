package shared

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/devpad-org/devpad/internal/ai/domain"
)

// toolDelta is one streamed chat completion chunk holding one tool call delta.
func toolDelta(t *testing.T, index int, id, name, arguments string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{
		"tool_calls": []any{map[string]any{
			"index":    index,
			"id":       id,
			"function": map[string]any{"name": name, "arguments": arguments},
		}},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	return "data: " + string(raw) + "\n\n"
}

func TestReadSSEStream_ToolCallDeltas(t *testing.T) {
	type want struct{ id, name, arguments string }

	tests := []struct {
		name   string
		deltas func(t *testing.T) []string
		want   []want
	}{
		{
			name: "id repeated on every fragment",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "call_1", "list_files", ""),
					toolDelta(t, 0, "call_1", "", `{"path":"",`),
					toolDelta(t, 0, "call_1", "", `"max_depth":`),
					toolDelta(t, 0, "call_1", "", `2}`),
				}
			},
			want: []want{{"call_1", "list_files", `{"path":"","max_depth":2}`}},
		},
		{
			name: "arguments in one fragment after the name",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "call_1", "list_files", ""),
					toolDelta(t, 0, "call_1", "", `{"path":"frontend"}`),
				}
			},
			want: []want{{"call_1", "list_files", `{"path":"frontend"}`}},
		},
		{
			name: "name repeated on every fragment",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "call_1", "read_file", `{"path":`),
					toolDelta(t, 0, "call_1", "read_file", `"a.txt"}`),
				}
			},
			want: []want{{"call_1", "read_file", `{"path":"a.txt"}`}},
		},
		{
			name: "parallel calls interleaved",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "call_1", "read_file", ""),
					toolDelta(t, 1, "call_2", "list_files", ""),
					toolDelta(t, 0, "call_1", "", `{"path":`),
					toolDelta(t, 1, "call_2", "", `{"path":`),
					toolDelta(t, 0, "call_1", "", `"a.txt"}`),
					toolDelta(t, 1, "call_2", "", `"src"}`),
				}
			},
			want: []want{
				{"call_1", "read_file", `{"path":"a.txt"}`},
				{"call_2", "list_files", `{"path":"src"}`},
			},
		},
		{
			name: "id arrives after the name",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "", "read_file", `{"path":`),
					toolDelta(t, 0, "call_1", "", `"a.txt"}`),
				}
			},
			want: []want{{"call_1", "read_file", `{"path":"a.txt"}`}},
		},
		{
			name: "skipped index leaves no empty call",
			deltas: func(t *testing.T) []string {
				return []string{toolDelta(t, 1, "call_2", "read_file", `{}`)}
			},
			want: []want{{"call_2", "read_file", `{}`}},
		},
		{
			name: "another call at a used index replaces it",
			deltas: func(t *testing.T) []string {
				return []string{
					toolDelta(t, 0, "call_1", "read_file", `{"path":"a.txt"}`),
					toolDelta(t, 0, "call_2", "list_files", `{"path":"src"}`),
				}
			},
			want: []want{{"call_2", "list_files", `{"path":"src"}`}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sse := strings.Join(tt.deltas(t), "") + "data: [DONE]\n\n"
			ch := make(chan domain.ProviderEvent, 16)
			go ReadSSEStream("Test", io.NopCloser(strings.NewReader(sse)), ch)

			var calls []domain.ToolCall
			for event := range ch {
				calls = append(calls, event.ToolCalls...)
			}
			if len(calls) != len(tt.want) {
				t.Fatalf("got %d tool calls, want %d: %+v", len(calls), len(tt.want), calls)
			}
			for i, want := range tt.want {
				got := calls[i]
				if got.ID != want.id || got.Function.Name != want.name || got.Function.Arguments != want.arguments {
					t.Errorf("call %d = %q %q %q, want %q %q %q", i, got.ID, got.Function.Name, got.Function.Arguments, want.id, want.name, want.arguments)
				}
				if got.Type != "function" {
					t.Errorf("call %d type = %q, want function", i, got.Type)
				}
			}
		})
	}
}

// A call streamed without an id gets one of devpad's, the same each time the
// calls are read; fragments that name and carry nothing are no call.
func TestToolCallAccumulator_CallWithoutAnID(t *testing.T) {
	var a ToolCallAccumulator
	if !a.Empty() {
		t.Fatal("expected a new accumulator to be empty")
	}
	a.Add(ToolCallDelta{Index: 1})
	if !a.Empty() {
		t.Fatal("expected a fragment with nothing in it to be no call")
	}

	var delta ToolCallDelta
	delta.Index = 0
	delta.Function.Name = "write_file"
	delta.Function.Arguments = `{"path":"a.js"}`
	a.Add(delta)
	if a.Empty() {
		t.Fatal("expected the call to count")
	}

	calls := a.Calls()
	if len(calls) != 1 || calls[0].Function.Name != "write_file" || !strings.HasPrefix(calls[0].ID, "call_devpad_") {
		t.Fatalf("expected the call under an id of devpad's, got %+v", calls)
	}
	if again := a.Calls(); again[0].ID != calls[0].ID {
		t.Fatalf("expected the same id each time, got %q then %q", calls[0].ID, again[0].ID)
	}
}

// A response that finished to call tools but holds none that can be read
// fails, rather than end as if the model were done.
func TestReadSSEStream_ToolCallsFinishWithoutACallFails(t *testing.T) {
	sse := `data: {"choices":[{"delta":{"content":""},"finish_reason":"tool_calls"}]}` + "\n\n" + "data: [DONE]\n\n"
	ch := make(chan domain.ProviderEvent, 8)
	go ReadSSEStream("Test", io.NopCloser(strings.NewReader(sse)), ch)

	var events []domain.ProviderEvent
	for event := range ch {
		events = append(events, event)
	}
	last := events[len(events)-1]
	want := "Test ended its response to call a tool but sent no tool call devpad could read"
	if last.Err == nil || last.Err.Error() != want {
		t.Fatalf("expected final error %q, got %+v", want, last)
	}
}

func TestStreamTail_KeepsTheLastEvents(t *testing.T) {
	var tail StreamTail
	for i := 0; i < maxTailEvents+3; i++ {
		tail.Add(strings.Repeat("x", i))
	}
	tail.Add(strings.Repeat("y", maxLoggedEventBytes+10))
	if len(tail.events) != maxTailEvents {
		t.Fatalf("expected %d events kept, got %d", maxTailEvents, len(tail.events))
	}
	if got := tail.events[0]; got != strings.Repeat("x", 4) {
		t.Fatalf("expected the oldest kept event to be the fifth, got %q", got)
	}
	if got := tail.events[maxTailEvents-1]; got != strings.Repeat("y", maxLoggedEventBytes)+"…" {
		t.Fatalf("expected a long event to be cut, got %d bytes", len(got))
	}
}
