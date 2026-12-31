package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"legalai.local/legalai/services/research/internal/answer"
)

// askLaw asks a question that belongs to no matter.
func (w *world) askLaw(want int, who uuid.UUID, extra string) (question, thread string) {
	w.t.Helper()
	question = uuid.NewString()
	var s Started
	_ = json.Unmarshal([]byte(w.call(want, who, "POST", "/v1/questions", `{"id":"`+question+`","text":"What is the notice period?"`+extra+`}`)), &s)
	return question, s.ThreadId.String()
}

func (w *world) list(who uuid.UUID) (out []ListedThread) {
	w.t.Helper()
	var l ListedThreads
	if err := json.Unmarshal([]byte(w.call(200, who, "GET", "/v1/threads", "")), &l); err != nil {
		w.t.Fatal(err)
	}
	return l.Threads
}

func (w *world) search(who uuid.UUID, words string) []ListedThread {
	w.t.Helper()
	body, _ := json.Marshal(map[string]string{"query": words})
	var l ListedThreads
	if err := json.Unmarshal([]byte(w.call(200, who, "POST", "/v1/threads/search", string(body))), &l); err != nil {
		w.t.Fatal(err)
	}
	return l.Threads
}

func TestAQuestionOfLawBelongsToItsAuthor(t *testing.T) {
	w := setup(t)
	q, thread := w.askLaw(202, w.asha, "")
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	defer res.Body.Close()
	w.e.next <- "A point of law."
	close(w.e.next)
	w.until(res, "event: end")
	if asked := w.e.last(nil); asked.Matter != "" || asked.LookIn != "law" || len(asked.Files) != 0 {
		t.Errorf("asked as %+v", asked)
	}
	path := "/v1/threads/" + thread
	if got := w.call(200, w.asha, "GET", path, ""); strings.Contains(got, "matterId") || !strings.Contains(got, "A point of law.") {
		t.Errorf("the author reads %s", got)
	}

	// Nobody else can tell it from one that does not exist, an admin of the firm included.
	w.member(w.bilal, "owner")
	w.sql("UPDATE core.people SET is_admin=true WHERE id=$1", w.bilal)
	missing := w.call(404, w.bilal, "GET", "/v1/threads/"+uuid.NewString(), "")
	if got := w.call(404, w.bilal, "GET", path, ""); got != missing {
		t.Errorf("a private thread can be told apart: %s", got)
	}
	w.call(404, w.bilal, "GET", "/v1/questions/"+q+"/events", "")
	w.call(404, w.bilal, "POST", "/v1/questions/"+q+"/stop", "")
	w.call(404, w.bilal, "PUT", path+"/pin", "")
	w.call(404, w.bilal, "DELETE", path, "")
	w.askLaw(404, w.bilal, `,"threadId":"`+thread+`"`)
	if n := len(w.list(w.bilal)) + len(w.search(w.bilal, "notice")); n != 0 {
		t.Errorf("a colleague finds %d private threads", n)
	}

	// It never mixes with a matter, in either direction.
	w.call(404, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"mix"}`)
	w.call(404, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+q+`","text":"the same id"}`)
	w.call(404, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","text":"look there","readThreads":["`+thread+`"]}`)
	w.call(400, w.asha, "POST", "/v1/matters/"+uuid.Nil.String()+"/questions", `{"id":"`+uuid.NewString()+`","text":"no matter"}`)
	_, ofMatter := w.ask("")
	w.askLaw(404, w.asha, `,"threadId":"`+ofMatter+`"`)
	w.call(404, w.asha, "DELETE", "/v1/threads/"+ofMatter, "")

	// The next question knows what was said before.
	w.askLaw(202, w.asha, `,"threadId":"`+thread+`"`)
	knows := func(q answer.Question) bool { return len(q.SoFar) == 1 }
	for end := time.Now().Add(5 * time.Second); !knows(w.e.last(knows)) && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if !knows(w.e.last(knows)) {
		t.Error("the thread so far was not read")
	}

	w.call(204, w.asha, "DELETE", path, "")
	w.call(404, w.asha, "GET", path, "")
	w.call(404, w.asha, "DELETE", path, "")
	var left int
	if err := w.admin.QueryRow(context.Background(), "SELECT count(*) FROM research.questions WHERE matter_id IS NULL").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d questions left, %v", left, err)
	}
}

func TestAQuestionOfLawReadsNothingElse(t *testing.T) {
	w := setup(t)
	// The database refuses it too, whatever our code does.
	thread := uuid.New()
	w.sql("INSERT INTO research.threads (id,firm_id,title,created_by) VALUES ($1,$2,'T',$3)", thread, w.firm, w.asha)
	for name, columns := range map[string]string{"files": `'both','{}','[]'`, "a file": `'law','{` + uuid.NewString() + `}','[]'`, "a thread": `'law','{}','[{"id":"x"}]'`} {
		if _, err := w.admin.Exec(context.Background(), `INSERT INTO research.questions (id,firm_id,thread_id,asked_by,body,confirmed,look_in,file_ids,read_threads) VALUES (gen_random_uuid(),$1,$2,$3,'Q',false,`+columns+`)`, w.firm, thread, w.asha); err == nil {
			t.Errorf("a question without a matter could read %s", name)
		}
	}
	q, _ := w.askLaw(202, w.asha, "")
	w.e.next <- "sum:From a file" // the engine's sum stands on a file
	select {
	case <-w.e.gone:
	case <-time.After(5 * time.Second):
		// The engine returns the database's refusal, which ends the answer.
	}
	if got := w.call(200, w.asha, "GET", "/v1/questions/"+q+"/events", ""); !strings.Contains(got, `"failed"`) || strings.Contains(got, "From a file") {
		t.Errorf("a file's words were kept: %s", got)
	}
	// Someone who has left the firm reads nothing, not even their own.
	w.sql("UPDATE core.people SET active=false WHERE id=$1", w.asha)
	w.call(404, w.asha, "GET", "/v1/threads/"+thread.String(), "")
	w.askLaw(404, w.asha, "")
	if n := len(w.list(w.asha)); n != 0 {
		t.Errorf("%d threads", n)
	}
}

func TestMyThreadsPinsAndSearch(t *testing.T) {
	w := setup(t)
	defer close(w.e.next)
	_, first := w.ask("")
	_, second := w.askLaw(202, w.asha, "")
	if got := w.list(w.asha); len(got) != 2 || got[0].Id.String() != second || got[0].MatterId != nil || got[1].MatterId == nil || *got[1].MatterId != w.proj {
		t.Fatalf("listed %+v", got)
	}
	w.call(204, w.asha, "PUT", "/v1/threads/"+first+"/pin", "")
	w.call(204, w.asha, "PUT", "/v1/threads/"+first+"/pin", "") // twice is once
	if got := w.list(w.asha); got[0].Id.String() != first || !got[0].Pinned || got[1].Pinned {
		t.Errorf("a pinned thread comes first: %+v", got)
	}
	if got := w.call(200, w.asha, "GET", "/v1/threads/"+first, ""); !strings.Contains(got, `"pinned":true`) {
		t.Error("the open thread does not know its pin")
	}
	w.call(404, w.bilal, "PUT", "/v1/threads/"+first+"/pin", "")
	w.member(w.bilal, "viewer")
	if len(w.list(w.bilal)) != 0 {
		t.Error("a colleague's thread is not mine until I ask in it or pin it")
	}
	if got := w.search(w.bilal, "LAW what"); len(got) != 1 || got[0].Id.String() != first || got[0].Pinned {
		t.Errorf("found %+v", got) // every word, in any order and case; the pin is Asha's
	}
	w.call(204, w.bilal, "PUT", "/v1/threads/"+first+"/pin", "")
	if len(w.list(w.bilal)) != 1 {
		t.Error("a pinned thread is listed")
	}
	w.call(204, w.asha, "DELETE", "/v1/threads/"+first+"/pin", "")
	if w.list(w.asha)[0].Pinned || !w.list(w.bilal)[0].Pinned {
		t.Error("one person's pin is another's")
	}
	for _, none := range []string{"law zebra", "100%", "w_at"} {
		if got := w.search(w.asha, none); len(got) != 0 {
			t.Errorf("%q found %+v", none, got)
		}
	}
	w.call(400, w.asha, "POST", "/v1/threads/search", `{"query":" x "}`)
	// Off the matter, the pin shows nothing.
	w.sql("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$4)", w.firm, w.bilal, w.proj, w.asha)
	if n := len(w.list(w.bilal)) + len(w.search(w.bilal, "law")); n != 0 {
		t.Errorf("behind a wall %d are shown", n)
	}
}
