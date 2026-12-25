package llmmock

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sneat-co/sneat-go-core/convospec"
)

// The grammar in these tests is invented on purpose: this module must not
// import an extension, so it pins how the mock applies declared rules — order,
// scope and clock — and leaves each extension's real vocabulary to the tests
// beside that extension's catalog.

var (
	noteAddDef    = convospec.ActionDef{ID: "notes.add", Args: []convospec.ArgDef{{Name: "text", Type: convospec.ArgTypeString, Required: true}}}
	noteUrgentDef = convospec.ActionDef{ID: "notes.add_urgent", Args: []convospec.ArgDef{{Name: "text", Type: convospec.ArgTypeString, Required: true}}}
	noteRateDef   = convospec.ActionDef{ID: "notes.rate", Args: []convospec.ArgDef{{Name: "stars", Type: convospec.ArgTypeInt, Required: true}}}
	noteDueDef    = convospec.ActionDef{ID: "notes.due", Args: []convospec.ArgDef{{Name: "date", Type: convospec.ArgTypeString, Required: true}}}
	noteBareDef   = convospec.ActionDef{ID: "notes.bare"}
)

func notesClient() *Client {
	now := time.Date(2026, 7, 9, 10, 0, 0, 0, time.UTC)
	rules := []convospec.Rule{
		{Pattern: regexp.MustCompile(`^note (.+)$`), ActionID: noteAddDef.ID, Args: map[string]any{"text": "$1"}},
		{Pattern: regexp.MustCompile(`^note urgent (.+)$`), ActionID: noteUrgentDef.ID, Args: map[string]any{"text": "$1"}, Priority: 10},
		{Pattern: regexp.MustCompile(`^rate (.+)$`), ActionID: noteRateDef.ID, Args: map[string]any{"stars": "$1"}},
	}
	funcs := []convospec.RuleFunc{
		func(text string, now time.Time) ([]convospec.ActionCall, bool) {
			if !strings.HasPrefix(text, "due tomorrow") {
				return nil, false
			}
			calls := []convospec.ActionCall{{ActionID: noteDueDef.ID, Args: map[string]any{"date": now.AddDate(0, 0, 1).Format(time.DateOnly)}}}
			if strings.HasSuffix(text, "and note it") {
				calls = append(calls, convospec.ActionCall{ActionID: noteAddDef.ID, Args: map[string]any{"text": "due tomorrow"}})
			}
			return calls, true
		},
	}
	scoped := []convospec.ScopedRuleFunc{
		func(_ string, _ time.Time, available []string) ([]convospec.ActionCall, bool) {
			for _, id := range available {
				if id == noteBareDef.ID {
					return []convospec.ActionCall{{ActionID: noteBareDef.ID}}, true
				}
			}
			return nil, false
		},
	}
	return NewClient(
		WithNow(func() time.Time { return now }),
		WithCatalogRules(rules, funcs),
		WithScopedCatalogRules(scoped),
	)
}

func TestCatalogRules(t *testing.T) {
	client := notesClient()
	all := []convospec.ActionDef{noteAddDef, noteUrgentDef, noteRateDef, noteDueDef}

	t.Run("declarative rule matches the punctuation-free form", func(t *testing.T) {
		call := singleCall(t, complete(t, client, "Note: water  plants!", all), noteAddDef.ID)
		if call.Args["text"] != "water plants" {
			t.Errorf("args: %#v", call.Args)
		}
	})
	t.Run("higher priority wins over declaration order", func(t *testing.T) {
		call := singleCall(t, complete(t, client, "note urgent call mum", all), noteUrgentDef.ID)
		if call.Args["text"] != "call mum" {
			t.Errorf("args: %#v", call.Args)
		}
	})
	t.Run("out-of-scope rule is skipped for the next match", func(t *testing.T) {
		singleCall(t, complete(t, client, "note urgent call mum", []convospec.ActionDef{noteAddDef}), noteAddDef.ID)
	})
	t.Run("mistyped capture does not match", func(t *testing.T) {
		singleCall(t, complete(t, client, "rate highly", all), "clarify")
		if stars := singleCall(t, complete(t, client, "rate 5", all), noteRateDef.ID).Args["stars"]; stars != 5 {
			t.Errorf("stars: %#v", stars)
		}
	})
	t.Run("rule func uses the injected clock", func(t *testing.T) {
		call := singleCall(t, complete(t, client, "due tomorrow", all), noteDueDef.ID)
		if call.Args["date"] != "2026-07-10" {
			t.Errorf("args: %#v", call.Args)
		}
	})
	t.Run("a partly out-of-scope rule func match is discarded whole", func(t *testing.T) {
		if calls := complete(t, client, "due tomorrow and note it", all).Calls; len(calls) != 2 {
			t.Fatalf("want both calls in scope, got %#v", calls)
		}
		singleCall(t, complete(t, client, "due tomorrow and note it", []convospec.ActionDef{noteDueDef}), "clarify")
	})
	t.Run("scoped rule runs only after specific rules", func(t *testing.T) {
		withBare := append([]convospec.ActionDef{noteBareDef}, all...)
		singleCall(t, complete(t, client, "milk", withBare), noteBareDef.ID)
		singleCall(t, complete(t, client, "note milk", withBare), noteAddDef.ID)
		singleCall(t, complete(t, client, "milk", all), "clarify")
	})
}
