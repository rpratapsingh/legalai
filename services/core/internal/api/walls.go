package api

import (
	"context"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *server) ListEthicalWalls(ctx context.Context, _ ListEthicalWallsRequestObject) (ListEthicalWallsResponseObject, error) {
	var out []EthicalWall
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, person, team, who, client, matter, target, client_name, reason, created_at, created_by FROM core.list_walls()`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w EthicalWall, err error) {
			return w, row.Scan(&w.Id, &w.PersonId, &w.GroupId, &w.Who, &w.ClientId, &w.MatterId, &w.Target, &w.ClientName, &w.Reason, &w.CreatedAt, &w.CreatedBy)
		})
		return err
	})
	return ListEthicalWalls200JSONResponse{Walls: out}, err
}

func (s *server) AddEthicalWall(ctx context.Context, r AddEthicalWallRequestObject) (AddEthicalWallResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil {
		return nil, err
	}
	b := r.Body
	reason, err := clean(&b.Reason, 500, true)
	if err != nil || b.Id == uuid.Nil || (b.PersonId == nil) == (b.GroupId == nil) || (b.ClientId == nil) == (b.MatterId == nil) {
		return nil, errInvalid
	}
	return AddEthicalWall204Response{}, s.change(ctx, `SELECT core.add_wall($1,$2,$3,$4,$5,$6)`, b.Id, b.PersonId, b.GroupId, b.ClientId, b.MatterId, reason)
}

func (s *server) LiftEthicalWall(ctx context.Context, r LiftEthicalWallRequestObject) (LiftEthicalWallResponseObject, error) {
	return LiftEthicalWall204Response{}, s.change(ctx, `SELECT core.lift_wall($1)`, r.WallId)
}

func (s *server) FindEthicalWallTargets(ctx context.Context, r FindEthicalWallTargetsRequestObject) (FindEthicalWallTargetsResponseObject, error) {
	if err := s.change(ctx, `SELECT core.must_be_admin()`); err != nil {
		return nil, err
	}
	name, err := clean(&r.Params.Name, 200, true)
	if err != nil || utf8.RuneCountInString(name) < 2 {
		return nil, errInvalid
	}
	var out []EthicalWallTarget
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT client, matter, name, client_name FROM core.wall_targets($1)`, name)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w EthicalWallTarget, err error) {
			return w, row.Scan(&w.ClientId, &w.MatterId, &w.Name, &w.ClientName)
		})
		return err
	})
	return FindEthicalWallTargets200JSONResponse{Targets: out}, err
}
