package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/libs/go/usage"
)

// CorrectPage works the page's words out again from how they were first read, so
// sending the same corrections twice changes nothing and leaving one out takes
// it back. The index is changed before the row: after a failure in between, the
// row still shows that there is work to do.
func (s *Server) CorrectPage(ctx context.Context, in *pb.CorrectPageRequest) (*pb.CorrectPageResponse, error) {
	matter, e1 := uuid.Parse(in.MatterId)
	file, e2 := uuid.Parse(in.FileId)
	if errors.Join(e1, e2) != nil || in.Page < 1 || len(in.Corrections) > maxPut {
		return nil, status.Error(codes.InvalidArgument, "send a page of one file and up to 200 corrections")
	}
	for i, c := range in.Corrections {
		if in.Corrections[i].ReadAs = squeeze(c.ReadAs); in.Corrections[i].ReadAs == "" || len(c.ReadAs) > 2000 || strings.TrimSpace(c.Corrected) == "" || len(c.Corrected) > 2000 {
			return nil, status.Error(codes.InvalidArgument, "a correction has no words")
		}
	}
	type passage struct {
		id                 uuid.UUID
		name, body, asRead string
	}
	who := authz.From(ctx)
	var page []passage
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, file_name, body, coalesce(as_read, body) FROM search.passages WHERE matter_id = $1 AND file_id = $2 AND page = $3 AND core.can_edit(matter_id) ORDER BY ordinal`, matter, file, in.Page)
		if err != nil {
			return err
		}
		page, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p passage, err error) {
			return p, row.Scan(&p.id, &p.name, &p.body, &p.asRead)
		})
		if err == nil && len(page) == 0 {
			err = pgx.ErrNoRows
		}
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "correct", err)
	}
	read := make([]string, len(page))
	for i, p := range page {
		read[i] = p.asRead
	}
	bodies, applied := correct(read, in.Corrections)
	out := &pb.CorrectPageResponse{Applied: applied}
	var changed []passage
	var texts []string
	for i, p := range page {
		if bodies[i] != p.body {
			p.body = bodies[i]
			changed, texts = append(changed, p), append(texts, p.body)
		}
	}
	if len(changed) == 0 {
		return out, nil
	}
	r, err := s.Models.Embed(usage.Carry(usage.With(ctx, who, matter)), &mpb.EmbedRequest{Job: "embedding", Texts: texts})
	if err != nil {
		return nil, rpcerr.Status(ctx, "embed", err)
	}
	if len(r.Vectors) != len(texts) {
		return nil, status.Error(codes.Internal, "the corrected words could not be made searchable")
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	for i, p := range changed {
		_ = e.Encode(map[string]any{"index": map[string]any{"_index": s.Index, "_id": p.id}})
		if err := e.Encode(map[string]any{"firm_id": who.FirmID(), "matter_id": matter, "file_id": file, "name": p.name,
			"sections": citation.Sections(p.body), "body": p.body, "vector": r.Vectors[i].Values}); err != nil {
			return nil, rpcerr.Status(ctx, "index", err)
		}
	}
	if err := s.Search.Bulk(ctx, b.Bytes()); err != nil {
		return nil, rpcerr.Status(ctx, "index", err)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		for _, p := range changed {
			done, err := tx.Exec(ctx, `UPDATE search.passages SET body = $2, as_read = coalesce(as_read, body) WHERE id = $1`, p.id, p.body)
			if err != nil {
				return err
			}
			if done.RowsAffected() == 0 {
				return pgx.ErrNoRows
			}
		}
		return nil
	}); err != nil {
		return nil, rpcerr.Status(ctx, "correct", err)
	}
	return out, s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_refresh", nil, nil)
}

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// correct puts each correction where its line stands on the page, and says which
// ones had exactly one place. Passages do not overlap and hold single spaces, so
// a line is in one of them, whole.
func correct(read []string, all []*pb.Correction) ([]string, []bool) {
	type change struct {
		passage, from, to int
		words             string
	}
	var changes []change
	applied := make([]bool, len(all))
	for i, c := range all {
		var at []change
		for n, text := range read {
			for from := 0; ; {
				k := strings.Index(text[from:], c.ReadAs)
				if k < 0 {
					break
				}
				k += from
				if whole(text, k, k+len(c.ReadAs)) {
					at = append(at, change{n, k, k + len(c.ReadAs), squeeze(c.Corrected)})
				}
				_, size := utf8.DecodeRuneInString(text[k:])
				from = k + size
			}
		}
		if len(at) != 1 || slices.ContainsFunc(changes, func(x change) bool { return x.passage == at[0].passage && x.from < at[0].to && at[0].from < x.to }) {
			continue
		}
		applied[i] = true
		changes = append(changes, at[0])
	}
	// From the end, so an earlier place does not move.
	slices.SortFunc(changes, func(a, b change) int { return b.from - a.from })
	out := slices.Clone(read)
	for _, c := range changes {
		out[c.passage] = out[c.passage][:c.from] + c.words + out[c.passage][c.to:]
	}
	return out, applied
}

// whole says the words are not a piece of a longer word or figure: 40 is not in
// 1,400, and 4.50 is not in 4.505.
func whole(text string, from, to int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:from])
	after, size := utf8.DecodeRuneInString(text[to:])
	then, _ := utf8.DecodeRuneInString(text[to+size:])
	earlier := rune(0)
	if from > 0 {
		_, n := utf8.DecodeLastRuneInString(text[:from])
		earlier, _ = utf8.DecodeLastRuneInString(text[:from-n])
	}
	letter := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) }
	joins := func(r rune) bool { return strings.ContainsRune(",./:-", r) }
	return (from == 0 || !letter(before) && (!joins(before) || !unicode.IsDigit(earlier))) &&
		(to == len(text) || !letter(after) && (!joins(after) || !unicode.IsDigit(then)))
}
