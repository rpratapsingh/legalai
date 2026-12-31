package api

import (
	"context"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/outside"
)

// Searches outside the firm: the admin's choice and log, a matter's own switch, and a
// court's record for a new matter. A thread's searches come through agents.

func (s *server) GetOutsideSearches(ctx context.Context, _ GetOutsideSearchesRequestObject) (GetOutsideSearchesResponseObject, error) {
	var chosen outside.Settings
	out := OutsideSearches{Sources: []OutsideSource{}, KeptInside: []MatterKeptInside{}}
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) (err error) {
		if chosen, err = outside.Read(ctx, tx); err != nil {
			return err
		}
		kept, more, err := outside.AllKept(ctx, tx)
		out.On, out.More = chosen.On, more
		for _, k := range kept {
			out.KeptInside = append(out.KeptInside, MatterKeptInside{Client: k.Client, Matter: k.Name, MatterId: k.ID})
		}
		return err
	}); err != nil {
		return nil, err
	}
	all, err := s.outside.All(ctx)
	if err != nil { // an admin must be able to turn it off all the same
		slog.WarnContext(ctx, "the sources outside cannot be listed")
		for _, id := range chosen.Sources {
			out.Sources = append(out.Sources, OutsideSource{Id: id, Name: id, Kind: OutsideSite, Allowed: true})
		}
	}
	for _, x := range all {
		out.Sources = append(out.Sources, OutsideSource{Id: x.Id, Name: x.Name, Kind: OutsideSourceKind(x.Kind), Allowed: slices.Contains(chosen.Sources, x.Id)})
	}
	return GetOutsideSearches200JSONResponse(out), nil
}

func (s *server) SetOutsideSearches(ctx context.Context, r SetOutsideSearchesRequestObject) (SetOutsideSearchesResponseObject, error) {
	chosen := outside.Settings{On: r.Body.On, Sources: []string{}}
	// Off always works, also when the service that knows the sources does not answer.
	if len(r.Body.Sources) > 0 {
		all, err := s.outside.All(ctx)
		if err != nil && r.Body.On {
			return nil, err
		}
		for _, id := range r.Body.Sources {
			known := false
			for _, x := range all {
				known = known || x.Id == id
			}
			if !known && r.Body.On {
				return nil, errInvalid
			}
			if known && !slices.Contains(chosen.Sources, id) {
				chosen.Sources = append(chosen.Sources, id)
			}
		}
	}
	return SetOutsideSearches204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return outside.Choose(ctx, tx, chosen) })
}

func (s *server) ListOutsideSearches(ctx context.Context, r ListOutsideSearchesRequestObject) (ListOutsideSearchesResponseObject, error) {
	out := OutsideLog{Searches: []OutsideSearch{}}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		all, more, err := outside.Log(ctx, tx, r.Params.Before)
		out.More = more
		for _, e := range all {
			if e.Restricted {
				e.Matter = "A restricted matter"
			}
			out.Searches = append(out.Searches, OutsideSearch{Number: e.Number, At: e.At, Who: e.Who, Matter: e.Matter, Client: e.Client, Restricted: e.Restricted, Source: e.Source, Court: e.Court,
				Words: e.Words, State: OutsideSearchState(e.State), Reason: OutsideSearchReason(e.Reason), Results: e.Results})
		}
		return err
	})
	return ListOutsideSearches200JSONResponse(out), err
}

func (s *server) GetKeptInside(ctx context.Context, r GetKeptInsideRequestObject) (GetKeptInsideResponseObject, error) {
	var out KeptInside
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) (err error) {
		out.On, out.MayStop, err = outside.KeptInside(ctx, tx, r.MatterId)
		return err
	})
	return GetKeptInside200JSONResponse(out), err
}

func (s *server) KeepInside(ctx context.Context, r KeepInsideRequestObject) (KeepInsideResponseObject, error) {
	return KeepInside204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return outside.Keep(ctx, tx, r.MatterId) })
}

func (s *server) StopKeepingInside(ctx context.Context, r StopKeepingInsideRequestObject) (StopKeepingInsideResponseObject, error) {
	return StopKeepingInside204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return outside.StopKeeping(ctx, tx, r.MatterId) })
}

func (s *server) ListCourts(ctx context.Context, _ ListCourtsRequestObject) (ListCourtsResponseObject, error) {
	all, err := s.outside.Allowed(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := CourtList{Courts: []Court{}}
	for _, x := range all {
		if x.Kind != "court" {
			continue
		}
		c := Court{Id: x.Id, Name: x.Name, CaseTypes: []string{}}
		for _, t := range x.CaseTypes {
			c.CaseTypes = append(c.CaseTypes, t.Id)
		}
		out.Courts = append(out.Courts, c)
	}
	return ListCourts200JSONResponse(out), nil
}

func (s *server) FindCourtRecord(ctx context.Context, r FindCourtRecordRequestObject) (FindCourtRecordResponseObject, error) {
	c, err := s.outside.FindCase(ctx, r.Body.Court, r.Body.CaseType, r.Body.Number, r.Body.Year)
	switch rpcerr.Of(err) {
	case rpcerr.Failed, rpcerr.Stopped:
		if err != nil {
			return FindCourtRecord502Response{}, nil
		}
	default:
		return nil, err
	}
	record := CourtRecord{Title: c.Title, Petitioners: c.Petitioners, Respondents: c.Respondents, Court: c.Court, CaseNumber: c.CaseNumber, FiledOn: c.FiledOn, NextHearing: c.NextHearing}
	if record.Petitioners == nil {
		record.Petitioners = []string{}
	}
	if record.Respondents == nil {
		record.Respondents = []string{}
	}
	return FindCourtRecord200JSONResponse(record), nil
}
