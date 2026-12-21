package dates

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// simplify writes Devanagari numerals as 0 to 9 and removes spelling
// differences that mean nothing (the dot below a letter, the two nasal signs,
// invisible joiners). place[i] says where byte i was in the text as written.
func simplify(text string) (plain string, place []int) {
	var b strings.Builder
	b.Grow(len(text))
	place = make([]int, 0, len(text)+1)
	for at := 0; at < len(text); {
		r, n := utf8.DecodeRuneInString(text[at:])
		word := text[at : at+n]
		switch {
		case r >= '०' && r <= '९':
			word = string('0' + r - '०')
		case r == '\u093c' || r == '\u200c' || r == '\u200d':
			word = ""
		case r == '\u0901':
			word = "\u0902"
		case r >= '\u0958' && r <= '\u095f': // one sign for a letter and its dot
			word = string([]rune("कखगजडढफय")[r-'\u0958'])
		}
		b.WriteString(word)
		for range len(word) {
			place = append(place, at)
		}
		at += n
	}
	return b.String(), append(place, len(text))
}

var hindiMonth = map[string]int{
	"जनवरी": 1, "फरवरी": 2, "मार्च": 3, "अप्रैल": 4, "अप्रेल": 4, "मई": 5, "जून": 6, "जुलाई": 7, "अगस्त": 8,
	"सितंबर": 9, "सितम्बर": 9, "अक्टूबर": 10, "अक्तूबर": 10, "अक्टुबर": 10, "नवंबर": 11, "नवम्बर": 11, "दिसंबर": 12, "दिसम्बर": 12,
}

var hindiMonths = "(" + anyOf(hindiMonth) + ")"

// hindiNumber is written the way simplify leaves it.
var hindiNumber = map[string]int{
	"एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पांच": 5, "छह": 6, "छः": 6, "छ:": 6, "छे": 6, "सात": 7, "आठ": 8, "नौ": 9, "दस": 10,
	"ग्यारह": 11, "बारह": 12, "तेरह": 13, "चौदह": 14, "पंद्रह": 15, "पन्द्रह": 15, "पंन्द्रह": 15, "सोलह": 16, "सत्रह": 17, "सतरह": 17, "अठारह": 18, "अट्ठारह": 18, "उन्नीस": 19, "बीस": 20,
	"इक्कीस": 21, "बाईस": 22, "बाइस": 22, "तेईस": 23, "तेइस": 23, "चौबीस": 24, "पच्चीस": 25, "छब्बीस": 26, "सत्ताईस": 27, "सत्ताइस": 27, "अट्ठाईस": 28, "अट्ठाइस": 28, "अठ्ठाईस": 28, "उनतीस": 29, "तीस": 30,
	"इकतीस": 31, "इकत्तीस": 31, "बत्तीस": 32, "तैंतीस": 33, "चौंतीस": 34, "पैंतीस": 35, "छत्तीस": 36, "सैंतीस": 37, "अडतीस": 38, "उनतालीस": 39, "चालीस": 40,
	"इकतालीस": 41, "बयालीस": 42, "तैंतालीस": 43, "चौवालीस": 44, "चवालीस": 44, "पैंतालीस": 45, "छियालीस": 46, "सैंतालीस": 47, "अडतालीस": 48, "उनचास": 49, "पचास": 50,
	"इक्यावन": 51, "बावन": 52, "तिरपन": 53, "तिरेपन": 53, "चौवन": 54, "पचपन": 55, "छप्पन": 56, "सत्तावन": 57, "अट्ठावन": 58, "अठावन": 58, "उनसठ": 59, "साठ": 60,
	"इकसठ": 61, "बासठ": 62, "तिरसठ": 63, "तिरेसठ": 63, "चौंसठ": 64, "चौसठ": 64, "पैंसठ": 65, "छियासठ": 66, "सडसठ": 67, "अडसठ": 68, "उनहत्तर": 69, "सत्तर": 70,
	"इकहत्तर": 71, "बहत्तर": 72, "तिहत्तर": 73, "चौहत्तर": 74, "पचहत्तर": 75, "पिचहत्तर": 75, "छिहत्तर": 76, "सतहत्तर": 77, "अठहत्तर": 78, "उनासी": 79, "उन्यासी": 79, "अस्सी": 80,
	"इक्यासी": 81, "बयासी": 82, "तिरासी": 83, "चौरासी": 84, "पचासी": 85, "छियासी": 86, "सत्तासी": 87, "सतासी": 87, "अट्ठासी": 88, "अठासी": 88, "नवासी": 89, "नब्बे": 90,
	"इक्यानवे": 91, "बानवे": 92, "तिरानवे": 93, "चौरानवे": 94, "पचानवे": 95, "पंचानवे": 95, "छियानवे": 96, "सत्तानवे": 97, "सतानवे": 97, "अट्ठानवे": 98, "अठानवे": 98, "निन्यानवे": 99,
}

// anyOf lists words for a pattern, the longest first.
func anyOf(words map[string]int) string {
	all := slices.SortedFunc(maps.Keys(words), func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	for i := range all {
		all[i] = regexp.QuoteMeta(all[i])
	}
	return strings.Join(all, "|")
}

// inWord says whether a place begins or ends inside a longer Hindi word. The
// ordinary word boundary of a pattern knows only English letters.
func inWord(text string, from, to int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:from])
	first, _ := utf8.DecodeRuneInString(text[from:])
	last, _ := utf8.DecodeLastRuneInString(text[:to])
	after, _ := utf8.DecodeRuneInString(text[to:])
	hindi := func(a, b rune) bool { return unicode.Is(unicode.Devanagari, a) && unicode.Is(unicode.Devanagari, b) }
	return hindi(before, first) || hindi(last, after)
}
