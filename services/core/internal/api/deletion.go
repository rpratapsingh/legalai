package api

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/deletion"
)

// list runs one of the database functions that decide who sees what.
func list[T any](ctx context.Context, s *server, scan func(pgx.CollectableRow, *T) error, query string, args ...any) (out []T, err error) {
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (one T, err error) { return one, scan(row, &one) })
		return err
	})
	return out, err
}

func (s *server) GetDeletion(ctx context.Context, r GetDeletionRequestObject) (GetDeletionResponseObject, error) {
	var d deletion.State
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var err error
		d, err = deletion.Of(ctx, tx, r.MatterId)
		return err
	}); err != nil {
		return nil, err
	}
	return GetDeletion200JSONResponse(Deletion{Held: d.Held, AskedBy: d.AskedBy, AskedAt: d.AskedAt, TrashDays: d.TrashDays}), nil
}

func (s *server) AskDeletion(ctx context.Context, r AskDeletionRequestObject) (AskDeletionResponseObject, error) {
	return AskDeletion204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.Ask(ctx, tx, r.MatterId) })
}

func (s *server) WithdrawDeletion(ctx context.Context, r WithdrawDeletionRequestObject) (WithdrawDeletionResponseObject, error) {
	return WithdrawDeletion204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.Withdraw(ctx, tx, r.MatterId) })
}

func (s *server) ListTrashedFiles(ctx context.Context, r ListTrashedFilesRequestObject) (ListTrashedFilesResponseObject, error) {
	out := FileTrash{}
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT file, name, who, trashed_at, erase_after FROM core.file_trash($1)`, r.MatterId)
		if err != nil {
			return err
		}
		out.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f TrashedFile, err error) {
			return f, row.Scan(&f.Id, &f.Name, &f.TrashedBy, &f.TrashedAt, &f.EraseAfter)
		})
		return err
	})
	return ListTrashedFiles200JSONResponse(out), err
}

func (s *server) TrashFile(ctx context.Context, r TrashFileRequestObject) (TrashFileResponseObject, error) {
	return TrashFile204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.TrashFile(ctx, tx, r.MatterId, r.FileId) })
}

func (s *server) RestoreFile(ctx context.Context, r RestoreFileRequestObject) (RestoreFileResponseObject, error) {
	return RestoreFile204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.RestoreFile(ctx, tx, r.MatterId, r.FileId) })
}

func (s *server) ListTrashedMatters(ctx context.Context, _ ListTrashedMattersRequestObject) (ListTrashedMattersResponseObject, error) {
	out := []TrashedMatter{}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		found, err := deletion.MyTrash(ctx, tx)
		for _, t := range found {
			out = append(out, TrashedMatter{Id: t.Matter, Name: t.Name, ClientName: t.Client, EraseAfter: t.EraseAfter})
		}
		return err
	})
	return ListTrashedMatters200JSONResponse{Matters: out}, err
}

func (s *server) RestoreMatter(ctx context.Context, r RestoreMatterRequestObject) (RestoreMatterResponseObject, error) {
	return RestoreMatter204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.RestoreMatter(ctx, tx, r.MatterId) })
}

func (s *server) ListDeletions(ctx context.Context, _ ListDeletionsRequestObject) (ListDeletionsResponseObject, error) {
	all := []DeletionRecord{}
	if err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		found, err := deletion.List(ctx, tx)
		for _, d := range found {
			r := DeletionRecord{Id: d.ID, State: DeletionRecordState(d.State), IsFile: d.IsFile, Matter: d.Matter, Client: d.Client, AskedBy: d.AskedBy, AskedAt: d.AskedAt,
				Mine: d.Mine, DecidedBy: d.DecidedBy, DecidedAt: d.DecidedAt, EraseAfter: d.EraseAfter, ErasedAt: d.ErasedAt, Held: d.Held}
			if err := json.Unmarshal(d.Counts, &r.Counts); err != nil {
				return err
			}
			all = append(all, r)
		}
		return err
	}); err != nil {
		return nil, err
	}
	out := DeletionList{Deletions: all}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT trash_days FROM core.firms`).Scan(&out.TrashDays)
	})
	return ListDeletions200JSONResponse(out), err
}

func (s *server) DecideDeletion(ctx context.Context, r DecideDeletionRequestObject) (DecideDeletionResponseObject, error) {
	return DecideDeletion204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.Decide(ctx, tx, r.DeletionId, r.Body.Approve) })
}

func (s *server) SetTrashDays(ctx context.Context, r SetTrashDaysRequestObject) (SetTrashDaysResponseObject, error) {
	return SetTrashDays204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return deletion.SetTrashDays(ctx, tx, r.Body.Days) })
}

func (s *server) ListLegalHolds(ctx context.Context, _ ListLegalHoldsRequestObject) (ListLegalHoldsResponseObject, error) {
	out, err := list(ctx, s, func(row pgx.CollectableRow, h *LegalHold) error {
		return row.Scan(&h.Id, &h.ClientId, &h.MatterId, &h.Name, &h.ClientName, &h.Reason, &h.PlacedBy, &h.PlacedAt, &h.LiftAskedBy, &h.Mine)
	}, `SELECT id, client_id, matter_id, name, client, reason, coalesce(placed_by,''), placed_at, lift_asked_by, mine FROM core.list_holds()`)
	return ListLegalHolds200JSONResponse{Holds: out}, err
}

func (s *server) PlaceLegalHold(ctx context.Context, r PlaceLegalHoldRequestObject) (PlaceLegalHoldResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil {
		return nil, err
	}
	b := r.Body
	reason, err := clean(&b.Reason, 500, true)
	if err != nil || b.Id == uuid.Nil || (b.ClientId == nil) == (b.MatterId == nil) {
		return nil, errInvalid
	}
	return PlaceLegalHold204Response{}, s.change(ctx, `SELECT core.place_hold($1,$2,$3,$4)`, b.Id, b.ClientId, b.MatterId, reason)
}

func (s *server) LiftLegalHold(ctx context.Context, r LiftLegalHoldRequestObject) (LiftLegalHoldResponseObject, error) {
	return LiftLegalHold204Response{}, s.change(ctx, `SELECT core.lift_hold($1)`, r.HoldId)
}
