// Package writer turns passages into checked paragraphs. Each one is verified
// while the model is still writing the next, and nothing unchecked leaves here.
package writer

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/sync/errgroup"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/verifier"
)

const maxParagraphs = 12

type Kind string

const (
	Law  Kind = "law"  // a judgment, the same for everyone
	File Kind = "file" // a document in this matter
	Act  Kind = "act"  // a section of an Act as it stood on the day in Decided
)

// Source is a passage an answer may rest on.
type Source struct {
	Kind            Kind
	ID, Title, Text string
	Citations       []string
	Decided         string
	Paragraph, Page int
	SourceID        string // the judgment's name in the open dataset, for evaluations
	InFile          string // the file's ID, when it comes from one
	Matter          string // the ID of the matter it comes from, when two were read
	MatterName      string // and its name, so the writer keeps the two apart
}

// FileID is the passage's ID when it comes from a file of the matter, so the record
// of a model call can lose its words when the file is erased. Public law needs none.
func FileID(p Source) string {
	if p.Kind == File {
		return p.ID
	}
	return ""
}

var fileID = FileID

// Show receives each paragraph that passed every check, in order.
// Warning says why a lawyer should look at it first; it is empty when plain code
// found no reason.
type Show func(text string, sources []Source, warning string) error

type Result struct {
	Shown, Removed int
	Reasons        map[verifier.Reason]int // why paragraphs were removed; never their text
	BadReply       bool                    // the model did not keep to the agreed shape
	Retried        bool                    // the first reply failed its checks, so this is the second
	AskNext        []string                // questions to go on with; only from Compose
}

type Writer struct {
	Models mpb.ModelGatewayServiceClient
	Job    string // which route writes; "research_answer" when empty
	Rules  string // what the model is told; the rules for an answer when empty
	// Unsourced receives wording that has no source but names none either. Only a
	// draft keeps it, marked for a lawyer to check. Without it, it is removed.
	Unsourced func(text string) error
	// Unsure lists the lines of scans that were read two ways and that nobody has
	// settled. A figure that rests on one is shown with a warning.
	Unsure []Unsure
	// Length is Short or Long. Anything else leaves it to the model.
	Length string
	// Context is told to the model before the question. It is no source, so nothing
	// can rest on it, and the model that checks each claim never sees it.
	Context string
	// Note is told after Context, in our own words: how to read these passages. A
	// small model at times writes it down as if it were an answer, so code takes its
	// sentences out of every paragraph before the checks.
	Note string
	// Asked is the lawyer's own words, for a question that a model had a part in. An
	// Act may be named because the lawyer named it, never because a model did. Empty
	// when the question itself is the lawyer's.
	Asked string
}

const (
	Short = "short"
	Long  = "long"
)

// mostShort is how many points a short answer has, whatever the model wrote.
const mostShort = 2

// prompt puts the question after what was said before, so the fixed part of what
// the model is told never changes.
func (w Writer) prompt(question string) string {
	p := "Question:\n" + question
	for _, before := range []string{w.Note, w.Context} {
		if before = strings.TrimSpace(before); before != "" {
			p = before + "\n\n" + p
		}
	}
	switch w.Length {
	case Short:
		p += "\n\nKeep it short: one or two short paragraphs with only what answers the question."
	case Long:
		p += "\n\nAnswer in detail. Give each point that the sources support a paragraph of its own, with its conditions and exceptions."
	}
	return p
}

const rules = `You help lawyers in India research the law and work on their case files.
Each source says whether it is a judgment, a section of an Act or a document from the case. Judgments and Acts show what the law is. A section of an Act holds only for the dates it gives, so say which date you mean. Case documents show only what that document says, so never present their claims as proven facts or as law.
Answer only from the sources. Each source has a label such as S1.
Write short paragraphs. For each one give the labels it relies on, and an exact quote of 6 to 30 words copied from one of them.
Never write a case name, a citation or a section number that is not in the sources. Never write labels inside the text.
If the sources do not answer the question, return an empty list.`

const schema = `{"type":"object","properties":{"paragraphs":{"type":"array","maxItems":12,"items":{"type":"object","properties":{"text":{"type":"string"},"sources":{"type":"array","items":{"type":"string"}},"quote":{"type":"string"}},"required":["text","sources","quote"]}}},"required":["paragraphs"]}`

// Write answers the question from these passages and nothing else. It tries once
// more only when nothing was shown and the fault was in the form. Asking again
// after "not supported" would push the model to insist.
func (w Writer) Write(ctx context.Context, question string, passages []Source, show Show) (Result, error) {
	return w.write(ctx, question, passages, form{cmp.Or(w.Rules, rules), schema, func(b Block) error { return show(b.Text, b.Sources, b.Warning) }})
}

// form is what the model is asked for, and who gets what passed.
type form struct {
	rules, schema string
	show          func(Block) error
}

func (w Writer) write(ctx context.Context, question string, passages []Source, show form) (Result, error) {
	first, err := w.once(ctx, question, passages, show, "")
	if err != nil || first.Shown > 0 || w.Unsourced != nil || !badForm(first.Reasons) {
		return first, err
	}
	second, err := w.once(ctx, question, passages, show, whatFailed(first.Reasons))
	second.Retried = true
	return second, err
}

const again = "\n\nAn earlier reply could not be used, because its quote was not copied exactly or its labels were wrong. Copy a shorter quote, word for word and without leaving anything out, from the source you rely on."

// A small model at times puts only a label where the sentence belongs.
const againText = "\n\nAn earlier reply could not be used, because its text was only a label. In \"text\", answer the question in a full sentence. Labels belong only in \"sources\"."

// The section is often the right one. Only the name of its Act was filled in from memory.
const againAct = "\n\nAn earlier reply could not be used, because it named an Act or a code that its source does not name. Give a section the way the source gives it. Name its Act only when the source you rely on, or the question, names that Act."

// whatFailed tells the model what to do better the second time.
func whatFailed(why map[verifier.Reason]int) string {
	switch {
	case why[verifier.Empty] > 0:
		return againText
	case why[verifier.WrongAct] > 0:
		return againAct
	}
	return again
}

func badForm(why map[verifier.Reason]int) bool {
	return why[verifier.QuoteMissing]+why[verifier.UnknownSource]+why[verifier.NoSource]+why[verifier.WroteCitation]+why[verifier.Empty]+why[verifier.WrongAct] > 0
}

func (w Writer) once(ctx context.Context, question string, passages []Source, form form, more string) (Result, error) {
	res := Result{Reasons: map[verifier.Reason]int{}}
	papers := lay(passages)
	given, sources := papers.given, papers.sources
	support := Support(w.Models, question, sources)

	group, gctx := errgroup.WithContext(ctx)
	reader, pw := io.Pipe()
	written := make(chan item, maxParagraphs)
	badReply := false       // written by step 2, read after every step has ended
	var next []string       // the same
	group.Go(func() error { // 1. the model writes
		err := stream(gctx, w.Models, &mpb.GenerateRequest{Job: cmp.Or(w.Job, "research_answer"), Rules: form.rules, Sources: sources, JsonSchema: form.schema,
			Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: w.prompt(question) + more}}}, pw)
		pw.CloseWithError(err)
		return err
	})
	group.Go(func() error { // 2. paragraphs are picked up as soon as each is complete
		defer close(written)
		var err error
		next, err = paragraphs(reader, func(p item) error {
			select {
			case written <- p:
				return nil
			case <-gctx.Done():
				return gctx.Err()
			}
		})
		// A reply cut short still gave complete paragraphs. Keep those.
		_, _ = io.Copy(io.Discard, reader)
		if gctx.Err() != nil {
			return gctx.Err()
		}
		if errors.Is(err, errUnreadable) {
			badReply = true
			return nil
		}
		return err
	})
	group.Go(func() error { // 3. each is checked, then shown
		for sent := range written {
			if w.Length == Short && res.Shown == mostShort {
				continue // not checked and not shown, so it does not count as removed
			}
			if sent.Calculation != nil || sent.Table != nil {
				made, why, err := w.worked(gctx, sent, &res, papers, w.asked(question), support)
				if err != nil {
					return err
				}
				if why != verifier.OK {
					res.Removed++
					res.Reasons[why]++
					continue
				}
				if err := form.show(made); err != nil {
					return err
				}
				res.Shown++
				continue
			}
			slices.Sort(sent.Sources)
			sent.Sources = slices.Compact(sent.Sources)
			if whole := sent.Text; w.Note != "" {
				if sent.Text = withoutNote(whole, w.Note); sent.Text == "" && strings.TrimSpace(whole) != "" {
					res.Removed++
					res.Reasons[verifier.NotSupported]++
					continue
				}
			}
			sent.Text = verifier.WithoutLabels(sent.Text, given) // before the check, so what is checked is what is shown
			sent.Named = papers.named(w.asked(question), sent.Sources...)
			why, err := verifier.Check(gctx, sent.Paragraph, given, support)
			if err != nil {
				return err
			}
			if w.Unsourced != nil && (why == verifier.NoSource || why == verifier.NotSupported || why == verifier.WrongAct || why == verifier.CouldNotVerify) && verifier.MayStand(sent.Text) {
				if err := w.Unsourced(strings.TrimSpace(sent.Text)); err != nil {
					return err
				}
				continue
			}
			if why != verifier.OK {
				res.Removed++
				res.Reasons[why]++
				continue
			}
			if err := form.show(w.passed(question, sent, papers)); err != nil {
				return err
			}
			res.Shown++
		}
		return nil
	})
	err := group.Wait()
	_ = reader.Close() // everything was read; closing the reader loses nothing
	res.BadReply = badReply
	if res.Shown > 0 {
		res.AskNext = goodQuestions(next, question, papers.named(w.asked(question), slices.Collect(maps.Keys(given))...), given)
	}
	return res, err
}

// laid holds the passages put before a model, each under a label such as S1.
type laid struct {
	given   map[string]string
	byLabel map[string]Source
	sources []*mpb.Source
	files   []string // the words of those that come from the matter's files
}

func lay(passages []Source) laid {
	on := laid{given: map[string]string{}, byLabel: map[string]Source{}}
	for i, p := range passages {
		if p.Kind == File {
			on.files = append(on.files, p.Text)
		}
		label := fmt.Sprintf("S%d", i+1)
		on.given[label], on.byLabel[label] = p.Text, p
		what := map[Kind]string{Law: "Judgment of the Supreme Court", File: "Document from the case", Act: "Section of an Act, as it stood on " + p.Decided}[p.Kind]
		if p.MatterName != "" {
			what += ", in the matter " + strconv.Quote(p.MatterName)
		}
		on.sources = append(on.sources, &mpb.Source{Id: label, Text: "(" + what + ")\n" + p.Text, PassageId: fileID(p)})
	}
	return on
}

// named is what may name an Act beside the passages: the lawyer's words and the
// titles of these sources.
func (on laid) named(asked string, labels ...string) []string {
	out := []string{asked}
	for _, l := range labels {
		out = append(out, on.byLabel[l].Title)
	}
	return out
}

// withoutNote takes the sentences of our own note out of a paragraph.
func withoutNote(text, note string) string {
	for _, line := range strings.Split(note, "\n") {
		for _, sentence := range strings.SplitAfter(line, ". ") {
			if sentence = strings.TrimSpace(sentence); sentence != "" {
				text = strings.ReplaceAll(text, sentence, "")
			}
		}
	}
	return strings.TrimSpace(text)
}

func (w Writer) asked(question string) string { return cmp.Or(w.Asked, question) }

// passed makes the block of a paragraph that passed every check, with the reason,
// if plain code finds one, for a lawyer to look at it first.
func (w Writer) passed(question string, sent item, on laid) Block {
	var used []Source
	var read []string
	for _, s := range sent.Sources {
		used = append(used, on.byLabel[s])
		if on.byLabel[s].Kind == File {
			read = append(read, on.byLabel[s].Text)
		}
	}
	// Judgments and Acts are public and hold no orders to us; a file may.
	quoted := sent.Quote
	if len(read) < len(used) && !verifier.Contains(texts(read), quoted) {
		quoted = "" // the quote is from a judgment
		read = nil
	}
	warning := doubt.Paragraph(question, sent.Text, quoted, read, on.files)
	if warning == "" && slices.ContainsFunc(used, func(s Source) bool { return w.unsure(s, sent.Text) }) {
		warning = doubt.Unread
	}
	return Block{Section: section(sent.Section), Text: strings.TrimSpace(sent.Text), Sources: used, Warning: warning, Quoted: strings.TrimSpace(sent.Quote) != ""}
}

func texts(all []string) map[string]string {
	out := map[string]string{}
	for i, s := range all {
		out[fmt.Sprint(i)] = s
	}
	return out
}

var errUnreadable = errors.New("writer: the model's reply was not in the agreed shape")

// paragraphs reads {"paragraphs":[...]} and hands over each item when it ends. The
// questions that may follow are extra: a reply that ends before them is still good.
func paragraphs(r io.Reader, each func(item) error) (next []string, err error) {
	d := json.NewDecoder(r)
	for _, want := range []json.Token{json.Delim('{'), "paragraphs", json.Delim('[')} {
		if tok, err := d.Token(); err != nil || tok != want {
			return nil, errUnreadable
		}
	}
	for n := 0; d.More(); n++ {
		var p item
		if n >= maxParagraphs || d.Decode(&p) != nil {
			return nil, errUnreadable
		}
		if err := each(p); err != nil {
			return nil, err
		}
	}
	_, _ = d.Token() // the end of the list
	if key, err := d.Token(); err != nil || key != "ask_next" || d.Decode(&next) != nil {
		return nil, nil
	}
	return next, nil
}

func stream(ctx context.Context, models mpb.ModelGatewayServiceClient, in *mpb.GenerateRequest, w io.Writer) error {
	s, err := models.Generate(ctx, in)
	if err != nil {
		return err
	}
	for {
		m, err := s.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := io.WriteString(w, m.GetDelta()); err != nil {
			return err
		}
	}
}

// Ask makes one model call and returns the whole reply.
func Ask(ctx context.Context, models mpb.ModelGatewayServiceClient, job, rules string, sources []*mpb.Source, prompt, schema string) (string, error) {
	var b strings.Builder
	err := stream(ctx, models, &mpb.GenerateRequest{Job: job, Rules: rules, Sources: sources, JsonSchema: schema, Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: prompt}}}, &b)
	return b.String(), err
}

// Support asks the model that checks claims whether the sources used back one.
func Support(models mpb.ModelGatewayServiceClient, question string, sources []*mpb.Source) verifier.Support {
	return func(ctx context.Context, claim string, used map[string]string) (verifier.Verdict, error) {
		var s []*mpb.Source
		for _, src := range sources {
			if _, ok := used[src.Id]; ok {
				s = append(s, src)
			}
		}
		reply, err := Ask(ctx, models, "claim_support", verifier.SupportRules, s, "Question:\n"+question+"\n\nClaim:\n"+claim, verifier.SupportSchema)
		if err != nil {
			return verifier.Verdict{}, err
		}
		return verifier.ParseVerdict(reply)
	}
}
