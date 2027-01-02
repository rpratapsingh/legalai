package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// asked is what reached the pretend Bedrock.
type asked struct {
	path, auth string
	body       map[string]any
	raw        string
}

// claude answers with recorded events. None of these tests leave the computer.
func claude(t *testing.T, status int, events ...string) (Bedrock, *asked) {
	t.Helper()
	got := &asked{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got.raw = string(raw)
		got.path, got.auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.Unmarshal(raw, &got.body)
		if status != 200 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			fmt.Fprint(w, `{"message":"the secret prompt"}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			var kind struct{ Type string }
			_ = json.Unmarshal([]byte(e), &kind)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind.Type, e)
		}
	}))
	t.Cleanup(up.Close)
	cfg := aws.Config{Region: "ap-south-1", Credentials: credentials.NewStaticCredentialsProvider("test", "test", "")}
	return NewBedrock(cfg, option.WithBaseURL(up.URL)), got
}

const (
	begin = `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"x","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_read_input_tokens":90,"cache_creation_input_tokens":5,"output_tokens":1}}}`
	over  = `{"type":"message_stop"}`
)

func opens(i int, block string) string {
	return fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, block)
}
func adds(i int, delta string) string {
	return fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":%s}`, i, delta)
}
func closes(i int) string { return fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i) }
func ends(why string) string {
	return fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q,"stop_sequence":null},"usage":{"output_tokens":7}}`, why)
}

var (
	route = routes.Route{Model: "in.anthropic.claude-opus-5", MaxOutputTokens: 4096, Effort: "high"}
	hello = Prompt{System: "Rules.", Messages: []Message{{Role: "user", Blocks: []Block{{Text: "hello"}}}}}
)

func run(b Bedrock, r routes.Route, p Prompt) (all []Event, u Usage, err error) {
	u, err = b.Generate(context.Background(), r, p, func(e Event) error { all = append(all, e); return nil })
	return all, u, err
}

func TestClaudeThinksThenCallsATool(t *testing.T) {
	b, got := claude(t, 200, begin,
		opens(0, `{"type":"thinking","thinking":"","signature":""}`), adds(0, `{"type":"signature_delta","signature":"sig"}`), closes(0),
		opens(1, `{"type":"text","text":""}`), adds(1, `{"type":"text_delta","text":"Looking."}`), closes(1),
		opens(2, `{"type":"tool_use","id":"c1","name":"search_files","input":{}}`), adds(2, `{"type":"input_json_delta","partial_json":"{\"query\":"}`), adds(2, `{"type":"input_json_delta","partial_json":"\"notice\"}"}`), closes(2),
		opens(3, `{"type":"tool_use","id":"c2","name":"list_files","input":{}}`), closes(3),
		ends("tool_use"), over)
	p := hello
	p.Tools = []Tool{{Name: "search_files", Description: "Find.", Schema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)}}
	all, u, err := run(b, route, p)
	if err != nil || len(all) != 4 || all[0].State == nil || all[1].Text != "Looking." || all[2].Call.ID != "c1" || string(all[2].Call.Input) != `{"query":"notice"}` || string(all[3].Call.Input) != "{}" {
		t.Fatalf("got %+v, %v", all, err)
	}
	if u != (Usage{Input: 105, Output: 7, Cached: 90, CacheWritten: 5}) {
		t.Errorf("usage %+v", u)
	}
	if got.path != "/model/in.anthropic.claude-opus-5/invoke-with-response-stream" || !strings.Contains(got.auth, "/ap-south-1/bedrock/") {
		t.Errorf("sent to %s as %s", got.path, got.auth)
	}
	tool, _ := json.Marshal(got.body["tools"])
	if !strings.Contains(string(tool), `"additionalProperties":false`) || got.body["max_tokens"] != 4096.0 || fmt.Sprint(got.body["output_config"]) != "map[effort:high]" {
		t.Errorf("sent %v", got.body)
	}
	for _, refused := range []string{"temperature", "thinking", "tool_choice", "cache_control"} { // the model or the endpoint refuses these
		if _, ok := got.body[refused]; ok {
			t.Errorf("sent %s", refused)
		}
	}

	// The next turn gives back the same thinking, unchanged and in its place.
	p.Messages = append(p.Messages, Message{Role: "assistant", Blocks: []Block{{State: all[0].State}, {Text: "Looking."}, {Call: all[2].Call}}},
		Message{Role: "user", Blocks: []Block{{Result: &Result{CallID: "c1", Name: "search_files", Text: "1 passage", Failed: true}}}})
	if _, _, err := run(b, route, p); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.body["messages"])
	for _, want := range []string{`{"signature":"sig","thinking":"","type":"thinking"},{"text":"Looking.","type":"text"},{"id":"c1","input":{"query":"notice"},"name":"search_files","type":"tool_use"}`, `"is_error":true`, `"tool_use_id":"c1"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("the next turn lacks %s: %s", want, raw)
		}
	}
	if n := strings.Count(string(raw), "cache_control"); n != 1 || !strings.Contains(fmt.Sprint(got.body["system"]), "ephemeral") {
		t.Errorf("%d cache marks in the conversation: %s", n, raw)
	}
}

func TestTheFormIsFittedToStructuredOutput(t *testing.T) {
	b, got := claude(t, 200, begin, opens(0, `{"type":"text","text":""}`), adds(0, `{"type":"text_delta","text":"{}"}`), closes(0), ends("end_turn"), over)
	p := hello
	p.Schema = json.RawMessage(`{"type":"object","properties":{"list":{"type":"array","maxItems":12,"items":{"type":"object","properties":{"maximum":{"type":"string"}},"required":["maximum"]}}},"required":["list"]}`)
	if _, _, err := run(b, routes.Route{Model: "m", MaxOutputTokens: 64, Thinking: "off"}, p); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.body["output_config"])
	if s := string(raw); strings.Contains(s, "maxItems") || strings.Count(s, `"additionalProperties":false`) != 2 || !strings.Contains(s, `"maximum":{"type":"string"}`) {
		t.Errorf("sent the form %s", s)
	}
	if fmt.Sprint(got.body["thinking"]) != "map[type:disabled]" {
		t.Errorf("thinking was %v", got.body["thinking"])
	}
}

func TestHowClaudeStopsIsKept(t *testing.T) {
	half := []string{begin, opens(0, `{"type":"tool_use","id":"c1","name":"search_files","input":{}}`), adds(0, `{"type":"input_json_delta","partial_json":"{\"query\":\"not"}`), closes(0)}
	for why, want := range map[string]Usage{"max_tokens": {CutShort: true}, "model_context_window_exceeded": {CutShort: true}, "refusal": {Declined: true}, "end_turn": {}} {
		b, _ := claude(t, 200, append(half, ends(why), over)...)
		all, u, err := run(b, route, hello)
		if err != nil || len(all) != 0 || u.CutShort != want.CutShort || u.Declined != want.Declined {
			t.Errorf("%s: %+v %+v %v", why, all, u, err)
		}
	}
	b, _ := claude(t, 200, begin) // the connection ended in the middle
	if _, _, err := run(b, route, hello); !errors.Is(err, ErrBusy) {
		t.Errorf("an answer that broke off gave %v", err)
	}
}

func TestErrorsSayWhetherToTryAgainAndNeverQuote(t *testing.T) {
	for status, again := range map[int]bool{429: true, 503: true, 529: true, 400: false, 403: false} {
		b, _ := claude(t, status)
		_, _, err := run(b, route, hello)
		if err == nil || errors.Is(err, ErrBusy) != again || strings.Contains(err.Error(), "secret") {
			t.Errorf("%d gave %v", status, err)
		}
	}
}

func TestAReplyKeepsTheOrderOfItsSchema(t *testing.T) {
	b, got := claude(t, 200, begin, opens(0, `{"type":"text","text":""}`), closes(0), ends("end_turn"), over)
	p := hello
	p.Schema = json.RawMessage(`{"type":"object","properties":{"paragraphs":{"type":"array","maxItems":12,"items":{"type":"object","properties":{"text":{"type":"string"},"minimum":{"type":"integer"},"quote":{"type":"string"}}}},"ask_next":{"type":"array"}},"required":["paragraphs","ask_next"]}`)
	if _, _, err := run(b, route, p); err != nil {
		t.Fatal(err)
	}
	at := -1
	for _, field := range []string{`"paragraphs":{`, `"text":{"type"`, `"minimum":{`, `"quote":{`, `"ask_next":{`} {
		next := strings.Index(got.raw, field)
		if next <= at {
			t.Errorf("%s is missing or came too early in %s", field, got.raw)
		}
		at = next
	}
	if strings.Contains(got.raw, "maxItems") || strings.Count(got.raw, `"additionalProperties":false`) != 2 {
		t.Errorf("not strict: %s", got.raw)
	}
}
