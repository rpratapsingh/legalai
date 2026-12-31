package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/filejobs"
	"legalai.local/legalai/services/core/internal/microsoft"
	"legalai.local/legalai/services/core/internal/outside"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/firmdb"

	"legalai.local/legalai/services/core/internal/matters"
)

// Files gives out short-lived links, and Jobs starts reading what was uploaded.
type Files interface {
	UploadURL(ctx context.Context, key string, size int64) (string, error)
	OpenURL(ctx context.Context, key string) (string, error)
}
type Jobs interface {
	ReadFile(ctx context.Context, document uuid.UUID) error
	ReadUnlocked(ctx context.Context, document uuid.UUID) error
	ReadCopy(ctx context.Context, file uuid.UUID) error
}

// Invites sends someone a first password. It is nil where no such service is set up.
type Invites interface {
	Invite(ctx context.Context, email string, code, startOver bool) error
}

type server struct {
	db      *firmdb.DB
	files   Files
	jobs    Jobs
	search  spb.SearchServiceClient
	unlock  ipb.UnlockServiceClient
	word    ipb.WordServiceClient
	invite  Invites
	outside *outside.Gate
	ms      *microsoft.Service
}

var errInvalid = errors.New("invalid input")

// New returns the API. Every route needs a scope signed by core itself, so
// reaching this port without passing the gateway gives nothing.
func New(db *firmdb.DB, f Files, j Jobs, search spb.SearchServiceClient, unlock ipb.UnlockServiceClient, word ipb.WordServiceClient, invite Invites, gate *outside.Gate, ms *microsoft.Service, key ed25519.PublicKey) http.Handler {
	r := chi.NewRouter()
	r.Use(authz.Require(key, "/v1/me")) // the app asks who is signed in before it knows what to show
	strict := NewStrictHandlerWithOptions(&server{db, f, j, search, unlock, word, invite, gate, ms}, []StrictMiddlewareFunc{longer}, StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") },
		ResponseErrorHandlerFunc: fail,
	})
	return HandlerWithOptions(strict, ChiServerOptions{BaseRouter: r,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") }})
}

// longer gives opening a big file more time than other answers get.
func longer(next StrictHandlerFunc, operation string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
		if operation == "LookAtLink" || operation == "AddFromLink" {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(linkTime + 30*time.Second))
		}
		if operation == "UnlockFile" || operation == "ReadAsTemplate" {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(unlockTime + 5*time.Second))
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
	if errors.Is(err, errInvalid) {
		problem(w, http.StatusBadRequest, "the request is not valid")
		return
	}
	kind := rpcerr.Of(err)
	if kind == rpcerr.Failed {
		// The error may quote stored values, so only its kind is logged.
		slog.ErrorContext(r.Context(), "request failed", "route", chi.RouteContext(r.Context()).RoutePattern(), "pg_code", rpcerr.Code(err))
	}
	code, words := rpcerr.HTTP(kind)
	problem(w, code, words)
}

var who = authz.From

func clean(s *string, limit int, required bool) (string, error) {
	if s == nil {
		s = new(string)
	}
	v := strings.TrimSpace(*s)
	if len([]rune(v)) > limit || required && v == "" || strings.ContainsRune(v, 0) {
		return "", errInvalid
	}
	return v, nil
}

func (s *server) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	var m Me
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT u.id, u.email, u.is_admin, u.is_reviewer, u.is_library_approver, f.name, f.two_matters, f.outside_searches FROM core.people u JOIN core.firms f ON f.id=u.firm_id WHERE u.id=core.me()`).
			Scan(&m.Id, &m.Email, &m.IsAdmin, &m.IsReviewer, &m.IsLibraryApprover, &m.Firm, &m.TwoMatters, &m.OutsideSearches)
	})
	return GetMe200JSONResponse(m), err
}

// Lists and single items are permission decisions, so they use the writer.
func (s *server) ListClients(ctx context.Context, _ ListClientsRequestObject) (ListClientsResponseObject, error) {
	var out []Client
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		// Each field by name: the generated struct keeps its fields in alphabetical order.
		rows, err := tx.Query(ctx, `SELECT c.id, c.name, (SELECT count(*) FROM core.matters m WHERE m.client_id=c.id) FROM core.clients c ORDER BY lower(c.name), c.id`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Client, err error) {
			return c, row.Scan(&c.Id, &c.Name, &c.MatterCount)
		})
		return err
	})
	return ListClients200JSONResponse{Clients: out}, err
}

func (s *server) CreateClient(ctx context.Context, r CreateClientRequestObject) (CreateClientResponseObject, error) {
	name, err := clean(&r.Body.Name, 200, true)
	if err != nil {
		return nil, err
	}
	c := Client{Id: uuid.Must(uuid.NewV7()), Name: name}
	me := who(ctx)
	err = s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,$3,$4)`, c.Id, me.FirmID(), name, me.PersonID()); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,action,detail) VALUES ($1,$2,'client.created',jsonb_build_object('client',$3::uuid))`, me.FirmID(), me.PersonID(), c.Id)
		return err
	})
	return CreateClient201JSONResponse(c), err
}

const matterColumns = `SELECT p.id, p.client_id, c.name, p.name, p.kind, p.status, a.role, p.opposing_party, p.court, p.case_number,
	p.client_goal, p.practice_areas, p.matter_number, p.description, p.our_side
	FROM core.matters p JOIN core.clients c ON c.firm_id=p.firm_id AND c.id=p.client_id
	JOIN core.matter_access a ON a.firm_id=p.firm_id AND a.matter_id=p.id AND a.person_id=core.me()`

func scanMatter(row pgx.CollectableRow) (p Matter, err error) {
	err = row.Scan(&p.Id, &p.ClientId, &p.ClientName, &p.Name, &p.Kind, &p.Status, &p.Role, &p.OpposingParty, &p.Court, &p.CaseNumber,
		&p.ClientGoal, &p.PracticeAreas, &p.MatterNumber, &p.Description, &p.OurSide)
	return p, err
}

func (s *server) ListMatters(ctx context.Context, _ ListMattersRequestObject) (ListMattersResponseObject, error) {
	var out []Matter
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, matterColumns+` ORDER BY lower(c.name), c.id, p.created_at DESC, p.id`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, scanMatter)
		return err
	})
	return ListMatters200JSONResponse{Matters: out}, err
}

func (s *server) GetMatter(ctx context.Context, r GetMatterRequestObject) (GetMatterResponseObject, error) {
	var out Matter
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, matterColumns+` WHERE p.id=$1`, r.MatterId)
		if err != nil {
			return err
		}
		if out, err = pgx.CollectExactlyOneRow(rows, scanMatter); err != nil {
			return err
		}
		return activity.Use(ctx, tx, &r.MatterId, "matter.opened", nil)
	})
	return GetMatter200JSONResponse(out), err
}

func (s *server) CreateMatter(ctx context.Context, r CreateMatterRequestObject) (CreateMatterResponseObject, error) {
	b := r.Body
	name, e1 := clean(&b.Name, 200, true)
	opposing, e2 := clean(b.OpposingParty, 200, false)
	court, e3 := clean(b.Court, 200, false)
	number, e4 := clean(b.CaseNumber, 100, false)
	details, e5 := tidyDetails(b.ClientGoal, b.MatterNumber, b.Description, b.OurSide, b.PracticeAreas)
	if err := errors.Join(e1, e2, e3, e4, e5); err != nil {
		return nil, err
	}
	out := CreatedMatter{Id: uuid.Must(uuid.NewV7())}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var err error
		out.PossibleConflict, err = matters.Create(ctx, tx, matters.Matter{ID: out.Id, Client: b.ClientId, Name: name, Kind: string(b.Kind), Opposing: opposing, Court: court, Case: number, Details: details})
		return err
	})
	return CreateMatter201JSONResponse(out), err
}

func (s *server) member(ctx context.Context, matter, person uuid.UUID, role *string) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return matters.SetMember(ctx, tx, matter, person, role)
	})
}

func (s *server) SetMember(ctx context.Context, r SetMemberRequestObject) (SetMemberResponseObject, error) {
	role := string(r.Body.Role)
	return SetMember204Response{}, s.member(ctx, r.MatterId, r.PersonId, &role)
}

func (s *server) RemoveMember(ctx context.Context, r RemoveMemberRequestObject) (RemoveMemberResponseObject, error) {
	return RemoveMember204Response{}, s.member(ctx, r.MatterId, r.PersonId, nil)
}

const maxUpload = filejobs.MostBytes

func (s *server) ListFiles(ctx context.Context, r ListFilesRequestObject) (ListFilesResponseObject, error) {
	var out []MatterFile
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		// The file a copy copies is joined under the same rules, so one in the trash is left out.
		rows, err := tx.Query(ctx, `SELECT d.id, d.name, d.bytes, CASE WHEN late THEN 'failed' ELSE d.status END, CASE WHEN late THEN 'The upload didn''t finish. Upload the file again.' ELSE d.problem END, d.pages, d.warnings, d.created_at, d.folder_id, o.id, o.name, d.kind, d.path, d.part_of, d.title, d.doc_date, d.doc_type, d.summary, d.summary_sources, d.figures, g.place, g.page
			FROM (SELECT *, status='uploading' AND created_at < now() - interval '1 hour' AS late FROM core.files WHERE matter_id=$1) d
			LEFT JOIN core.files o ON o.firm_id = d.firm_id AND o.id = d.same_as LEFT JOIN core.file_origins g ON g.firm_id = d.firm_id AND g.file_id = d.id ORDER BY d.created_at DESC, d.id`, r.MatterId)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d MatterFile, err error) {
			var same *uuid.UUID
			var sameName, place, page *string
			var date *time.Time
			err = row.Scan(&d.Id, &d.Name, &d.Bytes, &d.Status, &d.Problem, &d.Pages, &d.Warnings, &d.CreatedAt, &d.FolderId, &same, &sameName, &d.Kind, &d.Path, &d.PartOf, &d.Title, &date, &d.DocType, &d.Summary, &d.SummarySources, &d.Figures, &place, &page)
			if place != nil && page != nil {
				d.CameFrom = &CameFrom{Place: *place, Page: *page}
			}
			if date != nil {
				d.DocDate = &openapi_types.Date{Time: *date}
			}
			if same != nil && sameName != nil {
				d.SameAs = &SameAs{Id: *same, Name: *sameName}
			}
			return d, err
		})
		return err
	})
	return ListFiles200JSONResponse{Files: out}, err
}

func (s *server) CreateFile(ctx context.Context, r CreateFileRequestObject) (CreateFileResponseObject, error) {
	name, err := clean(&r.Body.Name, 255, true)
	path, perr := folderPath(r.Body.Path)
	if err != nil || perr != nil || !uploadable[strings.ToLower(filepath.Ext(name))] || r.Body.Bytes < 1 || r.Body.Bytes > maxUpload {
		return nil, errInvalid
	}
	id, me := uuid.Must(uuid.NewV7()), who(ctx)
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := inMatter(ctx, tx, r.MatterId, r.Body.FolderId); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,folder_id,path) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, id, me.FirmID(), r.MatterId, name, r.Body.Bytes, me.PersonID(), r.Body.FolderId, path)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,'file.added',jsonb_build_object('file',$4::uuid))`, me.FirmID(), me.PersonID(), r.MatterId, id)
		}
		return err
	}); err != nil {
		return nil, err
	}
	url, err := s.files.UploadURL(ctx, files.Key(me.FirmID(), r.MatterId, id, "original"), r.Body.Bytes)
	return CreateFile201JSONResponse{Id: id, UploadUrl: url}, err
}

// uploadable are the names a file may have. The name is only a first sieve: the
// check reads what each file really is, and refuses one that is something else.
var uploadable = map[string]bool{".pdf": true, ".docx": true, ".xlsx": true, ".pptx": true, ".jpg": true, ".jpeg": true, ".png": true, ".eml": true, ".zip": true}

// folderPath tidies the folders a file came in when a whole folder was added.
func folderPath(p *string) (string, error) {
	if p == nil {
		return "", nil
	}
	parts := []string{}
	for _, part := range strings.Split(strings.ReplaceAll(*p, "\\", "/"), "/") {
		part = strings.TrimSpace(part)
		switch {
		case part == "" || part == ".":
		case part == ".." || strings.ContainsRune(part, 0) || len([]rune(part)) > 100:
			return "", errInvalid
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) > 20 {
		return "", errInvalid
	}
	out := strings.Join(parts, "/")
	if len(out) > 500 {
		return "", errInvalid
	}
	return out, nil
}

func (s *server) FileUploaded(ctx context.Context, r FileUploadedRequestObject) (FileUploadedResponseObject, error) {
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.files WHERE id=$1 AND matter_id=$2 AND core.can_edit(matter_id)`, r.FileId, r.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return FileUploaded202Response{}, s.jobs.ReadFile(ctx, r.FileId)
}

// opens checks, on the main database, that this person may open the matter. A
// list of the matter's own things may then come from a reader that lags: a wall
// or a removal still closes every one of them at once.
func (s *server) opens(ctx context.Context, matter uuid.UUID) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.matters WHERE id=$1`, matter).Scan(&one)
	})
}
