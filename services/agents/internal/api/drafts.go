package api

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/agents/internal/drafts"
)

const mostWords = 20000 // letters in one paragraph

// prose checks words a person typed, which may hold line breaks but nothing a
// Word file cannot.
func prose(s string, most int) (string, error) {
	s, err := text(strings.ReplaceAll(s, "\r\n", "\n"), most)
	if err != nil || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' && r != '\n' && r != '\t' }) {
		return "", errInvalid
	}
	return s, nil
}

func oneLine(s string, most int) (string, error) {
	s, err := prose(s, most)
	if err != nil || strings.Contains(s, "\n") {
		return "", errInvalid
	}
	return s, nil
}

func (s *server) ListDrafts(ctx context.Context, r ListDraftsRequestObject) (ListDraftsResponseObject, error) {
	out := DraftList{}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id=$1 AND person_id=core.me()`, r.MatterId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT d.id, d.title, d.template, d.created_at, agents.draft_open(d.id), EXISTS (SELECT 1 FROM agents.draft_runs WHERE draft_id=d.id AND status='working'), d.ready_at IS NOT NULL,
			EXISTS (SELECT 1 FROM agents.draft_sections WHERE draft_id=d.id AND version>0) FROM agents.drafts d WHERE d.matter_id=$1 ORDER BY d.created_at DESC LIMIT 200`, r.MatterId)
		if err != nil {
			return err
		}
		out.Drafts, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (d DraftSummary, err error) {
			return d, row.Scan(&d.Id, &d.Title, &d.Template, &d.CreatedAt, &d.Open, &d.Working, &d.Ready, &d.Written)
		})
		return err
	})
	return ListDrafts200JSONResponse(out), err
}

func (s *server) CreateDraft(ctx context.Context, r CreateDraftRequestObject) (CreateDraftResponseObject, error) {
	who := authz.From(ctx)
	// First of all: a matter this person cannot edit is "not found".
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, r.MatterId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	title, err := oneLine(r.Body.Title, 200)
	if err != nil || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	t, err := s.Library.ReadApproved(authz.Pass(ctx, who), &corepb.ReadApprovedRequest{Id: r.Body.TemplateId.String()})
	if err != nil {
		return nil, err
	}
	if t.Item.Kind != "template" || len(t.Sections) > s.Draft.Limits.Sections {
		return nil, errInvalid
	}
	files, err := s.files(ctx, r.MatterId, r.Body.FileIds, false)
	if err != nil || len(files) > s.Draft.Limits.Files {
		return nil, firstErr(err, errInvalid)
	}
	return CreateDraft204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		made, err := tx.Exec(ctx, `INSERT INTO agents.drafts (id,firm_id,matter_id,title,item_id,version_id,template,recipe_version,started_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (id) DO NOTHING`,
			r.Body.Id, who.FirmID(), r.MatterId, title, t.Item.Id, t.Item.VersionId, t.Item.Title, s.Draft.Version, who.PersonID())
		if err != nil {
			return err
		}
		if made.RowsAffected() == 0 { // the same request again, or an ID that is taken
			var one int
			return tx.QueryRow(ctx, `SELECT 1 FROM agents.drafts WHERE id=$1 AND matter_id=$2`, r.Body.Id, r.MatterId).Scan(&one)
		}
		for i, x := range t.Sections {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_sections (id,firm_id,matter_id,draft_id,position,heading,template) VALUES ($1,$2,$3,$4,$5,$6,$7)`, uuid.New(), who.FirmID(), r.MatterId, r.Body.Id, i+1, x.Heading, x.Text); err != nil {
				return err
			}
		}
		for _, f := range files {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_files VALUES ($1,$2,$3,$4,$5)`, r.Body.Id, who.FirmID(), r.MatterId, f.Id, f.Name); err != nil {
				return err
			}
		}
		return nil
	})
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

const paragraphSQL = `SELECT b.section_id, b.version, b.made_at, b.id, b.kind, b.text, b.note, b.confirmed_by IS NOT NULL, b.sources FROM agents.draft_paragraphs b `

type placed struct {
	section uuid.UUID
	version int
	made    time.Time
	DraftParagraph
}

func scanBlock(row pgx.CollectableRow) (b placed, err error) {
	return b, row.Scan(&b.section, &b.version, &b.made, &b.Id, &b.Kind, &b.Text, &b.Note, &b.Confirmed, &b.Sources)
}

func (s *server) GetDraft(ctx context.Context, r GetDraftRequestObject) (GetDraftResponseObject, error) {
	out := Draft{Id: r.DraftId}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT matter_id, title, template, created_at, ready_at IS NOT NULL, agents.draft_open(id), EXISTS (SELECT 1 FROM agents.draft_runs WHERE draft_id=d.id AND status='working'),
			(SELECT paragraph_id FROM agents.draft_runs WHERE draft_id=d.id AND status='working' AND paragraph_id IS NOT NULL ORDER BY created_at DESC LIMIT 1) FROM agents.drafts d WHERE id=$1`, r.DraftId).
			Scan(&out.MatterId, &out.Title, &out.Template, &out.CreatedAt, &out.Ready, &out.Open, &out.Working, &out.Searching); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT file_id, name FROM agents.draft_files WHERE draft_id=$1 ORDER BY lower(name), file_id`, r.DraftId)
		if err != nil {
			return err
		}
		if out.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (f DraftFile, err error) { return f, row.Scan(&f.FileId, &f.Name) }); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT id, heading, template, ask, status, version, note, left_out FROM agents.draft_sections WHERE draft_id=$1 AND NOT removed ORDER BY position, id`, r.DraftId); err != nil {
			return err
		}
		at := map[uuid.UUID]int{}
		if out.Sections, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x DraftSection, err error) {
			x.Paragraphs = []DraftParagraph{}
			return x, row.Scan(&x.Id, &x.Heading, &x.Template, &x.Ask, &x.Status, &x.Version, &x.Note, &x.LeftOut)
		}); err != nil {
			return err
		}
		for i, x := range out.Sections {
			at[x.Id] = i
		}
		if rows, err = tx.Query(ctx, paragraphSQL+`JOIN agents.draft_sections s ON s.id=b.section_id AND s.version=b.version WHERE s.draft_id=$1 AND NOT s.removed AND NOT b.removed ORDER BY b.position, b.made_at`, r.DraftId); err != nil {
			return err
		}
		paragraphs, err := pgx.CollectRows(rows, scanBlock)
		for _, b := range paragraphs {
			x := &out.Sections[at[b.section]]
			x.Paragraphs = append(x.Paragraphs, b.DraftParagraph)
		}
		return err
	})
	return GetDraft200JSONResponse(out), err
}

// edit opens a draft this person can change. Only one change of a draft happens
// at a time.
func (s *server) edit(ctx context.Context, draft uuid.UUID, do func(tx pgx.Tx, matter uuid.UUID) error) error {
	return s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT matter_id FROM agents.drafts WHERE id=$1 AND core.can_edit(matter_id) FOR UPDATE`, draft).Scan(&matter); err != nil {
			return err
		}
		return do(tx, matter)
	})
}

func (s *server) note(ctx context.Context, tx pgx.Tx, matter, draft uuid.UUID, section, paragraph *uuid.UUID, action, before string) error {
	who := authz.From(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_edits (firm_id,matter_id,draft_id,section_id,paragraph_id,action,before,made_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, who.FirmID(), matter, draft, section, paragraph, action, before, who.PersonID()); err != nil {
		return err
	}
	on, item := "draft", draft
	switch {
	case paragraph != nil:
		on, item = "paragraph", *paragraph
	case section != nil:
		on, item = "section", *section
	}
	return s.decided(ctx, matter, on, item, action, &draft)
}

func (s *server) SetDraftOutline(ctx context.Context, request SetDraftOutlineRequestObject) (SetDraftOutlineResponseObject, error) {
	return SetDraftOutline204Response{}, s.edit(ctx, request.DraftId, func(tx pgx.Tx, matter uuid.UUID) error {
		in := request.Body.Sections
		if len(in) == 0 || len(in) > s.Draft.Limits.Sections {
			return errInvalid
		}
		rows, err := tx.Query(ctx, `SELECT id, status IN ('queued','writing') FROM agents.draft_sections WHERE draft_id=$1`, request.DraftId)
		if err != nil {
			return err
		}
		known, left := map[uuid.UUID]bool{}, map[uuid.UUID]bool{} // each with whether it is being written
		var id uuid.UUID
		var busy bool
		if _, err := pgx.ForEachRow(rows, []any{&id, &busy}, func() error { known[id], left[id] = busy, busy; return nil }); err != nil {
			return err
		}
		if len(known) > 4*s.Draft.Limits.Sections {
			return errInvalid
		}
		seen := map[uuid.UUID]bool{}
		for i, x := range in {
			heading, err := oneLine(x.Heading, 200)
			if err != nil || x.Id == uuid.Nil || seen[x.Id] {
				return errInvalid
			}
			seen[x.Id] = true
			ask := strings.TrimSpace(x.Ask)
			if ask != "" {
				if ask, err = prose(ask, 2000); err != nil {
					return err
				}
			}
			if _, ok := known[x.Id]; ok {
				delete(left, x.Id)
				_, err = tx.Exec(ctx, `UPDATE agents.draft_sections SET position=$2, heading=$3, ask=$4, removed=false WHERE id=$1 AND (position,heading,ask,removed) IS DISTINCT FROM ($2,$3,$4,false)`, x.Id, i+1, heading, ask)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO agents.draft_sections (id,firm_id,matter_id,draft_id,position,heading,ask) VALUES ($1,$2,$3,$4,$5,$6,$7)`, x.Id, authz.From(ctx).FirmID(), matter, request.DraftId, i+1, heading, ask)
			}
			if err != nil {
				return err
			}
		}
		for id, busy := range left {
			if busy {
				return errInvalid // stop it first
			}
			if _, err := tx.Exec(ctx, `UPDATE agents.draft_sections SET removed=true WHERE id=$1 AND NOT removed`, id); err != nil {
				return err
			}
		}
		return s.note(ctx, tx, matter, request.DraftId, nil, nil, "outline", "")
	})
}

// work starts a run after `claim` has marked what it will write.
func (s *server) work(ctx context.Context, draft, run uuid.UUID, paragraph *uuid.UUID, claim func(tx pgx.Tx) (int, error)) error {
	if run == uuid.Nil || run == draft {
		return errInvalid
	}
	who := authz.From(ctx)
	var matter uuid.UUID
	if err := s.edit(ctx, draft, func(_ pgx.Tx, p uuid.UUID) error { matter = p; return nil }); err != nil {
		return err
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: run.String(), MatterId: matter.String(), Kind: "draft"}); err != nil {
		return err
	}
	if err := s.edit(ctx, draft, func(tx pgx.Tx, _ uuid.UUID) error {
		new, err := tx.Exec(ctx, `INSERT INTO agents.draft_runs (id,firm_id,matter_id,draft_id,started_by,paragraph_id) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (id) DO NOTHING`, run, who.FirmID(), matter, draft, who.PersonID(), paragraph)
		if err != nil {
			return err
		}
		if new.RowsAffected() == 0 { // the same request again
			var one int
			return tx.QueryRow(ctx, `SELECT 1 FROM agents.draft_runs WHERE id=$1 AND draft_id=$2`, run, draft).Scan(&one)
		}
		if n, err := claim(tx); err != nil || n == 0 {
			return firstErr(err, errInvalid)
		}
		return nil
	}); err != nil {
		return err
	}
	return s.Jobs.WriteDraft(ctx, run, s.Draft.Limits.Parallel)
}

func (s *server) WriteDraft(ctx context.Context, r WriteDraftRequestObject) (WriteDraftResponseObject, error) {
	return WriteDraft202Response{}, s.work(ctx, r.DraftId, r.Body.Id, nil, func(tx pgx.Tx) (int, error) {
		q, args := `UPDATE agents.draft_sections SET status='queued', run_id=$2, note='' WHERE draft_id=$1 AND NOT removed AND status IN ('planned','failed','stopped')`, []any{r.DraftId, r.Body.Id}
		if r.Body.Sections != nil && len(*r.Body.Sections) > 0 {
			q, args = `UPDATE agents.draft_sections SET status='queued', run_id=$2, note='' WHERE draft_id=$1 AND NOT removed AND status NOT IN ('queued','writing') AND id=ANY($3)`, append(args, *r.Body.Sections)
		}
		n, err := tx.Exec(ctx, q, args...)
		return int(n.RowsAffected()), err
	})
}

func (s *server) StopDraft(ctx context.Context, r StopDraftRequestObject) (StopDraftResponseObject, error) {
	var working []uuid.UUID
	if err := s.edit(ctx, r.DraftId, func(tx pgx.Tx, _ uuid.UUID) error {
		rows, err := tx.Query(ctx, `SELECT id FROM agents.draft_runs WHERE draft_id=$1 AND status='working'`, r.DraftId)
		if err != nil {
			return err
		}
		working, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		return nil, err
	}
	for _, id := range working {
		if err := s.Jobs.StopDraft(ctx, id); err != nil {
			return nil, err
		}
	}
	return StopDraft202Response{}, nil
}

func (s *server) SetDraftReady(ctx context.Context, r SetDraftReadyRequestObject) (SetDraftReadyResponseObject, error) {
	return SetDraftReady204Response{}, s.edit(ctx, r.DraftId, func(tx pgx.Tx, matter uuid.UUID) error {
		// The database refuses "ready" while something is open, whoever asks.
		q, action := `UPDATE agents.drafts SET ready_by=NULL, ready_at=NULL WHERE id=$1 AND ready_at IS NOT NULL`, "not_ready"
		args := []any{r.DraftId}
		if r.Body.Ready {
			q, action, args = `UPDATE agents.drafts SET ready_by=$2, ready_at=now() WHERE id=$1 AND ready_at IS NULL`, "ready", append(args, authz.From(ctx).PersonID())
		}
		n, err := tx.Exec(ctx, q, args...)
		if err != nil || n.RowsAffected() == 0 {
			return err
		}
		return s.note(ctx, tx, matter, r.DraftId, nil, nil, action, "")
	})
}

// settled opens a section that is in the draft and is not being written.
func (s *server) settled(ctx context.Context, section uuid.UUID, do func(tx pgx.Tx, draft, matter uuid.UUID, version int) error) error {
	var draft uuid.UUID
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT draft_id FROM agents.draft_sections WHERE id=$1 AND NOT removed`, section).Scan(&draft)
	}); err != nil {
		return err
	}
	return s.edit(ctx, draft, func(tx pgx.Tx, matter uuid.UUID) error {
		var version int
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT version, status IN ('queued','writing') FROM agents.draft_sections WHERE id=$1 AND NOT removed FOR UPDATE`, section).Scan(&version, &busy); err != nil {
			return err
		}
		if busy {
			return errInvalid
		}
		return do(tx, draft, matter, version)
	})
}

func (s *server) ListSectionVersions(ctx context.Context, r ListSectionVersionsRequestObject) (ListSectionVersionsResponseObject, error) {
	out := SectionVersions{Versions: []SectionVersion{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var now int
		if err := tx.QueryRow(ctx, `SELECT version FROM agents.draft_sections WHERE id=$1`, r.SectionId).Scan(&now); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, paragraphSQL+`WHERE b.section_id=$1 AND NOT b.removed ORDER BY b.version DESC, b.position, b.made_at LIMIT 2000`, r.SectionId)
		if err != nil {
			return err
		}
		paragraphs, err := pgx.CollectRows(rows, scanBlock)
		for _, b := range paragraphs {
			n := len(out.Versions)
			if n == 0 || out.Versions[n-1].Version != b.version {
				out.Versions = append(out.Versions, SectionVersion{Version: b.version, InUse: b.version == now, MadeAt: b.made})
				n++
			}
			v := &out.Versions[n-1]
			v.Paragraphs = append(v.Paragraphs, b.DraftParagraph)
		}
		return err
	})
	return ListSectionVersions200JSONResponse(out), err
}

func (s *server) UseSectionVersion(ctx context.Context, r UseSectionVersionRequestObject) (UseSectionVersionResponseObject, error) {
	return UseSectionVersion204Response{}, s.settled(ctx, r.SectionId, func(tx pgx.Tx, draft, matter uuid.UUID, _ int) error {
		n, err := tx.Exec(ctx, `UPDATE agents.draft_sections s SET version=$2, status='written', note='' WHERE id=$1 AND EXISTS (SELECT 1 FROM agents.draft_paragraphs WHERE section_id=s.id AND version=$2)`, r.SectionId, r.Body.Version)
		if err != nil {
			return err
		}
		if n.RowsAffected() == 0 {
			return errGone
		}
		return s.note(ctx, tx, matter, draft, &r.SectionId, nil, "version", "")
	})
}

// kindOf says what a person's own words are: theirs, unless they leave a gap.
func kindOf(words string) (kind, why string) {
	if len(drafts.Gaps(words)) > 0 || strings.Contains(words, "[[") {
		return "check", "Something is missing here."
	}
	return "lawyer", ""
}

func (s *server) AddDraftParagraph(ctx context.Context, r AddDraftParagraphRequestObject) (AddDraftParagraphResponseObject, error) {
	return AddDraftParagraph204Response{}, s.settled(ctx, r.SectionId, func(tx pgx.Tx, draft, matter uuid.UUID, version int) error {
		words, err := prose(r.Body.Text, mostWords)
		if err != nil || r.Body.Id == uuid.Nil {
			return errInvalid
		}
		var again bool
		var many int
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(bool_or(id=$2),false) FROM agents.draft_paragraphs WHERE section_id=$1 AND version=greatest($3,1)`, r.SectionId, r.Body.Id, version).Scan(&many, &again); err != nil || again {
			return err // sent twice is added once
		}
		if many >= 2*s.Draft.Limits.Paragraphs {
			return errInvalid
		}
		after := 0.0
		if r.Body.After != nil {
			if err := tx.QueryRow(ctx, `SELECT position FROM agents.draft_paragraphs WHERE id=$1 AND section_id=$2 AND version=$3`, *r.Body.After, r.SectionId, version).Scan(&after); err != nil {
				return err
			}
		}
		if version == 0 { // a section written by hand from the start
			if err := tx.QueryRow(ctx, `UPDATE agents.draft_sections SET version=1, status='written', note='' WHERE id=$1 RETURNING version`, r.SectionId).Scan(&version); err != nil {
				return err
			}
		}
		kind, why := kindOf(words)
		if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text,note)
			SELECT $1,$2,$3,$4,$5,($6+coalesce((SELECT min(position) FROM agents.draft_paragraphs WHERE section_id=$4 AND version=$5 AND position>$6),$6+2))/2,$7,$8,$9`,
			r.Body.Id, authz.From(ctx).FirmID(), matter, r.SectionId, version, after, kind, words, why); err != nil {
			return err
		}
		return s.note(ctx, tx, matter, draft, &r.SectionId, &r.Body.Id, "added", "")
	})
}

// paragraph opens a paragraph that is in use.
func (s *server) paragraph(ctx context.Context, id uuid.UUID, do func(tx pgx.Tx, draft, matter, section uuid.UUID, kind, words string, confirmed bool) error) error {
	var section uuid.UUID
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT section_id FROM agents.draft_paragraphs WHERE id=$1`, id).Scan(&section)
	}); err != nil {
		return err
	}
	return s.settled(ctx, section, func(tx pgx.Tx, draft, matter uuid.UUID, version int) error {
		var kind, words string
		var confirmed bool
		if err := tx.QueryRow(ctx, `SELECT kind, text, confirmed_by IS NOT NULL FROM agents.draft_paragraphs WHERE id=$1 AND version=$2 AND NOT removed FOR UPDATE`, id, version).Scan(&kind, &words, &confirmed); err != nil {
			return err
		}
		return do(tx, draft, matter, section, kind, words, confirmed)
	})
}

func (s *server) ChangeDraftParagraph(ctx context.Context, request ChangeDraftParagraphRequestObject) (ChangeDraftParagraphResponseObject, error) {
	return ChangeDraftParagraph204Response{}, s.paragraph(ctx, request.ParagraphId, func(tx pgx.Tx, draft, matter, section uuid.UUID, kind, words string, confirmed bool) error {
		var err error
		before := ""
		switch request.Body.Action {
		case "edited":
			if request.Body.Text == nil {
				return errInvalid
			}
			now, e := prose(*request.Body.Text, mostWords)
			if e != nil {
				return e
			}
			if now == words {
				return nil
			}
			// The old sources may not say what the new words say, so they go.
			k, why := kindOf(now)
			before = words
			_, err = tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET text=$2, kind=$3, note=$4, sources='[]', confirmed_by=NULL, confirmed_at=NULL WHERE id=$1`, request.ParagraphId, now, k, why)
		case "confirmed":
			if kind != "check" || strings.Contains(words, "[[") {
				return errInvalid // a gap must be filled, not confirmed
			}
			if confirmed {
				return nil
			}
			_, err = tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET confirmed_by=$2, confirmed_at=now() WHERE id=$1`, request.ParagraphId, authz.From(ctx).PersonID())
		case "reopened":
			if !confirmed {
				return nil
			}
			_, err = tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET confirmed_by=NULL, confirmed_at=NULL WHERE id=$1`, request.ParagraphId)
		case "removed":
			before = words
			_, err = tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET removed=true WHERE id=$1`, request.ParagraphId)
		default:
			return errInvalid
		}
		if err != nil {
			return err
		}
		return s.note(ctx, tx, matter, draft, &section, &request.ParagraphId, string(request.Body.Action), before)
	})
}

func (s *server) GetDraftParagraph(ctx context.Context, r GetDraftParagraphRequestObject) (GetDraftParagraphResponseObject, error) {
	out := DraftParagraphHistory{}
	who := authz.From(ctx)
	err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.draft_paragraphs WHERE id=$1`, r.ParagraphId).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT action, before, made_by=$2, made_at FROM agents.draft_edits WHERE paragraph_id=$1 ORDER BY id DESC LIMIT 50`, r.ParagraphId, who.PersonID())
		if err != nil {
			return err
		}
		out.Edits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (e DraftEdit, err error) {
			return e, row.Scan(&e.Action, &e.Before, &e.Mine, &e.At)
		})
		return err
	})
	return GetDraftParagraph200JSONResponse(out), err
}

func (s *server) FindDraftSource(ctx context.Context, r FindDraftSourceRequestObject) (FindDraftSourceResponseObject, error) {
	var draft uuid.UUID
	if err := s.paragraph(ctx, r.ParagraphId, func(_ pgx.Tx, d, _, _ uuid.UUID, kind, words string, _ bool) error {
		if draft = d; kind != "check" && kind != "lawyer" || strings.Contains(words, "[[") {
			return errInvalid
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return FindDraftSource202Response{}, s.work(ctx, draft, r.Body.Id, &r.ParagraphId, func(tx pgx.Tx) (int, error) {
		var searches int // this one is counted too
		err := tx.QueryRow(ctx, `SELECT count(*) FROM agents.draft_runs WHERE paragraph_id=$1 AND status='working'`, r.ParagraphId).Scan(&searches)
		if searches > 1 {
			return 0, err
		}
		return 1, err
	})
}
