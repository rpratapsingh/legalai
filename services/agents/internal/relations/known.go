package relations

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/quote"
)

// Known is what is known of a matter's files and how they belong together. It
// answers whether a paper that someone misses is perhaps among them.
type Known struct {
	files  map[string]*paper
	joined []joined
}

// joined is a relation as it was saved.
type joined struct{ from, to, state, in, passage, quote string }

// Place is where a file names a paper.
type Place struct{ File, Passage, Quote string }

// Know reads it with the caller's own sight of the matter.
func Know(ctx context.Context, tx pgx.Tx, matter uuid.UUID) (*Known, error) {
	k := &Known{files: map[string]*paper{}}
	rows, err := tx.Query(ctx, `SELECT file_id::text, paper, coalesce(day::text,''), numbers, parties FROM agents.relation_files WHERE matter_id=$1`, matter)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*paper, error) {
		p := &paper{}
		return p, row.Scan(&p.id, &p.kind, &p.day, &p.numbers, &p.parties)
	})
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		k.files[p.id] = p
	}
	rows, err = tx.Query(ctx, `SELECT from_file::text, to_file::text, state, coalesce(in_file::text,''), coalesce(passage_id::text,''), quote FROM agents.file_relations WHERE matter_id=$1 ORDER BY id`, matter)
	if err != nil {
		return nil, err
	}
	k.joined, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (j joined, err error) {
		return j, row.Scan(&j.from, &j.to, &j.state, &j.in, &j.passage, &j.quote)
	})
	return k, err
}

// other gives the file at the far end of a relation, or nothing when file is at
// neither end.
func (j joined) other(file string) string {
	switch file {
	case j.from:
		return j.to
	case j.to:
		return j.from
	}
	return ""
}

// wanted reads from a title and the words of a file which paper is meant. The
// title says it best. Of the words only what names the same kind of paper counts,
// because one sentence often names two.
func wanted(title string, words []string) (kind string, out []spotted) {
	kind = PaperOf(title)
	if out = spot(title); len(out) > 0 {
		return cmp.Or(kind, out[0].paper), out
	}
	for _, w := range words {
		for _, s := range spot(w) {
			if kind != "" && familyOf(s.paper) == familyOf(kind) {
				out = append(out, s)
			}
		}
	}
	return kind, out
}

// is says whether a file is the kind of paper and bears the number or day named.
func (p *paper) is(s spotted) bool {
	number, day := p.hasNumber(s.number), s.day != "" && p.day == s.day
	otherNumber := s.number != "" && len(p.numbers) > 0 && !number
	otherDay := s.day != "" && p.day != "" && !day
	return familyOf(p.kind) == familyOf(s.paper) && (number && !otherDay || day && !otherNumber)
}

// Here says whether the paper that a file names is in the matter for certain: an
// exact relation, or one a lawyer confirmed, joins the two files, and the file at
// its other end is that kind of paper, named in the same words or by its own
// number or day. Files not in the matter now do not count.
func (k *Known) Here(title string, at Place, inMatter func(file string) bool) bool {
	kind, named := wanted(title, []string{at.Quote})
	return kind != "" && slices.ContainsFunc(k.joined, func(j joined) bool {
		p := k.files[j.other(at.File)]
		if p == nil || j.state != "exact" && j.state != "confirmed" || familyOf(p.kind) != familyOf(kind) || !inMatter(p.id) {
			return false
		}
		same := slices.DeleteFunc(slices.Clone(named), func(s spotted) bool { return familyOf(s.paper) != familyOf(kind) })
		if len(same) > 0 { // two papers of one kind are not both here because one of them is
			return !slices.ContainsFunc(same, func(s spotted) bool { return !p.is(s) })
		}
		return p.kind == kind && j.names(at)
	})
}

// names says whether a relation rests on the same words.
func (j joined) names(at Place) bool {
	return j.quote != "" && j.in == at.File && j.passage == at.Passage && (quote.In(j.quote, at.Quote) || quote.In(at.Quote, j.quote))
}

// mostMayBe keeps the choice short.
const mostMayBe = 3

// MayBe gives files that a missing paper may be, the likeliest first. It is only
// a suggestion: a day or a number with the right kind of paper is enough, or a
// relation that rests on the same words. Two files that a lawyer said are not
// related are never suggested for each other.
func (k *Known) MayBe(title string, places []Place) (out []string) {
	words := make([]string, 0, len(places))
	for _, at := range places {
		words = append(words, at.Quote)
	}
	kind, named := wanted(title, words)
	score := map[string]int{}
	for id, p := range k.files {
		if slices.ContainsFunc(places, func(at Place) bool { return at.File == id }) || k.apart(id, places) {
			continue
		}
		for _, s := range named {
			if p.is(s) {
				score[id] = max(score[id], 1)
				if p.kind == s.paper {
					score[id] = 2
				}
			}
		}
		if score[id] > 0 || kind == "" || familyOf(p.kind) != familyOf(kind) || len(named) > 0 {
			continue
		}
		for _, j := range k.joined {
			for _, at := range places {
				if j.other(at.File) == id && j.names(at) {
					score[id] = 3
				}
			}
		}
	}
	for id := range score {
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(score[b]-score[a], cmp.Compare(a, b)) })
	return out[:min(len(out), mostMayBe)]
}

// apart says whether a lawyer parted two files, and nothing joins them in another way.
func (k *Known) apart(file string, places []Place) bool {
	parted := false
	for _, j := range k.joined {
		if slices.ContainsFunc(places, func(at Place) bool { return at.File != "" && j.other(at.File) == file }) {
			if j.state != "dismissed" {
				return false
			}
			parted = true
		}
	}
	return parted
}
