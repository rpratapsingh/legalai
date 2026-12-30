package api

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/services/core/internal/format"
	"legalai.local/legalai/services/core/internal/skills"
	"legalai.local/legalai/services/core/internal/wordfile"
)

// skillWords tidies and checks the words of a skill, one's own or the firm's.
func skillWords(name, text, format *string) error {
	if words(name, skills.MostName, true) != nil || strings.ContainsAny(*name, "\n\t") ||
		words(text, skills.MostText, true) != nil || words(format, skills.MostFormat, false) != nil || gaps(*format) != nil {
		return errInvalid
	}
	return nil
}

func (s *server) ListSkills(ctx context.Context, _ ListSkillsRequestObject) (ListSkillsResponseObject, error) {
	out := SkillList{Skills: []Skill{}, Firm: []FirmSkill{}, Most: skills.Most}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		own, err := skills.List(ctx, tx)
		if err != nil {
			return err
		}
		for _, k := range own {
			one := Skill{Id: k.ID, Name: k.Name, Text: k.Text, Format: k.Format, FromMatter: k.FromMatter}
			if k.State != "" {
				one.Shared = &SkillShared{State: SkillSharedState(k.State), Changed: k.Changed, Live: k.Live}
			}
			out.Skills = append(out.Skills, one)
		}
		firm, err := skills.Approved(ctx, tx)
		for _, k := range firm {
			out.Firm = append(out.Firm, FirmSkill{Id: k.ID, Name: k.Name, About: k.About, HasFormat: k.HasFormat})
		}
		return err
	})
	return ListSkills200JSONResponse(out), err
}

func (s *server) SaveSkill(ctx context.Context, r SaveSkillRequestObject) (SaveSkillResponseObject, error) {
	b, me := r.Body, who(ctx)
	if r.SkillId == uuid.Nil || skillWords(&b.Name, &b.Text, &b.Format) != nil {
		return nil, errInvalid
	}
	return SaveSkill204Response{}, s.db.Write(ctx, me, func(tx pgx.Tx) error {
		return skills.Save(ctx, tx, me.PersonID(), skills.Skill{ID: r.SkillId, Name: b.Name, Text: b.Text, Format: b.Format, FromMatter: b.FromMatter})
	})
}

func (s *server) DeleteSkill(ctx context.Context, r DeleteSkillRequestObject) (DeleteSkillResponseObject, error) {
	return DeleteSkill204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return skills.Delete(ctx, tx, r.SkillId) })
}

func (s *server) ShareSkill(ctx context.Context, r ShareSkillRequestObject) (ShareSkillResponseObject, error) {
	if r.Body.VersionId == uuid.Nil {
		return nil, errInvalid
	}
	return ShareSkill204Response{}, s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error { return skills.Share(ctx, tx, r.SkillId, r.Body.VersionId) })
}

// ReadAsFormat gives the wording of a Word file without its names, dates, amounts and
// numbers. It is not stored: the person reads it, corrects it and saves it as their own.
func (s *server) ReadAsFormat(ctx context.Context, r ReadAsFormatRequestObject) (ReadAsFormatResponseObject, error) {
	all, problem, err := s.readWord(ctx, r.MatterId, r.FileId)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		return ReadAsFormat422JSONResponse{Reason: problem}, nil
	}
	lines := wordfile.Lines(all)
	if len(lines) == 0 {
		return ReadAsFormat422JSONResponse{Reason: WordProblemReasonEmpty}, nil
	}
	n := 0
	for _, l := range lines {
		n += utf8.RuneCountInString(l) + 1
	}
	if n > 2*skills.MostFormat { // gaps are shorter than most of what they replace, not by half
		return ReadAsFormat422JSONResponse{Reason: WordProblemReasonTooBig}, nil
	}
	var known []format.Known
	if err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) (err error) {
		known, err = namesOf(ctx, tx, r.MatterId)
		return err
	}); err != nil {
		return nil, err
	}
	got := format.Take(lines, known)
	if utf8.RuneCountInString(got.Text) > skills.MostFormat {
		return ReadAsFormat422JSONResponse{Reason: WordProblemReasonTooBig}, nil
	}
	return ReadAsFormat200JSONResponse{Text: got.Text, Names: got.Names, Dates: got.Dates, Amounts: got.Amounts, Numbers: got.Numbers, Hindi: got.Hindi}, nil
}

// namesOf lists the names the matter itself tells us, longest first so that a full name
// goes before a part of it.
func namesOf(ctx context.Context, tx pgx.Tx, matter uuid.UUID) ([]format.Known, error) {
	rows, err := tx.Query(ctx, `SELECT words, gap FROM (
			SELECT c.name AS words, '[[our client]]' AS gap FROM core.matters m JOIN core.clients c ON c.firm_id=m.firm_id AND c.id=m.client_id WHERE m.id=$1
			UNION ALL SELECT opposing_party, '[[the other side]]' FROM core.matters WHERE id=$1
			UNION ALL SELECT case_number, '[[number]]' FROM core.matters WHERE id=$1
			UNION ALL SELECT matter_number, '[[number]]' FROM core.matters WHERE id=$1
			UNION ALL SELECT name, '[[our firm]]' FROM core.firms
			UNION ALL SELECT name, '[[lawyer]]' FROM core.people WHERE name<>'') x WHERE length(words)>2 ORDER BY length(words) DESC, words LIMIT 5000`, matter)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[format.Known])
}
