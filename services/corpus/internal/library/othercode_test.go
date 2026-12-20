package library

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"legalai.local/legalai/services/corpus/internal/codes"
)

func TestASearchLooksInBothCodes(t *testing.T) {
	ctx := context.Background()
	l := &Library{DB: corpusDB(t)}
	if got, err := l.otherCode(ctx, "section 420 IPC"); err != nil || len(got) != 0 {
		t.Fatalf("without a table the search goes on as before: %+v %v", got, err)
	}
	at := func(s string) *codes.Place { p, _ := codes.ParsePlace(s); return &p }
	pair := codes.Pair{Changeover: time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC), Rule: "A rule.", RuleSource: "BNS section 358",
		Old:  codes.Code{Code: "IPC", Title: "Old", URL: "https://old.example", SHA256: "x", Sections: []codes.Section{{Number: "415", Page: 1}, {Number: "420", Page: 2}, {Number: "497", Page: 3}}},
		New:  codes.Code{Code: "BNS", Title: "New", URL: "https://new.example", SHA256: "y", Sections: []codes.Section{{Number: "318", Page: 1}}},
		Rows: []codes.Row{{Old: at("415"), New: at("318(1)"), Kind: codes.Merged, Topic: "Cheating"}, {Old: at("420"), New: at("318(4)"), Kind: codes.Merged, Topic: "Cheating to obtain property"}, {Old: at("497"), Kind: codes.Dropped, Topic: "Adultery"}}}
	if err := pair.Check(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.LoadCodes(ctx, []codes.Pair{pair}); err != nil {
		t.Fatal(err)
	}
	query := func(q string) (string, string) {
		t.Helper()
		also, err := l.otherCode(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(keywordQuery(q, also))
		return string(b), also.meaning()
	}
	words, meaning := query("Is 420 IPC bailable?")
	if !strings.Contains(words, `{"sections":["420"]}`) || !strings.Contains(words, `{"sections":["318"]}`) || !strings.Contains(words, "Nyaya Sanhita") {
		t.Errorf("old to new: %s", words)
	}
	if !strings.Contains(meaning, "318 BNS") || !strings.Contains(meaning, "Cheating to obtain property") {
		t.Errorf("the search by meaning gets %q", meaning)
	}
	if words, _ = query("section 318(4) of the BNS"); !strings.Contains(words, `"415"`) || !strings.Contains(words, `"420"`) || !strings.Contains(words, "Penal Code") {
		t.Errorf("new to old: %s", words)
	}
	for _, q := range []string{"section 497 IPC", "section 420 of the Companies Act", "what is cheating?"} {
		if also, err := l.otherCode(ctx, q); err != nil || len(also) != 0 || also.meaning() != "" {
			t.Errorf("%q widened the search: %+v %v", q, also, err)
		}
	}
}
