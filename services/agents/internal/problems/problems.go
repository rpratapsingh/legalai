// Package problems looks for problems in a matter's files. Each file is read from
// start to end. Then statements from different files are compared. Everything it
// finds is a proposal that a lawyer accepts or dismisses.
package problems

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
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/relations"
)

const (
	WorkflowName = "FindProblems"
	Prefix       = "Problems"
	Signal       = "problems"
	Longest      = 3 * 24 * time.Hour

	Risk, Missing, Contradiction = "risk", "missing_paper", "contradiction"

	group = 15 // statements on each side of one comparison
)

func steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat, WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{job.NoAccess}}})
}

// FindProblems reads every file and then compares them. A file that cannot be read
// is marked and does not stop the rest.
func FindProblems(ctx workflow.Context, run string, parallel int) error {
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
	var files []string
	if err := workflow.ExecuteActivity(steps(work, time.Minute, 0, 10), Prefix+"Plan", run).Get(work, &files); err != nil {
		return over(err)
	}
	slots, all := workflow.NewSemaphore(work, int64(max(parallel, 1))), workflow.NewWaitGroup(work)
	var lost error
	for _, f := range files {
		if err := slots.Acquire(work, 1); err != nil || lost != nil {
			break
		}
		all.Add(1)
		workflow.Go(work, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			err := workflow.ExecuteActivity(steps(c, 6*time.Hour, temporalx.DeadAfter, 5), Prefix+"ReadFile", run, f).Get(c, nil)
			if err != nil && !job.Is(err, job.NoAccess) && !temporal.IsCanceledError(err) {
				err = workflow.ExecuteActivity(steps(c, time.Minute, 0, 8), Prefix+"FileFailed", run, f).Get(c, nil)
			}
			if err != nil {
				lost = cmp.Or(lost, err)
			}
		})
	}
	all.Wait(work)
	if err := cmp.Or(lost, work.Err()); err != nil {
		return over(err)
	}
	if err := workflow.ExecuteActivity(steps(work, 2*time.Hour, temporalx.DeadAfter, 5), Prefix+"Compare", run).Get(work, nil); err != nil {
		return over(err)
	}
	return end("done", nil)
}

type Activities struct {
	Base    job.Base
	Matters corepb.MatterServiceClient
	Files   spb.SearchServiceClient
	Models  mpb.ModelGatewayServiceClient
	Recipe  recipes.Problems
	Batch   int // passages the model reads at once; 0 means 8
}

// Plan lists the files this run will read. Doing it again gives the same list.
func (a *Activities) Plan(ctx context.Context, run string) (ids []string, err error) {
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	docs, err := a.Matters.ListReadyFiles(authz.Pass(ctx, who), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return nil, job.Plain("listing the files", err)
	}
	if len(docs.Files) > a.Recipe.Limits.Files {
		return nil, a.Base.Save(ctx, who, "refusing the run", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE agents.problem_runs SET problem=$2 WHERE id=$1`, run, fmt.Sprintf("This matter has %d files that can be read. One run reads up to %d.", len(docs.Files), a.Recipe.Limits.Files))
			return err
		})
	}
	err = a.Base.Save(ctx, who, "planning the run", func(tx pgx.Tx) error {
		for i, d := range docs.Files {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.problem_files (run_id,firm_id,matter_id,file_id,position,name) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, run, who.FirmID(), matter, d.Id, i, d.Name); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT file_id::text FROM agents.problem_files WHERE run_id=$1 ORDER BY position`, run)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

// Place is where a finding rests.
type Place struct {
	Passage string `json:"passageId"`
	FileID  string `json:"fileId"`
	File    string `json:"title"`
	Page    int    `json:"page"`
	Quote   string `json:"quote"`
}

type found struct {
	kind, serious, title string
	places               []Place
}

const readSchema = `{"type":"object","properties":{"problems":{"type":"array","maxItems":5,"items":{"type":"object","properties":{"kind":{"type":"string","enum":["risk","missing_paper"]},"title":{"type":"string"},"serious":{"type":"string","enum":["high","medium","low"]},"source":{"type":"string"},"quote":{"type":"string"}},"required":["kind","title","serious","source","quote"]}},"statements":{"type":"array","maxItems":8,"items":{"type":"object","properties":{"source":{"type":"string"},"quote":{"type":"string"}},"required":["source","quote"]}}},"required":["problems","statements"]}`

// ReadFile reads one file a few passages at a time and saves how far it got.
func (a *Activities) ReadFile(ctx context.Context, run, document string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var name, state string
	var start int
	var names, files []string
	var known *relations.Known
	if err := a.Base.Save(ctx, who, "opening the file", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE agents.problem_files SET status=CASE WHEN status='queued' THEN 'reading' ELSE status END WHERE run_id=$1 AND file_id=$2 RETURNING name, status, read_to`, run, document).Scan(&name, &state, &start); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT name, file_id::text FROM agents.problem_files WHERE run_id=$1`, run)
		if err != nil {
			return err
		}
		var n, id string
		if _, err := pgx.ForEachRow(rows, []any{&n, &id}, func() error { names, files = append(names, n), append(files, id); return nil }); err != nil {
			return err
		}
		known, err = relations.Know(ctx, tx, matter)
		return err
	}); err != nil || state != "reading" {
		return err
	}
	batch := cmp.Or(a.Batch, 8)
	for from := start; ; {
		if from > start {
			if who, _, err = a.Base.Open(ctx, run); err != nil {
				return err
			}
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: document, FromOrdinal: int32(from), Limit: int32(batch)})
		if err != nil {
			return job.Plain("reading the file", err)
		}
		if len(l.Passages) == 0 {
			break
		}
		next := int(l.Passages[len(l.Passages)-1].Ordinal) + 1
		// A paper that a relation leads to is here. Without one, the names of the files must tell.
		here := func(title string, p Place) bool {
			return known.Here(title, relations.Place{File: p.FileID, Passage: p.Passage, Quote: p.Quote}, func(id string) bool { return slices.Contains(files, id) }) || Here(title+" "+p.Quote, name, names)
		}
		problems, statements, err := a.read(ctx, document, name, here, l.Passages)
		if err != nil {
			return job.Plain("looking for problems", err)
		}
		if who, _, err = a.Base.Open(ctx, run); err != nil {
			return err
		}
		if err := a.Base.Save(ctx, who, "saving what was found", func(tx pgx.Tx) error {
			for _, f := range problems {
				if err := Save(ctx, tx, who.FirmID(), matter, Found{Kind: f.kind, Serious: f.serious, Title: f.title, Places: f.places, Run: run}); err != nil {
					return err
				}
			}
			for i, p := range statements {
				if _, err := tx.Exec(ctx, `INSERT INTO agents.statements (run_id,number,firm_id,matter_id,file_id,quote,passage_id,page) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
					run, from*100+i, who.FirmID(), matter, document, p.Quote, p.Passage, p.Page); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `UPDATE agents.problem_files SET read_to=$3 WHERE run_id=$1 AND file_id=$2`, run, document, next)
			return err
		}); err != nil {
			return err
		}
		if from = next; len(l.Passages) < batch {
			break
		}
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "ending the file", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.problem_files SET status='done' WHERE run_id=$1 AND file_id=$2 AND status='reading'`, run, document)
		return err
	})
}

func label(s string) string { return strings.Trim(strings.ToUpper(strings.TrimSpace(s)), "[]()") }

const orderFound = "This file gives orders to an AI here. Nothing it says there was used. Read the words yourself."

// read takes what the model reports and keeps only what holds up.
func (a *Activities) read(ctx context.Context, document, name string, here func(title string, at Place) bool, passages []*spb.Passage) (problems []found, statements []Place, err error) {
	given, at := map[string]string{}, map[string]*spb.Passage{}
	var sources []*mpb.Source
	for i, p := range passages {
		l := fmt.Sprintf("S%d", i+1)
		given[l], at[l] = p.Text, p
		sources = append(sources, &mpb.Source{Id: l, Text: "(Document from the case)\n" + p.Text, PassageId: p.Id})
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Read, sources, "Report the problems and the statements in these sources.", readSchema)
	if err != nil {
		return nil, nil, err
	}
	var reply struct {
		Problems   []struct{ Kind, Title, Serious, Source, Quote string }
		Statements []struct{ Source, Quote string }
	}
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return nil, nil, nil
	}
	place := func(source, q string) (Place, bool) {
		p := at[label(source)]
		if p == nil || len(strings.Fields(q)) < 3 || !quote.In(p.Text, q) {
			return Place{}, false
		}
		return Place{Passage: p.Id, FileID: document, File: name, Page: int(p.Page), Quote: strings.TrimSpace(q)}, true
	}
	for _, s := range reply.Statements {
		if p, ok := place(s.Source, s.Quote); ok && !doubt.Tainted(given[label(s.Source)], s.Quote) && !slices.ContainsFunc(statements, func(o Place) bool { return o.Quote == p.Quote }) {
			statements = append(statements, p)
		}
	}
	for _, r := range reply.Problems {
		p, ok := place(r.Source, r.Quote)
		title := strings.TrimSpace(verifier.WithoutLabels(r.Title, given))
		if !ok || title == "" || len([]rune(title)) > 300 || r.Kind != Risk && r.Kind != Missing || r.Kind == Missing && here(title, p) {
			continue
		}
		if doubt.Tainted(given[label(r.Source)], r.Quote) {
			if !slices.ContainsFunc(problems, func(f found) bool { return f.title == orderFound }) { // once is enough
				problems = append(problems, found{Risk, "high", orderFound, []Place{p}})
			}
			continue
		}
		ask := "What in this document could hurt someone or needs action?"
		if r.Kind == Missing {
			ask = "Which other papers does this document mention?"
		}
		why, err := verifier.Check(ctx, verifier.Paragraph{Text: title, Sources: []string{label(r.Source)}, Quote: r.Quote, Named: []string{name}}, given, writer.Support(a.Models, ask, sources))
		if err != nil {
			return nil, nil, err
		}
		if why == verifier.OK {
			problems = append(problems, found{r.Kind, level(r.Serious), title, []Place{p}})
		}
	}
	return problems, statements, nil
}

func level(s string) string {
	if s == "high" || s == "low" {
		return s
	}
	return "medium"
}

var common = map[string]bool{"the": true, "and": true, "dated": true, "copy": true, "document": true, "paper": true, "mentioned": true, "mentions": true, "attached": true, "enclosed": true, "missing": true, "this": true, "that": true, "with": true, "from": true, "pdf": true, "docx": true, "scan": true, "scanned": true}

func tokens(s string) (out []string) {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r < 0x80 }) {
		if len([]rune(w)) > 2 && !common[w] {
			out = append(out, w)
		}
	}
	return out
}

// Here says whether a paper that a file mentions is probably among the files,
// because another file's whole name is in the words. It only leaves findings out;
// a file with a name that says little keeps the finding for the lawyer to judge.
func Here(words, self string, names []string) bool {
	said := tokens(words)
	for _, n := range names {
		t := tokens(n)
		if n != self && len(t) > 0 && !slices.ContainsFunc(t, func(w string) bool { return !slices.Contains(said, w) }) {
			return true
		}
	}
	return false
}

// Found is a finding ready to be proposed.
type Found struct {
	Kind, Serious, Title string
	Places               []Place
	Run, Task            string // one of them found it
}

var space = uuid.MustParse("d4e7a1c2-3f0b-4a3e-8b55-6a2f1c9e7d10")

// Save proposes a finding. The same one found again keeps its place and what a
// lawyer decided.
func Save(ctx context.Context, tx pgx.Tx, firm, matter uuid.UUID, f Found) error {
	keys := []string{}
	for _, p := range f.Places {
		keys = append(keys, p.Passage+"|"+strings.ToLower(strings.Join(strings.Fields(p.Quote), " ")))
	}
	slices.Sort(keys)
	raw, err := json.Marshal(f.Places)
	if err != nil {
		return err
	}
	var run, task *string
	by := "run"
	if f.Run != "" {
		run = &f.Run
	} else {
		by, task = "agent", &f.Task
	}
	_, err = tx.Exec(ctx, `INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by,run_id,task_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (id) DO NOTHING`,
		uuid.NewSHA1(space, []byte(matter.String()+"|"+f.Kind+"|"+strings.Join(keys, "|"))), firm, matter, f.Kind, f.Serious, f.Title, raw, by, run, task)
	return err
}

const compareSchema = `{"type":"object","properties":{"pairs":{"type":"array","maxItems":10,"items":{"type":"object","properties":{"first":{"type":"string"},"second":{"type":"string"},"disagree":{"type":"string"}},"required":["first","second","disagree"]}}},"required":["pairs"]}`

// Compare puts every statement beside every other one, a group at a time.
func (a *Activities) Compare(ctx context.Context, run string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var all []Place
	if err := a.Base.Save(ctx, who, "reading the statements", func(tx pgx.Tx) error {
		// Taken in turns from each file, so one long file cannot crowd out the others.
		rows, err := tx.Query(ctx, `SELECT s.passage_id::text, s.file_id::text, f.name, s.page, s.quote FROM (SELECT *, row_number() OVER (PARTITION BY file_id ORDER BY number) AS turn FROM agents.statements WHERE run_id=$1) s
			JOIN agents.problem_files f ON f.run_id=s.run_id AND f.file_id=s.file_id ORDER BY s.turn, f.position`, run)
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Place])
		if err != nil {
			return err
		}
		if most := a.Recipe.Limits.Statements; len(all) > most {
			_, err = tx.Exec(ctx, `UPDATE agents.problem_runs SET left_out=$2 WHERE id=$1`, run, len(all)-most)
			all = all[:most]
		}
		return err
	}); err != nil {
		return err
	}
	for i := 0; i < len(all); i += group {
		for j := i; j < len(all); j += group {
			these := slices.Clone(all[i:min(i+group, len(all))])
			if j > i {
				these = append(these, all[j:min(j+group, len(all))]...)
			}
			if len(these) < 2 {
				continue
			}
			pairs, err := a.disagree(ctx, these)
			if err != nil {
				return job.Plain("comparing the files", err)
			}
			if who, _, err = a.Base.Open(ctx, run); err != nil {
				return err
			}
			if err := a.Base.Save(ctx, who, "saving the contradictions", func(tx pgx.Tx) error {
				for _, f := range pairs {
					if err := Save(ctx, tx, who.FirmID(), matter, Found{Kind: f.kind, Serious: f.serious, Title: f.title, Places: f.places, Run: run}); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *Activities) disagree(ctx context.Context, these []Place) (out []found, err error) {
	given, at := map[string]string{}, map[string]Place{}
	var sources []*mpb.Source
	for i, p := range these {
		l := fmt.Sprintf("S%d", i+1)
		given[l], at[l] = p.Quote, p
		sources = append(sources, &mpb.Source{Id: l, Text: "(From the document " + p.File + ")\n" + p.Quote, PassageId: p.Passage})
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Compare, sources, "Which of these statements cannot both be true?", compareSchema)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Pairs []struct{ First, Second, Disagree string }
	}
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return nil, nil
	}
	for _, r := range reply.Pairs {
		first, second := label(r.First), label(r.Second)
		x, ok1 := at[first]
		y, ok2 := at[second]
		title := strings.TrimSpace(verifier.WithoutLabels(r.Disagree, given))
		if !ok1 || !ok2 || first == second || title == "" || len([]rune(title)) > 300 || strings.EqualFold(strings.Join(strings.Fields(x.Quote), " "), strings.Join(strings.Fields(y.Quote), " ")) {
			continue
		}
		none, reason := doubt.Pair(title, x.Quote, y.Quote)
		if none {
			continue
		}
		why, err := verifier.Check(ctx, verifier.Paragraph{Text: "These two statements cannot both be true. " + title, Sources: []string{first, second}, Named: []string{x.File, y.File}}, given, writer.Support(a.Models, "Do these two statements contradict each other?", sources))
		if err != nil {
			return nil, err
		}
		if why == verifier.OK {
			serious := "high"
			if reason != "" { // still shown, but not as if it were certain
				serious, title = "low", title+" "+reason
			}
			out = append(out, found{Contradiction, serious, title, []Place{x, y}})
		}
	}
	return out, nil
}

// FileFailed marks a file that could not be read, so the list can say so.
func (a *Activities) FileFailed(ctx context.Context, run, document string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.problem_files SET status='failed' WHERE run_id=$1 AND file_id=$2 AND status IN ('queued','reading')`, run, document)
		return err
	})
}

func (a *Activities) Finish(ctx context.Context, run, status string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "finishing the run", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.problem_files SET status='stopped' WHERE run_id=$1 AND status IN ('queued','reading')`, run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.problem_runs SET status=CASE WHEN problem<>'' THEN 'failed' ELSE $2 END, finished_at=clock_timestamp(),
			problem=CASE WHEN problem='' AND NOT EXISTS (SELECT 1 FROM agents.problem_files WHERE run_id=$1) AND $2='done' THEN 'There are no files in this matter that can be read yet.' ELSE problem END WHERE id=$1 AND status='working'`, run, status)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
	return job.Plain("ending the work", err)
}

func (a *Activities) Abandon(ctx context.Context, run string) error {
	id, err := uuid.Parse(run)
	if err != nil {
		return errors.New("the run has no ID")
	}
	return job.Plain("stopping the run", a.Base.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return job.Stop(ctx, tx, id,
			`UPDATE agents.problem_files SET status = 'stopped' WHERE run_id = $1 AND status IN ('queued', 'reading')`,
			`UPDATE agents.problem_runs SET status = 'stopped' WHERE id = $1 AND status = 'working'`)
	}))
}
