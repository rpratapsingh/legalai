package reading

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/writer"
)

func TestWorkflowEndings(t *testing.T) {
	gone := temporal.NewNonRetryableApplicationError("stopped", noAccess, nil)
	for name, c := range map[string]struct {
		check, extract, store error
		fails                 string // the reason passed to Fail, or "-" when Fail must not run
	}{
		"all good":                              {nil, nil, nil, "-"},
		"password":                              {nil, bad("password"), nil, "password"},
		"malware, and the file will not delete": {bad(malware), nil, nil, malware},
		"not a real PDF":                        {bad("type"), nil, nil, "type"},
		"access lost while storing":             {nil, nil, gone, "-"},
		"keeps failing":                         {nil, errors.New("private words from the file"), nil, ""},
	} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivity(&Activities{})
		env.RegisterActivityWithOptions(func(context.Context, string) (Extracted, error) { return Extracted{}, nil }, activity.RegisterOptions{Name: ExtractName})
		failed := "-"
		env.OnActivity("Check", mock.Anything, "d").Return(c.check)
		env.OnActivity("Unpack", mock.Anything, "d").Return(Unpacked{}, nil).Maybe()
		env.OnActivity("Place", mock.Anything, "d").Return("a/b/d/", nil).Maybe()
		env.OnActivity(ExtractName, mock.Anything, "a/b/d/").Return(Extracted{Pages: 2}, c.extract).Maybe()
		env.OnActivity("StoreText", mock.Anything, "d").Return(c.store).Maybe()
		env.OnActivity("Describe", mock.Anything, "d").Return(errors.New("the model is away")).Maybe() // never stops the reading
		env.OnActivity("Finish", mock.Anything, "d").Return(nil).Maybe()
		env.OnActivity("Remove", mock.Anything, "d").Return(errors.New("storage is away")).Maybe()
		env.OnActivity("Fail", mock.Anything, "d", mock.Anything).Return(func(_ context.Context, _, reason string) error { failed = reason; return nil }).Maybe()
		env.ExecuteWorkflow(ReadFile, "d")
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || failed != c.fails {
			t.Errorf("%s: completed %v, error %v, failed with %q, want %q", name, env.IsWorkflowCompleted(), env.GetWorkflowError(), failed, c.fails)
		}
	}
}

func TestZipsAndEmailsAreReadPartByPart(t *testing.T) {
	for name, c := range map[string]struct {
		opened      Unpacked
		readsItsOwn bool // the file's own text goes on to be stored
		usesDocproc bool
	}{
		"a zip ends once its parts are started":     {Unpacked{Parts: []string{"p1", "p2"}, Done: true}, false, false},
		"an e-mail stores its text without docproc": {Unpacked{Parts: []string{"p1"}, Body: true}, true, false},
		"any other file goes on as before":          {Unpacked{}, true, true},
	} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivity(&Activities{})
		env.RegisterActivityWithOptions(func(context.Context, string) (Extracted, error) { return Extracted{}, nil }, activity.RegisterOptions{Name: ExtractName})
		env.RegisterWorkflowWithOptions(ReadFile, workflow.RegisterOptions{Name: WorkflowName})
		var started []string
		env.OnWorkflow(WorkflowName, mock.Anything, "d").Return(ReadFile) // the run under test is the real one
		env.OnWorkflow(WorkflowName, mock.Anything, mock.MatchedBy(func(id string) bool { return id != "d" })).Return(func(_ workflow.Context, part string) error { started = append(started, part); return nil })
		env.OnActivity("Check", mock.Anything, "d").Return(nil)
		env.OnActivity("Unpack", mock.Anything, "d").Return(c.opened, nil)
		placed, stored := false, false
		env.OnActivity("Place", mock.Anything, "d").Return(func(context.Context, string) (string, error) { placed = true; return "a/b/d/", nil }).Maybe()
		env.OnActivity(ExtractName, mock.Anything, "a/b/d/").Return(Extracted{Pages: 1}, nil).Maybe()
		env.OnActivity("StoreText", mock.Anything, "d").Return(func(context.Context, string) error { stored = true; return nil }).Maybe()
		env.OnActivity("Describe", mock.Anything, "d").Return(nil).Maybe()
		env.OnActivity("Finish", mock.Anything, "d").Return(nil).Maybe()
		env.ExecuteWorkflow(ReadFile, "d")
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
			t.Fatalf("%s: completed %v, error %v", name, env.IsWorkflowCompleted(), env.GetWorkflowError())
		}
		if len(started) != len(c.opened.Parts) || stored != c.readsItsOwn || placed != c.usesDocproc {
			t.Errorf("%s: started %v, stored %v, placed %v", name, started, stored, placed)
		}
	}
}

func TestFilesAreInspectedNotTrusted(t *testing.T) {
	pack := func(files map[string]string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for name, body := range files {
			w, _ := z.Create(name)
			w.Write([]byte(body))
		}
		z.Close()
		return b.Bytes()
	}
	mail := "From: Meera Example <meera@example.test>\r\nTo: Seller <seller@example.test>\r\nSubject: Invented letter\r\nDate: Mon, 2 Dec 2024 10:00:00 +0530\r\nMIME-Version: 1.0\r\n\r\nThe looms were late.\r\n"
	for name, c := range map[string]struct {
		data       []byte
		kind, want string
	}{
		"pdf":          {[]byte("%PDF-1.7 ..."), "pdf", ""},
		"word":         {pack(map[string]string{"word/document.xml": "<w/>"}), "word", ""},
		"excel":        {pack(map[string]string{"xl/workbook.xml": "<w/>"}), "excel", ""},
		"powerpoint":   {pack(map[string]string{"ppt/presentation.xml": "<p/>"}), "powerpoint", ""},
		"photo":        {[]byte("\xff\xd8\xff\xe0 jpeg"), "image", ""},
		"png":          {[]byte("\x89PNG\r\n\x1a\n rest"), "image", ""},
		"e-mail":       {[]byte(mail), "email", ""},
		"other zip":    {pack(map[string]string{"run.sh": "echo"}), "archive", ""},
		"program":      {[]byte("MZ\x90\x00 pretending to be x.pdf"), "", "type"},
		"web page":     {[]byte("<html><script>"), "", "type"},
		"plain notes":  {[]byte("From the desk of nobody\n\nSome notes."), "", "type"},
		"archive bomb": {pack(map[string]string{"word/document.xml": strings.Repeat("0", 64<<20)}), "", "too_big"},
		"zip of bombs": {pack(map[string]string{"a.txt": strings.Repeat("0", 64<<20)}), "", "too_big"},
		"half a zip":   {[]byte("PK\x03\x04 and nothing else"), "", "damaged"},
		// A zip that says %PDF- near its start must not skip the zip checks.
		"zip posing as a pdf":  {pack(map[string]string{"%PDF-1.7": strings.Repeat("0", 64<<20)}), "", "too_big"},
		"pdf after some bytes": {[]byte("\x00\x01junk %PDF-1.4 ..."), "pdf", ""},
		"empty":                {nil, "", "type"},
	} {
		if kind, got := inspect(c.data); got != c.want || kind != c.kind {
			t.Errorf("%s: got %q %q, want %q %q", name, kind, got, c.kind, c.want)
		}
	}
}

type core struct {
	corepb.FileJobServiceClient
	said *corepb.ReportProgressRequest
}

func (c *core) ReportProgress(_ context.Context, in *corepb.ReportProgressRequest, _ ...grpc.CallOption) (*corepb.ReportProgressResponse, error) {
	c.said = in
	return &corepb.ReportProgressResponse{}, nil
}

func TestALockedFileWaitsInsteadOfFailing(t *testing.T) {
	for reason, want := range map[string][2]string{"password": {"needs_password", ""}, "damaged": {"failed", problems["damaged"]}, "new code": {"failed", problems[""]}} {
		c := &core{}
		if err := (&Activities{Core: c}).Fail(context.Background(), "d", reason); err != nil || c.said.Status != want[0] || c.said.Problem != want[1] {
			t.Errorf("%s: said %v, error %v, want %v", reason, c.said, err, want)
		}
	}
}

func TestADateIsKeptOnlyWhenTheFileSaysIt(t *testing.T) {
	says := []writer.Source{{Text: "Invented letter dated 12th December 2024 about the late lot."}, {Text: "Ref. 05/01/2025"}}
	for given, want := range map[string]string{"2024-12-12": "2024-12-12", "2025-01-05": "2025-01-05", "2024-12-13": "", "soon": "", "": ""} {
		if got := tidyDate(given, says); got != want {
			t.Errorf("%q: got %q, want %q", given, got, want)
		}
	}
	if got := tidyTitle(`  "Letter from   X to Y."  `); got != "Letter from X to Y" {
		t.Errorf("title %q", got)
	}
}
