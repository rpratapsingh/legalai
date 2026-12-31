// Package sources reaches the few places on the internet that our own settings name.
// Whatever comes back is a stranger's text: it is cut short, stripped of markup, and
// only ever shown as something to look at.
package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
)

const (
	Judgments = "judgments" // Indian Kanoon's programming interface
	Site      = "site"      // an official site's own search page
	Court     = "court"     // a court's case status page

	mostLeads = 8
	mostWords = 200 // letters; core sends fewer
)

// Source is one place in OUTBOUND_SOURCES. An address holds {words}, or {type},
// {number} and {year}; one for judgments is only where the interface is.
type Source struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Address   string   `json:"address"`
	CaseTypes []string `json:"caseTypes"`
	token     string
}

type Server struct {
	pb.UnimplementedOutboundServiceServer
	all   []Source
	fetch *fetcher
}

var plainID = regexp.MustCompile(`^[a-z][a-z0-9_]{1,40}$`)

// New reads the settings. Without any there is nothing to reach. A real address must
// be https; one on this computer is for tests, and only when local is true.
func New(settings, token string, local bool) (*Server, error) {
	s := &Server{fetch: newFetcher(local)}
	if strings.TrimSpace(settings) == "" {
		return s, nil
	}
	if json.Unmarshal([]byte(settings), &s.all) != nil {
		return nil, errors.New("OUTBOUND_SOURCES is not a list of sources")
	}
	seen := map[string]bool{}
	for i := range s.all {
		source := &s.all[i]
		u, err := url.Parse(source.Address)
		if err != nil || u.Host == "" || u.User != nil || strings.Contains(u.Host, "{") || !s.fetch.may(u) {
			return nil, fmt.Errorf("source %d in OUTBOUND_SOURCES needs an https address", i+1)
		}
		fits := map[string]bool{
			Judgments: token != "",
			Site:      strings.Contains(source.Address, "{words}"),
			Court:     strings.Contains(source.Address, "{number}") && strings.Contains(source.Address, "{year}") && len(source.CaseTypes) > 0,
		}
		if !plainID.MatchString(source.ID) || seen[source.ID] || source.Name == "" || !fits[source.Kind] {
			return nil, fmt.Errorf("source %d in OUTBOUND_SOURCES is not complete", i+1)
		}
		seen[source.ID] = true
		if source.Kind == Judgments {
			source.token = token
		}
	}
	return s, nil
}

// courts are the ones Indian Kanoon can limit a search to, by its own names for them.
var courts = []*pb.Choice{
	{Id: "supremecourt", Name: "Supreme Court of India"}, {Id: "highcourts", Name: "Every High Court"},
	{Id: "allahabad", Name: "Allahabad High Court"}, {Id: "lucknow", Name: "Allahabad High Court, Lucknow"}, {Id: "andhra", Name: "Andhra Pradesh High Court"},
	{Id: "bombay", Name: "Bombay High Court"}, {Id: "kolkata", Name: "Calcutta High Court"}, {Id: "chattisgarh", Name: "Chhattisgarh High Court"},
	{Id: "delhi", Name: "Delhi High Court"}, {Id: "gauhati", Name: "Gauhati High Court"}, {Id: "gujarat", Name: "Gujarat High Court"},
	{Id: "himachal_pradesh", Name: "Himachal Pradesh High Court"}, {Id: "jammu", Name: "Jammu and Kashmir High Court, Jammu"}, {Id: "srinagar", Name: "Jammu and Kashmir High Court, Srinagar"},
	{Id: "jharkhand", Name: "Jharkhand High Court"}, {Id: "karnataka", Name: "Karnataka High Court"}, {Id: "kerala", Name: "Kerala High Court"},
	{Id: "madhyapradesh", Name: "Madhya Pradesh High Court"}, {Id: "chennai", Name: "Madras High Court"}, {Id: "meghalaya", Name: "Meghalaya High Court"},
	{Id: "orissa", Name: "Orissa High Court"}, {Id: "patna", Name: "Patna High Court"}, {Id: "punjab", Name: "Punjab and Haryana High Court"},
	{Id: "rajasthan", Name: "Rajasthan High Court, Jaipur"}, {Id: "jodhpur", Name: "Rajasthan High Court, Jodhpur"}, {Id: "sikkim", Name: "Sikkim High Court"},
	{Id: "uttaranchal", Name: "Uttarakhand High Court"},
}

func (s *Server) ListSources(context.Context, *pb.ListSourcesRequest) (*pb.ListSourcesResponse, error) {
	out := &pb.ListSourcesResponse{}
	for _, x := range s.all {
		shown := &pb.Source{Id: x.ID, Name: x.Name, Kind: x.Kind}
		if x.Kind == Judgments {
			shown.Courts = courts
		}
		for _, c := range x.CaseTypes {
			shown.CaseTypes = append(shown.CaseTypes, &pb.Choice{Id: c, Name: c})
		}
		out.Sources = append(out.Sources, shown)
	}
	return out, nil
}

func (s *Server) find(id string, kinds ...string) (Source, bool) {
	i := slices.IndexFunc(s.all, func(x Source) bool { return x.ID == id && slices.Contains(kinds, x.Kind) })
	if i < 0 {
		return Source{}, false
	}
	return s.all[i], true
}

func (s *Server) Search(ctx context.Context, in *pb.SearchRequest) (*pb.SearchResponse, error) {
	source, ok := s.find(in.Source, Judgments, Site)
	words := strings.TrimSpace(in.Words)
	limited := in.Court == ""
	if source.Kind == Judgments {
		limited = slices.ContainsFunc(courts, func(c *pb.Choice) bool { return c.Id == in.Court })
	}
	// A colon could add a filter of the sender's own.
	if !ok || !limited || words == "" || utf8.RuneCountInString(words) > mostWords || strings.ContainsAny(words, ":\"\n\r{}") {
		return nil, status.Error(codes.InvalidArgument, "send a source that is set up, its court and a few words")
	}
	var leads []*pb.Lead
	var err error
	if source.Kind == Judgments {
		leads, err = s.judgments(ctx, source, in.Court, words)
	} else {
		leads, err = s.site(ctx, source, words)
	}
	if err != nil {
		return nil, failed(ctx, source, err)
	}
	return &pb.SearchResponse{Leads: leads[:min(len(leads), mostLeads)]}, nil
}

// failed logs which source and what kind of failure, never the address that was
// asked: the words are in it.
func failed(ctx context.Context, source Source, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	if errors.Is(err, errNoCase) {
		return status.Error(codes.NotFound, "no such case on the court's site")
	}
	var known failure
	if !errors.As(err, &known) {
		known = "no answer"
	}
	slog.WarnContext(ctx, "an outside source did not answer", "source", source.ID, "reason", string(known))
	return status.Error(codes.Unavailable, "the outside source did not answer")
}

func (s *Server) judgments(ctx context.Context, source Source, court, words string) ([]*pb.Lead, error) {
	q := url.Values{"formInput": {words + " doctypes:" + court}, "pagenum": {"0"}}
	raw, err := s.fetch.get(ctx, "POST", strings.TrimRight(source.Address, "/")+"/search/?"+q.Encode(), map[string]string{"Authorization": "Token " + source.token, "Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	var reply struct {
		Docs []struct {
			Tid         json.Number `json:"tid"`
			Title       string      `json:"title"`
			Headline    string      `json:"headline"`
			DocSource   string      `json:"docsource"`
			PublishDate string      `json:"publishdate"`
		} `json:"docs"`
	}
	if json.Unmarshal(raw, &reply) != nil {
		return nil, failure("a reply in another shape")
	}
	out := []*pb.Lead{}
	for _, d := range reply.Docs {
		id, err := strconv.ParseInt(d.Tid.String(), 10, 64)
		title := plain(d.Title, 200)
		if err != nil || id < 1 || title == "" {
			continue
		}
		about := []string{}
		for _, s := range []string{plain(d.DocSource, 80), plain(d.PublishDate, 20), plain(d.Headline, 300)} {
			if s != "" {
				about = append(about, s)
			}
		}
		out = append(out, &pb.Lead{Title: title, Detail: strings.Join(about, " · "), Link: "https://indiankanoon.org/doc/" + strconv.FormatInt(id, 10) + "/"})
	}
	return out, nil
}

// plain takes markup and invisible characters out of a stranger's text and cuts it.
func plain(s string, most int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, textOf(s))), " ")
	if r := []rune(s); len(r) > most {
		return strings.TrimSpace(string(r[:most])) + "…"
	}
	return s
}
