package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/ownwords"
)

// The record of model calls is kept by the model gateway. These pass the reader's
// own identity on, so the gateway's row rules decide: owners and editors only.

func summary(c *mpb.CallSummary) ModelCallSummary {
	return ModelCallSummary{Id: uuidOf(c.Id), At: time.UnixMilli(c.At).UTC(), PersonId: uuidOf(c.PersonId), Work: c.Work, Reference: c.Reference,
		Kind: ModelCallSummaryKind(c.Kind), Job: c.Job, Provider: c.Provider, Model: c.Model, InputTokens: c.InputTokens, OutputTokens: c.OutputTokens,
		CachedTokens: c.CachedTokens, Ms: c.Ms, Attempts: int(c.Attempts), Outcome: ModelCallSummaryOutcome(c.Outcome), Erased: c.Erased}
}

func hidden(err error) error {
	if c := status.Code(err); c == codes.NotFound || c == codes.Unauthenticated {
		return pgx.ErrNoRows
	}
	return err
}

// mayRead says whether this person is an owner or editor of the matter. Anyone
// else gets not found, so an empty list never shows that a matter exists.
func (s *server) mayRead(ctx context.Context, matter openapi_types.UUID) error {
	return s.threads.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.matter_access WHERE firm_id = core.my_firm() AND person_id = core.me() AND matter_id = $1 AND role IN ('owner','editor'))`, matter).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return pgx.ErrNoRows
		}
		return nil
	})
}

func (s *server) ListModelCalls(ctx context.Context, r ListModelCallsRequestObject) (ListModelCallsResponseObject, error) {
	if err := s.mayRead(ctx, r.MatterId); err != nil {
		return nil, err
	}
	in := &mpb.ListCallsRequest{MatterId: r.MatterId.String(), Limit: 50}
	if r.Params.Work != nil {
		in.Work = *r.Params.Work
	}
	if r.Params.Before != nil {
		in.Before = r.Params.Before.String()
	}
	found, err := s.records.ListCalls(authz.Pass(ctx, authz.From(ctx)), in)
	if err != nil {
		return nil, hidden(err)
	}
	out := ModelCallList{Calls: []ModelCallSummary{}}
	for _, c := range found.Calls {
		out.Calls = append(out.Calls, summary(c))
	}
	return ListModelCalls200JSONResponse(out), nil
}

func (s *server) GetModelCall(ctx context.Context, r GetModelCallRequestObject) (GetModelCallResponseObject, error) {
	c, err := s.records.GetCall(authz.Pass(ctx, authz.From(ctx)), &mpb.GetCallRequest{Id: r.CallId.String(), MatterId: r.MatterId.String()})
	if err != nil {
		return nil, hidden(err)
	}
	// Opening it is logged, by ID only, like opening a source.
	if _, err := s.threads.Activity.LogUse(authz.Pass(ctx, authz.From(ctx)), &corepb.LogUseRequest{MatterId: r.MatterId.String(), Action: "model_call.opened", ItemId: r.CallId.String()}); err != nil {
		return nil, err
	}
	out := ModelCall{Summary: summary(c.Summary), Instructions: c.Instructions, JsonSchema: c.JsonSchema, Reply: c.Reply, PromptSha256: c.PromptSha256, Sources: []ModelCallSource{}}
	for _, src := range c.Sources {
		out.Sources = append(out.Sources, ModelCallSource{Label: src.Id, PassageId: src.PassageId, Text: src.Text})
	}
	for to, from := range map[*[]map[string]any]string{&out.Turns: c.TurnsJson, &out.Tools: c.ToolsJson, &out.ReplyCalls: c.ReplyCallsJson} {
		*to = []map[string]any{}
		if from != "" {
			if err := json.Unmarshal([]byte(from), to); err != nil {
				return nil, err
			}
		}
	}
	out.shownTo(authz.From(ctx).PersonID())
	out.Settings = map[string]any{}
	if c.SettingsJson != "" {
		if err := json.Unmarshal([]byte(c.SettingsJson), &out.Settings); err != nil {
			return nil, err
		}
	}
	return GetModelCall200JSONResponse(out), nil
}

// shownTo cuts the asker's own skill and preferences out of a call for anyone else.
func (c *ModelCall) shownTo(reader openapi_types.UUID) {
	if c.Summary.PersonId == reader {
		for _, t := range c.Turns {
			if text, ok := t["text"].(string); ok {
				t["text"] = ownwords.Plain(text)
			}
			blocks, _ := t["blocks"].([]any)
			for _, b := range blocks {
				if b, ok := b.(map[string]any); ok {
					if text, ok := b["text"].(string); ok {
						b["text"] = ownwords.Plain(text)
					}
				}
			}
		}
		return
	}
	call := ownwords.Hide([]any{c.Turns, c.ReplyCalls, c.Reply}).([]any)
	c.Reply = call[2].(string)
}

// uuidOf reads an ID the gateway wrote; it is always one.
func uuidOf(s string) openapi_types.UUID {
	id, _ := uuid.Parse(s)
	return id
}
