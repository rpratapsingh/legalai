// Package filejobs lets background jobs continue someone's upload, for as long
// as that person still has access.
package filejobs

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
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
	"legalai.local/legalai/services/core/internal/usage"
)

type Server struct {
	pb.UnimplementedFileJobServiceServer
	DB     *firmdb.DB
	Key    ed25519.PrivateKey
	Bring  Bringer // nil: no file comes from Microsoft
	Briefs Briefer // nil: nothing goes over the matter after its files are read
}

// Briefer starts, or nudges, the work of going over a whole matter.
type Briefer interface {
	Brief(ctx context.Context, matter, work uuid.UUID) error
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

// Bringer fetches a file that was added by a link.
type Bringer interface {
	Collect(ctx context.Context, who authz.AccessScope, matter, file uuid.UUID, most int64) (problem string, err error)
}

// MostBytes is the largest file that is taken, uploaded or fetched.
const MostBytes = 200 << 20

func (s *Server) CollectFile(ctx context.Context, in *pb.CollectFileRequest) (*pb.CollectFileResponse, error) {
	id, who, job, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	if s.Bring == nil {
		return &pb.CollectFileResponse{}, nil
	}
	matter, err := uuid.Parse(job.MatterId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	problem, err := s.Bring.Collect(ctx, who, matter, id, MostBytes)
	if err != nil {
		return nil, rpcerr.Status(ctx, "fetching a file", err)
	}
	return &pb.CollectFileResponse{Problem: problem}, nil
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
		if _, err := tx.Exec(ctx, `SELECT core.file_progress($1,$2,$3,$4,$5)`, id, in.Status, in.Problem, in.Pages, warnings); err != nil {
			return err
		}
		if err := figuresRead(ctx, tx, id, in); err != nil || in.Kind == "" {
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
	if in.Status == "ready" {
		s.nudge(ctx, who, id)
	}
	return &pb.ReportProgressResponse{}, nil
}

// nudge asks for the matter to be gone over once its files are read, as the
// person whose file was just read. One piece of work waits for each person until
// it begins, so a folder of files starts it once. It never stops the file.
func (s *Server) nudge(ctx context.Context, who authz.AccessScope, file uuid.UUID) {
	if s.Briefs == nil {
		return
	}
	var matter, work uuid.UUID
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var on bool
		if err := tx.QueryRow(ctx, `SELECT f.matter_id, m.auto_work FROM core.files f JOIN core.firms m ON m.id = f.firm_id WHERE f.firm_id = core.my_firm() AND f.id = $1`, file).Scan(&matter, &on); err != nil || !on {
			matter = uuid.Nil
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id FROM core.work WHERE firm_id = core.my_firm() AND matter_id = $1 AND started_by = core.me()
			AND kind = 'brief' AND NOT ended AND NOT begun AND expires_at > now() + interval '1 day' ORDER BY created_at DESC LIMIT 1`, matter).Scan(&work)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := usage.Check(ctx, tx); err != nil {
			matter = uuid.Nil
			if errors.Is(err, rpcerr.ErrOverLimit) {
				return nil
			}
			return err
		}
		work = uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO core.work (id, firm_id, matter_id, started_by, kind) VALUES ($1, core.my_firm(), $2, core.me(), 'brief')`, work, matter); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id, person_id, matter_id, action, detail) VALUES (core.my_firm(), core.me(), $1, 'work.started', jsonb_build_object('work', $2::uuid, 'kind', 'brief'))`, matter, work)
		return err
	})
	if err == nil && matter != uuid.Nil {
		err = s.Briefs.Brief(ctx, matter, work)
	}
	if err != nil {
		slog.WarnContext(ctx, "the matter will not be gone over by itself", "file", file, "error", err.Error())
	}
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

// mostDoubts keeps one hard file from filling the list a lawyer works through.
const mostDoubts = 200

// figuresRead keeps whether a file's figures were read the same twice, and each
// line that was not, for a lawyer to look at. Only a file just made ready has them.
func figuresRead(ctx context.Context, tx pgx.Tx, file uuid.UUID, in *pb.ReportProgressRequest) error {
	if in.Status != "ready" {
		return nil
	}
	if in.Figures != "" && in.Figures != "checked" && in.Figures != "partly" {
		return status.Error(codes.InvalidArgument, "figures are checked, partly checked, or not there")
	}
	if _, err := tx.Exec(ctx, `UPDATE core.files SET figures = $2 WHERE firm_id = core.my_firm() AND id = $1`, file, in.Figures); err != nil {
		return err
	}
	for i, d := range in.Doubts {
		if i == mostDoubts {
			break
		}
		if d.Page < 1 || d.ReadAs == "" || len(d.ReadAs) > 2000 || len(d.Second) > 2000 {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO core.readings_to_check (firm_id, matter_id, file_id, page, read_as, second)
			SELECT firm_id, matter_id, id, $2, $3, $4 FROM core.files WHERE firm_id = core.my_firm() AND id = $1
			ON CONFLICT DO NOTHING`, file, d.Page, d.ReadAs, d.Second); err != nil {
			return err
		}
	}
	return nil
}

// MayDescribe says whether legalAI may describe this file by itself now.
func (s *Server) MayDescribe(ctx context.Context, in *pb.MayDescribeRequest) (*pb.MayDescribeResponse, error) {
	_, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	out := &pb.MayDescribeResponse{}
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT auto_work FROM core.firms WHERE id = core.my_firm()`).Scan(&out.May); err != nil || !out.May {
			return err
		}
		if err := usage.Check(ctx, tx); err != nil {
			out.May = false
			if errors.Is(err, rpcerr.ErrOverLimit) {
				return nil // the limit is used up: the file is read, not described
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}

var docTypes = map[string]bool{"contract": true, "correspondence": true, "evidence": true, "court_order": true, "invoice": true, "other": true}

// Describe keeps what was drawn from a file: a title, the date it bears, its kind
// and a short summary, with the passages the summary quotes. A lawyer can change
// the title and the kind later; a description never overwrites their change.
func (s *Server) Describe(ctx context.Context, in *pb.DescribeRequest) (*pb.DescribeResponse, error) {
	title, summary := strings.TrimSpace(in.Title), strings.TrimSpace(in.Summary)
	var date *time.Time
	if in.Date != "" {
		d, err := time.Parse(time.DateOnly, in.Date)
		if err != nil || d.Year() < 1900 || d.Year() > 2200 {
			return nil, status.Error(codes.InvalidArgument, "a date is YYYY-MM-DD")
		}
		date = &d
	}
	if !docTypes[in.DocType] || len([]rune(title)) > 200 || len([]rune(summary)) > 2000 || len(in.Sources) > 40 {
		return nil, status.Error(codes.InvalidArgument, "send a short title, a known kind and a short summary")
	}
	sources := make([]map[string]any, 0, len(in.Sources))
	for _, src := range in.Sources {
		if _, err := uuid.Parse(src.PassageId); err != nil || src.Page < 1 || len(src.Quote) > 500 {
			return nil, status.Error(codes.InvalidArgument, "a source is a passage, a page and a short quote")
		}
		sources = append(sources, map[string]any{"passageId": src.PassageId, "page": src.Page, "quote": src.Quote})
	}
	used, _ := json.Marshal(sources)
	// A file is described while it is made searchable, before it is ready, so the
	// job still has the uploader's identity. A ready file takes no job's changes.
	id, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.files SET title = CASE WHEN title = '' THEN $2 ELSE title END, doc_date = coalesce(doc_date, $3),
				doc_type = CASE WHEN doc_type = '' THEN $4 ELSE doc_type END, summary = $5, summary_sources = $6
			WHERE firm_id = core.my_firm() AND id = $1`, id, title, date, in.DocType, summary, used)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO core.file_steps (firm_id, matter_id, file_id, step)
			SELECT firm_id, matter_id, id, 'described' FROM core.files WHERE firm_id = core.my_firm() AND id = $1
			ON CONFLICT DO NOTHING`, id)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return &pb.DescribeResponse{}, nil
}
