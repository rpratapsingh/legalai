package api

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/matters"
)

// tidyDetails checks what a lawyer wrote about a matter. A field left out stays
// nil, so a change leaves it as it is.
func tidyDetails(goal, number, about, side *string, areas *[]string) (d matters.Details, err error) {
	keep := func(s *string, limit int) *string {
		if s == nil || err != nil {
			return nil
		}
		v, e := clean(s, limit, false)
		err = e
		return &v
	}
	d.Goal, d.Number, d.About, d.Side = keep(goal, 1000), keep(number, 100), keep(about, 2000), keep(side, 100)
	if areas != nil && err == nil {
		d.Areas = []string{}
		for _, a := range *areas {
			v, e := clean(&a, 60, false)
			if e != nil {
				return d, e
			}
			if v != "" && !slices.ContainsFunc(d.Areas, func(x string) bool { return strings.EqualFold(x, v) }) {
				d.Areas = append(d.Areas, v)
			}
		}
		if len(d.Areas) > 10 {
			return d, errInvalid
		}
	}
	return d, err
}

func (s *server) ChangeMatterDetails(ctx context.Context, r ChangeMatterDetailsRequestObject) (ChangeMatterDetailsResponseObject, error) {
	b := r.Body
	details, err := tidyDetails(b.ClientGoal, b.MatterNumber, b.Description, b.OurSide, b.PracticeAreas)
	var opposing, court, number *string
	for _, f := range []struct {
		in    *string
		out   **string
		limit int
	}{{b.OpposingParty, &opposing, 200}, {b.Court, &court, 200}, {b.CaseNumber, &number, 100}} {
		if f.in != nil && err == nil {
			var v string
			v, err = clean(f.in, f.limit, false)
			*f.out = &v
		}
	}
	if err != nil {
		return nil, err
	}
	return ChangeMatterDetails204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return matters.Change(ctx, tx, r.MatterId, opposing, court, number, details)
	})
}

// The firm's switches. Only an admin reads or changes them: the row rules let nobody
// else change the firm.
func (s *server) firmSwitch(ctx context.Context, query string) (on bool, err error) {
	return on, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, query+` FROM core.firms f JOIN core.people p ON p.firm_id = f.id AND p.id = core.me() AND p.is_admin WHERE f.id = core.my_firm()`).Scan(&on)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpcerr.ErrNotFound
		}
		return err
	})
}

func (s *server) setFirmSwitch(ctx context.Context, update, action, word string, on bool) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, update+` WHERE id = core.my_firm()`, on)
		if err != nil {
			return err
		}
		if done.RowsAffected() != 1 {
			return rpcerr.ErrNotFound
		}
		return activity.Note(ctx, tx, nil, action, map[string]any{word: on})
	})
}

// Work legalAI does by itself after files are added.
func (s *server) GetAutomaticWork(ctx context.Context, _ GetAutomaticWorkRequestObject) (GetAutomaticWorkResponseObject, error) {
	on, err := s.firmSwitch(ctx, `SELECT f.auto_work`)
	return GetAutomaticWork200JSONResponse{On: on}, err
}

func (s *server) SetAutomaticWork(ctx context.Context, r SetAutomaticWorkRequestObject) (SetAutomaticWorkResponseObject, error) {
	return SetAutomaticWork204Response{}, s.setFirmSwitch(ctx, `UPDATE core.firms SET auto_work = $1`, "firm.automatic_work", "automatic", r.Body.On)
}

// A thread that reads a second matter.
func (s *server) GetTwoMatters(ctx context.Context, _ GetTwoMattersRequestObject) (GetTwoMattersResponseObject, error) {
	on, err := s.firmSwitch(ctx, `SELECT f.two_matters`)
	return GetTwoMatters200JSONResponse{On: on}, err
}

func (s *server) SetTwoMatters(ctx context.Context, r SetTwoMattersRequestObject) (SetTwoMattersResponseObject, error) {
	return SetTwoMatters204Response{}, s.setFirmSwitch(ctx, `UPDATE core.firms SET two_matters = $1`, "firm.two_matters", "allowed", r.Body.On)
}
