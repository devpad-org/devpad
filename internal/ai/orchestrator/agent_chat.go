package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/devpad-org/devpad/internal/ai/approval"
	"github.com/devpad-org/devpad/internal/ai/domain"
	"github.com/devpad-org/devpad/internal/ai/question"
	aitools "github.com/devpad-org/devpad/internal/ai/tools"
)

// defaultMaxToolIterations bounds the model requests one run makes. A run's
// budget is what normally stops it; this catches runs a budget cannot, such
// as those on models without known prices.
const defaultMaxToolIterations = 500

// maxConcurrentToolCalls bounds the read-only calls of one response that
// run at the same time.
const maxConcurrentToolCalls = 4

type agentChatOrchestrator struct {
	service           ChatService
	toolCatalog       ToolCatalog
	toolExecutor      ToolExecutor
	approvals         approval.Broker
	questions         question.Broker
	maxToolIterations int
}

// NewAgentChatOrchestrator creates the phase-2 agent orchestrator.
func NewAgentChatOrchestrator(service ChatService, toolCatalog ToolCatalog, toolExecutor ToolExecutor, approvals approval.Broker, questions question.Broker) AgentChatOrchestrator {
	return &agentChatOrchestrator{
		service:           service,
		toolCatalog:       toolCatalog,
		toolExecutor:      toolExecutor,
		approvals:         approvals,
		questions:         questions,
		maxToolIterations: defaultMaxToolIterations,
	}
}

func (o *agentChatOrchestrator) Stream(ctx context.Context, req AgentChatRequest) (<-chan domain.ClientEvent, error) {
	model, err := o.service.FindModel(req.Model)
	if err != nil {
		return nil, err
	}

	if err := domain.ValidateThinkingRequest(model, domain.ChatRequest{
		Model:    req.Model,
		Turns:    req.Turns,
		Thinking: req.Thinking,
	}); err != nil {
		return nil, err
	}

	// A run that cannot tell what its workspace is fails before it starts:
	// a review agent without its review tools would only spend its budget.
	var scope aitools.Scope
	scoped, isScoped := o.toolCatalog.(WorkspaceToolCatalog)
	if isScoped {
		if scope, err = scoped.Scope(ctx, req.UserID, req.WorkspaceID); err != nil {
			return nil, fmt.Errorf("resolving the run's scope: %w", err)
		}
	}

	out := make(chan domain.ClientEvent)
	go o.run(ctx, req, model, scope, out)

	return out, nil
}

func (o *agentChatOrchestrator) run(ctx context.Context, req AgentChatRequest, model domain.Model, scope aitools.Scope, out chan<- domain.ClientEvent) {
	defer close(out)
	meter := usageMeter{model: model, budget: req.Budget, record: req.RecordUsage}
	// open is the provider stream being read, which a run that stops part-way
	// leaves to be drained of its usage.
	var open <-chan domain.ProviderEvent
	defer func() { meter.drain(open) }()

	systemPrompt := o.toolCatalog.SystemPrompt()
	toolDefinitions := o.toolCatalog.Definitions()
	if scoped, ok := o.toolCatalog.(WorkspaceToolCatalog); ok {
		var section string
		toolDefinitions, section = scoped.For(ctx, scope)
		if section = strings.TrimSpace(section); section != "" {
			systemPrompt = systemPrompt + "\n\n" + section
		}
	}
	if strings.TrimSpace(req.AgentPrompt) != "" {
		systemPrompt = systemPrompt + "\n\nSelected agent instructions:\n" + strings.TrimSpace(req.AgentPrompt)
	}
	turns := make([]domain.Turn, 0, len(req.Turns)+1)
	turns = append(turns, domain.Turn{
		Role: domain.RoleSystem,
		Parts: []domain.Part{{
			Kind: domain.PartText,
			Text: systemPrompt,
		}},
	})
	turns = append(turns, req.Turns...)
	// reminded is set when the model was last told that ending its turn
	// stops its sub-agents: if it ends its turn again straight away, it
	// means to.
	reminded := false
	// nudged is set when the model's last response was empty and it was told
	// so: a second empty response in a row stops the run.
	nudged := false
	for i := 0; ; i++ {
		if ctx.Err() != nil {
			return
		}
		// Both limits are checked between requests, after the last one's tool
		// calls ran, so the transcript stays one a later run can continue.
		if req.Budget.Exhausted() {
			emitStop(ctx, out, req.Budget.ExhaustedMessage())
			return
		}
		if i == o.maxToolIterations {
			emitStop(ctx, out, fmt.Sprintf("the agent made %d model requests, the most one run may make", o.maxToolIterations))
			return
		}

		chatReq := domain.ChatRequest{
			UserID:   req.UserID,
			Model:    req.Model,
			Turns:    turns,
			Thinking: req.Thinking,
			Tools:    toolDefinitions,
		}
		if !emitEvent(ctx, out, domain.ClientEvent{ContextSize: contextSizeForRequest(model, chatReq)}) {
			return
		}

		stream, err := o.service.ChatStream(ctx, chatReq)
		if err != nil {
			if !emitEvent(ctx, out, domain.ClientEvent{ErrorMessage: err.Error()}) {
				return
			}
			emitEvent(ctx, out, domain.ClientEvent{Done: true})
			return
		}

		open = stream

		var toolCalls []domain.ToolCall
		var reasoningAccum strings.Builder
		var thinkingState json.RawMessage
		var contentAccum strings.Builder
		var outputTokens int64

		streamDone := false
		for !streamDone {
			select {
			case event, ok := <-stream:
				if !ok {
					open = nil
					streamDone = true
					continue
				}
				if event.Err != nil {
					if !emitEvent(ctx, out, domain.ClientEvent{ErrorMessage: event.Err.Error()}) {
						return
					}
					emitEvent(ctx, out, domain.ClientEvent{Done: true})
					return
				}
				if event.Usage != nil {
					outputTokens += event.Usage.OutputTokens
					if !emitEvent(ctx, out, domain.ClientEvent{Usage: meter.meter(*event.Usage)}) {
						return
					}
				}
				if event.ReasoningDelta != "" || len(event.ReasoningState) > 0 {
					if !emitEvent(ctx, out, domain.ClientEvent{
						ReasoningDelta: event.ReasoningDelta,
						ReasoningState: domain.CloneRawMessage(event.ReasoningState),
					}) {
						return
					}
				}
				if event.ReasoningDelta != "" {
					reasoningAccum.WriteString(event.ReasoningDelta)
				}
				if len(event.ReasoningState) > 0 {
					thinkingState = domain.CloneRawMessage(event.ReasoningState)
				}
				if event.TextDelta != "" {
					if !emitEvent(ctx, out, domain.ClientEvent{TextDelta: event.TextDelta}) {
						return
					}
					contentAccum.WriteString(event.TextDelta)
				}
				if len(event.ToolCalls) > 0 {
					toolCalls = append([]domain.ToolCall(nil), event.ToolCalls...)
					// A call to a tool without parameters can stream no
					// arguments at all, as Anthropic's do; it means none.
					for i := range toolCalls {
						if strings.TrimSpace(toolCalls[i].Function.Arguments) == "" {
							toolCalls[i].Function.Arguments = "{}"
						}
					}
				}
			case <-ctx.Done():
				return
			}
		}

		if len(toolCalls) == 0 && strings.TrimSpace(contentAccum.String()) == "" {
			// A response with neither words nor a tool call answers nothing,
			// and ending the run as done would pass unfinished work off as
			// finished. The model is told once, as a call it meant to make
			// may have been lost; a second empty response in a row fails the
			// run. The empty response itself is left out of what the model is
			// sent next, as providers refuse an assistant message with
			// nothing to say, and so the transcript leaves it out too.
			outcome := "told it so"
			if nudged {
				outcome = "the second in a row, so the run stops"
			}
			log.Printf("agent run %d: %s ended a response with no text and no tool call, after %d output tokens and %d characters of reasoning (%s)",
				req.CurrentRunID, model.ID, outputTokens, reasoningAccum.Len(), outcome)
			if nudged {
				emitStop(ctx, out, emptyResponseMessage(model))
				return
			}
			turns = append(turns, domain.NewNoticeTurn(emptyResponseNotice))
			if !emitEvent(ctx, out, domain.ClientEvent{Notice: emptyResponseNotice}) {
				return
			}
			nudged = true
			continue
		}
		nudged = false

		assistantTurn := domain.Turn{Role: domain.RoleAssistant}
		if reasoningAccum.Len() > 0 || len(thinkingState) > 0 {
			assistantTurn.Parts = append(assistantTurn.Parts, domain.Part{
				Kind: domain.PartThinking,
				Thinking: &domain.ThinkingPart{
					Text:  reasoningAccum.String(),
					State: domain.CloneRawMessage(thinkingState),
				},
			})
		}
		if contentAccum.Len() > 0 {
			assistantTurn.Parts = append(assistantTurn.Parts, domain.Part{Kind: domain.PartText, Text: contentAccum.String()})
		}

		if len(toolCalls) == 0 {
			// The model ended its turn. Sub-agents still running would be
			// stopped by the run's end, so it is told once, and goes on; if
			// it ends its turn again straight away, it means to stop them.
			running := req.runningSubAgents()
			if len(running) == 0 || reminded {
				break
			}
			notice := subAgentsRunningNotice(running)
			turns = append(turns, assistantTurn, domain.NewNoticeTurn(notice))
			if !emitEvent(ctx, out, domain.ClientEvent{Notice: notice}) {
				return
			}
			reminded = true
			continue
		}
		reminded = false

		for _, toolCall := range toolCalls {
			toolCall := toolCall
			assistantTurn.Parts = append(assistantTurn.Parts, domain.Part{Kind: domain.PartToolCall, ToolCall: &toolCall})
		}
		turns = append(turns, assistantTurn)

		if !emitEvent(ctx, out, domain.ClientEvent{ToolCalls: append([]domain.ToolCall(nil), toolCalls...)}) {
			return
		}

		for i := 0; i < len(toolCalls); {
			// Calls next to each other that only read run together.
			j := i + 1
			for aitools.RunsConcurrently(toolCalls[i].Function.Name) && j < len(toolCalls) && aitools.RunsConcurrently(toolCalls[j].Function.Name) {
				j++
			}
			if j-i > 1 {
				if !o.handleConcurrentToolCalls(ctx, req, model, toolCalls[i:j], &turns, out) {
					return
				}
			} else if !o.handleToolCall(ctx, req, model, toolCalls[i], &turns, out) {
				return
			}
			i = j
		}
	}

	emitEvent(ctx, out, domain.ClientEvent{Done: true})
}

func (o *agentChatOrchestrator) handleToolCall(ctx context.Context, req AgentChatRequest, model domain.Model, toolCall domain.ToolCall, turns *[]domain.Turn, out chan<- domain.ClientEvent) bool {
	if toolCall.Function.Name == "update_plan" {
		var planArgs struct {
			Steps []domain.PlanStep `json:"steps"`
		}
		if err := json.Unmarshal([]byte(toolCall.Function.Arguments), &planArgs); err == nil && len(planArgs.Steps) > 0 {
			if !emitEvent(ctx, out, domain.ClientEvent{Plan: planArgs.Steps}) {
				return false
			}
		}
	}

	if toolCall.Function.Name == "ask_user" {
		return o.handleUserQuestion(ctx, req, toolCall, turns, out)
	}

	execReq := executionRequest(req, model, toolCall)
	gate, needed, err := o.approvalFor(ctx, execReq)
	if err != nil {
		// Without knowing whether the call needs approval it must not run.
		return o.emitToolResult(ctx, domain.ToolResultPart{
			ToolCallID: toolCall.ID,
			Name:       toolCall.Function.Name,
			Content:    "Error: could not check whether this action needs the user's approval, so it did not run. Try again later.",
			IsError:    true,
		}, turns, out)
	}
	if needed {
		result, approved, ok := o.awaitApproval(ctx, req.UserID, gate, out)
		if !ok {
			return false
		}
		if !approved {
			return o.emitToolResult(ctx, domain.ToolResultPart{
				ToolCallID: toolCall.ID,
				Name:       toolCall.Function.Name,
				Content:    result,
				IsError:    true,
			}, turns, out)
		}
		execReq.Approved = true
	}

	result := o.toolExecutor.ExecuteTool(ctx, execReq)
	if ctx.Err() != nil {
		return false
	}
	result.ToolCallID = toolCall.ID
	if result.Name == "" {
		result.Name = toolCall.Function.Name
	}

	return o.emitToolResult(ctx, result, turns, out)
}

// handleConcurrentToolCalls runs calls that only read at the same time,
// at most maxConcurrentToolCalls at once, and adds their results in the
// order the model made the calls. Should any of them need approval, or its
// need be unknown, they run one by one instead, which asks or fails closed.
func (o *agentChatOrchestrator) handleConcurrentToolCalls(ctx context.Context, req AgentChatRequest, model domain.Model, toolCalls []domain.ToolCall, turns *[]domain.Turn, out chan<- domain.ClientEvent) bool {
	for _, toolCall := range toolCalls {
		if _, needed, err := o.approvalFor(ctx, executionRequest(req, model, toolCall)); err != nil || needed {
			for _, toolCall := range toolCalls {
				if !o.handleToolCall(ctx, req, model, toolCall, turns, out) {
					return false
				}
			}
			return true
		}
	}

	results := make([]domain.ToolResultPart, len(toolCalls))
	slots := make(chan struct{}, maxConcurrentToolCalls)
	var wg sync.WaitGroup
	for i, toolCall := range toolCalls {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			results[i] = o.toolExecutor.ExecuteTool(ctx, executionRequest(req, model, toolCall))
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return false
	}
	for i, result := range results {
		result.ToolCallID = toolCalls[i].ID
		if result.Name == "" {
			result.Name = toolCalls[i].Function.Name
		}
		if !o.emitToolResult(ctx, result, turns, out) {
			return false
		}
	}
	return true
}

// executionRequest is the executor's request for one of a run's tool calls.
func executionRequest(req AgentChatRequest, model domain.Model, toolCall domain.ToolCall) aitools.ExecutionRequest {
	return aitools.ExecutionRequest{
		UserID:         req.UserID,
		WorkspaceID:    req.WorkspaceID,
		CurrentRunID:   req.CurrentRunID,
		ConversationID: req.ConversationID,
		Model:          req.Model,
		Vision:         model.Vision,
		Thinking:       req.Thinking,
		ToolName:       toolCall.Function.Name,
		Arguments:      json.RawMessage(toolCall.Function.Arguments),
	}
}

func (o *agentChatOrchestrator) handleUserQuestion(ctx context.Context, req AgentChatRequest, toolCall domain.ToolCall, turns *[]domain.Turn, out chan<- domain.ClientEvent) bool {
	if o.questions == nil {
		return o.emitToolResult(ctx, domain.ToolResultPart{
			ToolCallID: toolCall.ID,
			Name:       toolCall.Function.Name,
			Content:    "User question failed: question broker is not configured.",
			IsError:    true,
		}, turns, out)
	}

	questionRequest, err := parseUserQuestionArgs(toolCall.Function.Arguments)
	if err != nil {
		return o.emitToolResult(ctx, domain.ToolResultPart{
			ToolCallID: toolCall.ID,
			Name:       toolCall.Function.Name,
			Content:    fmt.Sprintf("User question failed: %v", err),
			IsError:    true,
		}, turns, out)
	}

	opened, err := o.questions.Open(ctx, req.UserID, questionRequest)
	if err != nil {
		return o.emitToolResult(ctx, domain.ToolResultPart{
			ToolCallID: toolCall.ID,
			Name:       toolCall.Function.Name,
			Content:    fmt.Sprintf("User question failed: %v", err),
			IsError:    true,
		}, turns, out)
	}

	if !emitEvent(ctx, out, domain.ClientEvent{Question: &opened}) {
		return false
	}

	// Like approvals, wait until the user answers or the run is cancelled.
	answers, err := o.questions.Await(ctx, opened.ID)
	if err == nil {
		result := domain.UserQuestionResult{ID: opened.ID, Status: "answered", Answers: answers}
		if !emitQuestionResult(ctx, out, result) {
			return false
		}
		content, marshalErr := json.Marshal(result)
		if marshalErr != nil {
			return o.emitToolResult(ctx, domain.ToolResultPart{
				ToolCallID: toolCall.ID,
				Name:       toolCall.Function.Name,
				Content:    fmt.Sprintf("User question failed: %v", marshalErr),
				IsError:    true,
			}, turns, out)
		}
		return o.emitToolResult(ctx, domain.ToolResultPart{
			ToolCallID: toolCall.ID,
			Name:       toolCall.Function.Name,
			Content:    string(content),
		}, turns, out)
	}

	status := "failed"
	message := "User question failed."
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		status = "expired"
		message = "User question was cancelled before the user answered."
	default:
		message = fmt.Sprintf("User question failed: %v", err)
	}
	if !emitQuestionResult(ctx, out, domain.UserQuestionResult{ID: opened.ID, Status: status}) {
		return false
	}
	return o.emitToolResult(ctx, domain.ToolResultPart{
		ToolCallID: toolCall.ID,
		Name:       toolCall.Function.Name,
		Content:    message,
		IsError:    true,
	}, turns, out)
}

func (o *agentChatOrchestrator) emitToolResult(ctx context.Context, result domain.ToolResultPart, turns *[]domain.Turn, out chan<- domain.ClientEvent) bool {
	eventResult := result
	if !emitEvent(ctx, out, domain.ClientEvent{ToolResult: &eventResult}) {
		return false
	}
	turnResult := result

	*turns = append(*turns, domain.Turn{
		Role: domain.RoleUser,
		Parts: []domain.Part{{
			Kind:       domain.PartToolResult,
			ToolResult: &turnResult,
		}},
	})

	return true
}

// approvalGate is a tool call waiting on the user's approval, with the
// result the agent gets if the user denies it.
type approvalGate struct {
	title   string
	command string
	details []domain.ApprovalDetail
	denied  string
}

// approvalFor reports whether a tool call must wait for the user: sudo
// commands always do, and the executor's tools may ask for it too. An error
// means it could not tell, and the call must not run.
func (o *agentChatOrchestrator) approvalFor(ctx context.Context, req aitools.ExecutionRequest) (approvalGate, bool, error) {
	if aitools.ToolCallNeedsSudoApproval(req.ToolName, string(req.Arguments)) {
		return approvalGate{
			command: aitools.CommandFromArgs(string(req.Arguments)),
			denied:  "Command denied by user. The user rejected executing this sudo command.",
		}, true, nil
	}
	if checker, ok := o.toolExecutor.(ApprovalChecker); ok {
		approval, needed, err := checker.ApprovalFor(ctx, req)
		if err != nil {
			return approvalGate{}, false, err
		}
		if needed {
			return approvalGate{
				title:   approval.Title,
				command: approval.Summary,
				details: approval.Details,
				denied:  "The user denied this action. Do not retry it unless the user asks you to.",
			}, true, nil
		}
	}
	return approvalGate{}, false, nil
}

func (o *agentChatOrchestrator) awaitApproval(ctx context.Context, userID int64, gate approvalGate, out chan<- domain.ClientEvent) (string, bool, bool) {
	request, err := o.approvals.Open(ctx, userID, gate.command)
	if err != nil {
		return "Approval failed.", false, true
	}
	request.Title = gate.title
	request.Details = gate.details

	if !emitEvent(ctx, out, domain.ClientEvent{Approval: &request}) {
		return "", false, false
	}

	// Wait as long as it takes: a timeout here just pushes the agent toward
	// workarounds. Cancelling the run cancels ctx, which ends the wait.
	approved, err := o.approvals.Await(ctx, request.ID)
	if err == nil {
		status := "denied"
		if approved {
			status = "approved"
		}
		if !emitApprovalResult(ctx, out, request, status) {
			return "", false, false
		}
		if !approved {
			return gate.denied, false, true
		}
		return "", true, true
	}

	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		if !emitApprovalResult(ctx, out, request, "expired") {
			return "", false, false
		}
		return "Approval was cancelled before the user responded.", false, true
	default:
		if !emitApprovalResult(ctx, out, request, "failed") {
			return "", false, false
		}
		return "Approval failed.", false, true
	}
}

// pricedUsage adds the cost of one request's usage when the prices of the
// model that ran it are known: the model asked for, or the one the provider
// ran the request on instead.
func pricedUsage(model domain.Model, usage domain.Usage) *domain.Usage {
	pricing := model.Pricing
	if usage.Model != "" && usage.Model != model.ID {
		pricing = nil
		if fallback, ok := model.FallbackPricing[usage.Model]; ok {
			pricing = &fallback
		}
	}
	if pricing != nil {
		cost := pricing.Cost(usage)
		usage.CostUSD = &cost
	}
	return &usage
}

// usageMeter prices each provider request's usage, spends it from the budget
// and records it. Every request is metered, whether or not anyone still reads
// the chat, since the provider billed it either way.
type usageMeter struct {
	model  domain.Model
	budget *domain.Budget
	record func(domain.Usage)
}

func (m usageMeter) meter(usage domain.Usage) *domain.Usage {
	priced := pricedUsage(m.model, usage)
	if priced.CostUSD != nil {
		m.budget.Spend(*priced.CostUSD)
	}
	if m.record != nil {
		m.record(*priced)
	}
	return priced
}

// drain meters what is left of a provider stream the chat stopped reading,
// such as the usage a provider reports as a cancelled request ends. A nil
// stream has nothing left.
func (m usageMeter) drain(stream <-chan domain.ProviderEvent) {
	if stream == nil {
		return
	}
	go func() {
		for event := range stream {
			if event.Usage != nil {
				m.meter(*event.Usage)
			}
		}
	}()
}

// emptyResponseNotice tells a model that its response had nothing in it,
// once. A tool call it meant to make may never have reached devpad, so it
// is told that nothing ran.
const emptyResponseNotice = "Your last response had no text and no tool call, so nothing ran. " +
	"If you meant to call a tool, call it again; if your work is done, say what you did. " +
	"Another empty response stops the run."

// emptyResponseMessage says why a run stopped at a second response in a row
// with nothing in it.
func emptyResponseMessage(model domain.Model) string {
	name := model.Name
	if name == "" {
		name = model.ID
	}
	return fmt.Sprintf("%s ended two responses in a row without any text or tool call, so the run stopped", name)
}

// subAgentsRunningNotice tells a model that ended its turn what that does to
// its sub-agents still running. The user reads it too.
func subAgentsRunningNotice(runIDs []int64) string {
	names := make([]string, len(runIDs))
	for i, id := range runIDs {
		names[i] = fmt.Sprintf("#%d", id)
	}
	list := names[0]
	if len(names) > 1 {
		list = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
	if len(runIDs) == 1 {
		return fmt.Sprintf("Your sub-agent %s is still running. Wait for it with wait_for_sub_agents before you end your turn: "+
			"ending your turn stops it, and its result never reaches you. If you do mean to stop it, end your turn again.", list)
	}
	return fmt.Sprintf("Your sub-agents %s are still running. Wait for them with wait_for_sub_agents before you end your turn: "+
		"ending your turn stops them, and their results never reach you. If you do mean to stop them, end your turn again.", list)
}

// emitStop ends a run that hit a limit. It fails, so whoever started it does
// not take the unfinished work for finished.
func emitStop(ctx context.Context, out chan<- domain.ClientEvent, message string) {
	if emitEvent(ctx, out, domain.ClientEvent{ErrorMessage: message}) {
		emitEvent(ctx, out, domain.ClientEvent{Done: true})
	}
}

func emitApprovalResult(ctx context.Context, out chan<- domain.ClientEvent, request domain.ApprovalRequest, status string) bool {
	return emitEvent(ctx, out, domain.ClientEvent{ApprovalResult: &domain.ApprovalResult{
		ID:      request.ID,
		Title:   request.Title,
		Command: request.Command,
		Details: request.Details,
		Status:  status,
	}})
}

func emitQuestionResult(ctx context.Context, out chan<- domain.ClientEvent, result domain.UserQuestionResult) bool {
	resultCopy := result
	return emitEvent(ctx, out, domain.ClientEvent{QuestionResult: &resultCopy})
}
