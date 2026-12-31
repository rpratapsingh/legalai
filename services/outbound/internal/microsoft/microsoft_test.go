package microsoft

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/services/outbound/fake"
)

type place struct {
	*testing.T
	*Server
	theirs *fake.Microsoft
	at     string
	kept   map[string][]byte
	store  string
}

func start(t *testing.T) *place {
	p := &place{T: t, theirs: &fake.Microsoft{}, kept: map[string][]byte{}}
	site := httptest.NewServer(p.theirs)
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPut || r.ContentLength != int64(len(raw)) {
			w.WriteHeader(400)
			return
		}
		p.kept[r.URL.Path] = raw
	}))
	t.Cleanup(site.Close)
	t.Cleanup(store.Close)
	p.at, p.Server, p.store = site.URL, New(fake.ClientID, site.URL, true), store.URL
	return p
}

func (p *place) signIn(who string) *pb.MicrosoftKeys {
	p.Helper()
	ctx := context.Background()
	code, err := p.StartSignIn(ctx, &pb.StartSignInRequest{})
	if err != nil {
		p.Fatal(err)
	}
	if early, err := p.FinishSignIn(ctx, &pb.FinishSignInRequest{DeviceCode: code.DeviceCode}); err != nil || early.Problem != "waiting" || early.Keys.Access != "" {
		p.Fatalf("before the person is done: %v %v", early, err)
	}
	if !p.theirs.Approve(code.UserCode, who, "") {
		p.Fatal("the code was not known")
	}
	done, err := p.FinishSignIn(ctx, &pb.FinishSignInRequest{DeviceCode: code.DeviceCode})
	if err != nil || done.Problem != "" || done.Keys.Tenant != fake.Tenant || len(done.Keys.Addresses) != 1 || done.Keys.Addresses[0] != who {
		p.Fatalf("signed in: %v %v", done, err)
	}
	return done.Keys
}

func TestAFolderIsReadAsThePersonSeesIt(t *testing.T) {
	p, ctx := start(t), context.Background()
	asha, bilal := p.signIn("asha@example.test"), p.signIn("bilal@example.test")
	p.theirs.Busy = 1 // asked to wait once, and tried again
	r, err := p.LookAtLink(ctx, &pb.LookAtLinkRequest{Access: bilal.Access, Link: p.at + "/sites/claims/claim"})
	if err != nil || r.Problem != "" {
		t.Fatal(r, err)
	}
	var got []string
	for _, f := range r.Files {
		got = append(got, f.Path+"/"+f.Name)
	}
	if strings.Join(got, ",") != "Orvane claim/notice.pdf,Orvane claim/plan.dwg,Orvane claim/02 Letters/reply.pdf" {
		t.Error(got)
	}
	reply := r.Files[2]
	done, err := p.FetchFile(ctx, &pb.FetchFileRequest{Access: bilal.Access, Drive: reply.Drive, Id: reply.Id, UploadUrl: p.store + "/reply", MostBytes: 1 << 20, ExpectedBytes: reply.Bytes})
	if err != nil || done.Problem != "" || done.Bytes != int64(len(p.kept["/reply"])) || done.Bytes == reply.Bytes || !strings.HasPrefix(string(p.kept["/reply"]), "%PDF") {
		t.Errorf("fetched %v %v, kept %d", done, err, len(p.kept["/reply"]))
	}
	if done, err := p.FetchFile(ctx, &pb.FetchFileRequest{Access: bilal.Access, Drive: reply.Drive, Id: reply.Id, UploadUrl: p.store + "/big", MostBytes: 10}); err != nil || done.Problem != "too_big" || p.kept["/big"] != nil {
		t.Error("larger than allowed", done, err)
	}

	// What only Asha may open does not exist for Bilal, by link or by its ID.
	only := &pb.LookAtLinkRequest{Access: asha.Access, Link: p.at + "/sites/claims/partners"}
	if r, err := p.LookAtLink(ctx, only); err != nil || len(r.Files) != 1 {
		t.Error("Asha", r, err)
	}
	only.Access = bilal.Access
	if r, err := p.LookAtLink(ctx, only); err != nil || r.Problem != "no_access" || len(r.Files) != 0 {
		t.Error("Bilal", r, err)
	}
	if done, err := p.FetchFile(ctx, &pb.FetchFileRequest{Access: bilal.Access, Drive: "drive1", Id: "minutes", UploadUrl: p.store + "/minutes", MostBytes: 1 << 20}); err != nil || done.Problem != "no_access" || p.kept["/minutes"] != nil {
		t.Error("Bilal by ID", done, err)
	}
	if w := p.theirs.Writes(); len(w) != 0 {
		t.Error("something was written at Microsoft", w)
	}
}

func TestKeysAreRenewedUntilMicrosoftEndsThem(t *testing.T) {
	p, ctx := start(t), context.Background()
	k := p.signIn("asha@example.test")
	next, err := p.RenewKeys(ctx, &pb.RenewKeysRequest{Tenant: k.Tenant, Refresh: k.Refresh})
	if err != nil || next.Problem != "" || next.Keys.Access == k.Access || next.Keys.Refresh == k.Refresh {
		t.Fatal(next, err)
	}
	p.theirs.Forget()
	if r, err := p.RenewKeys(ctx, &pb.RenewKeysRequest{Tenant: k.Tenant, Refresh: next.Keys.Refresh}); err != nil || r.Problem != "signed_out" {
		t.Error(r, err)
	}
	if r, err := p.LookAtLink(ctx, &pb.LookAtLinkRequest{Access: next.Keys.Access, Link: p.at + "/sites/claims/claim"}); err != nil || r.Problem != "signed_out" {
		t.Error(r, err)
	}
	code, _ := p.StartSignIn(ctx, &pb.StartSignInRequest{})
	p.theirs.Approve(code.UserCode, "", "")
	if r, err := p.FinishSignIn(ctx, &pb.FinishSignInRequest{DeviceCode: code.DeviceCode}); err != nil || r.Problem != "declined" {
		t.Error("declined", r, err)
	}
	if r, err := p.FinishSignIn(ctx, &pb.FinishSignInRequest{DeviceCode: "an old one"}); err != nil || r.Problem != "expired" {
		t.Error("expired", r, err)
	}
}

func TestWithoutAnAccountOnlyALinkForAnyoneWorks(t *testing.T) {
	p, ctx := start(t), context.Background()
	open := p.at + "/:b:/open/circular?e=x"
	r, err := p.LookAtLink(ctx, &pb.LookAtLinkRequest{Link: open})
	if err != nil || r.Problem != "" || len(r.Files) != 1 || r.Files[0].Name != "circular.pdf" || r.Files[0].Bytes == 0 {
		t.Fatal(r, err)
	}
	if done, err := p.FetchFile(ctx, &pb.FetchFileRequest{Link: open, UploadUrl: p.store + "/circular", MostBytes: 1 << 20}); err != nil || done.Problem != "" || len(p.kept["/circular"]) == 0 {
		t.Error(done, err)
	}
	for _, link := range []string{p.at + "/:b:/closed/x", p.at + "/:f:/open/folder"} {
		if r, err := p.LookAtLink(ctx, &pb.LookAtLinkRequest{Link: link}); err != nil || r.Problem != "needs_account" {
			t.Error(link, r, err)
		}
	}
}

func TestOnlySharePointIsAsked(t *testing.T) {
	asked := 0
	trap := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer trap.Close()
	p, ctx := start(t), context.Background()
	host, _ := url.Parse(p.at)
	real := New("x", p.at, false) // outside this computer a stand-in is never used
	for _, link := range []string{trap.URL + "/x", "https://sharepoint.com.example.org/x", "https://evilsharepoint.com/x", "https://sharepoint.com/x", "http://firm.sharepoint.com/x",
		"https://firm.sharepoint.com:8443/x", "https://firm.sharepoint.com@" + host.Host + "/x", "file:///etc/passwd", "", "https://onedrive.live.com/x"} {
		for name, s := range map[string]*Server{"stand-in": p.Server, "real": real} {
			for _, key := range []string{"", "access"} {
				if r, err := s.LookAtLink(ctx, &pb.LookAtLinkRequest{Access: key, Link: link}); err != nil || r.Problem != "not_a_link" {
					t.Errorf("%s %q: %v %v", name, link, r, err)
				}
			}
		}
	}
	if r, err := real.LookAtLink(ctx, &pb.LookAtLinkRequest{Link: p.at + "/:b:/open/x"}); err != nil || r.Problem != "not_a_link" {
		t.Error("plain http in production", r, err)
	}
	if asked != 0 {
		t.Error("another site was asked")
	}
	if _, err := New("", "", false).StartSignIn(ctx, &pb.StartSignInRequest{}); status.Code(err) != codes.FailedPrecondition {
		t.Error("not registered", err)
	}
}

func TestAReplyCannotSendTheKeyElsewhere(t *testing.T) {
	var got []string
	trap := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = append(got, r.Header.Get("Authorization")) }))
	defer trap.Close()
	var bad string
	liar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/content"):
			http.Redirect(w, r, bad+"/file", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/children"):
			_, _ = io.WriteString(w, `{"value":[],"@odata.nextLink":"`+bad+`/next"}`)
		default:
			_, _ = io.WriteString(w, `{"id":"f","name":"F","folder":{},"parentReference":{"driveId":"d"}}`)
		}
	}))
	defer liar.Close()
	bad = trap.URL
	s := New("x", liar.URL, true)
	if _, err := s.LookAtLink(context.Background(), &pb.LookAtLinkRequest{Access: "secret", Link: liar.URL + "/x"}); status.Code(err) != codes.Unavailable {
		t.Error("the next page", err)
	}
	if _, err := s.FetchFile(context.Background(), &pb.FetchFileRequest{Access: "secret", Drive: "d", Id: "f", MostBytes: 10}); status.Code(err) != codes.Unavailable {
		t.Error("the download", err)
	}
	if len(got) != 0 {
		t.Error("another place was asked, with", got)
	}
}

// Without a length, only the listing says how long a file is. One that grew since is not
// passed on as if it were whole.
func TestAFileThatGrewIsNotCutShort(t *testing.T) {
	p := start(t)
	long := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/content") {
			http.Redirect(w, r, "http://"+r.Host+"/download", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("first "))
		w.(http.Flusher).Flush() // now no length can be given
		_, _ = w.Write([]byte("and more"))
	}))
	t.Cleanup(long.Close)
	s := New("stand-in", long.URL, true)
	for size, want := range map[int64]string{6: "changed", 14: ""} {
		got, err := s.FetchFile(context.Background(), &pb.FetchFileRequest{Access: "key", Drive: "d", Id: "f", UploadUrl: p.store + "/grew", MostBytes: 100, ExpectedBytes: size})
		if err != nil || got.Problem != want {
			t.Errorf("listed with %d bytes: %v %v", size, got, err)
		}
	}
}
