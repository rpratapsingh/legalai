package api

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ChangeAbout lets an editor put right what reading drew from a file: its title
// and its kind. The file keeps its own name. The change is logged as an edit.
func (s *server) ChangeAbout(ctx context.Context, r ChangeAboutRequestObject) (ChangeAboutResponseObject, error) {
	title := ""
	if r.Body.Title != nil {
		var err error
		if title, err = clean(r.Body.Title, 200, false); err != nil {
			return nil, err
		}
	}
	kind := ""
	if r.Body.DocType != nil {
		kind = string(*r.Body.DocType)
		if kind != "" && !r.Body.DocType.Valid() {
			return nil, errInvalid
		}
	}
	if r.Body.Title == nil && r.Body.DocType == nil {
		return nil, errInvalid
	}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `UPDATE core.files f SET title = CASE WHEN $3 THEN $4 ELSE title END, doc_type = CASE WHEN $5 THEN $6 ELSE doc_type END
			FROM core.matters m WHERE f.firm_id = core.my_firm() AND f.id = $1 AND f.matter_id = $2 AND m.firm_id = f.firm_id AND m.id = f.matter_id
			AND m.status = 'active' AND core.can_edit(f.matter_id)`, r.FileId, r.MatterId, r.Body.Title != nil, title, r.Body.DocType != nil, kind)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return record(ctx, tx, r.MatterId, "file.retitled", "file", r.FileId)
	})
	return ChangeAbout204Response{}, err
}

// FileSteps gives the time each step of a file's reading was first reached.
func (s *server) FileSteps(ctx context.Context, r FileStepsRequestObject) (FileStepsResponseObject, error) {
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	var out []Step
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.files WHERE id = $1 AND matter_id = $2`, r.FileId, r.MatterId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT step, at FROM core.file_steps WHERE file_id = $1 AND matter_id = $2 ORDER BY at, step`, r.FileId, r.MatterId)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (st Step, err error) {
			return st, row.Scan(&st.Step, &st.At)
		})
		return err
	})
	if out == nil {
		out = []Step{}
	}
	return FileSteps200JSONResponse{Steps: out}, err
}

// ReadingFeed is what happened to a matter's files, newest first, and how many
// are still being read. It names files only, never what they say.
func (s *server) ReadingFeed(ctx context.Context, r ReadingFeedRequestObject) (ReadingFeedResponseObject, error) {
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	out := ReadingFeed200JSONResponse{Items: []FeedItem{}}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.files WHERE matter_id = $1 AND status IN ('uploading','checking','reading','indexing')
			AND created_at > now() - interval '1 hour'`, r.MatterId).Scan(&out.Reading); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT f.id, f.name, f.title, s.step, s.at FROM core.file_steps s JOIN core.files f ON f.firm_id = s.firm_id AND f.id = s.file_id
			WHERE s.matter_id = $1 ORDER BY s.at DESC, f.id LIMIT 100`, r.MatterId)
		if err != nil {
			return err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (it FeedItem, err error) {
			return it, row.Scan(&it.FileId, &it.Name, &it.Title, &it.Step, &it.At)
		})
		return err
	})
	return out, err
}
