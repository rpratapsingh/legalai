// Package fake stands in for Indian Kanoon, an official site, a court's site and Microsoft.
// Everything in it is invented. It writes down what reached it, so a test can show
// that a client's name never did.
package fake

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// Token is what the stand-in for Indian Kanoon asks for.
const Token = "stand-in"

// Sources gives the settings that point the service at the stand-in.
func Sources(at string) string {
	raw, _ := json.Marshal([]map[string]any{
		{"id": "indian_kanoon", "name": "Indian Kanoon", "kind": "judgments", "address": at + "/ik"},
		{"id": "example_board", "name": "Example Securities Board", "kind": "site", "address": at + "/board/search?q={words}"},
		{"id": "example_court", "name": "High Court of Example", "kind": "court", "address": at + "/court/case?type={type}&no={number}&year={year}", "caseTypes": []string{"CS(COMM)", "W.P.(C)"}},
	})
	return string(raw)
}

type Server struct {
	mu        sync.Mutex
	seen      []string
	microsoft Microsoft
}

// Seen is every address that was asked, as it arrived.
func (s *Server) Seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/seen" { // for the flow test, not something a real site has
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(s.Seen())
		return
	}
	if s.microsoft.serves(r.URL.Path) {
		s.microsoft.ServeHTTP(w, r)
		return
	}
	s.mu.Lock()
	s.seen = append(s.seen, r.Method+" "+r.URL.RequestURI())
	s.mu.Unlock()
	q := r.URL.Query()
	switch r.URL.Path {
	case "/ik/search/":
		if r.Header.Get("Authorization") != "Token "+Token {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		words, court, _ := strings.Cut(q.Get("formInput"), " doctypes:")
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(words, "nothing") {
			fmt.Fprint(w, `{"found":"0","docs":[]}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"found": "1 - 2 of 2", "docs": []map[string]any{
			{"tid": 900001, "title": "Example Traders <b>vs</b> Sample Mills Ltd", "docsource": "Court: " + court, "publishdate": "2019-03-04", "headline": "on <b>" + html.EscapeString(words) + "</b>"},
			{"tid": 900002, "title": "Invented Bank vs Pretend Exports", "docsource": "Court: " + court, "publishdate": "2021-08-19", "headline": "<script>alert(1)</script>an invented headline"},
		}})
	case "/board/search":
		fmt.Fprintf(w, `<html><body><nav><a href="/board">Home</a><a href="https://elsewhere.example/x">A long link about %[1]s that leads to another site</a></nav>
<a href="/board/circulars/12">Invented circular on %[1]s, for intermediaries</a>
<a href="/board/orders/7?a=1#top">Invented order of the board about %[1]s and penalties</a><a href="javascript:alert(1)">A script that calls itself %[1]s and is no page</a></body></html>`, html.EscapeString(q.Get("q")))
	case "/court/case":
		if q.Get("no") == "404" {
			fmt.Fprint(w, `<html><body><p>Record not found</p></body></html>`)
			return
		}
		fmt.Fprintf(w, `<html><body><table><tr><th>Case Number</th><td>%s %s/%s</td></tr><tr><td>Filing Date</td><td>12-01-2025</td><td>Next Hearing Date</td><td>18-02-2027</td></tr>
<tr><td>Petitioner</td><td>1) Banyan Example Textiles Pvt. Ltd. 2) Devika Sample</td></tr><tr><td>Respondent</td><td>1) Orvane Example</td></tr></table></body></html>`,
			html.EscapeString(q.Get("type")), html.EscapeString(q.Get("no")), html.EscapeString(q.Get("year")))
	default:
		http.NotFound(w, r)
	}
}
