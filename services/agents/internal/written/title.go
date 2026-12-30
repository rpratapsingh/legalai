package written

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	order  = regexp.MustCompile(`(?i)^(?:(?:can|could|would) you |please |kindly |now )*(?:draft|write|prepare|compose|draw up|make)\s+(?:me |us )?(?:an? |the |our )?`)
	asFile = regexp.MustCompile(`(?i)[\s,]*\b(?:as|in|into) (?:an? )?(?:word|docx)(?: (?:file|document|format))?\b|[\s,]*\bwithout (?:an? |any )?templates?\b`)
)

// Title names a document after what was asked for, since the lawyer's own words say
// it best: "Write a letter to the supplier as a Word file" gives "Letter to the
// supplier". The lawyer can change it.
func Title(asked string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(asked), "\n")
	first = squash(asFile.ReplaceAllString(first, ""))
	first = strings.TrimSpace(order.ReplaceAllString(first, ""))
	if end := strings.IndexAny(first, ".?!"); end > 10 {
		first = first[:end]
	}
	first = strings.TrimRight(first, " .,;:?!")
	all := []rune(first)
	if len(all) > 80 {
		cut := string(all[:80])
		if at := strings.LastIndex(cut, " "); at > 40 {
			cut = cut[:at]
		}
		all = []rune(strings.TrimRight(cut, " .,;:") + "…")
	}
	if len(all) == 0 {
		return "Document"
	}
	all[0] = unicode.ToUpper(all[0])
	return string(all)
}

// CleanTitle is a title a lawyer gave: one line, neither empty nor too long.
func CleanTitle(title string) (string, error) {
	runs, ok := clean([]Run{{Text: title}})
	title = squash(plain(runs))
	if !ok || title == "" || len([]rune(title)) > mostTitle {
		return "", ErrInvalid
	}
	return title, nil
}
