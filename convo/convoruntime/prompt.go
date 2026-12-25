package convoruntime

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"
)

// SystemPrompt builds the LLM system prompt from the catalogs in scope.
// The mock client ignores it; the cloud client will rely on it together
// with tool definitions generated from the same action specification.
func (r *Runtime) SystemPrompt(scope []string) string {
	return r.systemPrompt(scope, "")
}

// systemPrompt renders the prompt with the user's IANA timezone applied to
// the current date (empty timeZone or an unknown name falls back to server
// time — relative dates still resolve, just against the server clock).
func (r *Runtime) systemPrompt(scope []string, timeZone string) string {
	var b strings.Builder
	b.WriteString("You are the Sneat assistant. You translate the user's message into typed actions " +
		"and never invent data. Use ISO dates (YYYY-MM-DD) and 24h times (HH:MM). " +
		"A single message may require multiple actions. " +
		"If the request is ambiguous or missing required information, call the \"clarify\" action instead of guessing.\n")
	now := r.Now()
	if timeZone != "" {
		if location, err := time.LoadLocation(timeZone); err == nil {
			now = now.In(location)
		}
	}
	fmt.Fprintf(&b, "Today is %s, %s (local time %s). Resolve relative dates like \"tomorrow\" or weekday names against this date.\n",
		now.Weekday(), now.Format("2006-01-02"), now.Format("15:04"))
	for _, c := range r.Catalogs(scope) {
		b.WriteString("\n## ")
		b.WriteString(c.Title)
		b.WriteString("\n")
		for _, hint := range c.PromptHints {
			b.WriteString("- ")
			b.WriteString(hint)
			b.WriteString("\n")
		}
	}
	return b.String()
}

// SpecJSON returns the action specification in scope as indented JSON —
// used by CLI inspection commands and documentation.
func (r *Runtime) SpecJSON(scope []string) ([]byte, error) {
	catalogs := r.Catalogs(scope)
	specs := make([]any, 0, len(catalogs))
	for _, c := range catalogs {
		specs = append(specs, c.Spec())
	}
	return json.Marshal(specs, jsonv1.DefaultOptionsV1(), jsontext.WithIndent("  "))
}
