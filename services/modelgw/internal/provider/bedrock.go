package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/bedrock"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/aws/aws-sdk-go-v2/aws"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// Bedrock runs Claude inside India. It uses the bedrock-runtime endpoint because
// only that one offers the India route. The newer bedrock-mantle endpoint sends
// requests from Mumbai anywhere in the world.
//
// The SDK stays on its first major version on purpose: the second sends an API
// version that models numbered 4.6 and lower refuse on Bedrock.
type Bedrock struct{ messages anthropic.MessageService }

// NewBedrock signs with the pod's own AWS role. It makes no call.
func NewBedrock(cfg aws.Config, more ...option.RequestOption) Bedrock {
	// The gateway tries again by itself, so the SDK must not.
	all := append([]option.RequestOption{bedrock.WithConfig(cfg), option.WithMaxRetries(0)}, more...)
	return Bedrock{anthropic.NewMessageService(all...)}
}

// saved is how a thinking block is kept between turns. Claude needs it back
// exactly as it was, so nothing here may be changed or shown.
type saved struct {
	Thinking  string `json:"thinking,omitempty"`
	Signature string `json:"signature,omitempty"`
	Hidden    string `json:"hidden,omitempty"`
}

func (b Bedrock) Generate(ctx context.Context, r routes.Route, p Prompt, emit Emit) (Usage, error) {
	in, err := request(r, p)
	if err != nil {
		return Usage{}, err
	}
	s := b.messages.NewStreaming(ctx, in)
	defer func() { _ = s.Close() }() // the reply was read to its end or abandoned
	var all anthropic.Message
	input := map[int64]string{} // each call's own words; the SDK tidies a broken one
	for s.Next() {
		e := s.Current()
		if err := all.Accumulate(e); err != nil {
			return Usage{}, errors.New("provider: bedrock sent an unreadable event")
		}
		switch v := e.AsAny().(type) {
		case anthropic.ContentBlockDeltaEvent:
			if t, ok := v.Delta.AsAny().(anthropic.TextDelta); ok && t.Text != "" {
				if err := emit(Event{Text: t.Text}); err != nil {
					return Usage{}, err
				}
			}
			if j, ok := v.Delta.AsAny().(anthropic.InputJSONDelta); ok {
				input[v.Index] += j.PartialJSON
			}
		case anthropic.ContentBlockStopEvent:
			out, ok := finished(all.Content[v.Index], input[v.Index])
			if !ok {
				continue
			}
			if err := emit(out); err != nil {
				return Usage{}, err
			}
		}
	}
	if err := s.Err(); err != nil {
		return Usage{}, plain(ctx, err)
	}
	if all.StopReason == "" {
		return Usage{}, fmt.Errorf("%w: the answer ended early", ErrBusy)
	}
	u := all.Usage
	return Usage{Input: u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens, Output: u.OutputTokens, Cached: u.CacheReadInputTokens, CacheWritten: u.CacheCreationInputTokens,
		CutShort: all.StopReason == anthropic.StopReasonMaxTokens || all.StopReason == anthropic.StopReasonModelContextWindowExceeded,
		Declined: all.StopReason == anthropic.StopReasonRefusal}, nil
}

// finished turns a whole block into an event. Text was already sent as it came.
// A call cut off in the middle is dropped, because half a request could mean
// something else.
func finished(block anthropic.ContentBlockUnion, raw string) (Event, bool) {
	var keep saved
	switch v := block.AsAny().(type) {
	case anthropic.ToolUseBlock:
		if raw = strings.TrimSpace(raw); raw == "" {
			raw = "{}"
		}
		if !strings.HasPrefix(raw, "{") || !json.Valid([]byte(raw)) {
			return Event{}, false
		}
		return Event{Call: &Call{ID: v.ID, Name: v.Name, Input: json.RawMessage(raw)}}, true
	case anthropic.ThinkingBlock:
		keep = saved{Thinking: v.Thinking, Signature: v.Signature}
	case anthropic.RedactedThinkingBlock:
		keep = saved{Hidden: v.Data}
	default:
		return Event{}, false
	}
	state, _ := json.Marshal(keep)
	return Event{State: state}, true
}

func request(r routes.Route, p Prompt) (anthropic.MessageNewParams, error) {
	cached := anthropic.NewCacheControlEphemeralParam()
	params := anthropic.MessageNewParams{Model: anthropic.Model(r.Model), MaxTokens: int64(r.MaxOutputTokens),
		// This mark covers the tools too, which come before the rules.
		System:       []anthropic.TextBlockParam{{Text: p.System, CacheControl: cached}},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(r.Effort)}}
	if r.Thinking == "off" {
		off := anthropic.NewThinkingConfigDisabledParam()
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfDisabled: &off}
	}
	for _, t := range p.Tools {
		var schema struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
			Closed     *bool          `json:"additionalProperties"`
		}
		if err := json.Unmarshal(t.Schema, &schema); err != nil {
			return params, errors.New("provider: a tool's schema is not readable")
		}
		shape := anthropic.ToolInputSchemaParam{Properties: schema.Properties, Required: schema.Required}
		if schema.Closed != nil {
			shape.ExtraFields = map[string]any{"additionalProperties": *schema.Closed}
		}
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: t.Name, Description: anthropic.String(t.Description), InputSchema: shape}})
	}
	if p.Schema != nil {
		whole, err := strict(p.Schema)
		var schema map[string]json.RawMessage
		if err != nil || json.Unmarshal(whole, &schema) != nil {
			return params, errors.New("provider: the schema is not readable")
		}
		parts := make(map[string]any, len(schema)) // raw, because a Go map would sort the fields inside
		for k, v := range schema {
			parts[k] = v
		}
		params.OutputConfig.Format = anthropic.JSONOutputFormatParam{Schema: parts}
	}
	for _, m := range p.Messages {
		var blocks []anthropic.ContentBlockParamUnion
		for _, b := range m.Blocks {
			switch {
			case b.Call != nil:
				blocks = append(blocks, anthropic.NewToolUseBlock(b.Call.ID, b.Call.Input, b.Call.Name))
			case b.Result != nil:
				blocks = append(blocks, anthropic.NewToolResultBlock(b.Result.CallID, b.Result.Text, b.Result.Failed))
			case b.State != nil:
				var k saved
				if err := json.Unmarshal(b.State, &k); err != nil {
					return params, errors.New("provider: the saved state is not readable")
				}
				if k.Hidden != "" {
					blocks = append(blocks, anthropic.NewRedactedThinkingBlock(k.Hidden))
				} else {
					blocks = append(blocks, anthropic.NewThinkingBlock(k.Signature, k.Thinking))
				}
			default:
				blocks = append(blocks, anthropic.NewTextBlock(b.Text))
			}
		}
		if m.Role == "assistant" {
			params.Messages = append(params.Messages, anthropic.NewAssistantMessage(blocks...))
		} else {
			params.Messages = append(params.Messages, anthropic.NewUserMessage(blocks...))
		}
	}
	// A second mark at the end moves forward as the conversation grows, so each
	// turn reads everything before it from the cache.
	last := params.Messages[len(params.Messages)-1].Content
	if mark := last[len(last)-1].GetCacheControl(); mark != nil {
		*mark = cached
	}
	return params, nil
}

// strict fits a schema to what structured output accepts: every object closed,
// and no limits on size. Our own code checks the limits afterwards anyway.
//
// Claude writes the fields of a reply in the order of the schema, and our readers
// take them in that order as they come. So the order must stay as it was given.
func strict(raw json.RawMessage) (json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	open, err := d.Token()
	if err != nil || open != json.Delim('{') && open != json.Delim('[') {
		return raw, err
	}
	var parts [][]byte
	object, closed := open == json.Delim('{'), false
	for d.More() {
		var name []byte
		if object {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, _ = json.Marshal(key)
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		switch string(name) {
		case `"maxItems"`, `"minItems"`, `"minLength"`, `"maxLength"`, `"minimum"`, `"maximum"`:
			if value[0] != '{' { // a property may have such a name
				continue
			}
		case `"type"`:
			closed = string(value) == `"object"`
		case `"additionalProperties"`:
			continue
		}
		if value, err = strict(value); err != nil {
			return nil, err
		}
		if object {
			value = slices.Concat(name, []byte(":"), value)
		}
		parts = append(parts, value)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if !object {
		return slices.Concat([]byte("["), bytes.Join(parts, []byte(",")), []byte("]")), nil
	}
	if closed {
		parts = append(parts, []byte(`"additionalProperties":false`))
	}
	return slices.Concat([]byte("{"), bytes.Join(parts, []byte(",")), []byte("}")), nil
}

// plain keeps the kind of failure and drops the words, which can repeat the prompt.
func plain(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return fmt.Errorf("%w: cannot reach claude", ErrBusy)
	}
	return refused{api.StatusCode}
}

// refused is an error from Claude. From 400 up, the model never read the call, so it cost nothing.
type refused struct{ status int }

func (r refused) Error() string { return fmt.Sprintf("provider: claude HTTP %d", r.status) }

func (r refused) Is(target error) bool {
	return target == ErrBusy && (r.status == 408 || r.status == 429 || r.status >= 500)
}

// Embed is not here yet. Titan has its own request format and needs its own test.
func (Bedrock) Embed(context.Context, routes.Route, []string) ([][]float32, int64, error) {
	return nil, 0, errors.New("provider: embeddings on bedrock are not built yet")
}
