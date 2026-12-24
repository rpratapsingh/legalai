package api

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/usage"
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
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		var rest, restMatters UsageMore
		q := usage.Query{Month: month, People: searched(r.Params.People), PeoplePage: pageOf(r.Params.PeoplePage),
			Matters: searched(r.Params.Matters), MattersPage: pageOf(r.Params.MattersPage)}
		if err := usage.Report(ctx, tx, q, func(row usage.Row) error {
			l, more := UsageLine{Name: row.Name, Client: row.Client, Restricted: row.Restricted, Calls: row.Calls, Tokens: row.Tokens}, row.More
			switch row.By {
			case "person-found":
				out.PeopleFound, rest = more, UsageMore{Calls: l.Calls, Tokens: l.Tokens}
				out.MorePeople = &rest
			case "matter-found":
				out.MattersFound, restMatters = more, UsageMore{Calls: l.Calls, Tokens: l.Tokens}
				out.MoreMatters = &restMatters
			case "job":
				out.Jobs = append(out.Jobs, l)
				out.Tokens += l.Tokens
			case "person":
				out.People = append(out.People, l)
			default:
				if l.Restricted {
					l.Name = "Restricted matters"
				} else if l.Name == "" {
					l.Name = gone
				}
				out.Matters = append(out.Matters, l)
			}
			return nil
		}); err != nil {
			return err
		}
		// What matches but is not on this page; left out when that is nothing.
		if out.MorePeople != nil {
			if out.MorePeople.Count = out.PeopleFound - int64(len(out.People)); out.MorePeople.Count <= 0 {
				out.MorePeople = nil
			}
		}
		if out.MoreMatters != nil {
			named := int64(0)
			for _, m := range out.Matters {
				if !m.Restricted && m.Name != gone {
					named++
				}
			}
			if out.MoreMatters.Count = out.MattersFound - named; out.MoreMatters.Count <= 0 {
				out.MoreMatters = nil
			}
		}
		var err error
		out.Limit, out.ThisMonth, err = usage.ThisMonth(ctx, tx, time.Now())
		return err
	})
	return GetUsage200JSONResponse(out), err
}

func (s *server) SetUsageLimit(ctx context.Context, r SetUsageLimitRequestObject) (SetUsageLimitResponseObject, error) {
	return SetUsageLimit204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return usage.SetLimit(ctx, tx, r.Body.Tokens) })
}

// gone names the line for matters deleted since, and work outside any matter.
const gone = "Deleted matters and work outside a matter"

// searched is a search as typed, without the spaces around it.
func searched(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func pageOf(n *int) int {
	if n == nil || *n < 1 {
		return 1
	}
	return *n
}
