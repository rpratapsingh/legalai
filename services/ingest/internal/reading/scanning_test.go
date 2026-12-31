package reading

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/google/uuid"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/services/ingest/internal/scan"
	"legalai.local/legalai/services/ingest/internal/scan/scantest"
)

// storage is a small S3. A step "crashes" when a request it names is refused
// after it was carried out, so the work is done and the worker never hears so.
type storage struct {
	mu      sync.Mutex
	now     map[string][]byte
	crashOn string
	crashes int
}

func (s *storage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, ok := s.now[r.URL.Path]
	switch r.Method {
	case "PUT":
		s.now[r.URL.Path], _ = io.ReadAll(r.Body)
	case "DELETE":
		delete(s.now, r.URL.Path)
	default:
		if !ok {
			w.WriteHeader(404)
			return
		}
	}
	if s.crashes > 0 && r.Method+" "+r.URL.Path == s.crashOn {
		s.crashes--
		w.WriteHeader(403) // the storage library does not repeat this by itself
		return
	}
	if r.Method == "GET" {
		_, _ = w.Write(body)
	}
}

// keeper is core: it knows the document and remembers what it was told.
type keeper struct {
	corepb.FileJobServiceClient
	job  *corepb.OpenJobResponse
	mu   sync.Mutex
	said []*corepb.ReportProgressRequest
	copy string        // the file this one copies, as core would answer
	sums [][]byte      // the fingerprints it was given
	link func() string // fetches a file added by a link, as core would, and says what went wrong
}

func (k *keeper) CollectFile(context.Context, *corepb.CollectFileRequest, ...grpc.CallOption) (*corepb.CollectFileResponse, error) {
	if k.link == nil {
		return &corepb.CollectFileResponse{}, nil
	}
	return &corepb.CollectFileResponse{Problem: k.link()}, nil
}

func (k *keeper) NoteFingerprint(_ context.Context, in *corepb.NoteFingerprintRequest, _ ...grpc.CallOption) (*corepb.NoteFingerprintResponse, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.sums = append(k.sums, in.Sha256)
	return &corepb.NoteFingerprintResponse{SameAs: k.copy}, nil
}

func (k *keeper) OpenJob(context.Context, *corepb.OpenJobRequest, ...grpc.CallOption) (*corepb.OpenJobResponse, error) {
	return k.job, nil
}

func (k *keeper) ReportProgress(_ context.Context, in *corepb.ReportProgressRequest, _ ...grpc.CallOption) (*corepb.ReportProgressResponse, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.said = append(k.said, in)
	return &corepb.ReportProgressResponse{}, nil
}

// world is one document on its way through the real steps, with everything
// around them played by stand-ins.
type world struct {
	t       *testing.T
	store   *storage
	core    *keeper
	scanner *scantest.Server
	env     *testsuite.TestWorkflowEnvironment
	doc, at string
	opened  []byte // what docproc was given
	waited  time.Duration
}

func newWorld(t *testing.T, data []byte, place string) *world {
	firm, matter, doc := uuid.New(), uuid.New(), uuid.New()
	w := &world{t: t, store: &storage{now: map[string][]byte{}}, scanner: scantest.New(t), doc: doc.String(), at: files.Key(firm, matter, doc, ""),
		core: &keeper{job: &corepb.OpenJobResponse{FirmId: firm.String(), MatterId: matter.String(), Name: "agreement.pdf", Bytes: int64(len(data))}}}
	w.store.now[w.path(place)] = data
	web := httptest.NewServer(w.store)
	t.Cleanup(web.Close)
	a := &Activities{Core: w.core, Scanner: scan.NewClamAV(w.scanner.Addr),
		Files: files.New(aws.Config{}, files.Config{Endpoint: web.URL, Region: "ap-south-1", AccessKey: "k", SecretKey: "s", Quarantine: "q", Documents: "d"})}
	var suite testsuite.WorkflowTestSuite
	w.env = suite.NewTestWorkflowEnvironment()
	w.env.SetTestTimeout(time.Minute)
	w.env.RegisterActivity(a)
	// docproc, which may open only an original.
	w.env.RegisterActivityWithOptions(func(context.Context, string) (Extracted, error) {
		w.store.mu.Lock()
		defer w.store.mu.Unlock()
		w.opened = w.store.now[w.path("d/original")]
		w.store.now[w.path("d/text.json")] = []byte(`{"pages":[]}`)
		return Extracted{Pages: 1}, nil
	}, activity.RegisterOptions{Name: ExtractName})
	return w
}

// path turns "q/original" into the full path of that file.
func (w *world) path(place string) string {
	bucket, name, _ := strings.Cut(place, "/")
	return "/" + bucket + "/" + w.at + name
}

func (w *world) run() {
	w.t.Helper()
	began := w.env.Now()
	w.env.ExecuteWorkflow(ReadFile, w.doc)
	w.waited = w.env.Now().Sub(began)
	if !w.env.IsWorkflowCompleted() || w.env.GetWorkflowError() != nil {
		w.t.Fatalf("completed %v, error %v", w.env.IsWorkflowCompleted(), w.env.GetWorkflowError())
	}
}

func (w *world) last() *corepb.ReportProgressRequest { return w.core.said[len(w.core.said)-1] }

func (w *world) stopped(problem string) {
	w.t.Helper()
	if w.opened != nil {
		w.t.Error("docproc was given the file")
	}
	if w.last().Status != "failed" || w.last().Problem != problems[problem] {
		w.t.Errorf("the lawyer sees %v, want %q", w.last(), problems[problem])
	}
}

func (w *world) gone() {
	w.t.Helper()
	for path := range w.store.now {
		w.t.Errorf("%s was left behind", strings.Replace(path, w.at, "", 1))
	}
}

var clean = scantest.Word(nil)

func TestACleanFileIsRead(t *testing.T) {
	w := newWorld(t, clean, "q/original")
	w.run()
	if !bytes.Equal(w.opened, clean) || w.scanner.Scans() != 1 || w.store.now[w.path("q/original")] != nil {
		t.Errorf("docproc got %d bytes after %d scans", len(w.opened), w.scanner.Scans())
	}
}

func TestMalwareIsDeletedAndNeverOpened(t *testing.T) {
	for name, data := range map[string][]byte{
		"on its own":          scantest.Eicar(),
		"behind a PDF's name": append([]byte("%PDF-1.7\n"), scantest.Eicar()...),
		"inside a Word file":  scantest.Word(map[string][]byte{"word/embeddings/oleObject1.bin": scantest.Eicar()}),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, data, "q/original")
			w.run()
			w.stopped(malware)
			w.gone()
		})
	}
}

// A copy of a file already in the matter is kept, scanned once, and never read.
func TestACopyIsKeptButNotRead(t *testing.T) {
	w := newWorld(t, clean, "q/original")
	w.core.copy = uuid.NewString()
	w.run()
	want := sha256.Sum256(clean)
	if len(w.core.sums) != 1 || !bytes.Equal(w.core.sums[0], want[:]) {
		t.Errorf("core was given %x, want one fingerprint %x", w.core.sums, want)
	}
	if w.opened != nil || w.scanner.Scans() != 1 {
		t.Errorf("docproc got %d bytes after %d scans", len(w.opened), w.scanner.Scans())
	}
	if !bytes.Equal(w.store.now[w.path("d/original")], clean) || w.store.now[w.path("q/original")] != nil {
		t.Error("the copy was not kept as the file's original")
	}
	for _, said := range w.core.said {
		if said.Status != "checking" {
			t.Errorf("the lawyer was told %q", said.Status)
		}
	}
}

// After an unlock the scanner sees inside for the first time.
func TestAnUnlockedFileIsScannedAgain(t *testing.T) {
	hidden := append([]byte("%PDF-1.7\n"), scantest.Eicar()...)
	w := newWorld(t, hidden, "d/unlocked")
	w.store.now[w.path("d/original")], w.store.now[w.path("d/locked")] = []byte("%PDF-1.7 locked"), []byte("%PDF-1.7 locked")
	w.run()
	w.stopped(malware)
	w.gone()

	w = newWorld(t, clean, "d/unlocked")
	w.store.now[w.path("d/original")], w.store.now[w.path("d/locked")] = []byte("%PDF-1.7 locked"), []byte("%PDF-1.7 locked")
	w.run()
	if !bytes.Equal(w.opened, clean) || w.store.now[w.path("d/unlocked")] != nil || w.store.now[w.path("d/locked")] == nil {
		t.Error("a clean unlocked copy must become the original, and the received file must stay")
	}
}

func TestFilesWaitForAScannerThatIsDown(t *testing.T) {
	w := newWorld(t, clean, "q/original")
	w.scanner.Down()
	w.env.RegisterDelayedCallback(func() {
		if w.opened != nil || w.store.now[w.path("q/original")] == nil || w.last().Status != "checking" {
			t.Errorf("after a day the file must still wait and be shown as being checked: %v", w.last())
		}
		w.scanner.Up()
	}, 24*time.Hour)
	w.run()
	if !bytes.Equal(w.opened, clean) || w.waited < 24*time.Hour || w.waited > 25*time.Hour {
		t.Errorf("read after %s, %d bytes", w.waited, len(w.opened))
	}
}

func TestFilesWaitForAScannerThatHangs(t *testing.T) {
	w := newWorld(t, clean, "q/original")
	w.scanner.Hang(true)
	w.env.RegisterDelayedCallback(func() { w.scanner.Hang(false) }, time.Second)
	w.run()
	if !bytes.Equal(w.opened, clean) || w.scanner.Scans() != 1 {
		t.Errorf("docproc got %d bytes after %d scans", len(w.opened), w.scanner.Scans())
	}
}

func TestAFileBeyondTheScannersLimitIsNotOpened(t *testing.T) {
	w := newWorld(t, clean, "q/original")
	w.scanner.Limit(10)
	w.run()
	w.stopped("unscanned")
}

// The worker dies right after storage did what it was asked. The next try must
// end the same way as if nothing had happened.
func TestACrashInTheMiddle(t *testing.T) {
	for _, crash := range []string{"GET q/original", "PUT d/original", "DELETE q/original"} {
		for name, data := range map[string][]byte{"clean": clean, "malware": scantest.Eicar()} {
			t.Run(crash+" "+name, func(t *testing.T) {
				w := newWorld(t, data, "q/original")
				how, place, _ := strings.Cut(crash, " ")
				w.store.crashOn, w.store.crashes = how+" "+w.path(place), 2
				w.run()
				if name == "malware" {
					w.stopped(malware)
					w.gone()
				} else if !bytes.Equal(w.opened, clean) || w.store.now[w.path("q/original")] != nil {
					t.Errorf("docproc got %d bytes", len(w.opened))
				}
			})
		}
	}
}

// Nothing that reaches a log may come from the file or its name.
func TestLogsSayNothingAboutTheFile(t *testing.T) {
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	newWorld(t, scantest.Eicar(), "q/original").run()
	if !strings.Contains(logged.String(), "malware stopped") || strings.Contains(logged.String(), "agreement") || strings.Contains(logged.String(), "X5O!") {
		t.Errorf("logged %s", logged.String())
	}
}

func TestAFileBehindALinkIsFetchedFirstAndThenScanned(t *testing.T) {
	data := clean
	w := newWorld(t, nil, "q/nothing")
	w.core.link = func() string {
		w.store.mu.Lock()
		defer w.store.mu.Unlock()
		w.store.now[w.path("q/original")] = data
		w.core.job.Bytes = int64(len(data)) // known only now
		return ""
	}
	w.env.ExecuteWorkflow(ReadFile, w.doc)
	if string(w.opened) != string(data) {
		t.Errorf("docproc was given %d bytes", len(w.opened))
	}

	for _, problem := range []string{"signed_out", "no_access", "too_big", "empty"} {
		w := newWorld(t, nil, "q/nothing")
		w.core.link = func() string { return problem }
		w.env.ExecuteWorkflow(ReadFile, w.doc)
		last := w.core.said[len(w.core.said)-1]
		if w.opened != nil || last.Status != "failed" || last.Problem != problems["link_"+problem] || last.Problem == "" {
			t.Errorf("%s: %v", problem, last)
		}
	}
}
