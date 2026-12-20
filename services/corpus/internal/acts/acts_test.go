package acts

import (
	"strings"
	"testing"
)

func invented(t *testing.T) Act {
	t.Helper()
	a, err := Read("../../../../evals/acts/invented-tenancy-act.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Unapproved text must not enter by accident, however the file is written.
func TestAnActNeedsASourceAndAnApproval(t *testing.T) {
	for name, c := range map[string]struct {
		change func(a *Act)
		want   string
	}{
		"a real Act without approval":        {func(a *Act) { a.Invented = false; a.Title = "Tenancy Act, 2001"; a.Source.URL = "https://example.org" }, "written approval"},
		"a real Act called invented":         {func(a *Act) { a.Title = "Tenancy Act, 2001" }, `starts with "Invented"`},
		"an invented Act with a real source": {func(a *Act) { a.Source.URL = "https://example.org" }, "no web address"},
		"no source":                          {func(a *Act) { a.Source.Name = "" }, "where the text came from"},
		"approval without a place": {func(a *Act) {
			a.Invented = false
			a.Source.URL = "https://example.org"
			a.Approval.By = "Counsel"
			a.Approval.On = a.Checked
		}, "written approval"},
		"two sections with one number":      {func(a *Act) { a.Sections[1].Number = "5" }, "there twice"},
		"versions out of order":             {func(a *Act) { a.Sections[0].Versions[1].From = a.Sections[0].Versions[0].From }, "start later"},
		"a change without a reason":         {func(a *Act) { a.Sections[0].Versions[1].Changed = "" }, "what changed it"},
		"text of a section that was struck": {func(a *Act) { a.Sections[3].Versions[1].Text = "Still here." }, "no text of its own"},
		"renumbered to nowhere":             {func(a *Act) { a.Sections[1].Versions[1].Became = "99" }, "which section it became"},
		"no text":                           {func(a *Act) { a.Sections[0].Versions[0].Text = " " }, "has no text"},
		"too long":                          {func(a *Act) { a.Sections[0].Versions[0].Text = strings.Repeat("a", longest+1) }, "by sub-section"},
		"an unknown state":                  {func(a *Act) { a.Sections[0].Versions[0].State = "fine" }, "not a state"},
	} {
		a := invented(t)
		if c.change(&a); a.Check() == nil || !strings.Contains(a.Check().Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, a.Check(), c.want)
		}
	}
	a := invented(t)
	a.Invented, a.Title, a.Source.URL = false, "Tenancy Act, 2001", "https://example.org"
	a.Approval.By, a.Approval.On, a.Approval.Reference = "Counsel", a.Checked, "Opinion 4, in the legal folder"
	if err := a.Check(); err != nil {
		t.Errorf("an approved Act was refused: %v", err)
	}
}
