package relations

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/testsuite"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/rpc"
)

// counted adds up what the real gateway says each call cost.
type counted struct {
	mpb.ModelGatewayServiceClient
	mu      sync.Mutex
	in, out int64
	calls   map[string]int
}

type countedStream struct {
	grpc.ServerStreamingClient[mpb.GenerateResponse]
	c *counted
}

func (s countedStream) Recv() (*mpb.GenerateResponse, error) {
	r, err := s.ServerStreamingClient.Recv()
	if u := r.GetDone(); err == nil && u != nil {
		s.c.mu.Lock()
		defer s.c.mu.Unlock()
		s.c.in, s.c.out = s.c.in+u.InputTokens, s.c.out+u.OutputTokens
	}
	return r, err
}

func (c *counted) Generate(ctx context.Context, in *mpb.GenerateRequest, o ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	c.mu.Lock()
	kind := "checking how two papers belong together"
	switch in.JsonSchema {
	case readSchema:
		kind = "reading"
	case pickSchema:
		kind = "choosing a file"
	}
	c.calls[kind]++
	c.mu.Unlock()
	s, err := c.ModelGatewayServiceClient.Generate(ctx, in, o...)
	return countedStream{s, c}, err
}

// TestScore runs the steps on evals/relations.yaml with the real gateway and a
// database of its own. `make evals-relations` starts it; it needs `make dev`.
func TestScore(t *testing.T) {
	if os.Getenv("SCORE_RELATIONS") == "" {
		t.Skip("only for `make evals-relations`")
	}
	raw, err := os.ReadFile("../../../../evals/relations.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Reviewed bool `yaml:"reviewed"`
		Matters  []struct {
			Name   string  `yaml:"name"`
			Papers []about `yaml:"papers"`
		} `yaml:"matters"`
	}
	if err := yaml.UnmarshalWithOptions(raw, &set, yaml.Strict()); err != nil {
		t.Fatal(err)
	}
	link, err := rpc.Dial(os.Getenv("MODELGW_ADDR"))
	if err != nil {
		t.Fatal(err)
	}
	defer link.Close()
	if !set.Reviewed {
		fmt.Println("This set has not been reviewed by a lawyer. Use the scores to compare versions only.")
	}
	for _, m := range set.Matters {
		t.Run(m.Name, func(t *testing.T) { score(t, mpb.NewModelGatewayServiceClient(link), m.Papers) })
	}
}

// about is one paper of the set, with what it names.
type about struct {
	Name     string            `yaml:"name"`
	Title    string            `yaml:"title"`
	Date     string            `yaml:"date"`
	Trap     string            `yaml:"trap"`
	Text     []string          `yaml:"text"`
	Names    map[string]string `yaml:"names"`
	Attaches []string          `yaml:"attaches"`
}

func score(t *testing.T, models mpb.ModelGatewayServiceClient, papers []about) {
	w := setup(t)
	cost := &counted{ModelGatewayServiceClient: models, calls: map[string]int{}}
	w.a.Models, w.a.Batch = cost, 8
	right, names, traps := map[string]string{}, map[string]string{}, map[string]string{}
	for _, p := range papers {
		id := w.file(p.Name, p.Title, p.Date, p.Text...)
		names[id], traps[p.Name] = p.Name, p.Trap
		for to, kind := range p.Names {
			right[p.Name+" > "+to] = kind
		}
		for _, part := range p.Attaches {
			right[part+" > "+p.Name] = AttachedTo
		}
	}
	step := func(out any, name string, args ...any) error {
		var suite testsuite.WorkflowTestSuite
		suite.SetLogger(log.NewStructuredLogger(slog.New(slog.DiscardHandler)))
		env := suite.NewTestActivityEnvironment()
		env.SetTestTimeout(time.Hour)
		env.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
		var err error
		for range 4 { // as often as the workflow tries
			v, e := env.ExecuteActivity(Prefix+name, args...)
			if err = e; err == nil {
				if out != nil {
					err = v.Get(out)
				}
				return err
			}
		}
		return err
	}
	began, run := time.Now(), w.run.String()
	var ids []string
	if err := step(&ids, "Next", run); err != nil {
		t.Fatal(err)
	}
	var g errgroup.Group
	g.SetLimit(w.a.Recipe.Limits.Parallel)
	for _, id := range ids {
		g.Go(func() error {
			if step(nil, "Do", run, id) != nil {
				return step(nil, "Failed", run, id)
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := step(nil, "Match", run); err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	var wrong, exact, unclear, unclearRight, kinds int
	lines := strings.Split(w.list(`SELECT from_file::text||'|'||to_file::text||'|'||kind||'|'||state||'|'||quote FROM agents.file_relations`), "\n")
	slices.Sort(lines)
	for _, l := range lines {
		f := strings.SplitN(l, "|", 5)
		if len(f) < 5 {
			continue
		}
		pair, kind, state := names[f[0]]+" > "+names[f[1]], f[2], f[3]
		want, ok := right[pair]
		if back := names[f[1]] + " > " + names[f[0]]; !ok && kind == Mentions && right[back] != "" {
			pair, want, ok = back, right[back], true // a demand also names what is attached to it
		}
		found[pair] = found[pair] || ok
		if state == "exact" {
			exact++
		} else {
			unclear++
			if ok {
				unclearRight++
			}
		}
		badKind := ok && kind != Mentions && kind != want
		if ok && kind == want {
			kinds++
		}
		switch {
		case state == "exact" && (!ok || badKind):
			wrong++
			fmt.Printf("WRONG    %s, %s, want %q: %q\n", pair, kind, want, f[4])
		case !ok:
			fmt.Printf("guessed  %s, %s: %q\n", pair, kind, f[4])
		}
	}
	got := 0
	for pair, kind := range right {
		if found[pair] {
			got++
		} else {
			fmt.Printf("missed   %s, %s\n", pair, kind)
		}
	}
	failed := w.list("SELECT file_id::text FROM agents.relation_files WHERE status<>'done'")
	for id, name := range names {
		if strings.Contains(failed, id) {
			fmt.Println("not read", name)
		}
	}
	share := func(a, b int) int { return 100 * a / max(b, 1) }
	pages := len(papers)
	fmt.Printf("\n%d papers in %s\n", pages, time.Since(began).Round(time.Second))
	fmt.Printf("exact: %d, wrong: %d (must be 0)\n", exact, wrong)
	fmt.Printf("known relations found: %d of %d, %d%% (needs 80%%); %d with the right kind\n", got, len(right), share(got, len(right)), kinds)
	fmt.Printf("unclear ones that are right: %d of %d, %d%% (needs 70%%)\n", unclearRight, unclear, share(unclearRight, unclear))
	fmt.Printf("model calls: %v; tokens for 100 pages: %d in, %d out\n", cost.calls, cost.in*100/int64(pages), cost.out*100/int64(pages))
	if wrong > 0 || share(got, len(right)) < 80 || unclear > 0 && share(unclearRight, unclear) < 70 {
		t.Error("BLOCKED: a score is below what is needed")
	}
}
