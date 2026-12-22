package work

import (
	"context"
	"legalai.local/legalai/libs/go/rpcerr"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/wordfile"
)

// Reader starts reading a new file, which scans it first.
type Reader interface {
	ReadFile(ctx context.Context, document uuid.UUID) error
}

const mostChanges = 200

var outcomes = map[ipb.WordOutcome]string{ipb.WordOutcome_WORD_OUTCOME_DONE: "made", ipb.WordOutcome_WORD_OUTCOME_NOT_WORD: "not_word", ipb.WordOutcome_WORD_OUTCOME_UNREADABLE: "unreadable",
	ipb.WordOutcome_WORD_OUTCOME_TOO_BIG: "too_big", ipb.WordOutcome_WORD_OUTCOME_NOTHING_TO_DO: "nothing"}

var reasons = map[ipb.WordReason]string{ipb.WordReason_WORD_REASON_NOT_FOUND: "not_found", ipb.WordReason_WORD_REASON_REPEATED: "repeated", ipb.WordReason_WORD_REASON_ALREADY_CHANGED: "already_changed", ipb.WordReason_WORD_REASON_OVERLAPS: "overlaps"}

func reason(r ipb.WordReason) string {
	if s := reasons[r]; s != "" {
		return s
	}
	return "not_possible" // a link, a locked field, a picture between the words and so on
}

// FindChanges reads the file as it was reviewed. The add-in compares it with the
// document that is open, so an edit is never made to words that have changed since.
func (s *Server) FindChanges(ctx context.Context, in *pb.FindChangesRequest) (*pb.FindChangesResponse, error) {
	matter, e1 := uuid.Parse(in.MatterId)
	document, e2 := uuid.Parse(in.FileId)
	if e1 != nil || e2 != nil || len(in.Changes) > mostChanges {
		return nil, status.Error(codes.InvalidArgument, "send a matter, a file and the changes")
	}
	who := authz.From(ctx)
	var name string
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT name FROM core.files WHERE id=$1 AND matter_id=$2 AND status='ready'`, document, matter).Scan(&name)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return &pb.FindChangesResponse{Outcome: "not_word"}, nil
	}
	all, outcome, err := wordfile.Read(authz.Pass(ctx, who), s.Word, matter, document)
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	if outcome != ipb.WordOutcome_WORD_OUTCOME_DONE {
		return &pb.FindChangesResponse{Outcome: outcomes[outcome]}, nil
	}
	out := &pb.FindChangesResponse{Outcome: "found"}
	last := wordfile.Last(all)
	for _, c := range in.Changes {
		at := &pb.ChangePlace{}
		if strings.TrimSpace(c.Old) != "" {
			p, exact, why := wordfile.Find(all, c.Old)
			if at.Paragraph, at.Old = p.GetText(), exact; p == nil {
				at.Reason = reason(why)
			}
		} else if at.Paragraph = last.GetText(); last == nil {
			at.Reason = reason(ipb.WordReason_WORD_REASON_NO_ROOM)
		}
		out.Places = append(out.Places, at)
	}
	return out, nil
}

// CopyWithChanges adds a copy of a Word file to its matter, with the changes as
// tracked changes in this person's name. The file itself stays as it is. The copy
// is read like an upload, so nobody can open it before it has been scanned. Asking
// again with the same ID gives the same copy.
func (s *Server) CopyWithChanges(ctx context.Context, request *pb.CopyWithChangesRequest) (*pb.CopyWithChangesResponse, error) {
	matter, e1 := uuid.Parse(request.MatterId)
	document, e2 := uuid.Parse(request.FileId)
	fresh, e3 := uuid.Parse(request.NewFileId)
	if e1 != nil || e2 != nil || e3 != nil || fresh == uuid.Nil || fresh == document || len(request.Changes) == 0 || len(request.Changes) > mostChanges {
		return nil, status.Error(codes.InvalidArgument, "send a matter, a file, a new ID and the changes")
	}
	who, now := authz.From(ctx), time.Now()
	var name, author, made string
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT d.name, coalesce((SELECT nullif(name,'') FROM core.people WHERE id=core.me()),'Lawyer'), coalesce((SELECT name FROM core.files WHERE id=$3 AND matter_id=$1 AND uploaded_by=core.me()),'')
			FROM core.files d WHERE d.id=$2 AND d.matter_id=$1 AND d.status='ready' AND core.can_edit(d.matter_id)`, matter, document, fresh).Scan(&name, &author, &made)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	if made != "" {
		if err := s.Reader.ReadFile(ctx, fresh); err != nil {
			return nil, rpcerr.Status(ctx, "work", err)
		}
		return &pb.CopyWithChangesResponse{Outcome: "made", Name: made}, nil
	}
	if !strings.EqualFold(filepath.Ext(name), ".docx") {
		return &pb.CopyWithChangesResponse{Outcome: "not_word"}, nil
	}
	ctx = authz.Pass(ctx, who)
	all, outcome, err := wordfile.Read(ctx, s.Word, matter, document)
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	if outcome != ipb.WordOutcome_WORD_OUTCOME_DONE {
		return &pb.CopyWithChangesResponse{Outcome: outcomes[outcome]}, nil
	}
	out := &pb.CopyWithChangesResponse{}
	refuse := func(why ipb.WordReason, which ...int32) {
		for _, i := range which {
			out.Refused = append(out.Refused, &pb.RefusedChange{Change: i, Reason: reason(why)})
		}
	}
	ask := &ipb.MakeEditedCopyRequest{MatterId: request.MatterId, FileId: request.FileId, NewFileId: request.NewFileId, Author: author, At: now.Unix()}
	var from [][]int32 // which changes each edit stands for
	var added []int32
	var words, notes []string
	for n, c := range request.Changes {
		i := int32(n)
		if strings.TrimSpace(c.Old) == "" {
			added, words = append(added, i), append(words, c.New)
			if c.Comment != "" {
				notes = append(notes, c.Comment)
			}
			continue
		}
		p, exact, why := wordfile.Find(all, c.Old)
		if p == nil {
			refuse(why, i)
			continue
		}
		ask.Edits, from = append(ask.Edits, &ipb.WordEdit{Paragraph: p.Number, Old: exact, New: c.New, Comment: c.Comment}), append(from, []int32{i})
	}
	// Only one insertion can follow a paragraph, so all new clauses go in together.
	if len(added) > 0 {
		if p := wordfile.Last(all); p != nil {
			ask.Edits, from = append(ask.Edits, &ipb.WordEdit{Paragraph: p.Number, New: strings.Join(words, "\n"), Comment: strings.Join(notes, "\n")}), append(from, added)
			out.AddedAfter = start(strings.TrimSpace(p.Label + " " + p.Text))
		} else {
			refuse(ipb.WordReason_WORD_REASON_NO_ROOM, added...)
		}
	}
	if len(ask.Edits) == 0 {
		out.Outcome = "nothing"
		return out, nil
	}
	done, err := s.Word.MakeEditedCopy(ctx, ask)
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	for _, r := range done.Refused {
		if int(r.Edit) >= len(from) || r.Edit < 0 {
			return nil, status.Error(codes.Unavailable, "try again")
		}
		refuse(r.Reason, from[r.Edit]...)
		if len(added) > 0 && int(r.Edit) == len(from)-1 {
			out.AddedAfter = ""
		}
	}
	if out.Outcome = outcomes[done.Outcome]; out.Outcome != "made" {
		out.AddedAfter = ""
		return out, nil
	}
	out.Name = copyName(name, now)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,folder_id) SELECT $1,firm_id,matter_id,$4,$5,core.me(),folder_id FROM core.files WHERE id=$2 AND matter_id=$3
			ON CONFLICT DO NOTHING`, fresh, document, matter, out.Name, done.Bytes); err != nil {
			return err
		}
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.files WHERE id=$1 AND matter_id=$2 AND uploaded_by=core.me()`, fresh, matter).Scan(&one); err != nil {
			return err // the ID belongs to another file
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,'file.edited',jsonb_build_object('file',$4::uuid,'from',$5::uuid))`, who.FirmID(), who.PersonID(), matter, fresh, document)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	if err := s.Reader.ReadFile(ctx, fresh); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

var india = time.FixedZone("IST", 5*3600+1800)

func copyName(name string, at time.Time) string {
	ext := filepath.Ext(name)
	base, end := []rune(strings.TrimSuffix(name, ext)), " (edits "+at.In(india).Format("2 Jan 2006, 15.04")+")"+ext
	return string(base[:min(len(base), 255-utf8.RuneCountInString(end))]) + end
}

// start is enough of a paragraph to find it by.
func start(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		return strings.TrimSpace(string(r[:80])) + "…"
	}
	return s
}
