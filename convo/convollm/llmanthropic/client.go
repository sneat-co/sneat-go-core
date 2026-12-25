// Package llmanthropic implements convollm.Client against the Anthropic
// Messages API with tool use: the typed action definitions from convospec
// become tool definitions, and Claude's tool calls come back as typed
// action calls for the runtime to validate and execute.
//
// Env conventions follow listus/backend/movius/aiclient:
// ANTHROPIC_API_KEY (required), ANTHROPIC_MODEL (optional override).
package llmanthropic

import (
	"context"
	jsonv1 "encoding/json"
	"encoding/json/v2"
	"fmt"
	"os"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/sneat-co/sneat-go-core/convo/convollm"
	"github.com/sneat-co/sneat-go-core/convospec"
)

const (
	// EnvAPIKey holds the Anthropic API key.
	EnvAPIKey = "ANTHROPIC_API_KEY"
	// EnvModel optionally overrides DefaultModel.
	EnvModel = "ANTHROPIC_MODEL"
	// DefaultModel is used unless ANTHROPIC_MODEL is set. Translating short
	// chat messages into typed actions against a small, scoped catalog is a
	// task Haiku handles well at a fraction of Sonnet/Opus cost.
	DefaultModel = "claude-haiku-4-5"

	maxTokens = 1024
)

// Client calls the Anthropic Messages API.
type Client struct {
	api   anthropic.Client
	model string
}

var _ convollm.Client = (*Client)(nil)

// NewClientFromEnv creates a client from ANTHROPIC_API_KEY / ANTHROPIC_MODEL.
// Returns an error if the API key is not set.
func NewClientFromEnv() (*Client, error) {
	apiKey := os.Getenv(EnvAPIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("%s environment variable is not set", EnvAPIKey)
	}
	model := os.Getenv(EnvModel)
	if model == "" {
		model = DefaultModel
	}
	return &Client{
		api:   anthropic.NewClient(option.WithAPIKey(apiKey)),
		model: model,
	}, nil
}

// Complete implements convollm.Client.
func (c *Client) Complete(ctx context.Context, request convollm.Request) (response convollm.Response, err error) {
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(c.model),
		MaxTokens: maxTokens,
		Tools:     buildTools(request.Actions),
	}
	if request.System != "" {
		params.System = []anthropic.TextBlockParam{{Text: request.System}}
	}
	for _, message := range request.Messages {
		switch message.Role {
		case convollm.RoleAssistant:
			params.Messages = append(params.Messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock(message.Text)))
		default:
			params.Messages = append(params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(message.Text)))
		}
	}
	result, err := c.api.Messages.New(ctx, params)
	if err != nil {
		return response, fmt.Errorf("anthropic API call failed: %w", err)
	}
	if result.StopReason == anthropic.StopReasonRefusal {
		return convollm.Response{Text: "Sorry, I can't help with that request."}, nil
	}
	var texts []string
	for _, block := range result.Content {
		switch variant := block.AsAny().(type) {
		case anthropic.TextBlock:
			texts = append(texts, variant.Text)
		case anthropic.ToolUseBlock:
			args := map[string]any{}
			if raw := variant.JSON.Input.Raw(); raw != "" && raw != "null" {
				if err = json.Unmarshal([]byte(raw), &args, jsonv1.DefaultOptionsV1()); err != nil {
					return response, fmt.Errorf("failed to parse tool input for %s: %w", variant.Name, err)
				}
			}
			response.Calls = append(response.Calls, convollm.ToolCall{
				ActionID: toolNameToActionID(variant.Name),
				Args:     args,
			})
		}
	}
	response.Text = strings.Join(texts, "\n")
	return response, nil
}

// Action IDs use dots ("lists.add_items") but Anthropic tool names only allow
// [a-zA-Z0-9_-], so dots are encoded as double underscores on the wire.
const dotEncoding = "__"

func actionIDToToolName(id string) string {
	return strings.ReplaceAll(id, ".", dotEncoding)
}

func toolNameToActionID(name string) string {
	return strings.ReplaceAll(name, dotEncoding, ".")
}

// buildTools converts the typed action specification into Anthropic tool
// definitions, including per-argument types, descriptions and enums.
func buildTools(actions []convospec.ActionDef) []anthropic.ToolUnionParam {
	tools := make([]anthropic.ToolUnionParam, 0, len(actions))
	for _, action := range actions {
		properties := map[string]any{}
		var required []string
		for _, arg := range action.Args {
			property := map[string]any{"description": arg.Description}
			switch arg.Type {
			case convospec.ArgTypeInt:
				property["type"] = "integer"
			case convospec.ArgTypeBool:
				property["type"] = "boolean"
			case convospec.ArgTypeStringSlice:
				property["type"] = "array"
				property["items"] = map[string]any{"type": "string"}
			default:
				property["type"] = "string"
				if len(arg.Enum) > 0 {
					property["enum"] = arg.Enum
				}
			}
			properties[arg.Name] = property
			if arg.Required {
				required = append(required, arg.Name)
			}
		}
		description := action.Description
		if description == "" {
			description = action.Summary
		}
		tool := anthropic.ToolParam{
			Name:        actionIDToToolName(action.ID),
			Description: anthropic.String(description),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: properties},
		}
		if len(required) > 0 {
			tool.InputSchema.Required = required
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return tools
}
