package api

import (
	"context"
	"fmt"
	"strings"

	"legalai.local/legalai/libs/go/docx"
)

func (s *server) ExportDraft(ctx context.Context, r ExportDraftRequestObject) (ExportDraftResponseObject, error) {
	got, err := s.GetDraft(ctx, GetDraftRequestObject{DraftId: r.DraftId})
	if err != nil {
		return nil, err
	}
	d := Draft(got.(GetDraft200JSONResponse))
	raw, err := docx.Make(draftFile(d, r.Params.Sources == nil || *r.Params.Sources))
	if err != nil {
		return nil, err
	}
	body, size, name, err := s.logged(ctx, d.MatterId, "draft", &r.DraftId, "word", "docx", raw)
	if err != nil {
		return nil, err
	}
	return ExportDraft200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportDraft200ResponseHeaders{ContentDisposition: &name}}, nil
}

// draftFile is the draft as a lawyer sees it. What is still open stays visible in
// the text itself, because the box at the top is easily deleted.
func draftFile(d Draft, sources bool) docx.Draft {
	out, numbers, missing := docx.Draft{Title: d.Title}, map[string]int{}, 0
	for _, x := range d.Sections {
		out.Body = append(out.Body, docx.Block{Kind: docx.Heading, Text: x.Heading})
		if len(x.Paragraphs) == 0 {
			missing++
			out.Body = append(out.Body, docx.Block{Text: "[Not written yet]"})
		}
		for _, b := range x.Paragraphs {
			words := strings.TrimSpace(b.Text)
			if b.Kind == "check" && !b.Confirmed {
				words = "[Check this] " + words
			}
			if sources {
				seen := map[int]bool{}
				for _, from := range b.Sources {
					line := sourceLine(from)
					if numbers[line] == 0 {
						out.Sources = append(out.Sources, line)
						numbers[line] = len(out.Sources)
					}
					if n := numbers[line]; !seen[n] {
						seen[n] = true
						words += fmt.Sprintf(" [%d]", n)
					}
				}
			}
			for _, line := range strings.Split(words, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					out.Body = append(out.Body, docx.Block{Text: line})
				}
			}
		}
	}
	if !d.Ready {
		out.NotReady = "Draft, not ready."
		if d.Open > 0 {
			out.NotReady += fmt.Sprintf(" Places a lawyer still has to settle: %d.", d.Open)
		}
		if missing > 0 {
			out.NotReady += fmt.Sprintf(" Sections not written yet: %d.", missing)
		}
	}
	return out
}

func sourceLine(s DraftSource) string {
	parts := []string{s.Title}
	if len(s.Citations) > 0 {
		parts = append(parts, strings.Join(s.Citations, ", "))
	}
	if s.Decided != "" {
		parts = append(parts, s.Decided)
	}
	switch {
	case s.Paragraph > 0:
		parts = append(parts, fmt.Sprintf("paragraph %d", s.Paragraph))
	case s.Page > 0:
		parts = append(parts, fmt.Sprintf("page %d", s.Page))
	}
	line := strings.Join(parts, ", ")
	if q := strings.TrimSpace(s.Quote); q != "" {
		line += ": “" + strings.Join(strings.Fields(q), " ") + "”"
	}
	return line
}
