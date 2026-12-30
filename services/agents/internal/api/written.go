package api

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/docx"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/agents/internal/written"
)

// A document written without a template is seen by the lawyer it was written for, and
// by the matter only once they added it. The row rules decide that, so to everyone
// else it is "not found".

const documentSQL = `SELECT d.id, d.thread_id, d.title, d.made_by=(SELECT core.me()), d.added_at IS NOT NULL, d.ready_at IS NOT NULL, d.open, d.made_at, d.matter_id, d.version FROM agents.written_documents d `

type documentRow struct {
	WrittenDocumentSummary
	matter  uuid.UUID
	version int
}

func scanDocument(row pgx.CollectableRow) (d documentRow, err error) {
	return d, row.Scan(&d.Id, &d.ThreadId, &d.Title, &d.Mine, &d.Added, &d.Ready, &d.Open, &d.MadeAt, &d.matter, &d.version)
}

func oneDocument(ctx context.Context, tx pgx.Tx, where string, args ...any) (d documentRow, err error) {
	rows, err := tx.Query(ctx, documentSQL+where, args...)
	if err != nil {
		return d, err
	}
	return pgx.CollectExactlyOneRow(rows, scanDocument)
}

func (s *server) ListWrittenDocuments(ctx context.Context, r ListWrittenDocumentsRequestObject) (ListWrittenDocumentsResponseObject, error) {
	out := WrittenDocumentList{Documents: []WrittenDocumentSummary{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, documentSQL+`WHERE d.matter_id=$1 ORDER BY d.made_at DESC LIMIT 200`, r.MatterId)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, scanDocument)
		for _, d := range all {
			out.Documents = append(out.Documents, d.WrittenDocumentSummary)
		}
		return err
	})
	return ListWrittenDocuments200JSONResponse(out), err
}

func (s *server) GetWrittenDocument(ctx context.Context, r GetWrittenDocumentRequestObject) (GetWrittenDocumentResponseObject, error) {
	var out WrittenDocument
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		d, err := oneDocument(ctx, tx, `WHERE d.id=$1`, r.DocumentId)
		if err != nil {
			return err
		}
		out = WrittenDocument{Summary: d.WrittenDocumentSummary, MatterId: d.matter, Version: d.version, Latest: d.version}
		if r.Params.Version != nil {
			out.Version = *r.Params.Version
		}
		return tx.QueryRow(ctx, `SELECT blocks FROM agents.written_versions WHERE document_id=$1 AND number=$2`, r.DocumentId, out.Version).Scan(&out.Blocks)
	})
	return GetWrittenDocument200JSONResponse(out), err
}

func (s *server) ListWrittenVersions(ctx context.Context, r ListWrittenVersionsRequestObject) (ListWrittenVersionsResponseObject, error) {
	var out WrittenVersionList
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if _, err := oneDocument(ctx, tx, `WHERE d.id=$1`, r.DocumentId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT number, copy_of, made_by=(SELECT core.me()), made_at FROM agents.written_versions WHERE document_id=$1 ORDER BY number DESC LIMIT 500`, r.DocumentId)
		if err != nil {
			return err
		}
		out.Versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (v WrittenVersion, err error) {
			return v, row.Scan(&v.Version, &v.CopyOf, &v.Mine, &v.MadeAt)
		})
		return err
	})
	return ListWrittenVersions200JSONResponse(out), err
}

// change opens a document this person can change. Only one change of it happens at a
// time.
func (s *server) change(ctx context.Context, id uuid.UUID, do func(pgx.Tx, documentRow) error) error {
	return s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		d, err := oneDocument(ctx, tx, `WHERE d.id=$1 AND core.can_edit(d.matter_id) FOR UPDATE`, id)
		if err != nil {
			return err
		}
		return do(tx, d)
	})
}

func blocksOf(ctx context.Context, tx pgx.Tx, document uuid.UUID, version int) (all []written.Block, err error) {
	return all, tx.QueryRow(ctx, `SELECT blocks FROM agents.written_versions WHERE document_id=$1 AND number=$2`, document, version).Scan(&all)
}

func (s *server) SaveWrittenVersion(ctx context.Context, r SaveWrittenVersionRequestObject) (SaveWrittenVersionResponseObject, error) {
	in := r.Body
	saves := in.Title != nil && in.Blocks != nil
	if in.Id == uuid.Nil || saves == (in.BringBack != nil) || !saves && (in.Title != nil || in.Blocks != nil) {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return SaveWrittenVersion204Response{}, s.change(ctx, r.DocumentId, func(tx pgx.Tx, d documentRow) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.written_versions WHERE id=$1 AND document_id=$2`, in.Id, d.Id).Scan(&one); err == nil {
			return nil // the same save again
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if in.BasedOn != d.version {
			return rpcerr.ErrInUse // somebody saved meanwhile, and their words must not be lost
		}
		title := d.Title
		from := d.version
		if in.BringBack != nil {
			from = *in.BringBack
		}
		blocks, err := blocksOf(ctx, tx, d.Id, from)
		if err != nil {
			return err
		}
		if saves {
			if title, err = written.CleanTitle(*in.Title); err != nil {
				return errInvalid
			}
			first, err := blocksOf(ctx, tx, d.Id, 1)
			if err != nil {
				return err
			}
			if blocks, err = written.Apply(first, blocks, edits(*in.Blocks)); err != nil {
				return errInvalid
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.written_versions (id,firm_id,matter_id,document_id,number,copy_of,blocks,made_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			in.Id, who.FirmID(), d.matter, d.Id, d.version+1, in.BringBack, blocks, who.PersonID()); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE agents.written_documents SET title=$2, version=$3, open=$4, ready_by=NULL, ready_at=NULL WHERE id=$1`, d.Id, title, d.version+1, written.Open(blocks))
		return err
	})
}

func edits(all []WrittenBlockEdit) []written.Edit {
	out := make([]written.Edit, 0, len(all))
	for _, b := range all {
		e := written.Edit{Kind: string(b.Kind), Confirmed: b.Confirmed != nil && *b.Confirmed}
		if b.Id != nil {
			e.ID = *b.Id
		}
		if b.Level != nil {
			e.Level = *b.Level
		}
		on := func(b *bool) bool { return b != nil && *b }
		for _, r := range b.Runs {
			e.Runs = append(e.Runs, written.Run{Text: r.Text, Bold: on(r.Bold), Italic: on(r.Italic), Underline: on(r.Underline)})
		}
		out = append(out, e)
	}
	return out
}

func (s *server) SetWrittenDocumentReady(ctx context.Context, r SetWrittenDocumentReadyRequestObject) (SetWrittenDocumentReadyResponseObject, error) {
	who := authz.From(ctx)
	return SetWrittenDocumentReady204Response{}, s.change(ctx, r.DocumentId, func(tx pgx.Tx, d documentRow) error {
		if r.Body.Version != d.version {
			return rpcerr.ErrInUse // it is ready as the lawyer saw it, or not at all
		}
		if r.Body.Ready == d.Ready {
			return nil
		}
		how := "not_ready"
		var by *uuid.UUID
		if r.Body.Ready {
			if d.Open > 0 {
				return errInvalid
			}
			person := who.PersonID()
			how, by = "ready", &person
		}
		if _, err := tx.Exec(ctx, `UPDATE agents.written_documents SET ready_by=$2, ready_at=CASE WHEN $2::uuid IS NULL THEN NULL ELSE clock_timestamp() END WHERE id=$1`, d.Id, by); err != nil {
			return err
		}
		return s.decided(ctx, d.matter, "written_document", d.Id, how, nil)
	})
}

// AddWrittenDocument gives the document to the matter. Only the person it was written
// for can: nobody else sees it before.
func (s *server) AddWrittenDocument(ctx context.Context, r AddWrittenDocumentRequestObject) (AddWrittenDocumentResponseObject, error) {
	who := authz.From(ctx)
	return AddWrittenDocument204Response{}, s.change(ctx, r.DocumentId, func(tx pgx.Tx, d documentRow) error {
		if d.Added {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE agents.written_documents SET added_by=$2, added_at=clock_timestamp() WHERE id=$1`, d.Id, who.PersonID()); err != nil {
			return err
		}
		return s.decided(ctx, d.matter, "written_document", d.Id, "added", nil)
	})
}

func (s *server) ExportWrittenDocument(ctx context.Context, r ExportWrittenDocumentRequestObject) (ExportWrittenDocumentResponseObject, error) {
	got, err := s.GetWrittenDocument(ctx, GetWrittenDocumentRequestObject{DocumentId: r.DocumentId})
	if err != nil {
		return nil, err
	}
	d := WrittenDocument(got.(GetWrittenDocument200JSONResponse))
	raw, err := docx.Make(documentFile(d, r.Params.Sources != nil && *r.Params.Sources))
	if err != nil {
		return nil, err
	}
	body, size, name, err := s.logged(ctx, d.MatterId, "written_document", &r.DocumentId, "word", "docx", raw)
	if err != nil {
		return nil, err
	}
	return ExportWrittenDocument200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportWrittenDocument200ResponseHeaders{ContentDisposition: &name}}, nil
}

// documentFile is the document as a Word file. The working copy also shows what is
// still to be checked and numbers the sources. A document that is not ready says so
// either way, because a file is easily sent on.
func documentFile(d WrittenDocument, working bool) docx.Draft {
	out, numbers := docx.Draft{Title: d.Summary.Title}, map[string]int{}
	kinds := map[WrittenBlockKind]docx.BlockKind{"paragraph": docx.Plain, "heading": docx.Heading, "numbered": docx.Numbered, "bullet": docx.Bullet}
	for _, b := range d.Blocks {
		var runs []docx.Run
		if working && b.State == written.Check && !b.Confirmed {
			runs = append(runs, docx.Run{Text: "[Check this] ", Bold: true})
		}
		on := func(b *bool) bool { return b != nil && *b }
		for _, r := range b.Runs {
			runs = append(runs, docx.Run{Text: r.Text, Bold: on(r.Bold), Italic: on(r.Italic), Underline: on(r.Underline)})
		}
		if working {
			seen := map[int]bool{}
			for _, from := range b.Sources {
				line := sourceLine(from)
				if numbers[line] == 0 {
					out.Sources = append(out.Sources, line)
					numbers[line] = len(out.Sources)
				}
				if n := numbers[line]; !seen[n] {
					seen[n] = true
					runs = append(runs, docx.Run{Text: fmt.Sprintf(" [%d]", n)})
				}
			}
		}
		out.Body = append(out.Body, docx.Block{Kind: kinds[b.Kind], Level: b.Level, Runs: runs})
	}
	if !d.Summary.Ready {
		out.NotReady = "Draft, not ready."
		if d.Summary.Open > 0 {
			out.NotReady += fmt.Sprintf(" Places a lawyer still has to settle: %d.", d.Summary.Open)
		}
	}
	return out
}

// fileWord is how an export's kind stands in the name of its file.
func fileWord(what string) string { return strings.ReplaceAll(what, "_", "-") }
