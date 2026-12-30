package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/office"
)

// file makes an export. If the activity log cannot be written, there is no file.
func (s *server) file(ctx context.Context, matter uuid.UUID, what string, item *uuid.UUID, as string, make func() (office.Report, error)) (io.Reader, int64, string, error) {
	if as != "excel" && as != "word" {
		return nil, 0, "", errInvalid
	}
	r, err := make()
	if err != nil {
		return nil, 0, "", err
	}
	write, end := office.Excel, "xlsx"
	if as == "word" {
		write, end = office.Word, "docx"
	}
	raw, err := write(r)
	if err != nil {
		return nil, 0, "", err
	}
	return s.logged(ctx, matter, what, item, as, end, raw)
}

// logged gives a finished file, but only once the activity log has it.
func (s *server) logged(ctx context.Context, matter uuid.UUID, what string, item *uuid.UUID, as, end string, raw []byte) (io.Reader, int64, string, error) {
	in := &corepb.RecordExportRequest{MatterId: matter.String(), What: what, Format: as}
	if item != nil {
		in.ItemId = item.String()
	}
	if _, err := s.Core.RecordExport(authz.Pass(ctx, authz.From(ctx)), in); err != nil {
		return nil, 0, "", err
	}
	// The name is ours. A title could hold anything, and it goes into a header.
	return bytes.NewReader(raw), int64(len(raw)), fmt.Sprintf(`attachment; filename="%s-%s.%s"`, fileWord(what), time.Now().Format(time.DateOnly), end), nil
}

const madeBy = "Made with legalAI on %s. It lists what the files say, which may be wrong or disputed."

func made() string { return fmt.Sprintf(madeBy, time.Now().Format("2 January 2006")) }

func dayCell(iso string) office.Cell {
	d, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		return office.Text(iso)
	}
	return office.Cell{Day: d}
}

// inCell gives an answer as a day or a sum when it is exactly one.
func inCell(kind ColumnKind, answer string) office.Cell {
	switch kind {
	case "date":
		lines := strings.Split(answer, "\n")
		if len(lines) == 1 {
			return dayCell(answer)
		}
		for i, l := range lines {
			lines[i] = dayCell(l).Words()
		}
		return office.Text(strings.Join(lines, "\n"))
	case "amount":
		lines := strings.Split(answer, "\n")
		for i, l := range lines {
			currency, figure, _ := strings.Cut(l, " ")
			sum, err := strconv.ParseFloat(figure, 64)
			if err != nil {
				return office.Text(answer)
			}
			c := office.Cell{Currency: currency, Sum: sum}
			if len(lines) == 1 {
				return c
			}
			lines[i] = c.Words()
		}
		return office.Text(strings.Join(lines, "\n"))
	}
	return office.Text(answer)
}

var cellStates = map[CellStatus]string{"queued": "Not read yet", "reading": "Not read yet", "found": "Found", "not_found": "Not found in this file", "check": "To check", "failed": "Not read", "stopped": "Not read"}

func (c Cell) shown(kind ColumnKind) office.Cell {
	switch {
	case c.Edited != nil:
		return office.Text(*c.Edited)
	case c.Answer != "":
		return inCell(kind, c.Answer)
	}
	return office.Text(cellStates[c.Status])
}

func (c Cell) reviewed() string {
	switch {
	case c.Edited != nil:
		return "Corrected by a lawyer"
	case c.Confirmed:
		return "Confirmed by a lawyer"
	case c.Status == "check":
		return "Not reviewed, to check"
	}
	return "Not reviewed"
}

func (s *server) ExportTable(ctx context.Context, r ExportTableRequestObject) (ExportTableResponseObject, error) {
	got, err := s.GetTable(ctx, GetTableRequestObject{TableId: r.TableId})
	if err != nil {
		return nil, err
	}
	t := Table(got.(GetTable200JSONResponse))
	body, size, name, err := s.file(ctx, t.MatterId, "table", &r.TableId, string(r.Params.As), func() (office.Report, error) {
		places, err := s.places(ctx, r.TableId)
		return tableReport(t, places, r.Params.As == "word"), err
	})
	if err != nil {
		return nil, err
	}
	return ExportTable200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportTable200ResponseHeaders{ContentDisposition: &name}}, nil
}

// places gives each cell's quotes with their pages.
func (s *server) places(ctx context.Context, table uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p.cell_id, string_agg('“'||p.quote||'” (page '||p.page||')', chr(10) ORDER BY p.number) FROM agents.cell_points p JOIN agents.table_cells c ON c.id=p.cell_id WHERE c.table_id=$1 GROUP BY 1`, table)
		if err != nil {
			return err
		}
		var id uuid.UUID
		var text string
		_, err = pgx.ForEachRow(rows, []any{&id, &text}, func() error { out[id] = text; return nil })
		return err
	})
	return out, err
}

// tableReport lays a table out. A spreadsheet gets the table and a second sheet
// with every source. A page is too narrow for that, so Word gets one block for
// each file.
func tableReport(t Table, places map[uuid.UUID]string, word bool) office.Report {
	at := map[[2]uuid.UUID]Cell{}
	reviewed, answered := 0, 0
	for _, c := range t.Cells {
		at[[2]uuid.UUID{c.FileId, c.ColumnId}] = c
		if c.Confirmed {
			reviewed++
		}
		if c.Status != "queued" && c.Status != "reading" {
			answered++
		}
	}
	out := office.Report{Title: t.Title, Notes: []string{made(), fmt.Sprintf("%d of %d answers were reviewed by a lawyer. The others are the AI's reading.", reviewed, len(t.Cells))}}
	if answered < len(t.Cells) {
		out.Notes = append(out.Notes, fmt.Sprintf("Not complete: %d answers had not been read when this was made.", len(t.Cells)-answered))
	}
	if word {
		for _, f := range t.Rows {
			g := office.Grid{Name: f.Name, Head: []string{"Question", "Answer", "Where it says so", "Review"}, Widths: []int{26, 30, 44, 18}}
			for _, q := range t.Columns {
				c := at[[2]uuid.UUID{f.FileId, q.Id}]
				g.Rows = append(g.Rows, []office.Cell{office.Text(q.Title + "\n" + q.Question), c.shown(q.Kind), office.Text(places[c.Id]), office.Text(c.reviewed())})
			}
			out.Grids = append(out.Grids, g)
		}
		return out
	}
	main := office.Grid{Name: "Table", Head: []string{"File"}, Widths: []int{34}}
	source := office.Grid{Name: "Sources", Head: []string{"File", "Question", "Answer", "Result", "Review", "What the AI found", "Where it says so"}, Widths: []int{30, 40, 34, 20, 24, 34, 70}}
	for _, q := range t.Columns {
		main.Head, main.Widths = append(main.Head, q.Title), append(main.Widths, 28)
	}
	for _, f := range t.Rows {
		row := []office.Cell{office.Text(f.Name)}
		for _, q := range t.Columns {
			c := at[[2]uuid.UUID{f.FileId, q.Id}]
			row = append(row, c.shown(q.Kind))
			found := office.Text("")
			if c.Answer != "" {
				found = inCell(q.Kind, c.Answer)
			}
			source.Rows = append(source.Rows, []office.Cell{office.Text(f.Name), office.Text(q.Question), c.shown(q.Kind), office.Text(cellStates[c.Status]), office.Text(c.reviewed()), found, office.Text(places[c.Id])})
		}
		main.Rows = append(main.Rows, row)
	}
	out.Grids = []office.Grid{main, source}
	return out
}

var (
	reviews   = map[Review]string{"open": "Not reviewed", "confirmed": "Confirmed by a lawyer"}
	dateKinds = map[FoundDateKind]string{"event": "Event", "deadline": "Possible deadline", "unsorted": "Not sorted"}
	findings  = map[DateCheckKind]string{"possible_deadline": "Possible deadline", "year_missing": "Date without a year", "time_limit": "Time limit"}
)

// foundDay is a day as the document gives it. A missing year is said.
// withWarning keeps the reason for doubt beside the words, also outside the app.
func withWarning(sentence string, warning *string) office.Cell {
	if warning != nil {
		sentence = "[" + *warning + "] " + sentence
	}
	return office.Text(sentence)
}

func foundDay(d FoundDate) office.Cell {
	c := dayCell(d.Day)
	if d.NoYear && !c.Day.IsZero() {
		return office.Text(c.Day.Format("2 January") + ", year not stated")
	}
	return c
}

func (l TimeLimit) runsFrom() office.Cell {
	if l.Start == nil {
		return office.Text("Not certain from the file")
	}
	if l.StartFrom == "lawyer" {
		return office.Text(dayCell(*l.Start).Words() + " (given by a lawyer)")
	}
	return dayCell(*l.Start)
}

func (l TimeLimit) endsOn() office.Cell {
	switch {
	case l.Ends != nil:
		return dayCell(*l.Ends)
	case l.CanCount:
		return office.Text("Needs a starting date")
	}
	return office.Text("Not worked out")
}

func (s *server) ExportDates(ctx context.Context, r ExportDatesRequestObject) (ExportDatesResponseObject, error) {
	got, err := s.ListDates(ctx, ListDatesRequestObject{MatterId: r.MatterId})
	if err != nil {
		return nil, err
	}
	body, size, name, err := s.file(ctx, r.MatterId, "chronology", nil, string(r.Params.As), func() (office.Report, error) {
		g := office.Grid{Name: "Chronology", Head: []string{"Date", "What the file says", "Kind", "File", "Page", "Review"}, Widths: []int{22, 70, 20, 32, 8, 24}}
		left := 0
		for _, d := range got.(ListDates200JSONResponse).Dates {
			if d.Review == "dismissed" || d.Kind == "reference" {
				left++
				continue
			}
			g.Rows = append(g.Rows, []office.Cell{foundDay(d), withWarning(d.Sentence, d.Warning), office.Text(dateKinds[d.Kind]), office.Text(d.FileName), office.Text(strconv.Itoa(d.Page)), office.Text(reviews[d.Review])})
		}
		limits := office.Grid{Name: "Time limits", Head: []string{"Time limit", "What the file says", "Runs from", "Ends (worked out by us)", "Note", "File", "Page", "Review"}, Widths: []int{26, 60, 24, 24, 40, 32, 8, 24}}
		for _, l := range got.(ListDates200JSONResponse).TimeLimits {
			if l.Review == "dismissed" {
				left++
				continue
			}
			limits.Rows = append(limits.Rows, []office.Cell{office.Text(l.Written), withWarning(l.Sentence, l.Warning), l.runsFrom(), l.endsOn(), office.Text(l.Note), office.Text(l.FileName), office.Text(strconv.Itoa(l.Page)), office.Text(reviews[l.Review])})
		}
		return office.Report{Title: "Chronology", Notes: []string{made(), "The end date of a time limit is not in the file. We worked it out, and a lawyer must check it.",
			fmt.Sprintf("%d entries are left out: a lawyer dismissed them, or they only identify a law, form or judgment.", left)}, Grids: []office.Grid{g, limits}}, nil
	})
	if err != nil {
		return nil, err
	}
	return ExportDates200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportDates200ResponseHeaders{ContentDisposition: &name}}, nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func (s *server) ExportFindings(ctx context.Context, r ExportFindingsRequestObject) (ExportFindingsResponseObject, error) {
	got, err := s.ListDateChecks(ctx, ListDateChecksRequestObject{MatterId: r.MatterId})
	if err != nil {
		return nil, err
	}
	body, size, name, err := s.file(ctx, r.MatterId, "findings", nil, string(r.Params.As), func() (office.Report, error) {
		g := office.Grid{Name: "Findings", Head: []string{"Date to check", "Date", "What the file says", "File", "Page", "Review"}, Widths: []int{24, 22, 70, 32, 8, 24}}
		left := 0
		for _, f := range got.(ListDateChecks200JSONResponse).DateChecks {
			if f.Review == "dismissed" {
				left++
				continue
			}
			switch { // a finding is about a date or about a time limit
			case f.Date != nil:
				g.Rows = append(g.Rows, []office.Cell{office.Text(findings[f.Kind]), foundDay(*f.Date), withWarning(f.Date.Sentence, f.Date.Warning), office.Text(f.Date.FileName), office.Text(strconv.Itoa(f.Date.Page)), office.Text(reviews[f.Review])})
			case f.TimeLimit != nil:
				ends := f.TimeLimit.endsOn()
				if !ends.Day.IsZero() {
					ends = office.Text("Ends " + ends.Words() + " (worked out by us)")
				}
				g.Rows = append(g.Rows, []office.Cell{office.Text(findings[f.Kind]), ends, withWarning(f.TimeLimit.Sentence, f.TimeLimit.Warning), office.Text(f.TimeLimit.FileName), office.Text(strconv.Itoa(f.TimeLimit.Page)), office.Text(reviews[f.Review])})
			}
		}
		more, err := s.ListProblems(ctx, ListProblemsRequestObject{MatterId: r.MatterId})
		if err != nil {
			return office.Report{}, err
		}
		problems, gone := problemGrid(more.(ListProblems200JSONResponse).Problems)
		g.Name = "Dates to check"
		return office.Report{Title: "Findings", Notes: []string{made(), fmt.Sprintf("%d findings that a lawyer dismissed are left out.", left+gone)}, Grids: []office.Grid{problems, g}}, nil
	})
	if err != nil {
		return nil, err
	}
	return ExportFindings200ApplicationoctetStreamResponse{Body: body, ContentLength: size, Headers: ExportFindings200ResponseHeaders{ContentDisposition: &name}}, nil
}
