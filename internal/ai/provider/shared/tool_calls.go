package shared

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"slices"
	"strings"

	"github.com/devpad-org/devpad/internal/ai/domain"
)

// ToolCallDelta is one fragment of a streamed chat completion tool call.
type ToolCallDelta struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type pendingToolCall struct {
	call      domain.ToolCall
	arguments strings.Builder
}

// ToolCallAccumulator puts streamed tool calls back together. The index says
// which call a fragment belongs to. Providers differ in which fragments repeat
// the id and name, so a repeat adds nothing and only the arguments accumulate.
type ToolCallAccumulator struct {
	// Provider names the provider in what the accumulator logs.
	Provider string
	pending  map[int]*pendingToolCall
}

// Add folds one fragment into its call. A fragment with both a name and an id
// other than the call's starts a new call at that index, replacing the old one.
func (a *ToolCallAccumulator) Add(delta ToolCallDelta) {
	if a.pending == nil {
		a.pending = make(map[int]*pendingToolCall)
	}
	p := a.pending[delta.Index]
	if p == nil || (delta.Function.Name != "" && delta.ID != "" && p.call.ID != "" && delta.ID != p.call.ID) {
		p = &pendingToolCall{}
		a.pending[delta.Index] = p
	}
	if p.call.ID == "" {
		p.call.ID = delta.ID
	}
	if p.call.Type == "" {
		p.call.Type = delta.Type
	}
	if p.call.Function.Name == "" {
		p.call.Function.Name = delta.Function.Name
	}
	p.arguments.WriteString(delta.Function.Arguments)
}

// Calls returns the calls in index order. A call the provider sent no id for
// gets one of devpad's, which its result goes back with, rather than be lost:
// a response whose tool call vanished would end its run as if the model had
// finished. Fragments that name and carry nothing are no call.
func (a *ToolCallAccumulator) Calls() []domain.ToolCall {
	indexes := make([]int, 0, len(a.pending))
	for index := range a.pending {
		indexes = append(indexes, index)
	}
	slices.Sort(indexes)

	var calls []domain.ToolCall
	for _, index := range indexes {
		p := a.pending[index]
		if p.blank() {
			continue
		}
		if p.call.ID == "" {
			p.call.ID = newToolCallID()
			log.Printf("%s sent a %q tool call without an id; devpad calls it %s", a.Provider, p.call.Function.Name, p.call.ID)
		}
		call := p.call
		if call.Type == "" {
			call.Type = "function"
		}
		call.Function.Arguments = p.arguments.String()
		calls = append(calls, call)
	}
	return calls
}

// Empty reports whether no call has been streamed.
func (a *ToolCallAccumulator) Empty() bool {
	for _, p := range a.pending {
		if !p.blank() {
			return false
		}
	}
	return true
}

func (p *pendingToolCall) blank() bool {
	return p.call.ID == "" && p.call.Function.Name == "" && p.arguments.Len() == 0
}

// newToolCallID makes an id for a tool call the provider sent none for.
func newToolCallID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "call_devpad_" + hex.EncodeToString(b[:])
}

// Emit sends the accumulated calls, if there are any.
func (a *ToolCallAccumulator) Emit(ch chan<- domain.ProviderEvent) {
	if calls := a.Calls(); len(calls) > 0 {
		ch <- domain.ProviderEvent{ToolCalls: calls}
	}
}
