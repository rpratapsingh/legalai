package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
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
	found, err := list(ctx, s, func(row pgx.CollectableRow, d *Deletion) error {
		return row.Scan(&d.Held, &d.AskedBy, &d.AskedAt, &d.TrashDays)
	}, `SELECT held, asked_by, asked_at, trash_days FROM core.deletion_of($1)`, r.MatterId)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, pgx.ErrNoRows
	}
	return GetDeletion200JSONResponse(found[0]), nil
}

func (s *server) AskDeletion(ctx context.Context, r AskDeletionRequestObject) (AskDeletionResponseObject, error) {
	return AskDeletion204Response{}, s.change(ctx, `SELECT core.ask_deletion($1)`, r.MatterId)
}

func (s *server) WithdrawDeletion(ctx context.Context, r WithdrawDeletionRequestObject) (WithdrawDeletionResponseObject, error) {
	return WithdrawDeletion204Response{}, s.change(ctx, `SELECT core.withdraw_deletion($1)`, r.MatterId)
}

func (s *server) ListTrashedFiles(ctx context.Context, r ListTrashedFilesRequestObject) (ListTrashedFilesResponseObject, error) {
	out := FileTrash{}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matters WHERE id=$1`, r.MatterId).Scan(&one); err != nil {
			return err
		}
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
	return TrashFile204Response{}, s.change(ctx, `SELECT core.trash_file($1,$2)`, r.MatterId, r.FileId)
}

func (s *server) RestoreFile(ctx context.Context, r RestoreFileRequestObject) (RestoreFileResponseObject, error) {
	return RestoreFile204Response{}, s.change(ctx, `SELECT core.restore_file($1,$2)`, r.MatterId, r.FileId)
}

func (s *server) ListTrashedMatters(ctx context.Context, _ ListTrashedMattersRequestObject) (ListTrashedMattersResponseObject, error) {
	out, err := list(ctx, s, func(row pgx.CollectableRow, m *TrashedMatter) error {
		return row.Scan(&m.Id, &m.Name, &m.ClientName, &m.EraseAfter)
	},
		`SELECT matter, matter_name, client, erase_after FROM core.my_trash()`)
	return ListTrashedMatters200JSONResponse{Matters: out}, err
}

func (s *server) RestoreMatter(ctx context.Context, r RestoreMatterRequestObject) (RestoreMatterResponseObject, error) {
	return RestoreMatter204Response{}, s.change(ctx, `SELECT core.restore_matter($1)`, r.MatterId)
}

func (s *server) ListDeletions(ctx context.Context, _ ListDeletionsRequestObject) (ListDeletionsResponseObject, error) {
	all, err := list(ctx, s, func(row pgx.CollectableRow, d *DeletionRecord) error {
		return row.Scan(&d.Id, &d.State, &d.IsFile, &d.Matter, &d.Client, &d.AskedBy, &d.AskedAt, &d.Mine, &d.DecidedBy, &d.DecidedAt, &d.EraseAfter, &d.ErasedAt, &d.Held, &d.Counts)
	}, `SELECT id, state, is_file, matter, client, coalesce(asked_by,''), asked_at, mine, decided_by, decided_at, erase_after, erased_at, held, counts FROM core.list_deletions()`)
	if err != nil {
		return nil, err
	}
	out := DeletionList{Deletions: all}
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT trash_days FROM core.firms`).Scan(&out.TrashDays)
	})
	return ListDeletions200JSONResponse(out), err
}

func (s *server) DecideDeletion(ctx context.Context, r DecideDeletionRequestObject) (DecideDeletionResponseObject, error) {
	return DecideDeletion204Response{}, s.change(ctx, `SELECT core.decide_deletion($1,$2)`, r.DeletionId, r.Body.Approve)
}

func (s *server) SetTrashDays(ctx context.Context, r SetTrashDaysRequestObject) (SetTrashDaysResponseObject, error) {
	return SetTrashDays204Response{}, s.change(ctx, `SELECT core.set_trash_days($1)`, r.Body.Days)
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
