// Package brief goes over a whole matter by itself once its files are read: it
// finds how the files belong together, runs the chronology and the problem finder
// as a lawyer would, and then writes a case summary in which every sentence quotes
// the files. Core starts it, as the person whose file was read last, when the firm
// lets legalAI work by itself; a lawyer can also ask for it. Each round waits until
// no file has been read for a while and none is still being read, so a folder of
// files starts it once.
package brief

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/problems"
	"legalai.local/legalai/services/agents/internal/relations"
	"legalai.local/legalai/services/agents/internal/runs"
)

const (
	WorkflowName = "BriefMatter" // core starts it by this name
	Prefix       = "Brief"
	Files        = "files" // from core: a file was read. It carries the work to do it as
	Now          = "now"   // from a lawyer who asked for it. It carries their work

	waitLongest = 2 * time.Hour // for files still being read
)

func steps(ctx workflow.Context, limit time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: min(limit, temporalx.DeadAfter),
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{job.NoAccess}}})
}

// Began is what core says before a round.
type Began struct {
	May, Begun bool
	Reading    int
}

// Round names the runs one round started.
type Round struct {
	Chronology, Problems string
	Parallel             int
	Relations            string
	RelationsParallel    int
}

// BriefMatter runs as "brief-<matter>". quiet is how many seconds must pass with
// no file read before a round begins. It ends when no work waits.
func BriefMatter(ctx workflow.Context, matter string, quiet int) error {
	files, now := workflow.GetSignalChannel(ctx, Files), workflow.GetSignalChannel(ctx, Now)
	var work string
	asked := false
	take := func() bool { // what came meanwhile, without waiting
		got := false
		for {
			var w string
			switch {
			case now.ReceiveAsync(&w):
				work, asked = w, true
			case files.ReceiveAsync(&w):
				if !asked {
					work = w
				}
			default:
				return got
			}
			got = true
		}
	}
	wait := max(time.Duration(quiet)*time.Second, time.Second)
	for take() || work != "" {
		for !asked { // until no file has been read for the quiet time
			timer, stop := workflow.WithCancel(ctx)
			fired := false
			s := workflow.NewSelector(ctx)
			s.AddFuture(workflow.NewTimer(timer, wait), func(workflow.Future) { fired = true })
			s.AddReceive(files, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &work) })
			s.AddReceive(now, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, &work); asked = true })
			s.Select(ctx)
			stop()
			if fired {
				break
			}
		}
		round(ctx, work, asked, wait)
		work, asked = "", false
	}
	return nil
}

// round goes over the matter once with the work it was given. Nothing in it stops
// the next round: a run that fails leaves the dashboard as it was.
func round(ctx workflow.Context, work string, asked bool, wait time.Duration) {
	var began Began
	for waited := time.Duration(0); ; waited += wait {
		if err := workflow.ExecuteActivity(steps(ctx, time.Minute, 10), Prefix+"Begin", work, asked).Get(ctx, &began); err != nil {
			began = Began{}
			break
		}
		if !began.May || began.Begun || waited >= waitLongest {
			break
		}
		_ = workflow.Sleep(ctx, max(wait, 30*time.Second))
	}
	if began.Begun {
		var r Round
		if err := workflow.ExecuteActivity(steps(ctx, time.Minute, 10), Prefix+"Start", work, asked).Get(ctx, &r); err == nil {
			child := func(id, name string, args ...any) workflow.Future {
				return workflow.ExecuteChildWorkflow(workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
					WorkflowID: id, TaskQueue: runs.Queue, WorkflowExecutionTimeout: problems.Longest,
					ParentClosePolicy: enums.PARENT_CLOSE_POLICY_ABANDON, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
				}), name, args...)
			}
			// First, so that what follows can know how the files belong together. Rounds
			// that began before this existed go on without it.
			if r.Relations != "" && workflow.GetVersion(ctx, "relations first", workflow.DefaultVersion, 1) == 1 {
				_ = child("relations-"+r.Relations, relations.WorkflowName, r.Relations, r.RelationsParallel).Get(ctx, nil)
			}
			dates := child("run-"+r.Chronology, runs.WorkflowName, r.Chronology)
			found := child("problems-"+r.Problems, problems.WorkflowName, r.Problems, r.Parallel)
			_ = dates.Get(ctx, nil) // each run keeps its own state and problem
			_ = found.Get(ctx, nil)
			status := "done"
			if err := workflow.ExecuteActivity(steps(ctx, 2*time.Hour, 5), Prefix+"Summarize", work).Get(ctx, nil); err != nil {
				status = "failed"
			}
			_ = workflow.ExecuteActivity(steps(ctx, time.Minute, 10), Prefix+"Finish", work, status).Get(ctx, nil)
		}
	}
	_ = workflow.ExecuteActivity(steps(ctx, time.Minute, 10), Prefix+"End", work).Get(ctx, nil)
}

type Activities struct {
	Base       job.Base
	Matters    corepb.MatterServiceClient
	Files      spb.SearchServiceClient
	Models     mpb.ModelGatewayServiceClient
	Recipe     recipes.Brief
	Chronology recipes.Recipe
	Problems   recipes.Problems
	Relations  recipes.Relations
}

// Begin asks core whether the round may begin.
func (a *Activities) Begin(ctx context.Context, work string, asked bool) (Began, error) {
	if _, _, err := a.Base.Open(ctx, work); err != nil {
		return Began{}, err
	}
	b, err := a.Base.Work.BeginBrief(ctx, &corepb.BeginBriefRequest{WorkId: work, Asked: asked})
	if err != nil {
		return Began{}, job.Plain("asking core", err)
	}
	return Began{May: b.May, Begun: b.Begun, Reading: int(b.Reading)}, nil
}

// Start opens the runs of this round, each as its own piece of work. Doing it
// again gives the same runs.
func (a *Activities) Start(ctx context.Context, work string, asked bool) (Round, error) {
	who, matter, err := a.Base.Open(ctx, work)
	if err != nil {
		return Round{}, err
	}
	id := uuid.MustParse(work)
	r := Round{Chronology: uuid.NewSHA1(id, []byte("chronology")).String(), Problems: uuid.NewSHA1(id, []byte("problems")).String(), Parallel: a.Problems.Limits.Parallel,
		Relations: uuid.NewSHA1(id, []byte("relations")).String(), RelationsParallel: a.Relations.Limits.Parallel}
	for _, run := range []struct{ id, kind string }{{r.Relations, "relations"}, {r.Chronology, "dates"}, {r.Problems, "problems"}} { // always in this order
		if _, err := a.Matters.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: run.id, MatterId: matter.String(), Kind: run.kind}); err != nil {
			return Round{}, job.Plain("starting the runs", err)
		}
	}
	return r, a.Base.Save(ctx, who, "starting the round", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO agents.briefs (id,firm_id,matter_id,started_by,asked,chronology_run,problem_run,recipe_version) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
			id, who.FirmID(), matter, who.PersonID(), asked, r.Chronology, r.Problems, a.Recipe.Version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.chronology_runs (id,firm_id,matter_id,started_by,recipe,recipe_version,ask_first) VALUES ($1,$2,$3,$4,$5,$6,false) ON CONFLICT (id) DO NOTHING`,
			r.Chronology, who.FirmID(), matter, who.PersonID(), a.Chronology.Name, a.Chronology.Version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.relation_runs (id,firm_id,matter_id,started_by,recipe_version) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`,
			r.Relations, who.FirmID(), matter, who.PersonID(), a.Relations.Version); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO agents.problem_runs (id,firm_id,matter_id,started_by,recipe_version) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`,
			r.Problems, who.FirmID(), matter, who.PersonID(), a.Problems.Version)
		return err
	})
}

// Paragraph is one paragraph of the case summary, with what it quotes.
type Paragraph struct {
	Text    string   `json:"text"`
	Sources []Source `json:"sources"`
}

type Source struct {
	FileID    string `json:"fileId"`
	Title     string `json:"title"`
	PassageID string `json:"passageId"`
	Page      int    `json:"page"`
	Quote     string `json:"quote"`
}

// Summarize writes the case summary from the start of each file, newest first.
// When there are more files than it may read, chosen picks them.
// Every paragraph passes the same checks as an answer; one that fails is removed.
func (a *Activities) Summarize(ctx context.Context, work string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, work)
	if err != nil {
		return err
	}
	ready, err := a.Matters.ListReadyFiles(authz.Pass(ctx, who), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return job.Plain("listing the files", err)
	}
	docs := chosen(ready.Files, a.Recipe.Limits.Files)
	var sources []writer.Source
	fileOf := map[string]string{}
	for _, d := range docs {
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: d.Id, Limit: int32(a.Recipe.Limits.Passages)})
		if err != nil {
			return job.Plain("reading the files", err)
		}
		for _, p := range l.Passages {
			sources = append(sources, writer.Source{Kind: writer.File, ID: p.Id, Title: d.Name, Text: p.Text, Page: int(max(p.Page, 1))})
			fileOf[p.Id] = d.Id
		}
	}
	out := []Paragraph{}
	removed := 0
	if len(sources) > 0 {
		res, err := writer.Writer{Models: a.Models, Job: a.Recipe.Job}.Write(authz.Pass(ctx, who), a.Recipe.Request, sources, func(text string, used []writer.Source, _ string) error {
			if len(out) == a.Recipe.Limits.Paragraphs {
				return nil
			}
			p := Paragraph{Text: strings.TrimSpace(text)}
			for _, u := range used {
				p.Sources = append(p.Sources, Source{FileID: fileOf[u.ID], Title: u.Title, PassageID: u.ID, Page: u.Page, Quote: cut(u.Text, 300)})
			}
			out = append(out, p)
			return nil
		})
		if err != nil && len(out) == 0 {
			return job.Plain("writing the summary", err)
		}
		removed = res.Removed
	}
	raw, _ := json.Marshal(out)
	return a.Base.Save(ctx, who, "keeping the summary", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.briefs SET paragraphs=$2, removed=$3 WHERE id=$1`, work, raw, removed)
		return err
	})
}

// chosen picks the files to read, the newest paper first. When there are too many,
// each kind of paper has its turn, and within a kind the newest and the oldest
// take turns: forty late letters would hide the agreement they are about.
func chosen(files []*corepb.ReadyFile, most int) []*corepb.ReadyFile {
	docs := slices.Clone(files)
	slices.Reverse(docs) // by upload, for papers without a date
	slices.SortStableFunc(docs, func(a, b *corepb.ReadyFile) int {
		if a.Date == "" || b.Date == "" {
			return cmp.Compare(len(b.Date), len(a.Date))
		}
		return strings.Compare(b.Date, a.Date)
	})
	if len(docs) <= most {
		return docs
	}
	var kinds []string
	left := map[string][]*corepb.ReadyFile{}
	for _, d := range docs {
		if left[d.Type] == nil {
			kinds = append(kinds, d.Type)
		}
		left[d.Type] = append(left[d.Type], d)
	}
	picked := map[string]bool{}
	for turn := 0; len(picked) < most; turn++ {
		for _, k := range kinds {
			of := left[k]
			if len(of) == 0 || len(picked) == most {
				continue
			}
			if turn%2 == 0 {
				picked[of[0].Id], left[k] = true, of[1:]
			} else {
				picked[of[len(of)-1].Id], left[k] = true, of[:len(of)-1]
			}
		}
	}
	return slices.DeleteFunc(docs, func(d *corepb.ReadyFile) bool { return !picked[d.Id] })
}

// Finish marks the round done or failed.
func (a *Activities) Finish(ctx context.Context, work, status string) error {
	who, _, err := a.Base.Open(ctx, work)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "finishing the round", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.briefs SET status=$2, finished_at=now() WHERE id=$1 AND status='working'`, work, status)
		return err
	})
}

// End gives the work back, so the next file read waits for new work.
func (a *Activities) End(ctx context.Context, work string) error {
	_, err := a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: work})
	if err != nil && !errors.Is(err, context.Canceled) {
		return job.Plain("ending the work", err)
	}
	return nil
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
