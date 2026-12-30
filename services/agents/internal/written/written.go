// Package written holds the rules for a document written without a template: what a
// lawyer may change in it, and what of it still rests on a source afterwards. The
// browser only sends words and their look. What a block is, our code decides.
package written

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"legalai.local/legalai/libs/go/writer"
)

// What a block is.
const (
	Sourced = "sourced" // passed the checks
	Check   = "check"   // open until a lawyer settles it
	Lawyer  = "lawyer"  // a person's own words

	NoSource = "No source was found for this."
	Gap      = "Fill in what stands between the brackets."

	mostBlocks = 1000
	mostWords  = 200_000 // characters in the whole document
	mostTitle  = 200
)

var kinds = []string{"paragraph", "heading", "numbered", "bullet"}

// ErrInvalid is a change that cannot be saved.
var ErrInvalid = errors.New("written: not a change that can be saved")

// Run is words with one look.
type Run struct {
	Text      string `json:"text"`
	Bold      bool   `json:"bold,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
}

// Source is a passage a block rests on, as the screen shows it.
type Source struct {
	Kind      writer.Kind `json:"kind"`
	PassageID string      `json:"passageId"`
	Title     string      `json:"title"`
	Citations []string    `json:"citations"`
	Decided   string      `json:"decided"`
	Paragraph int         `json:"paragraph"`
	Page      int         `json:"page"`
	Quote     string      `json:"quote"`
}

// Block is one paragraph, heading or point of a list.
type Block struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Level     int       `json:"level"`
	Runs      []Run     `json:"runs"`
	State     string    `json:"state"`
	Note      string    `json:"note"`
	Confirmed bool      `json:"confirmed"`
	Sources   []Source  `json:"sources"`
}

// New makes a paragraph the model wrote. Without a source, with a note, or with a gap
// it is for the lawyer to check.
func New(text, note string, sources []Source) Block {
	b := Block{ID: uuid.New(), Kind: "paragraph", Runs: []Run{{Text: text}}, State: Sourced, Note: note, Sources: append([]Source{}, sources...)}
	switch {
	case hasGap(text):
		b.State, b.Note = Check, withGap(note)
	case note != "":
		b.State = Check
	case len(sources) == 0:
		b.State, b.Note = Check, NoSource
	}
	return b
}

// Text is the words of a block without their look.
func (b Block) Text() string { return plain(b.Runs) }

// Open says whether a lawyer still has to settle this block.
func (b Block) Open() bool { return b.State == Check && !b.Confirmed }

// Open counts what a lawyer still has to settle.
func Open(all []Block) (n int) {
	for _, b := range all {
		if b.Open() {
			n++
		}
	}
	return n
}

// Edit is a block as the browser sends it. ID is the zero ID for a new one.
type Edit struct {
	ID        uuid.UUID
	Kind      string
	Level     int
	Runs      []Run
	Confirmed bool
}

// Apply gives the document after a save. A block with the same words keeps its
// sources, whatever its new place or look. One with other words is the lawyer's own.
// A mark stays as long as the marked words still stand, wherever they were moved,
// until the lawyer says they are right.
//
// before is the last version and first the one legalAI wrote: words that were taken
// out in one save and put back in another get their sources and marks again.
func Apply(first, before []Block, edits []Edit) ([]Block, error) {
	if len(edits) > mostBlocks {
		return nil, ErrInvalid
	}
	out, taken, size := []Block{}, map[uuid.UUID]bool{}, 0
	for _, e := range edits {
		runs, ok := clean(e.Runs)
		if !ok || !slices.Contains(kinds, e.Kind) {
			return nil, ErrInvalid
		}
		made := Block{ID: e.ID, Kind: e.Kind, Runs: runs, State: Lawyer, Sources: []Source{}}
		if e.Kind != "paragraph" {
			made.Level = min(max(e.Level, 1), 3)
		}
		text := made.Text()
		if size += utf8.RuneCountInString(text); size > mostWords {
			return nil, ErrInvalid
		}
		if made.ID == uuid.Nil || taken[made.ID] { // a new one, or a copy
			made.ID = uuid.New()
		}
		taken[made.ID] = true
		made.stand(first, before, e.ID, text)
		if made.State == Check && e.Confirmed && !hasGap(text) {
			made.Confirmed = true
		}
		out = append(out, made)
	}
	return out, nil
}

// stand works out what these words rest on, from what was there before.
func (b *Block) stand(first, before []Block, id uuid.UUID, text string) {
	if old := same(before, id, text); old != nil {
		b.State, b.Note, b.Confirmed, b.Sources = old.State, old.Note, old.Confirmed, append(b.Sources, old.Sources...)
	} else if old := same(first, id, text); old != nil {
		b.State, b.Note, b.Sources = old.State, old.Note, append(b.Sources, old.Sources...)
		b.Confirmed = b.State == Check && settled(before, text)
	} else if note := marked(before, text, nil); note != "" {
		b.State, b.Note = Check, note
	} else if note := marked(first, text, before); note != "" {
		b.State, b.Note = Check, note
	}
	if hasGap(text) && !strings.HasPrefix(b.Note, Gap) {
		b.State, b.Note = Check, withGap(b.Note)
	}
	if hasGap(text) {
		b.Confirmed = false
	}
}

// withGap is the note of words with a gap, which may have to be checked anyway.
func withGap(note string) string {
	if note == "" || note == NoSource {
		return Gap
	}
	return Gap + " " + note
}

// same finds the block these words were in: the one with this ID first, then any other.
func same(before []Block, id uuid.UUID, text string) *Block {
	if squash(text) == "" {
		return nil
	}
	found := -1
	for i, b := range before {
		if squash(b.Text()) == squash(text) && (found < 0 || b.ID == id) {
			found = i
		}
	}
	if found < 0 {
		return nil
	}
	return &before[found]
}

// marked finds words that were still to be checked inside these, or these inside
// them, so that splitting a paragraph or joining two never takes a mark away. It
// gives the note they had. What was settled in later is left alone.
func marked(before []Block, text string, later []Block) string {
	for _, b := range before {
		if !b.Open() || settled(later, text) || settled(later, b.Text()) {
			continue
		}
		if why, gap := strings.CutPrefix(b.Note, Gap); !gap {
			if holds(text, b.Text()) || holds(b.Text(), text) {
				return b.Note
			}
		} else if holds(b.Text(), text) || hasGap(text) && holds(text, b.Text()) { // a piece of it, beside the gap
			if why = strings.TrimSpace(why); why != "" {
				return why
			}
			return NoSource
		}
	}
	return ""
}

// settled says whether these words already stood in a block that nobody had to settle
// any more.
func settled(before []Block, text string) bool {
	return slices.ContainsFunc(before, func(b Block) bool {
		return !b.Open() && holds(b.Text(), text)
	})
}

// holds says whether whole contains part. Spaces do not count, because two paragraphs
// that are joined have none between them. Fewer than three words say too little to tell.
func holds(whole, part string) bool {
	bare := func(s string) string { return strings.Join(strings.Fields(s), "") }
	return len(strings.Fields(part)) >= 3 && strings.Contains(bare(whole), bare(part))
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func hasGap(text string) bool { return strings.Contains(text, "[[") || strings.Contains(text, "]]") }

func plain(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// clean joins neighbours with the same look and takes out signs that no document holds.
func clean(runs []Run) ([]Run, bool) {
	out := []Run{}
	for _, r := range runs {
		if !utf8.ValidString(r.Text) {
			return nil, false
		}
		r.Text = strings.Map(func(c rune) rune {
			if c != '\n' && c != '\t' && unicode.IsControl(c) {
				return -1
			}
			return c
		}, r.Text)
		if r.Text == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Bold == r.Bold && out[n-1].Italic == r.Italic && out[n-1].Underline == r.Underline {
			out[n-1].Text += r.Text
			continue
		}
		out = append(out, r)
	}
	return out, true
}
