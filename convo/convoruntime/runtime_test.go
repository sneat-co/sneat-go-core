package convoruntime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

type fakeLLM struct {
	response convollm.Response
	err      error
	lastReq  convollm.Request
}

func (f *fakeLLM) Complete(_ context.Context, request convollm.Request) (convollm.Response, error) {
	f.lastReq = request
	return f.response, f.err
}

func testCatalog(executed *[]string) Catalog {
	return Catalog{
		ID:    "test",
		Title: "Test catalog",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{
					ID: "test.safe",
					Args: []convospec.ArgDef{
						{Name: "value", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, args map[string]any) (convomodel.ActionResult, error) {
					*executed = append(*executed, "safe:"+args["value"].(string))
					return convomodel.ActionResult{Summary: "did " + args["value"].(string)}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID:      "test.destructive",
					Confirm: true,
					Args: []convospec.ArgDef{
						{Name: "target", Type: convospec.ArgTypeString, Required: true},
						// Resolution outputs must be declared too: ResolvePending
						// re-validates args after the transport's JSON round-trip.
						{Name: "targetID", Type: convospec.ArgTypeString},
					},
				},
				Resolve: func(_ facade.ContextWithUser, _ coretypes.SpaceID, args map[string]any) (map[string]any, string, error) {
					resolved := map[string]any{"target": args["target"], "targetID": "id-1"}
					return resolved, "Destroy " + args["target"].(string) + "?", nil
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, args map[string]any) (convomodel.ActionResult, error) {
					*executed = append(*executed, "destroyed:"+args["targetID"].(string))
					return convomodel.ActionResult{Summary: "destroyed " + args["target"].(string)}, nil
				},
			},
			{
				Def: convospec.ActionDef{ID: "test.ambiguous"},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, ClarificationError{Question: "Which one?"}
				},
			},
		},
	}
}

func request() convomodel.Request {
	return convomodel.Request{UserID: "user1", SpaceID: "space1", Text: "whatever"}
}

func TestHandleText_executesSafeActions(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: "test.safe", Args: map[string]any{"value": "a"}},
		{ActionID: "test.safe", Args: map[string]any{"value": "b"}},
	}}}
	runtime, err := New(llm, testCatalog(&executed))
	if err != nil {
		t.Fatal(err)
	}
	response, err := runtime.HandleText(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if len(executed) != 2 || executed[0] != "safe:a" || executed[1] != "safe:b" {
		t.Errorf("executed: %#v", executed)
	}
	if len(response.Executed) != 2 {
		t.Errorf("response.Executed: %#v", response.Executed)
	}
	if !strings.Contains(response.ReplyText, "did a") || !strings.Contains(response.ReplyText, "did b") {
		t.Errorf("reply: %q", response.ReplyText)
	}
}

func TestHandleText_stagesConfirmRequiredAction(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: "test.destructive", Args: map[string]any{"target": "thing"}},
	}}}
	runtime, _ := New(llm, testCatalog(&executed))
	response, err := runtime.HandleText(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if len(executed) != 0 {
		t.Errorf("nothing should execute before confirmation, got %#v", executed)
	}
	if response.Pending == nil {
		t.Fatal("expected pending action")
	}
	if response.Pending.Prompt != "Destroy thing?" {
		t.Errorf("prompt: %q", response.Pending.Prompt)
	}
	if response.Pending.Call.Args["targetID"] != "id-1" {
		t.Errorf("resolved args not staged: %#v", response.Pending.Call.Args)
	}

	t.Run("approved executes with resolved args", func(t *testing.T) {
		resolution, err := runtime.ResolvePending(context.Background(), request(), *response.Pending, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(executed) != 1 || executed[0] != "destroyed:id-1" {
			t.Errorf("executed: %#v", executed)
		}
		if resolution.ReplyText != "destroyed thing" {
			t.Errorf("reply: %q", resolution.ReplyText)
		}
	})

	t.Run("declined does not execute", func(t *testing.T) {
		before := len(executed)
		resolution, err := runtime.ResolvePending(context.Background(), request(), *response.Pending, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(executed) != before {
			t.Error("declined action executed")
		}
		if resolution.ReplyText == "" {
			t.Error("expected a cancel reply")
		}
	})
}

func TestHandleText_clarifyCall(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: ClarifyActionID, Args: map[string]any{"question": "What exactly?"}},
	}}}
	runtime, _ := New(llm, testCatalog(&executed))
	response, err := runtime.HandleText(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if response.Clarification == nil || response.Clarification.Question != "What exactly?" {
		t.Errorf("clarification: %#v", response.Clarification)
	}
}

func TestHandleText_clarificationErrorFromExecute(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: "test.ambiguous"},
	}}}
	runtime, _ := New(llm, testCatalog(&executed))
	response, err := runtime.HandleText(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if response.Clarification == nil || response.Clarification.Question != "Which one?" {
		t.Errorf("clarification: %#v", response.Clarification)
	}
}

func TestHandleText_rejectsOutOfScopeAction(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: "test.safe", Args: map[string]any{"value": "a"}},
	}}}
	runtime, _ := New(llm, testCatalog(&executed))
	req := request()
	req.Scope = []string{"other"}
	if _, err := runtime.HandleText(context.Background(), req); err == nil {
		t.Fatal("expected error for out-of-scope action")
	}
	if len(executed) != 0 {
		t.Errorf("executed: %#v", executed)
	}
}

func TestHandleText_invalidArgsRejected(t *testing.T) {
	var executed []string
	llm := &fakeLLM{response: convollm.Response{Calls: []convollm.ToolCall{
		{ActionID: "test.safe", Args: map[string]any{"bogus": "a"}},
	}}}
	runtime, _ := New(llm, testCatalog(&executed))
	if _, err := runtime.HandleText(context.Background(), request()); !errors.Is(err, convospec.ErrInvalidArgs) {
		t.Fatalf("want ErrInvalidArgs, got %v", err)
	}
}

func TestHandleText_scopeSelectsCatalogActions(t *testing.T) {
	var executed []string
	llm := &fakeLLM{}
	runtime, _ := New(llm, testCatalog(&executed))
	defs := runtime.ActionDefs([]string{"test"})
	if len(defs) != 4 { // clarify + 3 actions
		t.Errorf("defs: %d", len(defs))
	}
	if defs[0].ID != ClarifyActionID {
		t.Errorf("first def should be clarify, got %s", defs[0].ID)
	}
	if len(runtime.ActionDefs([]string{"nope"})) != 1 {
		t.Error("out-of-scope should only have clarify")
	}
}

func TestSystemPromptIncludesHints(t *testing.T) {
	var executed []string
	catalog := testCatalog(&executed)
	catalog.PromptHints = []string{"HINT-MARKER"}
	runtime, _ := New(&fakeLLM{}, catalog)
	if prompt := runtime.SystemPrompt(nil); !strings.Contains(prompt, "HINT-MARKER") {
		t.Errorf("prompt missing hint: %q", prompt)
	}
}
