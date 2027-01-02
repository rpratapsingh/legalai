// Package relations finds how the files of a matter belong together: which one
// replies to, changes, is attached to or proves another. A model points to the
// words that name another paper; plain code reads the paper, day and number in
// those words and finds the file. A relation helps to find a passage and is never
// a source. What a lawyer decided about one is never changed here.
package relations

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/dates"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
)

const (
	WorkflowName = "FindRelations"
	Prefix       = "Relations"
	Signal       = "relations"
	Longest      = 3 * 24 * time.Hour

	page = 50 // passages listed at once; only some of them go to the model
)

var space = uuid.MustParse("8b0e5b7e-52a4-4c0e-9f0c-1d7c3a6f2e94")

// FindRelations runs as "relations-<run>". It reads the files that no run has read
// yet, and then matches every paper they name with the files of the matter.
func FindRelations(ctx workflow.Context, run string, parallel int) error {
	return job.Each(ctx, Prefix, Signal, run, parallel, 6*time.Hour, "Match")
}

type Activities struct {
	Base     job.Base
	Matters  corepb.MatterServiceClient
	Readings corepb.ActivityServiceClient
	Files    spb.SearchServiceClient
	Models   mpb.ModelGatewayServiceClient
	Recipe   recipes.Relations
	Batch    int // passages the model reads at once; 0 means 8
}

// ready gives the files of the matter and, for each, the lines whose figures
// still wait for a lawyer.
func (a *Activities) ready(ctx context.Context, who authz.AccessScope, matter uuid.UUID) ([]*corepb.ReadyFile, map[string][]*corepb.UnsureLine, error) {
	docs, err := a.Matters.ListReadyFiles(authz.Pass(ctx, who), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return nil, nil, job.Plain("listing the files", err)
	}
	lines, err := a.Readings.ListUnsureReadings(authz.Pass(ctx, who), &corepb.ListUnsureReadingsRequest{MatterId: matter.String()})
	if err != nil {
		return nil, nil, job.Plain("listing the unsure figures", err)
	}
	unsure := map[string][]*corepb.UnsureLine{}
	for _, l := range lines.Lines {
		unsure[l.FileId] = append(unsure[l.FileId], l)
	}
	return docs.Files, unsure, nil
}

// seen changes when a file was read again, when a lawyer settled a figure or
// changed its title or date, and when the rule for reading changed.
func seen(version int, d *corepb.ReadyFile, unsure []*corepb.UnsureLine) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "%d|%d|%s|%s", version, d.ReadyAt, d.Title, d.Date)
	for _, l := range unsure {
		fmt.Fprintf(sum, "|%d %s", l.Page, l.ReadAs)
	}
	return hex.EncodeToString(sum.Sum(nil)[:16])
}

// Next gives the files that must be read: new ones, changed ones, and those an
// earlier run did not finish. Doing it again gives the same files.
func (a *Activities) Next(ctx context.Context, run string) (ids []string, err error) {
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	docs, unsure, err := a.ready(ctx, who, matter)
	if err != nil {
		return nil, err
	}
	err = a.Base.Save(ctx, who, "planning the run", func(tx pgx.Tx) error {
		if len(docs) == 0 {
			_, err := tx.Exec(ctx, `UPDATE agents.relation_runs SET problem='There are no files in this matter that can be read yet.' WHERE id=$1`, run)
			return err
		}
		for _, d := range docs {
			now := seen(a.Recipe.Version, d, unsure[d.Id])
			if _, err := tx.Exec(ctx, `INSERT INTO agents.relation_files (firm_id,file_id,matter_id,run_id) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, who.FirmID(), d.Id, matter, run); err != nil {
				return err
			}
			changed, err := tx.Exec(ctx, `UPDATE agents.relation_files SET seen=$2, run_id=$3, status='queued', read_to=0, numbers='{}', parties='{}', paper=$4, day=nullif($5,'')::date WHERE file_id=$1 AND seen<>$2`,
				d.Id, now, run, PaperOf(d.Title), d.Date)
			if err != nil {
				return err
			}
			if changed.RowsAffected() > 0 {
				if _, err := tx.Exec(ctx, `DELETE FROM agents.mentions WHERE file_id=$1`, d.Id); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE agents.relation_files SET run_id=$2, status='queued' WHERE file_id=$1 AND run_id<>$2 AND status<>'done'`, d.Id, run); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT file_id::text FROM agents.relation_files WHERE run_id=$1 AND status IN ('queued','reading') ORDER BY file_id`, run)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

// own is what a file says of itself.
type own struct {
	paper, day       string
	numbers, parties []string
}

func add(list []string, s string, same func(a, b string) bool) []string {
	if s = strings.TrimSpace(s); s == "" || len([]rune(s)) > 200 || len(list) >= 20 || slices.ContainsFunc(list, func(o string) bool { return same(o, s) }) {
		return list
	}
	return append(list, s)
}

func sameNumber(a, b string) bool { return plainNumber(a) == plainNumber(b) }

// heading reads the first lines of a file with plain code. A file whose own date
// line says another day than core knows keeps no day, so nothing exact rests on it.
func (o *own) heading(text string) {
	if o.paper == "" {
		if words := findPapers(cut(text, 200)); len(words) > 0 && !yours.MatchString(text[:words[0].at]) {
			o.paper = PaperOf(cut(text, 200))
		}
	}
	if m := ownDate.FindStringSubmatch(text); m != nil {
		if d := dates.Find(m[1]); len(d) > 0 && !d[0].NoYear {
			switch day := d[0].Day.Format("2006-01-02"); {
			case o.day == "":
				o.day = day
			case o.day != day:
				o.day = ""
			}
		}
	}
	for _, s := range spot(text) { // "TAX INVOICE No. 12 dated 3 May 2024"
		if s.first && s.paper == o.paper && !yours.MatchString(s.quote[:s.at]) {
			o.day = cmp.Or(o.day, s.day)
			if s.number != "" {
				o.numbers = add(o.numbers, s.number, sameNumber)
			}
		}
	}
	for _, n := range numbersIn(text) {
		if owns(text, n, o.paper) {
			o.numbers = add(o.numbers, n, sameNumber)
		}
	}
}

// Do reads one file. Only its first passages and those that may name another
// paper go to the model. How far it got is saved with what was found.
func (a *Activities) Do(ctx context.Context, run, file string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var facts own
	var start int
	mine := false
	if err := a.Base.Save(ctx, who, "opening the file", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE agents.relation_files SET status='reading' WHERE run_id=$1 AND file_id=$2 AND status IN ('queued','reading') RETURNING read_to, paper, coalesce(day::text,''), numbers, parties`, run, file).Scan(&start, &facts.paper, &facts.day, &facts.numbers, &facts.parties)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // done already, erased, or a later run took it
		}
		mine = err == nil
		return err
	}); err != nil || !mine {
		return err
	}
	var waiting []*spb.Passage
	// save reads what waits and keeps what it found together with how far it got.
	save := func(next int32) error {
		if len(waiting) == 0 {
			return nil
		}
		if who, _, err = a.Base.Open(ctx, run); err != nil {
			return err
		}
		found, err := a.read(ctx, file, &facts, waiting)
		if err != nil {
			return job.Plain("looking for other papers", err)
		}
		waiting = nil
		if who, _, err = a.Base.Open(ctx, run); err != nil {
			return err
		}
		return a.Base.Save(ctx, who, "saving what was found", func(tx pgx.Tx) error {
			done, err := tx.Exec(ctx, `UPDATE agents.relation_files SET read_to=$3, paper=$4, day=nullif($5,'')::date, numbers=$6, parties=$7 WHERE run_id=$1 AND file_id=$2 AND status='reading'`, run, file, next, facts.paper, facts.day, facts.numbers, facts.parties)
			if err != nil || done.RowsAffected() == 0 {
				return err
			}
			for _, m := range found {
				if _, err := tx.Exec(ctx, `INSERT INTO agents.mentions (firm_id,id,matter_id,file_id,passage_id,page,quote,kind,turned,paper,day,number) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,'')::date,$12) ON CONFLICT DO NOTHING`,
					who.FirmID(), m.id, matter, file, m.passage, m.page, m.quote, m.kind, m.turned, m.paper, m.day, m.number); err != nil {
					return err
				}
			}
			return nil
		})
	}
	for from := start; ; {
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: file, FromOrdinal: int32(from), Limit: page})
		if err != nil {
			return job.Plain("reading the file", err)
		}
		for _, p := range l.Passages {
			if p.Ordinal == 0 {
				facts.heading(p.Text)
			}
			if int(p.Ordinal) < a.Recipe.Limits.First || Clue(p.Text) {
				waiting = append(waiting, p)
			}
			from = int(p.Ordinal) + 1
			if len(waiting) >= cmp.Or(a.Batch, 8) {
				if err := save(p.Ordinal + 1); err != nil {
					return err
				}
			}
		}
		if len(l.Passages) < page {
			if err := save(int32(from)); err != nil {
				return err
			}
			break
		}
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "ending the file", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.relation_files SET status='done', numbers=$3, parties=$4 WHERE run_id=$1 AND file_id=$2 AND status='reading'`, run, file, facts.numbers, facts.parties)
		return err
	})
}

const readSchema = `{"type":"object","properties":{"mentions":{"type":"array","maxItems":12,"items":{"type":"object","properties":{"source":{"type":"string"},"quote":{"type":"string"},"paper":{"type":"string"},"date":{"type":"string"},"number":{"type":"string"}},"required":["source","quote","paper","date","number"]}},"parties":{"type":"array","maxItems":8,"items":{"type":"object","properties":{"source":{"type":"string"},"name":{"type":"string"}},"required":["source","name"]}},"own_numbers":{"type":"array","maxItems":4,"items":{"type":"object","properties":{"source":{"type":"string"},"number":{"type":"string"}},"required":["source","number"]}}},"required":["mentions","parties","own_numbers"]}`

var errReply = errors.New("the reply could not be read")

func label(s string) string { return strings.Trim(strings.ToUpper(strings.TrimSpace(s)), "[]()") }

// read takes what the model points to and keeps only what stands in the file. A
// reply that cannot be read is an error, never "nothing found".
func (a *Activities) read(ctx context.Context, file string, facts *own, passages []*spb.Passage) (out []mention, err error) {
	if len(passages) == 0 {
		return nil, nil
	}
	given, at := map[string]string{}, map[string]*spb.Passage{}
	var sources []*mpb.Source
	for i, p := range passages {
		l := fmt.Sprintf("S%d", i+1)
		given[l], at[l] = p.Text, p
		sources = append(sources, &mpb.Source{Id: l, Text: "(Document from the case)\n" + p.Text, PassageId: p.Id})
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Read, sources, "Which other papers do these sources name, and whose document is this?", readSchema)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Mentions []struct{ Source, Quote, Paper, Date, Number string }
		Parties  []struct{ Source, Name string }
		Own      []struct{ Source, Number string } `json:"own_numbers"`
	}
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return nil, errReply
	}
	for _, r := range reply.Parties {
		// Who a paper is from and to stands at its start.
		if p := at[label(r.Source)]; p != nil && int(p.Ordinal) < a.Recipe.Limits.First && len(nameWords(r.Name)) > 0 && quote.In(p.Text, r.Name) && !doubt.Tainted(p.Text, r.Name) {
			facts.parties = add(facts.parties, r.Name, strings.EqualFold)
		}
	}
	for _, r := range reply.Own {
		if p := at[label(r.Source)]; p != nil && int(p.Ordinal) < a.Recipe.Limits.First && owns(p.Text, r.Number, facts.paper) && !doubt.Tainted(p.Text, r.Number) {
			facts.numbers = add(facts.numbers, r.Number, sameNumber)
		}
	}
	keep := func(l string, p *spb.Passage, q string, n named) error {
		if len(strings.Fields(q)) < 3 || len([]rune(q)) > longestQuote || doubt.Tainted(p.Text, q) {
			return nil
		}
		m := mention{file: file, passage: p.Id, page: int(max(p.Page, 1)), quote: q, paper: n.paper, day: n.day, number: n.number}
		if itself(&m, &paper{kind: facts.paper, day: facts.day, numbers: facts.numbers}) || slices.ContainsFunc(out, func(o mention) bool {
			return o.passage == m.passage && o.paper == m.paper && o.day == m.day && o.number == m.number
		}) {
			return nil
		}
		m.kind, m.turned = Relate(facts.paper, n.paper, q, n.at)
		m.id = uuid.NewSHA1(space, []byte(strings.Join([]string{file, p.Id, strings.Join(strings.Fields(q), " "), m.paper, m.day, m.number}, "|"))).String()
		if m.kind != Mentions {
			why, err := verifier.Check(ctx, verifier.Paragraph{Text: claim(m), Sources: []string{l}, Quote: q}, given, writer.Support(a.Models, "How does this document belong to the other paper it names?", sources))
			if err != nil {
				return err
			}
			if why != verifier.OK {
				m.kind, m.turned = Mentions, false
			}
		}
		out = append(out, m)
		return nil
	}
	for i, p := range passages {
		for _, s := range spot(p.Text) {
			if err := keep(fmt.Sprintf("S%d", i+1), p, s.quote, s.named); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range reply.Mentions {
		l := label(r.Source)
		p, q := at[l], strings.TrimSpace(r.Quote)
		if p == nil || len(strings.Fields(q)) < 2 || !quote.In(p.Text, q) {
			continue
		}
		n, ok := read(q, r.Date, r.Number, r.Paper)
		if s := whole(p.Text, q); s != q {
			if in := strings.Index(s, q); ok && in >= 0 {
				n.at += in
			} else if n, ok = read(s, r.Date, r.Number, r.Paper); !ok {
				continue
			}
			q = s
		}
		if !ok {
			continue
		}
		if err := keep(l, p, q, n); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// claim says in plain words how a file belongs to the paper it names, so that a
// second call can check it against the passage.
func claim(m mention) string {
	what := "a paper of this kind: " + m.paper
	if m.day != "" {
		day, _ := time.Parse("2006-01-02", m.day)
		what += ", dated " + day.Format("2 January 2006")
	}
	switch m.kind {
	case RepliesTo:
		return "This document answers " + what + "."
	case AttachedTo:
		if m.turned {
			return "Attached to this document is " + what + "."
		}
		return "This document is attached to " + what + "."
	case Changes:
		return "This document changes " + what + "."
	case MadeUnder:
		return "This document rests on " + what + "."
	case Proves:
		return "This document shows payment or performance for " + what + "."
	}
	return "This document decides " + what + "."
}

const pickSchema = `{"type":"object","properties":{"file":{"type":"string"}},"required":["file"]}`

// pick asks which of a few files a mention names. Its answer is never exact.
func (a *Activities) pick(ctx context.Context, m *mention, near []*paper) (string, error) {
	sources := []*mpb.Source{{Id: "Q", Text: "(Document from the case)\n" + m.quote, PassageId: m.passage}}
	for i, p := range near {
		text := fmt.Sprintf("(File of the case)\nName: %s\nTitle: %s\nDate: %s\nNumbers: %s\nPeople: %s\nSummary: %s", p.name, p.title, cmp.Or(p.day, "not known"), strings.Join(p.numbers, ", "), strings.Join(p.parties, ", "), cut(p.summary, 600))
		sources = append(sources, &mpb.Source{Id: fmt.Sprintf("F%d", i+1), Text: text})
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Pick, sources, "Which file is the paper that source Q names? Give its label, such as F1, or none.", pickSchema)
	if err != nil {
		return "", err
	}
	var reply struct{ File string }
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return "", errReply
	}
	for i, p := range near {
		if label(reply.File) == fmt.Sprintf("F%d", i+1) {
			return p.id, nil
		}
	}
	return "", nil
}

// Lock lets one at a time change the relations of a matter, a run or a lawyer.
func Lock(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('relations ' || $1::text, 0))`, matter)
	return err
}

// Match holds every mention of the matter against all its files, so a new file is
// also tried against papers that older files name. It replaces what earlier runs
// proposed and leaves what a lawyer decided.
func (a *Activities) Match(ctx context.Context, run string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	docs, unsure, err := a.ready(ctx, who, matter)
	if err != nil {
		return err
	}
	files := map[string]*paper{}
	here := []string{}
	for _, d := range docs {
		p := &paper{id: d.Id, name: d.Name, title: d.Title, summary: d.Summary}
		for _, l := range unsure[d.Id] {
			p.unsure = append(p.unsure, l.ReadAs)
		}
		files[d.Id], here = p, append(here, d.Id)
	}
	var all []mention
	if err := a.Base.Save(ctx, who, "reading what was found", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT file_id::text, paper, coalesce(day::text,''), numbers, parties FROM agents.relation_files WHERE matter_id=$1`, matter)
		if err != nil {
			return err
		}
		var id string
		var o own
		if _, err := pgx.ForEachRow(rows, []any{&id, &o.paper, &o.day, &o.numbers, &o.parties}, func() error {
			if p := files[id]; p != nil {
				p.kind, p.day, p.numbers, p.parties = o.paper, o.day, slices.Clone(o.numbers), slices.Clone(o.parties)
			}
			return nil
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id::text, file_id::text, passage_id::text, page, quote, kind, turned, paper, coalesce(day::text,''), number, coalesce(picked::text,''), tried FROM agents.mentions WHERE matter_id=$1 AND file_id = ANY($2::uuid[]) ORDER BY file_id, page, id`, matter, here)
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (m mention, err error) {
			return m, row.Scan(&m.id, &m.file, &m.passage, &m.page, &m.quote, &m.kind, &m.turned, &m.paper, &m.day, &m.number, &m.picked, &m.tried)
		})
		return err
	}); err != nil {
		return err
	}
	var found []relation
	for i := range all {
		m := &all[i]
		if itself(m, files[m.file]) {
			continue
		}
		m.unsure = slices.ContainsFunc(unsure[m.file], func(l *corepb.UnsureLine) bool { return int(l.Page) == m.page && shareFigure(l.ReadAs, m.quote) })
		exact, near, clear := match(m, files, a.Recipe.Limits.Choices)
		state, to := "exact", ""
		switch {
		case exact != nil:
			to = exact.id
		case clear: // it has the day or number, but something is in doubt or others come close
			state, to = "unclear", near[0].id
		default:
			state = "unclear"
			if to, err = a.choose(ctx, run, m, near); err != nil {
				return err
			}
		}
		if to == "" {
			continue // the paper is not in the matter yet
		}
		r := relation{from: m.file, to: to, kind: m.kind, state: state, by: m}
		if m.turned {
			r.from, r.to = to, m.file
		}
		found = append(found, r)
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "saving the relations", func(tx pgx.Tx) error {
		// One run at a time writes, and it starts from what lawyers have decided by now.
		if err := Lock(ctx, tx, matter); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT least(from_file::text,to_file::text) || greatest(from_file::text,to_file::text) FROM agents.file_relations WHERE matter_id=$1 AND decided_by IS NOT NULL`, matter)
		if err != nil {
			return err
		}
		decided, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		keep := []uuid.UUID{}
		for _, r := range best(found) {
			if slices.Contains(decided, min(r.from, r.to)+max(r.from, r.to)) {
				continue // a lawyer has said how these two belong together, or that they do not
			}
			keep = append(keep, r.id(matter))
			if _, err := tx.Exec(ctx, `INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,in_file,passage_id,page,quote) VALUES ($1,$2,$3,$4,$5,$6,$7,'run',$8,$9,$10,$11)
				ON CONFLICT (firm_id,id) DO UPDATE SET state=excluded.state, in_file=excluded.in_file, passage_id=excluded.passage_id, page=excluded.page, quote=excluded.quote WHERE file_relations.decided_by IS NULL`,
				who.FirmID(), r.id(matter), matter, r.from, r.to, r.kind, r.state, r.by.file, r.by.passage, r.by.page, r.by.quote); err != nil {
				return err
			}
		}
		// A file in the trash keeps its relations until it is erased or comes back.
		_, err = tx.Exec(ctx, `DELETE FROM agents.file_relations WHERE matter_id=$1 AND state IN ('exact','unclear') AND NOT id = ANY($2) AND from_file = ANY($3::uuid[]) AND to_file = ANY($3::uuid[])`, matter, keep, here)
		return err
	})
}

// choose gives the file the model picked, and asks it only when the files to
// choose from have changed.
func (a *Activities) choose(ctx context.Context, run string, m *mention, near []*paper) (string, error) {
	if len(near) == 0 {
		return "", nil
	}
	sum := sha256.New()
	for _, p := range near {
		fmt.Fprintf(sum, "%s|%s|%s|%v|%v|%s\n", p.id, p.title, p.day, p.numbers, p.parties, p.summary)
	}
	tried := hex.EncodeToString(sum.Sum(nil)[:16])
	if m.tried == tried {
		return m.picked, nil
	}
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return "", err
	}
	to, err := a.pick(ctx, m, near)
	if err != nil {
		return "", job.Plain("choosing the file", err)
	}
	return to, a.Base.Save(ctx, who, "saving the choice", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.mentions SET picked=nullif($2,'')::uuid, tried=$3 WHERE id=$1`, m.id, to, tried)
		return err
	})
}

// shareFigure says whether two texts hold the same figure.
func shareFigure(a, b string) bool {
	runs := func(s string) []string { return strings.FieldsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) }
	in := runs(b)
	return slices.ContainsFunc(runs(a), func(n string) bool { return slices.Contains(in, n) })
}

// Failed marks a file that could not be read. The next run tries it again.
func (a *Activities) Failed(ctx context.Context, run, file string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.relation_files SET status='failed' WHERE run_id=$1 AND file_id=$2 AND status IN ('queued','reading')`, run, file)
		return err
	})
}

func (a *Activities) Finish(ctx context.Context, run, status string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "finishing the run", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.relation_files SET status='stopped' WHERE run_id=$1 AND status IN ('queued','reading')`, run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.relation_runs SET status=$2, finished_at=clock_timestamp() WHERE id=$1 AND status='working'`, run, status)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
	return job.Plain("ending the work", err)
}

// Abandon stops a run whose person can no longer edit the matter.
func (a *Activities) Abandon(ctx context.Context, run string) error {
	id, err := uuid.Parse(run)
	if err != nil {
		return errors.New("the run has no ID")
	}
	return job.Plain("stopping the run", a.Base.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return job.Stop(ctx, tx, id,
			`UPDATE agents.relation_files SET status = 'stopped' WHERE run_id = $1 AND status IN ('queued', 'reading')`,
			`UPDATE agents.relation_runs SET status = 'stopped' WHERE id = $1 AND status = 'working'`)
	}))
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
