package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/tenantdb"
)

// Files gives out short-lived links, and Jobs starts reading what was uploaded.
type Files interface {
	UploadURL(ctx context.Context, key string, size int64) (string, error)
	OpenURL(ctx context.Context, key string) (string, error)
}
type Jobs interface {
	ReadDocument(ctx context.Context, document uuid.UUID) error
	ReadUnlocked(ctx context.Context, document uuid.UUID) error
}

// Invites sends someone a first password. It is nil where no such service is set up.
type Invites interface {
	Invite(ctx context.Context, email string, code, startOver bool) error
}

type server struct {
	db     *tenantdb.DB
	files  Files
	jobs   Jobs
	search spb.SearchServiceClient
	unlock ipb.UnlockServiceClient
	word   ipb.WordServiceClient
	invite Invites
}

var errInvalid = errors.New("invalid input")

// New returns the API. Every route needs a scope signed by core itself, so
// reaching this port without passing the gateway gives nothing.
func New(db *tenantdb.DB, f Files, j Jobs, search spb.SearchServiceClient, unlock ipb.UnlockServiceClient, word ipb.WordServiceClient, invite Invites, key ed25519.PublicKey) http.Handler {
	r := chi.NewRouter()
	r.Use(authz.Require(key, "/v1/me")) // the app asks who is signed in before it knows what to show
	strict := NewStrictHandlerWithOptions(&server{db, f, j, search, unlock, word, invite}, []StrictMiddlewareFunc{longer}, StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") },
		ResponseErrorHandlerFunc: fail,
	})
	return HandlerWithOptions(strict, ChiServerOptions{BaseRouter: r,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) { problem(w, 400, "the request is not valid") }})
}

// longer gives opening a big file more time than other answers get.
func longer(next StrictHandlerFunc, operation string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
		if operation == "UnlockDocument" || operation == "ReadAsTemplate" {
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
	var pg *pgconn.PgError
	errors.As(err, &pg)
	switch {
	case errors.Is(err, pgx.ErrNoRows), status.Code(err) == codes.NotFound, pg != nil && (pg.Code == "P0002" || pg.Code == "42501"): // the row rules refused it
		problem(w, http.StatusNotFound, "not found")
	case errors.Is(err, errInvalid), pg != nil && (pg.Code == "23514" || pg.Code == "23503"):
		problem(w, http.StatusBadRequest, "the request is not valid")
	case pg != nil && pg.Code == "55006":
		problem(w, http.StatusConflict, "a legal hold applies")
	case pg != nil && pg.Code == "23505":
		problem(w, http.StatusConflict, "that is already taken")
	default:
		// The error may quote stored values, so only its kind is logged.
		code := ""
		if pg != nil {
			code = pg.Code
		}
		slog.ErrorContext(r.Context(), "request failed", "route", chi.RouteContext(r.Context()).RoutePattern(), "pg_code", code)
		problem(w, http.StatusInternalServerError, "something went wrong")
	}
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
		return tx.QueryRow(ctx, `SELECT u.id, u.email, u.is_admin, u.is_reviewer, u.is_library_approver, f.name FROM core.people u JOIN core.firms f ON f.id=u.firm_id WHERE u.id=core.me()`).
			Scan(&m.Id, &m.Email, &m.IsAdmin, &m.IsReviewer, &m.IsLibraryApprover, &m.Firm)
	})
	return GetMe200JSONResponse(m), err
}

// Lists and single items are permission decisions, so they use the writer.
func (s *server) ListClients(ctx context.Context, _ ListClientsRequestObject) (ListClientsResponseObject, error) {
	var out []Client
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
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
		_, err := tx.Exec(ctx, `INSERT INTO core.audit_events (firm_id,person_id,action,detail) VALUES ($1,$2,'client.created',jsonb_build_object('client',$3::uuid))`, me.FirmID(), me.PersonID(), c.Id)
		return err
	})
	return CreateClient201JSONResponse(c), err
}

const matterColumns = `SELECT p.id, p.client_id, c.name, p.name, p.kind, p.status, a.role, p.opposing_party, p.court, p.case_number
	FROM core.matters p JOIN core.clients c ON c.firm_id=p.firm_id AND c.id=p.client_id
	JOIN core.matter_access a ON a.firm_id=p.firm_id AND a.matter_id=p.id AND a.person_id=core.me()`

func scanMatter(row pgx.CollectableRow) (p Matter, err error) {
	err = row.Scan(&p.Id, &p.ClientId, &p.ClientName, &p.Name, &p.Kind, &p.Status, &p.Role, &p.OpposingParty, &p.Court, &p.CaseNumber)
	return p, err
}

func (s *server) ListMatters(ctx context.Context, _ ListMattersRequestObject) (ListMattersResponseObject, error) {
	var out []Matter
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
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
		_, err = tx.Exec(ctx, `SELECT core.log_use($1,'matter.opened',NULL)`, r.MatterId)
		return err
	})
	return GetMatter200JSONResponse(out), err
}

func (s *server) CreateMatter(ctx context.Context, r CreateMatterRequestObject) (CreateMatterResponseObject, error) {
	b := r.Body
	name, e1 := clean(&b.Name, 200, true)
	opposing, e2 := clean(b.OpposingParty, 200, false)
	court, e3 := clean(b.Court, 200, false)
	number, e4 := clean(b.CaseNumber, 100, false)
	if err := errors.Join(e1, e2, e3, e4); err != nil {
		return nil, err
	}
	out := CreatedMatter{Id: uuid.Must(uuid.NewV7())}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT core.create_matter($1,$2,$3,$4,$5,$6,$7)`, out.Id, b.ClientId, name, string(b.Kind), opposing, court, number).Scan(&out.PossibleConflict)
	})
	return CreateMatter201JSONResponse(out), err
}

func (s *server) member(ctx context.Context, matter, person uuid.UUID, role *string) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT core.set_member($1,$2,$3)`, matter, person, role)
		return err
	})
}

func (s *server) SetMember(ctx context.Context, r SetMemberRequestObject) (SetMemberResponseObject, error) {
	role := string(r.Body.Role)
	return SetMember204Response{}, s.member(ctx, r.MatterId, r.PersonId, &role)
}

func (s *server) RemoveMember(ctx context.Context, r RemoveMemberRequestObject) (RemoveMemberResponseObject, error) {
	return RemoveMember204Response{}, s.member(ctx, r.MatterId, r.PersonId, nil)
}

const maxUpload = 200 << 20

func (s *server) ListDocuments(ctx context.Context, r ListDocumentsRequestObject) (ListDocumentsResponseObject, error) {
	var out []Document
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matters WHERE id=$1`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, name, bytes, CASE WHEN late THEN 'failed' ELSE status END, CASE WHEN late THEN 'The upload didn''t finish. Upload the file again.' ELSE problem END, pages, warnings, created_at, folder_id
			FROM (SELECT *, status='uploading' AND created_at < now() - interval '1 hour' AS late FROM core.documents WHERE matter_id=$1) d ORDER BY created_at DESC, id`, r.MatterId)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d Document, err error) {
			return d, row.Scan(&d.Id, &d.Name, &d.Bytes, &d.Status, &d.Problem, &d.Pages, &d.Warnings, &d.CreatedAt, &d.FolderId)
		})
		return err
	})
	return ListDocuments200JSONResponse{Documents: out}, err
}

func (s *server) CreateDocument(ctx context.Context, r CreateDocumentRequestObject) (CreateDocumentResponseObject, error) {
	name, err := clean(&r.Body.Name, 255, true)
	if ext := strings.ToLower(filepath.Ext(name)); err != nil || ext != ".pdf" && ext != ".docx" || r.Body.Bytes < 1 || r.Body.Bytes > maxUpload {
		return nil, errInvalid
	}
	id, me := uuid.Must(uuid.NewV7()), who(ctx)
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := inMatter(ctx, tx, r.MatterId, r.Body.FolderId); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.documents (id,firm_id,matter_id,name,bytes,uploaded_by,folder_id) VALUES ($1,$2,$3,$4,$5,$6,$7)`, id, me.FirmID(), r.MatterId, name, r.Body.Bytes, me.PersonID(), r.Body.FolderId)
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO core.audit_events (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,'document.added',jsonb_build_object('document',$4::uuid))`, me.FirmID(), me.PersonID(), r.MatterId, id)
		}
		return err
	}); err != nil {
		return nil, err
	}
	url, err := s.files.UploadURL(ctx, files.Key(me.FirmID(), r.MatterId, id, "original"), r.Body.Bytes)
	return CreateDocument201JSONResponse{Id: id, UploadUrl: url}, err
}

func (s *server) DocumentUploaded(ctx context.Context, r DocumentUploadedRequestObject) (DocumentUploadedResponseObject, error) {
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.documents WHERE id=$1 AND matter_id=$2 AND core.can_edit(matter_id)`, r.DocumentId, r.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return DocumentUploaded202Response{}, s.jobs.ReadDocument(ctx, r.DocumentId)
}
