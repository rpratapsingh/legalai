// Package records keeps what was sent to a model and what came back, for each call
// made for a matter. A call is not made unless its record could be started.
// Reading goes through the row rules with the reader's own identity: only the
// matter's owners and editors, never a firm admin who is not on it.
package modelcalls

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/modelgw/internal/routes"
)

// Store writes as modelgw_record, which may only start and finish a record, and
// reads with the reader's identity.
type Store struct {
	Write *pgxpool.Pool
	Read  *firmdb.DB
}

// Call is one record being written.
type Call struct {
	store *Store
	id    uuid.UUID
	began time.Time
	reply strings.Builder
	calls []map[string]string
	tries int
}

// Start opens the record of a call for a matter. A call that is for nobody, such
// as indexing the public law library, gets no record and a nil Call.
func (s *Store) Start(ctx context.Context, kind, job, provider, model string, settings any, in *pb.GenerateRequest, prompt any) (*Call, error) {
	who, ok := usage.From(ctx)
	if s == nil || !ok || who.Matter == uuid.Nil {
		return nil, nil
	}
	second, err := usage.OtherFrom(ctx, who.Matter)
	if err != nil {
		return nil, err
	}
	c := &Call{store: s, id: uuid.Must(uuid.NewV7()), began: time.Now()}
	var instructions, schema string
	turns, tools, sources := []byte("[]"), []byte("[]"), []byte("[]")
	passages := []string{}
	if in != nil {
		instructions, schema = in.Rules+Evidence+recipe(in.Recipe), in.JsonSchema
		if turns, err = list(in.Turns); err != nil {
			return nil, err
		}
		if tools, err = list(in.Tools); err != nil {
			return nil, err
		}
		if sources, err = list(in.Sources); err != nil {
			return nil, err
		}
		passages = Passages(in)
	}
	sum := ""
	if prompt != nil {
		b, err := json.Marshal(prompt)
		if err != nil {
			return nil, err
		}
		h := sha256.Sum256(b)
		sum = hex.EncodeToString(h[:])
	}
	route, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	err = Begin(ctx, s.Write, Record{ID: c.id, Firm: who.Firm, Matter: who.Matter, Second: second, Person: who.Person, Kind: kind, Work: usage.WorkFrom(ctx),
		Reference: telemetry.Reference(ctx), Job: job, Provider: provider, Model: model, Settings: route, Instructions: instructions,
		Tools: tools, Schema: schema, Turns: turns, Sources: sources, Passages: passages, PromptSHA: sum})
	if err != nil {
		return nil, errors.New("records: the call could not be recorded")
	}
	return c, nil
}

// Evidence is the gateway's own rule after the caller's, as Build puts it.
var Evidence string

func recipe(r string) string {
	if r == "" {
		return ""
	}
	return "\n\n" + r
}

// Passages lists every passage of a file whose words go into the call, also those
// inside tool results, so that erasing a file finds every call that read it.
func Passages(in *pb.GenerateRequest) []string {
	seen, out := map[string]bool{}, []string{}
	add := func(src []*pb.Source) {
		for _, s := range src {
			if s.PassageId != "" && !seen[s.PassageId] {
				seen[s.PassageId] = true
				out = append(out, s.PassageId)
			}
		}
	}
	add(in.Sources)
	for _, t := range in.Turns {
		for _, b := range t.Blocks {
			if r := b.GetResult(); r != nil {
				add(r.Sources)
			}
		}
	}
	return out
}

func list[T proto.Message](items []T) ([]byte, error) {
	parts := make([]json.RawMessage, len(items))
	for i, it := range items {
		b, err := protojson.MarshalOptions{UseProtoNames: false}.Marshal(it)
		if err != nil {
			return nil, err
		}
		parts[i] = b
	}
	return json.Marshal(parts)
}

// Text and Asked collect what the model sends back, as it comes.
func (c *Call) Text(t string) {
	if c != nil {
		c.reply.WriteString(t)
	}
}

func (c *Call) Asked(id, name, input string) {
	if c != nil {
		c.calls = append(c.calls, map[string]string{"id": id, "name": name, "input": input})
	}
}

// Try counts one attempt, retries included.
func (c *Call) Try() {
	if c != nil {
		c.tries++
	}
}

// Finish closes the record once. It does not use the call's own context, which
// may already be cancelled when a lawyer stops the answer.
func (c *Call) Finish(model string, input, output, cached, cacheWritten int64, outcome string) error {
	if c == nil {
		return nil
	}
	ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	calls, err := json.Marshal(c.calls)
	if err != nil {
		return err
	}
	if c.calls == nil {
		calls = []byte("[]")
	}
	return End(ctx, c.store.Write, c.id, Result{Model: model, Reply: c.reply.String(), Calls: calls, Input: input, Output: output, Cached: cached, CacheWritten: cacheWritten,
		Ms: time.Since(c.began).Milliseconds(), Attempts: c.tries, Outcome: outcome})
}

// Server answers the screens, through another service that passes the reader's
// identity. It refuses a call without one.
type Server struct {
	pb.UnimplementedRecordServiceServer
	pb.UnimplementedRecordEraseServiceServer
	Store  *Store
	Key    ed25519.PublicKey
	Routes *routes.Table
}

func (s *Server) who(ctx context.Context) (authz.AccessScope, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	v := md.Get("x-legalai-scope")
	if len(v) != 1 {
		return authz.AccessScope{}, status.Error(codes.Unauthenticated, "no identity")
	}
	who, err := authz.Verify(s.Key, v[0])
	if err != nil {
		return authz.AccessScope{}, status.Error(codes.Unauthenticated, "the identity is not valid")
	}
	return who, nil
}

const columns = `id, (extract(epoch FROM at)*1000)::bigint, person_id, work, reference, job, provider, model, input_tokens, output_tokens, cached_tokens, ms, attempts, outcome, erased, kind`

func scan(row pgx.Row, c *pb.CallSummary) error {
	var id, person uuid.UUID
	err := row.Scan(&id, &c.At, &person, &c.Work, &c.Reference, &c.Job, &c.Provider, &c.Model, &c.InputTokens, &c.OutputTokens, &c.CachedTokens, &c.Ms, &c.Attempts, &c.Outcome, &c.Erased, &c.Kind)
	c.Id, c.PersonId = id.String(), person.String()
	return err
}

func (s *Server) ListCalls(ctx context.Context, in *pb.ListCallsRequest) (*pb.ListCallsResponse, error) {
	who, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "no matter")
	}
	before := uuid.Max
	if in.Before != "" {
		if before, err = uuid.Parse(in.Before); err != nil {
			return nil, status.Error(codes.InvalidArgument, "before is not a call")
		}
	}
	limit := in.Limit
	if limit < 1 || limit > 200 {
		limit = 50
	}
	out := &pb.ListCallsResponse{}
	err = s.Store.Read.Read(ctx, who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+columns+` FROM modelgw.model_calls WHERE firm_id = $1 AND matter_id = $2 AND ($3 = '' OR work = $3 OR work LIKE $3 || '/%') AND id < $4 ORDER BY id DESC LIMIT $5`,
			who.FirmID(), matter, in.Work, before, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c := &pb.CallSummary{}
			if err := scan(rows, c); err != nil {
				return err
			}
			out.Calls = append(out.Calls, c)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, status.Error(codes.Unavailable, "try again")
	}
	return out, nil
}

func (s *Server) GetCall(ctx context.Context, in *pb.GetCallRequest) (*pb.GetCallResponse, error) {
	who, err := s.who(ctx)
	if err != nil {
		return nil, err
	}
	id, e1 := uuid.Parse(in.Id)
	matter, e2 := uuid.Parse(in.MatterId)
	if e1 != nil || e2 != nil {
		return nil, status.Error(codes.NotFound, "not found")
	}
	out := &pb.GetCallResponse{Summary: &pb.CallSummary{}}
	err = s.Store.Read.Read(ctx, who, func(tx pgx.Tx) error {
		var tools, turns, calls, settings []byte
		row := tx.QueryRow(ctx, `SELECT `+columns+`, instructions, tools, json_schema, turns, reply, reply_calls, prompt_sha256, settings FROM modelgw.model_calls WHERE id = $1 AND matter_id = $2`, id, matter)
		var c pb.CallSummary
		var cid, person uuid.UUID
		if err := row.Scan(&cid, &c.At, &person, &c.Work, &c.Reference, &c.Job, &c.Provider, &c.Model, &c.InputTokens, &c.OutputTokens, &c.CachedTokens, &c.Ms, &c.Attempts, &c.Outcome, &c.Erased, &c.Kind,
			&out.Instructions, &tools, &out.JsonSchema, &turns, &out.Reply, &calls, &out.PromptSha256, &settings); err != nil {
			return err
		}
		c.Id, c.PersonId = cid.String(), person.String()
		out.Summary = &c
		out.ToolsJson, out.TurnsJson, out.ReplyCallsJson, out.SettingsJson = string(tools), string(turns), string(calls), string(settings)
		rows, err := tx.Query(ctx, `SELECT label, coalesce(passage_id, ''), text FROM modelgw.model_call_sources WHERE call_id = $1 ORDER BY ordinal`, id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			src := &pb.Source{}
			if err := rows.Scan(&src.Id, &src.PassageId, &src.Text); err != nil {
				return err
			}
			out.Sources = append(out.Sources, src)
		}
		return rows.Err()
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, status.Error(codes.NotFound, "not found") // not there, or not for this reader
	}
	if err != nil {
		return nil, status.Error(codes.Unavailable, "try again")
	}
	return out, nil
}

// EraseRecords is called by the erasing job. The database decides whether the
// deletion allows it.
func (s *Server) EraseRecords(ctx context.Context, in *pb.EraseRecordsRequest) (*pb.EraseRecordsResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "not a deletion")
	}
	var n int64
	if n, err = EraseCalls(ctx, s.Store.Write, id, in.Passages, in.CountOnly); err != nil {
		return nil, status.Error(codes.Unavailable, "erasing the records failed")
	}
	return &pb.EraseRecordsResponse{Found: n}, nil
}
