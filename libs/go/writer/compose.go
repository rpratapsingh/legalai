package writer

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"

	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/sums"
	"legalai.local/legalai/libs/go/verifier"
)

// The parts of an answer that have a heading. Everything else has none.
const (
	Conclusion = "conclusion"
	NextSteps  = "next_steps"
	NotSettled = "not_settled"
)

func section(s string) string {
	if s == Conclusion || s == NextSteps || s == NotSettled {
		return s
	}
	return ""
}

// Block is one checked part of an answer: a paragraph, a sum or a table. Text says
// all of it in plain words, for a copy and for a later question.
type Block struct {
	Section     string
	Text        string
	Sources     []Source
	Warning     string // why a lawyer should look at it first
	Quoted      bool   // it rests on words that stand in the source exactly
	Calculation *Calculation
	Table       *Table
}

// Calculation is a sum our code did. Where it says Source, it means the place in the
// block's Sources, counted from 1; 0 is none.
type Calculation struct {
	Label   string   `json:"label"`
	Result  string   `json:"result"`
	Working string   `json:"working"`
	Notes   []string `json:"notes"`
	Figures []Figure `json:"figures"`
}

type Figure struct {
	What    string `json:"what"`
	Written string `json:"written"`
	Source  int    `json:"source"`
	Warning string `json:"warning,omitempty"`
}

type Table struct {
	Title   string   `json:"title"`
	Columns []string `json:"columns"`
	Rows    [][]Cell `json:"rows"`
	Total   *Total   `json:"total,omitempty"`
}

// Cell without a source says nothing: its words did not hold up, or there were none.
type Cell struct {
	Text    string `json:"text"`
	Source  int    `json:"source"`
	Warning string `json:"warning,omitempty"`
}

// Total is the sum of one column, counted from 1.
type Total struct {
	Column  int    `json:"column"`
	Result  string `json:"result"`
	Working string `json:"working"`
	Warning string `json:"warning,omitempty"`
}

// Unsure is a line of a scan that was read two ways, and not settled by a person.
type Unsure struct {
	FileID         string
	Page           int
	ReadAs, Second string
}

// item is what the model may send: a paragraph, or a paragraph's place for a sum or a table.
type item struct {
	verifier.Paragraph
	Section     string `json:"section"`
	Calculation *struct {
		Kind    string `json:"kind"`
		Figures []struct {
			What   string `json:"what"`
			Value  string `json:"value"`
			Source string `json:"source"`
		} `json:"figures"`
	} `json:"calculation"`
	Table *struct {
		Columns []string    `json:"columns"`
		Rows    [][]askCell `json:"rows"`
		Total   string      `json:"total"`
	} `json:"table"`
}

type askCell struct {
	Text   string `json:"text"`
	Source string `json:"source"`
	Quote  string `json:"quote"`
}

const (
	maxFigures = 12
	maxColumns = 5
	maxRows    = 20
)

const composeRules = rules + `

Give "section" only when the question needs more than one or two paragraphs. "conclusion" is the answer in short and comes first. "next_steps" is what the sources require someone to do. "not_settled" is what the sources disagree about or leave open. Leave it empty for all other paragraphs.
Never add up, subtract, count days, work out a date or work out interest yourself, and never write such a result. Ask for it with "calculation" instead. We do the sum and show the working. Say what the result is in "text", such as "Total paid", without any figure. Give each figure in "figures": what it is, the figure copied exactly from the source, and the label of that source.
Kinds of calculation: "sum" adds two or more amounts. "difference" takes the second amount from the first. "days" counts from the first date to the second. "date_after" adds a length of time, such as "30 days", to a date. "interest" needs an amount, a yearly rate and two dates. For a date you may write "today" and leave its source empty.
Use "table" only when the answer is a list of like things, such as dates, payments or steps. Put its title in "text". Each cell has its own source label and an exact quote from it. Leave the text of a cell empty when no source gives it. To have a column of amounts added up, name that column in "total".
In "ask_next", give three short questions this lawyer could ask next about the same matter.`

const composeSchema = `{"type":"object","properties":{"paragraphs":{"type":"array","maxItems":12,"items":{"type":"object","properties":{` +
	`"section":{"type":"string","enum":["","conclusion","next_steps","not_settled"]},` +
	`"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"},` +
	`"calculation":{"type":"object","properties":{"kind":{"type":"string","enum":["sum","difference","days","date_after","interest"]},"figures":{"type":"array","items":{"type":"object","properties":{"what":{"type":"string"},"value":{"type":"string"},"source":{"type":"string"}},"required":["what","value","source"]}}},"required":["kind","figures"]},` +
	`"table":{"type":"object","properties":{"columns":{"type":"array","items":{"type":"string"}},"rows":{"type":"array","items":{"type":"array","items":{"type":"object","properties":{"text":{"type":"string"},"source":{"type":"string"},"quote":{"type":"string"}},"required":["text","source","quote"]}}},"total":{"type":"string"}},"required":["columns","rows"]}` +
	`},"required":["text","sources","quote"]}},"ask_next":{"type":"array","items":{"type":"string"}}},"required":["paragraphs","ask_next"]}`

// Compose answers as Write does, and may also sort the answer into sections, do sums
// and make tables. Every cell and every figure is held against its own source.
func (w Writer) Compose(ctx context.Context, question string, passages []Source, show func(Block) error) (Result, error) {
	return w.write(ctx, question, passages, form{composeRules, composeSchema, show})
}

// unsure says whether a figure in these words stands on a line nobody has settled.
func (w Writer) unsure(s Source, words string) bool {
	return s.InFile != "" && slices.ContainsFunc(w.Unsure, func(u Unsure) bool {
		if u.FileID != s.InFile || u.Page != s.Page && !quote.In(s.Text, u.ReadAs) {
			return false
		}
		line := numbers(u.ReadAs + " " + u.Second)
		return slices.ContainsFunc(numbers(words), func(n string) bool { return slices.Contains(line, n) })
	})
}

// numbers lists the figures in a text. A date's 05 and 5 are the same.
func numbers(s string) (out []string) {
	for _, n := range strings.FieldsFunc(strings.ReplaceAll(s, ",", ""), func(r rune) bool { return !unicode.IsDigit(r) }) {
		if n = strings.TrimLeft(n, "0"); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// name keeps the model's name for a thing, unless it says more than a name may.
// named is what may name an Act beside the sources.
func name(s string, named []string, sources ...string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 120 || !verifier.MayStand(s) || doubt.Orders(s) || !quote.Figures(s, sources...) || !verifier.ActsHold(s, verifier.Grounds{Sources: sources, Named: named}) {
		return ""
	}
	return s
}

func hasDigit(s string) bool { return strings.IndexFunc(s, unicode.IsDigit) >= 0 }

// places gives each source its number in a block, in the order they are first used.
type places struct {
	labels  []string
	sources []Source
	read    map[string]string
}

func (p *places) of(label string, s Source) int {
	if i := slices.Index(p.labels, label); i >= 0 {
		return i + 1
	}
	if p.read == nil {
		p.read = map[string]string{}
	}
	p.labels, p.sources = append(p.labels, label), append(p.sources, s)
	p.read[label] = s.Text
	return len(p.labels)
}

// doubted gives the reason, if any, not to trust a figure a file seems to give.
func (w Writer) doubted(s Source, what, written string, files []string) string {
	about := doubt.About(what)
	switch {
	case s.Kind != File:
		return ""
	case doubt.Ordered(s.Text, written):
		return doubt.Obeyed
	case w.unsure(s, written):
		return doubt.Unread
	case len(about) > 1 && doubt.Differs(about, written, files...):
		return doubt.Another
	}
	return ""
}

func (w Writer) worked(ctx context.Context, p item, res *Result, on laid, asked string, support verifier.Support) (Block, verifier.Reason, error) {
	if p.Calculation != nil {
		return w.calculation(ctx, p, on, asked, support)
	}
	return w.table(ctx, p, res, on, asked, support)
}

var called = map[string]string{sums.Sum: "Total", sums.Difference: "Difference", sums.Days: "Number of days", sums.DateAfter: "Last day", sums.Interest: "Interest"}

func (w Writer) calculation(ctx context.Context, p item, on laid, lawyer string, support verifier.Support) (Block, verifier.Reason, error) {
	asked := p.Calculation
	if called[asked.Kind] == "" || len(asked.Figures) > maxFigures {
		return Block{}, verifier.NoSum, nil
	}
	// A name with a figure in it may already claim a result. Ours does not.
	label := name(verifier.WithoutLabels(p.Text, on.given), on.named(lawyer))
	if label = strings.TrimRight(label, " .:"); label == "" || hasDigit(label) {
		label = called[asked.Kind]
	}
	made := Calculation{Label: label, Notes: []string{}}
	block := Block{Section: section(p.Section), Quoted: true, Calculation: &made}
	var use places
	var figures []sums.Figure
	claim := "These figures are the right ones for this: " + label + "."
	for _, f := range asked.Figures {
		source, known := on.byLabel[f.Source]
		if !known && !strings.EqualFold(strings.TrimSpace(f.Value), sums.Today) {
			return Block{}, verifier.UnknownSource, nil
		}
		read, ok := sums.Read(f.Value, source.Text, time.Now())
		if !ok {
			return Block{}, verifier.NoFigure, nil
		}
		shown := Figure{What: name(f.What, on.named(lawyer, f.Source), source.Text), Written: read.Written}
		if !read.Today {
			shown.Source, shown.Warning = use.of(f.Source, source), w.doubted(source, f.What, f.Value, on.files)
			claim += " " + strings.TrimPrefix(shown.What+": ", ": ") + shown.Written + "."
		}
		if slices.Contains(made.Figures, shown) { // the same figure twice would count twice
			return Block{}, verifier.NoSum, nil
		}
		if block.Warning == "" {
			block.Warning = shown.Warning
		}
		made.Figures, figures = append(made.Figures, shown), append(figures, read)
	}
	result, ok := sums.Work(asked.Kind, figures)
	if !ok || len(use.sources) == 0 {
		return Block{}, verifier.NoSum, nil
	}
	if why, err := backed(ctx, claim, use.read, support); why != verifier.OK {
		return Block{}, why, err
	}
	made.Result, made.Working, made.Notes = result.Answer, result.Working, append(made.Notes, result.Notes...)
	block.Sources = use.sources
	block.Text = fmt.Sprintf("%s: %s (%s)", label, made.Result, made.Working)
	return block, verifier.OK, nil
}

// backed asks whether the sources hold up a claim, as the verifier does for a paragraph.
func backed(ctx context.Context, claim string, read map[string]string, support verifier.Support) (verifier.Reason, error) {
	v, err := support(ctx, claim, read)
	switch {
	case ctx.Err() != nil:
		return verifier.CouldNotVerify, ctx.Err()
	case err != nil:
		return verifier.CouldNotVerify, nil
	case !v.Supported:
		return verifier.NotSupported, nil
	case !v.Relevant:
		return verifier.OffTopic, nil
	}
	return verifier.OK, nil
}

func (w Writer) table(ctx context.Context, sent item, res *Result, papers laid, asked string, support verifier.Support) (Block, verifier.Reason, error) {
	table, given, byLabel := sent.Table, papers.given, papers.byLabel
	all, named := slices.Collect(maps.Values(given)), papers.named(asked, slices.Collect(maps.Keys(given))...)
	made := Table{Title: name(verifier.WithoutLabels(sent.Text, given), named, all...)}
	for _, c := range table.Columns {
		c = name(c, named, all...)
		if c == "" || slices.Contains(made.Columns, c) {
			return Block{}, verifier.BadTable, nil
		}
		made.Columns = append(made.Columns, c)
	}
	if len(made.Columns) < 2 || len(made.Columns) > maxColumns || len(table.Rows) == 0 {
		return Block{}, verifier.BadTable, nil
	}
	drop := func(why verifier.Reason) {
		res.Removed++
		res.Reasons[why]++
	}
	// 1. Exact checks on every cell. They are free, so they come first.
	var rows [][]askCell
	whole := len(table.Rows) <= maxRows // nothing was left out, so a total is honest
	for _, row := range table.Rows[:min(len(table.Rows), maxRows)] {
		if len(row) != len(made.Columns) {
			whole = false
			drop(verifier.BadTable)
			continue
		}
		filled := 0
		for i := range row {
			row[i].Text = strings.TrimSpace(verifier.WithoutLabels(row[i].Text, given))
			if row[i].Text == "" {
				continue
			}
			if why := cell(row[i], byLabel, papers.named(asked, row[i].Source)); why != verifier.OK {
				drop(why)
				row[i] = askCell{}
				continue
			}
			filled++
		}
		if filled < 2 { // one cell alone says nothing
			whole = false
			continue
		}
		rows = append(rows, row)
	}
	// 2. Each row is one claim.
	verdicts := make([]verifier.Reason, len(rows))
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for n, row := range rows {
		group.Go(func() error {
			claim, read := "", map[string]string{}
			for i, c := range row {
				if c.Text != "" {
					claim += made.Columns[i] + ": " + c.Text + ". "
					read[c.Source] = given[c.Source]
				}
			}
			var err error
			verdicts[n], err = backed(gctx, strings.TrimSpace(claim), read, support)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return Block{}, verifier.CouldNotVerify, err
	}
	var use places
	var kept [][]askCell
	block := Block{Section: section(sent.Section), Quoted: true}
	for n, row := range rows {
		if verdicts[n] != verifier.OK {
			whole = false
			drop(verdicts[n])
			continue
		}
		out := make([]Cell, len(row))
		for i, c := range row {
			if c.Text == "" {
				continue
			}
			source := byLabel[c.Source]
			out[i] = Cell{Text: c.Text, Source: use.of(c.Source, source), Warning: w.doubted(source, "", c.Text, papers.files)}
			block.Quoted = block.Quoted && strings.TrimSpace(c.Quote) != ""
			if block.Warning == "" {
				block.Warning = out[i].Warning
			}
		}
		made.Rows, kept = append(made.Rows, out), append(kept, row)
	}
	if len(made.Rows) == 0 {
		return Block{}, verifier.BadTable, nil
	}
	if column := slices.IndexFunc(made.Columns, func(c string) bool { return strings.EqualFold(c, strings.TrimSpace(table.Total)) }); whole && column >= 0 {
		made.Total = total(column, made.Rows, kept, byLabel)
	}
	block.Table, block.Sources, block.Text = &made, use.sources, made.words()
	return block, verifier.OK, nil
}

// cell checks one cell against the one source it names. The column may say "Section"
// and the cell only the Act, so an Act needs its source here without a section too.
func cell(c askCell, byLabel map[string]Source, named []string) verifier.Reason {
	source, known := byLabel[c.Source]
	switch {
	case c.Source == "":
		return verifier.NoSource
	case !known:
		return verifier.UnknownSource
	case !verifier.MayStand(c.Text) && !quote.In(source.Text, c.Text), len(citation.Find(c.Text)) > 0:
		return verifier.WroteCitation
	case !quote.Figures(c.Text, source.Text):
		return verifier.NoFigure
	case strings.TrimSpace(c.Quote) != "" && !quote.In(source.Text, c.Quote):
		return verifier.QuoteMissing
	case !verifier.ActsHold(c.Text, verifier.Grounds{Sources: []string{source.Text}, Named: named}):
		return verifier.WrongAct
	}
	return verifier.OK
}

// total adds a column up when every cell of it is an amount its source gives.
func total(column int, rows [][]Cell, asked [][]askCell, byLabel map[string]Source) *Total {
	out := Total{Column: column + 1}
	var figures []sums.Figure
	for n, row := range asked {
		f, ok := sums.Read(row[column].Text, byLabel[row[column].Source].Text, time.Now())
		if !ok {
			return nil
		}
		figures = append(figures, f)
		if out.Warning == "" {
			out.Warning = rows[n][column].Warning
		}
	}
	result, ok := sums.Work(sums.Sum, figures)
	if !ok {
		return nil
	}
	out.Result, out.Working = result.Answer, result.Working
	return &out
}

func (t Table) words() string {
	lines := []string{strings.Join(t.Columns, "\t")}
	if t.Title != "" {
		lines = slices.Insert(lines, 0, t.Title)
	}
	for _, row := range t.Rows {
		var cells []string
		for _, c := range row {
			cells = append(cells, strings.Join(strings.Fields(c.Text), " "))
		}
		lines = append(lines, strings.Join(cells, "\t"))
	}
	if t.Total != nil {
		lines = append(lines, "Total "+t.Columns[t.Total.Column-1]+": "+t.Total.Result)
	}
	return strings.Join(lines, "\n")
}

var spaces = regexp.MustCompile(`\s+`)

// goodQuestions keeps up to three questions that say nothing the sources do not. They
// are only offered: nothing is asked until the lawyer picks one. An Act that no source
// names is left out here too, or a picked question would then vouch for it.
func goodQuestions(all []string, asked string, named []string, given map[string]string) (out []string) {
	passages := slices.Collect(maps.Values(given))
	texts := append([]string{asked}, passages...)
	for _, q := range all {
		q = strings.TrimSpace(spaces.ReplaceAllString(verifier.WithoutLabels(q, given), " "))
		n := utf8.RuneCountInString(q)
		if len(out) < 3 && n >= 10 && n <= 200 && strings.HasSuffix(q, "?") && !strings.EqualFold(q, strings.TrimSpace(asked)) &&
			verifier.MayStand(q) && !doubt.Orders(q) && quote.Figures(q, texts...) && verifier.ActsHold(q, verifier.Grounds{Sources: passages, Named: named}) && !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	return out
}
