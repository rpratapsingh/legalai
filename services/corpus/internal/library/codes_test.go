package library

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	grpc "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/corpus/internal/codes"
	"legalai.local/legalai/services/corpus/migrations"
)

func TestNamedSections(t *testing.T) {
	for in, want := range map[string]string{
		"302": "[302]", "s. 302": "[302]", "u/s 302": "[302]", "302/34 IPC": "[34 302]", "376(3)": "[376]", "376DA": "[376DA]",
		"171-I": "[171I]", "Section 105-I": "[105I]", "498A, 406 and 34": "[34 406 498A]", "ss. 9 and 10": "[9 10]", "murder": "[]", "": "[]",
	} {
		if got := fmt.Sprint(namedSections(in)); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}

func codePair() codes.Pair {
	at := func(s string) *codes.Place {
		p, err := codes.ParsePlace(s)
		if err != nil {
			panic(err)
		}
		return &p
	}
	list := func(numbers ...string) (out []codes.Section) {
		for i, n := range numbers {
			out = append(out, codes.Section{Number: n, Page: i + 1})
		}
		return out
	}
	return codes.Pair{
		Changeover: time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC), Rule: "Older offences stay under the old code.", RuleSource: "NEW section 6",
		Old: codes.Code{Code: "OLD", Title: "Old", URL: "https://old.example", SHA256: "x", Sections: list("1", "2", "3", "4", "4A", "5")},
		New: codes.Code{Code: "NEW", Title: "New", URL: "https://new.example", SHA256: "y", Sections: list("1", "2", "3", "4", "5", "6")},
		Rows: []codes.Row{
			{Old: at("1"), New: at("1"), Kind: codes.Same, Topic: "name"},
			{Old: at("2"), New: at("2"), Kind: codes.Changed, Topic: "theft", Note: "Longer term."},
			{Old: at("3"), New: at("3"), Kind: codes.Split, Topic: "hurt"},
			{Old: at("3"), New: at("4"), Kind: codes.Split, Topic: "hurt"},
			{Old: at("4"), New: at("5(1)"), Kind: codes.Merged, Topic: "cheating"},
			{Old: at("4A"), New: at("5(2)"), Kind: codes.Merged, Topic: "cheating"},
			{Old: at("5"), Kind: codes.Dropped, Topic: "gone"},
			{New: at("6"), Kind: codes.New, Topic: "repeal"},
		},
	}
}

func corpusDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	_, app := testdb.New(t, "app_corpus", migrations.FS)
	db, err := pgxpool.New(context.Background(), app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func TestCodesFromLoadToReview(t *testing.T) {
	ctx := context.Background()
	l := &Library{DB: corpusDB(t)}
	if _, _, err := l.Counterparts(ctx, "OLD", "1"); err != ErrNoCode {
		t.Fatalf("nothing is loaded yet: %v", err)
	}
	load := func(p codes.Pair) (LoadedCodes, error) {
		t.Helper()
		if err := p.Check(); err != nil {
			t.Fatal(err)
		}
		return l.LoadCodes(ctx, []codes.Pair{p})
	}
	if c, err := load(codePair()); err != nil || c != (LoadedCodes{Codes: 2, Sections: 12, Rows: 8, Open: 8}) {
		t.Fatalf("%+v %v", c, err)
	}
	look := func(code, section string) SectionCounterparts {
		t.Helper()
		_, found, err := l.Counterparts(ctx, code, section)
		if err != nil || len(found) != 1 {
			t.Fatalf("%v %v", found, err)
		}
		return found[0]
	}
	show := func(s SectionCounterparts) string {
		var out []string
		for _, f := range s.Found {
			if f.Confirmed {
				t.Errorf("nobody reviewed %+v", f)
			}
			out = append(out, f.Kind+":"+f.Old+">"+f.New)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct{ code, section, want string }{
		{"OLD", "1", "same:1>1"}, {"old", "2", "changed:2>2"}, {"OLD", "3", "split:3>3 split:3>4"}, {"OLD", "4", "merged:4>5(1)"},
		{"OLD", "4A", "merged:4A>5(2)"}, {"OLD", "5", "dropped:5>"}, {"NEW", "4", "split:3>4"}, {"NEW", "5", "merged:4>5(1) merged:4A>5(2)"}, {"NEW", "6", "new:>6"},
	} {
		if s := look(c.code, c.section); show(s) != c.want || !s.Known || s.Incomplete {
			t.Errorf("%s %s: got %+v, want %s", c.code, c.section, s, c.want)
		}
	}
	if s := look("OLD", "99"); s.Known || len(s.Found) != 0 {
		t.Errorf("an unknown section is not a dropped one: %+v", s)
	}

	queue, counts, err := l.QueueCodes(ctx, "open", 20)
	if err != nil || len(queue) != 9 || counts["open"] != 9 || queue[0].Kind != "rule" || queue[8].Kind != "merged" && queue[8].Kind != "same" {
		t.Fatalf("the rule comes first and plain rows last: %+v %v", queue, err)
	}
	half := look("OLD", "3").Found[0].ID
	whole := look("OLD", "2").Found[0].ID
	if err := l.DecideCode(ctx, whole, "confirmed", "", " "); err == nil {
		t.Error("a review needs a name")
	}
	if err := l.DecideCode(ctx, uuid.New(), "confirmed", "", "A Lawyer"); err != ErrNotFound {
		t.Errorf("got %v", err)
	}
	for which, decision := range map[uuid.UUID]string{whole: "confirmed", half: "rejected", queue[0].ID: "confirmed"} {
		if err := l.DecideCode(ctx, which, decision, "Read it.", "A Lawyer"); err != nil {
			t.Fatal(err)
		}
	}
	reviewed := func() {
		t.Helper()
		if s := look("OLD", "2"); !s.Found[0].Confirmed {
			t.Errorf("%+v", s)
		}
		if s := look("OLD", "3"); !s.Incomplete || len(s.Found) != 1 || s.Found[0].New != "4" {
			t.Errorf("a rejected half must leave a trace: %+v", s)
		}
		if c, _, err := l.Counterparts(ctx, "NEW", "1"); err != nil || !c.RuleConfirmed {
			t.Errorf("%+v %v", c, err)
		}
	}
	reviewed()
	// Taken back, a row waits again and what was decided is kept.
	if err := l.DecideCode(ctx, whole, "open", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	if h, err := l.CodeHistory(ctx, whole); err != nil || len(h) != 2 || h[0].Decision != "open" || h[1].Note != "Read it." {
		t.Errorf("history %+v, %v", h, err)
	}
	if err := l.DecideCode(ctx, whole, "confirmed", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	if done, counts, err := l.QueueCodes(ctx, "confirmed", 20); err != nil || len(done) != 2 || counts["confirmed"] != 2 || counts["rejected"] != 1 || done[1].OldSection != "2" || done[1].OldPage != 2 || done[1].NewSource == "" {
		t.Errorf("confirmed %+v, %v, %v", done, counts, err)
	}
	if c, err := load(codePair()); err != nil || c.Open != 6 {
		t.Fatalf("loading the same file again keeps every decision: %+v %v", c, err)
	}
	reviewed()

	p := codePair()
	p.Rows[1].Note, p.Rule = "Much longer term.", "A different rule."
	if _, err := load(p); err != nil {
		t.Fatal(err)
	}
	if s := look("OLD", "2"); s.Found[0].Confirmed {
		t.Error("a row that changed must be reviewed again")
	}
	if c, _, _ := l.Counterparts(ctx, "OLD", "1"); c.RuleConfirmed {
		t.Error("a rule that changed must be reviewed again")
	}

	// Section 1 now goes to 1(1), so the confirmed row would disappear.
	gone := look("OLD", "1").Found[0].ID
	if err := l.DecideCode(ctx, gone, "confirmed", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	p.Rows[0].New = &codes.Place{Number: "1", Sub: "(1)"}
	if _, err := load(p); err == nil || !strings.Contains(err.Error(), "OLD 1 to NEW 1") {
		t.Fatalf("a confirmed row must not vanish: %v", err)
	}
	if s := look("OLD", "1"); !s.Found[0].Confirmed {
		t.Error("a refused load must change nothing")
	}
	if err := l.DecideCode(ctx, gone, "rejected", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	if _, err := load(p); err != nil {
		t.Fatal(err)
	}
	if s := look("OLD", "1"); s.Incomplete || len(s.Found) != 1 || s.Found[0].New != "1(1)" || s.Found[0].Confirmed {
		t.Errorf("the corrected row replaces the rejected one: %+v", s)
	}
}

func TestGetCounterparts(t *testing.T) {
	ctx := context.Background()
	l := &Library{DB: corpusDB(t)}
	if _, err := l.LoadCodes(ctx, []codes.Pair{codePair()}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Library: l}
	got, err := s.GetCounterparts(ctx, &cpb.GetCounterpartsRequest{Code: "OLD", Text: "ss. 5, 2 and 99"})
	if err != nil || len(got.Sections) != 3 || got.Changeover != "2024-07-01" || got.Rule == "" || got.RuleConfirmed || got.OldCode.Source != "https://old.example" || got.NewCode.Code != "NEW" {
		t.Fatalf("%+v %v", got, err)
	}
	two, five, none := got.Sections[0], got.Sections[1], got.Sections[2]
	if c := two.Counterparts[0]; c.Kind != "changed" || c.Confirmed || c.Note == "" || c.OldPage != 2 || c.NewPage != 2 {
		t.Errorf("%+v", c)
	}
	if c := five.Counterparts[0]; c.Kind != "dropped" || c.NewSection != "" || c.NewPage != 0 {
		t.Errorf("%+v", c)
	}
	if none.Known || len(none.Counterparts) != 0 {
		t.Errorf("%+v", none)
	}
	for _, c := range []struct {
		code, text string
		want       grpc.Code
	}{{"XYZ", "1", grpc.NotFound}, {"OLD", "theft", grpc.InvalidArgument}, {"OLD", strings.Repeat("1, ", 400), grpc.InvalidArgument}} {
		if _, err := s.GetCounterparts(ctx, &cpb.GetCounterpartsRequest{Code: c.code, Text: c.text}); status.Code(err) != c.want {
			t.Errorf("%s: got %v", c.code, err)
		}
	}
	if _, err := l.DB.Exec(ctx, `UPDATE corpus.code_changes SET review='rejected', reviewed_by='A Lawyer', reviewed_at=now()`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetCounterparts(ctx, &cpb.GetCounterpartsRequest{Code: "NEW", Text: "1"}); err != nil || got.Rule != "" || got.RuleConfirmed {
		t.Errorf("a rejected rule must not be shown: %+v %v", got, err)
	}
}
