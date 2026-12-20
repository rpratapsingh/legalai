package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/corpus/migrations"
)

// words stands in for an embedding model: texts that share words are close, and
// "sacked" is given the same meaning as "dismissed".
type words struct {
	pb.ModelGatewayServiceClient
	down bool
}

func (w words) Embed(_ context.Context, in *pb.EmbedRequest, _ ...grpc.CallOption) (*pb.EmbedResponse, error) {
	if w.down {
		return nil, errors.New("down")
	}
	out := &pb.EmbedResponse{Model: "test"}
	for _, t := range in.Texts {
		if strings.TrimSpace(t) == "" {
			return nil, errors.New("blank text") // as the real gateway does
		}
		v := make([]float32, VectorSize)
		v[0] = 0.01
		for _, x := range strings.Fields(strings.ToLower(strings.ReplaceAll(t, "sacked", "dismissed"))) {
			h := fnv.New32()
			h.Write([]byte(x))
			v[1+h.Sum32()%(VectorSize-1)]++
		}
		out.Vectors = append(out.Vectors, &pb.Vector{Values: v})
	}
	return out, nil
}

func TestLoadSearchAndReload(t *testing.T) {
	ctx := context.Background()
	_, app := testdb.New(t, "app_corpus", migrations.FS)
	db, err := pgxpool.New(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	url := os.Getenv("TEST_OPENSEARCH_URL")
	if url == "" {
		url = "http://127.0.0.1:9200"
	}
	l := &Library{DB: db, Search: osearch.New(url), Index: "test-" + uuid.NewString()}
	if err := l.EnsureIndex(ctx); err != nil {
		t.Fatalf("OpenSearch is not reachable; run `make up`: %v", err)
	}
	t.Cleanup(func() { _ = l.Search.Do(ctx, http.MethodDelete, "/"+l.Index, nil, nil) })

	meta, text := t.TempDir(), t.TempDir()
	write := func(source, neutral, title string, bench int, body string) {
		html := fmt.Sprintf(`<font size='4'> <strong>%s</strong><span class='ncDisplay'>%s</span></font><strong>Coram : A JUDGE</strong><span> Decision Date :</span><font color='green'> 13-03-1989</font><span> | Bench :</span><font color='green'> %d Judges</font>`, title, neutral, bench)
		m, _ := json.Marshal(map[string]string{"raw_html": html, "path": source, "nc_display": ""})
		d, _ := json.Marshal(map[string]any{"source_sha256": "x", "pages": []map[string]any{{"number": 1, "text": body}}})
		for dir, b := range map[string][]byte{meta: m, text: d} {
			if err := os.WriteFile(filepath.Join(dir, source+".json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	begin := "The Judgment of the Court was delivered by\n"
	write("1989_1_100_110", "1989 INSC 1", "ALPHA v. BETA", 2, begin+"The cheque was returned unpaid and section 138 applies to the drawer of it. See (2017) 10 SCC 1.")
	write("1989_1_200_210", "1989 INSC 2", "GAMMA v. DELTA", 2, begin+"The workman was dismissed without any inquiry and must be reinstated at once.")
	write("1989_1_300_310", "1989 INSC 3", "EPSILON v. ZETA", 2, "HELD: a headnote about section 138 and nothing to show where the judgment begins.")
	load := func() Counts {
		t.Helper()
		c, err := l.Load(ctx, meta, text)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := load(); c != (Counts{Judgments: 3, HeldBack: 1, Passages: 2, References: 1}) {
		t.Fatalf("loaded %+v", c)
	}
	fill := func() (p Progress) {
		t.Helper()
		if err := l.Fill(ctx, words{}, 0, func(now Progress) {
			p = now
			if err := l.Fill(ctx, words{}, 0, func(Progress) {}); !errors.Is(err, ErrRunning) {
				t.Errorf("a second copy ran beside the first: %v", err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := fill(); p != (Progress{Done: 2, Judgments: 2, Passages: 2, Of: 2}) { // never the one held back
		t.Fatalf("filled %+v", p)
	}
	load()
	if p := fill(); p.Judgments != 0 {
		t.Errorf("loading the same files again made it redo %d judgments", p.Judgments)
	}
	top := func(q, want string) string {
		t.Helper()
		found, keywordOnly, _, err := l.SearchLaw(ctx, words{}, q, 5, 0)
		if err != nil || keywordOnly || len(found) == 0 {
			t.Fatalf("%q: %v %v %v", q, found, keywordOnly, err)
		}
		if found[0].Title != want {
			t.Errorf("%q: first result is %s, want %s", q, found[0].Title, want)
		}
		for _, p := range found {
			if strings.Contains(p.Text, "HELD") {
				t.Errorf("%q returned a held-back headnote", q)
			}
		}
		return found[0].Id
	}
	// Meaning alone must find the right one. With wrong vectors this is chance.
	for q, want := range map[string]string{"workman sacked without any inquiry": "GAMMA v. DELTA", "cheque returned unpaid": "ALPHA v. BETA"} {
		found, _, _, err := l.SearchLaw(ctx, words{}, q, 2, cpb.SearchLawRequest_METHOD_MEANING)
		if err != nil || len(found) != 2 || found[0].Title != want {
			t.Errorf("%q by meaning: %v %v", q, found, err)
		}
	}
	top("u/s 138", "ALPHA v. BETA")
	top("1989 INSC 1", "ALPHA v. BETA")
	top("2017 (10) SCC 1", "ALPHA v. BETA")
	old := top("workman sacked without any inquiry", "GAMMA v. DELTA")
	found, keywordOnly, _, err := l.SearchLaw(ctx, words{down: true}, "workman inquiry", 5, 0)
	if err != nil || !keywordOnly || len(found) == 0 {
		t.Errorf("with the model down: %v %v %v", found, keywordOnly, err)
	}

	// The text improves. New searches use it, and old citations still open.
	write("1989_1_200_210", "1989 INSC 2", "GAMMA v. DELTA", 2, begin+"The workman was dismissed without any inquiry and he must be reinstated with wages.")
	load()
	if p := fill(); p.Judgments != 1 {
		t.Errorf("one text changed, and %d judgments were filled", p.Judgments)
	}
	if id := top("workman dismissed inquiry", "GAMMA v. DELTA"); id == old {
		t.Error("the old text is still returned")
	}
	if p, err := l.Passages(ctx, []string{old, "nonsense", uuid.NewString()}); err != nil || len(p) != 1 || !strings.Contains(p[0].Text, "at once") || p[0].PageFrom != 200 {
		t.Errorf("an earlier citation no longer opens: %v %v", p, err)
	}
	c, err := (&Server{Library: l}).GetContext(ctx, &cpb.GetContextRequest{Id: old})
	if err != nil || len(c.Passages) != 1 || c.Passages[0].Id != old {
		t.Errorf("the cited version must be the one shown: %v %v", c, err)
	}
}

func TestMerge(t *testing.T) {
	one := func(id string, bench, year int) hit {
		return hit{id: id, judgment: "of " + id, bench: bench, year: year}
	}
	a, b := []hit{one("x", 2, 2000), one("both", 2, 2000)}, []hit{one("y", 2, 2000), one("both", 2, 2000)}
	if got := merge(10, nil, a, b); got[0] != "both" || len(got) != 3 {
		t.Errorf("a passage found both ways should lead: %v", got)
	}
	if got := merge(1, nil, []hit{one("a two", 2, 2000)}, []hit{one("five", 5, 2000)}); got[0] != "five" {
		t.Errorf("a larger bench should win a close call: %v", got)
	}
	if got := merge(1, nil, []hit{one("a old", 2, 1951)}, []hit{one("new", 2, 2024)}); got[0] != "new" {
		t.Errorf("a later judgment should win a close call: %v", got)
	}
	far := make([]hit, 20)
	for i := range far {
		far[i] = one(fmt.Sprint("r", i), 2, 1951)
	}
	far[19].bench, far[19].year = 9, 2025
	if got := merge(1, nil, far); got[0] != "r0" {
		t.Errorf("a large and late bench lifted an unrelated case: %v", got)
	}
	// One long judgment must not fill the whole result.
	same := []hit{{id: "p1", judgment: "long"}, {id: "p2", judgment: "long"}, {id: "p3", judgment: "long"}, {id: "other", judgment: "other"}}
	if got := fmt.Sprint(merge(3, nil, same)); got != "[p1 p2 other]" {
		t.Errorf("got %s", got)
	}
	// A judgment that has fallen comes lower, and is still there.
	if got := fmt.Sprint(merge(3, map[string]float64{"of x": 0.8}, []hit{one("x", 2, 2000), one("y", 2, 2000), one("z", 2, 2000)})); got != "[y z x]" {
		t.Errorf("got %s", got)
	}
}

func TestTheMostCitedComeFirstAndAStoppedRunGoesOn(t *testing.T) {
	ctx := context.Background()
	_, app := testdb.New(t, "app_corpus", migrations.FS)
	db, err := pgxpool.New(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	url := os.Getenv("TEST_OPENSEARCH_URL")
	if url == "" {
		url = "http://127.0.0.1:9200"
	}
	l := &Library{DB: db, Search: osearch.New(url), Index: "test-" + uuid.NewString()}
	t.Cleanup(func() { _ = l.Search.Do(ctx, http.MethodDelete, "/"+l.Index, nil, nil) })
	add := func(name string, cites ...string) {
		t.Helper()
		j, p := id("j", name), id("p", name)
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO corpus.judgments (id,source_id,source_sha256,title,court,decided,case_number,outcome,judges,author,bench_size,report_page) VALUES ($1,$2,'x',$2,'SC','2000-01-01','','','{}','',2,1)`, []any{j, name}},
			{`INSERT INTO corpus.judgment_citations VALUES ($1,$2)`, []any{"INSC:2000:" + name, j}},
			{`INSERT INTO corpus.passages (id,judgment_id,ordinal,paragraph,page_from,page_to,body) VALUES ($1,$2,0,1,1,1,$3)`, []any{p, j, "The rule in " + name + " is stated here."}},
		} {
			if _, err := db.Exec(ctx, q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range cites {
			if _, err := db.Exec(ctx, `INSERT INTO corpus.references VALUES ($1,$2)`, p, c); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("1", "INSC:2000:3", "INSC:2000:1") // its own number does not count
	add("2", "INSC:2000:3", "SCC:2000:1:9")
	add("3")
	add("4", "SCC:2000:1:9") // a learned number of 1
	if _, err := db.Exec(ctx, `INSERT INTO corpus.citation_aliases (key,judgment_id,votes) VALUES ('SCC:2000:1:9',$1,3)`, id("j", "1")); err != nil {
		t.Fatal(err)
	}
	order := func(most int) (names []string) {
		t.Helper()
		all, err := l.wanted(ctx, most)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range all {
			for _, n := range []string{"1", "2", "3", "4"} {
				if w.id == id("j", n) {
					names = append(names, n)
				}
			}
		}
		return names
	}
	if got := fmt.Sprint(order(2)); got != "[1 3]" && got != "[3 1]" {
		t.Errorf("the two most cited are %s", got)
	}
	if err := l.Fill(ctx, words{}, 2, func(Progress) {}); err != nil {
		t.Fatal(err)
	}
	if got := order(2); len(got) != 0 {
		t.Errorf("still wants %v", got)
	}
	if got := order(0); len(got) != 2 {
		t.Errorf("the rest should be two, got %v", got)
	}
	if err := l.Fill(ctx, words{down: true}, 0, func(Progress) { t.Error("noted as done without vectors") }); err == nil {
		t.Error("the model was down and nothing was said")
	}
	if got := order(0); len(got) != 2 {
		t.Errorf("a failed run lost its place: %v", got)
	}
	if err := l.Fill(ctx, other{}, 0, func(Progress) {}); err == nil || !strings.Contains(err.Error(), "another embedding model") {
		t.Errorf("vectors of two models were mixed: %v", err)
	}
	// Neither the text nor the vector is kept twice, and both still work.
	var r struct {
		Hits struct {
			Hits []struct {
				Source map[string]any `json:"_source"`
			}
		}
	}
	if err := l.Search.Do(ctx, http.MethodPost, "/"+l.Index+"/_search", map[string]any{"query": map[string]any{"match": map[string]any{"body": "rule"}}}, &r); err != nil || len(r.Hits.Hits) != 2 {
		t.Fatalf("%d hits, %v", len(r.Hits.Hits), err)
	}
	for _, k := range []string{"body", "vector"} {
		if _, ok := r.Hits.Hits[0].Source[k]; ok {
			t.Errorf("%s is stored twice", k)
		}
	}
}

// other is the same stand-in under another model's name.
type other struct{ words }

func (o other) Embed(ctx context.Context, in *pb.EmbedRequest, _ ...grpc.CallOption) (*pb.EmbedResponse, error) {
	r, err := o.words.Embed(ctx, in)
	if r != nil {
		r.Model = "other"
	}
	return r, err
}
