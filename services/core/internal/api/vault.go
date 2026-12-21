package api

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/services/core/internal/wordfile"
)

func isPg(err error, code string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code
}

// one turns "nothing changed" into "not found". The row rules skip what a person
// may not change, so a viewer and a stranger get the same answer.
func one(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// record keeps who did what in the audit list, by ID and never by name.
func record(ctx context.Context, tx pgx.Tx, project uuid.UUID, action, what string, ids ...uuid.UUID) error {
	me := who(ctx)
	_, err := tx.Exec(ctx, `INSERT INTO core.audit_events (firm_id,user_id,project_id,action,detail) VALUES ($1,$2,$3,$4,jsonb_build_object($5::text,$6::uuid[]))`,
		me.FirmID(), me.UserID(), project, action, what, ids)
	return err
}

func (s *server) ListFolders(ctx context.Context, r ListFoldersRequestObject) (ListFoldersResponseObject, error) {
	var out []Folder
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.projects WHERE id=$1`, r.ProjectId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, name FROM core.folders WHERE project_id=$1 ORDER BY lower(name)`, r.ProjectId)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Folder])
		return err
	})
	return ListFolders200JSONResponse{Folders: out}, err
}

func (s *server) CreateFolder(ctx context.Context, r CreateFolderRequestObject) (CreateFolderResponseObject, error) {
	name, err := clean(&r.Body.Name, 100, true)
	if err != nil {
		return nil, err
	}
	f, me := Folder{Id: uuid.Must(uuid.NewV7()), Name: name}, who(ctx)
	err = s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO core.folders (id,firm_id,project_id,name,created_by) VALUES ($1,$2,$3,$4,$5)`, f.Id, me.FirmID(), r.ProjectId, name, me.UserID()); err != nil {
			return err
		}
		return record(ctx, tx, r.ProjectId, "folder.created", "folder", f.Id)
	})
	if isPg(err, "23505") {
		return CreateFolder409Response{}, nil
	}
	return CreateFolder201JSONResponse(f), err
}

func (s *server) RenameFolder(ctx context.Context, r RenameFolderRequestObject) (RenameFolderResponseObject, error) {
	name, err := clean(&r.Body.Name, 100, true)
	if err != nil {
		return nil, err
	}
	err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, `UPDATE core.folders SET name=$3 WHERE id=$1 AND project_id=$2`, r.FolderId, r.ProjectId, name)); err != nil {
			return err
		}
		return record(ctx, tx, r.ProjectId, "folder.renamed", "folder", r.FolderId)
	})
	if isPg(err, "23505") {
		return RenameFolder409Response{}, nil
	}
	return RenameFolder204Response{}, err
}

// DeleteFolder refuses while files are inside. The database decides that, so a
// file moved in at the same moment is never lost.
func (s *server) DeleteFolder(ctx context.Context, r DeleteFolderRequestObject) (DeleteFolderResponseObject, error) {
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, `DELETE FROM core.folders WHERE id=$1 AND project_id=$2`, r.FolderId, r.ProjectId)); err != nil {
			return err
		}
		return record(ctx, tx, r.ProjectId, "folder.deleted", "folder", r.FolderId)
	})
	if isPg(err, "23503") {
		return DeleteFolder409Response{}, nil
	}
	return DeleteFolder204Response{}, err
}

// inMatter says "not found" for a folder of another matter.
func inMatter(ctx context.Context, tx pgx.Tx, project uuid.UUID, folder *uuid.UUID) error {
	if folder == nil {
		return nil
	}
	var one int
	return tx.QueryRow(ctx, `SELECT 1 FROM core.folders WHERE id=$1 AND project_id=$2`, *folder, project).Scan(&one)
}

func (s *server) MoveDocuments(ctx context.Context, r MoveDocumentsRequestObject) (MoveDocumentsResponseObject, error) {
	ids := map[uuid.UUID]bool{}
	for _, id := range r.Body.DocumentIds {
		ids[id] = true
	}
	if len(ids) == 0 || len(r.Body.DocumentIds) > 500 {
		return nil, errInvalid
	}
	return MoveDocuments204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := inMatter(ctx, tx, r.ProjectId, r.Body.FolderId); err != nil {
			return err
		}
		moved, err := tx.Exec(ctx, `UPDATE core.documents SET folder_id=$3 WHERE project_id=$1 AND id=ANY($2)`, r.ProjectId, r.Body.DocumentIds, r.Body.FolderId)
		if err != nil {
			return err
		}
		if int(moved.RowsAffected()) != len(ids) {
			return pgx.ErrNoRows // undoes the rest
		}
		return record(ctx, tx, r.ProjectId, "document.moved", "documents", r.Body.DocumentIds...)
	})
}

func (s *server) SearchDocuments(ctx context.Context, r SearchDocumentsRequestObject) (SearchDocumentsResponseObject, error) {
	q, err := clean(&r.Body.Query, 200, true)
	if err != nil {
		return nil, err
	}
	if err := s.change(ctx, `SELECT core.log_use($1,'files.searched',NULL)`, r.ProjectId); err != nil {
		return nil, err
	}
	found, err := s.search.SearchProject(authz.Pass(ctx, who(ctx)), &spb.SearchProjectRequest{ProjectId: r.ProjectId.String(), Query: q, Limit: 20})
	if err != nil {
		return nil, err
	}
	out := SearchDocuments200JSONResponse{Hits: []DocumentHit{}, KeywordOnly: found.KeywordOnly}
	for _, p := range found.Passages {
		h, err := hit(p)
		if err != nil {
			return nil, err
		}
		out.Hits = append(out.Hits, h)
	}
	return out, nil
}

func hit(p *spb.Passage) (h DocumentHit, err error) {
	id, e1 := uuid.Parse(p.Id)
	document, e2 := uuid.Parse(p.DocumentId)
	return DocumentHit{PassageId: id, DocumentId: document, Name: p.DocumentName, Page: int(p.Page), Text: p.Text}, errors.Join(e1, e2)
}

// FindPassage names the file and page of a cited passage. search checks access,
// and the document must also belong to the matter in the address.
func (s *server) FindPassage(ctx context.Context, r FindPassageRequestObject) (FindPassageResponseObject, error) {
	found, err := s.search.GetContext(authz.Pass(ctx, who(ctx)), &spb.GetContextRequest{Id: r.PassageId.String()})
	if err != nil {
		return nil, err
	}
	for _, p := range found.Passages {
		if p.Id != r.PassageId.String() {
			continue // a neighbour
		}
		h, err := hit(p)
		if err != nil {
			return nil, err
		}
		err = s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT name FROM core.documents WHERE id=$1 AND project_id=$2`, h.DocumentId, r.ProjectId).Scan(&h.Name)
		})
		return FindPassage200JSONResponse(h), err
	}
	return nil, pgx.ErrNoRows
}

// LinkDocument gives a link to one file, for someone who may open it now. The
// link lasts about a minute, so a copied one is soon worthless.
func (s *server) LinkDocument(ctx context.Context, r LinkDocumentRequestObject) (LinkDocumentResponseObject, error) {
	out, me, save := FileLink{Kind: Pdf}, who(ctx), r.Params.Save != nil && *r.Params.Save
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT name FROM core.documents WHERE id=$1 AND project_id=$2 AND status='ready'`, r.DocumentId, r.ProjectId).Scan(&out.Name); err != nil {
			return err
		}
		if save {
			return record(ctx, tx, r.ProjectId, "document.saved", "document", r.DocumentId)
		}
		return record(ctx, tx, r.ProjectId, "document.opened", "document", r.DocumentId)
	}); err != nil {
		return nil, err
	}
	part := "original"
	if strings.EqualFold(filepath.Ext(out.Name), ".docx") {
		if out.Kind = Word; !save {
			out.Kind, part = Text, "text.json"
		}
	}
	var err error
	out.Url, err = s.files.OpenURL(ctx, files.Key(me.FirmID(), r.ProjectId, r.DocumentId, part))
	return LinkDocument200JSONResponse(out), err
}

// ReadAsTemplate gives the wording of a file that was scanned when it was added.
// It is not stored, so the person still suggests it like anything else.
func (s *server) ReadAsTemplate(ctx context.Context, r ReadAsTemplateRequestObject) (ReadAsTemplateResponseObject, error) {
	me := who(ctx)
	var name string
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT name FROM core.documents WHERE id=$1 AND project_id=$2 AND status='ready'`, r.DocumentId, r.ProjectId).Scan(&name); err != nil {
			return err
		}
		return record(ctx, tx, r.ProjectId, "document.opened", "document", r.DocumentId)
	}); err != nil {
		return nil, err
	}
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonNotWord}, nil
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, me), unlockTime)
	defer cancel()
	all, outcome, err := wordfile.Read(c, s.word, r.ProjectId, r.DocumentId)
	if err != nil {
		return nil, errors.New("the file could not be read just now")
	}
	switch outcome {
	case ipb.WordOutcome_WORD_OUTCOME_DONE:
	case ipb.WordOutcome_WORD_OUTCOME_NOT_WORD:
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonNotWord}, nil
	case ipb.WordOutcome_WORD_OUTCOME_TOO_BIG:
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonTooBig}, nil
	default:
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonUnreadable}, nil
	}
	parts := wordfile.Sections(all)
	if len(parts) == 0 {
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonEmpty}, nil
	}
	if len(parts) > mostSections {
		return ReadAsTemplate422JSONResponse{Reason: WordProblemReasonTooBig}, nil
	}
	out := ReadAsTemplate200JSONResponse{}
	for _, p := range parts {
		out.Sections = append(out.Sections, LibrarySection(p))
	}
	return out, nil
}

// unlockTime is shorter than the minute after which the gateway gives up.
const unlockTime = 50 * time.Second

// UnlockDocument passes the password on once and forgets it. Nothing here may
// log, store or return the request.
func (s *server) UnlockDocument(ctx context.Context, r UnlockDocumentRequestObject) (UnlockDocumentResponseObject, error) {
	if n := len([]rune(r.Body.Password)); n == 0 || n > 500 {
		return nil, errInvalid
	}
	me := who(ctx)
	var left, wait int
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tries_left, wait_minutes FROM core.claim_password_try($1,$2)`, r.ProjectId, r.DocumentId).Scan(&left, &wait)
	}); err != nil {
		return nil, err
	}
	if left < 0 {
		return UnlockDocument429JSONResponse{Minutes: wait}, nil
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, me), unlockTime)
	defer cancel()
	done, err := s.unlock.Unlock(c, &ipb.UnlockRequest{ProjectId: r.ProjectId.String(), DocumentId: r.DocumentId.String(), Password: r.Body.Password})
	if err != nil {
		return nil, errors.New("the file could not be unlocked just now")
	}
	switch done.Outcome {
	case ipb.Outcome_OUTCOME_UNLOCKED:
	case ipb.Outcome_OUTCOME_UNREADABLE:
		return UnlockDocument422JSONResponse{Reason: StillLockedReasonUnreadable, TriesLeft: left}, nil
	default:
		return UnlockDocument422JSONResponse{Reason: StillLockedReasonWrongPassword, TriesLeft: left}, nil
	}
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT core.document_unlocked($1,$2,$3)`, r.ProjectId, r.DocumentId, done.Bytes); err != nil {
			return err
		}
		return record(ctx, tx, r.ProjectId, "document.unlocked", "document", r.DocumentId)
	}); err != nil {
		return nil, err
	}
	if err := s.jobs.ReadUnlocked(ctx, r.DocumentId); err != nil {
		return nil, errors.Join(err, s.db.Write(context.WithoutCancel(ctx), me, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT core.document_locked_again($1)`, r.DocumentId)
			return err
		}))
	}
	return UnlockDocument202Response{}, nil
}
