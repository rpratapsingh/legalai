package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
)

// ReadTogether stands in for core's: it refuses while the firm's switch is off.
func (a *activity) ReadTogether(_ context.Context, in *corepb.ReadTogetherRequest, _ ...grpc.CallOption) (*corepb.ReadTogetherResponse, error) {
	if a.during != nil {
		a.during()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.together {
		return nil, status.Error(codes.NotFound, "not found")
	}
	if in.NoQuestion {
		a.logs = append(a.logs, "wording:"+in.SecondMatterId)
		return &corepb.ReadTogetherResponse{Name: "First", SecondName: "Second"}, nil
	}
	a.logs = append(a.logs, "together:"+in.SecondMatterId)
	return &corepb.ReadTogetherResponse{Name: "First", SecondName: "Second"}, nil
}

// another adds a matter of another client that these people can open.
func (w *world) another(who ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	client, matter := uuid.New(), uuid.New()
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'D',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Second','litigation')", matter, w.firm, client)
	for _, p := range who {
		w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", w.firm, matter, p)
	}
	return matter
}

func (w *world) thread(who uuid.UUID, id string) (t Thread) {
	w.t.Helper()
	if err := json.Unmarshal([]byte(w.call(200, who, "GET", "/v1/threads/"+id, "")), &t); err != nil {
		w.t.Fatal(err)
	}
	return t
}

func TestOnlyPeopleWhoCanOpenBothSeeAThreadThatReadsTwoMatters(t *testing.T) {
	w := setup(t)
	w.member(w.bilal, "editor")
	second := w.another(w.asha)
	questions := "/v1/matters/" + w.proj.String() + "/questions"
	with := func(id, more string) string {
		return `{"id":"` + id + `","text":"Which notice is stricter?","secondMatterId":"` + second.String() + `"` + more + `}`
	}
	// The firm has not allowed it: refused, and nothing is left behind.
	w.call(404, w.asha, "POST", questions, with(uuid.NewString(), ""))
	if n := len(w.list(w.asha)); n != 0 {
		t.Errorf("a refused question left %d threads", n)
	}
	w.used.together = true
	w.call(400, w.asha, "POST", questions, `{"id":"`+uuid.NewString()+`","text":"itself","secondMatterId":"`+w.proj.String()+`"}`)
	// Core is not the only guard: the database refuses someone who can open only one.
	w.call(404, w.bilal, "POST", questions, with(uuid.NewString(), ""))

	q, thread := w.ask(`,"secondMatterId":"` + second.String() + `"`)
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	defer res.Body.Close()
	w.e.next <- "The second notice is stricter."
	close(w.e.next)
	w.until(res, "event: end")
	if got := w.e.last(nil); got.Second.ID != second.String() || got.Second.Name != "Second" || got.Name != "First" {
		t.Errorf("the writer was asked %+v", got)
	}
	mine := w.thread(w.asha, thread)
	if mine.SecondMatterId == nil || *mine.SecondMatterId != second || mine.MayAddMatter || mine.Questions[0].SecondMatterId == nil {
		t.Errorf("the thread says %+v", mine)
	}
	if l := w.list(w.asha); len(l) != 1 || l[0].SecondMatterId == nil {
		t.Errorf("my threads: %+v", l)
	}

	// Bilal can open the first matter only, and cannot tell the thread from a missing one.
	unseen := func(why string) {
		t.Helper()
		missing := w.call(404, w.bilal, "GET", "/v1/threads/"+uuid.NewString(), "")
		if got := w.call(404, w.bilal, "GET", "/v1/threads/"+thread, ""); got != missing {
			t.Errorf("%s: %s", why, got)
		}
		w.call(404, w.bilal, "GET", "/v1/questions/"+q+"/events", "")
		w.call(404, w.bilal, "POST", "/v1/questions/"+q+"/stop", "")
		w.call(404, w.bilal, "PUT", "/v1/threads/"+thread+"/pin", "")
		w.call(404, w.bilal, "POST", questions, `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"and then?"}`)
		w.call(404, w.bilal, "POST", questions, `{"id":"`+uuid.NewString()+`","text":"look there","readThreads":["`+thread+`"]}`)
		if got := w.call(200, w.bilal, "GET", "/v1/matters/"+w.proj.String()+"/threads", ""); strings.Contains(got, thread) || len(w.search(w.bilal, "stricter")) != 0 {
			t.Errorf("%s: it is listed or found", why)
		}
	}
	unseen("not on the second matter")
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", w.firm, second, w.bilal)
	if got := w.thread(w.bilal, thread); len(got.Questions) != 1 || len(got.Questions[0].Paragraphs) != 1 {
		t.Errorf("someone on both reads %+v", got)
	}
	w.sql("DELETE FROM core.matter_members WHERE matter_id=$1 AND person_id=$2", second, w.bilal)
	unseen("taken off the second matter")

	// The other matter alone does not open it either.
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", w.firm, second, w.bilal)
	w.sql("DELETE FROM core.matter_members WHERE matter_id=$1 AND person_id=$2", w.proj, w.bilal)
	w.call(404, w.bilal, "GET", "/v1/threads/"+thread, "")

	// A thread of the first matter alone cannot take in what was said in it.
	w.call(404, w.asha, "POST", questions, `{"id":"`+uuid.NewString()+`","text":"look there","readThreads":["`+thread+`"]}`)
	// Turned off again, it stays readable and takes no new question.
	w.used.together = false
	w.call(200, w.asha, "GET", "/v1/threads/"+thread, "")
	w.call(404, w.asha, "POST", questions, `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"and then?"}`)
}

func TestAddingAMatterToAThread(t *testing.T) {
	w := setup(t)
	close(w.e.next) // every answer ends at once
	w.member(w.bilal, "editor")
	w.used.together = true
	second, third := w.another(w.asha, w.bilal), w.another(w.asha)
	ask := func(want int, who uuid.UUID, thread, more string) {
		t.Helper()
		w.call(want, who, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"Next?"`+more+`}`)
	}
	add := func(m uuid.UUID) string { return `,"secondMatterId":"` + m.String() + `"` }

	_, thread := w.ask("")
	if !w.thread(w.asha, thread).MayAddMatter || w.thread(w.bilal, thread).MayAddMatter {
		t.Error("only its author may add a matter")
	}
	ask(400, w.bilal, thread, add(second))
	ask(202, w.asha, thread, add(third))
	// Everything in it closes to Bilal, also what was asked before.
	w.call(404, w.bilal, "GET", "/v1/threads/"+thread, "")
	if n := w.count("SELECT count(*) FROM research.questions WHERE thread_id=$1 AND second_matter_id=$2", thread, third); n != 1 {
		t.Errorf("%d questions say they read the second matter", n)
	}
	ask(400, w.asha, thread, add(second)) // one more is too many
	ask(202, w.asha, thread, "")          // and it still reads both without being told
	if n := w.count("SELECT count(*) FROM research.questions WHERE thread_id=$1 AND second_matter_id=$2", thread, third); n != 2 {
		t.Errorf("%d questions say they read the second matter", n)
	}

	// Once a colleague asked in it, nobody can close it to them.
	_, shared := w.ask("")
	ask(202, w.bilal, shared, "")
	if w.thread(w.asha, shared).MayAddMatter {
		t.Error("a thread a colleague asked in can be closed to them")
	}
	ask(400, w.asha, shared, add(third))
	w.call(200, w.bilal, "GET", "/v1/threads/"+shared, "")
}

// Two people in one thread take turns, so nobody's own question is closed to them.
func TestAColleagueWhoAsksWhileAMatterIsAdded(t *testing.T) {
	w := setup(t)
	close(w.e.next)
	w.member(w.bilal, "editor")
	w.used.together = true
	second := w.another(w.asha)
	_, thread := w.ask("")
	path := "/v1/matters/" + w.proj.String() + "/questions"
	done := make(chan int)
	w.used.during = func() {
		w.used.during = nil
		go func() {
			res := w.open(w.bilal, "POST", path, `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"And mine?"}`, "")
			res.Body.Close()
			done <- res.StatusCode
		}()
		select {
		case code := <-done:
			t.Errorf("the colleague did not wait: %d", code)
		case <-time.After(300 * time.Millisecond):
		}
	}
	w.call(202, w.asha, "POST", path, `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"Next?","secondMatterId":"`+second.String()+`"}`)
	if code := <-done; code != 404 {
		t.Errorf("the colleague asked in a closed thread: %d", code)
	}
	if n := w.count("SELECT count(*) FROM research.questions WHERE thread_id=$1 AND asked_by=$2", thread, w.bilal); n != 0 {
		t.Errorf("%d questions their author cannot open", n)
	}
}

// What an agent wrote in a thread is open to everyone on the matter, and stays so.
func TestAThreadWithATaskTakesNoMatter(t *testing.T) {
	w := setup(t)
	close(w.e.next)
	w.used.together = true
	second := w.another(w.asha)
	_, thread := w.ask("")
	w.sql("UPDATE research.threads SET has_task=true WHERE id=$1", thread)
	if w.thread(w.asha, thread).MayAddMatter {
		t.Error("a matter may be added to a thread with a task")
	}
	w.call(400, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"Next?","secondMatterId":"`+second.String()+`"}`)
}

func TestARefusedQuestionTiesNoMattersTogether(t *testing.T) {
	w := setup(t)
	w.used.together = true
	second := w.another(w.asha)
	path := "/v1/matters/" + w.proj.String()
	more := `,"secondMatterId":"` + second.String() + `"`
	w.call(404, w.asha, "POST", path+"/questions", `{"id":"`+uuid.NewString()+`","text":"Which?","readThreads":["`+uuid.NewString()+`"]`+more+`}`)
	if got := strings.Join(w.used.logs, ","); got != "" {
		t.Errorf("core was told %s", got)
	}
	// A clearer wording is recorded under both, so it needs the same yes. Nothing was asked yet.
	w.used.together = false
	w.call(404, w.asha, "POST", path+"/clearer-question", `{"text":"Which?"`+more+`}`)
}

func TestAThreadNamedEarlierSaysWhatItReadsNow(t *testing.T) {
	w := setup(t)
	close(w.e.next)
	w.used.together = true
	second := w.another(w.asha)
	_, named := w.ask("")
	_, thread := w.ask(`,"readThreads":["` + named + `"]`)
	if got := w.thread(w.asha, thread).Questions[0].ReadThreads; len(got) != 1 || got[0].SecondMatterId != nil {
		t.Errorf("at first %+v", got)
	}
	w.call(202, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","threadId":"`+named+`","text":"Next?","secondMatterId":"`+second.String()+`"}`)
	if got := w.thread(w.asha, thread).Questions[0].ReadThreads; len(got) != 1 || got[0].SecondMatterId == nil || *got[0].SecondMatterId != second {
		t.Errorf("then %+v", got)
	}
}

func (w *world) count(q string, a ...any) (n int) {
	w.t.Helper()
	if err := w.admin.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
