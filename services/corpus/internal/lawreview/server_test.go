package lawreview

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/corpus/internal/library"
)

type law struct {
	entry library.Entry
	saved []string
	err   error
}

func (l *law) Queue(_ context.Context, state string, _ int) ([]library.Entry, map[string]int, error) {
	if state != "open" {
		return nil, map[string]int{"open": 1}, l.err
	}
	return []library.Entry{l.entry}, map[string]int{"open": 1}, l.err
}
func (l *law) Open(_ context.Context, id uuid.UUID) (library.Entry, []*cpb.Passage, []library.Decision, error) {
	if id != l.entry.ID {
		return library.Entry{}, nil, nil, library.ErrNotFound
	}
	return l.entry, []*cpb.Passage{{Id: l.entry.Passage.String(), Text: "It is overruled."}, {Id: "next", Text: "Appeal allowed."}}, []library.Decision{{Decision: "rejected", Reviewer: "someone else"}}, nil
}
func (l *law) Decide(_ context.Context, id uuid.UUID, decision, note, who string) error {
	if id != l.entry.ID {
		return library.ErrNotFound
	}
	l.saved = append(l.saved, decision+" "+note+" "+who)
	return nil
}

func (l *law) QueueCodes(_ context.Context, state string, _ int) ([]library.CodeReview, map[string]int, error) {
	return []library.CodeReview{{ID: l.entry.ID, State: state, Kind: "new", OldCode: "IPC", NewCode: "BNS", NewSection: "111", Topic: "Organised crime"}}, map[string]int{"open": 7}, l.err
}
func (l *law) CodeHistory(context.Context, uuid.UUID) ([]library.Decision, error) {
	return []library.Decision{{Decision: "confirmed", Reviewer: "someone else"}}, nil
}
func (l *law) DecideCode(ctx context.Context, id uuid.UUID, decision, note, who string) error {
	return l.Decide(ctx, id, "code "+decision, note, who)
}

func TestOnlyAReviewerReviews(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	me := uuid.New()
	ours, _ := authz.IssueReviewer(key, uuid.New(), me, time.Now())
	lawyer, _ := authz.Issue(key, uuid.New(), uuid.New(), time.Now())
	l := &law{entry: library.Entry{Later: library.Later{ID: uuid.New(), Kind: "overruled", Sentence: "It is overruled.", Passage: uuid.New(), In: library.Brief{Title: "C versus D"}}, State: "open", Of: library.Brief{Title: "A versus B"}, TimesCited: 12}}
	srv := httptest.NewServer(New(l, pub))
	t.Cleanup(srv.Close)
	call := func(token string, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1/law-review"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Errorf("%s %s answered %d, want %d: %s", method, path, res.StatusCode, want, b)
		}
		return string(b)
	}
	one := "/" + l.entry.ID.String()
	for _, path := range []string{"", one} {
		call(lawyer, 404, "GET", path, "")
		call("", 401, "GET", path, "")
	}
	call(lawyer, 404, "POST", one, `{"decision":"confirmed"}`)
	if len(l.saved) != 0 {
		t.Fatal("a firm's lawyer changed what every firm sees")
	}
	if got := call(ours, 200, "GET", "", ""); !strings.Contains(got, `"timesCited":12`) || !strings.Contains(got, `"open":1`) {
		t.Errorf("the queue gave %s", got)
	}
	if got := call(ours, 200, "GET", one, ""); strings.Count(got, `"found":true`) != 1 || !strings.Contains(got, `"mine":false`) || strings.Contains(got, "someone else") {
		t.Errorf("the entry gave %s", got)
	}
	call(ours, 400, "GET", "?state=everything", "")
	call(ours, 404, "GET", "/"+uuid.NewString(), "")
	call(ours, 400, "POST", one, `{"decision":"good law"}`)
	call(ours, 204, "POST", one, `{"decision":"confirmed","note":" Read it. "}`)
	if want := "confirmed Read it. " + me.String(); len(l.saved) != 1 || l.saved[0] != want {
		t.Errorf("saved %q, want %q", l.saved, want)
	}
	// The rows on the criminal codes follow the same rules.
	codes := "-codes" + one
	call(lawyer, 404, "GET", "-codes", "")
	call(lawyer, 404, "POST", codes, `{"decision":"confirmed"}`)
	if got := call(ours, 200, "GET", "-codes", ""); !strings.Contains(got, `"open":7`) || !strings.Contains(got, `"section":"111"`) {
		t.Errorf("the code queue gave %s", got)
	}
	if got := call(ours, 200, "GET", codes, ""); !strings.Contains(got, `"mine":false`) || strings.Contains(got, "someone else") {
		t.Errorf("the history gave %s", got)
	}
	call(ours, 400, "POST", codes, `{"decision":"maybe"}`)
	call(ours, 204, "POST", codes, `{"decision":"rejected"}`)
	if len(l.saved) != 2 || l.saved[1] != "code rejected  "+me.String() {
		t.Errorf("saved %q", l.saved)
	}
	l.err = errors.New("down")
	call(ours, 500, "GET", "", "")
}
