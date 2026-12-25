// Package convoruntime is the transport-independent core of the Sneat
// conversational runtime. It receives conversation requests, invokes the
// LLM with the typed action specification in scope, validates the returned
// actions and executes them through application facades — safe actions
// immediately, destructive ones after explicit user confirmation.
//
// It contains no business logic and must not import botsfw or DALgo.
package convoruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
	"github.com/sneat-co/sneat-go-core/facade"
	"github.com/strongo/random"
)

// ClarifyActionID is the pseudo-action every scope always includes: the LLM
// uses it to ask a clarifying question instead of guessing.
const ClarifyActionID = "clarify"

// ClarificationError is returned by resolve/execute functions when user
// input is needed before the action can proceed (ambiguous or unknown
// entity references, missing details).
type ClarificationError struct {
	Question string
}

func (e ClarificationError) Error() string {
	return "clarification needed: " + e.Question
}

// Runtime interprets user messages into typed actions and executes them.
type Runtime struct {
	llm      convollm.Client
	registry *Registry

	// Now supplies the current time for the system prompt (so the LLM can
	// resolve relative dates like "tomorrow") — override in tests.
	Now func() time.Time
}

// New creates a Runtime. Catalog order defines prompt order. Catalog identity
// and handler-binding completeness are checked here, so a mis-composed host
// fails at construction rather than on the first message that reaches the
// offending action.
func New(llm convollm.Client, catalogs ...Catalog) (*Runtime, error) {
	registry, err := NewRegistry(catalogs...)
	if err != nil {
		return nil, err
	}
	return NewWithRegistry(llm, registry)
}

// NewWithRegistry creates a Runtime over an already-composed registry.
func NewWithRegistry(llm convollm.Client, registry *Registry) (*Runtime, error) {
	if llm == nil {
		return nil, errors.New("llm client is required")
	}
	if registry == nil {
		return nil, errors.New("catalog registry is required")
	}
	return &Runtime{llm: llm, registry: registry, Now: time.Now}, nil
}

// Registry returns the runtime's catalog registry, so a host can ask what is
// registered and what each catalog is listening for.
func (r *Runtime) Registry() *Registry { return r.registry }

// Catalogs returns the catalogs selected by scope (all when scope is empty),
// preserving registration order.
func (r *Runtime) Catalogs(scope []string) []Catalog {
	return r.registry.Catalogs(scope)
}

// ActionDefs returns the action definitions in scope plus the clarify action.
func (r *Runtime) ActionDefs(scope []string) []convospec.ActionDef {
	defs := []convospec.ActionDef{clarifyDef}
	for _, c := range r.Catalogs(scope) {
		for _, a := range c.Actions {
			defs = append(defs, a.Def)
		}
	}
	return defs
}

var clarifyDef = convospec.ActionDef{
	ID:      ClarifyActionID,
	Summary: "Ask the user a clarifying question",
	Description: "Use this when the request is ambiguous, refers to unknown entities, " +
		"or is missing required information. Never guess.",
	Args: []convospec.ArgDef{{
		Name: "question", Type: convospec.ArgTypeString, Required: true,
		Description: "The question to ask the user",
	}},
}

// HandleText processes one user message end to end.
func (r *Runtime) HandleText(ctx context.Context, request convomodel.Request) (response convomodel.Response, err error) {
	if err = request.Validate(); err != nil {
		return response, err
	}
	// Narrow the offered actions by declared triggers before the single LLM
	// call. Fails open, so this can only reduce tokens, never reachability.
	scope := r.EffectiveScope(request.Scope, request.Text)
	llmResponse, err := r.llm.Complete(ctx, convollm.Request{
		System:   r.systemPrompt(scope, request.TimeZone),
		Messages: []convollm.Message{{Role: convollm.RoleUser, Text: request.Text}},
		Actions:  r.ActionDefs(scope),
	})
	if err != nil {
		return response, fmt.Errorf("LLM call failed: %w", err)
	}
	// The narrowed scope is also what validates the model's choice, so the set
	// offered and the set accepted cannot drift apart.
	return r.process(ctx, request, scope, llmResponse)
}

func (r *Runtime) process(ctx context.Context, request convomodel.Request, scope []string, llmResponse convollm.Response) (response convomodel.Response, err error) {
	if len(llmResponse.Calls) == 0 {
		response.ReplyText = llmResponse.Text
		if response.ReplyText == "" {
			response.Clarification = &convomodel.Clarification{Question: "Sorry, I did not understand that. Could you rephrase?"}
			response.ReplyText = response.Clarification.Question
		}
		return response, nil
	}
	userCtx := facade.NewContextWithUserID(ctx, request.UserID)
	var summaries []string
	for i, toolCall := range llmResponse.Calls {
		if toolCall.ActionID == ClarifyActionID {
			question, _ := toolCall.Args["question"].(string)
			if question == "" {
				question = "Could you tell me more?"
			}
			response.Clarification = &convomodel.Clarification{Question: question}
			summaries = append(summaries, question)
			break // a clarification ends the turn
		}
		action, ok := r.boundAction(scope, toolCall.ActionID)
		if !ok {
			return response, fmt.Errorf("model requested unknown or out-of-scope action %q", toolCall.ActionID)
		}
		args, err := action.Def.ValidateArgs(toolCall.Args)
		if err != nil {
			return response, err
		}
		describe := action.Def.Summary
		if action.NeutralResolve != nil {
			var clarification ClarificationError
			if args, describe, err = action.NeutralResolve(userCtx, request.UserID, string(request.SpaceID), args); errors.As(err, &clarification) {
				response.Clarification = &convomodel.Clarification{Question: clarification.Question}
				response.ReplyText = clarification.Question
				return response, nil
			} else if err != nil {
				return response, err
			}
		} else if action.Resolve != nil {
			var clarification ClarificationError
			if args, describe, err = action.Resolve(userCtx, request.SpaceID, args); errors.As(err, &clarification) {
				response.Clarification = &convomodel.Clarification{Question: clarification.Question}
				summaries = append(summaries, clarification.Question)
				break
			} else if err != nil {
				return response, err
			}
		}
		if action.Def.Confirm {
			response.Pending = &convomodel.PendingAction{
				ID:     random.ID(8),
				Call:   convomodel.ActionCall{ActionID: action.Def.ID, Args: args},
				Prompt: describe,
			}
			if dropped := len(llmResponse.Calls) - i - 1; dropped > 0 {
				summaries = append(summaries, fmt.Sprintf("(%d further action(s) skipped until you confirm)", dropped))
			}
			break // one pending confirmation at a time
		}
		result, err := r.execute(userCtx, request, action, args)
		if err != nil {
			var clarification ClarificationError
			if errors.As(err, &clarification) {
				response.Clarification = &convomodel.Clarification{Question: clarification.Question}
				summaries = append(summaries, clarification.Question)
				break
			}
			return response, err
		}
		response.Executed = append(response.Executed, result)
		summaries = append(summaries, result.Summary)
	}
	response.ReplyText = strings.Join(summaries, "\n")
	return response, nil
}

// ResolvePending executes or discards a previously staged action.
func (r *Runtime) ResolvePending(ctx context.Context, request convomodel.Request, pending convomodel.PendingAction, approved bool) (response convomodel.Response, err error) {
	if !approved {
		response.ReplyText = "OK, canceled."
		return response, nil
	}
	action, ok := r.boundAction(request.Scope, pending.Call.ActionID)
	if !ok {
		return response, fmt.Errorf("unknown or out-of-scope pending action %q", pending.Call.ActionID)
	}
	// Re-validate to normalize argument types after the pending action was
	// serialized by the transport (JSON turns int into float64, []string
	// into []any).
	args, err := action.Def.ValidateArgs(pending.Call.Args)
	if err != nil {
		return response, err
	}
	userCtx := facade.NewContextWithUserID(ctx, request.UserID)
	result, err := r.execute(userCtx, request, action, args)
	if err != nil {
		var clarification ClarificationError
		if errors.As(err, &clarification) {
			response.Clarification = &convomodel.Clarification{Question: clarification.Question}
			response.ReplyText = clarification.Question
			return response, nil
		}
		return response, err
	}
	response.Executed = append(response.Executed, result)
	response.ReplyText = result.Summary
	return response, nil
}

func (r *Runtime) execute(userCtx facade.ContextWithUser, request convomodel.Request, action BoundAction, args map[string]any) (convomodel.ActionResult, error) {
	var result convomodel.ActionResult
	var err error
	if action.NeutralExecute != nil {
		result, err = action.NeutralExecute(userCtx, request.UserID, string(request.SpaceID), args)
	} else {
		result, err = action.Execute(userCtx, request.SpaceID, args)
	}
	if err != nil {
		return result, fmt.Errorf("action %s failed: %w", action.Def.ID, err)
	}
	if result.ActionID == "" {
		result.ActionID = action.Def.ID
	}
	return result, nil
}

func (r *Runtime) boundAction(scope []string, actionID string) (BoundAction, bool) {
	for _, c := range r.Catalogs(scope) {
		for _, a := range c.Actions {
			if a.Def.ID == actionID {
				return a, true
			}
		}
	}
	return BoundAction{}, false
}
