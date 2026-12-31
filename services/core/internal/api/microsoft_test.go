package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	outpb "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/services/core/internal/filejobs"
	"legalai.local/legalai/services/core/internal/microsoft"
)

const theFirms, another = "aaaaaaaa-0000-4000-8000-000000000001", "bbbbbbbb-0000-4000-8000-000000000002"

// theirs stands in for the service that asks Microsoft. A key is the address it belongs to.
type theirs struct {
	outpb.MicrosoftServiceClient
	who, tenant string // who types the next code; nobody yet when empty
	seconds     int32
	ended       bool // Microsoft has ended every key
	asked       []string
	renewed     int
	looked      []string
	problem     string
	meanwhile   func() // happens while keys are renewed
	fetched     []*outpb.FetchFileRequest
	size        int64
}

func (m *theirs) StartSignIn(_ context.Context, in *outpb.StartSignInRequest, _ ...grpc.CallOption) (*outpb.StartSignInResponse, error) {
	m.asked = append(m.asked, in.Tenant)
	return &outpb.StartSignInResponse{DeviceCode: "the-device-secret", UserCode: "ABCD", Address: "https://microsoft.com/devicelogin", Seconds: 900, Pause: 1}, nil
}

func (m *theirs) keys() *outpb.MicrosoftKeys {
	return &outpb.MicrosoftKeys{Access: "access of " + m.who, Refresh: "refresh of " + m.who, Seconds: m.seconds, Tenant: m.tenant, Addresses: []string{"alias@f.test", m.who}}
}

func (m *theirs) FinishSignIn(_ context.Context, in *outpb.FinishSignInRequest, _ ...grpc.CallOption) (*outpb.FinishSignInResponse, error) {
	if in.DeviceCode != "the-device-secret" {
		return nil, status.Error(codes.Internal, "the code was not kept")
	}
	if m.who == "" {
		return &outpb.FinishSignInResponse{Problem: "waiting"}, nil
	}
	return &outpb.FinishSignInResponse{Keys: m.keys()}, nil
}

func (m *theirs) RenewKeys(_ context.Context, in *outpb.RenewKeysRequest, _ ...grpc.CallOption) (*outpb.RenewKeysResponse, error) {
	m.renewed++
	if m.meanwhile != nil {
		m.meanwhile()
	}
	if m.ended {
		return &outpb.RenewKeysResponse{Problem: "signed_out"}, nil
	}
	k := m.keys()
	k.Access, k.Refresh, k.Seconds = strings.Replace(in.Refresh, "refresh", "access", 1), in.Refresh, 3600
	return &outpb.RenewKeysResponse{Keys: k}, nil
}

func (m *theirs) LookAtLink(_ context.Context, in *outpb.LookAtLinkRequest, _ ...grpc.CallOption) (*outpb.LookAtLinkResponse, error) {
	m.looked = append(m.looked, in.Access)
	open := strings.Contains(in.Link, "anyone")
	switch {
	case in.Access == "" && open:
		return &outpb.LookAtLinkResponse{Files: []*outpb.LinkedFile{{Name: "circular.pdf", Bytes: 9}}}, nil
	case in.Access == "":
		return &outpb.LookAtLinkResponse{Problem: "needs_account"}, nil
	case m.problem != "":
		return &outpb.LookAtLinkResponse{Problem: m.problem}, nil
	}
	return &outpb.LookAtLinkResponse{Files: []*outpb.LinkedFile{
		{Drive: "d", Id: "1", Name: "notice.pdf", Path: "Claim/Letters", Bytes: 100, Page: "https://f.sharepoint.com/sites/x/notice.pdf"},
		{Drive: "d", Id: "2", Name: "plan.dwg", Path: "Claim", Bytes: 100},
		{Drive: "d", Id: "3", Name: "huge.pdf", Bytes: maxUpload + 1},
		{Drive: "d", Id: "4", Name: "bad.pdf", Bytes: 5, Malware: true},
		{Drive: "d", Id: "5", Name: "up.pdf", Path: "../..", Bytes: 5},
		{Drive: "d", Id: "6", Name: "reply.pdf", Bytes: 7},
	}}, nil
}

func (m *theirs) FetchFile(_ context.Context, in *outpb.FetchFileRequest, _ ...grpc.CallOption) (*outpb.FetchFileResponse, error) {
	m.fetched = append(m.fetched, in)
	if m.problem != "" {
		return &outpb.FetchFileResponse{Problem: m.problem}, nil
	}
	return &outpb.FetchFileResponse{Bytes: m.size}, nil
}

func newMicrosoft(t *testing.T) (*testFirm, *theirs) {
	o, m := newOffice(t), &theirs{tenant: theFirms, seconds: 3600, size: 123}
	seal, err := microsoft.NewSealer("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	o.ms.Seal, o.ms.Outbound = seal, m
	return o, m
}

func (o *testFirm) connect(m *theirs, person uuid.UUID, path, address string) string {
	o.t.Helper()
	m.who = address
	o.ok(200, person, "POST", path, "")
	o.sql("UPDATE core.microsoft_sign_ins SET ask_after = now() - interval '1 second'")
	return o.ok(200, person, "POST", "/microsoft/finish", "")
}

func (o *testFirm) one(q string, a ...any) (out string) {
	o.t.Helper()
	if err := o.admin.QueryRow(context.Background(), "SELECT coalesce(("+q+")::text, '')", a...).Scan(&out); err != nil {
		o.t.Fatal(err)
	}
	return out
}

func TestEachPersonConnectsTheirOwnAccount(t *testing.T) {
	o, m := newMicrosoft(t)
	for _, who := range []uuid.UUID{o.asha, o.vera, o.omar} {
		o.ok(404, who, "POST", "/microsoft/firm", "")
		o.ok(404, who, "DELETE", "/microsoft/firm", "")
		o.ok(404, who, "POST", "/microsoft/me", "") // nobody has connected the firm yet
	}
	if m.asked != nil {
		t.Error("Microsoft was asked for someone who may not")
	}

	// The admin's code: waiting, asked too soon, then someone else's account.
	if got := o.ok(200, o.boss, "POST", "/microsoft/firm", ""); !strings.Contains(got, `"ABCD"`) || strings.Contains(got, "secret") {
		t.Error(got)
	}
	if got := o.ok(200, o.boss, "POST", "/microsoft/finish", ""); !strings.Contains(got, "waiting") {
		t.Error("asked too soon", got)
	}
	if got := o.connect(m, o.boss, "/microsoft/firm", "someone@f.test"); !strings.Contains(got, "other_account") || o.one("SELECT count(*) FROM core.microsoft_firms") != "0" {
		t.Error("another person's account connected the firm:", got)
	}
	// The firm signs in with one Microsoft 365, so another one is refused.
	o.sql("INSERT INTO core.firm_ways VALUES ($1,'microsoft',$2)", o.firm, theFirms)
	m.tenant = another
	if got := o.connect(m, o.boss, "/microsoft/firm", "boss@f.test"); !strings.Contains(got, "other_firm") {
		t.Error(got)
	}
	m.tenant = theFirms
	if got := o.connect(m, o.boss, "/microsoft/firm", "boss@f.test"); !strings.Contains(got, `"connected"`) {
		t.Fatal(got)
	}
	if got := o.ok(200, o.boss, "POST", "/microsoft/finish", ""); !strings.Contains(got, "expired") {
		t.Error("a code worked twice", got)
	}
	o.ok(409, o.boss, "POST", "/microsoft/firm", "")

	if got := o.connect(m, o.asha, "/microsoft/me", "vera@f.test"); !strings.Contains(got, "other_account") {
		t.Error("Asha took Vera's account:", got)
	}
	if got := o.connect(m, o.asha, "/microsoft/me", "asha@f.test"); !strings.Contains(got, `"connected"`) || m.asked[len(m.asked)-1] != theFirms {
		t.Fatal(got, m.asked)
	}
	if got := o.ok(200, o.asha, "GET", "/microsoft", ""); !strings.Contains(got, `"mine":true`) || !strings.Contains(got, `"by":"Boss"`) {
		t.Error(got)
	}
	if got := o.ok(200, o.vera, "GET", "/microsoft", ""); !strings.Contains(got, `"mine":false`) || strings.Contains(got, "asha") {
		t.Error(got)
	}
	if got := o.ok(200, o.eve, "GET", "/microsoft", ""); !strings.Contains(got, `"firm":false`) {
		t.Error("another firm", got)
	}
	// Read as text and as the raw bytes, no key may show. Vera's code is left waiting.
	o.ok(200, o.vera, "POST", "/microsoft/me", "")
	for _, q := range []string{
		"SELECT string_agg(encode(sealed, 'escape'), ' ') FROM core.microsoft_accounts", "SELECT string_agg(encode(sealed, 'escape'), ' ') FROM core.microsoft_sign_ins",
		"SELECT string_agg(x::text, ' ') FROM core.microsoft_accounts x", "SELECT string_agg(x::text, ' ') FROM core.activity x",
	} {
		if got := o.one(q); got == "" || strings.Contains(got, "access of") || strings.Contains(got, "refresh of") || strings.Contains(got, "device-secret") {
			t.Errorf("a key can be read, or nothing was stored: %s: %q", q, got)
		}
	}

	// A row moved to another person opens nothing.
	o.sql("INSERT INTO core.microsoft_accounts SELECT firm_id, $1, 'omar@f.test', sealed FROM core.microsoft_accounts WHERE person_id=$2", o.omar, o.asha)
	o.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'editor')", o.firm, o.matter, o.omar)
	if got := o.ok(200, o.omar, "POST", "/matters/"+o.matter.String()+"/link", `{"link":"https://f.sharepoint.com/x"}`); !strings.Contains(got, "signed_out") || m.looked[len(m.looked)-1] != "" {
		t.Error(got, m.looked)
	}

	if got := o.one("SELECT count(*) FROM core.microsoft_accounts WHERE person_id=$1", o.omar); got != "0" {
		t.Error("keys that don't open are kept, so Omar would seem connected")
	}

	// Made inactive, a person's keys go. Ones that slipped in meanwhile go on their return.
	omar := "/people/" + o.omar.String()
	o.connect(m, o.omar, "/microsoft/me", "omar@f.test")
	o.ok(204, o.boss, "PUT", omar, `{"name":"Omar K","isAdmin":false,"active":true}`)
	if got := o.one("SELECT count(*) FROM core.microsoft_accounts"); got != "3" {
		t.Error("a new name took keys away", got)
	}
	o.ok(204, o.boss, "PUT", omar, `{"name":"Omar","isAdmin":false,"active":false}`)
	o.sql("INSERT INTO core.microsoft_accounts SELECT firm_id, $1, 'omar@f.test', sealed FROM core.microsoft_accounts WHERE person_id=$2", o.omar, o.asha)
	o.ok(204, o.boss, "PUT", omar, `{"name":"Omar","isAdmin":false,"active":true}`)
	if got := o.one("SELECT count(*) FROM core.microsoft_accounts"); got != "2" {
		t.Error("keys left after Omar was made inactive:", got)
	}
	o.ok(204, o.eve, "DELETE", "/microsoft/firm", "") // another firm's admin ends only their own
	if o.one("SELECT count(*) FROM core.microsoft_firms") != "1" {
		t.Error("another firm's admin disconnected this one")
	}
	o.ok(204, o.boss, "DELETE", "/microsoft/firm", "")
	m.who = "vera@f.test" // typed after all, for the code that was left waiting
	if got := o.ok(200, o.vera, "POST", "/microsoft/finish", ""); !strings.Contains(got, "expired") {
		t.Error("a code from before the end connected someone:", got)
	}
	if got := o.one("SELECT (SELECT count(*) FROM core.microsoft_firms) + (SELECT count(*) FROM core.microsoft_accounts)"); got != "0" {
		t.Error("something is left after disconnecting:", got)
	}
	if got := o.ok(200, o.boss, "GET", "/activity", ""); !strings.Contains(got, "Connected the firm's Microsoft 365") && !strings.Contains(got, `Connected the firm\u0027s Microsoft 365`) {
		t.Error(got)
	}
}

func TestFilesComeWithThePersonsOwnAccount(t *testing.T) {
	o, m := newMicrosoft(t)
	o.connect(m, o.boss, "/microsoft/firm", "boss@f.test")
	o.connect(m, o.asha, "/microsoft/me", "asha@f.test")
	at := "/matters/" + o.matter.String()
	link := `"link":"https://f.sharepoint.com/sites/x/claim"`
	for _, who := range []uuid.UUID{o.vera, o.omar, o.boss, o.eve} { // a viewer, a stranger, the admin, another firm
		o.ok(404, who, "POST", at+"/link", "{"+link+"}")
		o.ok(404, who, "POST", at+"/link/files", "{"+link+`,"keys":["d/1"]}`)
	}
	if m.looked != nil {
		t.Error("Microsoft was asked for someone who may not add files")
	}
	var seen LinkContents
	if err := json.Unmarshal([]byte(o.ok(200, o.asha, "POST", at+"/link", "{"+link+"}")), &seen); err != nil {
		t.Fatal(err)
	}
	why := ""
	for _, f := range seen.Files {
		why += "[" + string(f.Left) + "]"
	}
	if why != "[][type][size][malware][type][]" || m.looked[0] != "access of asha@f.test" {
		t.Error(why, m.looked)
	}
	o.ok(400, o.asha, "POST", at+"/link/files", "{"+link+`,"keys":["d/2","d/4","d/99"]}`) // none that may be added
	if got := o.ok(202, o.asha, "POST", at+"/link/files", "{"+link+`,"keys":["d/1","d/2"]}`); !strings.Contains(got, `"added":1`) || len(o.store.started) != 1 {
		t.Fatal(got, o.store.started)
	}
	file := o.store.started[0]
	if got := o.ok(200, o.vera, "GET", at+"/files", ""); !strings.Contains(got, `"place":"f.sharepoint.com"`) || !strings.Contains(got, `"path":"Claim/Letters"`) {
		t.Error(got)
	}

	// The job fetches it as Asha, once.
	_, key, _ := ed25519.GenerateKey(nil)
	job := &filejobs.Server{DB: o.db, Key: key, Bring: o.ms}
	collect := func(id uuid.UUID) string {
		t.Helper()
		r, err := job.CollectFile(context.Background(), &corepb.CollectFileRequest{FileId: id.String()})
		if err != nil {
			return status.Code(err).String()
		}
		return r.Problem
	}
	m.problem = "no_access"
	if got := collect(file); got != "no_access" {
		t.Error("access lost since", got)
	}
	m.problem = ""
	for range 2 {
		if got := collect(file); got != "" {
			t.Error(got)
		}
	}
	last := m.fetched[len(m.fetched)-1]
	if len(m.fetched) != 2 || last.Access != "access of asha@f.test" || last.Drive != "d" || last.Id != "1" || last.UploadUrl != "drop "+o.firm.String()+"/"+o.matter.String()+"/"+file.String()+"/original" || last.MostBytes != maxUpload {
		t.Errorf("fetched %d times, last %v", len(m.fetched), last)
	}
	if got := o.one("SELECT bytes || ' ' || (SELECT sealed IS NULL FROM core.file_origins WHERE file_id = f.id) FROM core.files f WHERE id=$1", file); got != "123 true" {
		t.Error(got)
	}

	// Keys that run out are renewed; when Microsoft ends them, the lawyer is told.
	o.connect(m, o.asha, "/microsoft/me", "asha@f.test")
	m.seconds = 10
	o.connect(m, o.asha, "/microsoft/me", "asha@f.test")
	o.ok(202, o.asha, "POST", at+"/link/files", "{"+link+`,"keys":["d/6"]}`)
	if m.renewed != 1 {
		t.Error("renewed", m.renewed)
	}
	o.sql("UPDATE core.microsoft_accounts SET sealed = '\\x00' WHERE person_id = $1", o.asha)
	if got := collect(o.store.started[1]); got != "signed_out" {
		t.Error(got)
	}
	m.seconds, m.ended = 10, true
	o.connect(m, o.asha, "/microsoft/me", "asha@f.test")
	if got := o.ok(200, o.asha, "POST", at+"/link", "{"+link+"}"); !strings.Contains(got, "signed_out") {
		t.Error(got)
	}
	if got := o.ok(200, o.asha, "GET", "/microsoft", ""); !strings.Contains(got, `"mine":false`) {
		t.Error("keys that Microsoft ended still count as connected:", got)
	}

	// Disconnected while the keys are renewed: nothing is fetched with them, or stored again.
	m.ended = false
	o.connect(m, o.asha, "/microsoft/me", "asha@f.test")
	m.meanwhile = func() { o.ok(204, o.asha, "DELETE", "/microsoft/me", "") }
	fetched := len(m.fetched)
	if got := collect(o.store.started[1]); got != "signed_out" || len(m.fetched) != fetched || o.one("SELECT count(*) FROM core.microsoft_accounts WHERE person_id=$1", o.asha) != "0" {
		t.Error("after disconnecting midway:", got)
	}
	m.meanwhile = nil

	// Taken off the matter, nothing more is fetched for them.
	before := len(m.fetched)
	o.sql("DELETE FROM core.matter_members WHERE person_id=$1", o.asha)
	if got := collect(o.store.started[1]); got != "NotFound" || len(m.fetched) != before {
		t.Error("after losing the matter", got)
	}
}

func TestWithoutAConnectionOnlyALinkForAnyoneWorks(t *testing.T) {
	o, m := newMicrosoft(t)
	at := "/matters/" + o.matter.String()
	if got := o.ok(200, o.asha, "POST", at+"/link", `{"link":"https://f.sharepoint.com/x"}`); !strings.Contains(got, "needs_account") {
		t.Error(got)
	}
	open := `"link":"https://f.sharepoint.com/:b:/s/anyone?e=opensesame"`
	o.ok(200, o.asha, "POST", at+"/link", "{"+open+"}")
	if got := o.ok(202, o.asha, "POST", at+"/link/files", "{"+open+`,"keys":["link"]}`); !strings.Contains(got, `"added":1`) {
		t.Fatal(got)
	}
	// The link is itself a key, so only its site is kept where it can be read.
	if got := o.one("SELECT place || page || encode(sealed, 'escape') FROM core.file_origins"); !strings.HasPrefix(got, "f.sharepoint.com") || strings.Contains(got, "opensesame") {
		t.Error(got)
	}
	_, key, _ := ed25519.GenerateKey(nil)
	job := &filejobs.Server{DB: o.db, Key: key, Bring: o.ms}
	if r, err := job.CollectFile(context.Background(), &corepb.CollectFileRequest{FileId: o.store.started[0].String()}); err != nil || r.Problem != "" || !strings.Contains(m.fetched[0].Link, "opensesame") || m.fetched[0].Access != "" {
		t.Error(r, err, m.fetched)
	}

	o.ms.Seal = nil // not set up here
	if got := o.ok(200, o.asha, "GET", "/microsoft", ""); !strings.Contains(got, `"ready":false`) {
		t.Error(got)
	}
	o.ok(404, o.asha, "POST", at+"/link", "{"+open+"}")
	o.ok(404, o.boss, "POST", "/microsoft/firm", "")
	if _, err := microsoft.NewSealer("short"); err == nil {
		t.Error("a key that is too short was taken")
	}
}
