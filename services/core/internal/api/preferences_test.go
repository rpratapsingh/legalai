package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPreferencesAreEachPersonsOwn(t *testing.T) {
	v := newVault(t)
	const all = "/preferences"
	mine := uuid.NewString()
	body := `{"id":"` + mine + `","text":" Begin with the conclusion. "}`
	v.ok(204, v.asha, "POST", all, body)
	v.ok(204, v.asha, "POST", all, body) // the same request again
	v.ok(400, v.asha, "POST", all, `{"id":"`+uuid.NewString()+`","text":"  "}`)
	v.ok(400, v.asha, "POST", all, `{"id":"`+uuid.NewString()+`","text":"`+strings.Repeat("x", 201)+`"}`)
	if got := v.ok(200, v.asha, "GET", all, ""); strings.Count(got, `"text"`) != 1 || !strings.Contains(got, `"Begin with the conclusion."`) {
		t.Errorf("mine: %s", got)
	}
	if got := v.ok(200, v.bilal, "GET", all, ""); strings.Contains(got, "conclusion") {
		t.Errorf("a colleague sees %s", got)
	}
	v.ok(404, v.bilal, "DELETE", all+"/"+mine, "")
	for i := range 9 {
		v.ok(204, v.asha, "POST", all, fmt.Sprintf(`{"id":"%s","text":"n%d"}`, uuid.NewString(), i))
	}
	v.ok(400, v.asha, "POST", all, `{"id":"`+uuid.NewString()+`","text":"One too many"}`)
	v.ok(204, v.asha, "DELETE", all+"/"+mine, "")
	v.ok(404, v.asha, "DELETE", all+"/"+mine, "")
}
