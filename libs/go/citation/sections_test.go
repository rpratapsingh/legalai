package citation

import (
	"fmt"
	"testing"
)

func TestSections(t *testing.T) {
	for in, want := range map[string]string{
		"Section 138 of the Act": "[138]", "s. 138": "[138]", "u/s 138": "[138]", "ss. 396 and 302/149": "[302 396]",
		"Section 4(6)(a)": "[4]", "Sections 14, 19 and 21": "[14 19 21]", "section 498A": "[498A]", "Article 226": "[226]",
		"in 1989 he paid 500": "[]", "this 45": "[]",
	} {
		if got := fmt.Sprint(Sections(in)); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
