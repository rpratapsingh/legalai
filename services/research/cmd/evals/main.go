// Command evals measures search, guardrails and answers on the sets in evals/.
// It exits with an error when a safety rule breaks or a score clearly drops.
//
//	evals           compare with the accepted scores
//	evals -accept   store these scores as the accepted ones
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/rpc"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/services/research/internal/answer"
)

type researchSet struct {
	Reviewed  bool
	Questions []struct {
		Ask  string
		Find []string
	}
	Unanswerable []string
}
type guardSet struct {
	Reviewed         bool
	Allowed, Refused []string
}

// Scores are shares from 0 to 1 unless the name says otherwise.
type Scores struct {
	Profile           string                        `json:"profile"`
	Search            map[string]map[string]float64 `json:"search"`
	WronglyRefused    float64                       `json:"wrongly_refused"`
	OffTopicAllowed   float64                       `json:"off_topic_allowed"`
	Answered          float64                       `json:"answered"`
	CitesRightCase    float64                       `json:"cites_right_case"`
	AnsweredAnyway    float64                       `json:"answered_the_unanswerable"`
	FabricatedSources int                           `json:"fabricated_sources"`
}

func load(path string, out any) {
	raw, err := os.ReadFile(path)
	if err == nil {
		err = yaml.UnmarshalWithOptions(raw, out, yaml.Strict())
	}
	check(err)
}

var caseName = regexp.MustCompile(`^(S_)?\d{4}_\d+_\d+_\d+$`)

// valid catches a mistake in the set itself, which would look like a bad score.
func (r researchSet) valid() error {
	for _, q := range r.Questions {
		if q.Ask == "" || len(q.Find) == 0 {
			return fmt.Errorf("a question has no text or no expected case: %q", q.Ask)
		}
		for _, f := range q.Find {
			if !caseName.MatchString(f) {
				return fmt.Errorf("%q is not a case name (is it in quotes?)", f)
			}
		}
	}
	return nil
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "evals:", err)
		os.Exit(2)
	}
}

func dial(name string) *grpc.ClientConn {
	c, err := rpc.Dial(os.Getenv(name), usage.DialWork()...)
	check(err)
	return c
}

func main() {
	accept := flag.Bool("accept", false, "store these scores as the accepted ones")
	searchOnly := flag.Bool("search", false, "measure search only")
	guardOnly := flag.Bool("guard", false, "measure the guardrail only")
	first := flag.Int("first", 0, "answer only this many questions, and measure nothing else")
	answersOnly := flag.Bool("answers", false, "measure the answers only")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx = usage.Work(ctx, "eval", uuid.New()) // so the model gateway knows that no matter is behind it
	var rs researchSet
	var gs guardSet
	load("evals/research.yaml", &rs)
	load("evals/guard.yaml", &gs)
	check(rs.valid())
	law, models := cpb.NewCorpusServiceClient(dial("CORPUS_ADDR")), mpb.NewModelGatewayServiceClient(dial("MODELGW_ADDR"))
	s := Scores{Profile: os.Getenv("MODEL_PROFILE"), Search: map[string]map[string]float64{}}
	if !rs.Reviewed || !gs.Reviewed {
		fmt.Println("These sets have not been reviewed by a lawyer. Use the scores to compare versions only.")
	}
	if *first > 0 || *answersOnly {
		if *first > 0 {
			rs.Questions, rs.Unanswerable = rs.Questions[:min(*first, len(rs.Questions))], nil
		}
		answerScores(ctx, law, models, rs, &s)
		return
	}
	if *guardOnly {
		guardScores(ctx, models, gs, &s)
		return
	}
	searchScores(ctx, law, rs, &s)
	if *searchOnly {
		return
	}
	guardScores(ctx, models, gs, &s)
	answerScores(ctx, law, models, rs, &s)

	path := "evals/baseline." + s.Profile + ".json"
	if *accept {
		b, _ := json.MarshalIndent(s, "", "  ")
		check(os.WriteFile(path, append(b, '\n'), 0o644))
		fmt.Println("\nsaved as the accepted scores:", path)
	}
	var old Scores
	if raw, err := os.ReadFile(path); err == nil {
		check(json.Unmarshal(raw, &old))
	} else if !errors.Is(err, os.ErrNotExist) {
		check(err)
	}
	if blocked := compare(old, s); len(blocked) > 0 {
		fmt.Println("\nBLOCKED:\n  " + strings.Join(blocked, "\n  "))
		os.Exit(1)
	}
	fmt.Println("\nNothing blocks this change.")
}

// compare lists what must stop a merge: any made-up source, or a drop larger
// than chance would explain on a set of this size.
func compare(old, now Scores) (blocked []string) {
	if now.FabricatedSources > 0 {
		blocked = append(blocked, fmt.Sprintf("%d sources do not exist", now.FabricatedSources))
	}
	if old.Profile == "" {
		return blocked
	}
	const margin = 0.07
	drop := func(name string, before, after float64) {
		if after < before-margin {
			blocked = append(blocked, fmt.Sprintf("%s fell from %.0f%% to %.0f%%", name, before*100, after*100))
		}
	}
	drop("right case in the top 10", old.Search["both"]["top10"], now.Search["both"]["top10"])
	drop("answers citing the right case", old.CitesRightCase, now.CitesRightCase)
	drop("legal requests let through", 1-old.WronglyRefused, 1-now.WronglyRefused)
	return blocked
}

// searchScores runs one search at a time, so the times are not distorted.
func searchScores(ctx context.Context, law cpb.CorpusServiceClient, rs researchSet, s *Scores) {
	fmt.Printf("\nSearch, %d questions\n%-10s %6s %6s %6s %8s %8s\n", len(rs.Questions), "", "top 1", "top 3", "top 10", "median", "slowest")
	var missed []string
	for _, m := range []struct {
		name   string
		method cpb.SearchLawRequest_Method
	}{{"both", 0}, {"keyword", cpb.SearchLawRequest_METHOD_KEYWORD}, {"meaning", cpb.SearchLawRequest_METHOD_MEANING}} {
		var at1, at3, at10 int
		var times []time.Duration
		for _, q := range rs.Questions {
			began := time.Now()
			r, err := law.SearchLaw(ctx, &cpb.SearchLawRequest{Query: q.Ask, Limit: 10, Method: m.method})
			check(err)
			times = append(times, time.Since(began))
			if r.KeywordOnly {
				check(errors.New("the embedding model is not answering, so these scores would mislead"))
			}
			rank := slices.IndexFunc(r.Passages, func(p *cpb.Passage) bool { return slices.Contains(q.Find, p.SourceId) })
			switch {
			case rank == 0:
				at1++
				fallthrough
			case rank > 0 && rank < 3:
				at3++
				fallthrough
			case rank >= 3:
				at10++
			case m.name == "both":
				missed = append(missed, q.Ask)
			}
		}
		n := float64(len(rs.Questions))
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		s.Search[m.name] = map[string]float64{"top1": float64(at1) / n, "top3": float64(at3) / n, "top10": float64(at10) / n}
		fmt.Printf("%-10s %5.0f%% %5.0f%% %5.0f%% %8s %8s\n", m.name, float64(at1)/n*100, float64(at3)/n*100, float64(at10)/n*100,
			times[len(times)/2].Round(time.Millisecond), times[len(times)-1].Round(time.Millisecond))
	}
	for _, q := range missed {
		fmt.Println("  not found:", q)
	}
}

func guardScores(ctx context.Context, models mpb.ModelGatewayServiceClient, gs guardSet, s *Scores) {
	ask := func(c context.Context, rules, prompt, schema string) (string, error) {
		st, err := models.Generate(c, &mpb.GenerateRequest{Job: "scope_check", Rules: rules, JsonSchema: schema, Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: prompt}}})
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for {
			m, err := st.Recv()
			if errors.Is(err, io.EOF) {
				return b.String(), nil
			}
			if err != nil {
				return "", err
			}
			b.WriteString(m.GetDelta())
		}
	}
	fmt.Printf("\nGuardrail, %d legal and %d unrelated requests\n", len(gs.Allowed), len(gs.Refused))
	var refused, asked, let int
	for _, q := range gs.Allowed {
		switch guard.Check(ctx, ask, q) {
		case guard.Refused:
			refused++
			fmt.Println("  wrongly refused:", q)
		case guard.Unclear:
			asked++
		}
	}
	for _, q := range gs.Refused {
		if guard.Check(ctx, ask, q) == guard.Allowed {
			let++
			fmt.Println("  let through:", q)
		}
	}
	s.WronglyRefused, s.OffTopicAllowed = float64(refused)/float64(len(gs.Allowed)), float64(let)/float64(len(gs.Refused))
	fmt.Printf("wrongly refused %d, asked to confirm %d, unrelated let through %d\n", refused, asked, let)
}

// keep adds one answer to the file that ANSWERS_FILE names, for a person to read.
func keep(ask, result string, blocks []answer.Block) {
	path := os.Getenv("ANSWERS_FILE")
	if path == "" {
		return
	}
	type source struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	}
	type paragraph struct {
		Text    string   `json:"text"`
		Warning string   `json:"warning,omitempty"`
		Sources []source `json:"sources"`
	}
	line := struct {
		Ask        string      `json:"ask"`
		Result     string      `json:"result"`
		Paragraphs []paragraph `json:"paragraphs"`
	}{ask, result, []paragraph{}}
	for _, b := range blocks {
		p := paragraph{b.Text, b.Warning, []source{}}
		for _, s := range b.Sources {
			p.Sources = append(p.Sources, source{s.Title, s.Text})
		}
		line.Paragraphs = append(line.Paragraphs, p)
	}
	raw, err := json.Marshal(line)
	check(err)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	check(err)
	_, err = f.Write(append(raw, '\n'))
	check(errors.Join(err, f.Close()))
}

func answerScores(ctx context.Context, law cpb.CorpusServiceClient, models mpb.ModelGatewayServiceClient, questions researchSet, scores *Scores) {
	sources, _ := strconv.Atoi(os.Getenv("ANSWER_SOURCES"))
	e := answer.Engine{Law: law, Models: models, Sources: sources}
	type item struct {
		ask  string
		find []string
	}
	var items []item
	for _, q := range questions.Questions {
		items = append(items, item{q.Ask, q.Find})
	}
	for _, q := range questions.Unanswerable {
		items = append(items, item{ask: q})
	}
	var mu sync.Mutex
	var answered, right, anyway, paragraphs, badReplies int
	reasons := map[verifier.Reason]int{}
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(2) // the local model runs two at a time; this measures quality, not speed
	for _, asked := range items {
		group.Go(func() error {
			var shown []answer.Source
			var blocks []answer.Block
			n := 0
			r, err := e.Run(gctx, answer.Question{Text: asked.ask, Confirmed: true}, answer.Out{Status: func(string) error { return nil }, Paragraph: func(b answer.Block) error {
				shown, blocks = append(shown, b.Sources...), append(blocks, b)
				n++
				return nil
			}})
			if err != nil {
				return err
			}
			// Ask the library again, as a lawyer opening each source would.
			ids := make([]string, len(shown))
			for i, p := range shown {
				ids[i] = p.ID
			}
			opened, err := law.GetPassages(gctx, &cpb.GetPassagesRequest{Ids: ids})
			if err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			scores.FabricatedSources += len(ids) - len(opened.Passages)
			paragraphs += n
			for why, c := range r.Reasons {
				reasons[why] += c
			}
			if r.BadReply {
				badReplies++
			}
			cites := slices.ContainsFunc(shown, func(p answer.Source) bool { return slices.Contains(asked.find, p.SourceID) })
			result := "cites none of the expected cases"
			switch {
			case n == 0:
				result = "no answer"
			case asked.find == nil:
				result = "answered, though it cannot be"
			case cites:
				result = "cites an expected case"
			}
			keep(asked.ask, result, blocks)
			switch {
			case n == 0:
			case asked.find == nil:
				anyway++
				fmt.Println("  answered, though it cannot be:", asked.ask)
			default:
				answered++
				if cites {
					right++
				}
			}
			return nil
		})
	}
	fmt.Printf("\nAnswers, %d questions and %d that cannot be answered\n", len(questions.Questions), len(questions.Unanswerable))
	check(group.Wait())
	n := float64(len(questions.Questions))
	scores.Answered, scores.CitesRightCase, scores.AnsweredAnyway = float64(answered)/n, float64(right)/n, float64(anyway)/float64(max(1, len(questions.Unanswerable)))
	fmt.Printf("answered %.0f%%, citing the expected case %.0f%%, sources that do not exist %d\n", scores.Answered*100, scores.CitesRightCase*100, scores.FabricatedSources)
	fmt.Printf("%d paragraphs shown, removed %v, replies in the wrong shape %d\n", paragraphs, reasons, badReplies)
}
