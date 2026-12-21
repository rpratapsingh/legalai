// Package drafts writes a draft section by section from an approved template and
// the files of a matter. The model only proposes; our code decides whether a
// block is the template's wording, rests on a source, or must be checked.
// Temporal holds only IDs.
package drafts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
)

const (
	WorkflowName = "WriteDraft"
	Prefix       = "Draft" // before each step's name, since tables have a Finish too
	Signal       = "draft"
	Longest      = 24 * time.Hour
)

func steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat, WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{job.NoAccess}}})
}

// WriteDraft writes every section that waits in this run, or finds a source for
// one block. A section that fails does not stop the others.
func WriteDraft(ctx workflow.Context, run string, parallel int) error {
	clean, _ := workflow.NewDisconnectedContext(ctx)
	end := func(status string, cause error) error {
		var err error
		if !job.Is(cause, job.NoAccess) {
			err = workflow.ExecuteActivity(steps(clean, time.Minute, 0, 20), Prefix+"Finish", run, status).Get(clean, nil)
		}
		if job.Is(cause, job.NoAccess) || job.Is(err, job.NoAccess) {
			return workflow.ExecuteActivity(steps(clean, time.Minute, 0, 20), Prefix+"Abandon", run).Get(clean, nil)
		}
		return err
	}
	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	stopped := false
	workflow.Go(work, func(c workflow.Context) {
		s := workflow.NewSelector(c)
		s.AddReceive(workflow.GetSignalChannel(ctx, Signal), func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(c, nil); stopped = true; cancel() })
		s.AddReceive(c.Done(), func(workflow.ReceiveChannel, bool) {})
		s.Select(c)
	})
	over := func(err error) error {
		if stopped {
			return end("stopped", nil)
		}
		return end("failed", err)
	}
	var plan Plan
	if err := workflow.ExecuteActivity(steps(work, time.Minute, 0, 10), Prefix+"Next", run).Get(work, &plan); err != nil {
		return over(err)
	}
	if plan.Block != "" {
		if err := workflow.ExecuteActivity(steps(work, 30*time.Minute, temporalx.DeadAfter, 4), Prefix+"FindSource", run, plan.Block).Get(work, nil); err != nil {
			return over(err)
		}
		return end("done", nil)
	}
	slots, all := workflow.NewSemaphore(work, int64(max(parallel, 1))), workflow.NewWaitGroup(work)
	var lost error
	for _, id := range plan.Sections {
		if err := slots.Acquire(work, 1); err != nil || lost != nil {
			break
		}
		all.Add(1)
		workflow.Go(work, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			err := workflow.ExecuteActivity(steps(c, 2*time.Hour, temporalx.DeadAfter, 4), Prefix+"WriteSection", run, id).Get(c, nil)
			if err != nil && !job.Is(err, job.NoAccess) && !temporal.IsCanceledError(err) {
				err = workflow.ExecuteActivity(steps(c, time.Minute, 0, 8), Prefix+"SectionFailed", run, id).Get(c, nil)
			}
			if err != nil {
				lost = cmp.Or(lost, err)
			}
		})
	}
	all.Wait(clean) // a stop waits for what is being saved
	if err := cmp.Or(lost, work.Err()); err != nil {
		return over(err)
	}
	return end("done", nil)
}

// Plan is what one run has to do. IDs only.
type Plan struct {
	Block    string
	Sections []string
}

type Activities struct {
	Base   job.Base
	Files  spb.SearchServiceClient
	Law    cpb.CorpusServiceClient
	Models mpb.ModelGatewayServiceClient
	Recipe recipes.Draft
	// Sources is how many passages one section reads; 0 means the recipe's number.
	Sources int
}

func (a *Activities) most() int { return cmp.Or(a.Sources, a.Recipe.Limits.Sources) }

func (a *Activities) Next(ctx context.Context, run string) (p Plan, err error) {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return p, err
	}
	err = a.Base.Save(ctx, who, "listing the sections", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT coalesce(block_id::text,'') FROM agents.draft_runs WHERE id=$1 AND status='working'`, run).Scan(&p.Block); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM agents.draft_sections WHERE run_id=$1 AND status IN ('queued','writing') AND NOT removed ORDER BY position`, run)
		if err != nil {
			return err
		}
		p.Sections, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return p, err
}

// cited is a source as the screen shows it, with the words it rests on.
type cited struct {
	Kind      writer.Kind `json:"kind"`
	PassageID string      `json:"passageId"`
	Title     string      `json:"title"`
	Citations []string    `json:"citations"`
	Decided   string      `json:"decided"`
	Paragraph int         `json:"paragraph"`
	Page      int         `json:"page"`
	Quote     string      `json:"quote"`
}

func cite(s writer.Source, quote string) cited {
	return cited{s.Kind, s.ID, s.Title, append([]string{}, s.Citations...), s.Decided, s.Paragraph, s.Page, strings.TrimSpace(quote)}
}

type block struct {
	kind, text, note string
	sources          []cited
}

type section struct {
	title, heading, template, ask string
	version                       int
	files                         []string
	open                          bool // false when it is over, or was stopped
}

func (a *Activities) begin(ctx context.Context, who authz.AccessScope, run, id string) (s section, err error) {
	err = a.Base.Save(ctx, who, "starting the section", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE agents.draft_sections s SET status='writing', note='' FROM agents.drafts d
			WHERE s.id=$1 AND s.run_id=$2 AND s.status IN ('queued','writing') AND d.id=s.draft_id
			RETURNING d.title, s.heading, s.template, s.ask, (SELECT coalesce(max(version),0) FROM agents.draft_blocks WHERE section_id=s.id),
				ARRAY(SELECT document_id::text FROM agents.draft_files WHERE draft_id=d.id ORDER BY 1)`, id, run).Scan(&s.title, &s.heading, &s.template, &s.ask, &s.version, &s.files)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		s.open = err == nil
		return err
	})
	return s, err
}

// WriteSection writes a new version of one section and saves it whole, so a
// crash never leaves half of one.
func (a *Activities) WriteSection(ctx context.Context, run, id string) error {
	defer temporalx.KeepAlive(ctx)()
	who, project, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	s, err := a.begin(ctx, who, run, id)
	if err != nil || !s.open {
		return err
	}
	if s.ask != "" {
		d := guard.Check(ctx, func(x context.Context, rules, u, schema string) (string, error) {
			return writer.Ask(x, a.Models, "scope_check", rules, nil, u, schema)
		}, "For one section of a legal document: "+s.ask)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d == guard.Refused {
			return a.fail(ctx, run, id, "legalAI does not help with this kind of request.")
		}
	}
	var blocks []block
	left := 0
	if s.template != "" {
		if blocks, left, err = a.fill(ctx, run, project, s); err != nil {
			return job.Plain("filling the gaps", err)
		}
	}
	if s.ask != "" || s.template == "" {
		more, n, err := a.free(ctx, run, project, s)
		if err != nil {
			return job.Plain("writing the section", err)
		}
		blocks, left = append(blocks, more...), left+n
	}
	if len(blocks) > a.Recipe.Limits.Blocks {
		blocks = blocks[:a.Recipe.Limits.Blocks]
	}
	note := ""
	if len(blocks) == 0 {
		note = "Nothing was found to write this from. Write it yourself, or say more about what it should hold."
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "saving the section", func(tx pgx.Tx) error {
		// Only while it is still ours: a stop that came first wins.
		var mine bool
		if err := tx.QueryRow(ctx, `SELECT run_id=$2 AND status='writing' FROM agents.draft_sections WHERE id=$1 FOR UPDATE`, id, run).Scan(&mine); err != nil || !mine {
			return err
		}
		for i, b := range blocks {
			raw, err := json.Marshal(append([]cited{}, b.sources...))
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_blocks (id,firm_id,project_id,section_id,version,position,kind,text,sources,note) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				uuid.New(), who.FirmID(), project, id, s.version+1, i+1, b.kind, b.text, raw, b.note); err != nil {
				return err
			}
		}
		// Nothing written leaves the version that was there.
		_, err := tx.Exec(ctx, `UPDATE agents.draft_sections SET status='written', version=CASE WHEN $2 THEN $3 ELSE version END, left_out=$4, note=$5 WHERE id=$1`, id, len(blocks) > 0, s.version+1, left, note)
		return err
	})
}

// Gaps lists the names between [[ and ]] in the order they come.
func Gaps(text string) (names []string) {
	for {
		_, rest, ok := strings.Cut(text, "[[")
		if !ok {
			return names
		}
		name, after, ok := strings.Cut(rest, "]]")
		if !ok {
			return names
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		text = after
	}
}

const fillSchema = `{"type":"object","properties":{"gaps":{"type":"array","maxItems":60,"items":{"type":"object","properties":{"gap":{"type":"integer"},"value":{"type":"string"},"source":{"type":"string"},"quote":{"type":"string"}},"required":["gap","value","source","quote"]}}},"required":["gaps"]}`

type filling struct {
	value string
	from  cited
}

// figures reports whether every figure in the value stands in the quote. A model
// that gets one digit of a sum wrong must not fill a gap.
func figures(value, quote string) bool {
	runs := func(s string) (out []string) {
		s = strings.ReplaceAll(s, ",", "")
		return strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	}
	have := runs(quote)
	for _, n := range runs(value) {
		if !slices.Contains(have, n) {
			return false
		}
	}
	return true
}

// fill keeps the template's words and puts in only what a file of the matter
// settles. A gap that is not settled stays open, for the lawyer.
func (a *Activities) fill(ctx context.Context, run string, project uuid.UUID, s section) (blocks []block, left int, err error) {
	names := Gaps(s.template)
	filled := map[string]filling{}
	if len(names) > 0 {
		queries := make([]string, len(names))
		for i, n := range names {
			queries[i] = n
		}
		found, err := a.search(ctx, run, project, s.files, queries, false)
		if err != nil {
			return nil, 0, err
		}
		if len(found) > 0 {
			if filled, left, err = a.settle(ctx, s, names, found); err != nil {
				return nil, 0, err
			}
		}
	}
	for _, line := range strings.Split(s.template, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		gaps := Gaps(line)
		b := block{kind: "template", text: line}
		for _, g := range gaps {
			f, ok := filled[g]
			if !ok {
				b.kind, b.note = "check", "Something is missing here."
				continue
			}
			b.text = strings.ReplaceAll(b.text, "[["+g+"]]", f.value)
			b.sources = append(b.sources, f.from)
			if b.kind == "template" {
				b.kind = "sourced"
			}
		}
		blocks = append(blocks, b)
	}
	return blocks, left, nil
}

func (a *Activities) settle(ctx context.Context, s section, names []string, found []writer.Source) (map[string]filling, int, error) {
	given, sources, at := label(found)
	var list strings.Builder
	for i, n := range names {
		fmt.Fprintf(&list, "%d. %s\n", i+1, n)
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Fill, sources, "Document: "+s.title+"\nSection: "+s.heading+"\nWording:\n"+s.template+"\n\nGaps:\n"+list.String(), fillSchema)
	if err != nil {
		return nil, 0, err
	}
	var reply struct {
		Gaps []struct {
			Gap                  int
			Value, Source, Quote string
		}
	}
	out, left := map[string]filling{}, 0
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return out, 1, nil // a reply we cannot read fills nothing
	}
	for _, r := range reply.Gaps {
		if r.Gap < 1 || r.Gap > len(names) {
			left++
			continue
		}
		name, value := names[r.Gap-1], strings.Join(strings.Fields(verifier.WithoutLabels(r.Value, given)), " ")
		if _, done := out[name]; done {
			continue
		}
		source := strings.Trim(strings.ToUpper(strings.TrimSpace(r.Source)), "[]()")
		if value == "" || len(value) > 400 || strings.ContainsAny(value, "[]") || strings.TrimSpace(r.Quote) == "" || !figures(value, r.Quote) {
			left++
			continue
		}
		why, err := verifier.Check(ctx, verifier.Paragraph{Text: "The " + name + " is: " + value + ".", Sources: []string{source}, Quote: r.Quote}, given, writer.Support(a.Models, "What is the "+name+"?", sources))
		if err != nil {
			return nil, 0, err
		}
		if why != verifier.OK {
			left++
			continue
		}
		out[name] = filling{value, cite(at[source], r.Quote)}
	}
	return out, left, nil
}

func label(found []writer.Source) (given map[string]string, sources []*mpb.Source, at map[string]writer.Source) {
	given, at = map[string]string{}, map[string]writer.Source{}
	for i, p := range found {
		l, what := fmt.Sprintf("S%d", i+1), "Document from the case"
		if p.Kind == writer.Law {
			what = "Judgment of the Supreme Court"
		}
		given[l], at[l] = p.Text, p
		sources = append(sources, &mpb.Source{Id: l, Text: "(" + what + ")\n" + p.Text})
	}
	return given, sources, at
}

// free writes what the template has no words for.
func (a *Activities) free(ctx context.Context, run string, project uuid.UUID, s section) (blocks []block, left int, err error) {
	want := cmp.Or(s.ask, s.heading)
	found, err := a.search(ctx, run, project, s.files, []string{s.heading + ". " + want}, true)
	if err != nil || len(found) == 0 {
		return nil, 0, err
	}
	w := writer.Writer{Models: a.Models, Job: a.Recipe.Job, Rules: a.Recipe.Write, Unsourced: func(text string) error {
		blocks = append(blocks, block{kind: "check", text: text, note: "No source was found for this."})
		return nil
	}}
	r, err := w.Write(ctx, "Write the section \""+s.heading+"\" of the document \""+s.title+"\". It should hold: "+want, found, func(text string, used []writer.Source) error {
		b := block{kind: "sourced", text: text}
		for _, u := range used {
			b.sources = append(b.sources, cite(u, ""))
		}
		blocks = append(blocks, b)
		return nil
	})
	for i := range blocks {
		if strings.Contains(blocks[i].text, "[[") { // only a template may leave a gap
			blocks[i].text = strings.NewReplacer("[[", "[", "]]", "]").Replace(blocks[i].text)
		}
	}
	return blocks, r.Removed, err
}

// search gathers passages for several queries in turn, so each has its share.
func (a *Activities) search(ctx context.Context, run string, project uuid.UUID, files, queries []string, law bool) ([]writer.Source, error) {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	each := max(a.most()/max(len(queries), 1), 3)
	var lists [][]writer.Source
	for i, q := range queries {
		if i > 0 && i%8 == 0 { // the identity lasts one minute
			if who, _, err = a.Base.Open(ctx, run); err != nil {
				return nil, err
			}
		}
		q = string([]rune(q)[:min(len([]rune(q)), 2000)])
		r, err := a.Files.SearchProject(authz.Pass(ctx, who), &spb.SearchProjectRequest{ProjectId: project.String(), Query: q, Limit: int32(each), DocumentIds: files})
		if err != nil {
			return nil, err
		}
		var l []writer.Source
		for _, p := range r.Passages {
			l = append(l, writer.Source{Kind: writer.File, ID: p.Id, Title: p.DocumentName, Text: p.Text, Page: int(p.Page)})
		}
		lists = append(lists, l)
		if !law {
			continue
		}
		j, err := a.Law.SearchLaw(ctx, &cpb.SearchLawRequest{Query: q, Limit: int32(each)})
		if err != nil {
			return nil, err
		}
		l = nil
		for _, p := range j.Passages {
			l = append(l, writer.Source{Kind: writer.Law, ID: p.Id, Title: p.Title, Text: p.Text, Citations: p.Citations, Decided: p.Decided, Paragraph: int(p.Paragraph), Page: int(p.PageFrom), SourceID: p.SourceId})
		}
		lists = append(lists, l)
	}
	var out []writer.Source
	seen := map[string]bool{}
	for n := 0; ; n++ {
		more := false
		for _, l := range lists {
			if n >= len(l) {
				continue
			}
			more = true
			if !seen[l[n].ID] && len(out) < a.most() {
				seen[l[n].ID] = true
				out = append(out, l[n])
			}
		}
		if !more || len(out) >= a.most() {
			return out, nil
		}
	}
}

const findSchema = `{"type":"object","properties":{"source":{"type":"string"},"quote":{"type":"string"}},"required":["source","quote"]}`

// FindSource looks for a passage that says what a block says. The block's words
// are never changed.
func (a *Activities) FindSource(ctx context.Context, run, id string) error {
	defer temporalx.KeepAlive(ctx)()
	who, project, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var words string
	var files []string
	if err := a.Base.Save(ctx, who, "reading the block", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT b.text, ARRAY(SELECT document_id::text FROM agents.draft_files WHERE draft_id=r.draft_id) FROM agents.draft_blocks b, agents.draft_runs r WHERE b.id=$1 AND r.id=$2`, id, run).Scan(&words, &files)
	}); err != nil {
		return err
	}
	found, err := a.search(ctx, run, project, files, []string{words}, true)
	if err != nil {
		return job.Plain("looking for a source", err)
	}
	var proof *cited
	if len(found) > 0 {
		given, sources, at := label(found)
		raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Find, sources, "Paragraph:\n"+words, findSchema)
		if err != nil {
			return job.Plain("looking for a source", err)
		}
		var r struct{ Source, Quote string }
		if json.Unmarshal([]byte(raw), &r) == nil && strings.TrimSpace(r.Source) != "" && strings.TrimSpace(r.Quote) != "" {
			source := strings.Trim(strings.ToUpper(strings.TrimSpace(r.Source)), "[]()")
			why, err := verifier.Check(ctx, verifier.Paragraph{Text: words, Sources: []string{source}, Quote: r.Quote}, given, writer.Support(a.Models, words, sources))
			if err != nil {
				return job.Plain("checking the source", err)
			}
			if why == verifier.OK {
				c := cite(at[source], r.Quote)
				proof = &c
			}
		}
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "saving the source", func(tx pgx.Tx) error {
		if proof == nil {
			_, err := tx.Exec(ctx, `UPDATE agents.draft_blocks SET note='No source was found that says this.' WHERE id=$1 AND text=$2 AND NOT removed`, id, words)
			return err
		}
		raw, err := json.Marshal([]cited{*proof})
		if err != nil {
			return err
		}
		// Only if nobody changed the words in the meantime.
		_, err = tx.Exec(ctx, `UPDATE agents.draft_blocks SET kind='sourced', sources=$3, note='', confirmed_by=NULL, confirmed_at=NULL WHERE id=$1 AND text=$2 AND NOT removed`, id, words, raw)
		return err
	})
}

func (a *Activities) fail(ctx context.Context, run, id, note string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.draft_sections SET status='failed', note=$3 WHERE id=$1 AND run_id=$2 AND status IN ('queued','writing')`, id, run, note)
		return err
	})
}

// SectionFailed records that a section could not be written.
func (a *Activities) SectionFailed(ctx context.Context, run, id string) error {
	return a.fail(ctx, run, id, "This section could not be written. Try again.")
}

// Finish closes the run and gives back the person's identity.
func (a *Activities) Finish(ctx context.Context, run, status string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "finishing the draft", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.draft_sections SET status='stopped' WHERE run_id=$1 AND status IN ('queued','writing')`, run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.draft_runs SET status=$2, finished_at=clock_timestamp() WHERE id=$1 AND status='working'`, run, status)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
	return job.Plain("ending the work", err)
}

// Abandon ends the run when the person can no longer edit the matter.
func (a *Activities) Abandon(ctx context.Context, run string) error {
	id, err := uuid.Parse(run)
	if err != nil {
		return job.Plain("ending the draft", err)
	}
	return job.Plain("ending the draft", a.Base.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT agents.abandon_draft($1)`, id)
		return err
	}))
}
