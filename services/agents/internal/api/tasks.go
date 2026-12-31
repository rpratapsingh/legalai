package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/later"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/tasks"
)

const (
	assistant = "assistant"
	documents = "documents" // writes nothing itself, but proposes drafts and contract reviews
	poll      = 300 * time.Millisecond
	heartbeat = 15 * time.Second
	// A stream ends after this and the browser reconnects through the gateway,
	// so a session that was cut off cannot keep watching.
	longest = 2 * time.Minute
)

func text(s string, most int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > most || !utf8.ValidString(s) {
		return "", errInvalid
	}
	return s, nil
}

const paper = `(?:notice|letter|agreement|contract|lease|deed|petition|affidavit|application|repl(?:y|ies)|memo(?:randum)?|undertaking|document)s?`

var (
	toWrite = regexp.MustCompile(`(?i)(?:^|[.;:,!?\n]\s*|\b(?:please|to|you|and|then|also|now|must|should|let us|let's)\s+)(?:draft|write|prepare|compose|draw up)\b[^.?!\n]{0,80}\b` + paper + `\b`)
	// Asked for as a Word file, or without a template, it is written at once.
	asFile  = regexp.MustCompile(`(?i)\b(?:as|in|into) (?:an? )?(?:word|docx)\b|\bwithout (?:an? |any )?templates?\b`)
	toCheck = regexp.MustCompile(`(?i)\bplaybook\b|\b(?:review|check|mark up|redline|vet)\b[^.?!\n]{0,60}\b(?:contract|agreement|lease|deed)\b`)
)

// recipeFor picks the recipe from the words of the request. Our code does it, so
// an ordinary question is never slowed or confused by tools it does not need.
func recipeFor(asked string) string {
	if toWrite.MatchString(asked) && !toCheck.MatchString(asked) && asFile.MatchString(asked) {
		return tasks.Document
	}
	if toWrite.MatchString(asked) || toCheck.MatchString(asked) {
		return documents
	}
	return assistant
}

// ranSkill is how a task keeps the saved instruction it runs. Only its name is shown:
// its words stay with its owner, because everyone on the matter can read the thread.
type ranSkill struct {
	ID uuid.UUID `json:"id"`
	writer.Skill
}

func (s *server) StartTask(ctx context.Context, req StartTaskRequestObject) (StartTaskResponseObject, error) {
	asked, err := text(req.Body.Text, 4000)
	name := recipeFor(asked)
	if req.Body.Kind != nil {
		switch *req.Body.Kind {
		case Answer:
		case Counterview:
			name = tasks.Counterview
		case Document:
			name = tasks.Document
		default:
			return nil, errInvalid
		}
	}
	recipe, ok := s.Agents[name]
	if err != nil || !ok || req.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who, id := authz.From(ctx), req.Body.Id
	length := LengthMedium
	if req.Body.Length != nil {
		length = *req.Body.Length
	}
	if length != LengthShort && length != LengthMedium && length != LengthLong {
		return nil, errInvalid
	}
	var skill *ranSkill
	if req.Body.SkillId != nil {
		k, err := s.Preferences.ReadSkill(authz.Pass(ctx, who), &corepb.ReadSkillRequest{Id: req.Body.SkillId.String()})
		if err != nil {
			// Sent again after the skill was deleted, a task that was saved still counts.
			if lost := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT skill FROM agents.tasks WHERE id = $1 AND matter_id = $2 AND started_by = $3`, id, req.MatterId, who.PersonID()).Scan(&skill)
			}); lost != nil || skill == nil {
				return nil, err
			}
		} else {
			skill = &ranSkill{*req.Body.SkillId, writer.Skill{Name: k.Name, Text: k.Text, Format: k.Format}}
		}
	}
	planFirst := req.Body.PlanFirst != nil && *req.Body.PlanFirst
	files, read, err := s.chosen(ctx, req)
	if err != nil {
		return nil, err
	}
	// A new thread takes the task's own ID, so asking twice cannot make two.
	thread := id
	if req.Body.ThreadId != nil {
		thread = *req.Body.ThreadId
	}
	// Each step is safe to repeat, so a person who tries again completes the start.
	if _, err := s.Threads.OpenThread(authz.Pass(ctx, who), &rpb.OpenThreadRequest{ThreadId: thread.String(), MatterId: req.MatterId.String(), Title: asked}); err != nil {
		return nil, err
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: id.String(), MatterId: req.MatterId.String(), Kind: "task"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version,file_ids,read_threads,length,plan_first,skill) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT (id) DO NOTHING`,
			id, who.FirmID(), req.MatterId, thread, who.PersonID(), asked, req.Body.Confirmed != nil && *req.Body.Confirmed, recipe.Name, recipe.Version, files, read, length, planFirst, skill)
		return err
	}); err != nil {
		return nil, err
	}
	if err := s.Jobs.StartTask(ctx, id, recipe.Limits.Parallel, planFirst); err != nil {
		return nil, err
	}
	return StartTask202JSONResponse{TaskId: id, ThreadId: thread}, nil
}

// chosen checks the files and threads the lawyer picked. One that is not in this
// matter is not found, before any work starts.
func (s *server) chosen(ctx context.Context, r StartTaskRequestObject) (files, threads []uuid.UUID, err error) {
	files, threads = []uuid.UUID{}, []uuid.UUID{}
	if r.Body.FileIds != nil && len(*r.Body.FileIds) > 1000 || r.Body.ReadThreads != nil && len(*r.Body.ReadThreads) > 3 {
		return nil, nil, errInvalid
	}
	if _, err := s.files(ctx, r.MatterId, r.Body.FileIds, false); err != nil {
		return nil, nil, err
	}
	if r.Body.FileIds != nil {
		files = append(files, *r.Body.FileIds...)
	}
	if r.Body.ReadThreads == nil {
		return files, threads, nil
	}
	for _, id := range *r.Body.ReadThreads {
		if slices.Contains(threads, id) {
			continue
		}
		if _, err := s.Threads.ReadThread(authz.Pass(ctx, authz.From(ctx)), &rpb.ReadThreadRequest{ThreadId: id.String(), MatterId: r.MatterId.String(), Limit: 1}); err != nil {
			return nil, nil, err
		}
		threads = append(threads, id)
	}
	return files, threads, nil
}

// A start that never reached Temporal must not look busy for ever.
const taskState = `CASE WHEN late THEN 'failed' ELSE status END, CASE WHEN late THEN 'This did not start. Ask again.' ELSE problem END, removed,
	extract(epoch FROM coalesce(waiting_since, finished_at, clock_timestamp())-created_at-waited)::int
	FROM (SELECT *, status='working' AND turns=0 AND events=0 AND created_at < now()-interval '30 minutes' AS late FROM agents.tasks) t `

// ending is the TaskEnding of the contract, sent only over the stream.
type ending struct {
	Status  string `json:"status"`
	Problem string `json:"problem"`
	Removed int    `json:"removed"`
	Seconds int    `json:"seconds"`
}

type seen struct {
	number int
	kind   string
	data   []byte
}

func (s *server) events(ctx context.Context, tx pgx.Tx, task uuid.UUID, after int) ([]seen, error) {
	rows, err := tx.Query(ctx, `SELECT number, kind, data FROM agents.events WHERE task_id=$1 AND number>$2 ORDER BY number LIMIT 1000`, task, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (e seen, err error) { return e, row.Scan(&e.number, &e.kind, &e.data) })
}

// ready turns saved events into what is sent, with today's later treatment.
func (s *server) ready(ctx context.Context, all []seen) ([]TaskEvent, error) {
	out := make([]TaskEvent, len(all))
	var law []string
	for i, e := range all {
		if err := json.Unmarshal(e.data, &out[i]); err != nil {
			return nil, err
		}
		out[i].Number, out[i].Kind = e.number, TaskEventKind(e.kind)
		for _, of := range out[i].sources() {
			law = append(law, lawOf(of)...)
		}
	}
	marks := later.Marks(ctx, s.Law, law)
	for i := range out {
		for _, of := range out[i].sources() {
			mark(of, marks)
		}
	}
	return out, nil
}

// sources are those of the event itself and of our reply to a counterpoint.
func (e TaskEvent) sources() (out [][]TaskSource) {
	if e.Sources != nil {
		out = append(out, *e.Sources)
	}
	if e.Counterpoint != nil && e.Counterpoint.Reply != nil {
		out = append(out, e.Counterpoint.Reply.Sources)
	}
	return out
}

func lawOf(all []TaskSource) (ids []string) {
	for _, x := range all {
		if x.Kind == "law" && !slices.Contains(ids, x.PassageId) {
			ids = append(ids, x.PassageId)
		}
	}
	return ids
}

func mark(all []TaskSource, marks map[string]later.Mark) {
	for i := range all {
		if all[i].Kind != "law" {
			continue
		}
		m := marks[all[i].PassageId]
		all[i].Later = &LaterMark{Checked: m.Checked}
		if m.Kind != "" {
			kind := LaterKind(m.Kind)
			all[i].Later.Kind, all[i].Later.Confirmed = &kind, &m.Confirmed
		}
	}
}

func (s *server) ListTasks(ctx context.Context, r ListTasksRequestObject) (ListTasksResponseObject, error) {
	out := TaskList{Tasks: []Task{}}
	var saved [][]seen
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, body, CASE recipe WHEN 'counterview' THEN 'counterview' WHEN 'written_document' THEN 'document' ELSE 'answer' END, plan_first, created_at, file_ids, read_threads, length, skill-'text'-'format', `+taskState+`WHERE t.matter_id=$1 AND t.thread_id=$2 ORDER BY created_at LIMIT 100`, r.MatterId, r.ThreadId)
		if err != nil {
			return err
		}
		if out.Tasks, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t Task, err error) {
			return t, row.Scan(&t.Id, &t.Text, &t.Kind, &t.PlanFirst, &t.CreatedAt, &t.FileIds, &t.ReadThreads, &t.Length, &t.Skill, &t.Status, &t.Problem, &t.Removed, &t.Seconds)
		}); err != nil {
			return err
		}
		for _, t := range out.Tasks {
			e, err := s.events(ctx, tx, t.Id, 0)
			if err != nil {
				return err
			}
			saved = append(saved, e)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for i := range out.Tasks {
		if out.Tasks[i].Events, err = s.ready(ctx, saved[i]); err != nil {
			return nil, err
		}
	}
	return ListTasks200JSONResponse(out), nil
}

// next reads what is new. Access is checked every time it is called.
func (s *server) next(ctx context.Context, task uuid.UUID, after int) (all []seen, end ending, err error) {
	err = s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		// Status first: an event saved between the two reads is then still found.
		if err := tx.QueryRow(ctx, `SELECT `+taskState+`WHERE t.id=$1`, task).Scan(&end.Status, &end.Problem, &end.Removed, &end.Seconds); err != nil {
			return err
		}
		all, err = s.events(ctx, tx, task, after)
		return err
	})
	return all, end, err
}

func (s *server) stream(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "taskId"))
	if err != nil {
		problem(w, 400, "the request is not valid")
		return
	}
	last, _ := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	if from, err := strconv.Atoi(r.URL.Query().Get("after")); err == nil { // a page that already shows some
		last = max(last, from)
	}
	last = max(last, 0)
	out := http.NewResponseController(w)
	_ = out.SetWriteDeadline(time.Now().Add(longest + time.Minute))
	started, deadline, beat := false, time.After(longest), time.Now()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		all, end, err := s.next(r.Context(), id, last)
		var shown []TaskEvent
		if err == nil {
			shown, err = s.ready(r.Context(), all)
		}
		if err != nil {
			if !started {
				fail(w, r, err)
			}
			return // access was lost or the person left
		}
		if !started {
			started = true
			h := w.Header()
			h.Set("Content-Type", "text/event-stream")
			h.Set("Cache-Control", "no-store")
			h.Set("X-Accel-Buffering", "no")
			w.WriteHeader(http.StatusOK)
			fmt.Fprint(w, ": connected\n\n")
		}
		for _, e := range shown {
			b, _ := json.Marshal(e)
			fmt.Fprintf(w, "id: %d\nevent: change\ndata: %s\n\n", e.Number, b)
			last, beat = e.Number, time.Now()
		}
		over := end.Status != "working" && end.Status != "waiting"
		if over {
			b, _ := json.Marshal(end)
			fmt.Fprintf(w, "event: end\ndata: %s\n\n", b)
		} else if time.Since(beat) > heartbeat {
			fmt.Fprint(w, ": still working\n\n")
			beat = time.Now()
		}
		if err := out.Flush(); err != nil || over {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-deadline:
			return
		case <-tick.C:
		}
	}
}

func (s *server) StopTask(ctx context.Context, r StopTaskRequestObject) (StopTaskResponseObject, error) {
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM agents.tasks WHERE id=$1 AND status IN ('working','waiting') AND core.can_edit(matter_id)`, r.TaskId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return StopTask202Response{}, s.Jobs.Tell(ctx, r.TaskId, tasks.Stop)
}

func (s *server) AddMessage(ctx context.Context, r AddMessageRequestObject) (AddMessageResponseObject, error) {
	said, err := text(r.Body.Text, 2000)
	if err != nil || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return AddMessage202Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT matter_id FROM agents.tasks WHERE id=$1 AND status='working' AND core.can_edit(matter_id) FOR UPDATE`, r.TaskId).Scan(&matter); err != nil {
			return err
		}
		_, err := tasks.Show(ctx, tx, who.FirmID(), matter, r.TaskId.String(), "message:"+r.Body.Id.String(), "message", map[string]any{"text": said})
		return err
	})
}

func (s *server) ReplyToTask(ctx context.Context, r ReplyToTaskRequestObject) (ReplyToTaskResponseObject, error) {
	said, err := text(r.Body.Text, 2000)
	if err != nil {
		return nil, err
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		// The step takes one reply only, so two people cannot both answer.
		if err := tx.QueryRow(ctx, `UPDATE agents.steps SET status='done', result=$3 WHERE id=$1 AND task_id=$2 AND status='waiting' AND tool='ask_lawyer' RETURNING matter_id`, r.Body.QuestionId, r.TaskId, "The lawyer answered: "+said).Scan(&matter); err != nil {
			return err
		}
		if err := tasks.Resume(ctx, tx, r.TaskId); err != nil {
			return err
		}
		_, err := tasks.Show(ctx, tx, who.FirmID(), matter, r.TaskId.String(), "reply:"+r.Body.QuestionId.String(), "reply", map[string]any{"text": said})
		return err
	}); err != nil {
		return nil, err
	}
	return ReplyToTask202Response{}, s.Jobs.Tell(ctx, r.TaskId, tasks.Replied)
}

// chosenSearches are those the lawyer ticked, with the words as they stand. One that is
// left out is not sent.
func chosenSearches(how string, all *[]ChosenSearch) ([]tasks.SentSearch, error) {
	if all == nil || len(*all) == 0 {
		return nil, nil
	}
	if how != tasks.Approve {
		return nil, errInvalid
	}
	out := []tasks.SentSearch{}
	for _, one := range *all {
		words := strings.Join(strings.Fields(one.Words), " ")
		if words == "" || len(strings.Fields(words)) > tasks.MostWords || utf8.RuneCountInString(words) > tasks.MostSearch || slices.ContainsFunc(out, func(s tasks.SentSearch) bool { return s.ID == one.Id }) {
			return nil, errInvalid
		}
		out = append(out, tasks.SentSearch{ID: one.Id, Words: words})
	}
	return out, nil
}

func (s *server) DecidePlan(ctx context.Context, req DecidePlanRequestObject) (DecidePlanResponseObject, error) {
	how, said := string(req.Body.How), ""
	if how != tasks.Approve && how != tasks.Change && how != tasks.Reject {
		return nil, errInvalid
	}
	if how == tasks.Change {
		if req.Body.Text == nil {
			return nil, errInvalid
		}
		var err error
		if said, err = text(*req.Body.Text, 1000); err != nil {
			return nil, err
		}
	}
	send, err := chosenSearches(how, req.Body.Searches)
	if err != nil {
		return nil, err
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		var raw []byte
		// Locked, and decided once only, so two people cannot both decide. A plan of
		// work that was stopped is over.
		if err := tx.QueryRow(ctx, `SELECT s.matter_id, e.data FROM agents.steps s JOIN agents.events e ON e.task_id=s.task_id AND e.key='proposed_plan:'||s.id::text
			JOIN agents.tasks t ON t.id=s.task_id AND t.status='waiting'
			WHERE s.id=$1 AND s.task_id=$2 AND s.status='waiting' AND s.tool='propose_plan' AND core.can_edit(s.matter_id) FOR UPDATE OF s`, req.Body.PlanId, req.TaskId).Scan(&matter, &raw); err != nil {
			return err
		}
		var shown struct {
			ProposedPlan tasks.Plan `json:"proposedPlan"`
		}
		if err := json.Unmarshal(raw, &shown); err != nil {
			return err
		}
		if how == tasks.Approve && !shown.ProposedPlan.Passes() || how == tasks.Change && !shown.ProposedPlan.CanChange {
			return errInvalid
		}
		for _, one := range send {
			if !slices.ContainsFunc(shown.ProposedPlan.Searches, func(p tasks.PlannedSearch) bool { return p.ID == one.ID }) {
				return errInvalid
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE agents.steps SET status='done', result=$2 WHERE id=$1`, req.Body.PlanId, how); err != nil {
			return err
		}
		if err := tasks.Resume(ctx, tx, req.TaskId); err != nil {
			return err
		}
		decision := map[string]any{"how": how}
		if said != "" {
			decision["text"] = said
		}
		if len(send) > 0 {
			decision["searches"] = send
		}
		_, err := tasks.Show(ctx, tx, who.FirmID(), matter, req.TaskId.String(), "plan_decision:"+req.Body.PlanId.String(), "plan_decision", map[string]any{"planDecision": decision})
		if err != nil {
			return err
		}
		// Told before this is saved: when the job cannot be told, nothing was decided
		// and the lawyer can try again. The job looks until it finds the decision.
		return s.Jobs.Tell(ctx, req.TaskId, tasks.Replied)
	}); err != nil {
		return nil, err
	}
	return DecidePlan202Response{}, nil
}

func (s *server) GetStep(ctx context.Context, r GetStepRequestObject) (GetStepResponseObject, error) {
	out := StepDetail{Id: r.StepId.String(), Sources: []TaskSource{}}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT result FROM agents.steps WHERE id=$1`, r.StepId).Scan(&out.Text); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT p.kind, p.passage_id::text, p.title, p.citations, p.decided, p.paragraph, p.page FROM agents.steps s CROSS JOIN unnest(s.labels) WITH ORDINALITY w(label,n)
			JOIN agents.task_passages p ON p.task_id=s.task_id AND p.label=w.label WHERE s.id=$1 ORDER BY w.n`, r.StepId)
		if err != nil {
			return err
		}
		out.Sources, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x TaskSource, err error) {
			return x, row.Scan(&x.Kind, &x.PassageId, &x.Title, &x.Citations, &x.Decided, &x.Paragraph, &x.Page)
		})
		return err
	}); err != nil {
		return nil, err
	}
	mark(out.Sources, later.Marks(ctx, s.Law, lawOf(out.Sources)))
	return GetStep200JSONResponse(out), nil
}

func waitingTasks(ctx context.Context, tx pgx.Tx) ([]WaitingTask, error) {
	rows, err := tx.Query(ctx, `SELECT t.id, t.matter_id, t.thread_id, (SELECT coalesce(e.data->'question'->>'text', 'A plan waits for you: ' || left(t.body, 200)) FROM agents.events e WHERE e.task_id=t.id AND e.kind IN ('question','proposed_plan') ORDER BY e.number DESC LIMIT 1)
		FROM agents.tasks t WHERE t.status='waiting' AND core.can_edit(t.matter_id) ORDER BY t.created_at LIMIT 50`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t WaitingTask, err error) {
		return t, row.Scan(&t.Id, &t.MatterId, &t.ThreadId, &t.Question)
	})
}
