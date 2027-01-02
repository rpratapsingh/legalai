package api

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/agents/internal/relations"
)

// ListRelations says how the files of a matter belong together. Both files must be
// usable now: one in the trash keeps its relations, but nobody is led to it.
func (s *server) ListRelations(ctx context.Context, r ListRelationsRequestObject) (ListRelationsResponseObject, error) {
	var found []FileRelation
	out := FileRelationList{Relations: []FileRelation{}}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, from_file, to_file, kind, state, found_by, in_file, passage_id, page, quote FROM agents.file_relations
			WHERE matter_id=$1 AND ($2::uuid IS NULL OR $2 IN (from_file, to_file)) ORDER BY CASE state WHEN 'confirmed' THEN 0 WHEN 'exact' THEN 1 WHEN 'unclear' THEN 2 ELSE 3 END, created_at, id`, r.MatterId, r.Params.FileId)
		if err != nil {
			return err
		}
		if found, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x FileRelation, err error) {
			return x, row.Scan(&x.Id, &x.FromFile, &x.ToFile, &x.Kind, &x.State, &x.FoundBy, &x.InFile, &x.PassageId, &x.Page, &x.Quote)
		}); err != nil {
			return err
		}
		run := RelationRun{}
		err = tx.QueryRow(ctx, `SELECT r.id, CASE WHEN late THEN 'failed' ELSE r.status END, CASE WHEN late THEN 'This did not start. Start it again.' ELSE r.problem END, r.created_at,
			(SELECT count(*) FROM agents.relation_files f WHERE f.run_id=r.id), (SELECT count(*) FROM agents.relation_files f WHERE f.run_id=r.id AND f.status IN ('done','failed')),
			ARRAY(SELECT f.file_id FROM agents.relation_files f WHERE f.run_id=r.id AND f.status='failed' ORDER BY f.file_id)
			FROM (SELECT *, status='working' AND created_at < now()-interval '15 minutes' AND NOT EXISTS (SELECT 1 FROM agents.relation_files f WHERE f.run_id=relation_runs.id) AS late FROM agents.relation_runs) r
			WHERE r.matter_id=$1 ORDER BY r.created_at DESC LIMIT 1`, r.MatterId).Scan(&run.Id, &run.Status, &run.Problem, &run.CreatedAt, &run.Files, &run.FilesDone, &run.NotRead)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out.Run = &run
		return err
	}); err != nil {
		return nil, err
	}
	ready, err := s.usable(ctx, r.MatterId, len(found) > 0)
	if err != nil {
		return nil, err
	}
	for _, x := range found {
		_, from := ready[x.FromFile.String()]
		if _, to := ready[x.ToFile.String()]; from && to {
			out.Relations = append(out.Relations, x)
		}
	}
	return ListRelations200JSONResponse(out), nil
}

// FindRelations looks for them now, as an automatic round does after an upload.
func (s *server) FindRelations(ctx context.Context, r FindRelationsRequestObject) (FindRelationsResponseObject, error) {
	if r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who, busy := authz.From(ctx), false
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.relation_runs r WHERE matter_id=$1 AND status='working' AND id<>$2
			AND (created_at > now()-interval '15 minutes' OR EXISTS (SELECT 1 FROM agents.relation_files f WHERE f.run_id=r.id AND f.status IN ('queued','reading')))) WHERE core.can_edit($1)`, r.MatterId, r.Body.Id).Scan(&busy)
	}); err != nil {
		return nil, err
	}
	if busy {
		return nil, errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), MatterId: r.MatterId.String(), Kind: "relations"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.relation_runs (id,firm_id,matter_id,started_by,recipe_version) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, r.Body.Id, who.FirmID(), r.MatterId, who.PersonID(), s.Relations.Version)
		return err
	}); err != nil {
		return nil, err
	}
	return FindRelations202Response{}, s.Jobs.FindRelations(ctx, r.Body.Id, s.Relations.Limits.Parallel)
}

func (s *server) StopRelations(ctx context.Context, r StopRelationsRequestObject) (StopRelationsResponseObject, error) {
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM agents.relation_runs WHERE id=$1 AND core.can_edit(matter_id)`, r.RunId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return StopRelations202Response{}, s.Jobs.StopRelations(ctx, r.RunId)
}

// DecideRelation keeps what a lawyer says about a relation. Taking a decision back
// leaves it to be checked, also when it was exact: the next run may find so again.
func (s *server) DecideRelation(ctx context.Context, r DecideRelationRequestObject) (DecideRelationResponseObject, error) {
	state, ok := map[DecideRelationJSONBodyState]string{"confirmed": "confirmed", "dismissed": "dismissed", "open": "unclear"}[r.Body.State]
	if !ok {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return DecideRelation204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		var by string
		if err := tx.QueryRow(ctx, `SELECT matter_id, found_by FROM agents.file_relations WHERE id=$1 AND core.can_edit(matter_id)`, r.ItemId).Scan(&matter, &by); err != nil {
			return err
		}
		if by == "lawyer" && state == "unclear" {
			return errInvalid
		}
		if err := relations.Lock(ctx, tx, matter); err != nil {
			return err
		}
		var other bool // a lawyer has since said how these two belong together
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.file_relations a JOIN agents.file_relations b ON b.matter_id=a.matter_id AND b.id<>a.id AND b.state='confirmed'
			AND (b.from_file, b.to_file) IN ((a.from_file, a.to_file), (a.to_file, a.from_file)) WHERE a.id=$1)`, r.ItemId).Scan(&other); err != nil {
			return err
		}
		if other && state != "dismissed" {
			return errInvalid
		}
		if err := tx.QueryRow(ctx, `UPDATE agents.file_relations SET state=$2, decided_by=CASE WHEN $2<>'unclear' THEN $3::uuid END, decided_at=CASE WHEN $2<>'unclear' THEN now() END WHERE id=$1 RETURNING matter_id`,
			r.ItemId, state, who.PersonID()).Scan(&matter); err != nil {
			return err
		}
		return s.decided(ctx, matter, "relation", r.ItemId, again(string(r.Body.State)), nil)
	})
}

// AddRelation keeps a relation a lawyer knows of. Two files have one relation that
// counts, so what a run found for them makes way. What a lawyer confirmed does not.
func (s *server) AddRelation(ctx context.Context, request AddRelationRequestObject) (AddRelationResponseObject, error) {
	said := request.Body
	if said.Id == uuid.Nil || said.FromFile == said.ToFile || !said.Kind.Valid() {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, request.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	ready, err := s.usable(ctx, request.MatterId, true)
	if err != nil {
		return nil, err
	}
	for _, f := range []uuid.UUID{said.FromFile, said.ToFile} {
		if _, here := ready[f.String()]; !here {
			return nil, errGone // one of another matter is not found either
		}
	}
	return AddRelation204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := relations.Lock(ctx, tx, request.MatterId); err != nil {
			return err
		}
		var same *uuid.UUID // the same relation, found or decided before
		var sameState *string
		var other bool
		if err := tx.QueryRow(ctx, `SELECT (array_agg(id) FILTER (WHERE same))[1], (array_agg(state) FILTER (WHERE same))[1], coalesce(bool_or(state='confirmed' AND NOT same), false)
			FROM (SELECT id, state, from_file=$2 AND to_file=$3 AND kind=$4 AS same FROM agents.file_relations WHERE matter_id=$1 AND (from_file, to_file) IN (($2,$3),($3,$2)) ORDER BY state, id) x`,
			request.MatterId, said.FromFile, said.ToFile, said.Kind).Scan(&same, &sameState, &other); err != nil {
			return err
		}
		if other {
			return errInvalid
		}
		if sameState != nil && *sameState == "confirmed" { // sent twice
			return nil
		}
		item := said.Id
		if same != nil { // it keeps the words that say so
			item = *same
			if err := tx.QueryRow(ctx, `UPDATE agents.file_relations SET state='confirmed', decided_by=$2, decided_at=now() WHERE id=$1 RETURNING id`, item, who.PersonID()).Scan(&item); err != nil {
				return err
			}
		} else if err := tx.QueryRow(ctx, `INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,decided_by,decided_at) VALUES ($1,$2,$3,$4,$5,$6,'confirmed','lawyer',$7,now()) RETURNING id`,
			who.FirmID(), item, request.MatterId, said.FromFile, said.ToFile, said.Kind, who.PersonID()).Scan(&item); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM agents.file_relations WHERE matter_id=$1 AND state IN ('exact','unclear') AND (from_file, to_file) IN (($2,$3),($3,$2))`, request.MatterId, said.FromFile, said.ToFile); err != nil {
			return err
		}
		return s.decided(ctx, request.MatterId, "relation", item, "added", nil)
	})
}
