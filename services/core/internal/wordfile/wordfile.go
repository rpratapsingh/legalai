// Package wordfile finds the way around a Word file that ingest has read: which
// paragraph an edit belongs to, and which sections a template would have.
package wordfile

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
)

const mostPages = 200 // of answers, so a strange file cannot keep us asking

// Read fetches every paragraph. An outcome other than "done" has no paragraphs.
func Read(ctx context.Context, word ipb.WordServiceClient, matter, document uuid.UUID) ([]*ipb.WordParagraph, ipb.WordOutcome, error) {
	var out []*ipb.WordParagraph
	from := int32(1)
	for range mostPages {
		r, err := word.ReadParagraphs(ctx, &ipb.ReadParagraphsRequest{MatterId: matter.String(), FileId: document.String(), From: from})
		if err != nil {
			return nil, 0, err
		}
		if r.Outcome != ipb.WordOutcome_WORD_OUTCOME_DONE {
			return nil, r.Outcome, nil
		}
		out = append(out, r.Paragraphs...)
		if r.Next <= from {
			return out, r.Outcome, nil
		}
		from = r.Next
	}
	return nil, ipb.WordOutcome_WORD_OUTCOME_TOO_BIG, nil
}

// Find says which paragraph holds these words, and how they are written there:
// the text that was reviewed may have other spaces than the file. They must stand
// in the body exactly once, or we could change the wrong place.
func Find(all []*ipb.WordParagraph, old string) (*ipb.WordParagraph, string, ipb.WordReason) {
	want := strings.Join(strings.Fields(old), " ")
	if want == "" {
		return nil, "", ipb.WordReason_WORD_REASON_NOT_FOUND
	}
	var at *ipb.WordParagraph
	exact, elsewhere := "", false
	for _, p := range all {
		text, places := squash(p.Text)
		i := strings.Index(text, want)
		if i < 0 {
			continue
		}
		if p.Place != ipb.WordPlace_WORD_PLACE_BODY {
			elsewhere = true
			continue
		}
		if at != nil || strings.Contains(text[i+1:], want) {
			return nil, "", ipb.WordReason_WORD_REASON_REPEATED
		}
		last := i + len(want) - 1
		_, size := utf8.DecodeRuneInString(p.Text[places[last]:])
		for !utf8.RuneStart(p.Text[places[last]]) {
			last--
			_, size = utf8.DecodeRuneInString(p.Text[places[last]:])
		}
		at, exact = p, p.Text[places[i]:places[last]+size]
	}
	switch {
	case at == nil && elsewhere:
		return nil, "", ipb.WordReason_WORD_REASON_NOT_BODY
	case at == nil:
		return nil, "", ipb.WordReason_WORD_REASON_NOT_FOUND
	case at.Changed:
		return nil, "", ipb.WordReason_WORD_REASON_ALREADY_CHANGED
	}
	return at, exact, ipb.WordReason_WORD_REASON_UNSPECIFIED
}

// squash makes every run of spaces one space, and says where each byte came from.
func squash(s string) (string, []int) {
	var b strings.Builder
	var from []int
	space := false
	for i, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				from = append(from, i)
			}
			space = true
			continue
		}
		space = false
		n := utf8.RuneLen(r)
		if r == utf8.RuneError {
			_, n = utf8.DecodeRuneInString(s[i:])
		}
		b.WriteString(s[i : i+n])
		for k := range n {
			from = append(from, i+k)
		}
	}
	return b.String(), from
}

var numbered = regexp.MustCompile(`^\s*(\(?([0-9]{1,3}|[a-z]|[ivx]{1,5})[.)]|[0-9]{1,3}(\.[0-9]{1,3})+[.)]?)\s`)

// Last is where new clauses go: after the last numbered paragraph, so they come
// before the signatures. Without any numbers it is the last one that says something.
func Last(all []*ipb.WordParagraph) *ipb.WordParagraph {
	var last, clause *ipb.WordParagraph
	for _, p := range all {
		if p.Place != ipb.WordPlace_WORD_PLACE_BODY || p.InTable || p.Changed || p.Hidden || strings.TrimSpace(p.Text) == "" {
			continue
		}
		last = p
		if p.ListLevel > 0 || p.Label != "" || numbered.MatchString(p.Text) {
			clause = p
		}
	}
	if clause != nil {
		return clause
	}
	return last
}

// Section is one part of a template.
type Section struct{ Heading, Text string }

const (
	longHeading = 200
	longText    = 20000 // letters, as the library allows
)

// Sections cuts the body at its headings. Hidden text is left out, since the
// person who brings the file in would not see it in Word.
func Sections(all []*ipb.WordParagraph) []Section {
	var out []Section
	var lines []string
	heading, size, part := "", 0, 1
	end := func(whole bool) {
		text := strings.Join(lines, "\n")
		if text != "" {
			name := heading
			if name == "" {
				name = "Opening"
			}
			if part > 1 {
				name = cut(name, longHeading-12) + " (continued)"
			}
			out = append(out, Section{cut(name, longHeading), text})
			lines, size, part = nil, 0, part+1
		}
		if whole {
			part = 1
		}
	}
	for _, p := range all {
		words := shown(p)
		if words == "" {
			continue
		}
		if p.Heading > 0 {
			words = strings.Join(strings.Fields(words), " ")
			empty := len(lines) == 0 && part == 1 && heading != ""
			end(true)
			if empty { // a title straight above another heading
				words = heading + ": " + words
			}
			heading = words
			continue
		}
		for _, piece := range pieces(words) {
			n := utf8.RuneCountInString(piece) + 1
			if size+n > longText {
				end(false)
			}
			lines, size = append(lines, piece), size+n
		}
	}
	if len(lines) == 0 && part == 1 && heading != "" { // it ends with a bare heading
		lines = []string{heading}
	}
	end(true)
	return out
}

// shown gives the words of a paragraph of the body as the person sees them in Word, with
// its number. Hidden text gives nothing.
func shown(p *ipb.WordParagraph) string {
	if p.Place != ipb.WordPlace_WORD_PLACE_BODY || p.Hidden {
		return ""
	}
	words := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, strings.ReplaceAll(p.Text, "\r", "\n")))
	if words != "" && p.Label != "" {
		words = p.Label + " " + words
	}
	return words
}

// Lines gives the body as lines of text, in order.
func Lines(all []*ipb.WordParagraph) (out []string) {
	for _, p := range all {
		if words := shown(p); words != "" {
			out = append(out, strings.Split(words, "\n")...)
		}
	}
	return out
}

func pieces(s string) (out []string) {
	r := []rune(s)
	for len(r) > longText-1 {
		out, r = append(out, string(r[:longText-1])), r[longText-1:]
	}
	return append(out, string(r))
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return strings.TrimSpace(string(r[:most]))
	}
	return s
}
