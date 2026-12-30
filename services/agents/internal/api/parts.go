package api

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
)

func (s *server) GetPart(ctx context.Context, r GetPartRequestObject) (GetPartResponseObject, error) {
	out := PartDetail{Id: r.PartId, Versions: []PartVersion{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT p.task_id, t.thread_id, p.matter_id, p.title, p.covers, p.current FROM agents.task_parts p JOIN agents.tasks t ON t.id=p.task_id WHERE p.id=$1`, r.PartId).
			Scan(&out.TaskId, &out.ThreadId, &out.MatterId, &out.Title, &out.Covers, &out.Current); err != nil {
			return err
		}
		// A question that never reached Temporal must not look busy for ever.
		rows, err := tx.Query(ctx, `SELECT v.id, v.kind, v.asked, CASE WHEN v.status='queued' AND v.kind<>'first' AND v.created_at < now()-interval '30 minutes' THEN 'failed' ELSE v.status END, v.removed, v.created_at,
			coalesce((SELECT jsonb_agg(jsonb_build_object('text',x.body,'sources',x.sources,'warning',nullif(x.warning,'')) ORDER BY x.number) FROM agents.part_points x WHERE x.version_id=v.id),'[]')
			FROM agents.part_versions v WHERE v.part_id=$1 ORDER BY v.created_at, v.id LIMIT 100`, r.PartId)
		if err != nil {
			return err
		}
		out.Versions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (v PartVersion, err error) {
			var raw []byte
			if err := row.Scan(&v.Id, &v.Kind, &v.Asked, &v.Status, &v.Removed, &v.CreatedAt, &raw); err != nil {
				return v, err
			}
			return v, json.Unmarshal(raw, &v.Points)
		})
		return err
	})
	return GetPart200JSONResponse(out), err
}

func (s *server) AskPart(ctx context.Context, r AskPartRequestObject) (AskPartResponseObject, error) {
	asked, err := text(r.Body.Text, 1000)
	if err != nil || r.Body.Id == uuid.Nil || r.Body.Kind != "question" && r.Body.Kind != "improve" {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	var matter uuid.UUID
	busy := false
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT p.matter_id, EXISTS (SELECT 1 FROM agents.part_versions v WHERE v.part_id=p.id AND v.id<>$2 AND v.status IN ('queued','working') AND v.created_at > now()-interval '30 minutes')
			FROM agents.task_parts p WHERE p.id=$1 AND core.can_edit(p.matter_id)`, r.PartId, r.Body.Id).Scan(&matter, &busy)
	}); err != nil {
		return nil, err
	}
	if busy {
		return nil, errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), MatterId: matter.String(), Kind: "part"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.part_versions (id,firm_id,matter_id,part_id,kind,asked,asked_by) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (id) DO NOTHING`, r.Body.Id, who.FirmID(), matter, r.PartId, r.Body.Kind, asked, who.PersonID())
		return err
	}); err != nil {
		return nil, err
	}
	return AskPart202Response{}, s.Jobs.AskPart(ctx, r.Body.Id)
}

func (s *server) ListWork(ctx context.Context, r ListWorkRequestObject) (ListWorkResponseObject, error) {
	out := WorkList{Work: []WorkItem{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT t.id, t.thread_id, t.body, t.created_at, t.status, extract(epoch FROM coalesce(t.waiting_since, t.finished_at, clock_timestamp())-t.created_at-t.waited)::int,
			(SELECT count(*) FROM agents.steps s WHERE s.task_id=t.id AND s.tool NOT IN ('update_plan','ask_lawyer','propose_table','propose_draft','propose_contract_review','propose_plan')),
			(SELECT count(*) FROM agents.task_parts p WHERE p.task_id=t.id),
			(SELECT count(*) FROM agents.task_parts p JOIN agents.part_versions v ON v.id=p.id WHERE p.task_id=t.id AND v.status NOT IN ('queued','working'))
			FROM agents.tasks t WHERE t.matter_id=$1 ORDER BY t.created_at DESC LIMIT 50`, r.MatterId)
		if err != nil {
			return err
		}
		out.Work, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (w WorkItem, err error) {
			return w, row.Scan(&w.Id, &w.ThreadId, &w.Text, &w.CreatedAt, &w.Status, &w.Seconds, &w.Steps, &w.Parts, &w.PartsOver)
		})
		return err
	})
	return ListWork200JSONResponse(out), err
}
