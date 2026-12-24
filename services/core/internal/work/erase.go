package work

import (
	"context"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/firmdb"
)

// Eraser answers the job that erases what was approved. It takes no identity and
// gives none out. It runs as core_erase, a role that logs in as no one and that
// core becomes for each step: the database lets it start only what is due and
// not held, and remove only what is being erased (core.keep_erasing_rules,
// core.erasing_in). These steps used to be the functions core.due_deletions,
// start_erasing, count_erasing, finish_erasing and late_deletions.
type Eraser struct {
	pb.UnimplementedDeletionServiceServer
	DB *firmdb.DB
}

func (e *Eraser) do(ctx context.Context, what string, fn func(pgx.Tx) error) error {
	return rpcerr.Status(ctx, "erasing: "+what, e.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE core_erase`); err != nil {
			return err
		}
		return fn(tx)
	}))
}

func (e *Eraser) ListDue(ctx context.Context, _ *pb.ListDueRequest) (*pb.ListDueResponse, error) {
	out := &pb.ListDueResponse{}
	return out, e.do(ctx, "list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d.id::text FROM core.deletions d
			WHERE d.state = 'erasing' OR d.state = 'trash' AND d.erase_after <= now() AND NOT core.held(d.firm_id, d.client_id, d.matter_id)
			ORDER BY d.erase_after LIMIT 200`)
		if err != nil {
			return err
		}
		out.DeletionIds, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
}

func (e *Eraser) StartErasing(ctx context.Context, in *pb.StartErasingRequest) (*pb.StartErasingResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a deletion ID")
	}
	out := &pb.StartErasingResponse{}
	return out, e.do(ctx, "start", func(tx pgx.Tx) error {
		var firm, matter uuid.UUID
		var state string
		err := tx.QueryRow(ctx, `SELECT firm_id, matter_id, state FROM core.deletions WHERE id = $1`, id).Scan(&firm, &matter, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.ErrNotFound
		}
		if err != nil {
			return err
		}
		if state == "trash" {
			// The same locks as a change of the matter's access takes.
			if _, err := tx.Exec(ctx, `SELECT set_config('app.firm_id', $1, true)`, firm.String()); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT core.lock_for_change($1)`, matter); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE core.deletions d SET state = 'erasing' WHERE d.id = $1 AND d.state = 'trash' AND d.erase_after <= now()
				AND NOT core.held(d.firm_id, d.client_id, d.matter_id)`, id); err != nil {
				return err
			}
		}
		err = tx.QueryRow(ctx, `SELECT firm_id::text, matter_id::text, coalesce(file_id::text, '') FROM core.deletions WHERE id = $1 AND state = 'erasing'`, id).
			Scan(&out.FirmId, &out.MatterId, &out.FileId)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out.Started = err == nil
		return err
	})
}

func (e *Eraser) SaveCounts(ctx context.Context, in *pb.SaveCountsRequest) (*pb.SaveCountsResponse, error) {
	return &pb.SaveCountsResponse{}, e.do(ctx, "count", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.deletions SET counts = jsonb_build_object('passages', $2::bigint, 'stored', $3::bigint, 'work', $4::bigint)
			WHERE id = $1 AND state = 'erasing' AND counts = '{}'`, in.DeletionId, in.Passages, in.Stored, in.Work)
		return err
	})
}

func (e *Eraser) FinishErasing(ctx context.Context, in *pb.FinishErasingRequest) (*pb.FinishErasingResponse, error) {
	return &pb.FinishErasingResponse{}, e.do(ctx, "finish", func(tx pgx.Tx) error {
		return finish(ctx, tx, in.DeletionId)
	})
}

// finish removes the files, and for a whole matter its folders, work and the
// matter itself, then records that it is erased, in the name of whoever
// approved it. The same call again changes nothing.
func finish(ctx context.Context, tx pgx.Tx, deletion string) error {
	var firm, matter, by uuid.UUID
	var file *uuid.UUID
	var state string
	err := tx.QueryRow(ctx, `SELECT firm_id, matter_id, file_id, state, coalesce(decided_by, asked_by) FROM core.deletions WHERE id = $1 FOR UPDATE`, deletion).
		Scan(&firm, &matter, &file, &state, &by)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	if err != nil || state == "erased" {
		return err
	}
	if state != "erasing" {
		return rpcerr.ErrNotFound
	}
	done, err := tx.Exec(ctx, `DELETE FROM core.files WHERE firm_id = $1 AND matter_id = $2 AND ($3::uuid IS NULL OR id = $3)`, firm, matter, file)
	if err != nil {
		return err
	}
	if file == nil {
		for _, q := range []string{
			`UPDATE core.deletions SET state = 'restored' WHERE firm_id = $1 AND matter_id = $2 AND file_id IS NOT NULL AND state = 'trash'`, // gone with the matter
			`DELETE FROM core.folders WHERE firm_id = $1 AND matter_id = $2`,
			`DELETE FROM core.work WHERE firm_id = $1 AND matter_id = $2`,
			`DELETE FROM core.matters WHERE firm_id = $1 AND id = $2`,
		} {
			if _, err := tx.Exec(ctx, q, firm, matter); err != nil {
				return err
			}
		}
	}
	// The entry first: the log takes it only while the matter is being erased.
	action := "file.erased"
	if file == nil {
		action = "deletion.erased"
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id, person_id, matter_id, action) VALUES ($1, $2, $3, $4)`, firm, by, matter, action); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE core.deletions SET state = 'erased', erased_at = now(), counts = counts || jsonb_build_object('files', $2::bigint) WHERE id = $1`,
		deletion, done.RowsAffected())
	return err
}
