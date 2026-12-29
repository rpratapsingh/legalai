// Package filejobs lets background jobs continue someone's upload, for as long
// as that person still has access.
package filejobs

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
)

type Server struct {
	pb.UnimplementedFileJobServiceServer
	DB  *firmdb.DB
	Key ed25519.PrivateKey
}

func (s *Server) open(ctx context.Context, document string) (uuid.UUID, authz.AccessScope, *pb.OpenJobResponse, error) {
	id, err := uuid.Parse(document)
	if err != nil {
		return id, authz.AccessScope{}, nil, pgx.ErrNoRows
	}
	var firm, person, matter uuid.UUID
	out := &pb.OpenJobResponse{}
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, person, matter, file_name, size FROM core.file_job($1)`, id).Scan(&firm, &person, &matter, &out.Name, &out.Bytes)
	}); err != nil {
		return id, authz.AccessScope{}, nil, err
	}
	token, err := authz.Issue(s.Key, firm, person, time.Now())
	if err != nil {
		return id, authz.AccessScope{}, nil, err
	}
	who, err := authz.Verify(s.Key.Public().(ed25519.PublicKey), token)
	if err != nil {
		return id, who, nil, err
	}
	out.Scope, out.FirmId, out.MatterId = token, firm.String(), matter.String()
	// The person may have been removed or walled off since the upload began.
	return id, who, out, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT kind, path FROM core.files WHERE firm_id = core.my_firm() AND id = $2 AND core.can_edit($1)`, matter, id).Scan(&out.Kind, &out.Path)
	})
}

func (s *Server) OpenJob(ctx context.Context, in *pb.OpenJobRequest) (*pb.OpenJobResponse, error) {
	_, _, out, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}

func (s *Server) ReportProgress(ctx context.Context, in *pb.ReportProgressRequest) (*pb.ReportProgressResponse, error) {
	id, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	var warnings []byte
	if in.Warnings != nil {
		warnings, _ = json.Marshal(in.Warnings)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT core.file_progress($1,$2,$3,$4,$5)`, id, in.Status, in.Problem, in.Pages, warnings); err != nil || in.Kind == "" {
			return err
		}
		if !kinds[in.Kind] {
			return status.Error(codes.InvalidArgument, "no such kind of file")
		}
		// Set once, by the check. A file's kind never changes after.
		_, err := tx.Exec(ctx, `UPDATE core.files SET kind = $2 WHERE firm_id = core.my_firm() AND id = $1 AND kind = ''`, id, in.Kind)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return &pb.ReportProgressResponse{}, nil
}

// NoteFingerprint keeps the SHA-256 of a file's bytes and says which file of the
// same matter, if any, has the same bytes. The fingerprint is never logged.
func (s *Server) NoteFingerprint(ctx context.Context, in *pb.NoteFingerprintRequest) (*pb.NoteFingerprintResponse, error) {
	if len(in.Sha256) != sha256.Size {
		return nil, status.Error(codes.InvalidArgument, "a fingerprint is 32 bytes")
	}
	id, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	out := &pb.NoteFingerprintResponse{}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var same *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT same_as FROM core.file_fingerprint($1,$2)`, id, in.Sha256).Scan(&same)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if same != nil {
			out.SameAs = same.String()
		}
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}

var kinds = map[string]bool{"pdf": true, "word": true, "excel": true, "powerpoint": true, "image": true, "email": true, "archive": true}

// mostParts and deepest keep a zip of zips from filling a matter.
const mostParts, deepest = 2000, 3

// AddPart adds a file that came out of a zip or an e-mail, as the person who
// uploaded that one. It lands in the same folder, keeps the path it had inside
// the zip, and is read like any upload. Its activity names the file it came from.
func (s *Server) AddPart(ctx context.Context, in *pb.AddPartRequest) (*pb.AddPartResponse, error) {
	part, err := uuid.Parse(in.PartId)
	name := strings.TrimSpace(in.Name)
	if err != nil || part == uuid.Nil || name == "" || len(name) > 255 || in.Bytes < 1 || len(in.Path) > 500 || strings.Contains(in.Path, "..") || strings.HasPrefix(in.Path, "/") {
		return nil, status.Error(codes.InvalidArgument, "send a part ID, a name, a path inside the file and a size")
	}
	parent, who, job, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	if part == parent {
		return nil, status.Error(codes.InvalidArgument, "a part is a file of its own")
	}
	path := strings.Trim(strings.Join([]string{job.Path, in.Path}, "/"), "/")
	out := &pb.AddPartResponse{}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		// The ancestors are counted, so a zip inside a zip inside a zip stops here.
		var depth, parts int
		if err := tx.QueryRow(ctx, `WITH RECURSIVE up(id, part_of, n) AS (
				SELECT id, part_of, 1 FROM core.files WHERE firm_id = core.my_firm() AND id = $1 AND kind IN ('archive','email')
				UNION ALL SELECT f.id, f.part_of, up.n + 1 FROM core.files f JOIN up ON f.firm_id = core.my_firm() AND f.id = up.part_of WHERE up.n < 10)
			SELECT coalesce(max(n), 0), (SELECT count(*) FROM core.files WHERE firm_id = core.my_firm() AND part_of = $1) FROM up`, parent).Scan(&depth, &parts); err != nil {
			return err
		}
		if depth == 0 || depth > deepest || parts >= mostParts {
			return nil
		}
		done, err := tx.Exec(ctx, `INSERT INTO core.files (id, firm_id, matter_id, name, bytes, uploaded_by, folder_id, path, part_of)
			SELECT $2, p.firm_id, p.matter_id, $3, $4, core.me(), p.folder_id, $5, p.id FROM core.files p
			WHERE p.firm_id = core.my_firm() AND p.id = $1
			ON CONFLICT (firm_id, id) DO NOTHING`, parent, part, name, in.Bytes, path)
		if err != nil {
			return err
		}
		out.Added = true
		if done.RowsAffected() == 0 {
			return nil // a try that already added it
		}
		_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail)
			VALUES (core.my_firm(), core.me(), $1, 'file.added', jsonb_build_object('file', $2::uuid, 'from', $3::uuid))`, job.MatterId, part, parent)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}
