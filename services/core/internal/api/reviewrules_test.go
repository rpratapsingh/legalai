package api

import (
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/services/core/internal/preferences"
)

func TestReviewRulesAreTheFirms(t *testing.T) {
	v := newVault(t)
	const all = "/review-rules"
	v.sql("UPDATE core.people SET is_admin=true WHERE id=$1", v.asha)
	id := uuid.NewString()
	body := `{"id":"` + id + `","text":" Evidence before conclusions. "}`
	v.ok(404, v.bilal, "POST", all, body)
	v.ok(204, v.asha, "POST", all, body)
	v.ok(204, v.asha, "POST", all, body) // the same request again
	v.ok(400, v.asha, "POST", all, `{"id":"`+uuid.NewString()+`","text":" "}`)
	v.ok(404, v.bilal, "PUT", all+"/"+id, `{"text":"Anything goes."}`)
	v.ok(204, v.asha, "PUT", all+"/"+id, `{"text":"Evidence first."}`)
	v.ok(404, v.asha, "PUT", all+"/"+uuid.NewString(), `{"text":"Evidence first."}`)
	if got := v.ok(200, v.bilal, "GET", all, ""); strings.Count(got, `"text"`) != 1 || !strings.Contains(got, `"Evidence first."`) {
		t.Errorf("a colleague sees %s", got)
	}

	// Another firm neither sees nor gets it.
	firm, other := uuid.New(), uuid.New()
	v.sql("INSERT INTO core.firms VALUES ($1,'G')", firm)
	v.sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,'g@example.test',true)", other, firm)
	told := func(in, person uuid.UUID) (rules []string) {
		r := httptest.NewRequest("GET", "/", nil)
		token, _ := authz.Issue(v.key, in, person, time.Now())
		r.Header.Set(authz.Header, token)
		authz.Require(v.key.Public().(ed25519.PublicKey))(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			out, err := (&preferences.Server{DB: v.db}).ListPreferences(r.Context(), &pb.ListPreferencesRequest{})
			if err != nil {
				t.Fatal(err)
			}
			rules = out.ReviewRules
		})).ServeHTTP(httptest.NewRecorder(), r)
		return rules
	}
	if got := told(v.firm, v.bilal); len(got) != 1 || got[0] != "Evidence first." {
		t.Errorf("the services are told %q", got)
	}
	if got := told(firm, other); len(got) != 0 {
		t.Errorf("another firm is told %q", got)
	}

	for i := range 9 {
		v.ok(204, v.asha, "POST", all, fmt.Sprintf(`{"id":"%s","text":"n%d"}`, uuid.NewString(), i))
	}
	v.ok(400, v.asha, "POST", all, `{"id":"`+uuid.NewString()+`","text":"One too many"}`)
	v.ok(404, v.bilal, "DELETE", all+"/"+id, "")
	v.ok(204, v.asha, "DELETE", all+"/"+id, "")
	v.ok(404, v.asha, "DELETE", all+"/"+id, "")
	if got := v.one(`SELECT string_agg(action||detail::text, ' ') FROM core.activity WHERE action LIKE 'firm.review_rule%'`); strings.Count(got, "firm.review_rule") != 12 || strings.Contains(got, "vidence") {
		t.Errorf("the log holds %s", got)
	}
}
