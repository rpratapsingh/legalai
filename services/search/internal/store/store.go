// Package store keeps passages from firm documents and searches them. The index
// is filtered by firm and project, and the text is then read from Postgres,
// where the row rules check access again.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/usage"
)

const vectorSize, candidates, embedBatch, maxPut = 1024, 50, 32, 200

var namespace = uuid.MustParse("0c0a54f6-9f4d-4c39-8a35-5a2f2a6f7a11")

type Server struct {
	pb.UnimplementedSearchServiceServer
	DB     *tenantdb.DB
	Search *osearch.Client
	Models mpb.ModelGatewayServiceClient
	Index  string
}

func (s *Server) EnsureIndex(ctx context.Context) error {
	err := s.Search.Do(ctx, http.MethodHead, "/"+s.Index, nil, nil)
	var e osearch.Error
	if err == nil || !errors.As(err, &e) || e.Status != http.StatusNotFound {
		return err
	}
	keyword := map[string]any{"type": "keyword"}
	return s.Search.Do(ctx, http.MethodPut, "/"+s.Index, map[string]any{
		"settings": map[string]any{"index": map[string]any{"knn": true, "number_of_shards": 1, "number_of_replicas": 0}},
		"mappings": map[string]any{"dynamic": "strict", "properties": map[string]any{
			"firm_id": keyword, "project_id": keyword, "document_id": keyword, "sections": keyword,
			"name":   map[string]any{"type": "text"},
			"body":   map[string]any{"type": "text", "analyzer": "english", "fields": map[string]any{"hindi": map[string]any{"type": "text", "analyzer": "hindi"}}},
			"vector": map[string]any{"type": "knn_vector", "dimension": vectorSize, "method": map[string]any{"name": "hnsw", "engine": "lucene", "space_type": "cosinesimil"}},
		}}}, nil)
}

func hide(ctx context.Context, what string, err error) error {
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "42501" {
		return status.Error(codes.NotFound, "not found")
	}
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	slog.ErrorContext(ctx, "search call failed", "call", what) // the error may quote the text
	return status.Error(codes.Unavailable, "search is unavailable")
}

// PutPassages is safe to repeat: the same text in the same place keeps its ID.
func (s *Server) PutPassages(ctx context.Context, in *pb.PutPassagesRequest) (*pb.PutPassagesResponse, error) {
	project, e1 := uuid.Parse(in.ProjectId)
	document, e2 := uuid.Parse(in.DocumentId)
	if errors.Join(e1, e2) != nil || in.DocumentName == "" || len(in.Passages) == 0 || len(in.Passages) > maxPut {
		return nil, status.Error(codes.InvalidArgument, "send 1 to 200 passages of one document")
	}
	who := authz.From(ctx)
	ctx = usage.Carry(usage.With(ctx, who, project))
	ids := make([]uuid.UUID, len(in.Passages))
	texts := make([]string, len(in.Passages))
	batch := &pgx.Batch{}
	for i, p := range in.Passages {
		if strings.TrimSpace(p.Text) == "" || p.Page < 1 {
			return nil, status.Error(codes.InvalidArgument, "a passage has no text or page")
		}
		ids[i], texts[i] = uuid.NewSHA1(namespace, fmt.Appendf(nil, "%s|%d|%s", document, p.Ordinal, p.Text)), p.Text
		batch.Queue(`INSERT INTO search.passages (id,firm_id,project_id,document_id,document_name,ordinal,page,body) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (id) DO NOTHING`,
			ids[i], who.FirmID(), project, document, in.DocumentName, p.Ordinal, p.Page, p.Text)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error { return tx.SendBatch(ctx, batch).Close() }); err != nil {
		return nil, hide(ctx, "put", err)
	}
	for from := 0; from < len(ids); from += embedBatch {
		to := min(from+embedBatch, len(ids))
		r, err := s.Models.Embed(ctx, &mpb.EmbedRequest{Job: "embedding", Texts: texts[from:to], Bulk: true})
		if err != nil {
			return nil, hide(ctx, "embed", err)
		}
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		for i := from; i < to; i++ {
			_ = e.Encode(map[string]any{"index": map[string]any{"_index": s.Index, "_id": ids[i]}})
			if err := e.Encode(map[string]any{"firm_id": who.FirmID(), "project_id": project, "document_id": document, "name": in.DocumentName,
				"sections": citation.Sections(texts[i]), "body": texts[i], "vector": r.Vectors[i-from].Values}); err != nil {
				return nil, hide(ctx, "index", err)
			}
		}
		if err := s.Search.Bulk(ctx, b.Bytes()); err != nil {
			return nil, hide(ctx, "index", err)
		}
	}
	return &pb.PutPassagesResponse{}, s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_refresh", nil, nil)
}

func (s *Server) SearchProject(ctx context.Context, in *pb.SearchProjectRequest) (*pb.SearchProjectResponse, error) {
	project, err := uuid.Parse(in.ProjectId)
	q := strings.TrimSpace(in.Query)
	if err != nil || q == "" || utf8.RuneCountInString(q) > 2000 || in.Limit < 1 || in.Limit > candidates {
		return nil, status.Error(codes.InvalidArgument, "send a project, a query and a limit of 1 to 50")
	}
	who := authz.From(ctx)
	ctx = usage.Carry(usage.With(ctx, who, project))
	trashed := []uuid.UUID{}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT core.trashed_files() FROM core.project_access WHERE project_id=$1`, project).Scan(&trashed)
	}); err != nil {
		return nil, hide(ctx, "access", err)
	}
	files := make([]uuid.UUID, len(in.DocumentIds))
	for i, d := range in.DocumentIds {
		if files[i], err = uuid.Parse(d); err != nil || len(files) > 1000 {
			return nil, status.Error(codes.InvalidArgument, "send up to 1000 file IDs")
		}
	}
	// Inside both searches, before ranking, so nothing about other projects shows.
	only := []any{map[string]any{"term": map[string]any{"firm_id": who.FirmID()}}, map[string]any{"term": map[string]any{"project_id": project}}}
	if len(files) > 0 {
		only = append(only, map[string]any{"terms": map[string]any{"document_id": files}})
	}
	if len(trashed) > 0 {
		only = append(only, map[string]any{"bool": map[string]any{"must_not": map[string]any{"terms": map[string]any{"document_id": trashed}}}})
	}
	should := []any{
		map[string]any{"multi_match": map[string]any{"query": q, "fields": []string{"body", "body.hindi", "name^0.5"}}},
		map[string]any{"match_phrase": map[string]any{"body": map[string]any{"query": q, "slop": 3, "boost": 2}}},
	}
	if sec := citation.Sections(q); len(sec) > 0 {
		should = append(should, map[string]any{"constant_score": map[string]any{"filter": map[string]any{"terms": map[string]any{"sections": sec}}, "boost": 6}})
	}
	var words, meaning []osearch.Hit
	keywordOnly := false
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		words, err = s.Search.Find(gctx, s.Index, candidates, map[string]any{"bool": map[string]any{"filter": only, "should": should, "minimum_should_match": 1}})
		return err
	})
	g.Go(func() error {
		c, cancel := context.WithTimeout(gctx, 8*time.Second)
		defer cancel()
		r, err := s.Models.Embed(c, &mpb.EmbedRequest{Job: "embedding", Texts: []string{q}, Query: true})
		if err != nil || len(r.Vectors) != 1 {
			keywordOnly = true
			return gctx.Err()
		}
		meaning, err = s.Search.Find(gctx, s.Index, candidates, map[string]any{"knn": map[string]any{"vector": map[string]any{
			"vector": r.Vectors[0].Values, "k": candidates, "filter": map[string]any{"bool": map[string]any{"filter": only}}}}})
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, hide(ctx, "search", err)
	}
	found, err := s.read(ctx, who, `SELECT p.id::text, p.document_id::text, p.document_name, p.page, p.body, p.ordinal FROM unnest($1::uuid[]) WITH ORDINALITY w(id,n)
		JOIN search.passages p ON p.id=w.id AND p.project_id=$2 ORDER BY w.n`, osearch.Merge(int(in.Limit), words, meaning), project)
	if err != nil {
		return nil, hide(ctx, "read", err)
	}
	out := &pb.SearchProjectResponse{Passages: found, KeywordOnly: keywordOnly}
	if len(meaning) > 0 {
		out.Closeness = meaning[0].Score
	}
	return out, nil
}

func (s *Server) GetContext(ctx context.Context, in *pb.GetContextRequest) (*pb.GetContextResponse, error) {
	id, err := uuid.Parse(in.Id)
	if err != nil {
		return &pb.GetContextResponse{}, nil
	}
	found, err := s.read(ctx, authz.From(ctx), `SELECT n.id::text, n.document_id::text, n.document_name, n.page, n.body, n.ordinal FROM search.passages p
		JOIN search.passages n ON n.document_id=p.document_id AND abs(n.ordinal-p.ordinal)<=1 WHERE p.id=$1 ORDER BY n.ordinal`, id)
	if err != nil {
		return nil, hide(ctx, "context", err)
	}
	return &pb.GetContextResponse{Passages: found}, nil
}

func (s *Server) ListPassages(ctx context.Context, in *pb.ListPassagesRequest) (*pb.ListPassagesResponse, error) {
	document, err := uuid.Parse(in.DocumentId)
	if err != nil || in.FromOrdinal < 0 || in.Limit < 1 || in.Limit > maxPut {
		return nil, status.Error(codes.InvalidArgument, "send a document, a place to start and a limit of 1 to 200")
	}
	found, err := s.read(ctx, authz.From(ctx), `SELECT id::text, document_id::text, document_name, page, body, ordinal FROM search.passages
		WHERE document_id=$1 AND ordinal>=$2 ORDER BY ordinal LIMIT $3`, document, in.FromOrdinal, in.Limit)
	if err != nil {
		return nil, hide(ctx, "list", err)
	}
	return &pb.ListPassagesResponse{Passages: found}, nil
}

func (s *Server) read(ctx context.Context, who authz.AccessScope, sql string, args ...any) (out []*pb.Passage, err error) {
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.Passage, error) {
			p := &pb.Passage{}
			return p, row.Scan(&p.Id, &p.DocumentId, &p.DocumentName, &p.Page, &p.Text, &p.Ordinal)
		})
		return err
	})
	return out, err
}
