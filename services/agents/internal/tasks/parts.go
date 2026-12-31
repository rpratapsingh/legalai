package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/job"
)

// A part reads one whole file for one question, a few passages at a time, and
// reports only points that passed the same checks as an answer.

var partSpace = uuid.MustParse("0f2d6c1e-8a55-4a0b-9d0c-5c2f7d6f3b10")

const (
	bulkJob    = "bulk_review"
	mostPoints = 40 // of one part, given to the main agent and the thread
)

// split makes one part for each file. Doing it again makes the same ones.
func (a *Activities) split(ctx context.Context, t task, step string, in input) ([]string, outcome, error) {
	question := strings.TrimSpace(in.Question)
	if question == "" || len([]rune(question)) > 1000 {
		return nil, outcome{}, wrong("Send one question of up to 1,000 characters.")
	}
	docs, err := a.ready(ctx, call{matter: t.matter, who: t.who, files: t.files})
	if err != nil {
		return nil, outcome{}, err
	}
	chosen := docs
	if len(in.Files) > 0 {
		chosen = nil
		for _, name := range in.Files {
			at := find(docs, name)
			if at == nil {
				return nil, outcome{}, wrong("There is no file called %q. Call list_files to see the names.", name)
			}
			chosen = append(chosen, at)
		}
	}
	switch {
	case len(chosen) == 0:
		return nil, outcome{text: "There are no files in this matter yet.", summary: "No files yet"}, nil
	case len(chosen) > t.recipe.Limits.Parts:
		return nil, outcome{}, wrong("That is %d files, and one review can read %d. Name the ones that matter.", len(chosen), t.recipe.Limits.Parts)
	}
	var ids []string
	err = a.save(ctx, t.who, "saving the parts", func(tx pgx.Tx) error {
		for i, d := range chosen {
			id := uuid.NewSHA1(partSpace, []byte(step+"|"+d.Id))
			if _, err := tx.Exec(ctx, `INSERT INTO agents.task_parts (id,firm_id,matter_id,task_id,step_id,position,file_id,title,covers) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`,
				id, t.who.FirmID(), t.matter, t.id, step, i, d.Id, d.Name, question); err != nil {
				return err
			}
			// The first version takes the part's own ID.
			if _, err := tx.Exec(ctx, `INSERT INTO agents.part_versions (id,firm_id,matter_id,part_id,kind) VALUES ($1,$2,$3,$1,'first') ON CONFLICT DO NOTHING`, id, t.who.FirmID(), t.matter); err != nil {
				return err
			}
			if err := t.show(ctx, tx, "part:"+id.String()+":queued", "part", partEvent(id.String(), d.Name, "queued", 0, 1)); err != nil {
				return err
			}
			ids = append(ids, id.String())
		}
		return nil
	})
	return ids, outcome{}, err
}

func find(docs []*corepb.ReadyFile, name string) *corepb.ReadyFile {
	for _, d := range docs {
		if strings.EqualFold(d.Name, strings.TrimSpace(name)) {
			return d
		}
	}
	return nil
}

func partEvent(id, title, state string, found, version int) map[string]any {
	return map[string]any{"part": map[string]any{"id": id, "title": title, "status": state, "found": found, "version": version}}
}

// reading is one version of a part and what it must do.
type reading struct {
	part, task, document, title, covers, kind, asked, status string
	lawyer                                                   string // all that the lawyer wrote for this work; covers is a model's
	from, number                                             int
}

// question is what the file is read for.
func (r reading) question() string {
	switch r.kind {
	case "question":
		return r.asked
	case "improve":
		return r.covers + "\nThe lawyer asks for this change:\n" + r.asked
	}
	return r.covers
}

// ReadPart reads one version to the end. Work is the task, or the version itself
// when a lawyer asked about the part later. After each few passages it saves how
// far it got, so a crash costs one batch.
func (a *Activities) ReadPart(ctx context.Context, work, version string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.open(ctx, work)
	if err != nil {
		return err
	}
	opened, err := a.reading(ctx, who, version)
	if err != nil || opened.status != "queued" && opened.status != "working" {
		return err
	}
	if opened.kind != "first" && opened.from == 0 {
		d := guard.Check(ctx, func(c context.Context, rules, u, s string) (string, error) {
			return writer.Ask(c, a.Models, "scope_check", rules, nil, u, s)
		}, opened.asked)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d == guard.Refused {
			return a.endPart(ctx, who, matter, opened, version, "refused")
		}
	}
	open := false // a stop that came in the meantime must not be undone
	if err := a.save(ctx, who, "starting the part", func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `UPDATE agents.part_versions SET status='working' WHERE id=$1 AND status IN ('queued','working')`, version)
		if open = err == nil && done.RowsAffected() > 0; !open || opened.kind != "first" {
			return err
		}
		_, err = Show(ctx, tx, who.FirmID(), matter, opened.task, "part:"+version+":working", "part", partEvent(opened.part, opened.title, "working", 0, 1))
		return err
	}); err != nil || !open {
		return err
	}
	batch := a.Sources
	if batch <= 0 {
		batch = defaultSources
	}
	for from := opened.from; ; {
		if from > opened.from { // a new identity each time: it lasts one minute
			if who, _, err = a.open(ctx, work); err != nil {
				return err
			}
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: opened.document, FromOrdinal: int32(from), Limit: int32(batch)})
		if err != nil {
			return job.Plain("reading the file", err)
		}
		if len(l.Passages) == 0 {
			break
		}
		var found []writer.Source
		for _, p := range l.Passages {
			found = append(found, fromFile(p))
		}
		next := int(l.Passages[len(l.Passages)-1].Ordinal) + 1
		var points []point
		w, err := writer.Writer{Models: a.Models, Job: bulkJob, Asked: opened.lawyer}.Write(ctx, opened.question(), found, func(text string, used []writer.Source, warning string) error {
			points = append(points, point{text, list(used), warning})
			return nil
		})
		if err != nil {
			return job.Plain("reading for the question", err)
		}
		if who, _, err = a.open(ctx, work); err != nil { // the model may have taken longer than the identity lasts
			return err
		}
		if err := a.save(ctx, who, "saving the points", func(tx pgx.Tx) error {
			for i, p := range points {
				raw, err := json.Marshal(p.sources)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO agents.part_points (version_id,number,firm_id,matter_id,body,sources,warning) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, version, from*100+i+1, who.FirmID(), matter, p.text, raw, p.warning); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `UPDATE agents.part_versions SET read_to=$2, removed=removed+$3 WHERE id=$1`, version, next, w.Removed)
			return err
		}); err != nil {
			return err
		}
		if from = next; len(l.Passages) < batch {
			break
		}
	}
	if who, _, err = a.open(ctx, work); err != nil {
		return err
	}
	return a.endPart(ctx, who, matter, opened, version, "")
}

type point struct {
	text    string
	sources []map[string]any
	warning string
}

func (a *Activities) reading(ctx context.Context, who authz.AccessScope, version string) (r reading, err error) {
	err = a.save(ctx, who, "opening the part", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT p.id::text, p.task_id::text, p.file_id::text, p.title, p.covers, v.kind, v.asked, v.status, v.read_to,
			(SELECT concat_ws(E'\n', t.body, t.skill->>'text', v.asked, (SELECT string_agg(e.data->>'text', E'\n') FROM agents.events e WHERE e.task_id=t.id AND e.kind IN ('message','reply'))) FROM agents.tasks t WHERE t.id=p.task_id),
			(SELECT count(*) FROM agents.part_versions o WHERE o.part_id=p.id AND o.kind<>'question' AND o.created_at<=v.created_at)
			FROM agents.part_versions v JOIN agents.task_parts p ON p.id=v.part_id WHERE v.id=$1`, version).Scan(&r.part, &r.task, &r.document, &r.title, &r.covers, &r.kind, &r.asked, &r.status, &r.from, &r.lawyer, &r.number)
	})
	return r, err
}

// endPart closes a version. An improved reading that found something becomes the
// one in use; one that found nothing leaves the old one in place.
func (a *Activities) endPart(ctx context.Context, who authz.AccessScope, matter uuid.UUID, r reading, version, state string) error {
	return a.save(ctx, who, "ending the part", func(tx pgx.Tx) error {
		var found int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM agents.part_points WHERE version_id=$1`, version).Scan(&found); err != nil {
			return err
		}
		if state == "" {
			if state = "reported"; found == 0 {
				state = "nothing"
			}
		}
		done, err := tx.Exec(ctx, `UPDATE agents.part_versions SET status=$2, finished_at=clock_timestamp() WHERE id=$1 AND status IN ('queued','working')`, version, state)
		if err != nil || done.RowsAffected() == 0 || r.kind == "question" || r.kind == "improve" && state != "reported" {
			return err
		}
		if state == "reported" || state == "nothing" {
			if _, err := tx.Exec(ctx, `UPDATE agents.task_parts SET current=$2 WHERE id=$1`, r.part, version); err != nil {
				return err
			}
		}
		_, err = Show(ctx, tx, who.FirmID(), matter, r.task, "part:"+version+":over", "part", partEvent(r.part, r.title, state, found, r.number))
		return err
	})
}

// PartFailed records that a file could not be read, so the rest can go on.
func (a *Activities) PartFailed(ctx context.Context, work, version string) error {
	who, matter, err := a.open(ctx, work)
	if err != nil {
		return err
	}
	r, err := a.reading(ctx, who, version)
	if err != nil {
		return err
	}
	return a.endPart(ctx, who, matter, r, version, "failed")
}

// Gather gives the main agent what the parts reported, as the result of its one
// tool call. The passages get labels, so it can use them like any others.
func (a *Activities) Gather(ctx context.Context, id, step string) error {
	defer temporalx.KeepAlive(ctx)()
	agentTask, err := a.load(ctx, id)
	if err != nil {
		return err
	}
	var raw, state string
	out, read, failed := outcome{}, 0, 0
	if err := a.save(ctx, agentTask.who, "reading the parts", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT input::text, status FROM agents.steps WHERE id=$1 AND task_id=$2`, step, id).Scan(&raw, &state); err != nil || state == "done" || state == "failed" {
			return err
		}
		var b strings.Builder
		if err := eachPart(ctx, tx, `p.step_id=$1`, step, func(title, state string, points []point) error {
			if read++; state == "failed" {
				failed++
			}
			fmt.Fprintf(&b, "\n%s: %s", title, map[string]string{"failed": "could not be read", "nothing": "nothing found"}[state])
			for i, p := range points {
				if b.Len() > longestResult {
					b.WriteString("\n- More was found. Ask about this file by name to see it.")
					break
				}
				fmt.Fprintf(&b, "\n- %s", p.text)
				for _, s := range p.sources {
					x, err := cited(s)
					if err != nil {
						return err
					}
					out.found, out.ranks = append(out.found, x), append(out.ranks, i)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		out.text = "Every point below was checked against its file." + b.String()
		return nil
	}); err != nil || state == "done" || state == "failed" {
		return err
	}
	if err := a.fill(ctx, agentTask, out.found); err != nil {
		return err
	}
	out.summary = count(read, "file") + " read"
	if failed > 0 {
		out.summary += fmt.Sprintf(", %d could not be read", failed)
	}
	in, err := parse(raw)
	if err != nil {
		return errors.New("the saved input is not readable")
	}
	now, done := tools["review_files"].title(in)
	return a.finishStep(ctx, agentTask, step, "done", out, map[string]any{"id": step, "tool": "review_files", "now": now, "done": done})
}

func cited(s map[string]any) (writer.Source, error) {
	id, _ := s["passageId"].(string)
	title, _ := s["title"].(string)
	page, _ := s["page"].(float64)
	if id == "" {
		return writer.Source{}, errors.New("a point has no passage")
	}
	return writer.Source{Kind: writer.File, ID: id, Title: title, Page: int(page)}, nil
}

// fill reads the text of passages that a part cited. Points keep only where a
// passage is, so the text always comes from the file itself.
func (a *Activities) fill(ctx context.Context, t task, all []writer.Source) error {
	for i := range all {
		r, err := a.Files.GetContext(authz.Pass(ctx, t.who), &spb.GetContextRequest{Id: all[i].ID})
		if err != nil {
			return job.Plain("reading a cited passage", err)
		}
		for _, p := range r.Passages {
			if p.Id == all[i].ID {
				all[i].Text = p.Text
			}
		}
		if all[i].Text == "" {
			return errors.New("a cited passage is gone")
		}
	}
	return nil
}

// eachPart walks parts in order with the points of the version in use.
func eachPart(ctx context.Context, tx pgx.Tx, where string, arg any, do func(title, state string, points []point) error) error {
	rows, err := tx.Query(ctx, `SELECT p.title, coalesce(v.status, f.status), coalesce((SELECT jsonb_agg(jsonb_build_object('text',x.body,'sources',x.sources,'warning',x.warning) ORDER BY x.number) FROM
		(SELECT * FROM agents.part_points o WHERE o.version_id=p.current ORDER BY o.number LIMIT `+fmt.Sprint(mostPoints)+`) x),'[]')
		FROM agents.task_parts p JOIN agents.part_versions f ON f.id=p.id LEFT JOIN agents.part_versions v ON v.id=p.current WHERE `+where+` ORDER BY p.created_at, p.position`, arg)
	if err != nil {
		return err
	}
	type row struct {
		title, state string
		points       []point
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
		var raw []byte
		if err := r.Scan(&x.title, &x.state, &raw); err != nil {
			return x, err
		}
		var saved []struct {
			Text    string
			Sources []map[string]any
			Warning string
		}
		if err := json.Unmarshal(raw, &saved); err != nil {
			return x, err
		}
		for _, p := range saved {
			x.points = append(x.points, point{p.Text, p.Sources, p.Warning})
		}
		return x, nil
	})
	if err != nil {
		return err
	}
	for _, x := range all {
		if err := do(x.title, x.state, x.points); err != nil {
			return err
		}
	}
	return nil
}

// EndTalk gives back the identity borrowed for one question about a part.
func (a *Activities) EndTalk(ctx context.Context, version string) error {
	_, err := a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: version})
	if err != nil {
		slog.WarnContext(ctx, "a part's question could not be closed")
	}
	return job.Plain("ending the question", err)
}

func list(used []writer.Source) []map[string]any {
	out := []map[string]any{}
	for _, s := range used {
		out = append(out, map[string]any{"kind": s.Kind, "passageId": s.ID, "title": s.Title, "citations": append([]string{}, s.Citations...), "decided": s.Decided, "paragraph": s.Paragraph, "page": s.Page})
	}
	return out
}

// fresh starts a new conversation that carries on the work: the request, the
// plan, what was noted, the last results, and the passages worth keeping.
func (a *Activities) fresh(ctx context.Context, tx pgx.Tx, agentTask *task, n int, sides string) (string, error) {
	var prompt strings.Builder
	memory, err := kept(ctx, tx, agentTask.matter, agentTask.thread)
	if err != nil {
		return "", err
	}
	agreed, err := agreedPlan(ctx, tx, agentTask.id)
	if err != nil {
		return "", err
	}
	prompt.WriteString(memory + "This work began earlier and goes on here.\n" + sides + "The lawyer asked:\n" + agentTask.body + agentTask.runs() + agentTask.only() + agreed)
	var plan []byte
	err = tx.QueryRow(ctx, `SELECT data->'plan' FROM agents.events WHERE task_id=$1 AND kind='plan' ORDER BY number DESC LIMIT 1`, agentTask.id).Scan(&plan)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var done []Step
	_ = json.Unmarshal(plan, &done)
	if len(done) > 0 {
		prompt.WriteString("\n\nYour plan so far:")
		for _, s := range done {
			prompt.WriteString("\n- " + s.State + ": " + s.Text)
		}
	}
	rows, err := tx.Query(ctx, `SELECT kind, data->>'text' FROM agents.events WHERE task_id=$1 AND kind IN ('note','message','reply') ORDER BY number DESC LIMIT 20`, agentTask.id)
	if err != nil {
		return "", err
	}
	var notes []string
	var kind, text string
	if _, err := pgx.ForEachRow(rows, []any{&kind, &text}, func() error {
		notes = append([]string{map[string]string{"note": "You noted: ", "message": "The lawyer added: ", "reply": "The lawyer answered: "}[kind] + text}, notes...)
		return nil
	}); err != nil {
		return "", err
	}
	if len(notes) > 0 {
		prompt.WriteString("\n\nSo far:\n" + strings.Join(notes, "\n"))
	}
	rows, err = tx.Query(ctx, `SELECT tool, left(result, 1500) FROM agents.steps WHERE task_id=$1 AND turn=$2 ORDER BY position`, agentTask.id, n-1)
	if err != nil {
		return "", err
	}
	var tool, result string
	if _, err := pgx.ForEachRow(rows, []any{&tool, &result}, func() error {
		fmt.Fprintf(&prompt, "\n\nThe last result of %s:\n%s", tool, result)
		return nil
	}); err != nil {
		return "", err
	}
	// What the last step found matters most, then the best hit of every search.
	limit := a.Sources
	if limit <= 0 {
		limit = defaultSources
	}
	if agentTask.kept, err = labelsIn(ctx, tx, `SELECT label FROM (SELECT p.label, min(CASE WHEN s.turn=$2 THEN 0 ELSE 1 END) AS old, p.rank FROM agents.task_passages p
		LEFT JOIN agents.steps s ON s.task_id=p.task_id AND p.label=ANY(s.labels) WHERE p.task_id=$1 GROUP BY p.label, p.rank) x ORDER BY old, rank, label LIMIT $3`, agentTask.id, n-1, limit); err != nil {
		return "", err
	}
	agentTask.segment = 2 * n
	_, err = tx.Exec(ctx, `UPDATE agents.tasks SET segment_from=$2, segments=segments+1, kept=$3, full_context=false WHERE id=$1`, agentTask.id, agentTask.segment, agentTask.kept)
	prompt.WriteString("\n\nThe passages you still need are given with their labels. Go on from here, and do not repeat searches you have done.")
	return prompt.String(), err
}

func labelsIn(ctx context.Context, tx pgx.Tx, q string, args ...any) ([]int, error) {
	rows, err := tx.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if out == nil {
		out = []int{}
	}
	return out, err
}

// partsSaid lists what parts of earlier work in this thread reported, always in
// the version in use, so an improved part is what later answers build on.
func partsSaid(ctx context.Context, tx pgx.Tx, thread uuid.UUID) (string, error) {
	var b strings.Builder
	err := eachPart(ctx, tx, `p.task_id IN (SELECT id FROM agents.tasks WHERE thread_id=$1)`, thread, func(title, _ string, points []point) error {
		for _, p := range points {
			if b.Len() > 4000 {
				return nil
			}
			fmt.Fprintf(&b, "- In %s: %s\n", title, verifier.Note(p.text, nil, 400))
		}
		return nil
	})
	return b.String(), err
}
