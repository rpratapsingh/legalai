package sources

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
)

var errNoCase = errors.New("no such case")

// textOf gives the words of a piece of HTML, without scripts and styles.
func textOf(s string) string {
	n, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return ""
	}
	return words(n)
}

func words(n *html.Node) string {
	var out strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			out.WriteString(n.Data + " ")
		}
		if n.Type == html.ElementNode && slices.Contains([]atom.Atom{atom.Script, atom.Style, atom.Noscript, atom.Template}, n.DataAtom) {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out.String()
}

func every(n *html.Node, is ...atom.Atom) (out []*html.Node) {
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && slices.Contains(is, d.DataAtom) {
			out = append(out, d)
		}
	}
	return out
}

func attribute(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

// site reads the links on an official site's own search page. Only links that stay
// on that site and say what they lead to are kept. Menus are short; results are not.
func (s *Server) site(ctx context.Context, source Source, asked string) ([]*pb.Lead, error) {
	address := strings.ReplaceAll(source.Address, "{words}", url.QueryEscape(asked))
	raw, err := s.fetch.get(ctx, "GET", address, map[string]string{"Accept": "text/html"})
	if err != nil {
		return nil, err
	}
	at, _ := url.Parse(address)
	page, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, failure("a reply in another shape")
	}
	out, seen := []*pb.Lead{}, map[string]bool{}
	for _, a := range every(page, atom.A) {
		to, err := at.Parse(attribute(a, "href"))
		title := plain(words(a), 200)
		if err != nil || to.Scheme != at.Scheme || to.Host != at.Host || to.User != nil || utf8.RuneCountInString(title) < 25 || !about(title, asked) {
			continue
		}
		to.Fragment = ""
		if link := to.String(); !seen[link] {
			seen[link] = true
			out = append(out, &pb.Lead{Title: title, Detail: source.Name, Link: link})
		}
	}
	return out, nil
}

// about says whether a link's own words share a word with what was asked.
func about(title, asked string) bool {
	title = strings.ToLower(title)
	return slices.ContainsFunc(strings.Fields(strings.ToLower(asked)), func(w string) bool {
		return utf8.RuneCountInString(w) > 3 && strings.Contains(title, w)
	})
}

var (
	number = regexp.MustCompile(`^\d{1,7}$`)
	// What courts call each thing. A label we do not know is left alone.
	labels = map[string]*regexp.Regexp{
		"petitioners": regexp.MustCompile(`(?i)^(?:petitioners?|appellants?|plaintiffs?|applicants?|complainants?)(?: names?| and advocate)?$`),
		"respondents": regexp.MustCompile(`(?i)^(?:respondents?|defendants?|opposite part(?:y|ies)|accused)(?: names?| and advocate)?$`),
		"filed":       regexp.MustCompile(`(?i)^(?:filing date|date of filing|filed on|registration date)$`),
		"next":        regexp.MustCompile(`(?i)^(?:next (?:hearing )?date|next date of hearing|next hearing)$`),
		"court":       regexp.MustCompile(`(?i)^(?:court|bench|court number and judge)$`),
		"case":        regexp.MustCompile(`(?i)^(?:case (?:number|no\.?)|registration number)$`),
	}
	parted = regexp.MustCompile(`\s*(?:;|\s\d{1,2}[.)]\s)\s*`)
)

// FindCase asks a court's site for one case by its number. Nothing else goes out.
func (s *Server) FindCase(ctx context.Context, in *pb.FindCaseRequest) (*pb.FindCaseResponse, error) {
	source, ok := s.find(in.Source, Court)
	if !ok || !slices.Contains(source.CaseTypes, in.CaseType) || !number.MatchString(in.Number) || in.Year < 1900 || in.Year > 2100 {
		return nil, status.Error(codes.InvalidArgument, "send a court that is set up, one of its case types, a number and a year")
	}
	address := strings.NewReplacer("{type}", url.QueryEscape(in.CaseType), "{number}", in.Number, "{year}", strconv.Itoa(int(in.Year))).Replace(source.Address)
	raw, err := s.fetch.get(ctx, "GET", address, map[string]string{"Accept": "text/html"})
	if err != nil {
		return nil, failed(ctx, source, err)
	}
	page, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, failed(ctx, source, failure("a reply in another shape"))
	}
	found := map[string]string{}
	for _, row := range every(page, atom.Tr) {
		cells := every(row, atom.Td, atom.Th)
		for i := 0; i+1 < len(cells); i += 2 {
			label := strings.TrimRight(plain(words(cells[i]), 60), " :")
			for what, re := range labels {
				if value := plain(words(cells[i+1]), 600); re.MatchString(label) && found[what] == "" && value != "" && value != "-" {
					found[what] = value
				}
			}
		}
	}
	out := &pb.FindCaseResponse{Court: source.Name, CaseNumber: in.CaseType + " " + in.Number + "/" + strconv.Itoa(int(in.Year)), FiledOn: found["filed"], NextHearing: found["next"], Link: address,
		Petitioners: parties(found["petitioners"]), Respondents: parties(found["respondents"])}
	if len(out.Petitioners) == 0 && len(out.Respondents) == 0 {
		return nil, failed(ctx, source, errNoCase)
	}
	if len(out.Petitioners) > 0 && len(out.Respondents) > 0 {
		out.Title = out.Petitioners[0] + " v. " + out.Respondents[0]
	}
	return out, nil
}

func parties(s string) (out []string) {
	for _, p := range parted.Split(" "+s, -1) {
		if p = strings.Trim(p, " ,.-"); p != "" && len(out) < 10 {
			out = append(out, p)
		}
	}
	return out
}
