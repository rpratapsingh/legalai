package api

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/preferences"
	"legalai.local/legalai/services/core/internal/skills"
)

func skillJSON(name, text, format string, fromMatter bool) string {
	raw, _ := json.Marshal(map[string]any{"name": name, "text": text, "format": format, "fromMatter": fromMatter})
	return string(raw)
}

func (o *testFirm) skills(who uuid.UUID) (out SkillList) {
	o.t.Helper()
	if err := json.Unmarshal([]byte(o.ok(200, who, "GET", "/skills", "")), &out); err != nil {
		o.t.Fatal(err)
	}
	return out
}

// run reads a skill as the services that run one do.
func (o *testFirm) run(firm, who, id uuid.UUID) (got string) {
	o.t.Helper()
	pub, key, _ := ed25519.GenerateKey(nil)
	token, _ := authz.Issue(key, firm, who, time.Now())
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(authz.Header, token)
	authz.Require(pub)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		out, err := (&preferences.Server{DB: o.db}).ReadSkill(r.Context(), &pb.ReadSkillRequest{Id: id.String()})
		if got = out.GetText(); err != nil {
			got = status.Code(err).String()
		}
	})).ServeHTTP(httptest.NewRecorder(), r)
	return got
}

func TestASkillIsItsOwnersUntilTheFirmApprovesIt(t *testing.T) {
	o := newOffice(t)
	o.ok(204, o.boss, "PUT", "/people/"+o.vera.String()+"/approver", `{"approver":true}`)
	id, v1, v2 := uuid.New(), uuid.New(), uuid.New()
	at := "/skills/" + id.String()
	words := skillJSON("Reply to a notice", "Answer each point in turn.", "Re: [[subject]]", true)
	o.ok(204, o.asha, "PUT", at, words)
	o.ok(204, o.asha, "PUT", at, words) // the same again
	if got := o.skills(o.asha); len(got.Skills) != 1 || got.Skills[0].Shared != nil || !got.Skills[0].FromMatter || got.Most != skills.Most {
		t.Fatalf("mine: %+v", got)
	}
	for _, who := range []uuid.UUID{o.omar, o.vera, o.boss, o.eve} {
		if got := o.skills(who); len(got.Skills)+len(got.Firm) != 0 {
			t.Errorf("someone else sees %+v", got)
		}
		o.ok(404, who, "DELETE", at, "")
		o.ok(404, who, "POST", at+"/share", `{"versionId":"`+v1.String()+`"}`)
	}

	// Another name of theirs, a second one with the same name, and what cannot be saved.
	o.ok(409, o.asha, "PUT", "/skills/"+uuid.NewString(), skillJSON("REPLY to a notice", "x", "", false))
	for _, bad := range []string{skillJSON("", "x", "", false), skillJSON("a\nb", "x", "", false), skillJSON("a", " ", "", false), skillJSON("a", "x", "[[open", false),
		skillJSON(strings.Repeat("n", skills.MostName+1), "x", "", false), skillJSON("a", strings.Repeat("t", skills.MostText+1), "", false), skillJSON("a", "x", strings.Repeat("f", skills.MostFormat+1), false)} {
		o.ok(400, o.asha, "PUT", "/skills/"+uuid.NewString(), bad)
	}
	// What came from a matter stays marked, whatever is sent later.
	o.ok(204, o.asha, "PUT", at, skillJSON("Reply to a notice", "Answer each point in turn.", "Re: [[subject]]", false))

	// Shared, it waits for someone else to approve it. An admin has no say in it.
	o.ok(204, o.asha, "POST", at+"/share", `{"versionId":"`+v1.String()+`"}`)
	o.ok(204, o.asha, "POST", at+"/share", `{"versionId":"`+v1.String()+`"}`) // the same again
	if s := o.skills(o.asha).Skills[0].Shared; s == nil || s.State != ShareSuggested || s.Changed || s.Live {
		t.Errorf("shared: %+v", s)
	}
	if n := len(o.skills(o.omar).Firm); n != 0 {
		t.Errorf("%d are offered before anyone approved them", n)
	}
	item := o.ok(200, o.vera, "GET", "/library/"+id.String(), "")
	for _, want := range []string{`"kind":"skill"`, `"fromMatter":true`, `"format":"Re: [[subject]]"`, `"text":"Answer each point in turn."`} {
		if !strings.Contains(item, want) {
			t.Errorf("the approver does not see %s in %s", want, item)
		}
	}
	decide := "/library-versions/" + v1.String() + "/decision"
	o.ok(404, o.boss, "POST", decide, approveIt)
	o.ok(404, o.asha, "POST", decide, approveIt)
	o.ok(204, o.vera, "POST", decide, approveIt)
	if got := o.skills(o.omar).Firm; len(got) != 1 || got[0].Id != id || got[0].Name != "Reply to a notice" || !got[0].HasFormat {
		t.Errorf("the firm is offered %+v", got)
	}
	if got := o.skills(o.asha); len(got.Firm) != 0 || got.Skills[0].Shared.State != ShareApproved {
		t.Errorf("its owner sees it twice or not as approved: %+v", got)
	}
	if got := o.skills(o.eve); len(got.Firm) != 0 {
		t.Error("another firm is offered it")
	}

	// A change stays private until it is shared again, and the firm keeps the old one.
	o.ok(204, o.asha, "PUT", at, skillJSON("Reply to a notice", "Be brief.", "", false))
	if s := o.skills(o.asha).Skills[0].Shared; !s.Changed {
		t.Error("the change does not show")
	}
	o.ok(204, o.asha, "POST", at+"/share", `{"versionId":"`+v2.String()+`"}`)
	if s := o.skills(o.asha).Skills[0].Shared; s.State != ShareSuggested || !s.Live {
		t.Errorf("its owner does not see that the earlier one is still offered: %+v", s)
	}
	if got := o.skills(o.omar).Firm; len(got) != 1 || !got[0].HasFormat {
		t.Errorf("a suggestion replaced what was approved: %+v", got)
	}
	// What runs is one's own words, and the approved ones for everyone else.
	other := uuid.New()
	o.ok(204, o.omar, "PUT", "/skills/"+other.String(), skillJSON("Private", "Only Omar's.", "", false))
	for _, c := range []struct {
		firm, who, id uuid.UUID
		want          string
	}{
		{o.firm, o.asha, id, "Be brief."}, {o.firm, o.omar, id, "Answer each point in turn."}, {o.other, o.eve, id, "NotFound"},
		{o.firm, o.omar, other, "Only Omar's."}, {o.firm, o.asha, other, "NotFound"}, {o.firm, o.boss, other, "NotFound"}, {o.firm, o.asha, uuid.New(), "NotFound"},
	} {
		if got := o.run(c.firm, c.who, c.id); got != c.want {
			t.Errorf("running it gave %q, want %q", got, c.want)
		}
	}
	// Deleting one's own leaves the firm's.
	o.ok(204, o.asha, "DELETE", at, "")
	if got := o.skills(o.asha); len(got.Skills) != 0 || len(got.Firm) != 1 {
		t.Errorf("after deleting: %+v", got)
	}
	o.ok(204, o.vera, "PUT", "/library/"+id.String()+"/retired", `{"retired":true}`)
	if got := o.skills(o.omar); len(got.Firm) != 0 {
		t.Error("a retired one is offered")
	}
}

func TestAPersonKeepsAFewSkills(t *testing.T) {
	o := newOffice(t)
	for range skills.Most {
		o.ok(204, o.asha, "PUT", "/skills/"+uuid.NewString(), skillJSON(uuid.NewString(), "x", "", false))
	}
	o.ok(400, o.asha, "PUT", "/skills/"+uuid.NewString(), skillJSON("one more", "x", "", false))
	o.ok(204, o.omar, "PUT", "/skills/"+uuid.NewString(), skillJSON("one more", "x", "", false))
}
