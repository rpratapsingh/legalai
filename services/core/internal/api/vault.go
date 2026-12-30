package api

import (
	"context"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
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
	"legalai.local/legalai/services/core/internal/filesteps"
	"legalai.local/legalai/services/core/internal/wordfile"
)

// one turns "nothing changed" into "not found". The row rules skip what a person
// may not change, so a viewer and a stranger get the same answer.
func one(tag pgconn.CommandTag, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// record keeps who did what in the audit list, by ID and never by name.
func record(ctx context.Context, tx pgx.Tx, matter uuid.UUID, action, what string, ids ...uuid.UUID) error {
	me := who(ctx)
	_, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,$4,jsonb_build_object($5::text,$6::uuid[]))`,
		me.FirmID(), me.PersonID(), matter, action, what, ids)
	return err
}

func (s *server) ListFolders(ctx context.Context, r ListFoldersRequestObject) (ListFoldersResponseObject, error) {
	var out []Folder
	if err := s.opens(ctx, r.MatterId); err != nil {
		return nil, err
	}
	err := s.db.Read(ctx, who(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, name FROM core.folders WHERE matter_id=$1 ORDER BY lower(name)`, r.MatterId)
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
		if _, err := tx.Exec(ctx, `INSERT INTO core.folders (id,firm_id,matter_id,name,created_by) VALUES ($1,$2,$3,$4,$5)`, f.Id, me.FirmID(), r.MatterId, name, me.PersonID()); err != nil {
			return err
		}
		return record(ctx, tx, r.MatterId, "folder.created", "folder", f.Id)
	})
	if rpcerr.Of(err) == rpcerr.Taken {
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
		if err := one(tx.Exec(ctx, `UPDATE core.folders SET name=$3 WHERE id=$1 AND matter_id=$2`, r.FolderId, r.MatterId, name)); err != nil {
			return err
		}
		return record(ctx, tx, r.MatterId, "folder.renamed", "folder", r.FolderId)
	})
	if rpcerr.Of(err) == rpcerr.Taken {
		return RenameFolder409Response{}, nil
	}
	return RenameFolder204Response{}, err
}

// DeleteFolder refuses while files are inside. The database decides that, so a
// file moved in at the same moment is never lost.
func (s *server) DeleteFolder(ctx context.Context, r DeleteFolderRequestObject) (DeleteFolderResponseObject, error) {
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := one(tx.Exec(ctx, `DELETE FROM core.folders WHERE id=$1 AND matter_id=$2`, r.FolderId, r.MatterId)); err != nil {
			return err
		}
		return record(ctx, tx, r.MatterId, "folder.deleted", "folder", r.FolderId)
	})
	if rpcerr.Of(err) == rpcerr.Invalid { // files still point at it
		return DeleteFolder409Response{}, nil
	}
	return DeleteFolder204Response{}, err
}

// inMatter says "not found" for a folder of another matter.
func inMatter(ctx context.Context, tx pgx.Tx, matter uuid.UUID, folder *uuid.UUID) error {
	if folder == nil {
		return nil
	}
	var one int
	return tx.QueryRow(ctx, `SELECT 1 FROM core.folders WHERE id=$1 AND matter_id=$2`, *folder, matter).Scan(&one)
}

func (s *server) MoveFiles(ctx context.Context, r MoveFilesRequestObject) (MoveFilesResponseObject, error) {
	ids := map[uuid.UUID]bool{}
	for _, id := range r.Body.FileIds {
		ids[id] = true
	}
	if len(ids) == 0 || len(r.Body.FileIds) > 500 {
		return nil, errInvalid
	}
	return MoveFiles204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		if err := inMatter(ctx, tx, r.MatterId, r.Body.FolderId); err != nil {
			return err
		}
		moved, err := tx.Exec(ctx, `UPDATE core.files SET folder_id=$3 WHERE matter_id=$1 AND id=ANY($2)`, r.MatterId, r.Body.FileIds, r.Body.FolderId)
		if err != nil {
			return err
		}
		if int(moved.RowsAffected()) != len(ids) {
			return pgx.ErrNoRows // undoes the rest
		}
		return record(ctx, tx, r.MatterId, "file.moved", "files", r.Body.FileIds...)
	})
}

func (s *server) SearchFiles(ctx context.Context, r SearchFilesRequestObject) (SearchFilesResponseObject, error) {
	q, err := clean(&r.Body.Query, 200, true)
	if err != nil {
		return nil, err
	}
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return activity.Use(ctx, tx, &r.MatterId, "files.searched", nil) }); err != nil {
		return nil, err
	}
	found, err := s.search.SearchMatter(authz.Pass(ctx, who(ctx)), &spb.SearchMatterRequest{MatterId: r.MatterId.String(), Query: q, Limit: 20})
	if err != nil {
		return nil, err
	}
	out := SearchFiles200JSONResponse{Hits: []FileHit{}, KeywordOnly: found.KeywordOnly}
	for _, p := range found.Passages {
		h, err := hit(p)
		if err != nil {
			return nil, err
		}
		out.Hits = append(out.Hits, h)
	}
	return out, nil
}

func hit(p *spb.Passage) (h FileHit, err error) {
	id, e1 := uuid.Parse(p.Id)
	document, e2 := uuid.Parse(p.FileId)
	return FileHit{PassageId: id, FileId: document, Name: p.FileName, Page: int(p.Page), Text: p.Text}, errors.Join(e1, e2)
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
			return tx.QueryRow(ctx, `SELECT name FROM core.files WHERE id=$1 AND matter_id=$2`, h.FileId, r.MatterId).Scan(&h.Name)
		})
		return FindPassage200JSONResponse(h), err
	}
	return nil, pgx.ErrNoRows
}

// LinkFile gives a link to one file, for someone who may open it now. The
// link lasts about a minute, so a copied one is soon worthless.
func (s *server) LinkFile(ctx context.Context, r LinkFileRequestObject) (LinkFileResponseObject, error) {
	out, me, save := FileLink{Kind: FileLinkKindPdf}, who(ctx), r.Params.Save != nil && *r.Params.Save
	var kind string
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT name, kind FROM core.files WHERE id=$1 AND matter_id=$2 AND status='ready'`, r.FileId, r.MatterId).Scan(&out.Name, &kind); err != nil {
			return err
		}
		if save {
			return record(ctx, tx, r.MatterId, "file.saved", "file", r.FileId)
		}
		return record(ctx, tx, r.MatterId, "file.opened", "file", r.FileId)
	}); err != nil {
		return nil, err
	}
	if kind == "" && strings.EqualFold(filepath.Ext(out.Name), ".docx") {
		kind = "word" // read before files had a kind
	}
	// A download is always the file as it came. To look at, a PDF and a photo open
	// as they are, a workbook as its sheets, and the rest as the text we read.
	part := "original"
	switch kind {
	case "", "pdf":
	case "image":
		out.Kind = FileLinkKindImage
	case "excel":
		if out.Kind = FileLinkKindSheet; !save {
			part = "text.json"
		}
	default:
		if out.Kind = FileLinkKindWord; !save {
			out.Kind, part = FileLinkKindText, "text.json"
		}
	}
	if r.Params.Text != nil && *r.Params.Text && !save {
		out.Kind, part = FileLinkKindText, "text.json"
	}
	var err error
	out.Url, err = s.files.OpenURL(ctx, files.Key(me.FirmID(), r.MatterId, r.FileId, part))
	return LinkFile200JSONResponse(out), err
}

// readWord gives the paragraphs of a Word file of the matter, or why it cannot. Opening it
// is written to the activity log.
func (s *server) readWord(ctx context.Context, matter, file uuid.UUID) ([]*ipb.WordParagraph, WordProblemReason, error) {
	me := who(ctx)
	var name string
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT name FROM core.files WHERE id=$1 AND matter_id=$2 AND status='ready'`, file, matter).Scan(&name); err != nil {
			return err
		}
		return record(ctx, tx, matter, "file.opened", "file", file)
	}); err != nil {
		return nil, "", err
	}
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return nil, WordProblemReasonNotWord, nil
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, me), unlockTime)
	defer cancel()
	all, outcome, err := wordfile.Read(c, s.word, matter, file)
	if err != nil {
		return nil, "", errors.New("the file could not be read just now")
	}
	switch outcome {
	case ipb.WordOutcome_WORD_OUTCOME_DONE:
	case ipb.WordOutcome_WORD_OUTCOME_NOT_WORD:
		return nil, WordProblemReasonNotWord, nil
	case ipb.WordOutcome_WORD_OUTCOME_TOO_BIG:
		return nil, WordProblemReasonTooBig, nil
	default:
		return nil, WordProblemReasonUnreadable, nil
	}
	return all, "", nil
}

// ReadAsTemplate gives the wording of a file that was scanned when it was added.
// It is not stored, so the person still suggests it like anything else.
func (s *server) ReadAsTemplate(ctx context.Context, r ReadAsTemplateRequestObject) (ReadAsTemplateResponseObject, error) {
	all, problem, err := s.readWord(ctx, r.MatterId, r.FileId)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return ReadAsTemplate422JSONResponse{Reason: problem}, nil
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

// UnlockFile passes the password on once and forgets it. Nothing here may
// log, store or return the request.
func (s *server) UnlockFile(ctx context.Context, r UnlockFileRequestObject) (UnlockFileResponseObject, error) {
	if n := len([]rune(r.Body.Password)); n == 0 || n > 500 {
		return nil, errInvalid
	}
	me := who(ctx)
	var left, wait int
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT tries_left, wait_minutes FROM core.claim_password_try($1,$2)`, r.MatterId, r.FileId).Scan(&left, &wait)
	}); err != nil {
		return nil, err
	}
	if left < 0 {
		return UnlockFile429JSONResponse{Minutes: wait}, nil
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, me), unlockTime)
	defer cancel()
	done, err := s.unlock.Unlock(c, &ipb.UnlockRequest{MatterId: r.MatterId.String(), FileId: r.FileId.String(), Password: r.Body.Password})
	if err != nil {
		return nil, errors.New("the file could not be unlocked just now")
	}
	switch done.Outcome {
	case ipb.Outcome_OUTCOME_UNLOCKED:
	case ipb.Outcome_OUTCOME_UNREADABLE:
		return UnlockFile422JSONResponse{Reason: StillLockedReasonUnreadable, TriesLeft: left}, nil
	default:
		return UnlockFile422JSONResponse{Reason: StillLockedReasonWrongPassword, TriesLeft: left}, nil
	}
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := filesteps.Unlocked(ctx, tx, r.MatterId, r.FileId, done.Bytes); err != nil {
			return err
		}
		return record(ctx, tx, r.MatterId, "file.unlocked", "file", r.FileId)
	}); err != nil {
		return nil, err
	}
	if err := s.jobs.ReadUnlocked(ctx, r.FileId); err != nil {
		return nil, errors.Join(err, s.db.Write(context.WithoutCancel(ctx), me, func(tx pgx.Tx) error {
			return filesteps.LockedAgain(ctx, tx, r.FileId)
		}))
	}
	return UnlockFile202Response{}, nil
}

// ReadCopy reads a file that was marked as a copy of another file in its matter.
func (s *server) ReadCopy(ctx context.Context, r ReadCopyRequestObject) (ReadCopyResponseObject, error) {
	me := who(ctx)
	var was *uuid.UUID
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		var err error
		if was, err = filesteps.ReadCopy(ctx, tx, r.MatterId, r.FileId); err != nil {
			return err
		}
		return record(ctx, tx, r.MatterId, "file.read_anyway", "file", r.FileId)
	}); err != nil {
		return nil, err
	}
	if err := s.jobs.ReadCopy(ctx, r.FileId); err != nil {
		return nil, errors.Join(err, s.db.Write(context.WithoutCancel(ctx), me, func(tx pgx.Tx) error {
			return filesteps.CopyAgain(ctx, tx, r.FileId, was)
		}))
	}
	return ReadCopy202Response{}, nil
}
