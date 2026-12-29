package reading

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/writer"
)

// The route that describes files, and how much of a file it reads: the first
// passages say what a paper is, who wrote it and when.
const (
	describeJob    = "bulk_review"
	describeFirst  = 12
	summaryRequest = "Summarise this document in two to four short sentences: what it is, who it is from and to, and what it says or asks. Use only the document."
)

const aboutRules = `You read one document from a legal case file and say what it is.
Give a short title as a lawyer would write it on a folder, such as "Supply agreement between X and Y" or "Letter from X to Y about late delivery".
Give the date the document bears, as YYYY-MM-DD, only if it states one; otherwise an empty string. Never guess a date.
Give its kind: contract, correspondence, evidence, court_order, invoice or other.
Use only the document. Never invent names.`

const aboutSchema = `{"type":"object","properties":{"title":{"type":"string","maxLength":160},"date":{"type":"string"},"kind":{"type":"string","enum":["contract","correspondence","evidence","court_order","invoice","other"]}},"required":["title","date","kind"]}`

// Describe draws a title, a date, a kind and a short summary from a file, when
// the firm lets legalAI do that work by itself and its limit allows it. Each
// sentence of the summary must quote the file and pass the same checks as an
// answer; one that fails is left out. A failure here never stops the reading.
func (a *Activities) Describe(ctx context.Context, document string) error {
	defer temporalx.KeepAlive(ctx)()
	if a.Models == nil {
		return nil
	}
	may, err := a.Core.MayDescribe(ctx, &corepb.MayDescribeRequest{FileId: document})
	if err != nil {
		return stop(err)
	}
	if !may.May {
		return nil
	}
	job, _, err := a.open(ctx, document)
	if err != nil {
		return err
	}
	who, err := authz.Verify(a.Public, job.Scope)
	if err != nil {
		return errors.New("the identity was not accepted")
	}
	ctx = authz.Pass(labelled(ctx, document), who)
	listed, err := a.Search.ListPassages(ctx, &searchpb.ListPassagesRequest{FileId: document, Limit: describeFirst})
	if err != nil {
		return stop(err)
	}
	if len(listed.Passages) == 0 {
		return nil
	}
	sources := make([]writer.Source, 0, len(listed.Passages))
	given := make([]*mpb.Source, 0, len(listed.Passages))
	for _, p := range listed.Passages {
		sources = append(sources, writer.Source{Kind: writer.File, ID: p.Id, Title: job.Name, Text: p.Text, Page: int(p.Page)})
		given = append(given, &mpb.Source{Id: p.Id, Text: p.Text, PassageId: p.Id})
	}
	about := struct{ Title, Date, Kind string }{}
	reply, err := writer.Ask(ctx, a.Models, describeJob, aboutRules, given, "What is this document?", aboutSchema)
	if err == nil {
		err = json.Unmarshal([]byte(reply), &about)
	}
	if err != nil {
		about = struct{ Title, Date, Kind string }{}
	}
	out := &corepb.DescribeRequest{FileId: document, Title: tidyTitle(about.Title), Date: tidyDate(about.Date, sources), DocType: about.Kind}
	if !kinds[out.DocType] {
		out.DocType = "other"
	}
	var said []string
	_, err = writer.Writer{Models: a.Models, Job: describeJob}.Write(ctx, summaryRequest, sources, func(text string, used []writer.Source, _ string) error {
		if len(said) == 4 {
			return nil
		}
		said = append(said, strings.TrimSpace(text))
		for _, u := range used {
			out.Sources = append(out.Sources, &corepb.SummarySource{PassageId: u.ID, Page: int32(max(u.Page, 1)), Quote: cut(u.Text, 300)})
		}
		return nil
	})
	if err != nil && len(said) == 0 {
		said = nil // a summary that could not be written is left out, not guessed
	}
	out.Summary = cut(strings.Join(said, " "), 2000)
	if _, err := a.Core.Describe(ctx, out); err != nil {
		return stop(err)
	}
	return nil
}

var kinds = map[string]bool{"contract": true, "correspondence": true, "evidence": true, "court_order": true, "invoice": true, "other": true}

func tidyTitle(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	return cut(strings.Trim(t, `"' .`), 160)
}

var dayMonthYear = regexp.MustCompile(`\b(\d{1,2})(?:st|nd|rd|th)?\s+(January|February|March|April|May|June|July|August|September|October|November|December)\s*,?\s+(\d{4})\b`)

// tidyDate keeps a date only when the file itself says it: our code finds the
// same day written in the file's own words, as a chronology's date must be.
func tidyDate(d string, in []writer.Source) string {
	day, err := time.Parse(time.DateOnly, strings.TrimSpace(d))
	if err != nil {
		return ""
	}
	for _, s := range in {
		for _, m := range dayMonthYear.FindAllStringSubmatch(s.Text, -1) {
			if written, err := time.Parse("2 January 2006", m[1]+" "+m[2]+" "+m[3]); err == nil && written.Equal(day) {
				return d
			}
		}
		if strings.Contains(s.Text, day.Format("02.01.2006")) || strings.Contains(s.Text, day.Format("02/01/2006")) || strings.Contains(s.Text, d) {
			return d
		}
	}
	return ""
}

func cut(s string, most int) string {
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	return strings.TrimSpace(string(r[:most-1])) + "…"
}
