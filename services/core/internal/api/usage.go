package api

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *server) GetUsage(ctx context.Context, r GetUsageRequestObject) (GetUsageResponseObject, error) {
	month := time.Now().In(india)
	if r.Params.Month != nil {
		m, err := time.Parse("2006-01", *r.Params.Month)
		if err != nil {
			return nil, errInvalid
		}
		month = m
	}
	out := Usage{Month: month.Format("2006-01"), Jobs: []UsageLine{}, People: []UsageLine{}, Matters: []UsageLine{}}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT by, coalesce(name,''), coalesce(client,''), restricted, calls, tokens FROM core.read_usage($1)`, month.Format("2006-01")+"-01")
		if err != nil {
			return err
		}
		var by string
		var l UsageLine
		if _, err := pgx.ForEachRow(rows, []any{&by, &l.Name, &l.Client, &l.Restricted, &l.Calls, &l.Tokens}, func() error {
			switch by {
			case "job":
				out.Jobs = append(out.Jobs, l)
				out.Tokens += l.Tokens
			case "person":
				out.People = append(out.People, l)
			default:
				if l.Restricted {
					l.Name = "Restricted matters"
				} else if l.Name == "" {
					l.Name = "Deleted matters and work outside a matter"
				}
				out.Matters = append(out.Matters, l)
			}
			return nil
		}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT monthly_tokens, core.tokens_this_month() FROM core.firms`).Scan(&out.Limit, &out.ThisMonth)
	})
	return GetUsage200JSONResponse(out), err
}

func (s *server) SetUsageLimit(ctx context.Context, r SetUsageLimitRequestObject) (SetUsageLimitResponseObject, error) {
	return SetUsageLimit204Response{}, s.change(ctx, `SELECT core.set_usage_limit($1)`, r.Body.Tokens)
}
