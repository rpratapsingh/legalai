package lookup

import (
	"slices"
	"strings"
	"testing"
)

func TestPatterns(t *testing.T) {
	got, ok := Patterns(`  Loom 100% a_b c\d `)
	if want := []string{`%Loom%`, `%100\%%`, `%a\_b%`, `%c\\d%`}; !ok || !slices.Equal(got, want) {
		t.Errorf("got %q %v", got, ok)
	}
	for _, bad := range []string{"", " x ", strings.Repeat("a", 201), "a\x00b"} {
		if _, ok := Patterns(bad); ok {
			t.Errorf("%q should not be looked for", bad)
		}
	}
	if many, _ := Patterns(strings.Repeat("ab ", 20)); len(many) != mostWords {
		t.Errorf("%d words", len(many))
	}
}
