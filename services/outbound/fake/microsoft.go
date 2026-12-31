package fake

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Tenant is the invented firm's own Microsoft 365, and ClientID our registration there.
const (
	Tenant      = "aaaaaaaa-0000-4000-8000-000000000001"
	OtherTenant = "bbbbbbbb-0000-4000-8000-000000000002"
	ClientID    = "stand-in"
)

// Microsoft stands in for Microsoft's sign-in by one-time code and for the part of
// Microsoft Graph that reads files. Its people sign in on /device by typing any address;
// the folder "Orvane claim" opens for everyone at example.test and north.test, "Partners only" for asha
// alone. It refuses every call that would change something.
type Microsoft struct {
	mu     sync.Mutex
	codes  map[string]*signIn // by the code that is typed
	keys   map[string]string  // a key, to the address of its owner
	number int
	writes []string // calls that would have changed something
	Busy   int      // so many calls are first asked to wait
	Life   int      // seconds a key lasts; 0 is an hour
}

type signIn struct {
	device, who, tenant string
	refused             bool
}

type paper struct {
	id, name, in string
	only         string // the one address that may open it; empty: the whole firm
	body         []byte
	folder       bool
	elsewhere    bool // the listing gives a wrong size
}

func (m *Microsoft) papers() []paper {
	return []paper{
		{id: "claim", name: "Orvane claim", folder: true},
		{id: "letters", name: "02 Letters", in: "claim", folder: true},
		{id: "notice", name: "notice.pdf", in: "claim", body: onePage("Invented notice. The saffron ledger was sent to Orvane on 4 March 2026.")},
		{id: "reply", name: "reply.pdf", in: "letters", body: onePage("Invented reply. Orvane says the saffron ledger never came."), elsewhere: true},
		{id: "drawing", name: "plan.dwg", in: "claim", body: []byte("not a kind legalAI reads")},
		{id: "partners", name: "Partners only", folder: true, only: "asha@example.test"},
		{id: "minutes", name: "minutes.pdf", in: "partners", only: "asha@example.test", body: onePage("Invented minutes. Only one partner may open this paper.")},
	}
}

func (m *Microsoft) serves(path string) bool {
	for _, start := range []string{"/device", "/v1.0/", "/sites/", "/download/", "/microsoft/"} {
		if strings.HasPrefix(path, start) {
			return true
		}
	}
	return strings.Contains(path, "/oauth2/v2.0/") || strings.HasPrefix(path, "/:")
}

// Writes is every call that would have changed something. There must be none.
func (m *Microsoft) Writes() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.writes)
}

// Approve does what the person does on Microsoft's page. No address declines.
func (m *Microsoft) Approve(code, who, tenant string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.codes[strings.ToUpper(strings.TrimSpace(code))]
	if c == nil || c.who != "" || c.refused {
		return false
	}
	if tenant == "" {
		tenant = Tenant
	}
	c.who, c.refused = strings.TrimSpace(who), who == ""
	c.tenant = tenant
	return true
}

// Forget ends every key, as an administrator at Microsoft can.
func (m *Microsoft) Forget() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys = nil
}

func (m *Microsoft) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	at := "http://" + r.Host
	switch {
	case r.URL.Path == "/device" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Stand-in for Microsoft</title><body style="font:16px sans-serif;max-width:26rem;margin:3rem auto"><h1>Stand-in for Microsoft</h1><p>Not Microsoft. Type the code and any invented address.</p>
<form method="post"><p><label>Code <input name="code" required></label></p><p><label>Address <input name="who" value="asha@example.test"></label></p><button>Sign in</button></form>`)
	case r.URL.Path == "/device":
		said := "That code is not known, or was used already."
		if m.Approve(r.FormValue("code"), r.FormValue("who"), r.FormValue("tenant")) {
			said = "Done. Go back to legalAI."
		} else {
			w.WriteHeader(http.StatusBadRequest)
		}
		fmt.Fprint(w, html.EscapeString(said))
	case r.URL.Path == "/microsoft/writes":
		_ = json.NewEncoder(w).Encode(append([]string{}, m.Writes()...))
	case r.URL.Path == "/microsoft/forget":
		m.Forget()
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/devicecode"):
		m.start(w, r, at)
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
		m.token(w, r)
	case r.Method != http.MethodGet:
		m.mu.Lock()
		m.writes = append(m.writes, r.Method+" "+r.URL.Path)
		m.mu.Unlock()
		http.Error(w, "no", http.StatusForbidden)
	case strings.HasPrefix(r.URL.Path, "/:"):
		m.open(w, r)
	case strings.HasPrefix(r.URL.Path, "/download/"):
		m.download(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1.0/"):
		m.graph(w, r, at)
	default:
		http.NotFound(w, r)
	}
}

func say(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (m *Microsoft) start(w http.ResponseWriter, r *http.Request, at string) {
	if r.FormValue("client_id") != ClientID || strings.Contains(r.FormValue("scope"), "Write") {
		say(w, 400, map[string]string{"error": "invalid_client"})
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.number++
	typed := fmt.Sprintf("CODE%04d", m.number)
	if m.codes == nil {
		m.codes = map[string]*signIn{}
	}
	m.codes[typed] = &signIn{device: fmt.Sprintf("device-%d-%d", m.number, time.Now().UnixNano())}
	say(w, 200, map[string]any{"device_code": m.codes[typed].device, "user_code": typed, "verification_uri": at + "/device", "expires_in": 900, "interval": 1, "message": "Type the code."})
}

func (m *Microsoft) token(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	no := func(why string) { say(w, 400, map[string]string{"error": why, "error_description": "invented"}) }
	var who, tenant string
	if r.FormValue("grant_type") == "refresh_token" {
		if who = m.keys[r.FormValue("refresh_token")]; who == "" || !strings.HasPrefix(r.FormValue("refresh_token"), "refresh") {
			no("invalid_grant")
			return
		}
	} else {
		var c *signIn
		for typed, x := range m.codes {
			if x.device == r.FormValue("device_code") {
				c = x
				if x.who != "" || x.refused {
					delete(m.codes, typed)
				}
			}
		}
		switch {
		case c == nil:
			no("expired_token")
			return
		case c.refused:
			no("authorization_declined")
			return
		case c.who == "":
			no("authorization_pending")
			return
		}
		who, tenant = c.who, c.tenant
	}
	if m.keys == nil {
		m.keys = map[string]string{}
	}
	life := m.Life
	if life == 0 {
		life = 3600
	}
	stamp := strconv.FormatInt(time.Now().UnixNano(), 36)
	m.keys["access-"+stamp], m.keys["refresh-"+stamp] = who, who
	claims, _ := json.Marshal(map[string]string{"aud": ClientID, "tid": tenant, "preferred_username": who})
	reply := map[string]any{"token_type": "Bearer", "access_token": "access-" + stamp, "refresh_token": "refresh-" + stamp, "expires_in": life}
	if tenant != "" {
		reply["id_token"] = "x." + base64.RawURLEncoding.EncodeToString(claims) + ".x"
	}
	say(w, 200, reply)
}

func (m *Microsoft) graph(w http.ResponseWriter, r *http.Request, at string) {
	m.mu.Lock()
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	who := m.keys[key]
	wait := m.Busy > 0
	m.Busy = max(m.Busy-1, 0)
	m.mu.Unlock()
	if wait {
		w.Header().Set("Retry-After", "0")
		say(w, 429, map[string]any{"error": map[string]string{"code": "TooManyRequests"}})
		return
	}
	if who == "" || !strings.HasPrefix(key, "access") {
		say(w, 401, map[string]any{"error": map[string]string{"code": "InvalidAuthenticationToken"}})
		return
	}
	all := m.papers()
	find := func(id string) *paper {
		for i := range all {
			if all[i].id == id && (all[i].only == "" || all[i].only == who) && (strings.HasSuffix(who, "@example.test") || strings.HasSuffix(who, "@north.test")) {
				return &all[i]
			}
		}
		return nil
	}
	shown := func(p paper) map[string]any {
		size := len(p.body)
		if p.elsewhere {
			size += 7 // SharePoint's listing and the download can differ
		}
		out := map[string]any{"id": p.id, "name": p.name, "size": size, "webUrl": at + "/sites/claims/" + p.id, "parentReference": map[string]string{"driveId": "drive1"}}
		if p.folder {
			out["folder"] = map[string]int{"childCount": 1}
		} else {
			out["file"] = map[string]string{"mimeType": "application/octet-stream"}
		}
		return out
	}
	gone := func() { say(w, 404, map[string]any{"error": map[string]string{"code": "itemNotFound"}}) }
	path := strings.TrimPrefix(r.URL.Path, "/v1.0")
	if share, ok := strings.CutPrefix(path, "/shares/u!"); ok {
		raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimSuffix(share, "/driveItem"))
		link := string(raw)
		p := find(link[strings.LastIndex(link, "/")+1:])
		if p == nil {
			gone()
			return
		}
		say(w, 200, shown(*p))
		return
	}
	id, what, _ := strings.Cut(strings.TrimPrefix(path, "/drives/drive1/items/"), "/")
	p := find(id)
	switch {
	case p == nil:
		gone()
	case what == "content":
		http.Redirect(w, r, at+"/download/"+id, http.StatusFound)
	case what == "children":
		var in []map[string]any
		for _, x := range all {
			if x.in == id && find(x.id) != nil {
				in = append(in, shown(x))
			}
		}
		// One to a page, so that every page is asked for.
		n, _ := strconv.Atoi(r.URL.Query().Get("$skiptoken"))
		page := map[string]any{"value": in[min(n, len(in)):min(n+1, len(in))]}
		if n+1 < len(in) {
			page["@odata.nextLink"] = fmt.Sprintf("%s%s?$skiptoken=%d", at, r.URL.Path, n+1)
		}
		say(w, 200, page)
	default:
		gone()
	}
}

func (m *Microsoft) download(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		http.Error(w, "the key must not be sent here", http.StatusBadRequest)
		return
	}
	for _, p := range m.papers() {
		if p.id == strings.TrimPrefix(r.URL.Path, "/download/") && !p.folder {
			w.Header().Set("Content-Length", strconv.Itoa(len(p.body)))
			_, _ = w.Write(p.body)
			return
		}
	}
	http.NotFound(w, r)
}

// open plays a link that anyone may open, /:b:/open, and one that wants an account.
func (m *Microsoft) open(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/:b:/open") || r.URL.Query().Get("download") != "1" {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>Sign in</html>")
		return
	}
	if _, err := r.Cookie("visitor"); err != nil {
		http.SetCookie(w, &http.Cookie{Name: "visitor", Value: "1", Path: "/"})
		http.Redirect(w, r, r.URL.RequestURI(), http.StatusFound)
		return
	}
	body := onePage("Invented circular, shared with anyone who has the link.")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="circular.pdf"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}

// onePage makes the smallest PDF that holds these words.
func onePage(words string) []byte {
	var b bytes.Buffer
	var starts []int
	text := "BT /F1 12 Tf 50 750 Td (" + words + ") Tj ET"
	b.WriteString("%PDF-1.4\n")
	for i, body := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(text), text), "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"} {
		starts = append(starts, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	at := b.Len()
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for _, s := range starts {
		fmt.Fprintf(&b, "%010d 00000 n \n", s)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", at)
	return b.Bytes()
}
