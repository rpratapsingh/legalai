package library

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/services/corpus/internal/acts"
)

func TestASectionAsItStoodOnADay(t *testing.T) {
	ctx := context.Background()
	s := &Server{Library: &Library{DB: corpusDB(t)}}
	get := func(act, section, on string) (*cpb.GetSectionResponse, error) {
		return s.GetSection(ctx, &cpb.GetSectionRequest{Act: act, Section: section, On: on})
	}
	if _, err := get("Tenancy Act", "5", ""); status.Code(err) != codes.NotFound || !strings.Contains(err.Error(), "no text of any Act") {
		t.Errorf("an empty library says so: %v", err)
	}
	a, err := acts.Read("../../../../evals/acts/invented-tenancy-act.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if c, err := s.Library.LoadAct(ctx, a); err != nil || c != (LoadedAct{Sections: 7, Versions: 13}) {
		t.Fatalf("%+v %v", c, err)
	}
	const act = "The Invented Tenancy Act"
	for _, c := range []struct{ section, on, state, words, until string }{
		{"5", "2009-12-31", "in_force", "fifteen days", "2010-01-01"}, // the last day of the old text
		{"5", "2010-01-01", "in_force", "thirty days", ""},            // the first day of the new one
		{"5", "", "in_force", "thirty days", ""},
		{"5", "2001-03-31", "before", "", ""},
		{"6a", "2014-06-01", "in_force", "two months", "2015-04-01"},
		{"6A", "2016-01-01", "renumbered", "", ""},
		{"7", "2016-01-01", "in_force", "within thirty days", ""},
		{"8", "2012-08-15", "in_force", "enter the premises", "2012-08-16"},
		{"8", "2012-08-16", "struck_down", "", ""},
		{"9", "2020-01-01", "omitted", "", ""},
		{"10", "2020-01-01", "not_yet", "online", ""},
		{"11", "2010-05-05", "unknown", "", "2016-01-01"},
	} {
		r, err := get(act, c.section, c.on)
		if err != nil {
			t.Errorf("section %s on %s: %v", c.section, c.on, err)
			continue
		}
		v := r.Version
		if v.State != c.state || !strings.Contains(v.Text, c.words) || (c.words == "") != (v.Text == "") || v.Until != c.until || !r.Act.Invented {
			t.Errorf("section %s on %q: got %+v, want %+v", c.section, c.on, v, c)
		}
	}
	for name, c := range map[string]struct {
		act, section, on string
		want             codes.Code
	}{
		"another Act": {"Contract Act", "5", "", codes.NotFound}, "no such section": {act, "99", "", codes.NotFound}, "a bad date": {act, "5", "1 May 2010", codes.InvalidArgument},
		"no name": {"the Act", "5", "", codes.NotFound}, "another year": {"Invented Tenancy Act, 1950", "5", "", codes.NotFound},
	} {
		if _, err := get(c.act, c.section, c.on); status.Code(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A correction keeps what was cited and replaces what is current.
	cited, _ := get(act, "5", "2015-01-01")
	if c, err := s.Library.LoadAct(ctx, a); err != nil || c.Replaced != 0 {
		t.Errorf("the same file again changes nothing: %+v %v", c, err)
	}
	a.Sections[0].Versions[1].Text = "No landlord shall evict a tenant without giving sixty days' notice in writing."
	if c, err := s.Library.LoadAct(ctx, a); err != nil || c.Replaced != 1 {
		t.Fatalf("%+v %v", c, err)
	}
	if now, _ := get(act, "5", "2015-01-01"); !strings.Contains(now.Version.Text, "sixty") || now.Version.Id == cited.Version.Id {
		t.Errorf("the correction is not used: %+v", now.Version)
	}
	h, err := s.GetSectionHistory(ctx, &cpb.GetSectionHistoryRequest{VersionId: cited.Version.Id})
	if err != nil || !h.Corrected || !strings.Contains(h.Cited.Text, "thirty") || len(h.Versions) != 2 || !strings.Contains(h.Versions[1].Text, "sixty") {
		t.Errorf("an old answer must open what it cited: %+v %v", h, err)
	}
	if _, err := s.GetSectionHistory(ctx, &cpb.GetSectionHistoryRequest{VersionId: uuid.NewString()}); status.Code(err) != codes.NotFound {
		t.Errorf("unknown version: %v", err)
	}

	// Two Acts that fit one name are never guessed between.
	b := a
	b.Key, b.Title = "invented-tenancy-act-1990", "Invented Tenancy Act, 1990"
	if _, err := s.Library.LoadAct(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := get(act, "5", ""); status.Code(err) != codes.NotFound || !strings.Contains(err.Error(), "More than one") {
		t.Errorf("a name that fits two Acts: %v", err)
	}
	if r, err := get("Invented Tenancy Act, 1990", "5", ""); err != nil || r.Act.Title != b.Title {
		t.Errorf("the year settles it: %+v %v", r, err)
	}
}

// The database refuses what the file check would have refused.
func TestTheDatabaseRefusesAnUnapprovedAct(t *testing.T) {
	db := corpusDB(t)
	_, err := db.Exec(context.Background(), `INSERT INTO corpus.acts (id,key,title,invented,source,source_url,read_on,checked_until,approved_by,approval) VALUES ($1,'real','Real Act',false,'somewhere','https://example.org',$2,$2,'','')`, uuid.New(), time.Now())
	if err == nil {
		t.Error("an Act without approval was stored")
	}
}
