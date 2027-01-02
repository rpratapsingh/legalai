// Package drafts writes a draft section by section from an approved template and
// the files of a matter. The model only proposes; our code decides whether a
// paragraph is the template's wording, rests on a source, or must be checked.
// Temporal holds only IDs.
package drafts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/related"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/relations"
)

const (
	WorkflowName = "WriteDraft"
	Prefix       = "Draft" // before each step's name, since tables have a Finish too
	Signal       = "draft"
	Longest      = 24 * time.Hour
)

// WriteDraft writes every section that waits in this run, or finds a source for
// one paragraph.
func WriteDraft(ctx workflow.Context, run string, parallel int) error {
	return job.Each(ctx, Prefix, Signal, run, parallel, 2*time.Hour)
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

// Next gives the sections of a run, or the one paragraph it finds a source for.
func (a *Activities) Next(ctx context.Context, run string) (ids []string, err error) {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	err = a.Base.Save(ctx, who, "listing the sections", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT paragraph_id::text FROM agents.draft_runs WHERE id=$1 AND status='working' AND paragraph_id IS NOT NULL
			UNION ALL SELECT id::text FROM (SELECT id FROM agents.draft_sections WHERE run_id=$1 AND status IN ('queued','writing') AND NOT removed ORDER BY position) s`, run)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

// Do writes a section, or finds a source when the item is a paragraph.
func (a *Activities) Do(ctx context.Context, run, id string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var paragraph bool
	if err := a.Base.Save(ctx, who, "opening the item", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(paragraph_id=$2,false) FROM agents.draft_runs WHERE id=$1`, run, id).Scan(&paragraph)
	}); err != nil {
		return err
	}
	if paragraph {
		return a.FindSource(ctx, run, id)
	}
	return a.WriteSection(ctx, run, id)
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

func cite(s writer.Source, words string) cited {
	return cited{s.Kind, s.ID, s.Title, append([]string{}, s.Citations...), s.Decided, s.Paragraph, s.Page, strings.TrimSpace(words)}
}

type paragraph struct {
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
			RETURNING d.title, s.heading, s.template, s.ask, (SELECT coalesce(max(version),0) FROM agents.draft_paragraphs WHERE section_id=s.id),
				ARRAY(SELECT file_id::text FROM agents.draft_files WHERE draft_id=d.id ORDER BY 1)`, id, run).Scan(&s.title, &s.heading, &s.template, &s.ask, &s.version, &s.files)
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
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	draftSection, err := a.begin(ctx, who, run, id)
	if err != nil || !draftSection.open {
		return err
	}
	if draftSection.ask != "" {
		d := guard.Check(ctx, func(x context.Context, rules, u, schema string) (string, error) {
			return writer.Ask(x, a.Models, "scope_check", rules, nil, u, schema)
		}, "For one section of a legal document: "+draftSection.ask)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d == guard.Refused {
			return a.fail(ctx, run, id, "legalAI does not help with this kind of request.")
		}
	}
	var paragraphs []paragraph
	left := 0
	if draftSection.template != "" {
		if paragraphs, left, err = a.fill(ctx, run, matter, draftSection); err != nil {
			return job.Plain("filling the gaps", err)
		}
	}
	if draftSection.ask != "" || draftSection.template == "" {
		more, n, err := a.free(ctx, run, matter, draftSection)
		if err != nil {
			return job.Plain("writing the section", err)
		}
		paragraphs, left = append(paragraphs, more...), left+n
	}
	if len(paragraphs) > a.Recipe.Limits.Paragraphs {
		paragraphs = paragraphs[:a.Recipe.Limits.Paragraphs]
	}
	note := ""
	if len(paragraphs) == 0 {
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
		for i, b := range paragraphs {
			raw, err := json.Marshal(append([]cited{}, b.sources...))
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text,sources,note) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				uuid.New(), who.FirmID(), matter, id, draftSection.version+1, i+1, b.kind, b.text, raw, b.note); err != nil {
				return err
			}
		}
		// Nothing written leaves the version that was there.
		_, err := tx.Exec(ctx, `UPDATE agents.draft_sections SET status='written', version=CASE WHEN $2 THEN $3 ELSE version END, left_out=$4, note=$5 WHERE id=$1`, id, len(paragraphs) > 0, draftSection.version+1, left, note)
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
	look  string // why a lawyer should look first; empty when code found no reason
}

// fill keeps the template's words and puts in only what a file of the matter
// settles. A gap that is not settled stays open, for the lawyer.
func (a *Activities) fill(ctx context.Context, run string, matter uuid.UUID, s section) (paragraphs []paragraph, left int, err error) {
	names := Gaps(s.template)
	filled := map[string]filling{}
	if len(names) > 0 {
		queries := make([]string, len(names))
		copy(queries, names)
		found, told, err := a.search(ctx, run, matter, s.files, queries, false)
		if err != nil {
			return nil, 0, err
		}
		if len(found) > 0 {
			if filled, left, err = a.settle(ctx, s, names, found, told); err != nil {
				return nil, 0, err
			}
		}
	}
	for _, line := range strings.Split(s.template, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		gaps := Gaps(line)
		b, missing, looks := paragraph{kind: "template", text: line}, false, []string{}
		for _, g := range gaps {
			f, ok := filled[g]
			if !ok {
				b.kind, missing = "check", true
				continue
			}
			b.text = strings.ReplaceAll(b.text, "[["+g+"]]", f.value)
			b.sources = append(b.sources, f.from)
			if f.look != "" {
				b.kind, looks = "check", append(looks, "“"+f.value+"”: "+f.look)
			} else if b.kind == "template" {
				b.kind = "sourced"
			}
		}
		if missing {
			looks = append([]string{"Something is missing here."}, looks...)
		}
		b.note = strings.Join(looks, " ")
		paragraphs = append(paragraphs, b)
	}
	return paragraphs, left, nil
}

func (a *Activities) settle(ctx context.Context, s section, names []string, found []writer.Source, told string) (map[string]filling, int, error) {
	given, sources, at := label(found)
	var texts []string
	for _, f := range found {
		texts = append(texts, f.Text)
	}
	var list strings.Builder
	for i, n := range names {
		fmt.Fprintf(&list, "%d. %s\n", i+1, n)
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Fill, sources, told+"Document: "+s.title+"\nSection: "+s.heading+"\nWording:\n"+s.template+"\n\nGaps:\n"+list.String(), fillSchema)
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
		if value == "" || len(value) > 400 || strings.ContainsAny(value, "[]") || strings.TrimSpace(r.Quote) == "" || !quote.Figures(value, r.Quote) {
			left++
			continue
		}
		why, err := verifier.Check(ctx, verifier.Paragraph{Text: "The " + name + " is: " + value + ".", Sources: []string{source}, Quote: r.Quote, Named: []string{name, at[source].Title}}, given, writer.Support(a.Models, "What is the "+name+"?", sources))
		if err != nil {
			return nil, 0, err
		}
		if why != verifier.OK || doubt.Ordered(at[source].Text, r.Quote) {
			left++
			continue
		}
		out[name] = filling{value, cite(at[source], r.Quote), look(name, value, at[source].Text, r.Quote, texts)}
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
		sources = append(sources, &mpb.Source{Id: l, Text: "(" + what + ")\n" + p.Text, PassageId: writer.FileID(p)})
	}
	return given, sources, at
}

// free writes what the template has no words for.
func (a *Activities) free(ctx context.Context, run string, matter uuid.UUID, s section) (paragraphs []paragraph, left int, err error) {
	want := cmp.Or(s.ask, s.heading)
	found, told, err := a.search(ctx, run, matter, s.files, []string{s.heading + ". " + want}, true)
	if err != nil || len(found) == 0 {
		return nil, 0, err
	}
	w := writer.Writer{Models: a.Models, Job: a.Recipe.Job, Rules: a.Recipe.Write, Note: told, Unsourced: func(text string) error {
		paragraphs = append(paragraphs, paragraph{kind: "check", text: text, note: "No source was found for this."})
		return nil
	}}
	r, err := w.Write(ctx, "Write the section \""+s.heading+"\" of the document \""+s.title+"\". It should hold: "+want, found, func(text string, used []writer.Source, warning string) error {
		b := paragraph{kind: "sourced", text: text}
		for _, u := range used {
			b.sources = append(b.sources, cite(u, ""))
		}
		var texts []string
		for _, u := range used {
			texts = append(texts, u.Text)
		}
		if doubt.OnlyOrdered(text, texts...) {
			warning = doubt.Obeyed
		}
		if warning != "" {
			b.kind, b.note = "check", warning
		}
		paragraphs = append(paragraphs, b)
		return nil
	})
	for i := range paragraphs {
		if strings.Contains(paragraphs[i].text, "[[") { // only a template may leave a gap
			paragraphs[i].text = strings.NewReplacer("[[", "[", "]]", "]").Replace(paragraphs[i].text)
		}
	}
	return paragraphs, r.Removed, err
}

// search finds passages, and then looks in the files that belong to those found, such
// as the amendment of a lease. When the lawyer chose the files, nothing else is read.
// Told says for the writer how the files read belong together.
func (a *Activities) search(ctx context.Context, run string, matter uuid.UUID, files, queries []string, law bool) (found []writer.Source, told string, err error) {
	found, err = a.gather(ctx, run, matter, files, queries, law, a.most())
	if err != nil || len(found) < 2 {
		return found, "", err
	}
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, "", err
	}
	var all []related.Relation
	if err := a.Base.DB.Write(ctx, who, func(tx pgx.Tx) (err error) {
		all, err = relations.Sure(ctx, tx, matter)
		return err
	}); err != nil {
		slog.WarnContext(ctx, "the relations of a matter could not be read", "run", run)
		return found, "", nil
	}
	if len(files) == 0 {
		found, err = related.With(all, found, a.most(), func(near []string, most int, _ bool) ([]writer.Source, error) {
			return a.gather(ctx, run, matter, near, queries, false, most)
		})
	}
	return found, related.Told(all, found), err
}

// gather takes passages for several queries in turn, so each has its share.
func (a *Activities) gather(ctx context.Context, run string, matter uuid.UUID, files, queries []string, law bool, most int) ([]writer.Source, error) {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	each := max(most/max(len(queries), 1), 3)
	var lists [][]writer.Source
	for i, q := range queries {
		if i > 0 && i%8 == 0 { // the identity lasts one minute
			if who, _, err = a.Base.Open(ctx, run); err != nil {
				return nil, err
			}
		}
		q = string([]rune(q)[:min(len([]rune(q)), 2000)])
		r, err := a.Files.SearchMatter(authz.Pass(ctx, who), &spb.SearchMatterRequest{MatterId: matter.String(), Query: q, Limit: int32(each), FileIds: files})
		if err != nil {
			return nil, err
		}
		var l []writer.Source
		for _, p := range r.Passages {
			l = append(l, writer.Source{Kind: writer.File, ID: p.Id, Title: p.FileName, Text: p.Text, Page: int(p.Page), InFile: p.FileId})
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
			if !seen[l[n].ID] && len(out) < most {
				seen[l[n].ID] = true
				out = append(out, l[n])
			}
		}
		if !more || len(out) >= most {
			return out, nil
		}
	}
}

const findSchema = `{"type":"object","properties":{"source":{"type":"string"},"quote":{"type":"string"}},"required":["source","quote"]}`

// FindSource looks for a passage that says what a paragraph says. The paragraph's words
// are never changed.
func (a *Activities) FindSource(ctx context.Context, run, id string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var words string
	var files []string
	if err := a.Base.Save(ctx, who, "reading the paragraph", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT b.text, ARRAY(SELECT file_id::text FROM agents.draft_files WHERE draft_id=r.draft_id) FROM agents.draft_paragraphs b, agents.draft_runs r WHERE b.id=$1 AND r.id=$2`, id, run).Scan(&words, &files)
	}); err != nil {
		return err
	}
	found, _, err := a.search(ctx, run, matter, files, []string{words}, true)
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
			why, err := verifier.Check(ctx, verifier.Paragraph{Text: words, Sources: []string{source}, Quote: r.Quote, Named: []string{at[source].Title}}, given, writer.Support(a.Models, words, sources))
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
			_, err := tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET note='No source was found that says this.' WHERE id=$1 AND text=$2 AND NOT removed`, id, words)
			return err
		}
		raw, err := json.Marshal([]cited{*proof})
		if err != nil {
			return err
		}
		// Only if nobody changed the words in the meantime.
		_, err = tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET kind='sourced', sources=$3, note='', confirmed_by=NULL, confirmed_at=NULL WHERE id=$1 AND text=$2 AND NOT removed`, id, words, raw)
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

// Failed records that a section could not be written, or a source not looked for.
func (a *Activities) Failed(ctx context.Context, run, id string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.draft_paragraphs SET note='The search for a source did not work. Try again.' WHERE id=$1 AND NOT removed`, id)
		return err
	}); err != nil {
		return err
	}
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
		return job.Stop(ctx, tx, id,
			`UPDATE agents.draft_sections SET status = 'stopped' WHERE run_id = $1 AND status IN ('queued', 'writing')`,
			`UPDATE agents.draft_runs SET status = 'stopped' WHERE id = $1 AND status = 'working'`)
	}))
}
