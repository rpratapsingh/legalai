// Package ownwords keeps one person's skills and preferences from their colleagues.
// The record of model calls shows a matter's owners and editors what was sent, so these
// words are marked in a prompt. The gateway keeps the marks in the record and takes them
// out before the model reads the prompt. Whoever shows a call cuts the marked words out
// for everyone but the person who asked.
package ownwords

import (
	"encoding/json"
	"regexp"
	"strings"
)

const (
	begins = "{{own words}}"
	ends   = "{{end of own words}}"
	hidden = "[Only the person who asked can read this part: their own skill or preferences.]"
	// Shorter words than this are too common to look for where they are not marked.
	enough = 12
)

var (
	parts = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(begins) + `(.*?)(?:` + regexp.QuoteMeta(ends) + `|$)`)
	marks = strings.NewReplacer(begins, "", ends, "")
)

// Mark marks words that only the person who asked may read.
func Mark(words string) string {
	if words == "" {
		return ""
	}
	return begins + marks.Replace(words) + ends
}

// Plain is a prompt without the marks, as the model and the person who asked read it.
func Plain(prompt string) string { return marks.Replace(prompt) }

// Hide cuts the marked words out of everything in a call, and the same words again where
// the model repeated them. A value is what encoding/json reads, or a list of such values.
func Hide(call any) any {
	var found []string
	each(call, func(s string) string {
		for _, p := range parts.FindAllStringSubmatch(s, -1) {
			if len(p[1]) < enough {
				continue
			}
			found = append(found, p[1])
			// The input of a tool call is JSON inside a text.
			if b, err := json.Marshal(p[1]); err == nil {
				found = append(found, strings.Trim(string(b), `"`))
			}
		}
		return s
	})
	return each(call, func(s string) string {
		s = parts.ReplaceAllLiteralString(s, hidden)
		for _, f := range found {
			s = strings.ReplaceAll(s, f, hidden)
		}
		return s
	})
}

// each puts every text in a value through fn.
func each(v any, fn func(string) string) any {
	switch v := v.(type) {
	case string:
		return fn(v)
	case []any:
		for i := range v {
			v[i] = each(v[i], fn)
		}
	case []map[string]any:
		for i := range v {
			each(v[i], fn)
		}
	case map[string]any:
		for k := range v {
			v[k] = each(v[k], fn)
		}
	}
	return v
}
