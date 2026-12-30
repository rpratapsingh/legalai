package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/citation"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
)

// Every tool reads. None can write, send, browse or run anything, and none takes
// a matter or a person from the model: those come from the task.

const perSearch, perRead, longestResult = 5, 12, 12_000

type call struct {
	task   string
	matter uuid.UUID
	who    authz.AccessScope
	files  []string // the only files the lawyer lets it read; empty for all
	input  input
}

// input holds every tool's fields. Each schema says which ones it takes.
type input struct {
	Query    string   `json:"query"`
	File     string   `json:"file"`
	Files    []string `json:"files"`
	FromPage int      `json:"from_page"`
	Source   string   `json:"source"`
	Steps    []Step   `json:"steps"`
	Question string   `json:"question"`
	Choices  []string `json:"choices"`
	Code     string   `json:"code"`
	Sections string   `json:"sections"`
	Act      string   `json:"act"`
	Section  string   `json:"section"`
	On       string   `json:"on"`
	Title    string   `json:"title"`
	Columns  []Column `json:"columns"`
	Fact     string   `json:"fact"`
	Sources  []string `json:"sources"`
	Item     string   `json:"item"`
	Kind     string   `json:"kind"`
	Serious  string   `json:"serious"`
	Evidence []struct {
		Source string `json:"source"`
		Quote  string `json:"quote"`
	} `json:"evidence"`
}

// Step is one line of the plan the lawyer sees.
type Step struct {
	Text  string `json:"text"`
	State string `json:"state"`
}

// outcome is what a tool gives back. Text is our own words for the model,
// summary is our own words for the lawyer, and found is evidence.
type outcome struct {
	text, summary string
	about         string // the judgment it concerns, from our own library
	found         []writer.Source
	ranks         []int // places in their results, when they differ from the order here
}

// mistake is something the model can put right, such as a wrong label. It goes
// back as a result. Any other error is an outage, which Temporal tries again.
type mistake struct{ text string }

func (m mistake) Error() string { return m.text }
func wrong(format string, a ...any) error {
	return mistake{fmt.Sprintf(format, a...)}
}

type tool struct {
	description, schema string
	title               func(in input) (now, done string)
	run                 func(a *Activities, ctx context.Context, c call) (outcome, error)
}

const none = `{"type":"object","properties":{},"additionalProperties":false}`

func one(name, about string) string {
	return fmt.Sprintf(`{"type":"object","properties":{%q:{"type":"string","description":%q}},"required":[%q],"additionalProperties":false}`, name, about, name)
}

func still(now, done string) func(input) (string, string) {
	return func(input) (string, string) { return now, done }
}

// asked puts the search words in a title. They come from the model, so a
// citation among them is not repeated.
func asked(now, done string) func(input) (string, string) {
	return func(in input) (string, string) {
		if q := verifier.Note(in.Query, nil, 80); q != "" {
			return now + " for “" + q + "”", done + " for “" + q + "”"
		}
		return now, done
	}
}

var tools = map[string]tool{
	"list_files":   {"List the files in this matter that can be read, with their length.", none, still("Listing the case files", "Listed the case files"), (*Activities).listFiles},
	"search_files": {"Find passages in this matter's files.", one("query", "A few plain words about one point."), asked("Searching the case files", "Searched the case files"), (*Activities).searchFiles},
	"read_file": {"Read a file in order, starting at a page. Use it when a passage is cut off or a whole file matters.",
		`{"type":"object","properties":{"file":{"type":"string","description":"The file's name as listed."},"from_page":{"type":"integer","minimum":1,"description":"Where to start. The first page when left out."}},"required":["file"],"additionalProperties":false}`,
		func(in input) (string, string) {
			at := fmt.Sprintf("“%s” from page %d", in.File, max(in.FromPage, 1))
			return "Reading " + at, "Read " + at
		}, (*Activities).readDocument},
	"search_law":            {"Find passages in judgments of the Supreme Court of India.", one("query", "The legal point in a few plain words."), asked("Searching the judgments", "Searched the judgments"), (*Activities).searchLaw},
	"read_judgment":         {"Read what comes just before and after a passage from a judgment.", one("source", "The passage's label, such as S3."), still("Reading more of a judgment", "Read more of a judgment"), (*Activities).readJudgment},
	"check_later_treatment": {"Find out whether later judgments overruled or doubted the judgment a passage comes from.", one("source", "The passage's label, such as S3."), still("Checking what later judgments did", "Checked what later judgments did"), (*Activities).checkTreatment},
	"read_section": {"Read a section of an Act as it stood on a day. Give the day the facts happened, because a section may have changed since.",
		`{"type":"object","properties":{"act":{"type":"string","description":"The Act's name."},"section":{"type":"string","description":"One section number, such as 7 or 6A."},"on":{"type":"string","description":"The day, as YYYY-MM-DD. Today when left out."}},"required":["act","section"],"additionalProperties":false}`,
		func(in input) (string, string) {
			at := "a section of an Act"
			if sectionNumber.MatchString(in.Section) {
				at = "section " + strings.ToUpper(in.Section)
				if name := verifier.Note(in.Act, nil, 80); name != "" {
					at += " of “" + name + "”"
				}
			}
			if d, err := time.Parse(time.DateOnly, in.On); err == nil {
				at += " as on " + d.Format("2 January 2006")
			}
			return "Reading " + at, "Read " + at
		}, (*Activities).readSection},
	"map_section": {"Find out what sections of the old criminal codes became in the new ones, or the reverse. The old codes are IPC, CRPC and IEA (Evidence Act); the new ones are BNS, BNSS and BSA.",
		`{"type":"object","properties":{"code":{"type":"string","enum":["IPC","CRPC","IEA","BNS","BNSS","BSA"],"description":"The code the sections are in."},"sections":{"type":"string","description":"The section numbers, such as 302 or 498A, 34."}},"required":["code","sections"],"additionalProperties":false}`,
		func(in input) (string, string) {
			at := "the criminal codes"
			if refs := citation.CodeSections("sections " + in.Sections + " " + strings.ToUpper(in.Code)); len(refs) > 0 { // only numbers and a code we know
				at = "section"
				if len(refs) > 1 {
					at = "sections"
				}
				for i, r := range refs {
					at += strings.Repeat(",", min(i, 1)) + " " + r.Section
				}
				at += " " + refs[0].Code
			}
			return "Looking up " + at, "Looked up " + at
		}, (*Activities).mapSection},
	"review_files": {"Ask one question of many files at once. Each file is read in full by a part of its own, and you get the checked points. Use it when every file matters; use search_files to find one fact.",
		`{"type":"object","properties":{"question":{"type":"string","description":"What to look for, complete in itself."},"files":{"type":"array","items":{"type":"string"},"description":"File names as listed. Every file when left out."}},"required":["question"],"additionalProperties":false}`,
		func(in input) (string, string) {
			of := "every file"
			if len(in.Files) > 0 {
				of = count(len(in.Files), "file")
			}
			if q := verifier.Note(in.Question, nil, 120); q != "" {
				of += " for “" + q + "”"
			}
			return "Reading " + of, "Read " + of
		}, nil},
	"list_dates": {"List the dates already found in this matter's files.", none, still("Listing the dates found", "Listed the dates found"), (*Activities).listDates},
	"update_plan": {"Show the lawyer your plan. Send the whole list each time.",
		`{"type":"object","properties":{"steps":{"type":"array","minItems":1,"maxItems":8,"items":{"type":"object","properties":{"text":{"type":"string"},"state":{"type":"string","enum":["todo","doing","done"]}},"required":["text","state"],"additionalProperties":false}}},"required":["steps"],"additionalProperties":false}`, nil, nil},
	"propose_problem": {"Put a problem you found on the matter's list, for a lawyer to accept or dismiss. A risk, a paper that is mentioned and not among the files, or two statements that cannot both be true.",
		`{"type":"object","properties":{"kind":{"type":"string","enum":["risk","missing_paper","contradiction"]},"title":{"type":"string","description":"One plain sentence."},"serious":{"type":"string","enum":["high","medium","low"]},"evidence":{"type":"array","minItems":1,"maxItems":4,"items":{"type":"object","properties":{"source":{"type":"string","description":"A label such as S3, from a file."},"quote":{"type":"string","description":"4 to 40 words copied exactly."}},"required":["source","quote"],"additionalProperties":false}}},"required":["kind","title","serious","evidence"],"additionalProperties":false}`,
		still("Proposing a finding", "Proposed a finding"), (*Activities).proposeProblem},
	"propose_fact": {"Suggest one settled fact about this matter that later work should build on, such as who the client is or when a notice was sent. A lawyer decides whether to save it.",
		`{"type":"object","properties":{"fact":{"type":"string","description":"One short sentence."},"sources":{"type":"array","maxItems":8,"items":{"type":"string"},"description":"Labels of the passages from the files it comes from, such as S3. Leave out when the lawyer told you."}},"required":["fact"],"additionalProperties":false}`,
		still("Proposing a case fact", "Proposed a case fact"), (*Activities).proposeFact},
	"propose_table": {"Propose a review table: files as rows, one question in each column. The lawyer decides whether to make it. Use it when the lawyer wants the same facts from many files.",
		`{"type":"object","properties":{"title":{"type":"string"},"columns":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"object","properties":{"title":{"type":"string","description":"One to three words."},"question":{"type":"string","description":"One question about one file, complete in itself."},"kind":{"type":"string","enum":["text","yes_no","date","amount","choice"]},"choices":{"type":"array","items":{"type":"string"},"description":"Only for choice."}},"required":["title","question","kind"],"additionalProperties":false}},"files":{"type":"array","items":{"type":"string"},"description":"File names as listed. Every file when left out."}},"required":["title","columns"],"additionalProperties":false}`, nil, nil},
	"search_library": {"List what the firm's own library holds: templates for drafts, clauses, and playbooks for reviewing contracts. Only approved items. They show how the firm writes, never a fact or the law.",
		`{"type":"object","properties":{"query":{"type":"string","description":"A few plain words. Everything when left out."},"kind":{"type":"string","enum":["template","clause","playbook"]}},"additionalProperties":false}`,
		still("Looking in the firm library", "Looked in the firm library"), (*Activities).searchLibrary},
	"read_library_item": {"Read one item of the firm library in full.", one("item", "Its title, exactly as listed."),
		still("Reading an item of the firm library", "Read an item of the firm library"), (*Activities).readLibraryItem},
	"propose_draft": {"Propose a draft from one of the firm's templates. The lawyer decides whether to make it. Use it when the lawyer wants a notice, a letter, an agreement or another document written.",
		`{"type":"object","properties":{"title":{"type":"string","description":"What the draft is, in a few words."},"item":{"type":"string","description":"The template's title, exactly as listed by search_library."},"files":{"type":"array","items":{"type":"string"},"description":"File names to draw on, as listed. Every file when left out."}},"required":["title","item"],"additionalProperties":false}`, nil, nil},
	"propose_contract_review": {"Propose holding one contract against one of the firm's playbooks. The lawyer decides whether to start it. Use it when the lawyer wants a contract checked or marked up.",
		`{"type":"object","properties":{"file":{"type":"string","description":"The contract's file name, as listed."},"item":{"type":"string","description":"The playbook's title, exactly as listed by search_library."}},"required":["file","item"],"additionalProperties":false}`, nil, nil},
	"ask_lawyer": {"Ask the lawyer one question and wait for the reply. Only when the work cannot go on without it.",
		`{"type":"object","properties":{"question":{"type":"string"},"choices":{"type":"array","maxItems":4,"items":{"type":"string"}}},"required":["question"],"additionalProperties":false}`, nil, nil},
}

// offered lists a recipe's tools in its own order, so the prompt never varies.
func offered(names []string) ([]*mpb.Tool, error) {
	var out []*mpb.Tool
	for _, n := range names {
		t, ok := tools[n]
		if !ok {
			return nil, errors.New("there is no tool called " + n)
		}
		out = append(out, &mpb.Tool{Name: n, Description: t.description, InputSchema: t.schema})
	}
	return out, nil
}

// Check stops the service at start when a recipe names a tool that does not exist.
func Check(all map[string]recipes.Agent) error {
	for _, r := range all {
		if _, err := offered(r.Tools); err != nil {
			return fmt.Errorf("recipe %s: %w", r.Name, err)
		}
	}
	return nil
}

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (a *Activities) ready(ctx context.Context, c call) ([]*corepb.ReadyFile, error) {
	r, err := a.Matters.ListReadyFiles(authz.Pass(ctx, c.who), &corepb.ListReadyFilesRequest{MatterId: c.matter.String()})
	if err != nil {
		return nil, err
	}
	if len(c.files) == 0 {
		return r.Files, nil
	}
	return slices.DeleteFunc(r.Files, func(f *corepb.ReadyFile) bool { return !slices.Contains(c.files, f.Id) }), nil
}

func (a *Activities) listFiles(ctx context.Context, c call) (outcome, error) {
	docs, err := a.ready(ctx, c)
	if err != nil {
		return outcome{}, err
	}
	var b strings.Builder
	for i, d := range docs {
		if i == 200 {
			fmt.Fprintf(&b, "\nand %d more. Search to find them.", len(docs)-i)
			break
		}
		fmt.Fprintf(&b, "\n%s (%s)", d.Name, count(int(d.Pages), "page"))
	}
	if len(docs) == 0 {
		return outcome{text: "There are no files in this matter yet.", summary: "No files yet"}, nil
	}
	return outcome{text: count(len(docs), "file") + ":" + b.String(), summary: count(len(docs), "file")}, nil
}

func fromFile(p *spb.Passage) writer.Source {
	return writer.Source{Kind: writer.File, ID: p.Id, Title: p.FileName, Text: p.Text, Page: int(p.Page)}
}

func fromLaw(p *cpb.Passage) writer.Source {
	return writer.Source{Kind: writer.Law, ID: p.Id, Title: p.Title, Text: p.Text, Citations: p.Citations, Decided: p.Decided, Paragraph: int(p.Paragraph), Page: int(p.PageFrom)}
}

func passages(found []writer.Source) outcome {
	if len(found) == 0 {
		return outcome{text: "Nothing was found. Try other words.", summary: "Nothing found"}
	}
	s := count(len(found), "passage")
	return outcome{text: s + ".", summary: s, found: found}
}

func words(c call) (string, error) {
	q := strings.TrimSpace(c.input.Query)
	if q == "" || len([]rune(q)) > 2000 {
		return "", wrong("Send a query of a few words.")
	}
	return q, nil
}

func (a *Activities) searchFiles(ctx context.Context, c call) (outcome, error) {
	q, err := words(c)
	if err != nil {
		return outcome{}, err
	}
	r, err := a.Files.SearchMatter(authz.Pass(ctx, c.who), &spb.SearchMatterRequest{MatterId: c.matter.String(), Query: q, Limit: perSearch, FileIds: c.files})
	if err != nil {
		return outcome{}, err
	}
	var found []writer.Source
	for _, p := range r.Passages {
		found = append(found, fromFile(p))
	}
	return passages(found), nil
}

func (a *Activities) searchLaw(ctx context.Context, c call) (outcome, error) {
	q, err := words(c)
	if err != nil {
		return outcome{}, err
	}
	r, err := a.Law.SearchLaw(ctx, &cpb.SearchLawRequest{Query: q, Limit: perSearch})
	if err != nil {
		return outcome{}, err
	}
	var found []writer.Source
	for _, p := range r.Passages {
		found = append(found, fromLaw(p))
	}
	return passages(found), nil
}

func (a *Activities) readDocument(ctx context.Context, c call) (outcome, error) {
	docs, err := a.ready(ctx, c)
	if err != nil {
		return outcome{}, err
	}
	// Found by name among this matter's files, so another matter's file is simply unknown.
	file := find(docs, c.input.File)
	if file == nil {
		return outcome{}, wrong("There is no file with that name. Call list_files to see the names.")
	}
	id := file.Id
	first := max(c.input.FromPage, 1)
	var found []writer.Source
	next := 0
	const page = 100
	for from := int32(0); next == 0; {
		r, err := a.Files.ListPassages(authz.Pass(ctx, c.who), &spb.ListPassagesRequest{FileId: id, FromOrdinal: from, Limit: page})
		if err != nil {
			return outcome{}, err
		}
		for _, p := range r.Passages {
			if int(p.Page) < first {
				continue
			}
			if len(found) == perRead {
				next = int(p.Page)
				break
			}
			found = append(found, fromFile(p))
		}
		if len(r.Passages) < page {
			break
		}
		from = r.Passages[len(r.Passages)-1].Ordinal + 1
	}
	if len(found) == 0 {
		return outcome{}, wrong("That file has no page %d.", first)
	}
	out := passages(found)
	out.summary = count(found[len(found)-1].Page-found[0].Page+1, "page")
	if next > 0 {
		out.text += fmt.Sprintf(" The file goes on from page %d.", next)
	}
	return out, nil
}

// labelled finds the passage a label stands for in this task.
func (a *Activities) labelled(ctx context.Context, c call) (writer.Source, error) {
	var n int
	var s writer.Source
	if _, err := fmt.Sscanf(strings.Trim(strings.ToUpper(c.input.Source), "[]() "), "S%d", &n); err != nil {
		return s, wrong("Send a passage's label, such as S3.")
	}
	err := a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT kind, passage_id::text, title FROM agents.task_passages WHERE task_id=$1 AND label=$2`, c.task, n).Scan(&s.Kind, &s.ID, &s.Title)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return s, wrong("No passage has that label.")
	case err == nil && s.Kind != writer.Law:
		return s, wrong("That passage does not come from a judgment.")
	}
	return s, err
}

func (a *Activities) readJudgment(ctx context.Context, c call) (outcome, error) {
	s, err := a.labelled(ctx, c)
	if err != nil {
		return outcome{}, err
	}
	r, err := a.Law.GetContext(ctx, &cpb.GetContextRequest{Id: s.ID})
	if err != nil {
		return outcome{}, err
	}
	var found []writer.Source
	for _, p := range r.Passages {
		found = append(found, fromLaw(p))
	}
	out := passages(found)
	out.about = s.Title
	return out, nil
}

func (a *Activities) checkTreatment(ctx context.Context, c call) (outcome, error) {
	s, err := a.labelled(ctx, c)
	if err != nil {
		return outcome{}, err
	}
	r, err := a.Law.GetTreatment(ctx, &cpb.GetTreatmentRequest{PassageIds: []string{s.ID}})
	if err != nil {
		return outcome{}, err
	}
	t, ok := r.ByPassage[s.ID]
	if !ok || r.JudgmentsChecked == 0 {
		return outcome{text: "Later treatment has not been checked for this judgment. Do not assume it still stands.", summary: "Not checked", about: s.Title}, nil
	}
	if len(t.Negative) == 0 {
		return outcome{text: fmt.Sprintf("No negative treatment was found in our library of %d judgments. That does not prove the judgment is safe to rely on.", r.JudgmentsChecked), summary: "No negative treatment found in our library", about: s.Title}, nil
	}
	var b strings.Builder
	for _, e := range t.Negative {
		state := "Not yet reviewed by a lawyer, so only possible"
		if e.Confirmed {
			state = "Confirmed by a lawyer"
		}
		fmt.Fprintf(&b, "\n%s. %s.", strings.ReplaceAll(e.Kind, "_", " "), state)
	}
	// The later judgment's own passage comes back as evidence, so it can be cited.
	var ids []string
	for _, e := range t.Negative[:min(len(t.Negative), 3)] {
		ids = append(ids, e.PassageId)
	}
	p, err := a.Law.GetPassages(ctx, &cpb.GetPassagesRequest{Ids: ids})
	if err != nil {
		return outcome{}, err
	}
	out := outcome{text: "Later judgments:" + b.String(), summary: "Possible negative treatment found", about: s.Title}
	if t.Negative[0].Confirmed {
		out.summary = "Negative treatment found"
	}
	for _, x := range p.Passages {
		out.found = append(out.found, fromLaw(x))
	}
	return out, nil
}

var sectionNumber = regexp.MustCompile(`^\d{1,3}[A-Za-z]{0,3}(?:\(\w{1,4}\))*$`)

func (a *Activities) readSection(ctx context.Context, c call) (outcome, error) {
	r, err := a.Law.GetSection(ctx, &cpb.GetSectionRequest{Act: c.input.Act, Section: c.input.Section, On: c.input.On})
	switch status.Code(err) {
	case codes.OK:
	case codes.InvalidArgument:
		return outcome{}, wrong("Name one Act and one section number, and write the date as YYYY-MM-DD.")
	case codes.NotFound: // our own words: which Acts we hold
		return outcome{text: status.Convert(err).Message() + " Do not say what the section provides.", summary: "Not in the library"}, nil
	default:
		return outcome{}, err
	}
	v := r.Version
	name := "Section " + v.Number + ", " + r.Act.Title
	on := longDay(r.On)
	asked := ""
	if c.input.On == "" {
		asked = " No date was given, so this is how it stands today. Ask for the day of the facts if that matters."
	}
	standing := Standing(v)
	if v.State == "before" || v.State == "unknown" {
		return outcome{text: name + ": " + standing + " Do not guess what it said on " + on + ".", summary: "Our copy does not cover that day", about: name}, nil
	}
	// What we know about its life goes before its words, so a section that was
	// struck down can be cited as exactly that.
	body := v.Heading + ". " + standing
	if v.Text != "" {
		body += "\n" + v.Text
	}
	if r.Act.Invented {
		body = "This Act is invented for tests. It is not law.\n" + body
	}
	return outcome{text: "As on " + on + "." + asked + " Amendments were checked until " + longDay(r.Act.CheckedUntil) + ".", summary: map[string]string{"in_force": "In force on " + on, "not_yet": "Not in force on " + on,
		"struck_down": "Struck down by " + on, "omitted": "Left out by " + on, "renumbered": "Renumbered by " + on}[v.State], about: name,
		found: []writer.Source{{Kind: writer.Act, ID: v.Id, Title: name, Text: body, Decided: r.On}}}, nil
}

func longDay(iso string) string {
	d, err := time.Parse(time.DateOnly, iso)
	if err != nil {
		return "an unknown day"
	}
	return d.Format("2 January 2006")
}

// Standing says in one or two sentences what a version's dates mean.
func Standing(v *cpb.SectionVersion) string {
	by := ""
	if v.ChangedBy != "" {
		by = " By: " + v.ChangedBy + "."
	}
	last := ""
	if v.Until != "" {
		if d, err := time.Parse(time.DateOnly, v.Until); err == nil {
			last = " until " + d.AddDate(0, 0, -1).Format("2 January 2006")
		}
	}
	from := longDay(v.From)
	switch v.State {
	case "in_force":
		return "In force from " + from + last + "." + by
	case "not_yet":
		return "Passed, but not in force from " + from + last + "." + by
	case "struck_down":
		return "Struck down from " + from + last + "." + by
	case "omitted":
		return "Left out of the Act from " + from + last + "." + by
	case "renumbered":
		return "Section " + v.Became + " from " + from + "." + by
	case "unknown":
		return "Our copy has a gap from " + from + last + "."
	}
	return "The day lies before the first version we hold."
}

// mapSection answers in our own words, from a table made by us. It is a pointer
// for more searching and not evidence, so it has no label to cite.
func (a *Activities) mapSection(ctx context.Context, c call) (outcome, error) {
	counterparts, err := a.Law.GetCounterparts(ctx, &cpb.GetCounterpartsRequest{Code: c.input.Code, Text: c.input.Sections})
	switch status.Code(err) {
	case codes.OK:
	case codes.InvalidArgument:
		return outcome{}, wrong("Send a code and its section numbers, such as IPC and 302.")
	case codes.NotFound:
		return outcome{text: "There is no table for that code.", summary: "Not available"}, nil
	default:
		return outcome{}, err
	}
	old := strings.EqualFold(strings.TrimSpace(c.input.Code), counterparts.OldCode.GetCode())
	mine, other := counterparts.NewCode.GetCode(), counterparts.OldCode.GetCode()
	if old {
		mine, other = other, mine
	}
	var b strings.Builder
	found, draft := 0, false
	for _, x := range counterparts.Sections {
		if !x.Known {
			fmt.Fprintf(&b, "\nSection %s is not in our copy of the %s.", x.Section, mine)
			continue
		}
		for _, p := range x.Counterparts {
			from, to := p.NewSection, p.OldSection
			if old {
				from, to = to, from
			}
			found++
			draft = draft || !p.Confirmed
			if to == "" {
				fmt.Fprintf(&b, "\nSection %s %s has no counterpart in the %s: %s.", from, mine, other, p.Topic)
			} else {
				fmt.Fprintf(&b, "\nSection %s %s corresponds to section %s %s: %s.", from, mine, to, other, p.Topic)
			}
			if p.Note != "" {
				b.WriteString(" " + p.Note)
			}
		}
		if x.Incomplete {
			fmt.Fprintf(&b, "\nPart of what we had on section %s was rejected by a lawyer, so this may not be everything.", x.Section)
		}
	}
	if found > 0 && counterparts.Rule != "" {
		b.WriteString("\n" + counterparts.Rule)
		draft = draft || !counterparts.RuleConfirmed
	}
	out := outcome{text: strings.TrimSpace(b.String()), summary: count(found, "counterpart")}
	if draft {
		out.text += "\nThis is a draft that no lawyer has reviewed. Use it to search, not as authority."
		out.summary += ", not yet reviewed"
	}
	return out, nil
}

func (a *Activities) listDates(ctx context.Context, c call) (outcome, error) {
	var out outcome
	lines := 0
	err := a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT passage_id::text, file_name, page, sentence, day, no_year, kind FROM agents.dates WHERE matter_id=$1 AND review<>'dismissed' AND kind<>'reference' AND (cardinality($2::uuid[])=0 OR file_id=ANY($2)) ORDER BY no_year, day, position LIMIT 40`, c.matter, append([]string{}, c.files...))
		if err != nil {
			return err
		}
		var b strings.Builder
		seen := map[string]int{}
		for rows.Next() {
			var id, name, text, kind string
			var page int
			var day time.Time
			var noYear bool
			if err := rows.Scan(&id, &name, &page, &text, &day, &noYear, &kind); err != nil {
				return err
			}
			lines++
			when := day.Format("2 January 2006")
			if noYear {
				when = day.Format("2 January") + ", year not stated"
			}
			if kind == "deadline" {
				when += " (possible deadline)"
			}
			fmt.Fprintf(&b, "\n%s, in %s page %d", when, name, page)
			if at, ok := seen[id]; ok {
				out.found[at].Text += " " + text
				continue
			}
			seen[id] = len(out.found)
			out.found = append(out.found, writer.Source{Kind: writer.File, ID: id, Title: name, Text: text, Page: page})
		}
		out.text = count(lines, "date") + ":" + b.String()
		return rows.Err()
	})
	if err == nil && lines == 0 {
		return outcome{text: "No dates have been found yet. The lawyer can build a chronology under Dates.", summary: "None found yet"}, nil
	}
	out.summary = count(lines, "date")
	return out, err
}

func parse(raw string) (in input, err error) {
	d := json.NewDecoder(strings.NewReader(raw))
	if err := d.Decode(&in); err != nil {
		return in, wrong("The input does not match the tool's schema.")
	}
	return in, nil
}
