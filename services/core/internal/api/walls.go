package api

import (
	"context"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *server) ListWalls(ctx context.Context, _ ListWallsRequestObject) (ListWallsResponseObject, error) {
	var out []Wall
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, person, team, who, client, matter, target, client_name, reason, created_at, created_by FROM core.list_walls()`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w Wall, err error) {
			return w, row.Scan(&w.Id, &w.PersonId, &w.GroupId, &w.Who, &w.ClientId, &w.MatterId, &w.Target, &w.ClientName, &w.Reason, &w.CreatedAt, &w.CreatedBy)
		})
		return err
	})
	return ListWalls200JSONResponse{Walls: out}, err
}

func (s *server) AddWall(ctx context.Context, r AddWallRequestObject) (AddWallResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil {
		return nil, err
	}
	b := r.Body
	reason, err := clean(&b.Reason, 500, true)
	if err != nil || b.Id == uuid.Nil || (b.PersonId == nil) == (b.GroupId == nil) || (b.ClientId == nil) == (b.MatterId == nil) {
		return nil, errInvalid
	}
	return AddWall204Response{}, s.change(ctx, `SELECT core.add_wall($1,$2,$3,$4,$5,$6)`, b.Id, b.PersonId, b.GroupId, b.ClientId, b.MatterId, reason)
}

func (s *server) LiftWall(ctx context.Context, r LiftWallRequestObject) (LiftWallResponseObject, error) {
	return LiftWall204Response{}, s.change(ctx, `SELECT core.lift_wall($1)`, r.WallId)
}

func (s *server) FindWallTargets(ctx context.Context, r FindWallTargetsRequestObject) (FindWallTargetsResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil {
		return nil, err
	}
	name, err := clean(&r.Params.Name, 200, true)
	if err != nil || utf8.RuneCountInString(name) < 2 {
		return nil, errInvalid
	}
	var out []WallTarget
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT client, matter, name, client_name FROM core.wall_targets($1)`, name)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w WallTarget, err error) {
			return w, row.Scan(&w.ClientId, &w.MatterId, &w.Name, &w.ClientName)
		})
		return err
	})
	return FindWallTargets200JSONResponse{Targets: out}, err
}
