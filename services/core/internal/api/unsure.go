package api

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
)

// ListReadings gives the lines whose figures were read differently the second
// time. A file in the trash is left out, by the rules on core.files.
func (s *server) ListReadings(ctx context.Context, r ListReadingsRequestObject) (ListReadingsResponseObject, error) {
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	out := ReadingList{Readings: []UnsureReading{}}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.readings_to_check c JOIN core.files f ON f.firm_id = c.firm_id AND f.id = c.file_id
			WHERE c.matter_id = $1 AND c.decision = ''`, r.MatterId).Scan(&out.Open); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT c.id, c.file_id, f.name, c.page, c.read_as, c.second, CASE c.decision WHEN '' THEN 'open' ELSE c.decision END, c.corrected, c.used
			FROM core.readings_to_check c JOIN core.files f ON f.firm_id = c.firm_id AND f.id = c.file_id
			WHERE c.matter_id = $1 ORDER BY c.decision <> '', c.decided_at DESC, f.name, c.file_id, c.page, c.id LIMIT 500`, r.MatterId)
		if err != nil {
			return err
		}
		out.Readings, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (u UnsureReading, err error) {
			return u, row.Scan(&u.Id, &u.FileId, &u.FileName, &u.Page, &u.ReadAs, &u.Second, &u.Decision, &u.Corrected, &u.Used)
		})
		return err
	})
	return ListReadings200JSONResponse(out), err
}

// DecideReading keeps what a lawyer says a line reads. The passages that search
// and answers use are changed first: if that fails, nothing is decided and the
// lawyer can try again.
func (s *server) DecideReading(ctx context.Context, req DecideReadingRequestObject) (DecideReadingResponseObject, error) {
	decision, words := req.Body.Decision, ""
	if !decision.Valid() || (decision == Corrected) != (req.Body.Corrected != nil) {
		return nil, errInvalid
	}
	if req.Body.Corrected != nil {
		var err error
		if words, err = clean(req.Body.Corrected, 500, true); err != nil {
			return nil, err
		}
	}
	var file uuid.UUID
	var page int32
	var was, readAs string
	if err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT c.file_id, c.page, c.decision, c.read_as FROM core.readings_to_check c JOIN core.files f ON f.firm_id = c.firm_id AND f.id = c.file_id
			JOIN core.matters m ON m.firm_id = c.firm_id AND m.id = c.matter_id
			WHERE c.id = $1 AND c.matter_id = $2 AND m.status = 'active' AND core.can_edit(c.matter_id)`, req.ReadingId, req.MatterId).Scan(&file, &page, &was, &readAs)
	}); err != nil {
		return nil, err
	}
	used := true
	var sent []*spb.Correction
	touches := decision == Corrected || was == "corrected"
	if touches {
		others, err := s.corrections(ctx, file, page, req.ReadingId)
		if err != nil {
			return nil, err
		}
		if decision == Corrected {
			sent = append(sent, &spb.Correction{ReadAs: readAs, Corrected: words})
		}
		sent = append(sent, others...)
		applied, err := s.correct(ctx, req.MatterId, file, page, sent)
		if err != nil {
			return nil, err
		}
		used = decision != Corrected || len(applied) > 0 && applied[0]
	}
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		// The file first, so two decisions about one file cannot both count the other as open.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM core.files WHERE firm_id = core.my_firm() AND id = $1 FOR UPDATE`, file); err != nil {
			return err
		}
		stored := string(decision)
		if decision == Open {
			stored = ""
		}
		done, err := tx.Exec(ctx, `UPDATE core.readings_to_check SET decision = $2, corrected = $3, used = $4, decided_by = CASE WHEN $2 = '' THEN NULL ELSE core.me() END,
			decided_at = CASE WHEN $2 = '' THEN NULL ELSE now() END WHERE firm_id = core.my_firm() AND id = $1`, req.ReadingId, stored, words, used)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		// A file with as many doubts as we keep may have had more, so it stays partly checked.
		if _, err := tx.Exec(ctx, `UPDATE core.files SET figures = (SELECT CASE WHEN bool_or(decision = '') OR count(*) >= 200 THEN 'partly' ELSE 'checked' END
			FROM core.readings_to_check WHERE firm_id = core.my_firm() AND file_id = $1) WHERE firm_id = core.my_firm() AND id = $1`, file); err != nil {
			return err
		}
		return record(ctx, tx, req.MatterId, map[ReadingState]string{Open: "reading.reopened", Right: "reading.right", Corrected: "reading.corrected"}[decision], "file", file)
	}); err != nil {
		return nil, err
	}
	if touches { // someone may have corrected another line of this page meanwhile
		now, err := s.corrections(ctx, file, page, uuid.Nil)
		if err != nil {
			return nil, err
		}
		if !sameCorrections(now, sent) {
			if _, err := s.correct(ctx, req.MatterId, file, page, now); err != nil {
				return nil, err
			}
		}
	}
	return DecideReading204Response{}, nil
}

// corrections lists what lawyers corrected on a page, without one reading.
func (s *server) corrections(ctx context.Context, file uuid.UUID, page int32, without uuid.UUID) (out []*spb.Correction, err error) {
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT read_as, corrected FROM core.readings_to_check WHERE firm_id = core.my_firm() AND file_id = $1 AND page = $2 AND decision = 'corrected' AND id <> $3 ORDER BY id`, file, page, without)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*spb.Correction, error) {
			c := &spb.Correction{}
			return c, row.Scan(&c.ReadAs, &c.Corrected)
		})
		return err
	})
	return out, err
}

func (s *server) correct(ctx context.Context, matter, file uuid.UUID, page int32, all []*spb.Correction) ([]bool, error) {
	got, err := s.search.CorrectPage(authz.Pass(ctx, who(ctx)), &spb.CorrectPageRequest{MatterId: matter.String(), FileId: file.String(), Page: page, Corrections: all})
	if err != nil {
		return nil, err
	}
	return got.Applied, nil
}

func sameCorrections(a, b []*spb.Correction) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(x *spb.Correction) bool {
		return !slices.ContainsFunc(b, func(y *spb.Correction) bool { return x.ReadAs == y.ReadAs && x.Corrected == y.Corrected })
	})
}
