// Package related uses how the files of a matter belong together to read one more
// place: when a search finds an agreement, its amendment is searched as well. A
// relation helps to find a passage and says how papers stand to each other. It is
// never a source.
package related

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"legalai.local/legalai/libs/go/writer"
)

// Relation says how one file stands to another: From changes To. Only exact ones and
// those a lawyer confirmed come here.
type Relation struct{ From, To, Kind string }

// kinds are in the order in which they matter to an answer. A paper that changes
// another can make what was found out of date, so it comes first.
var kinds = []struct{ name, says string }{
	{"changes", "changes"},
	{"replies_to", "replies to"},
	{"made_under", "is made under"},
	{"attached_to", "is attached to"},
	{"proves", "proves"},
	{"decides", "decides"},
	{"mentions", "mentions"},
}

func rank(kind string) int {
	for i, k := range kinds {
		if k.name == kind {
			return i
		}
	}
	return len(kinds)
}

// Says puts a kind in our own words.
func Says(kind string) string {
	if i := rank(kind); i < len(kinds) {
		return kinds[i].says
	}
	return "belongs to"
}

// mostNear keeps a file that everything refers to from opening the whole matter.
const mostNear = 10

// Near gives the files one step away from these, which are not among them. A file
// that changes one of them comes first, then those of the best file found.
func Near(all []Relation, files []string) []string {
	type step struct {
		file     string
		rank, at int
	}
	var steps []step
	for _, r := range all {
		for _, way := range [][2]string{{r.From, r.To}, {r.To, r.From}} {
			if at := slices.Index(files, way[1]); at >= 0 && !slices.Contains(files, way[0]) {
				steps = append(steps, step{way[0], rank(r.Kind), at})
			}
		}
	}
	slices.SortStableFunc(steps, func(a, b step) int { return cmp.Or(a.rank-b.rank, a.at-b.at) })
	var out []string
	for _, s := range steps {
		if !slices.Contains(out, s.file) && len(out) < mostNear {
			out = append(out, s.file)
		}
	}
	return out
}

// Look searches inside some files for the question asked. Changes means that they
// change a file that was found, so they count even when they use other words: an
// amendment may only say what to read in clause 2.
type Look func(files []string, most int, changes bool) ([]writer.Source, error)

// With adds passages from related files to what a search found. They take at most a
// quarter of the places that files have, and one when that is less than one. The last
// passages make way, but never the best one, and a file that the new ones belong to
// keeps one: an amendment means little without its lease. When none can be spared,
// the new ones go over the limit. When a look fails, what was found stands.
func With(all []Relation, found []writer.Source, limit int, look Look) ([]writer.Source, error) {
	var at []int // the places that files have
	var files []string
	for i, s := range found {
		if s.InFile == "" {
			continue
		}
		at = append(at, i)
		if !slices.Contains(files, s.InFile) {
			files = append(files, s.InFile)
		}
	}
	near := Near(all, files)
	if len(near) == 0 || len(at) < 2 {
		return found, nil
	}
	room := max(len(at)/4, 1)
	var change, other []string
	for _, f := range near {
		if slices.ContainsFunc(all, func(r Relation) bool { return r.Kind == "changes" && r.From == f && slices.Contains(files, r.To) }) {
			change = append(change, f)
		} else {
			other = append(other, f)
		}
	}
	var more []writer.Source
	for i, inside := range [][]string{change, other} {
		if len(inside) == 0 || len(more) >= room {
			continue
		}
		seen, err := look(inside, room-len(more), i == 0)
		if err != nil {
			return found, err
		}
		more = append(more, seen[:min(len(seen), room-len(more))]...)
	}
	return place(all, found, more, at, limit), nil
}

// place puts the new passages next to the other files, before or after the law.
func place(all []Relation, found, more []writer.Source, at []int, limit int) (out []writer.Source) {
	needed := func(i int) bool { // the only passage of a file that a new one belongs to
		if slices.ContainsFunc(found[:i], func(s writer.Source) bool { return s.InFile == found[i].InFile }) {
			return false
		}
		return slices.ContainsFunc(more, func(m writer.Source) bool {
			return slices.Contains(Near(all, []string{m.InFile}), found[i].InFile)
		})
	}
	gone := map[int]bool{}
	for k := len(at) - 1; k > 0 && len(found)-len(gone)+len(more) > max(limit, len(found)); k-- {
		if !needed(at[k]) {
			gone[at[k]] = true
		}
	}
	for i, s := range found {
		if !gone[i] {
			out = append(out, s)
		}
		if i == at[len(at)-1] {
			out = append(out, more...)
		}
	}
	return out
}

// Told says how the files behind these passages belong together, by their labels: a
// file's name is not ours, so it is not repeated. Empty when they don't.
func Told(all []Relation, found []writer.Source) string {
	labels := map[string][]string{}
	for i, s := range found {
		if s.InFile != "" {
			labels[s.InFile] = append(labels[s.InFile], fmt.Sprintf("S%d", i+1))
		}
	}
	var lines []string
	changes := false
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b Relation) int { return rank(a.Kind) - rank(b.Kind) })
	for _, r := range all {
		from, to := labels[r.From], labels[r.To]
		if len(from) == 0 || len(to) == 0 || r.From == r.To {
			continue
		}
		line := strings.Join(from, ", ") + " " + Says(r.Kind) + " " + strings.Join(to, ", ") + "."
		if r.Kind == "changes" {
			line += " On a point where they differ, " + from[0] + " holds from the day it gives."
			changes = true
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	out := "How the documents belong together. This note is for you alone: it is not a source, and the answer never mentions it.\n" + strings.Join(lines, "\n") + "\n"
	if changes {
		out += "Answer with what holds now and from what day. Give the earlier position only as the earlier one.\n"
	}
	return out
}

// Changed is the reason to look first at a paragraph that rests on a paper without
// what changes it.
const Changed = "Another paper changes the one this comes from. Check whether the figure still holds."

var figure = regexp.MustCompile(`\d`)

// Outdated says whether a figure may no longer hold: it rests on a paper that another
// one changes, and that other one was read and is not among the paragraph's sources.
func Outdated(all []Relation, text string, used, read []writer.Source) bool {
	from := func(sources []writer.Source, file string) bool {
		return slices.ContainsFunc(sources, func(s writer.Source) bool { return s.InFile == file })
	}
	return figure.MatchString(text) && slices.ContainsFunc(all, func(r Relation) bool {
		return r.Kind == "changes" && from(used, r.To) && from(read, r.From) && !from(used, r.From)
	})
}
