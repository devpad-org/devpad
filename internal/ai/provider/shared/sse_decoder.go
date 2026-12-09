package shared

import (
	"bufio"
	"encoding/json"
	"io"
	"strings"

	"github.com/devpad-org/devpad/internal/ai/domain"
)

// chatUsage is a chat completion's usage. prompt_tokens includes the cached
// tokens and, where the provider reports them, the tokens written to its
// cache. Moonshot also reports cached_tokens at the top level.
type chatUsage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	CachedTokens        int64 `json:"cached_tokens"`
	PromptTokensDetails struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
}

// ChatStreamDecoder returns a decoder for an OpenAI-compatible chat completions
// stream. provider names the provider in the errors the decoder reports.
func ChatStreamDecoder(provider string) StreamDecoder {
	return func(body io.ReadCloser, ch chan<- domain.ProviderEvent) {
		ReadSSEStream(provider, body, ch)
	}
}

// ReadSSEStream reads an OpenAI-compatible SSE stream and emits normalized events.
// A stream that is cut off, rejected, or unreadable ends with an error event
// instead of Done, after the usage reported so far.
func ReadSSEStream(provider string, body io.ReadCloser, ch chan<- domain.ProviderEvent) {
	defer close(ch)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	toolCalls := ToolCallAccumulator{Provider: provider}
	var usage *chatUsage
	finished := false
	finishReason := ""
	// A finish reason that means the response is unusable. Reading goes on,
	// since the usage it was billed for arrives after it.
	var failure error
	sawText := false
	var tail StreamTail

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		data := strings.TrimPrefix(line, "data: ")
		if data == "" {
			continue
		}
		tail.Add(data)
		if data == "[DONE]" {
			emitUsage(ch, usage)
			if failure != nil {
				ch <- domain.ProviderEvent{Err: failure}
				return
			}
			EndResponse(ch, provider, &toolCalls, finishReason, sawText, &tail)
			return
		}

		var chunk struct {
			Usage   *chatUsage `json:"usage"`
			Choices []struct {
				Delta struct {
					ReasoningContent string          `json:"reasoning_content"`
					Content          json.RawMessage `json:"content"`
					ToolCalls        []ToolCallDelta `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			emitUsage(ch, usage)
			ch <- domain.ProviderEvent{Err: MalformedEventError(provider, data, err)}
			return
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			if message, ok := ChatStreamErrorMessage([]byte(data)); ok {
				emitUsage(ch, usage)
				ch <- domain.ProviderEvent{Err: ProviderStreamError(provider, message)}
				return
			}
			continue
		}

		choice := chunk.Choices[0]
		reasoningDelta := choice.Delta.ReasoningContent
		textDelta := textDelta(choice.Delta.Content)
		contentReasoning, contentText := contentDeltas(choice.Delta.Content)
		if contentReasoning != "" {
			reasoningDelta += contentReasoning
		}
		if contentText != "" {
			textDelta += contentText
		}

		if reasoningDelta != "" {
			ch <- domain.ProviderEvent{ReasoningDelta: reasoningDelta}
		}
		if textDelta != "" {
			ch <- domain.ProviderEvent{TextDelta: textDelta}
			if strings.TrimSpace(textDelta) != "" {
				sawText = true
			}
		}

		for _, delta := range choice.Delta.ToolCalls {
			toolCalls.Add(delta)
		}

		if choice.FinishReason != "" {
			finishReason = choice.FinishReason
			if err := FinishReasonError(provider, choice.FinishReason); err != nil {
				failure = err
			} else {
				finished = true
			}
		}
	}

	emitUsage(ch, usage)
	if err := scanner.Err(); err != nil {
		ch <- domain.ProviderEvent{Err: ReadStreamError(provider, err)}
		return
	}
	if failure != nil {
		ch <- domain.ProviderEvent{Err: failure}
		return
	}
	if !finished {
		ch <- domain.ProviderEvent{Err: IncompleteStreamError(provider)}
		return
	}

	EndResponse(ch, provider, &toolCalls, finishReason, sawText, &tail)
}

// EndResponse ends an OpenAI-compatible response that finished: with its
// tool calls, if it has any, and Done. A response that finished to call
// tools without one devpad can read fails instead, and a response that came
// to nothing at all is logged, with the events it ended with, before the
// run reports it.
func EndResponse(ch chan<- domain.ProviderEvent, provider string, toolCalls *ToolCallAccumulator, finishReason string, sawText bool, tail *StreamTail) {
	if toolCalls.Empty() {
		if IsToolCallsFinish(finishReason) {
			tail.Log(provider, finishReason, "ended a response to call a tool but sent no tool call devpad could read")
			ch <- domain.ProviderEvent{Err: MissingToolCallsError(provider)}
			return
		}
		if !sawText {
			tail.Log(provider, finishReason, "ended a response with no text and no tool call")
		}
	}
	toolCalls.Emit(ch)
	ch <- domain.ProviderEvent{Done: true}
}

// emitUsage sends what the request was billed for, before any error or the
// end of the stream.
func emitUsage(ch chan<- domain.ProviderEvent, usage *chatUsage) {
	if usage == nil {
		return
	}
	cached := usage.PromptTokensDetails.CachedTokens
	if cached == 0 {
		cached = usage.CachedTokens
	}
	ch <- domain.ProviderEvent{Usage: ReportedUsage{
		PromptTokens:     usage.PromptTokens,
		CachedTokens:     cached,
		CacheWriteTokens: usage.PromptTokensDetails.CacheWriteTokens,
		OutputTokens:     usage.CompletionTokens,
	}.Billed()}
}

type contentChunk struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking json.RawMessage `json:"thinking"`
}

func textDelta(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err != nil {
		return ""
	}
	return text
}

func contentDeltas(raw json.RawMessage) (string, string) {
	if len(raw) == 0 || textDelta(raw) != "" {
		return "", ""
	}

	var chunks []contentChunk
	if err := json.Unmarshal(raw, &chunks); err == nil {
		return deltasFromContentChunks(chunks)
	}

	var chunk contentChunk
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return "", ""
	}
	return deltasFromContentChunks([]contentChunk{chunk})
}

func deltasFromContentChunks(chunks []contentChunk) (string, string) {
	var reasoning strings.Builder
	var text strings.Builder
	for _, chunk := range chunks {
		switch chunk.Type {
		case "thinking":
			reasoning.WriteString(thinkingText(chunk))
		case "text", "output_text", "":
			text.WriteString(chunk.Text)
		default:
			if chunk.Text != "" {
				text.WriteString(chunk.Text)
			}
		}
	}
	return reasoning.String(), text.String()
}

func thinkingText(chunk contentChunk) string {
	if chunk.Text != "" {
		return chunk.Text
	}
	if len(chunk.Thinking) == 0 {
		return ""
	}

	if text := textDelta(chunk.Thinking); text != "" {
		return text
	}

	var parts []contentChunk
	if err := json.Unmarshal(chunk.Thinking, &parts); err == nil {
		_, text := deltasFromContentChunks(parts)
		return text
	}

	var part contentChunk
	if err := json.Unmarshal(chunk.Thinking, &part); err == nil {
		_, text := deltasFromContentChunks([]contentChunk{part})
		return text
	}
	return ""
}
