package word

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
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/docx"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/services/ingest/internal/reading"
	"legalai.local/legalai/services/ingest/internal/scan"
	"legalai.local/legalai/services/ingest/internal/scan/scantest"
)

// crashes makes the child of a test crash, which no real file should manage.
const crashes = "crash now"

// The test program plays the child too, as the real one does.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == ChildArg {
		if len(os.Environ()) > 0 {
			os.Exit(broken) // settings and keys must not reach it
		}
		in, _ := io.ReadAll(os.Stdin)
		if bytes.Contains(in, []byte(crashes)) {
			panic("secret words of a document")
		}
		os.Exit(One(bytes.NewReader(in), os.Stdout))
	}
	os.Exit(m.Run())
}

// bucket is storage that remembers everything it was ever sent.
type bucket struct {
	mu    sync.Mutex
	now   map[string][]byte
	fails bool
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, ok := b.now[r.URL.Path]
	switch {
	case r.Method == "PUT" && b.fails:
		w.WriteHeader(403)
	case r.Method == "PUT":
		b.now[r.URL.Path], _ = io.ReadAll(r.Body)
	case r.Method == "DELETE":
		delete(b.now, r.URL.Path)
	case ok:
		_, _ = w.Write(body)
	default:
		w.WriteHeader(404)
	}
}

type world struct {
	t              *testing.T
	bucket         *bucket
	store          *files.Store
	calls          pb.WordServiceClient
	key            ed25519.PrivateKey
	pub            ed25519.PublicKey
	firm, matter   uuid.UUID
	document, copy uuid.UUID
	logged         *bytes.Buffer
}

func newWorld(t *testing.T, data []byte) *world {
	w := &world{t: t, bucket: &bucket{now: map[string][]byte{}}, firm: uuid.New(), matter: uuid.New(), document: uuid.New(), copy: uuid.New(), logged: &bytes.Buffer{}}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(w.logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	web := httptest.NewServer(w.bucket)
	t.Cleanup(web.Close)
	w.store = files.New(aws.Config{}, files.Config{Endpoint: web.URL, Region: "ap-south-1", AccessKey: "k", SecretKey: "s", Quarantine: "q", Documents: "d"})
	w.pub, w.key, _ = ed25519.GenerateKey(nil)
	l, g := bufconn.Listen(1<<20), grpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(w.pub)))
	pb.RegisterWordServiceServer(g, New(w.store))
	go func() { _ = g.Serve(l) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	w.calls = pb.NewWordServiceClient(conn)
	w.bucket.now["/d/"+w.at(w.document)] = data
	return w
}

func (w *world) at(document uuid.UUID) string {
	return files.Key(w.firm, w.matter, document, "original")
}

func (w *world) as(firm uuid.UUID) context.Context {
	token, _ := authz.Issue(w.key, firm, uuid.New(), time.Now())
	who, err := authz.Verify(w.pub, token)
	if err != nil {
		w.t.Fatal(err)
	}
	return authz.Pass(context.Background(), who)
}

func (w *world) ask(edits ...*pb.WordEdit) *pb.MakeEditedCopyRequest {
	return &pb.MakeEditedCopyRequest{MatterId: w.matter.String(), FileId: w.document.String(), NewFileId: w.copy.String(), Author: "A. Invented", At: 1_797_000_000, Edits: edits}
}

func lease(t *testing.T, more ...docx.Block) []byte {
	b, err := docx.Make(docx.Draft{Title: "Invented lease", Body: append([]docx.Block{{Kind: docx.Numbered, Text: "The tenant pays rent monthly."}, {Kind: docx.Numbered, Text: "Either side may end it."}}, more...)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// core answers the questions that the malware check asks it.
type core struct {
	corepb.FileJobServiceClient
	job *corepb.OpenJobResponse
}

// A copy we made ourselves is never fetched from elsewhere.
func (c core) CollectFile(context.Context, *corepb.CollectFileRequest, ...grpc.CallOption) (*corepb.CollectFileResponse, error) {
	return &corepb.CollectFileResponse{}, nil
}

func (c core) OpenJob(context.Context, *corepb.OpenJobRequest, ...grpc.CallOption) (*corepb.OpenJobResponse, error) {
	return c.job, nil
}
func (c core) ReportProgress(context.Context, *corepb.ReportProgressRequest, ...grpc.CallOption) (*corepb.ReportProgressResponse, error) {
	return &corepb.ReportProgressResponse{}, nil
}
func (c core) NoteFingerprint(context.Context, *corepb.NoteFingerprintRequest, ...grpc.CallOption) (*corepb.NoteFingerprintResponse, error) {
	return &corepb.NoteFingerprintResponse{}, nil
}

func TestACopyIsMadeAndWaitsForTheScan(t *testing.T) {
	original := lease(t)
	w := newWorld(t, bytes.Clone(original))
	read, err := w.calls.ReadParagraphs(w.as(w.firm), &pb.ReadParagraphsRequest{MatterId: w.matter.String(), FileId: w.document.String()})
	if err != nil || read.Outcome != pb.WordOutcome_WORD_OUTCOME_DONE || len(read.Paragraphs) != 3 || read.Next != 0 {
		t.Fatalf("%v %v", read, err)
	}
	if p := read.Paragraphs[1]; p.Number != 2 || p.Text != "The tenant pays rent monthly." || p.Label != "1." || p.ListLevel != 1 || p.Place != pb.WordPlace_WORD_PLACE_BODY {
		t.Errorf("%v", p)
	}
	edits := []*pb.WordEdit{{Paragraph: 2, Old: "monthly", New: "weekly", Comment: "Agreed."}, {Paragraph: 3, Old: "nobody", New: "x"}}
	made, err := w.calls.MakeEditedCopy(w.as(w.firm), w.ask(edits...))
	if err != nil || made.Outcome != pb.WordOutcome_WORD_OUTCOME_DONE || len(made.Refused) != 1 || made.Refused[0].Edit != 1 || made.Refused[0].Reason != pb.WordReason_WORD_REASON_NOT_FOUND {
		t.Fatalf("%v %v", made, err)
	}
	if !bytes.Equal(w.bucket.now["/d/"+w.at(w.document)], original) {
		t.Error("the original changed")
	}
	copied := w.bucket.now["/q/"+w.at(w.copy)]
	if len(w.bucket.now) != 2 || int64(len(copied)) != made.Bytes {
		t.Fatalf("the copy must be in quarantine and nowhere else: %d files", len(w.bucket.now))
	}

	// The check that every upload goes through takes it from there.
	scanner := scantest.New(t)
	check := func() error {
		env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
		a := &reading.Activities{Files: w.store, Scanner: scan.NewClamAV(scanner.Addr), Public: w.pub, Core: core{job: &corepb.OpenJobResponse{FirmId: w.firm.String(), MatterId: w.matter.String(), Bytes: made.Bytes}}}
		env.RegisterActivity(a)
		_, err := env.ExecuteActivity(a.Check, w.copy.String())
		return err
	}
	scanner.Say("stream: Invented.Malware FOUND")
	if err := check(); err == nil || w.bucket.now["/d/"+w.at(w.copy)] != nil {
		t.Errorf("malware in a copy was let through: %v", err)
	}
	scanner.Say("stream: OK")
	if err := check(); err != nil || !bytes.Equal(w.bucket.now["/d/"+w.at(w.copy)], copied) || w.bucket.now["/q/"+w.at(w.copy)] != nil {
		t.Errorf("a clean copy did not become a document: %v", err)
	}
	if _, err := w.calls.MakeEditedCopy(w.as(w.firm), w.ask(edits...)); status.Code(err) != codes.AlreadyExists {
		t.Errorf("a copy took the place of a document: %v", err)
	}
}

func TestWhoMayAskAndForWhat(t *testing.T) {
	w := newWorld(t, lease(t))
	edit := &pb.WordEdit{Paragraph: 2, Old: "monthly", New: "weekly"}
	for name, c := range map[string]struct {
		ctx    context.Context
		change func(*pb.MakeEditedCopyRequest)
		want   codes.Code
	}{
		"no identity":       {context.Background(), func(*pb.MakeEditedCopyRequest) {}, codes.Unauthenticated},
		"another firm":      {w.as(uuid.New()), func(*pb.MakeEditedCopyRequest) {}, codes.Unavailable},
		"another matter":    {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.MatterId = uuid.NewString() }, codes.Unavailable},
		"over the original": {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.NewFileId = r.FileId }, codes.InvalidArgument},
		"no new document":   {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.NewFileId = uuid.Nil.String() }, codes.InvalidArgument},
		"no author":         {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.Author = "" }, codes.InvalidArgument},
		"no time":           {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.At = 0 }, codes.InvalidArgument},
		"no edits":          {w.as(w.firm), func(r *pb.MakeEditedCopyRequest) { r.Edits = nil }, codes.InvalidArgument},
	} {
		in := w.ask(edit)
		c.change(in)
		if _, err := w.calls.MakeEditedCopy(c.ctx, in); status.Code(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, ctx := range map[string]context.Context{"no identity": context.Background(), "another firm": w.as(uuid.New())} {
		if _, err := w.calls.ReadParagraphs(ctx, &pb.ReadParagraphsRequest{MatterId: w.matter.String(), FileId: w.document.String()}); err == nil {
			t.Errorf("%s: the document was read", name)
		}
	}
	if len(w.bucket.now) != 1 {
		t.Errorf("a refused call left %d files", len(w.bucket.now)-1)
	}
}

func TestFilesThatCannotBeOpenedSayNothingOfTheirWords(t *testing.T) {
	const secret = "Secret-Word-7"
	good := lease(t, docx.Block{Text: secret})
	for name, c := range map[string]struct {
		data []byte
		want pb.WordOutcome
	}{
		"a PDF":   {[]byte("%PDF-1.7 " + secret), pb.WordOutcome_WORD_OUTCOME_NOT_WORD},
		"damaged": {good[:len(good)/2], pb.WordOutcome_WORD_OUTCOME_UNREADABLE},
		"crashes": {append(bytes.Clone(good), crashes...), pb.WordOutcome_WORD_OUTCOME_UNREADABLE},
		"too big": {make([]byte, docx.MaxFile+1), pb.WordOutcome_WORD_OUTCOME_TOO_BIG},
		"fine":    {good, pb.WordOutcome_WORD_OUTCOME_DONE},
	} {
		w := newWorld(t, c.data)
		read, e1 := w.calls.ReadParagraphs(w.as(w.firm), &pb.ReadParagraphsRequest{MatterId: w.matter.String(), FileId: w.document.String()})
		made, e2 := w.calls.MakeEditedCopy(w.as(w.firm), w.ask(&pb.WordEdit{Paragraph: 4, Old: secret, New: secret + " more", Comment: secret}))
		if e1 != nil || e2 != nil || read.Outcome != c.want || made.Outcome != c.want {
			t.Errorf("%s: %v %v, %v %v", name, read.GetOutcome(), e1, made.GetOutcome(), e2)
		}
		if len(w.bucket.now) > 1 && c.want != pb.WordOutcome_WORD_OUTCOME_DONE {
			t.Errorf("%s: a copy was stored", name)
		}
		// With storage down, the error and the log name the step and no more.
		w.bucket.fails = true
		w.copy = uuid.New()
		_, err := w.calls.MakeEditedCopy(w.as(w.firm), w.ask(&pb.WordEdit{Paragraph: 4, Old: secret, New: "x"}))
		if c.want == pb.WordOutcome_WORD_OUTCOME_DONE && (status.Code(err) != codes.Unavailable || w.logged.Len() == 0) {
			t.Errorf("%s: %v, log %q", name, err, w.logged)
		}
		if strings.Contains(fmt.Sprint(err), secret) || strings.Contains(strings.ToLower(w.logged.String()), "secret") {
			t.Errorf("%s: words of the document reached an error or a log", name)
		}
	}
	w := newWorld(t, good)
	if made, err := w.calls.MakeEditedCopy(w.as(w.firm), w.ask(&pb.WordEdit{Paragraph: 99, Old: "a", New: "b"})); err != nil || made.Outcome != pb.WordOutcome_WORD_OUTCOME_NOTHING_TO_DO || len(made.Refused) != 1 || len(w.bucket.now) != 1 {
		t.Errorf("nothing to do: %v %v", made, err)
	}
}

// A long document comes in pages that each fit in one call.
func TestALongDocumentComesInPages(t *testing.T) {
	long := docx.Block{Text: strings.Repeat("invented ", 100_000)}
	w := newWorld(t, lease(t, long, long, long, long, long, long))
	seen, calls := 0, 0
	for from := int32(0); calls == 0 || from > 0; calls++ {
		r, err := w.calls.ReadParagraphs(w.as(w.firm), &pb.ReadParagraphsRequest{MatterId: w.matter.String(), FileId: w.document.String(), From: from})
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range r.Paragraphs {
			if seen++; int(p.Number) != seen {
				t.Fatalf("paragraph %d came as number %d", p.Number, seen)
			}
		}
		from = r.Next
	}
	if seen != 9 || calls < 2 {
		t.Errorf("%d paragraphs in %d calls", seen, calls)
	}
}

// The contract and the engine use the same numbers.
func TestReasonsMatchTheContract(t *testing.T) {
	for r := docx.NoReason; r <= docx.NoRoom; r++ {
		name, ok := pb.WordReason_name[int32(r)]
		if !ok || (r.String() == "") != (r == docx.NoReason) {
			t.Errorf("reason %d: %q, %q", r, name, r)
		}
	}
	if len(pb.WordReason_name) != int(docx.NoRoom)+1 || pb.WordReason(docx.NotText) != pb.WordReason_WORD_REASON_NOT_TEXT || pb.WordPlace(docx.Note+1) != pb.WordPlace_WORD_PLACE_NOTE {
		t.Error("the contract and the engine disagree")
	}
}
