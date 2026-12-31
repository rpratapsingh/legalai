// Package threads stores questions and runs their answers. Progress lives in
// the database, so any copy of the service can stream or stop any answer.
package threads

import (
	"context"
	"errors"
	"go.opentelemetry.io/otel/trace"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/research/internal/answer"
)

type Runner interface {
	Run(ctx context.Context, q answer.Question, out answer.Out) (answer.Result, error)
}

type Source struct {
	Kind      string   `json:"kind"`
	PassageID string   `json:"passageId"`
	Title     string   `json:"title"`
	Citations []string `json:"citations"`
	Decided   string   `json:"decided"`
	Paragraph int      `json:"paragraph"`
	Page      int      `json:"page"`
	MatterID  string   `json:"matterId,omitempty"` // set only when two matters were read
}

type Paragraph struct {
	Number  int      `json:"number"`
	Text    string   `json:"text"`
	Sources []Source `json:"sources"`
	Warning string   `json:"warning"`
	Section string   `json:"section"`
	Quoted  *bool    `json:"quoted"`
	// As the writer made them. A source in them is a place in Sources, from 1.
	Calculation *writer.Calculation `json:"calculation"`
	Table       *writer.Table       `json:"table"`
}

type Ending struct {
	Status      string `json:"status"`
	Removed     int    `json:"removed"`
	KeywordOnly bool   `json:"keywordOnly"`
}

const (
	Running = "running"
	Stopped = "stopped"
	Failed  = "failed"
)

type Service struct {
	DB     *firmdb.DB
	Engine Runner
	// Activity is core's: the monthly limit, and the log of what was asked.
	Activity corepb.ActivityServiceClient
	// Skills is core's too: where a saved instruction is read.
	Skills corepb.PreferenceServiceClient
	// Grace is how long an answer goes on with nobody watching. Beat is how
	// often the writer reports in; three missed beats mean it has died.
	Grace, Beat, Limit time.Duration

	running sync.WaitGroup
	quit    context.Context
	stopAll context.CancelFunc
}

func New(db *firmdb.DB, e Runner) *Service {
	s := &Service{DB: db, Engine: e, Grace: time.Minute, Beat: 2 * time.Second, Limit: 5 * time.Minute}
	s.quit, s.stopAll = context.WithCancel(context.Background())
	return s
}

// Close lets running answers finish until ctx ends, then stops them.
func (s *Service) Close(ctx context.Context) {
	done := make(chan struct{})
	go func() { s.running.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		s.stopAll()
		<-done
	}
}

type Ask struct {
	ID        uuid.UUID
	Matter    uuid.UUID // uuid.Nil for a question of law that belongs to no matter
	Second    uuid.UUID // another matter to read as well; uuid.Nil for none
	Thread    *uuid.UUID
	Text      string
	Confirmed bool
	LookIn    string      // both, files or law
	Files     []uuid.UUID // read only these; empty for every file
	Threads   []uuid.UUID // other threads of the matter to take into account
	Length    string      // short, medium or long
	Skill     *uuid.UUID  // the saved instruction it runs
	Deeper    bool        // search again, also when the case facts could answer it
}

// Skill is what a question keeps of the saved instruction it ran. Its words stay with its
// owner, because everyone on the matter can read the thread.
type Skill struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ref is a matter as the tables hold it: empty when there is none.
func ref(matter uuid.UUID) *uuid.UUID {
	if matter == uuid.Nil {
		return nil
	}
	return &matter
}

// Start saves the question and begins the answer. A repeated ID changes nothing.
func (s *Service) Start(ctx context.Context, who authz.AccessScope, asked Ask) (thread uuid.UUID, err error) {
	fresh := false
	var said, soFar []answer.Exchange
	var both *corepb.ReadTogetherResponse
	var skill writer.Skill
	var ran *Skill
	if asked.Skill != nil {
		k, err := s.Skills.ReadSkill(authz.Pass(ctx, who), &corepb.ReadSkillRequest{Id: asked.Skill.String()})
		if err != nil {
			// Sent again after the skill was deleted, a question that was saved still counts.
			if lost := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT thread_id FROM research.questions WHERE id = $1 AND matter_id IS NOT DISTINCT FROM $2 AND asked_by = $3`, asked.ID, ref(asked.Matter), who.PersonID()).Scan(&thread)
			}); lost == nil {
				return thread, nil
			}
			return uuid.Nil, err
		}
		skill, ran = writer.Skill{Name: k.Name, Text: k.Text, Format: k.Format}, &Skill{ID: *asked.Skill, Name: k.Name}
	}
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter *uuid.UUID
		var by uuid.UUID
		err := tx.QueryRow(ctx, `SELECT thread_id, matter_id, asked_by FROM research.questions WHERE id=$1`, asked.ID).Scan(&thread, &matter, &by)
		if err == nil {
			if (matter == nil) != (asked.Matter == uuid.Nil) || matter != nil && *matter != asked.Matter || by != who.PersonID() {
				return pgx.ErrNoRows
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := s.Activity.CheckUsage(authz.Pass(ctx, who), &corepb.CheckUsageRequest{}); err != nil {
			return err
		}
		if asked.Thread != nil {
			if err := alone(ctx, tx, *asked.Thread); err != nil {
				return err
			}
		}
		if asked.Second, err = second(ctx, tx, asked); err != nil {
			return err
		}
		if len(asked.Files) > 0 {
			if _, err := s.Activity.CheckFiles(authz.Pass(ctx, who), &corepb.CheckFilesRequest{MatterId: asked.Matter.String(), FileIds: texts(asked.Files)}); err != nil {
				return err
			}
		}
		var from []ReadFrom
		if said, from, err = named(ctx, tx, asked.Matter, asked.Second, asked.Threads); err != nil {
			return err
		}
		if asked.Second != uuid.Nil {
			// Core knows whether the firm allows it, and that this person can open both. It notes
			// that the two were read together, so everything that can refuse the question comes first.
			if both, err = s.Activity.ReadTogether(authz.Pass(ctx, who), &corepb.ReadTogetherRequest{MatterId: asked.Matter.String(), SecondMatterId: asked.Second.String()}); err != nil {
				return err
			}
		}
		if asked.Thread != nil {
			thread = *asked.Thread
			if asked.Second != uuid.Nil {
				if _, err = tx.Exec(ctx, `UPDATE research.threads SET second_matter_id = $2 WHERE id = $1 AND second_matter_id IS NULL`, thread, asked.Second); err != nil {
					return err
				}
			}
			if soFar, err = latest(ctx, tx, asked.Matter, thread); err != nil {
				return err
			}
		} else {
			thread = uuid.Must(uuid.NewV7())
			if _, err := tx.Exec(ctx, `INSERT INTO research.threads (id,firm_id,matter_id,title,created_by,second_matter_id,began_with_both) VALUES ($1,$2,$3,$4,$5,$6,$7)`, thread, who.FirmID(), ref(asked.Matter), title(asked.Text), who.PersonID(),
				ref(asked.Second), asked.Second != uuid.Nil); err != nil {
				return err
			}
		}
		fresh = true
		_, err = tx.Exec(ctx, `INSERT INTO research.questions (id,firm_id,matter_id,thread_id,asked_by,body,confirmed,look_in,file_ids,read_threads,length,skill,second_matter_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			asked.ID, who.FirmID(), ref(asked.Matter), thread, who.PersonID(), asked.Text, asked.Confirmed, asked.LookIn, append([]uuid.UUID{}, asked.Files...), from, asked.Length, ran, ref(asked.Second))
		if err == nil {
			// Inside the transaction: no question is saved without its entry.
			use := &corepb.LogUseRequest{Action: "question.asked", ItemId: asked.ID.String()}
			if asked.Matter != uuid.Nil {
				use.MatterId = asked.Matter.String()
			}
			_, err = s.Activity.LogUse(authz.Pass(ctx, who), use)
		}
		return err
	})
	if err == nil && fresh {
		s.running.Add(1)
		go s.run(trace.SpanContextFromContext(ctx), who, thread, asked, both, skill, said, soFar)
	}
	return thread, err
}

// alone makes everything that is put in one thread take turns. Otherwise a colleague could ask in it,
// or start a task, between the look at who asked there and the matter being added.
func alone(ctx context.Context, tx pgx.Tx, thread uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('thread:' || $1::text, 0))`, thread)
	return err
}

// second is the other matter this question reads: the one its thread already reads, or
// one the lawyer adds now. Only the thread's author adds one, and only while nobody else
// asked in it or put a task in it, because a colleague who cannot open both would lose their own work.
func second(ctx context.Context, tx pgx.Tx, asked Ask) (uuid.UUID, error) {
	if asked.Second != uuid.Nil && (asked.Matter == uuid.Nil || asked.Second == asked.Matter) {
		return uuid.Nil, rpcerr.ErrInvalid
	}
	if asked.Thread == nil {
		return asked.Second, nil
	}
	var has *uuid.UUID
	var mine bool
	if err := tx.QueryRow(ctx, `SELECT second_matter_id, `+onlyMine+` FROM research.threads t WHERE id = $1 AND matter_id IS NOT DISTINCT FROM $2`, *asked.Thread, ref(asked.Matter)).Scan(&has, &mine); err != nil {
		return uuid.Nil, err
	}
	switch {
	case has != nil && (asked.Second == uuid.Nil || asked.Second == *has):
		return *has, nil
	case asked.Second != uuid.Nil && (has != nil || !mine):
		return uuid.Nil, rpcerr.ErrInvalid
	}
	return asked.Second, nil
}

// onlyMine says of a thread t that this person started it, nobody else asked in it, and agents never worked in it.
const onlyMine = `(t.created_by = core.me() AND NOT EXISTS (SELECT 1 FROM research.questions q WHERE q.thread_id = t.id AND q.asked_by <> core.me()) AND NOT t.has_task)`

// MayAddMatter says of a thread t that this person may add a second matter to it.
const MayAddMatter = `(t.matter_id IS NOT NULL AND t.second_matter_id IS NULL AND ` + onlyMine + `)`

func texts(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// run outlives the request that asked, so it keeps only the request's reference.
func (s *Service) run(from trace.SpanContext, who authz.AccessScope, thread uuid.UUID, ask Ask, both *corepb.ReadTogetherResponse, skill writer.Skill, said, soFar []answer.Exchange) {
	defer s.running.Done()
	ctx, cancel := context.WithTimeout(trace.ContextWithRemoteSpanContext(s.quit, from), s.Limit)
	defer cancel()
	ctx = usage.With(ctx, who, ask.Matter)
	ctx = usage.Work(ctx, "question", ask.ID)
	var name string
	var second answer.Second
	if both != nil {
		ctx = usage.Together(ctx, ask.Matter, ask.Second)
		name, second = both.Name, answer.Second{ID: ask.Second.String(), Name: both.SecondName}
	}
	go s.watch(ctx, cancel, who, ask.ID)
	n := 0
	began := time.Now()
	matter := ""
	if ask.Matter != uuid.Nil {
		matter = ask.Matter.String()
	}
	r, err := s.Engine.Run(ctx, answer.Question{Text: ask.Text, Confirmed: ask.Confirmed, LookIn: ask.LookIn, Matter: matter, Name: name, Second: second, Who: who, Files: texts(ask.Files), Named: said, Length: ask.Length, Thread: thread.String(), SoFar: soFar, Skill: skill, Deeper: ask.Deeper}, answer.Out{
		Status: func(string) error { return nil },
		Paragraph: func(b answer.Block) error {
			n++
			// The row rules check access again here, before anyone can see it.
			return s.DB.Write(ctx, who, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO research.paragraphs (question_id,ordinal,firm_id,matter_id,body,sources,warning,section,quoted,calculation,answer_table) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
					ask.ID, n, who.FirmID(), ref(ask.Matter), b.Text, stored(b.Sources), b.Warning, b.Section, b.Quoted, b.Calculation, b.Table)
				return err
			})
		},
	})
	status := string(r.Outcome)
	if err != nil {
		status = Failed
	}
	// Counts only: never the question or the answer.
	telemetry.Answers.WithLabelValues(status).Inc()
	telemetry.Paragraphs.WithLabelValues("shown").Add(float64(n))
	telemetry.Paragraphs.WithLabelValues("removed").Add(float64(r.Removed))
	slog.InfoContext(ctx, "answer finished", "status", status, "shown", n, "removed", r.Reasons, "bad_reply", r.BadReply, "retried", r.Retried, "ms", time.Since(began).Milliseconds())
	why := map[string]int{}
	for reason, count := range r.Reasons {
		why[string(reason)] = count
	}
	end, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	if err := s.DB.Write(end, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(end, `UPDATE research.questions SET status=$2, removed=$3, keyword_only=$4, sources_read=$5, removed_why=$6, retried=$7, ask_next=$8, fact_ids=$9, from_facts=$10, finished_at=clock_timestamp() WHERE id=$1 AND status='running'`,
			ask.ID, status, r.Removed, r.KeywordOnly, stored(r.Read), why, r.Retried, append([]string{}, r.AskNext...), append([]string{}, r.Facts...), r.FromFacts)
		return err
	}); err != nil {
		slog.ErrorContext(ctx, "could not save the end of an answer")
	}
}

// stored is what is kept of each source: where it is, never its text.
func stored(all []answer.Source) []Source {
	out := make([]Source, len(all))
	for i, p := range all {
		out[i] = Source{string(p.Kind), p.ID, p.Title, append([]string{}, p.Citations...), p.Decided, p.Paragraph, p.Page, p.Matter}
	}
	return out
}

// watch reports that the writer is alive, and cancels it when the person
// stopped it, lost access, or went away.
func (s *Service) watch(ctx context.Context, cancel context.CancelFunc, who authz.AccessScope, id uuid.UUID) {
	tick := time.NewTicker(s.Beat)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		goOn := false
		err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `UPDATE research.questions SET beat_at=clock_timestamp() WHERE id=$1 AND status='running' RETURNING viewed_at > clock_timestamp()-$2::interval`, id, s.Grace).Scan(&goOn)
		})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !goOn {
			cancel()
			return
		}
	}
}

func (s *Service) Stop(ctx context.Context, who authz.AccessScope, id uuid.UUID) error {
	return s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM research.questions WHERE id=$1`, id).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE research.questions SET status='stopped', finished_at=clock_timestamp() WHERE id=$1 AND status='running'`, id)
		return err
	})
}

// Next returns paragraphs after the given number and, once finished, the end.
// Access is checked every time it is called.
func (s *Service) Next(ctx context.Context, who authz.AccessScope, id uuid.UUID, after int) (out []Paragraph, end *Ending, err error) {
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		// Status first: a paragraph saved between the two reads is then still found.
		var e Ending
		if err := tx.QueryRow(ctx, `UPDATE research.questions SET viewed_at=clock_timestamp(),
			status=CASE WHEN status='running' AND beat_at < clock_timestamp()-$2::interval THEN 'failed' ELSE status END WHERE id=$1 RETURNING status, removed, keyword_only`,
			id, 3*s.Beat+5*time.Second).Scan(&e.Status, &e.Removed, &e.KeywordOnly); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT ordinal, body, sources, warning, section, quoted, calculation, answer_table FROM research.paragraphs WHERE question_id=$1 AND ordinal>$2 ORDER BY ordinal`, id, after)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Paragraph])
		if e.Status != Running {
			end = &e
		}
		return err
	})
	return out, end, err
}
