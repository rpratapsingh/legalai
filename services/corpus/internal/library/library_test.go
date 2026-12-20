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
	embed := func() (n int) {
		t.Helper()
		if err := l.Embed(ctx, words{}, func(done, _ int) {
			n = done
			if err := l.Embed(ctx, words{}, func(int, int) {}); !errors.Is(err, ErrRunning) {
				t.Errorf("a second copy ran beside the first: %v", err)
			}
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := embed(); n != 2 {
		t.Fatalf("embedded %d passages, want 2", n)
	}
	load()
	if n := embed(); n != 0 {
		t.Errorf("loading again lost %d vectors", n)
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
	embed()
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
	a, b := []hit{{"x", 2, 0}, {"both", 2, 0}}, []hit{{"y", 2, 0}, {"both", 2, 0}}
	if got := merge(10, a, b); got[0] != "both" || len(got) != 3 {
		t.Errorf("a passage found both ways should lead: %v", got)
	}
	if got := merge(1, []hit{{"two", 2, 0}, {"five", 5, 0}}); got[0] != "five" {
		t.Errorf("a larger bench should win a close call: %v", got)
	}
	far := make([]hit, 20)
	for i := range far {
		far[i] = hit{fmt.Sprint("r", i), 2, 0}
	}
	far[19].bench = 9
	if got := merge(1, far); got[0] != "r0" {
		t.Errorf("a large bench lifted an unrelated case: %v", got)
	}
}
