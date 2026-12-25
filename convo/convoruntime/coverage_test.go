package convoruntime

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convo/convomodel"
	"github.com/sneat-co/sneat-go-core/convospec"
	"github.com/sneat-co/sneat-go-core/coretypes"
	"github.com/sneat-co/sneat-go-core/facade"
)

func TestCatalogAndContextCoverage(t *testing.T) {
	ctx := NewContextWithUserID(context.Background(), "user-42")
	if ctx.User().GetUserID() != "user-42" {
		t.Fatalf("unexpected userID: %s", ctx.User().GetUserID())
	}

	cat := Catalog{
		ID:    "sample",
		Title: "Sample",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{ID: "sample.act"},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, nil
				},
			},
		},
	}
	spec := cat.Spec()
	if spec.ID != "sample" || len(spec.Actions) != 1 {
		t.Fatalf("unexpected spec: %+v", spec)
	}

	// Validate errors
	if err := (Catalog{}).Validate(); err == nil {
		t.Fatalf("expected error for empty catalog ID")
	}
	invalidActionCat := Catalog{
		ID:      "cat",
		Actions: []BoundAction{{Def: convospec.ActionDef{ID: ""}}},
	}
	if err := invalidActionCat.Validate(); err == nil {
		t.Fatalf("expected error for action without ID")
	}
}

func TestPromptCoverage(t *testing.T) {
	runtime, err := New(&fakeLLM{}, Catalog{ID: "c1", Title: "Cat 1"})
	if err != nil {
		t.Fatal(err)
	}

	// Timezone handling
	promptNY := runtime.systemPrompt(nil, "America/New_York")
	if promptNY == "" {
		t.Fatal("expected non-empty prompt")
	}
	promptInvalidTZ := runtime.systemPrompt(nil, "Invalid/TimeZone")
	if promptInvalidTZ == "" {
		t.Fatal("expected fallback prompt for invalid timezone")
	}

	// SpecJSON
	jsonBytes, err := runtime.SpecJSON(nil)
	if err != nil {
		t.Fatalf("SpecJSON error: %v", err)
	}
	if len(jsonBytes) == 0 {
		t.Fatal("expected non-empty spec JSON")
	}
}

func TestRegistryCoverage(t *testing.T) {
	// Register on empty Registry struct
	var reg Registry
	actCat := Catalog{
		ID:    "testcat",
		Title: "Test",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{ID: "testcat.a1"},
				NeutralExecute: func(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, nil
				},
			},
		},
	}
	if err := reg.Register(actCat); err != nil {
		t.Fatalf("Register on empty Registry: %v", err)
	}

	// Nil receiver methods
	var nilReg *Registry
	if nilReg.Catalogs(nil) != nil {
		t.Fatal("expected nil from nilReg.Catalogs")
	}
	if nilReg.IDs() != nil {
		t.Fatal("expected nil from nilReg.IDs")
	}

	// SpecJSON on registry
	if b, err := reg.SpecJSON(nil); err != nil || len(b) == 0 {
		t.Fatalf("reg.SpecJSON failed: %v", err)
	}

	// Bind action with empty ID
	badDecl := convospec.Catalog{
		ID:      "bad",
		Actions: []convospec.ActionDef{{ID: ""}},
	}
	if _, err := Bind(badDecl, nil); err == nil {
		t.Fatal("expected error for action without ID in Bind")
	}

	// MustBind panic
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected MustBind to panic on invalid declaration")
		}
	}()
	_ = MustBind(badDecl, nil)
}

func TestRegistryRulesAndScopedRules(t *testing.T) {
	cat := Catalog{
		ID:    "rulescat",
		Title: "Rules",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{ID: "rulescat.act"},
				NeutralExecute: func(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, nil
				},
			},
		},
	}

	scopedFunc := func(_ string, _ time.Time, _ []string) ([]convospec.ActionCall, bool) {
		return nil, false
	}
	cat = cat.WithScopedRules(scopedFunc)
	if len(cat.ScopedRules) != 1 {
		t.Fatalf("expected 1 scoped rule, got %d", len(cat.ScopedRules))
	}

	validRule := convospec.Rule{
		ActionID: "rulescat.act",
		Pattern:  regexp.MustCompile(`^test$`),
	}
	catWithRules, err := cat.WithRules([]convospec.Rule{validRule}, nil)
	if err != nil {
		t.Fatalf("WithRules error: %v", err)
	}
	if len(catWithRules.Rules) != 1 {
		t.Fatalf("expected 1 rule")
	}

	// Invalid rule
	invalidRule := convospec.Rule{
		ActionID: "unknown.act",
		Pattern:  regexp.MustCompile(`^bad$`),
	}
	if _, err := cat.WithRules([]convospec.Rule{invalidRule}, nil); err == nil {
		t.Fatal("expected error with unknown action ID in rule")
	}

	// MustWithRules
	catMust := cat.MustWithRules([]convospec.Rule{validRule}, nil)
	if len(catMust.Rules) != 1 {
		t.Fatalf("expected 1 rule in MustWithRules")
	}

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected MustWithRules to panic on invalid rule")
			}
		}()
		_ = cat.MustWithRules([]convospec.Rule{invalidRule}, nil)
	}()

	reg, err := NewRegistry(catWithRules)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Rules(nil)) != 1 {
		t.Fatalf("expected 1 rule from reg.Rules")
	}
	if len(reg.RuleFuncs(nil)) != 0 {
		t.Fatalf("expected 0 rule funcs")
	}
	if len(reg.ScopedRuleFuncs(nil)) != 1 {
		t.Fatalf("expected 1 scoped rule func")
	}
}

func TestRuntimeCoverage_NewAndValidation(t *testing.T) {
	if _, err := NewWithRegistry(nil, &Registry{}); err == nil {
		t.Fatal("expected error with nil LLM")
	}
	if _, err := NewWithRegistry(&fakeLLM{}, nil); err == nil {
		t.Fatal("expected error with nil Registry")
	}

	rt, err := New(&fakeLLM{})
	if err != nil {
		t.Fatal(err)
	}
	// Invalid request
	if _, err := rt.HandleText(context.Background(), convomodel.Request{}); err == nil {
		t.Fatal("expected validation error for empty request")
	}

	// LLM error
	failingLLM := &fakeLLM{err: errors.New("network failure")}
	failingRT, err := New(failingLLM)
	if err != nil {
		t.Fatal(err)
	}
	req := convomodel.Request{UserID: "u1", SpaceID: "s1", Text: "hello"}
	if _, err := failingRT.HandleText(context.Background(), req); err == nil {
		t.Fatal("expected error when LLM fails")
	}
}

func TestRuntimeCoverage_ClarifyEmptyQuestion(t *testing.T) {
	llm := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: ClarifyActionID, Args: map[string]any{}},
		},
	}}
	rt, err := New(llm)
	if err != nil {
		t.Fatal(err)
	}
	req := convomodel.Request{UserID: "u1", SpaceID: "s1", Text: "hello"}
	resp, err := rt.HandleText(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Clarification == nil || resp.Clarification.Question != "Could you tell me more?" {
		t.Fatalf("expected default question, got: %+v", resp.Clarification)
	}
}

func TestRuntimeCoverage_NeutralResolveAndErrors(t *testing.T) {
	neutralCat := Catalog{
		ID: "neutral",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{
					ID: "neutral.clarify",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				NeutralResolve: func(_ context.Context, _, _ string, _ map[string]any) (map[string]any, string, error) {
					return nil, "", ClarificationError{Question: "Which item?"}
				},
				NeutralExecute: func(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "neutral.fail",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				NeutralResolve: func(_ context.Context, _, _ string, _ map[string]any) (map[string]any, string, error) {
					return nil, "", errors.New("neutral resolve failed")
				},
				NeutralExecute: func(_ context.Context, _, _ string, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "facade.resolve_clarify",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Resolve: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (map[string]any, string, error) {
					return nil, "", ClarificationError{Question: "Facade which?"}
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "facade.resolve_fail",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Resolve: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (map[string]any, string, error) {
					return nil, "", errors.New("facade resolve failed")
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "facade.exec_fail",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, errors.New("facade execute failed")
				},
			},
		},
	}

	req := convomodel.Request{UserID: "u1", SpaceID: "s1", Text: "hello"}

	// Facade Resolve clarification error
	llm0 := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "facade.resolve_clarify", Args: map[string]any{"item": "milk"}},
		},
	}}
	rt0, _ := New(llm0, neutralCat)
	resp0, err := rt0.HandleText(context.Background(), req)
	if err != nil || resp0.Clarification == nil || resp0.Clarification.Question != "Facade which?" {
		t.Fatalf("expected clarification from Facade Resolve: %v, resp: %+v", err, resp0)
	}

	// NeutralResolve clarification error
	llm1 := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "neutral.clarify", Args: map[string]any{"item": "milk"}},
		},
	}}
	rt1, _ := New(llm1, neutralCat)
	resp1, err := rt1.HandleText(context.Background(), req)
	if err != nil || resp1.Clarification == nil || resp1.Clarification.Question != "Which item?" {
		t.Fatalf("expected clarification from NeutralResolve: %v, resp: %+v", err, resp1)
	}

	// NeutralResolve other error
	llm2 := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "neutral.fail", Args: map[string]any{"item": "milk"}},
		},
	}}
	rt2, _ := New(llm2, neutralCat)
	if _, err := rt2.HandleText(context.Background(), req); err == nil {
		t.Fatal("expected error from NeutralResolve failure")
	}

	// Facade Resolve other error
	llm3 := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "facade.resolve_fail", Args: map[string]any{"item": "milk"}},
		},
	}}
	rt3, _ := New(llm3, neutralCat)
	if _, err := rt3.HandleText(context.Background(), req); err == nil {
		t.Fatal("expected error from Facade Resolve failure")
	}

	// Facade Execute other error
	llm4 := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "facade.exec_fail", Args: map[string]any{"item": "milk"}},
		},
	}}
	rt4, _ := New(llm4, neutralCat)
	if _, err := rt4.HandleText(context.Background(), req); err == nil {
		t.Fatal("expected error from Facade Execute failure")
	}
}

func TestRuntimeCoverage_ConfirmationDroppedActionsAndResolvePending(t *testing.T) {
	confirmCat := Catalog{
		ID: "confirm_cat",
		Actions: []BoundAction{
			{
				Def: convospec.ActionDef{
					ID:      "confirm.first",
					Confirm: true,
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "first done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "confirm.second",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{Summary: "second done"}, nil
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "confirm.clarify_on_exec",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, ClarificationError{Question: "Clarify during resolve pending?"}
				},
			},
			{
				Def: convospec.ActionDef{
					ID: "confirm.fail_on_exec",
					Args: []convospec.ArgDef{
						{Name: "item", Type: convospec.ArgTypeString, Required: true},
					},
				},
				Execute: func(_ facade.ContextWithUser, _ coretypes.SpaceID, _ map[string]any) (convomodel.ActionResult, error) {
					return convomodel.ActionResult{}, errors.New("exec error during resolve pending")
				},
			},
		},
	}

	llm := &fakeLLM{response: convollm.Response{
		Calls: []convollm.ToolCall{
			{ActionID: "confirm.first", Args: map[string]any{"item": "box"}},
			{ActionID: "confirm.second", Args: map[string]any{"item": "box"}},
		},
	}}
	rt, _ := New(llm, confirmCat)
	req := convomodel.Request{UserID: "u1", SpaceID: "s1", Text: "do it"}
	resp, err := rt.HandleText(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Pending == nil {
		t.Fatal("expected pending action")
	}

	// ResolvePending unknown action
	badPending := convomodel.PendingAction{
		Call: convomodel.ActionCall{ActionID: "unknown.action"},
	}
	if _, err := rt.ResolvePending(context.Background(), req, badPending, true); err == nil {
		t.Fatal("expected error for unknown pending action")
	}

	// ResolvePending invalid args
	badArgsPending := convomodel.PendingAction{
		Call: convomodel.ActionCall{ActionID: "confirm.first", Args: map[string]any{}},
	}
	if _, err := rt.ResolvePending(context.Background(), req, badArgsPending, true); err == nil {
		t.Fatal("expected error for invalid args in ResolvePending")
	}

	// ResolvePending clarification on execute
	clarifyPending := convomodel.PendingAction{
		Call: convomodel.ActionCall{
			ActionID: "confirm.clarify_on_exec",
			Args:     map[string]any{"item": "box"},
		},
	}
	clarifyResp, err := rt.ResolvePending(context.Background(), req, clarifyPending, true)
	if err != nil || clarifyResp.Clarification == nil || clarifyResp.Clarification.Question != "Clarify during resolve pending?" {
		t.Fatalf("expected clarification in ResolvePending, got: %v, resp: %+v", err, clarifyResp)
	}

	// ResolvePending error on execute
	failPending := convomodel.PendingAction{
		Call: convomodel.ActionCall{
			ActionID: "confirm.fail_on_exec",
			Args:     map[string]any{"item": "box"},
		},
	}
	if _, err := rt.ResolvePending(context.Background(), req, failPending, true); err == nil {
		t.Fatal("expected error from execute in ResolvePending")
	}
}

func TestTriggerOverlapCoverage(t *testing.T) {
	c := TriggerConflict{
		Trigger:  "test-trigger",
		Catalogs: []string{"catA", "catB"},
	}
	str := c.String()
	if str != "trigger \"test-trigger\" is claimed by catA and catB" {
		t.Fatalf("unexpected String: %q", str)
	}

	// Multiple conflicts and shadowed triggers to test sort.Slice
	cat1 := Catalog{ID: "c1", Triggers: []string{"zebra", "apple", "apple pie"}}
	cat2 := Catalog{ID: "c2", Triggers: []string{"zebra", "apple", "pie"}}

	reg, err := NewRegistry(cat1, cat2)
	if err != nil {
		t.Fatal(err)
	}

	conflicts := reg.TriggerConflicts(nil)
	if len(conflicts) < 2 {
		t.Fatalf("expected at least 2 conflicts, got %d", len(conflicts))
	}
	if conflicts[0].Trigger != "apple" || conflicts[1].Trigger != "zebra" {
		t.Fatalf("expected sorted conflicts, got: %+v", conflicts)
	}

	shadowed := reg.ShadowedTriggers(nil)
	if len(shadowed) == 0 {
		t.Fatal("expected shadowed triggers")
	}
}
