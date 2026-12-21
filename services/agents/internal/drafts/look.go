package drafts

import (
	"strings"
	"unicode"

	"legalai.local/legalai/services/agents/internal/doubt"
)

// look says why a lawyer should check a filled gap first, or nothing.
func look(gap, value, source, quoted string, all []string) string {
	about, digits := doubt.About(gap), strings.ContainsFunc(value, unicode.IsDigit)
	switch {
	case doubt.Differs(about, value, all...):
		return strings.Replace(doubt.Another, "The file gives", "The files give", 1)
	case strings.Contains(strings.ToLower(gap), "address") && !digits && len(strings.Fields(value)) < 5:
		return doubt.Part
	case digits && !doubt.Speaks(about, source, quoted):
		return doubt.Far
	}
	return ""
}
