package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/google/uuid"
	"google.golang.org/grpc/metadata"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// direct answers each call with the next of these statuses, and with a reply on 200.
// Nothing here leaves the computer.
func direct(t *testing.T, folder string, most float64, statuses ...int) (*Trial, *[]map[string]any) {
	t.Helper()
	var got []map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-key" {
			t.Error("the key did not arrive")
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		got = append(got, body)
		status := 200
		if len(got) <= len(statuses) {
			status = statuses[len(got)-1]
		}
		if status != 200 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprint(w, `{"type":"error","error":{"type":"x","message":"the secret prompt"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{begin, opens(0, `{"type":"text","text":""}`), adds(0, `{"type":"text_delta","text":"Yes."}`), closes(0), ends("end_turn"), over} {
			var kind struct{ Type string }
			_ = json.Unmarshal([]byte(e), &kind)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind.Type, e)
		}
	}))
	t.Cleanup(up.Close)
	if err := os.WriteFile(filepath.Join(folder, "key"), []byte("test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	trial, err := NewTrial(folder, most, time.Now(), option.WithBaseURL(up.URL))
	if err != nil {
		t.Fatal(err)
	}
	trial.wait = time.Millisecond
	return trial, &got
}

var priced = routes.Route{Provider: "claude-trial", Model: "claude-opus-5", MaxOutputTokens: 1000, InputPrice: 5, CachedPrice: 0.5, CacheWritePrice: 6.25, OutputPrice: 25}

func calledFor(matter uuid.UUID) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-for", uuid.NewString()+"/"+uuid.NewString()+"/"+matter.String()))
}

func spent(t *testing.T, folder string) (dollars float64) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(folder, "spent.json"))
	var kept struct{ Dollars float64 }
	if err != nil || json.Unmarshal(raw, &kept) != nil {
		t.Fatal("nothing was kept")
	}
	return kept.Dollars
}

func TestTheTrialCountsWhatItSpends(t *testing.T) {
	folder := t.TempDir()
	trial, got := direct(t, folder, 1, 429, 200)
	fresh := calledFor(uuid.Must(uuid.NewV7()))
	if _, err := trial.Generate(fresh, priced, hello, func(Event) error { return nil }); err != nil || len(*got) != 2 {
		t.Fatalf("%d calls, %v", len(*got), err)
	}
	// 10 tokens, 90 from the cache, 5 put into it and 7 written.
	want := (10*5 + 90*0.5 + 5*6.25 + 7*25) / 1e6
	if s := spent(t, folder); math.Abs(s-want) > 1e-12 {
		t.Errorf("counted %v, not %v", s, want)
	}
	if _, sent := (*got)[1]["output_config"]; sent {
		t.Error("sent an effort, which Haiku 4.5 refuses")
	}
	// A restart goes on from there.
	again, _ := direct(t, folder, 1)
	if again.purse.kept.Dollars != spent(t, folder) || again.purse.kept.Calls != 1 {
		t.Error("a restart forgot what was spent")
	}
}

func TestTheTrialStopsAtItsLimit(t *testing.T) {
	folder := t.TempDir()
	trial, got := direct(t, folder, 0.04)
	fresh := calledFor(uuid.Must(uuid.NewV7()))
	// One reply of 1,000 tokens could cost 2.5 cents, so two at once could pass 4 cents.
	back, err := trial.purse.hold(atMost(priced, hello))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trial.Generate(fresh, priced, hello, nil); err == nil || len(*got) != 0 {
		t.Fatalf("called Claude past the limit: %v", err)
	}
	if err := back(0.001); err != nil {
		t.Fatal(err)
	}
	if _, err := trial.Generate(fresh, priced, hello, func(Event) error { return nil }); err != nil {
		t.Errorf("there was money again: %v", err)
	}
}

func TestACallThatBreaksOffStaysCounted(t *testing.T) {
	folder := t.TempDir()
	trial, _ := direct(t, folder, 1, 400)
	fresh := calledFor(uuid.Must(uuid.NewV7()))
	if _, err := trial.Generate(fresh, priced, hello, nil); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("got %v", err)
	}
	if s := spent(t, folder); math.Abs(s) > 1e-12 {
		t.Errorf("a refused call counted as %v", s)
	}
	gone := io.ErrClosedPipe
	if _, err := trial.Generate(fresh, priced, hello, func(Event) error { return gone }); err == nil {
		t.Error("the caller was gone")
	}
	if s := spent(t, folder); math.Abs(s-atMost(priced, hello)) > 1e-12 {
		t.Errorf("a call that broke off counted as %v", s)
	}
}

func TestTheTrialTakesInventedWorkOnly(t *testing.T) {
	trial, got := direct(t, t.TempDir(), 1)
	older, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	trial.since = time.Now().Add(time.Second)
	older[0], older[1] = 0x01, 0x80 // of the year 2022
	work := func(name string) context.Context {
		return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-work", name+":"+uuid.NewString()))
	}
	for name, ctx := range map[string]context.Context{
		"a matter from before":   calledFor(older),
		"a random matter":        calledFor(uuid.New()),
		"a question without one": calledFor(uuid.Nil),
		"a new file":             work("file"),
		"nobody":                 context.Background(),
	} {
		if _, err := trial.Generate(ctx, priced, hello, nil); err == nil {
			t.Errorf("%s: sent", name)
		}
	}
	if len(*got) != 0 {
		t.Fatal("something reached Claude")
	}
	if _, err := trial.Generate(work(EvalWork), priced, hello, func(Event) error { return nil }); err != nil {
		t.Errorf("our own scoring of public law: %v", err)
	}
}

func TestTheTrialNeedsItsKeyAndItsCount(t *testing.T) {
	folder := t.TempDir()
	if _, err := NewTrial(folder, 1, time.Now()); err == nil {
		t.Error("started without a key")
	}
	_ = os.WriteFile(filepath.Join(folder, "key"), []byte("test-key"), 0o600)
	_ = os.WriteFile(filepath.Join(folder, "spent.json"), []byte("{"), 0o600)
	if _, err := NewTrial(folder, 1, time.Now()); err == nil {
		t.Error("started without knowing what was spent")
	}
}
