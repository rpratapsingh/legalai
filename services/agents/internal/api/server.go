// Package api is the HTTP side of the agents service.
package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/dates"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/recipes"
)

// Starter runs the long part. Only IDs and the words "go" and "stop" pass through it.
type Starter interface {
	Start(ctx context.Context, run uuid.UUID) error
	Decide(ctx context.Context, run uuid.UUID, choice string) error
	StartTask(ctx context.Context, task uuid.UUID, parallel int) error
	Tell(ctx context.Context, task uuid.UUID, what string) error
	AskPart(ctx context.Context, version uuid.UUID) error
	FillTable(ctx context.Context, fill uuid.UUID, parallel int) error
	StopTable(ctx context.Context, fill uuid.UUID) error
	FindIssues(ctx context.Context, run uuid.UUID, parallel int) error
	StopIssues(ctx context.Context, run uuid.UUID) error
	WriteDraft(ctx context.Context, run uuid.UUID, parallel int) error
	StopDraft(ctx context.Context, run uuid.UUID) error
	ReviewContract(ctx context.Context, run uuid.UUID, parallel int) error
	StopContract(ctx context.Context, run uuid.UUID) error
}

var (
	errInvalid = errors.New("invalid input")
	errGone    = pgx.ErrNoRows
)

type server struct{ Needs }

// Needs is what the service reaches.
type Needs struct {
	DB       *tenantdb.DB
	Core     corepb.ProjectServiceClient
	Threads  rpb.ThreadServiceClient
	Law      cpb.CorpusServiceClient
	Jobs     Starter
	Recipes  map[string]recipes.Recipe
	Agents   map[string]recipes.Agent
	Table    recipes.Table
	Draft    recipes.Draft
	Contract recipes.Contract
	Library  corepb.LibraryServiceClient
	Issues   recipes.Issues
	Key      ed25519.PublicKey
}

func New(n Needs) http.Handler {
	router := chi.NewRouter()
	router.Use(telemetry.HTTP)
	router.Use(http.NewCrossOriginProtection().Handler, authz.Require(n.Key))
	bad := func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") }
	s := &server{n}
	router.Get("/v1/tasks/{taskId}/events", s.stream)
	return HandlerWithOptions(NewStrictHandlerWithOptions(s, []StrictMiddlewareFunc{longer}, StrictHTTPServerOptions{RequestErrorHandlerFunc: bad, ResponseErrorHandlerFunc: fail}),
		ChiServerOptions{BaseRouter: router, ErrorHandlerFunc: bad})
}

// copyTime is shorter than the minute after which the gateway gives up.
const copyTime = 50 * time.Second

// longer gives copying a big contract more time than other answers get.
func longer(next StrictHandlerFunc, operation string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
		if operation == "CopyContract" || operation == "GetContractForWord" {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(copyTime + 5*time.Second))
		}
		return next(ctx, w, r, in)
	}
}

func problem(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	var pg *pgconn.PgError
	errors.As(err, &pg)
	switch {
	case errors.Is(err, pgx.ErrNoRows), pg != nil && pg.Code == "42501", status.Code(err) == codes.NotFound:
		problem(w, http.StatusNotFound, "not found")
	case status.Code(err) == codes.ResourceExhausted:
		problem(w, http.StatusPaymentRequired, "your firm has used its limit for this month")
	case errors.Is(err, errInvalid), pg != nil && (pg.Code == "23505" || pg.Code == "23514"):
		problem(w, http.StatusBadRequest, "the request is not valid")
	default:
		slog.ErrorContext(r.Context(), "request failed", "route", chi.RouteContext(r.Context()).RoutePattern())
		problem(w, http.StatusInternalServerError, "something went wrong")
	}
}

func (s *server) StartRun(ctx context.Context, r StartRunRequestObject) (StartRunResponseObject, error) {
	recipe, ok := s.Recipes[string(r.Body.Recipe)]
	if !ok || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	// Each step is safe to repeat, so a person who tries again completes the start.
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), ProjectId: r.ProjectId.String(), Kind: "dates"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.runs (id,firm_id,project_id,started_by,recipe,recipe_version,ask_first) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (id) DO NOTHING`,
			r.Body.Id, who.FirmID(), r.ProjectId, who.UserID(), recipe.Name, recipe.Version, r.Body.PlanFirst != nil && *r.Body.PlanFirst)
		return err
	}); err != nil {
		return nil, err
	}
	return StartRun202Response{}, s.Jobs.Start(ctx, r.Body.Id)
}

// A start that never reached Temporal must not look busy for ever.
const runSQL = `SELECT r.id, r.project_id, r.recipe, CASE WHEN late THEN 'failed' ELSE r.status END, CASE WHEN late THEN 'This task did not start. Start it again.' ELSE r.problem END, r.files, r.pages,
	(SELECT count(*) FROM agents.parts p WHERE p.run_id=r.id AND p.status NOT IN ('waiting','reading','sorting')), r.model_calls, r.created_at
	FROM (SELECT *, status='planning' AND created_at < now() - interval '15 minutes' AS late FROM agents.runs) r `

func (s *server) runs(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Run, error) {
	rows, err := tx.Query(ctx, runSQL+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r Run, err error) {
		err = row.Scan(&r.Id, &r.ProjectId, &r.Title, &r.Status, &r.Problem, &r.Files, &r.Pages, &r.FilesDone, &r.ModelCalls, &r.CreatedAt)
		r.Title = s.Recipes[r.Title].Title
		return r, err
	})
}

func visible(ctx context.Context, tx pgx.Tx, project uuid.UUID) error {
	var one int
	return tx.QueryRow(ctx, `SELECT 1 FROM core.project_access WHERE project_id=$1`, project).Scan(&one)
}

func (s *server) ListWaiting(ctx context.Context, _ ListWaitingRequestObject) (ListWaitingResponseObject, error) {
	out := WaitingList{}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) (err error) {
		if out.Runs, err = s.runs(ctx, tx, `WHERE r.status='waiting' AND core.can_edit(r.project_id) ORDER BY r.created_at LIMIT 50`); err != nil {
			return err
		}
		out.Tasks, err = waitingTasks(ctx, tx)
		return err
	})
	return ListWaiting200JSONResponse(out), err
}

func (s *server) ListRuns(ctx context.Context, r ListRunsRequestObject) (ListRunsResponseObject, error) {
	var out []Run
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) (err error) {
		if err = visible(ctx, tx, r.ProjectId); err == nil {
			out, err = s.runs(ctx, tx, `WHERE r.project_id=$1 ORDER BY r.created_at DESC LIMIT 20`, r.ProjectId)
		}
		return err
	})
	return ListRuns200JSONResponse{Runs: out}, err
}

func (s *server) GetRun(ctx context.Context, r GetRunRequestObject) (GetRunResponseObject, error) {
	var out RunDetail
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		found, err := s.runs(ctx, tx, `WHERE r.id=$1`, r.RunId)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return errGone
		}
		out.Run = found[0]
		rows, err := tx.Query(ctx, `SELECT id, document_name, pages, status, note, dates, (SELECT count(*) FROM agents.limits l WHERE l.document_id=parts.document_id) FROM agents.parts WHERE run_id=$1 ORDER BY position`, r.RunId)
		if err != nil {
			return err
		}
		out.Parts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Part, err error) {
			return p, row.Scan(&p.Id, &p.DocumentName, &p.Pages, &p.Status, &p.Note, &p.Dates, &p.Limits)
		})
		return err
	})
	return GetRun200JSONResponse(out), err
}

func (s *server) ApproveRun(ctx context.Context, r ApproveRunRequestObject) (ApproveRunResponseObject, error) {
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `UPDATE agents.runs SET approved_by=$2 WHERE id=$1 AND status='waiting' RETURNING 1`, r.RunId, who.UserID()).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return ApproveRun202Response{}, s.Jobs.Decide(ctx, r.RunId, "go")
}

func (s *server) StopRun(ctx context.Context, r StopRunRequestObject) (StopRunResponseObject, error) {
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM agents.runs WHERE id=$1 AND status IN ('planning','waiting','working') AND core.can_edit(project_id)`, r.RunId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return StopRun202Response{}, s.Jobs.Decide(ctx, r.RunId, "stop")
}

const dateColumns = `d.id, d.day, d.no_year, d.written, d.sentence, d.kind, d.review, d.document_name, d.passage_id, d.page`

func dateInto(d *FoundDate, day *time.Time) []any {
	return []any{&d.Id, day, &d.NoYear, &d.Written, &d.Sentence, &d.Kind, &d.Review, &d.DocumentName, &d.PassageId, &d.Page}
}

func readDate(row pgx.CollectableRow, d *FoundDate, first ...any) error {
	var day time.Time
	err := row.Scan(append(first, dateInto(d, &day)...)...)
	d.Day, d.Warning = day.Format(time.DateOnly), ordered(d.Sentence)
	return err
}

// ordered warns when a date stands in a sentence that tells an AI what to say.
func ordered(sentence string) *string {
	if !doubt.Orders(sentence) {
		return nil
	}
	why := doubt.Obeyed
	return &why
}

const limitColumns = `l.id, l.written, l.sentence, l.amount, l.unit, l.backwards, l.cannot, l.start_day, l.start_written, l.ends, l.review, l.document_name, l.passage_id, l.page`

func readLimit(row pgx.CollectableRow, l *TimeLimit, first ...any) error {
	var long dates.Length
	var start, ends *time.Time
	if err := row.Scan(append(first, &l.Id, &l.Written, &l.Sentence, &long.Count, &long.Unit, &long.Before, &long.Cannot, &start, &l.StartWritten, &ends, &l.Review, &l.DocumentName, &l.PassageId, &l.Page)...); err != nil {
		return err
	}
	l.Warning = ordered(l.Sentence)
	l.CanCount, l.Note, l.StartFrom = long.Cannot == "", long.WhyNot(), "unknown"
	if start != nil && ends != nil {
		a, b := start.Format(time.DateOnly), ends.Format(time.DateOnly)
		l.Start, l.Ends, l.Note, l.StartFrom = &a, &b, long.Counted(*start), "lawyer"
		if l.StartWritten != "" {
			l.StartFrom = "file"
		}
	}
	return nil
}

func (s *server) ListDates(ctx context.Context, r ListDatesRequestObject) (ListDatesResponseObject, error) {
	var out DateList
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.ProjectId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+dateColumns+` FROM agents.dates d WHERE d.project_id=$1 ORDER BY d.no_year, d.day, d.document_name, d.position`, r.ProjectId)
		if err != nil {
			return err
		}
		if out.Dates, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d FoundDate, err error) { return d, readDate(row, &d) }); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT `+limitColumns+` FROM agents.limits l WHERE l.project_id=$1 ORDER BY l.ends NULLS LAST, l.document_name, l.position`, r.ProjectId); err != nil {
			return err
		}
		out.Limits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (l TimeLimit, err error) { return l, readLimit(row, &l) })
		return err
	})
	return ListDates200JSONResponse(out), err
}

func (s *server) ListFindings(ctx context.Context, r ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	var out []Finding
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.ProjectId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT f.id, f.kind, f.review, `+dateColumns+` FROM agents.findings f JOIN agents.dates d ON d.id=f.date_id
			WHERE f.project_id=$1 ORDER BY f.kind, d.no_year, d.day, d.position`, r.ProjectId) // possible deadlines come first
		if err != nil {
			return err
		}
		if out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f Finding, err error) {
			f.Date = &FoundDate{}
			return f, readDate(row, f.Date, &f.Id, &f.Kind, &f.Review)
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT f.id, f.kind, f.review, `+limitColumns+` FROM agents.findings f JOIN agents.limits l ON l.id=f.limit_id
			WHERE f.project_id=$1 ORDER BY l.ends NULLS LAST, l.document_name, l.position`, r.ProjectId); err != nil {
			return err
		}
		limits, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (f Finding, err error) {
			f.Limit = &TimeLimit{}
			return f, readLimit(row, f.Limit, &f.Id, &f.Kind, &f.Review)
		})
		out = append(out, limits...)
		return err
	})
	return ListFindings200JSONResponse{Findings: out}, err
}

// SetLimitStart works out the end date from the lawyer's starting date. What was
// confirmed before was another date, so the limit and its finding are open again.
func (s *server) SetLimitStart(ctx context.Context, r SetLimitStartRequestObject) (SetLimitStartResponseObject, error) {
	start, err := time.Parse(time.DateOnly, r.Body.Day)
	if err != nil || start.Year() < 1800 || start.Year() > 2200 {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return SetLimitStart204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var long dates.Length
		if err := tx.QueryRow(ctx, `SELECT amount, unit, backwards, cannot FROM agents.limits WHERE id=$1 FOR UPDATE`, r.ItemId).Scan(&long.Count, &long.Unit, &long.Before, &long.Cannot); err != nil {
			return err
		}
		ends, ok := long.End(start)
		if !ok {
			return errInvalid
		}
		var project uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE agents.limits SET start_day=$2, start_written='', start_by=$3, start_at=now(), ends=$4, review='open', reviewed_by=NULL, reviewed_at=NULL WHERE id=$1 RETURNING project_id`, r.ItemId, start, who.UserID(), ends).Scan(&project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE agents.findings SET review='open', reviewed_by=NULL, reviewed_at=NULL WHERE limit_id=$1`, r.ItemId); err != nil {
			return err
		}
		return decided(ctx, tx, project, "limit", r.ItemId, "start_given", nil)
	})
}

// review saves a lawyer's decision. A limit can be confirmed only with the end
// date the lawyer saw, because a colleague may have changed it since.
func (s *server) review(ctx context.Context, table string, id uuid.UUID, d Decision) error {
	if d.Review != "open" && d.Review != "confirmed" && d.Review != "dismissed" {
		return errInvalid
	}
	limit := map[string]string{"limits": `id=$1`, "findings": `id=(SELECT limit_id FROM agents.findings WHERE id=$1)`}[table]
	who := authz.From(ctx)
	return s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if d.Review == "confirmed" && limit != "" {
			var ends *time.Time
			var canCount bool
			err := tx.QueryRow(ctx, `SELECT ends, cannot='' FROM agents.limits WHERE `+limit+` FOR UPDATE`, id).Scan(&ends, &canCount)
			switch {
			case errors.Is(err, pgx.ErrNoRows): // a finding about a date, or nothing this person may change
			case err != nil:
				return err
			case ends == nil && canCount, ends != nil && (d.Ends == nil || *d.Ends != ends.Format(time.DateOnly)):
				return errInvalid
			}
		}
		var project uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE agents.`+table+` SET review=$2, reviewed_by=$3, reviewed_at=now() WHERE id=$1 RETURNING project_id`, id, d.Review, who.UserID()).Scan(&project); err != nil {
			return err
		}
		return decided(ctx, tx, project, map[string]string{"dates": "date", "limits": "limit", "findings": "finding"}[table], id, again(string(d.Review)), nil)
	})
}

func (s *server) ReviewDate(ctx context.Context, r ReviewDateRequestObject) (ReviewDateResponseObject, error) {
	return ReviewDate204Response{}, s.review(ctx, "dates", r.ItemId, *r.Body)
}

func (s *server) ReviewLimit(ctx context.Context, r ReviewLimitRequestObject) (ReviewLimitResponseObject, error) {
	return ReviewLimit204Response{}, s.review(ctx, "limits", r.ItemId, *r.Body)
}

func (s *server) ReviewFinding(ctx context.Context, r ReviewFindingRequestObject) (ReviewFindingResponseObject, error) {
	return ReviewFinding204Response{}, s.review(ctx, "findings", r.ItemId, *r.Body)
}
