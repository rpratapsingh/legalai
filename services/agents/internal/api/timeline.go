package api

import (
	"context"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// topics say what a date is about from the words of its sentence, so a lawyer
// can show one kind only on the timeline. The first that fits wins. Our code
// decides it; nothing here is a model's view.
var topics = []struct {
	topic Topic
	words *regexp.Regexp
}{
	{Payment, regexp.MustCompile(`(?i)\b(paid|pay|payment|payable|amount|rs\.?|rupees|invoice|price|refund|deposit)\b|₹`)},
	{Hearing, regexp.MustCompile(`(?i)\b(hearing|court|tribunal|listed|adjourned|order|judgment|petition|suit|filed)\b`)},
	{Notice, regexp.MustCompile(`(?i)\b(notice|letter|reply|replied|wrote|e-?mail|legal notice)\b`)},
	{Delivery, regexp.MustCompile(`(?i)\b(deliver|delivered|delivery|dispatched|shipped|goods|received|supplied)\b`)},
	{Agreement, regexp.MustCompile(`(?i)\b(agreement|contract|signed|executed|lease|deed|terms)\b`)},
}

func topicOf(sentence string) Topic {
	for _, t := range topics {
		if t.words.MatchString(sentence) {
			return t.topic
		}
	}
	return Other
}

func (s *server) addedDates(ctx context.Context, tx pgx.Tx, matter uuid.UUID) ([]AddedDate, error) {
	rows, err := tx.Query(ctx, `SELECT id, day, sentence, added_by = core.me(), added_at FROM agents.added_dates WHERE matter_id=$1 ORDER BY day, added_at, id`, matter)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (d AddedDate, err error) {
		var day time.Time
		err = row.Scan(&d.Id, &day, &d.Sentence, &d.Mine, &d.AddedAt)
		d.Day, d.Topic = day.Format(time.DateOnly), topicOf(d.Sentence)
		return d, err
	})
}

// AddDate keeps a date the lawyer adds. It is theirs, and never found in a file.
func (s *server) AddDate(ctx context.Context, r AddDateRequestObject) (AddDateResponseObject, error) {
	day, err := time.Parse(time.DateOnly, r.Body.Day)
	words, bad := text(r.Body.Sentence, 500)
	if err != nil || bad != nil || r.Body.Id == uuid.Nil || day.Year() < 1900 || day.Year() > 2200 {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return AddDate204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO agents.added_dates (id,firm_id,matter_id,day,sentence,added_by) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			r.Body.Id, who.FirmID(), r.MatterId, day, words, who.PersonID())
		return err
	})
}

func (s *server) RemoveAddedDate(ctx context.Context, r RemoveAddedDateRequestObject) (RemoveAddedDateResponseObject, error) {
	return RemoveAddedDate204Response{}, s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `DELETE FROM agents.added_dates WHERE id=$1`, r.ItemId)
		if err == nil && done.RowsAffected() != 1 {
			err = errGone // not there, or not an editor
		}
		return err
	})
}
