package library

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/corpus/migrations"
)

func TestTreatmentFromLoadToReview(t *testing.T) {
	ctx := context.Background()
	_, app := testdb.New(t, "app_corpus", migrations.FS)
	db, err := pgxpool.New(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	l := &Library{DB: db} // no search index is needed, and none is touched
	meta, text := t.TempDir(), t.TempDir()
	write := func(source, neutral, title, date string, bench int, body string) {
		html := fmt.Sprintf(`<font size='4'> <strong>%s</strong><span class='ncDisplay'>%s</span></font><strong>Coram : A JUDGE</strong><span> Decision Date :</span><font color='green'> %s</font><span> | Bench :</span><font color='green'> %d Judges</font>`, title, neutral, date, bench)
		m, _ := json.Marshal(map[string]string{"raw_html": html, "path": source, "nc_display": ""})
		d, _ := json.Marshal(map[string]any{"source_sha256": "x", "pages": []map[string]any{{"number": 1, "text": "The Judgment of the Court was delivered by\n" + body}}})
		for dir, b := range map[string][]byte{meta: m, text: d} {
			if err := os.WriteFile(filepath.Join(dir, source+".json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write("1989_1_100_110", "1989 INSC 1", "SHEETAL AGARWAL versus ZENITH MILLS", "13-03-1989", 2, "The cheque was returned unpaid and the directors alone are liable for it under the Act.")
	write("1995_1_200_210", "1995 INSC 2", "GODBOLE versus TRAVELS", "13-03-1995", 3, "We have read Sheetal Agarwal v. Zenith Mills, (1989) 4 SCC 352. That view does not bind us. The decision in Sheetal Agarwal (supra) is hereby overruled.")
	// Only the citation, and a later court repeating what was done.
	write("2001_1_300_310", "2001 INSC 3", "THIRD versus FOURTH", "13-03-2001", 2, "The decision in (1989) 4 SCC 352 was overruled in Godbole v. Travels, 1995 INSC 2.")

	if _, cover, err := l.Treatment(ctx, nil); err != nil || cover.Judgments != 0 {
		t.Fatalf("nothing was checked yet: %+v %v", cover, err)
	}
	if _, err := l.Load(ctx, meta, text); err != nil {
		t.Fatal(err)
	}
	check := func() Checked {
		t.Helper()
		c, err := l.CheckTreatment(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := check(); c.Judgments != 3 || c.Aliases != 1 || c.Negative != 1 {
		t.Fatalf("%+v", c)
	}
	// Each citing judgment counts once, under any number we know the cited one by.
	for source, want := range map[string]int{"1989_1_100_110": 2, "1995_1_200_210": 1, "2001_1_300_310": 0} {
		var n int
		if err := db.QueryRow(ctx, `SELECT times_cited FROM corpus.judgments WHERE source_id=$1`, source).Scan(&n); err != nil || n != want {
			t.Errorf("%s is cited %d times, want %d: %v", source, n, want, err)
		}
	}
	var first uuid.UUID
	if err := db.QueryRow(ctx, `SELECT p.id FROM corpus.passages p JOIN corpus.judgments j ON j.id=p.judgment_id WHERE j.source_id='1989_1_100_110'`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	look := func() *Treatment {
		t.Helper()
		m, cover, err := l.Treatment(ctx, []uuid.UUID{first, uuid.New()})
		if err != nil || cover.Judgments != 3 || cover.Latest.Year() != 2001 || len(m) != 1 {
			t.Fatalf("%+v %+v %v", m, cover, err)
		}
		return m[first]
	}
	got := look().Later
	if len(got) != 1 || got[0].Kind != "overruled" || got[0].Confirmed || got[0].By == nil || got[0].By.ID != got[0].In.ID || got[0].By.Bench != 3 {
		t.Fatalf("one event, in the words of the judgment that did it: %+v", got)
	}
	if f, err := l.fallen(ctx, []hit{{id: "p", judgment: got[0].Cited.String()}}); err != nil || len(f) != 0 {
		t.Errorf("a finding nobody reviewed moved a judgment: %v %v", f, err)
	}
	queue, _, err := l.Queue(ctx, "open", 10)
	if err != nil || len(queue) != 2 {
		t.Fatalf("both sentences wait for review: %d %v", len(queue), err)
	}
	if err := l.Decide(ctx, got[0].ID, "confirmed", "", ""); err == nil {
		t.Error("a review needs a name")
	}
	if err := l.Decide(ctx, uuid.New(), "confirmed", "", "A Lawyer"); err != ErrNotFound {
		t.Errorf("got %v", err)
	}
	if err := l.Decide(ctx, got[0].ID, "confirmed", "It says so.", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	if err := l.Decide(ctx, got[0].ID, "certain", "", "A Lawyer"); err == nil {
		t.Error("an unknown decision was saved")
	}
	one, around, history, err := l.Open(ctx, got[0].ID)
	if err != nil || one.State != "confirmed" || one.Of.Title == "" || len(history) != 1 || history[0].Note != "It says so." {
		t.Errorf("opened %+v, history %+v, %v", one, history, err)
	}
	held := false
	for _, p := range around {
		held = held || p.Id == one.Passage.String() && strings.Contains(p.Text, one.Sentence[:20])
	}
	if !held {
		t.Error("the sentence is not in the text shown around it")
	}
	// Taken back, it waits again, and both decisions are kept.
	if err := l.Decide(ctx, got[0].ID, "open", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	open, counts, err := l.Queue(ctx, "open", 50)
	if err != nil || counts["open"] != len(open) || counts["confirmed"] != 0 || !slices.ContainsFunc(open, func(e Entry) bool { return e.ID == got[0].ID }) {
		t.Errorf("after an undo: %v %v", counts, err)
	}
	if _, _, history, _ = l.Open(ctx, got[0].ID); len(history) != 2 || history[0].Decision != "open" {
		t.Errorf("the undo was not kept: %+v", history)
	}
	if err := l.Decide(ctx, got[0].ID, "confirmed", "", "A Lawyer"); err != nil {
		t.Fatal(err)
	}
	if f, err := l.fallen(ctx, []hit{{id: "p", judgment: got[0].Cited.String()}, {id: "q", judgment: got[0].In.ID.String()}}); err != nil || len(f) != 1 || f[got[0].Cited.String()] != 0.8 {
		t.Errorf("only the judgment that was overruled falls in search: %v %v", f, err)
	}
	check() // running it again must keep the lawyer's decision
	if got := look().Later; len(got) != 1 || !got[0].Confirmed {
		t.Fatalf("%+v", got)
	}
	for _, q := range queue {
		if err := l.Decide(ctx, q.ID, "rejected", "", "A Lawyer"); err != nil {
			t.Fatal(err)
		}
	}
	check()
	if got := look().Later; len(got) != 0 {
		t.Fatalf("a rejected finding must stay away: %+v", got)
	}
}
