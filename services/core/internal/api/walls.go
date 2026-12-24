package api

import (
	"context"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/control"
	"legalai.local/legalai/services/core/internal/people"
)

// admin answers not found unless the person asking is an admin, before anything
// is said about what is wrong with their request.
func (s *server) admin(ctx context.Context) error {
	return s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error { return people.Admin(ctx, tx) })
}

func (s *server) ListEthicalWalls(ctx context.Context, _ ListEthicalWallsRequestObject) (ListEthicalWallsResponseObject, error) {
	out := []EthicalWall{}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		walls, err := control.Walls(ctx, tx)
		for _, w := range walls {
			out = append(out, EthicalWall{Id: w.ID, PersonId: w.Person, GroupId: w.Group, Who: w.Who, ClientId: w.Client, MatterId: w.Matter,
				Target: w.Target, ClientName: w.ClientName, Reason: w.Reason, CreatedAt: w.CreatedAt, CreatedBy: w.CreatedBy})
		}
		return err
	})
	return ListEthicalWalls200JSONResponse{Walls: out}, err
}

func (s *server) AddEthicalWall(ctx context.Context, r AddEthicalWallRequestObject) (AddEthicalWallResponseObject, error) {
	if err := s.admin(ctx); err != nil {
		return nil, err
	}
	b := r.Body
	reason, err := clean(&b.Reason, 500, true)
	if err != nil || b.Id == uuid.Nil || (b.PersonId == nil) == (b.GroupId == nil) || (b.ClientId == nil) == (b.MatterId == nil) {
		return nil, errInvalid
	}
	return AddEthicalWall204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return control.AddWall(ctx, tx, control.NewWall{ID: b.Id, Person: b.PersonId, Group: b.GroupId, Client: b.ClientId, Matter: b.MatterId, Reason: reason})
	})
}

func (s *server) LiftEthicalWall(ctx context.Context, r LiftEthicalWallRequestObject) (LiftEthicalWallResponseObject, error) {
	return LiftEthicalWall204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return control.LiftWall(ctx, tx, r.WallId) })
}

func (s *server) FindEthicalWallTargets(ctx context.Context, r FindEthicalWallTargetsRequestObject) (FindEthicalWallTargetsResponseObject, error) {
	if err := s.admin(ctx); err != nil {
		return nil, err
	}
	name, err := clean(&r.Params.Name, 200, true)
	if err != nil || utf8.RuneCountInString(name) < 2 {
		return nil, errInvalid
	}
	out := []EthicalWallTarget{}
	err = s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		found, err := control.Targets(ctx, tx, name)
		for _, t := range found {
			out = append(out, EthicalWallTarget{ClientId: t.Client, MatterId: t.Matter, Name: t.Name, ClientName: t.ClientName})
		}
		return err
	})
	return FindEthicalWallTargets200JSONResponse{Targets: out}, err
}
