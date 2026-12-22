// Package review is the HTTP side of the law library. It is for our own lawyers
// and holds public law only.
package lawreview

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/services/corpus/internal/library"
)

const page = 50

var errInvalid = errors.New("invalid input")

type Library interface {
	Queue(ctx context.Context, state string, limit int) ([]library.Entry, map[string]int, error)
	Open(ctx context.Context, id uuid.UUID) (library.Entry, []*cpb.Passage, []library.Decision, error)
	Decide(ctx context.Context, id uuid.UUID, decision, note, who string) error
	QueueCodes(ctx context.Context, state string, limit int) ([]library.CodeReview, map[string]int, error)
	CodeHistory(ctx context.Context, id uuid.UUID) ([]library.Decision, error)
	DecideCode(ctx context.Context, id uuid.UUID, decision, note, who string) error
}

type server struct{ law Library }

func New(law Library, key ed25519.PublicKey) http.Handler {
	r := chi.NewRouter()
	r.Use(telemetry.HTTP)
	r.Use(http.NewCrossOriginProtection().Handler, authz.RequireReviewer(key))
	bad := func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") }
	return HandlerWithOptions(NewStrictHandlerWithOptions(&server{law}, nil, StrictHTTPServerOptions{RequestErrorHandlerFunc: bad, ResponseErrorHandlerFunc: fail}),
		ChiServerOptions{BaseRouter: r, ErrorHandlerFunc: bad})
}

func problem(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, library.ErrNotFound):
		problem(w, http.StatusNotFound, "not found")
	case errors.Is(err, errInvalid):
		problem(w, http.StatusBadRequest, "the request is not valid")
	default:
		kind := rpcerr.Of(err)
		if kind == rpcerr.Failed {
			slog.ErrorContext(r.Context(), "request failed", "route", chi.RouteContext(r.Context()).RoutePattern(), "pg_code", rpcerr.Code(err))
		}
		code, words := rpcerr.HTTP(kind)
		problem(w, code, words)
	}
}

func shown(b library.Brief) Case {
	return Case{Title: b.Title, Citations: append([]string{}, b.Citations...), Decided: b.Decided.Format(time.DateOnly), BenchSize: b.Bench}
}

func item(e library.Entry) Item {
	out := Item{Id: e.ID, Kind: Kind(e.Kind), State: State(e.State), Cited: shown(e.Of), FoundIn: shown(e.In), TimesCited: e.TimesCited, SmallerBench: e.SmallerBench}
	if e.By != nil {
		by := shown(*e.By)
		out.By = &by
	}
	return out
}

func known(s State) bool { return s == "open" || s == "confirmed" || s == "rejected" }

func (s *server) ListReview(ctx context.Context, r ListReviewRequestObject) (ListReviewResponseObject, error) {
	state := State("open")
	if r.Params.State != nil {
		state = *r.Params.State
	}
	if !known(state) {
		return nil, errInvalid
	}
	all, counts, err := s.law.Queue(ctx, string(state), page)
	out := Queue{Items: []Item{}, Open: counts["open"], Confirmed: counts["confirmed"], Rejected: counts["rejected"]}
	for _, e := range all {
		out.Items = append(out.Items, item(e))
	}
	return ListReview200JSONResponse(out), err
}

func (s *server) GetReview(ctx context.Context, r GetReviewRequestObject) (GetReviewResponseObject, error) {
	e, around, history, err := s.law.Open(ctx, r.ItemId)
	if err != nil {
		return nil, err
	}
	out := ItemDetail{Item: item(e), Sentence: e.Sentence, Passages: []Text{}, History: decided(ctx, history)}
	for _, p := range around {
		out.Passages = append(out.Passages, Text{Paragraph: int(p.Paragraph), Page: int(p.PageFrom), Text: p.Text, Found: p.Id == e.Passage.String()})
	}
	return GetReview200JSONResponse(out), nil
}

func decided(ctx context.Context, history []library.Decision) []Decision {
	me, out := authz.From(ctx).PersonID().String(), []Decision{}
	for _, d := range history {
		out = append(out, Decision{Decision: State(d.Decision), Note: d.Note, Mine: d.Reviewer == me, At: d.At})
	}
	return out
}

func noted(d *NewDecision) (string, error) {
	note := ""
	if d.Note != nil {
		note = strings.TrimSpace(*d.Note)
	}
	if !known(d.Decision) || utf8.RuneCountInString(note) > 2000 {
		return "", errInvalid
	}
	return note, nil
}

func (s *server) Decide(ctx context.Context, r DecideRequestObject) (DecideResponseObject, error) {
	note, err := noted(r.Body)
	if err != nil {
		return nil, err
	}
	return Decide204Response{}, s.law.Decide(ctx, r.ItemId, string(r.Body.Decision), note, authz.From(ctx).PersonID().String())
}

func (s *server) ListCodeReview(ctx context.Context, r ListCodeReviewRequestObject) (ListCodeReviewResponseObject, error) {
	state := State("open")
	if r.Params.State != nil {
		state = *r.Params.State
	}
	if !known(state) {
		return nil, errInvalid
	}
	all, counts, err := s.law.QueueCodes(ctx, string(state), page)
	out := CodeQueue{Items: []CodeItem{}, Open: counts["open"], Confirmed: counts["confirmed"], Rejected: counts["rejected"]}
	for _, x := range all {
		out.Items = append(out.Items, CodeItem{Id: x.ID, State: State(x.State), Kind: CodeItemKind(x.Kind), Topic: x.Topic, Note: x.Note, OldEdition: x.OldEdition,
			Old: CodeSide{Code: x.OldCode, Section: x.OldSection, Page: x.OldPage, Source: x.OldSource}, New: CodeSide{Code: x.NewCode, Section: x.NewSection, Page: x.NewPage, Source: x.NewSource}})
	}
	return ListCodeReview200JSONResponse(out), err
}

func (s *server) CodeHistory(ctx context.Context, r CodeHistoryRequestObject) (CodeHistoryResponseObject, error) {
	history, err := s.law.CodeHistory(ctx, r.ItemId)
	return CodeHistory200JSONResponse{History: decided(ctx, history)}, err
}

func (s *server) DecideCode(ctx context.Context, r DecideCodeRequestObject) (DecideCodeResponseObject, error) {
	note, err := noted(r.Body)
	if err != nil {
		return nil, err
	}
	return DecideCode204Response{}, s.law.DecideCode(ctx, r.ItemId, string(r.Body.Decision), note, authz.From(ctx).PersonID().String())
}
