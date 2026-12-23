package api

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/recipes"
)

var tableSpace = uuid.MustParse("6c0a7c52-0c1f-4b5e-9a3e-2f8f2d1b7a44")

func (s *server) SuggestColumns(context.Context, SuggestColumnsRequestObject) (SuggestColumnsResponseObject, error) {
	l := s.Table.Limits
	out := TableSuggestions{ByKind: map[string][]ColumnQuestion{}, Files: l.Files, Columns: l.Columns, Cells: l.Cells}
	for kind, all := range s.Table.Suggestions {
		for _, q := range all {
			out.ByKind[kind] = append(out.ByKind[kind], ColumnQuestion{Title: q.Title, Question: q.Question, Kind: ColumnKind(q.Kind)})
		}
	}
	return SuggestColumns200JSONResponse(out), nil
}

const tableCounts = `(SELECT count(*) FROM agents.table_cells x WHERE x.table_id=t.id), (SELECT count(*) FROM agents.table_cells x WHERE x.table_id=t.id AND x.status NOT IN ('queued','reading')),
	(SELECT count(*) FROM agents.table_cells x WHERE x.table_id=t.id AND x.status IN ('check','failed','stopped') AND x.review='open'),
	EXISTS (SELECT 1 FROM agents.table_fills f WHERE f.table_id=t.id AND f.status='working')`

func (s *server) ListTables(ctx context.Context, r ListTablesRequestObject) (ListTablesResponseObject, error) {
	out := TableList{Tables: []TableSummary{}}
	// Access is checked on the main database; the list may come from a reader that lags.
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error { return visible(ctx, tx, r.MatterId) }); err != nil {
		return nil, err
	}
	err := s.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT t.id, t.title, t.created_at, (SELECT count(*) FROM agents.table_rows x WHERE x.table_id=t.id), (SELECT count(*) FROM agents.table_columns x WHERE x.table_id=t.id), `+tableCounts+`
			FROM agents.tables t WHERE t.matter_id=$1 ORDER BY t.created_at DESC LIMIT 100`, r.MatterId)
		if err != nil {
			return err
		}
		out.Tables, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t TableSummary, err error) {
			return t, row.Scan(&t.Id, &t.Title, &t.CreatedAt, &t.Files, &t.Columns, &t.Cells, &t.Read, &t.ToCheck, &t.Working)
		})
		return err
	})
	return ListTables200JSONResponse(out), err
}

func (s *server) GetTable(ctx context.Context, r GetTableRequestObject) (GetTableResponseObject, error) {
	out := Table{Id: r.TableId, Columns: []TableColumn{}, Rows: []TableRow{}, Cells: []Cell{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT t.matter_id, t.title, t.created_at, EXISTS (SELECT 1 FROM agents.table_fills f WHERE f.table_id=t.id AND f.status='working') FROM agents.tables t WHERE t.id=$1`, r.TableId).
			Scan(&out.MatterId, &out.Title, &out.CreatedAt, &out.Working); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, title, question, kind, choices FROM agents.table_columns WHERE table_id=$1 ORDER BY position`, r.TableId)
		if err != nil {
			return err
		}
		if out.Columns, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c TableColumn, err error) {
			return c, row.Scan(&c.Id, &c.Title, &c.Question, &c.Kind, &c.Choices)
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT file_id, name, pages FROM agents.table_rows WHERE table_id=$1 ORDER BY position`, r.TableId); err != nil {
			return err
		}
		if out.Rows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x TableRow, err error) {
			return x, row.Scan(&x.FileId, &x.Name, &x.Pages)
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, cellSQL+`WHERE table_id=$1 ORDER BY position`, r.TableId); err != nil {
			return err
		}
		out.Cells, err = pgx.CollectRows(rows, scanCell)
		return err
	})
	return GetTable200JSONResponse(out), err
}

const cellSQL = `SELECT id, column_id, file_id, status, answer, value, edited, review='confirmed' FROM agents.table_cells `

func scanCell(row pgx.CollectableRow) (c Cell, err error) {
	return c, row.Scan(&c.Id, &c.ColumnId, &c.FileId, &c.Status, &c.Answer, &c.Value, &c.Edited, &c.Confirmed)
}

// columns checks what a person typed. Each kind has its own rule in the database too.
func (s *server) columns(in []ColumnQuestion) ([]recipes.Question, error) {
	out := []recipes.Question{}
	for _, c := range in {
		title, e1 := text(c.Title, 80)
		question, e2 := text(c.Question, 500)
		q := recipes.Question{Title: title, Question: question, Kind: string(c.Kind), Choices: []string{}}
		if e1 != nil || e2 != nil {
			return nil, errInvalid
		}
		switch c.Kind {
		case "text", "yes_no", "date", "amount":
		case "choice":
			if c.Choices == nil || len(*c.Choices) < 2 || len(*c.Choices) > 8 {
				return nil, errInvalid
			}
			seen := map[string]bool{}
			for _, x := range *c.Choices {
				x, err := text(x, 60)
				if err != nil || seen[strings.ToLower(x)] {
					return nil, errInvalid
				}
				seen[strings.ToLower(x)] = true
				q.Choices = append(q.Choices, x)
			}
		default:
			return nil, errInvalid
		}
		out = append(out, q)
	}
	return out, nil
}

// files picks the chosen files among those this person can read in the matter.
func (s *server) files(ctx context.Context, matter uuid.UUID, want *[]uuid.UUID, all bool) ([]*corepb.ReadyFile, error) {
	if !all && (want == nil || len(*want) == 0) {
		return nil, nil
	}
	r, err := s.Core.ListReadyFiles(authz.Pass(ctx, authz.From(ctx)), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return nil, err
	}
	if want == nil || len(*want) == 0 {
		return r.Files, nil
	}
	byID := map[string]*corepb.ReadyFile{}
	for _, d := range r.Files {
		byID[d.Id] = d
	}
	out := []*corepb.ReadyFile{}
	for _, id := range *want {
		d := byID[id.String()]
		if d == nil {
			return nil, errGone
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *server) CreateTable(ctx context.Context, r CreateTableRequestObject) (CreateTableResponseObject, error) {
	title, err := text(r.Body.Title, 120)
	if err != nil || r.Body.Id == uuid.Nil || len(r.Body.Columns) == 0 {
		return nil, errInvalid
	}
	return CreateTable202Response{}, s.fill(ctx, r.MatterId, r.Body.Id, r.Body.Id, title, r.Body.Columns, r.Body.FileIds)
}

func (s *server) GrowTable(ctx context.Context, r GrowTableRequestObject) (GrowTableResponseObject, error) {
	if r.Body.Id == uuid.Nil || r.Body.Id == r.TableId {
		return nil, errInvalid
	}
	var matter uuid.UUID
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT matter_id FROM agents.tables WHERE id=$1 AND core.can_edit(matter_id)`, r.TableId).Scan(&matter)
	}); err != nil {
		return nil, err
	}
	columns := []ColumnQuestion{}
	if r.Body.Columns != nil {
		columns = *r.Body.Columns
	}
	return GrowTable202Response{}, s.fill(ctx, matter, r.TableId, r.Body.Id, "", columns, r.Body.FileIds)
}

// fill makes the cells that are missing and starts reading them. A title means a
// new table. Every ID comes from the request's own, so sending it twice does it once.
func (s *server) fill(ctx context.Context, matter, table, fill uuid.UUID, title string, asked []ColumnQuestion, documents *[]uuid.UUID) error {
	who := authz.From(ctx)
	// First of all: a matter this person cannot edit is "not found", whatever else
	// is wrong with the request.
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, matter).Scan(&one)
	}); err != nil {
		return err
	}
	columns, err := s.columns(asked)
	if err != nil {
		return err
	}
	files, err := s.files(ctx, matter, documents, title != "")
	if err != nil {
		return err
	}
	if title != "" && len(files) == 0 {
		return errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: fill.String(), MatterId: matter.String(), Kind: "table"}); err != nil {
		return err
	}
	made := 0
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if title != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.tables (id,firm_id,matter_id,title,recipe_version,started_by) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (id) DO NOTHING`, table, who.FirmID(), matter, title, s.Table.Version, who.PersonID()); err != nil {
				return err
			}
		}
		// Two people who add to one table at the same time take turns.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, table); err != nil {
			return err
		}
		new, err := tx.Exec(ctx, `INSERT INTO agents.table_fills (id,firm_id,matter_id,table_id,started_by) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, fill, who.FirmID(), matter, table, who.PersonID())
		if err != nil {
			return err
		}
		if new.RowsAffected() == 0 { // the same request again
			return tx.QueryRow(ctx, `SELECT count(*) FROM agents.table_cells WHERE fill_id=$1`, fill).Scan(&made)
		}
		for i, c := range columns {
			id := uuid.NewSHA1(tableSpace, []byte(fmt.Sprintf("%s|column|%d", fill, i)))
			if _, err := tx.Exec(ctx, `INSERT INTO agents.table_columns (id,firm_id,matter_id,table_id,position,title,question,kind,choices)
				SELECT $1,$2,$3,$4,coalesce(max(position),-1)+1,$5,$6,$7,$8 FROM agents.table_columns WHERE table_id=$4`, id, who.FirmID(), matter, table, c.Title, c.Question, c.Kind, c.Choices); err != nil {
				return err
			}
		}
		for _, d := range files {
			unread := []string{}
			for _, p := range d.UnreadPages {
				unread = append(unread, fmt.Sprint(p))
			}
			if _, err := tx.Exec(ctx, `INSERT INTO agents.table_rows (table_id,firm_id,matter_id,file_id,position,name,pages,unread)
				SELECT $1,$2,$3,$4,coalesce(max(position),-1)+1,$5,$6,$7 FROM agents.table_rows WHERE table_id=$1 ON CONFLICT DO NOTHING`, table, who.FirmID(), matter, d.Id, d.Name, d.Pages, strings.Join(unread, ", ")); err != nil {
				return err
			}
		}
		var columnCount, rowCount int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM agents.table_columns WHERE table_id=$1), (SELECT count(*) FROM agents.table_rows WHERE table_id=$1)`, table).Scan(&columnCount, &rowCount); err != nil {
			return err
		}
		if l := s.Table.Limits; columnCount > l.Columns || rowCount > l.Files || columnCount*rowCount > l.Cells {
			return errInvalid
		}
		cells, err := tx.Exec(ctx, `INSERT INTO agents.table_cells (id,firm_id,matter_id,table_id,column_id,file_id,fill_id,position)
			SELECT md5(c.id::text||r.file_id::text)::uuid, $2, $3, $1, c.id, r.file_id, $4, r.position*100+c.position FROM agents.table_columns c JOIN agents.table_rows r ON r.table_id=c.table_id
			WHERE c.table_id=$1 ON CONFLICT (column_id, file_id) DO NOTHING`, table, who.FirmID(), matter, fill)
		if err != nil {
			return err
		}
		made = int(cells.RowsAffected())
		if len(columns) == 0 && len(files) == 0 { // try again what did not finish
			again, err := tx.Exec(ctx, `UPDATE agents.table_cells x SET fill_id=$2, status='queued', note='' WHERE x.table_id=$1 AND x.status IN ('failed','stopped') AND x.review='open'
				AND (SELECT c.allowed IS DISTINCT FROM false FROM agents.table_columns c WHERE c.id=x.column_id)`, table, fill)
			if err != nil {
				return err
			}
			made += int(again.RowsAffected())
		}
		if made == 0 {
			_, err = tx.Exec(ctx, `UPDATE agents.table_fills SET status='done', finished_at=now() WHERE id=$1`, fill)
		}
		return err
	}); err != nil || made == 0 {
		return err
	}
	return s.Jobs.FillTable(ctx, fill, s.Table.Limits.Parallel)
}

func (s *server) StopTable(ctx context.Context, r StopTableRequestObject) (StopTableResponseObject, error) {
	var working []uuid.UUID
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.tables WHERE id=$1 AND core.can_edit(matter_id)`, r.TableId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM agents.table_fills WHERE table_id=$1 AND status='working'`, r.TableId)
		if err != nil {
			return err
		}
		working, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		return nil, err
	}
	for _, id := range working {
		if err := s.Jobs.StopTable(ctx, id); err != nil {
			return nil, err
		}
	}
	return StopTable202Response{}, nil
}

func (s *server) GetCell(ctx context.Context, r GetCellRequestObject) (GetCellResponseObject, error) {
	out := CellDetail{Points: []CellPoint{}, Edits: []CellEdit{}}
	who := authz.From(ctx)
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, cellSQL+`WHERE id=$1`, r.CellId)
		if err != nil {
			return err
		}
		if out.Cell, err = pgx.CollectExactlyOneRow(rows, scanCell); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT note, removed FROM agents.table_cells WHERE id=$1`, r.CellId).Scan(&out.Note, &out.Removed); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT answer, quote, passage_id::text, page FROM agents.cell_points WHERE cell_id=$1 ORDER BY number LIMIT 50`, r.CellId); err != nil {
			return err
		}
		if out.Points, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p CellPoint, err error) {
			return p, row.Scan(&p.Answer, &p.Quote, &p.PassageId, &p.Page)
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT action, text, made_by=$2, made_at FROM agents.cell_edits WHERE cell_id=$1 ORDER BY id DESC LIMIT 50`, r.CellId, who.PersonID()); err != nil {
			return err
		}
		out.Edits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (e CellEdit, err error) {
			return e, row.Scan(&e.Action, &e.Text, &e.Mine, &e.At)
		})
		return err
	})
	return GetCell200JSONResponse(out), err
}

func (s *server) ReviewCell(ctx context.Context, request ReviewCellRequestObject) (ReviewCellResponseObject, error) {
	var edited *string
	words := ""
	switch request.Body.Action {
	case "confirmed", "reopened":
	case "corrected":
		if request.Body.Text == nil {
			return nil, errInvalid
		}
		w, err := text(*request.Body.Text, 2000)
		if err != nil {
			return nil, err
		}
		words, edited = w, &w
	default:
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return ReviewCell204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		var state string
		if err := tx.QueryRow(ctx, `SELECT matter_id, status FROM agents.table_cells WHERE id=$1 AND core.can_edit(matter_id) FOR UPDATE`, request.CellId).Scan(&matter, &state); err != nil {
			return err
		}
		// A cell that is being read, or that was not read, has nothing to confirm.
		// A lawyer may always write the answer.
		if state == "queued" || state == "reading" || request.Body.Action == "confirmed" && (state == "failed" || state == "stopped") {
			return errInvalid
		}
		q, args := `UPDATE agents.table_cells SET review='confirmed', reviewed_by=$2, reviewed_at=now(), edited=coalesce($3,edited) WHERE id=$1`, []any{request.CellId, who.PersonID(), edited}
		if request.Body.Action == "reopened" {
			q, args = `UPDATE agents.table_cells SET review='open', reviewed_by=NULL, reviewed_at=NULL, edited=NULL WHERE id=$1`, args[:1]
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.cell_edits (cell_id,firm_id,matter_id,action,text,made_by) VALUES ($1,$2,$3,$4,$5,$6)`, request.CellId, who.FirmID(), matter, request.Body.Action, words, who.PersonID()); err != nil {
			return err
		}
		var table uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT table_id FROM agents.table_cells WHERE id=$1`, request.CellId).Scan(&table); err != nil {
			return err
		}
		return decided(ctx, tx, matter, "cell", request.CellId, string(request.Body.Action), &table)
	})
}
