package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
)

// gatewayFigures stands in for the gateway's record.
type gatewayFigures struct {
	mpb.RecordServiceClient
	down bool
}

func (g *gatewayFigures) SumWork(_ context.Context, in *mpb.SumWorkRequest, _ ...grpc.CallOption) (*mpb.SumWorkResponse, error) {
	if g.down {
		return nil, status.Error(codes.Unavailable, "try again")
	}
	out := &mpb.SumWorkResponse{}
	for _, w := range in.Works {
		out.Stages = append(out.Stages, &mpb.WorkStage{Work: w, Job: "research_answer", Provider: "p", Model: "m", Calls: 2, Failed: 1, InputTokens: 30, OutputTokens: 7, Dollars: 0.5})
	}
	return out, nil
}

func (g *gatewayFigures) ListRoutes(context.Context, *mpb.ListRoutesRequest, ...grpc.CallOption) (*mpb.ListRoutesResponse, error) {
	return &mpb.ListRoutesResponse{Profile: "fake", Routes: []*mpb.Route{{Job: "research_answer", Provider: "p", Model: "m"}}}, nil
}

func TestAnAdminSeesWhatAQuestionTookAndNoneOfItsWords(t *testing.T) {
	w := setup(t)
	boss, other := uuid.New(), uuid.New()
	w.sql("INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'boss@example.test','Boss',true)", boss, w.firm)
	thread := uuid.New()
	w.sql("INSERT INTO research.threads (id,firm_id,matter_id,title,created_by) VALUES ($1,$2,$3,'zebra title',$4)", thread, w.firm, w.proj, w.asha)
	ids := []string{}
	for i := range 52 {
		id := uuid.New()
		ids = append(ids, id.String())
		w.sql("INSERT INTO research.questions (id,firm_id,matter_id,thread_id,body,confirmed,asked_by,status,removed,asked_at) VALUES ($1,$2,$3,$4,'zebra question',false,$5,$6,1,now()-make_interval(mins=>$7))",
			id, w.firm, w.proj, thread, w.asha, map[bool]string{true: "failed", false: "answered"}[i == 3], i)
	}
	path := "/v1/technical/questions"
	for _, who := range []uuid.UUID{w.asha, w.bilal, other} {
		w.call(404, who, "GET", path, "")
	}
	read := func(query string) (got TechnicalQuestions) {
		t.Helper()
		raw := w.call(200, boss, "GET", path+query, "")
		if strings.Contains(raw, "zebra") {
			t.Fatalf("an admin reads words: %s", raw)
		}
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := read("")
	if len(got.Questions) != 50 || !got.More || !got.Figures {
		t.Fatalf("%d questions, more %v, figures %v", len(got.Questions), got.More, got.Figures)
	}
	if q := got.Questions[0]; q.Id.String() != ids[0] || q.Matter != "P" || q.Client != "C" || q.Person != "a@example.test" || q.Removed != 1 || len(q.Stages) != 1 || q.Stages[0].Calls != 2 || q.Stages[0].Dollars != 0.5 {
		t.Errorf("the newest: %+v", q)
	}
	if rest := read("?before=" + ids[49]); len(rest.Questions) != 2 || rest.More || rest.Questions[1].Id.String() != ids[51] {
		t.Errorf("the rest: %+v", rest)
	}
	if failed := read("?state=failed"); len(failed.Questions) != 1 || failed.Questions[0].Id.String() != ids[3] {
		t.Errorf("only the failed: %+v", failed)
	}

	// The gateway is down: the questions are still shown, and the page says what is missing.
	w.figures.down = true
	if got := read(""); got.Figures || len(got.Questions) != 50 || got.Questions[0].Stages == nil {
		t.Errorf("without the gateway: figures %v, %d questions", got.Figures, len(got.Questions))
	}
	w.figures.down = false

	// A question without a matter is its author's alone.
	w.sql("INSERT INTO research.threads (id,firm_id,title,created_by) VALUES ($1,$2,'zebra',$3)", other, w.firm, w.asha)
	w.sql("INSERT INTO research.questions (id,firm_id,thread_id,body,confirmed,asked_by,look_in) VALUES ($1,$2,$3,'zebra law',false,$4,'law')", uuid.New(), w.firm, other, w.asha)
	if got := read(""); got.Questions[0].Id.String() != ids[0] {
		t.Error("a question without a matter is listed")
	}

	// A wall against the admin hides the matter's name, also when it is only the second matter.
	second := w.another(w.asha)
	w.sql("UPDATE research.questions SET second_matter_id=$1 WHERE id=$2", second, ids[0])
	w.sql("INSERT INTO core.ethical_walls (id,firm_id,matter_id,person_id,reason,created_by) VALUES ($1,$2,$3,$4,'conflict',$4)", uuid.New(), w.firm, second, boss)
	got = read("")
	if q := got.Questions[0]; !q.Restricted || q.Matter != "" || q.Client != "" {
		t.Errorf("a walled second matter: %+v", q)
	}
	if q := got.Questions[1]; q.Restricted || q.Matter != "P" {
		t.Errorf("the others: %+v", q)
	}
	if raw := w.call(200, boss, "GET", "/v1/technical/models", ""); !strings.Contains(raw, `"research_answer"`) {
		t.Errorf("models: %s", raw)
	}
}

func TestTheAdminViewOfQuestionsHoldsNoWords(t *testing.T) {
	w := setup(t)
	var columns string
	if err := w.admin.QueryRow(context.Background(), "SELECT string_agg(attname, ' ' ORDER BY attnum) FROM pg_attribute WHERE attrelid='research.admin_questions'::regclass AND attnum>0").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if want := "id at finished_at state who restricted matter client removed retried"; columns != want {
		t.Errorf("the view holds %q, want %q", columns, want)
	}
}
