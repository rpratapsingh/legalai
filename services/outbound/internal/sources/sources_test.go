package sources

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/services/outbound/fake"
)

func start(t *testing.T) (*Server, *fake.Server) {
	t.Helper()
	f := &fake.Server{}
	at := httptest.NewServer(f)
	t.Cleanup(at.Close)
	s, err := New(fake.Sources(at.URL), fake.Token, true)
	if err != nil {
		t.Fatal(err)
	}
	return s, f
}

func TestASearchOfJudgments(t *testing.T) {
	s, f := start(t)
	r, err := s.Search(t.Context(), &pb.SearchRequest{Source: "indian_kanoon", Court: "delhi", Words: "dishonour of cheque"})
	if err != nil || len(r.Leads) != 2 {
		t.Fatal(r, err)
	}
	if l := r.Leads[0]; l.Title != "Example Traders vs Sample Mills Ltd" || l.Link != "https://indiankanoon.org/doc/900001/" || !strings.Contains(l.Detail, "delhi") {
		t.Errorf("%+v", l)
	}
	if strings.Contains(r.Leads[1].Detail, "alert") || strings.Contains(r.Leads[1].Detail, "<") {
		t.Errorf("markup came through: %q", r.Leads[1].Detail)
	}
	if got := f.Seen(); len(got) != 1 || got[0] != "POST /ik/search/?formInput=dishonour+of+cheque+doctypes%3Adelhi&pagenum=0" {
		t.Errorf("sent %q", got)
	}
}

func TestOnlyTheSitesOwnPagesAreLeads(t *testing.T) {
	s, _ := start(t)
	r, err := s.Search(t.Context(), &pb.SearchRequest{Source: "example_board", Words: "insider trading"})
	if err != nil || len(r.Leads) != 2 {
		t.Fatal(r, err)
	}
	for _, l := range r.Leads {
		if !strings.Contains(l.Link, "/board/") || strings.Contains(l.Link, "#") {
			t.Errorf("%+v", l)
		}
	}
}

func TestACaseFromItsCourt(t *testing.T) {
	s, f := start(t)
	c, err := s.FindCase(t.Context(), &pb.FindCaseRequest{Source: "example_court", CaseType: "CS(COMM)", Number: "412", Year: 2025})
	if err != nil {
		t.Fatal(err)
	}
	if c.Title != "Banyan Example Textiles Pvt. Ltd v. Orvane Example" || len(c.Petitioners) != 2 || c.FiledOn != "12-01-2025" || c.NextHearing != "18-02-2027" || c.CaseNumber != "CS(COMM) 412/2025" || c.Court != "High Court of Example" {
		t.Errorf("%+v", c)
	}
	if got := f.Seen(); len(got) != 1 || got[0] != "GET /court/case?type=CS%28COMM%29&no=412&year=2025" {
		t.Errorf("sent %q", got)
	}
	if _, err := s.FindCase(t.Context(), &pb.FindCaseRequest{Source: "example_court", CaseType: "CS(COMM)", Number: "404", Year: 2025}); status.Code(err) != codes.NotFound {
		t.Error(err)
	}
}

func TestWhatIsRefusedReachesNobody(t *testing.T) {
	s, f := start(t)
	for name, in := range map[string]*pb.SearchRequest{
		"no such source":     {Source: "elsewhere", Words: "cheque"},
		"a court's site":     {Source: "example_court", Words: "cheque"},
		"no court":           {Source: "indian_kanoon", Words: "cheque"},
		"an unknown court":   {Source: "indian_kanoon", Court: "delhi doctypes:laws", Words: "cheque"},
		"a court for a site": {Source: "example_board", Court: "delhi", Words: "cheque"},
		"a filter in words":  {Source: "indian_kanoon", Court: "delhi", Words: "cheque doctypes:laws"},
		"no words":           {Source: "indian_kanoon", Court: "delhi", Words: "  "},
		"too many words":     {Source: "indian_kanoon", Court: "delhi", Words: strings.Repeat("cheque ", 40)},
	} {
		if _, err := s.Search(t.Context(), in); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]*pb.FindCaseRequest{
		"another case type":  {Source: "example_court", CaseType: "&x=1", Number: "1", Year: 2025},
		"a number and words": {Source: "example_court", CaseType: "CS(COMM)", Number: "1&name=Banyan", Year: 2025},
		"no year":            {Source: "example_court", CaseType: "CS(COMM)", Number: "1"},
		"not a court":        {Source: "indian_kanoon", CaseType: "CS(COMM)", Number: "1", Year: 2025},
	} {
		if _, err := s.FindCase(t.Context(), in); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := f.Seen(); len(got) > 0 {
		t.Errorf("these went out: %q", got)
	}
}

func TestSettingsThatAreNotSafeStopTheStart(t *testing.T) {
	site := func(address string) string {
		return `[{"id":"a_site","name":"A site","kind":"site","address":"` + address + `"}]`
	}
	for name, c := range map[string]struct {
		settings, token string
		local, ok       bool
	}{
		"nothing set up":               {"", "", false, true},
		"an https site":                {site("https://www.example.gov.in/?q={words}"), "", false, true},
		"not https":                    {site("http://www.example.gov.in/?q={words}"), "", true, false},
		"this computer":                {site("http://127.0.0.1:1/?q={words}"), "", false, false},
		"this computer, for a test":    {site("http://127.0.0.1:1/?q={words}"), "", true, true},
		"the test cluster":             {site("http://standin.deps:5559/?q={words}"), "", true, true},
		"the test cluster's in a cell": {site("http://standin.deps:5559/?q={words}"), "", false, false},
		"no place for the words":       {site("https://www.example.gov.in/"), "", false, false},
		"words in the host":            {site("https://{words}.example.com/"), "", false, false},
		"a password in it":             {site("https://a:b@example.gov.in/?q={words}"), "", false, false},
		"not a list":                   {`{}`, "", false, false},
		"judgments without a token":    {`[{"id":"kanoon","name":"K","kind":"judgments","address":"https://api.example.org"}]`, "", false, false},
		"judgments with one":           {`[{"id":"kanoon","name":"K","kind":"judgments","address":"https://api.example.org"}]`, "t", false, true},
		"another kind":                 {`[{"id":"x_y","name":"K","kind":"web","address":"https://api.example.org/{words}"}]`, "", false, false},
	} {
		if _, err := New(c.settings, c.token, c.local); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAFailureIsLoggedWithoutTheWords(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed to another place") }))
	defer elsewhere.Close()
	for name, answer := range map[string]http.HandlerFunc{
		"an error": func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "secretword", 500) },
		"another place": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+"/secretword", http.StatusFound)
		},
		"too long": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(make([]byte, mostRead+10)) },
		"cut off": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("x"))
		},
	} {
		at := httptest.NewServer(answer)
		s, err := New(`[{"id":"a_site","name":"A site","kind":"site","address":"`+at.URL+`/?q={words}"}]`, "", true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Search(t.Context(), &pb.SearchRequest{Source: "a_site", Words: "secretword here"}); status.Code(err) != codes.Unavailable || strings.Contains(err.Error(), "secretword") {
			t.Errorf("%s: %v", name, err)
		}
		at.Close()
	}
	if s, err := New(`[{"id":"a_site","name":"A site","kind":"site","address":"http://127.0.0.1:1/?q={words}"}]`, "", true); err != nil {
		t.Fatal(err)
	} else if _, err := s.Search(t.Context(), &pb.SearchRequest{Source: "a_site", Words: "secretword here"}); status.Code(err) != codes.Unavailable {
		t.Error(err)
	}
	if strings.Contains(log.String(), "secretword") || strings.Count(log.String(), "a_site") != 5 {
		t.Errorf("the log holds:\n%s", log.String())
	}
}

func TestOurOwnNetworkCannotBeReached(t *testing.T) {
	for a, want := range map[string]bool{"8.8.8.8": true, "10.0.0.1": false, "172.16.3.4": false, "192.168.1.1": false, "127.0.0.1": false, "169.254.169.254": false, "100.64.0.1": false,
		"0.0.0.0": false, "::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "2606:4700::1111": true, "224.0.0.1": false} {
		if public(netip.MustParseAddr(a)) != want {
			t.Errorf("%s", a)
		}
	}
	// A name that points at this computer is refused when it is dialled, not only when read.
	at := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("reached") }))
	defer at.Close()
	_, err := newFetcher(false).get(t.Context(), "GET", strings.Replace(at.URL, "127.0.0.1", "localhost", 1), nil)
	if err == nil || err.Error() != "an address inside a private network" {
		t.Error(err)
	}
}
