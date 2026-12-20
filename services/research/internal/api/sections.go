package api

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/citation"
)

const mostSections = 30 // named in one text, for each code

// SectionNotes says what the criminal code sections named in a text became. The
// text is read and forgotten.
func (s *server) SectionNotes(ctx context.Context, r SectionNotesRequestObject) (SectionNotesResponseObject, error) {
	if utf8.RuneCountInString(r.Body.Text) > 60_000 {
		return nil, errInvalid
	}
	out := SectionNotes{Checked: true, Notes: []SectionNote{}, Rules: []CodeRule{}}
	asked, order := map[string][]string{}, []string{}
	for _, ref := range citation.CodeSections(r.Body.Text) {
		if asked[ref.Code] == nil {
			order = append(order, ref.Code)
		}
		if len(asked[ref.Code]) < mostSections {
			asked[ref.Code] = append(asked[ref.Code], ref.Section)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for _, code := range order {
		got, err := s.law.GetCounterparts(ctx, &cpb.GetCounterpartsRequest{Code: code, Text: strings.Join(asked[code], ", ")})
		if err != nil {
			if c := status.Code(err); c != codes.NotFound {
				slog.ErrorContext(ctx, "the criminal codes could not be read", "code", c)
			}
			return SectionNotes200JSONResponse{Checked: false, Notes: []SectionNote{}, Rules: []CodeRule{}}, nil
		}
		old := code == got.OldCode.GetCode()
		rule := CodeRule{OldCode: got.OldCode.GetCode(), NewCode: got.NewCode.GetCode(), Rule: got.Rule, Confirmed: got.RuleConfirmed}
		for _, x := range got.Sections {
			if !x.Known || len(x.Counterparts) == 0 && !x.Incomplete {
				continue // the text may name a section that our copy of the code does not have
			}
			n := SectionNote{Code: code, Section: x.Section, Old: old, OtherCode: rule.NewCode, Others: []OtherSection{}, Confirmed: len(x.Counterparts) > 0, Incomplete: x.Incomplete}
			if !old {
				n.OtherCode = rule.OldCode
			}
			for _, c := range x.Counterparts {
				other := c.NewSection
				if !old {
					other = c.OldSection
				}
				n.Confirmed = n.Confirmed && c.Confirmed
				if other != "" {
					n.Others = append(n.Others, OtherSection{Section: other, Topic: c.Topic, Note: c.Note})
				}
			}
			out.Notes = append(out.Notes, n)
			if !slices.Contains(out.Rules, rule) {
				out.Rules = append(out.Rules, rule)
			}
		}
	}
	// A text that names both sides of a change needs to hear it once.
	all := out.Notes
	out.Notes = slices.DeleteFunc(slices.Clone(all), func(n SectionNote) bool {
		return !n.Old && slices.ContainsFunc(all, func(o SectionNote) bool {
			return o.Old && o.OtherCode == n.Code && slices.ContainsFunc(o.Others, func(x OtherSection) bool { return whole(x.Section) == n.Section })
		})
	})
	return SectionNotes200JSONResponse(out), nil
}

func whole(section string) string { s, _, _ := strings.Cut(section, "("); return s }

func (s *server) GetActSection(ctx context.Context, r GetActSectionRequestObject) (GetActSectionResponseObject, error) {
	got, err := s.law.GetSectionHistory(ctx, &cpb.GetSectionHistoryRequest{VersionId: r.VersionId.String()})
	if status.Code(err) == codes.NotFound {
		return nil, pgx.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	version := func(v *cpb.SectionVersion) ActVersion {
		return ActVersion{Id: v.Id, From: v.From, Until: v.Until, State: ActVersionState(v.State), ChangedBy: v.ChangedBy, Became: v.Became, Text: v.Text}
	}
	out := ActSection{Act: got.Act.Title, Number: got.Cited.Number, Heading: got.Cited.Heading, Invented: got.Act.Invented, Source: got.Act.Source, SourceUrl: got.Act.SourceUrl,
		CheckedUntil: got.Act.CheckedUntil, Corrected: got.Corrected, Cited: version(got.Cited), Versions: []ActVersion{}}
	for _, v := range got.Versions {
		out.Versions = append(out.Versions, version(v))
	}
	return GetActSection200JSONResponse(out), nil
}
