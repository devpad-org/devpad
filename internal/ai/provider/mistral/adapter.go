package mistral

import (
	"context"
	"net/http"
	"strings"

	"github.com/devpad-org/devpad/internal/ai/domain"
	aiprovider "github.com/devpad-org/devpad/internal/ai/provider"
	"github.com/devpad-org/devpad/internal/ai/provider/shared"
)

const (
	providerID   = "mistral"
	providerName = "Mistral AI"
	baseURL      = "https://api.mistral.ai/v1"

	defaultReasoningEffort  = "high"
	disabledReasoningEffort = "none"
)

// Adapter streams OpenAI-compatible chat completions from Mistral.
type Adapter struct {
	client  *http.Client
	baseURL string
}

// NewAdapter creates a new Mistral adapter.
func NewAdapter() *Adapter {
	return &Adapter{
		client:  shared.NewStreamingClient(),
		baseURL: baseURL,
	}
}

func (a *Adapter) ProviderID() string   { return providerID }
func (a *Adapter) ProviderName() string { return providerName }

func (a *Adapter) Protocol() aiprovider.Protocol {
	return aiprovider.ProtocolOpenAIChat
}

func (a *Adapter) Models() []domain.Model {
	adjustableThinking := domain.ThinkingCapability{
		Supported:        true,
		EnabledByDefault: false,
		CanDisable:       true,
		SupportedEfforts: []string{defaultReasoningEffort},
		DefaultEffort:    defaultReasoningEffort,
	}
	// Large 4 always reasons: it rejects "none", so low is its lightest level.
	// Mistral recommends high.
	large4Thinking := domain.ThinkingCapability{
		Supported:        true,
		EnabledByDefault: true,
		CanDisable:       false,
		SupportedEfforts: []string{"low", "medium", "high"},
		DefaultEffort:    defaultReasoningEffort,
	}
	// Mistral 5 (a public preview since December 2026) always reasons too, at
	// low, high or max: the API rejects every other level, "none" included,
	// naming those three (Mistral's docs don't list them yet). Devpad sends
	// high unless asked otherwise.
	mistral5Thinking := domain.ThinkingCapability{
		Supported:        true,
		EnabledByDefault: true,
		CanDisable:       false,
		SupportedEfforts: []string{"low", "high", "max"},
		DefaultEffort:    defaultReasoningEffort,
	}

	// Prices are USD per million tokens from
	// https://docs.mistral.ai/inference/pricing (December 2026); cached prompt
	// tokens cost about a tenth of the input price.
	return []domain.Model{
		{
			ID: "mistral-small-latest", Name: "Mistral Small 4", ProviderID: providerID, Thinking: adjustableThinking, Vision: true,
			Pricing: &domain.Pricing{TokenPrices: domain.TokenPrices{Input: 0.15, Output: 0.60, CacheRead: 0.015}},
		},
		{
			ID: "mistral-medium-3-5", Name: "Mistral Medium 3.5", ProviderID: providerID, Thinking: adjustableThinking, Vision: true,
			Pricing: &domain.Pricing{TokenPrices: domain.TokenPrices{Input: 1.50, Output: 7.50, CacheRead: 0.15}},
		},
		{
			ID: "mistral-large-4-0", Name: "Mistral Large 4", ProviderID: providerID, Thinking: large4Thinking, Vision: true,
			Pricing: &domain.Pricing{TokenPrices: domain.TokenPrices{Input: 0.70, Output: 2.10, CacheRead: 0.07}},
		},
		{
			ID: "mistral-5-nano", Name: "Mistral 5 Nano", ProviderID: providerID, Thinking: mistral5Thinking, Vision: true,
			Pricing: &domain.Pricing{TokenPrices: domain.TokenPrices{Input: 0.105, Output: 0.30, CacheRead: 0.0125}},
		},
		{
			ID: "mistral-5-flash", Name: "Mistral 5 Flash", ProviderID: providerID, Thinking: mistral5Thinking, Vision: true,
			Pricing: &domain.Pricing{TokenPrices: domain.TokenPrices{Input: 0.21, Output: 0.60, CacheRead: 0.025}},
		},
	}
}

func (a *Adapter) Stream(ctx context.Context, creds aiprovider.Credentials, req aiprovider.StreamRequest) (<-chan domain.ProviderEvent, error) {
	model, _ := domain.ModelByID(a.Models(), req.Model)
	body := buildChatRequest(req, model)

	return shared.StartStream(ctx, shared.StreamRequest{
		Client:  a.client,
		URL:     a.baseURL + "/chat/completions",
		Headers: shared.BearerAuth(creds.APIKey),
		Label:   providerID,
		Payload: body,
		Decode:  shared.ChatStreamDecoder(providerName),
	})
}

func buildChatRequest(req aiprovider.StreamRequest, model domain.Model) map[string]any {
	messages := make([]map[string]any, 0, len(req.Turns))
	// Images tools returned go in a user message after the run of tool
	// messages, which must directly follow the assistant's tool calls.
	var toolImages []domain.ToolResultPart
	flushToolImages := func() {
		if content, ok := shared.ToolImagesContent(toolImages, shared.ImageURLString); ok {
			messages = append(messages, map[string]any{"role": "user", "content": content})
		}
		toolImages = nil
	}
	for _, turn := range req.Turns {
		if turn.Role == domain.RoleUser {
			toolResults := turn.ToolResults()
			if len(toolResults) > 0 {
				toolImages = append(toolImages, toolResults...)
				for _, result := range toolResults {
					messages = append(messages, map[string]any{
						"role":         "tool",
						"tool_call_id": result.ToolCallID,
						"content":      result.Content,
					})
				}
				if text := turn.Text(); text != "" {
					messages = append(messages, map[string]any{"role": "user", "content": text})
				}
				continue
			}
		}
		flushToolImages()
		message := map[string]any{
			"role":    string(turn.Role),
			"content": shared.ChatContent(turn.Text(), turn.Images(), shared.ImageURLString),
		}
		if toolCalls := turn.ToolCalls(); len(toolCalls) > 0 {
			message["tool_calls"] = toolCalls
		}
		messages = append(messages, message)
	}
	flushToolImages()

	body := map[string]any{
		"model":    req.Model,
		"messages": messages,
		"stream":   true,
	}
	if len(req.Tools) > 0 {
		body["tools"] = req.Tools
	}
	if effort := reasoningEffort(req, model); effort != "" {
		body["reasoning_effort"] = effort
	}

	return body
}

func reasoningEffort(req aiprovider.StreamRequest, model domain.Model) string {
	if !model.Thinking.Supported {
		return ""
	}

	enabled := domain.ThinkingEnabledForRequest(model, domain.ChatRequest{
		Model:    req.Model,
		Turns:    req.Turns,
		Thinking: req.Thinking,
	})
	if !enabled {
		if req.Thinking != nil && req.Thinking.Enabled != nil && !*req.Thinking.Enabled && model.Thinking.CanDisable {
			return disabledReasoningEffort
		}
		return ""
	}

	if req.Thinking != nil {
		if effort := strings.TrimSpace(req.Thinking.Effort); effort != "" {
			return effort
		}
	}
	if model.Thinking.DefaultEffort != "" {
		return model.Thinking.DefaultEffort
	}

	return defaultReasoningEffort
}
