package unlock

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/google/uuid"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
)

// The test program plays the child too, as the real one does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ChildArg {
		os.Exit(One(os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// plain is an invented one-page agreement.
func plain() []byte {
	body := "BT /F1 12 Tf 60 760 Td (Either side may end this invented agreement on sixty days notice.) Tj ET"
	parts := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(body), body), "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var at []int
	for i, p := range parts {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, p)
	}
	table := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(parts)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R /ID [<00112233445566778899aabbccddeeff> <00112233445566778899aabbccddeeff>] >>\nstartxref\n%d\n%%%%EOF", len(parts)+1, table)
	return b.Bytes()
}

func locked(t *testing.T, user, owner string, aes bool, bits int) []byte {
	t.Helper()
	conf := model.NewStatelessConfiguration()
	conf.UserPW, conf.OwnerPW, conf.EncryptUsingAES, conf.EncryptKeyLength, conf.Permissions = user, owner, aes, bits, model.PermissionsNone
	var b bytes.Buffer
	if err := api.Encrypt(context.Background(), bytes.NewReader(plain()), &b, conf); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestRightAndWrongPasswords(t *testing.T) {
	for name, c := range map[string]struct {
		data     []byte
		password string
		want     int
	}{
		"right, AES 256":          {locked(t, "open-me", "boss", true, 256), "open-me", opened},
		"right, AES 128":          {locked(t, "open-me", "boss", true, 128), "open-me", opened},
		"right, older cipher":     {locked(t, "open-me", "boss", false, 128), "open-me", opened},
		"the owner's password":    {locked(t, "open-me", "boss", true, 256), "boss", opened},
		"not in English":          {locked(t, "पासवर्ड", "boss", true, 256), "पासवर्ड", opened},
		"wrong":                   {locked(t, "open-me", "boss", true, 256), "Open-Me", wrongPassword},
		"wrong, older cipher":     {locked(t, "open-me", "boss", false, 128), "x", wrongPassword},
		"not locked":              {plain(), "open-me", unreadable},
		"damaged":                 {locked(t, "open-me", "boss", true, 256)[:400], "open-me", unreadable},
		"not a PDF, and not safe": {[]byte("%PDF-1.7 nothing else"), "open-me", unreadable},
	} {
		out, code := run(context.Background(), c.data, c.password)
		if code != c.want {
			t.Errorf("%s: ended with %d, want %d", name, code, c.want)
		}
		if code != opened {
			continue
		}
		if bytes.Contains(out, []byte("/Encrypt")) {
			t.Errorf("%s: the copy is still locked", name)
		}
		if n, err := api.PageCount(context.Background(), bytes.NewReader(out), model.NewStatelessConfiguration()); err != nil || n != 1 {
			t.Errorf("%s: the copy has %d pages, error %v", name, n, err)
		}
	}
}

// bucket is storage that remembers everything it was ever sent.
type bucket struct {
	mu    sync.Mutex
	now   map[string][]byte
	seen  bytes.Buffer
	fails string // a PUT ending in this is refused
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintf(&b.seen, "%s %s %v\n", r.Method, r.URL, r.Header)
	switch body, ok := b.now[r.URL.Path]; {
	case r.Method == "PUT":
		sent, _ := io.ReadAll(r.Body)
		b.seen.Write(sent)
		if b.fails != "" && strings.HasSuffix(r.URL.Path, b.fails) {
			w.WriteHeader(403)
			return
		}
		b.now[r.URL.Path] = sent
	case ok:
		_, _ = w.Write(body)
	default:
		w.WriteHeader(404)
	}
}

func TestUnlockKeepsTheReceivedFileAndForgetsThePassword(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	store := &bucket{now: map[string][]byte{}}
	web := httptest.NewServer(store)
	t.Cleanup(web.Close)
	pub, key, _ := ed25519.GenerateKey(nil)
	l, g := bufconn.Listen(1<<20), grpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(pub)))
	pb.RegisterUnlockServiceServer(g, New(files.New(aws.Config{}, files.Config{Endpoint: web.URL, Region: "ap-south-1", AccessKey: "k", SecretKey: "s", Quarantine: "q", Documents: "d"})))
	go func() { _ = g.Serve(l) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	firm, matter, doc := uuid.New(), uuid.New(), uuid.New()
	as := func(firm uuid.UUID) context.Context {
		token, _ := authz.Issue(key, firm, uuid.New(), time.Now())
		who, err := authz.Verify(pub, token)
		if err != nil {
			t.Fatal(err)
		}
		return authz.Pass(context.Background(), who)
	}
	at, received := "/d/"+files.Key(firm, matter, doc, ""), locked(t, "Secret-Word-7", "boss", true, 256)
	store.now[at+"original"] = received
	try := func(ctx context.Context, password string) (pb.Outcome, int64, error) {
		r, err := pb.NewUnlockServiceClient(conn).Unlock(ctx, &pb.UnlockRequest{ProjectId: matter.String(), DocumentId: doc.String(), Password: password})
		return r.GetOutcome(), r.GetBytes(), err
	}
	if _, _, err := try(context.Background(), "Secret-Word-7"); err == nil {
		t.Error("it answered without an identity")
	}
	if _, _, err := try(as(uuid.New()), "Secret-Word-7"); err == nil {
		t.Error("another firm reached the file")
	}
	if got, _, err := try(as(firm), "Not-The-Word"); got != pb.Outcome_OUTCOME_WRONG_PASSWORD || err != nil || len(store.now) != 1 {
		t.Errorf("wrong password: %v %v, %d files", got, err, len(store.now))
	}
	store.fails = Unchecked // it stops halfway, and the lawyer tries again
	if _, _, err := try(as(firm), "Secret-Word-7"); err == nil {
		t.Error("a copy that was not stored was called unlocked")
	}
	store.fails = ""
	for range 2 {
		got, size, err := try(as(firm), "Secret-Word-7")
		if got != pb.Outcome_OUTCOME_UNLOCKED || err != nil || size != int64(len(store.now[at+Unchecked])) {
			t.Fatalf("right password: %v, %d bytes, %v", got, size, err)
		}
		if !bytes.Equal(store.now[at+"locked"], received) || bytes.Contains(store.now[at+Unchecked], []byte("/Encrypt")) {
			t.Error("the received file must be kept as it was, beside an unlocked copy")
		}
		if !bytes.Equal(store.now[at+"original"], received) {
			t.Error("an unlocked copy became the original before it was scanned")
		}
	}
	if logged.Len() == 0 || store.seen.Len() == 0 {
		t.Fatal("the places to look in are empty, so finding nothing proves nothing")
	}
	for _, word := range []string{"Secret-Word-7", "Not-The-Word"} {
		if strings.Contains(logged.String(), word) || bytes.Contains(store.seen.Bytes(), []byte(word)) {
			t.Error("a password reached a log or storage")
		}
	}
}
