package api

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/microsoft"
)

// Files from SharePoint and OneDrive: the firm's connection, each person's own account,
// and adding what is behind a link.

// linkTime is how long a big folder may take to list. Adding its files takes some seconds more.
const linkTime = 40 * time.Second

func (s *server) GetMicrosoft(ctx context.Context, _ GetMicrosoftRequestObject) (GetMicrosoftResponseObject, error) {
	if s.ms == nil {
		return GetMicrosoft200JSONResponse{}, nil
	}
	x, err := s.ms.State(ctx)
	return GetMicrosoft200JSONResponse{Ready: x.Ready, Firm: x.Firm, Mine: x.Mine, Address: x.Address, At: x.At, By: x.By}, err
}

func code(x microsoft.SignIn) MicrosoftCode {
	return MicrosoftCode{Code: x.Code, Address: x.Address, Ends: x.Ends, Pause: x.Pause}
}

func (s *server) ConnectFirm(ctx context.Context, _ ConnectFirmRequestObject) (ConnectFirmResponseObject, error) {
	x, err := s.ms.Start(ctx, true)
	return ConnectFirm200JSONResponse(code(x)), err
}

func (s *server) ConnectMicrosoft(ctx context.Context, _ ConnectMicrosoftRequestObject) (ConnectMicrosoftResponseObject, error) {
	x, err := s.ms.Start(ctx, false)
	return ConnectMicrosoft200JSONResponse(code(x)), err
}

func (s *server) FinishMicrosoft(ctx context.Context, _ FinishMicrosoftRequestObject) (FinishMicrosoftResponseObject, error) {
	state, err := s.ms.Finish(ctx)
	return FinishMicrosoft200JSONResponse{State: MicrosoftEnding(state)}, err
}

func (s *server) DisconnectFirm(ctx context.Context, _ DisconnectFirmRequestObject) (DisconnectFirmResponseObject, error) {
	return DisconnectFirm204Response{}, s.ms.End(ctx, true)
}

func (s *server) DisconnectMicrosoft(ctx context.Context, _ DisconnectMicrosoftRequestObject) (DisconnectMicrosoftResponseObject, error) {
	return DisconnectMicrosoft204Response{}, s.ms.End(ctx, false)
}

// look asks Microsoft only for someone who may add files to this matter.
func (s *server) look(ctx context.Context, matter uuid.UUID, folder *uuid.UUID, link string) ([]microsoft.Found, string, error) {
	link, err := clean(&link, 2000, true)
	if err != nil {
		return nil, "", err
	}
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matters WHERE id = $1 AND core.can_edit(id)`, matter).Scan(&one); err != nil {
			return err
		}
		return inMatter(ctx, tx, matter, folder)
	}); err != nil {
		return nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, linkTime)
	defer cancel()
	return s.ms.Look(ctx, link)
}

// left says why a file cannot be added, by the same rules as an upload.
func left(f microsoft.Found) LinkedFileLeft {
	name, err := clean(&f.Name, 255, true)
	_, perr := folderPath(&f.Path)
	switch {
	case f.Malware:
		return LeftMalware
	case err != nil || perr != nil || !uploadable[strings.ToLower(filepath.Ext(name))]:
		return LeftType
	case f.Bytes < 1 || f.Bytes > maxUpload:
		return LeftSize
	}
	return LeftNot
}

func (s *server) LookAtLink(ctx context.Context, r LookAtLinkRequestObject) (LookAtLinkResponseObject, error) {
	all, why, err := s.look(ctx, r.MatterId, nil, r.Body.Link)
	out := LinkContents{Files: []LinkedFile{}, Problem: LinkProblem(why)}
	for _, f := range all {
		out.Files = append(out.Files, LinkedFile{Key: f.Key, Name: f.Name, Path: f.Path, Bytes: f.Bytes, Left: left(f)})
	}
	return LookAtLink200JSONResponse(out), err
}

func (s *server) AddFromLink(ctx context.Context, r AddFromLinkRequestObject) (AddFromLinkResponseObject, error) {
	// The link is read again, so a name, a size or a file is never the browser's word.
	all, why, err := s.look(ctx, r.MatterId, r.Body.FolderId, r.Body.Link)
	if err != nil || why != "" {
		return AddFromLink202JSONResponse{Problem: LinkProblem(why)}, err
	}
	all = slices.DeleteFunc(all, func(f microsoft.Found) bool { return left(f) != LeftNot || !slices.Contains(r.Body.Keys, f.Key) })
	if len(all) == 0 {
		return nil, errInvalid
	}
	me, made := who(ctx), []uuid.UUID{}
	if err := s.db.Write(ctx, me, func(tx pgx.Tx) error {
		if err := inMatter(ctx, tx, r.MatterId, r.Body.FolderId); err != nil {
			return err
		}
		for _, f := range all {
			id := uuid.Must(uuid.NewV7())
			path, err := folderPath(&f.Path)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,folder_id,path) VALUES ($1,core.my_firm(),$2,$3,$4,core.me(),$5,$6)`,
				id, r.MatterId, strings.TrimSpace(f.Name), f.Bytes, r.Body.FolderId, path); err != nil {
				return err
			}
			if err := s.ms.Remember(ctx, tx, me, id, r.Body.Link, f); err != nil {
				return err
			}
			if err := activity.Note(ctx, tx, &r.MatterId, "file.added", map[string]any{"file": id, "what": activity.Word("sharepoint")}); err != nil {
				return err
			}
			made = append(made, id)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, id := range made {
		if err := s.jobs.ReadFile(ctx, id); err != nil {
			return nil, err // the rest is shown as not finished, as an upload would be
		}
	}
	return AddFromLink202JSONResponse{Added: len(made)}, nil
}
