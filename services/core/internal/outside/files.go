package outside

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	longRun = 6  // words in a row, as they stand in a file, are the file's own words
	longLaw = 11 // but the law's words are everybody's, so a run that names an Act may be longer
)

var (
	word   = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)
	theLaw = map[string]bool{"act": true, "code": true, "sanhita": true, "adhiniyam": true, "constitution": true, "rules": true, "ordinance": true}
	// Always written with a capital, and nobody's name.
	proper = func() map[string]bool {
		out := map[string]bool{}
		for w := range strings.FieldsSeq(`act acts code section sections article order rule rules schedule chapter constitution sanhita adhiniyam nyaya nagarik suraksha sakshya bharatiya penal
			criminal civil procedure evidence contract contracts arbitration conciliation negotiable instruments instrument companies company insolvency bankruptcy limitation registration transfer
			specific relief consumer protection income tax goods services customs excise motor vehicles rent control succession marriage hindu muslim christian special family domestic violence
			copyright trademark trademarks marks patents patent designs information right education labour labor factories wages gratuity provident employees compensation disputes
			judge justice judgment decree plaintiff defendant petitioner respondent appellant complainant accused magistrate sessions tribunal registrar advocate counsel affidavit notice
			english hindi monday tuesday wednesday thursday friday saturday sunday gst sebi rbi cheque invoice agreement deed lease loan mortgage appeal petition suit writ`) {
			out[w] = true
		}
		return out
	}()
)

func low(all []string) []string {
	out := make([]string, len(all))
	for i, w := range all {
		out[i] = strings.ToLower(w)
	}
	return out
}

// Copied finds long runs of words in a search that stand in the files just so.
func Copied(search string, files []string) (out []string) {
	asked := low(word.FindAllString(search, -1))
	if len(asked) < longRun {
		return nil
	}
	taken := make([]int, len(asked)) // the longest run that begins at each word
	for _, f := range files {
		text := low(word.FindAllString(plain(f), -1))
		for i := range asked {
			for j := range text {
				n := 0
				for i+n < len(asked) && j+n < len(text) && asked[i+n] == text[j+n] {
					n++
				}
				taken[i] = max(taken[i], n)
			}
		}
	}
	for i := 0; i < len(asked); i++ {
		run := asked[i : i+taken[i]]
		least := longRun
		if slices.ContainsFunc(run, func(w string) bool { return theLaw[w] }) {
			least = longLaw
		}
		if len(run) >= least {
			out = append(out, strings.Join(run, " "))
			i += len(run) - 1
		}
	}
	return out
}

// NamesIn finds words of a search that the files write only as a name: with a capital
// inside a sentence, and nowhere without one. So a name is found that nobody entered
// in the matter's details, also when the search writes it small.
func NamesIn(search string, files []string) (out []string) {
	known := inFiles(files)
	for _, w := range word.FindAllString(search, -1) {
		small := strings.ToLower(w)
		if utf8.RuneCountInString(w) < 3 || common[small] || proper[small] || slices.Contains(out, small) || strings.ContainsFunc(w, unicode.IsNumber) {
			continue
		}
		if known.names[small] || !known.ordinary[small] && slices.ContainsFunc(slices.Collect(maps.Keys(known.names)), func(name string) bool { return near(small, name) }) {
			out = append(out, small)
		}
	}
	return out
}

type written struct{ names, ordinary map[string]bool }

var (
	address = regexp.MustCompile(`\S*@\S*|https?\S+|www\.\S+`)
	// How a paper introduces a person, also at the start of a line or in capitals.
	person = regexp.MustCompile(`(\p{Lu}[\p{L}\p{M}]+)(?:[ \t]+(\p{Lu}[\p{L}\p{M}]+))?(?:[ \t]+(\p{Lu}[\p{L}\p{M}]+))?[ \t]*,?[ \t]*(?i:\(?\s*(?:aged|age)\b|[sdwc]/o\b|r/o\b|(?:son|daughter|wife|widow) of\b|residing\b|resident of\b|deposed\b|\(?(?:pw|dw|cw)[\s.-]*\d)`)
)

// inFiles sorts the words of the files: those that are only ever written as a name, and
// those that are also ordinary words.
func inFiles(files []string) written {
	out := written{map[string]bool{}, map[string]bool{}}
	for _, f := range files {
		f = address.ReplaceAllString(plain(f), " ")
		before := 0
		for _, at := range word.FindAllStringIndex(f, -1) {
			w := f[at[0]:at[1]]
			small := strings.ToLower(w)
			switch first, _ := utf8.DecodeRuneInString(w); {
			case !unicode.IsUpper(first):
				out.ordinary[small] = true
			case before > 0 && w != strings.ToUpper(w):
				// The first word of a sentence or a line has a capital anyway, and a heading all of them.
				if gap := f[before:at[0]]; !strings.ContainsAny(gap, "\n?!:") && (!strings.Contains(gap, ".") || title(f[:before])) {
					out.names[small] = true
				}
			}
			before = at[1]
		}
		for _, m := range person.FindAllStringSubmatch(f, -1) {
			for _, w := range m[1:] {
				if w != "" {
					out.names[strings.ToLower(w)] = true
				}
			}
		}
	}
	for w := range out.names {
		if out.ordinary[w] || common[w] || proper[w] || utf8.RuneCountInString(w) < 3 {
			delete(out.names, w)
		}
	}
	return out
}

// title says whether the text ends with a form of address, so that the dot after it ends no sentence.
func title(before string) bool {
	all := word.FindAllString(before[max(0, len(before)-12):], -1)
	return len(all) > 0 && slices.Contains([]string{"mr", "mrs", "ms", "dr", "shri", "smt", "m", "s", "adv", "no"}, strings.ToLower(all[len(all)-1]))
}
