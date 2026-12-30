package tasks

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/verifier"
)

// The library gives wording and never evidence, so nothing here gets a label and
// no answer can rest on it.

const mostItems = 50

func (a *Activities) searchLibrary(ctx context.Context, c call) (outcome, error) {
	if k := c.input.Kind; k != "" && k != "template" && k != "clause" && k != "playbook" {
		return outcome{}, wrong("kind is template, clause or playbook.")
	}
	r, err := a.Library.ListApproved(authz.Pass(ctx, c.who), &corepb.ListApprovedRequest{Kind: c.input.Kind})
	if err != nil {
		return outcome{}, err
	}
	var fit []*corepb.LibraryItem
	words := strings.Fields(strings.ToLower(c.input.Query))
	for _, i := range r.Items {
		about := strings.ToLower(i.Title + " " + i.About)
		for _, w := range words {
			if len(w) > 2 && strings.Contains(about, w) {
				fit = append(fit, i)
				break
			}
		}
	}
	lead := ""
	if len(fit) == 0 {
		if fit = r.Items; len(words) > 0 && len(fit) > 0 {
			lead = "Nothing has those words. This is everything:\n"
		}
	}
	if len(fit) == 0 {
		return outcome{text: "The firm library has nothing approved of this kind.", summary: "Nothing there yet"}, nil
	}
	var b strings.Builder
	b.WriteString(lead + count(len(fit), "approved item") + ":")
	for _, i := range fit[:min(len(fit), mostItems)] {
		fmt.Fprintf(&b, "\n%s (%s)", i.Title, i.Kind)
		if i.About != "" {
			b.WriteString(": " + i.About)
		}
	}
	if len(fit) > mostItems {
		fmt.Fprintf(&b, "\nand %d more. Use other words to find them.", len(fit)-mostItems)
	}
	return outcome{text: b.String(), summary: count(len(fit), "approved item")}, nil
}

// item finds an approved item by the title the model was shown. A retired one, or
// one only suggested, is not there.
func (a *Activities) item(ctx context.Context, who authz.AccessScope, kind, title string) (*corepb.LibraryItem, error) {
	r, err := a.Library.ListApproved(authz.Pass(ctx, who), &corepb.ListApprovedRequest{Kind: kind})
	if err != nil {
		return nil, err
	}
	names := make([]string, len(r.Items))
	for n, i := range r.Items {
		names[n] = i.Title
	}
	what := cmp.Or(kind, "item")
	n, some := pick(names, title)
	switch {
	case n >= 0:
		return r.Items[n], nil
	case some:
		return nil, wrong("More than one approved %s fits that title. Send one exactly, or ask the lawyer to choose: %s", what, strings.Join(names[:min(len(names), 10)], "; "))
	case len(names) == 0:
		return nil, wrong("The library has no approved %s at all.", what)
	}
	return nil, wrong("The library has no approved %s with that title. It has: %s", what, strings.Join(names[:min(len(names), 10)], "; "))
}

// pick finds the one name that is meant: the same name, or else the only one that
// holds every word of it. A lawyer sees the full name before anything happens. It
// gives -1 when there is none, and says whether several would do.
func pick(names []string, said string) (at int, several bool) {
	split := func(s string) []string {
		return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
	}
	at = -1
	words := split(said)
	for _, same := range []func(string) bool{
		func(n string) bool { return strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(said)) },
		func(n string) bool {
			have := split(n)
			return len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(have, w) })
		},
	} {
		for i, n := range names {
			if !same(n) {
				continue
			}
			if at >= 0 {
				return -1, true
			}
			at = i
		}
		if at >= 0 {
			return at, false
		}
	}
	return -1, false
}

// paper finds one file of the matter in the same way.
func paper(docs []*corepb.ReadyFile, said string) (*corepb.ReadyFile, string) {
	names := make([]string, len(docs))
	for i, d := range docs {
		names[i] = d.Name
	}
	if n, _ := pick(names, said); n >= 0 {
		return docs[n], ""
	}
	return nil, fmt.Sprintf("There is no single file called %q. The files are: %s", said, strings.Join(names[:min(len(names), 20)], "; "))
}

func (a *Activities) readLibraryItem(ctx context.Context, c call) (outcome, error) {
	i, err := a.item(ctx, c.who, "", c.input.Item)
	if err != nil {
		return outcome{}, err
	}
	r, err := a.Library.ReadApproved(authz.Pass(ctx, c.who), &corepb.ReadApprovedRequest{Id: i.Id})
	if err != nil {
		return outcome{}, err
	}
	var b strings.Builder
	b.WriteString("The firm's wording, " + i.Kind + ". It is no evidence of a fact or of the law. [[...]] is a gap.\n" + r.Text)
	for _, s := range r.Sections {
		b.WriteString("\n\n" + s.Heading + "\n" + s.Text)
	}
	for _, x := range r.Rules {
		b.WriteString("\n\n" + x.Topic + "\nWe want: " + x.Position)
		for _, more := range [][2]string{{"We can accept: ", x.Fallback}, {"We never accept: ", x.Never}, {"Wording: ", x.Clause}} {
			if more[1] != "" {
				b.WriteString("\n" + more[0] + more[1])
			}
		}
	}
	text := []rune(b.String())
	if len(text) > longestResult {
		text = append(text[:longestResult], []rune("\n(The rest is left out.)")...)
	}
	return outcome{text: string(text), summary: "The firm's " + i.Kind}, nil
}

// asWords turns a mistake of the model into what it is told. Other errors stay.
func asWords(err error) (string, error) {
	if m, ok := err.(mistake); ok {
		return m.text, nil
	}
	return "", err
}

func (a *Activities) labels(ctx context.Context, t task) (labels map[string]string, err error) {
	err = a.save(ctx, t.who, "reading the labels", func(tx pgx.Tx) (err error) { labels, err = given(ctx, tx, t.id); return err })
	return labels, err
}

const onlyProposed = "The lawyer sees the proposal and decides. Nothing exists yet, so do not say that it was made."

// proposeDraft shows a draft the lawyer can make with one click.
func (a *Activities) proposeDraft(ctx context.Context, t task, step string, in input) error {
	out, shown, err := a.draftProposal(ctx, t, step, in)
	return a.propose(ctx, t, step, "draft", out, shown, err)
}

func (a *Activities) draftProposal(ctx context.Context, t task, step string, in input) (string, map[string]any, error) {
	labels, err := a.labels(ctx, t)
	if err != nil {
		return "", nil, err
	}
	title := verifier.Note(in.Title, labels, 200)
	if title == "" {
		return "Send a short title that names no case.", nil, nil
	}
	i, err := a.item(ctx, t.who, "template", cmp.Or(in.Item, in.Title)) // often the draft is simply named after its template
	if err != nil {
		out, err := asWords(err)
		return out, nil, err
	}
	files := []file{}
	if len(in.Files) > 0 {
		docs, err := a.ready(ctx, call{matter: t.matter, who: t.who, files: t.files})
		if err != nil {
			return "", nil, err
		}
		for _, name := range in.Files {
			d, why := paper(docs, name)
			if d == nil {
				return why, nil, nil
			}
			files = append(files, file{d.Id, d.Name})
		}
	}
	return onlyProposed, map[string]any{"id": step, "title": title, "templateId": i.Id, "template": i.Title, "files": files}, nil
}

// proposeReview shows a contract review the lawyer can start with one click.
func (a *Activities) proposeReview(ctx context.Context, t task, step string, in input) error {
	out, shown, err := a.reviewProposal(ctx, t, step, in)
	return a.propose(ctx, t, step, "contract", out, shown, err)
}

func (a *Activities) reviewProposal(ctx context.Context, t task, step string, in input) (string, map[string]any, error) {
	i, err := a.item(ctx, t.who, "playbook", in.Item)
	if err != nil {
		out, err := asWords(err)
		return out, nil, err
	}
	docs, err := a.ready(ctx, call{matter: t.matter, who: t.who, files: t.files})
	if err != nil {
		return "", nil, err
	}
	d, why := paper(docs, in.File)
	if d == nil {
		return why, nil, nil
	}
	return onlyProposed, map[string]any{"id": step, "file": file{d.Id, d.Name}, "playbookId": i.Id, "playbook": i.Title}, nil
}
