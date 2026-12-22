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
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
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
		env.OnActivity("Place", mock.Anything, "d").Return("a/b/d/", nil).Maybe()
		env.OnActivity(ExtractName, mock.Anything, "a/b/d/").Return(Extracted{Pages: 2}, c.extract).Maybe()
		env.OnActivity("Store", mock.Anything, "d").Return(c.store).Maybe()
		env.OnActivity("Remove", mock.Anything, "d").Return(errors.New("storage is away")).Maybe()
		env.OnActivity("Fail", mock.Anything, "d", mock.Anything).Return(func(_ context.Context, _, reason string) error { failed = reason; return nil }).Maybe()
		env.ExecuteWorkflow(ReadFile, "d")
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || failed != c.fails {
			t.Errorf("%s: completed %v, error %v, failed with %q, want %q", name, env.IsWorkflowCompleted(), env.GetWorkflowError(), failed, c.fails)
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
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"pdf":          {[]byte("%PDF-1.7 ..."), ""},
		"word":         {pack(map[string]string{"word/document.xml": "<w/>"}), ""},
		"program":      {[]byte("MZ\x90\x00 pretending to be x.pdf"), "type"},
		"web page":     {[]byte("<html><script>"), "type"},
		"other zip":    {pack(map[string]string{"run.sh": "echo"}), "type"},
		"archive bomb": {pack(map[string]string{"word/document.xml": strings.Repeat("0", 64<<20)}), "too_big"},
		"half a zip":   {[]byte("PK\x03\x04 and nothing else"), "damaged"},
		// A zip that says %PDF- near its start must not skip the zip checks.
		"zip posing as a pdf":  {pack(map[string]string{"%PDF-1.7": strings.Repeat("0", 64<<20)}), "too_big"},
		"pdf after some bytes": {[]byte("\x00\x01junk %PDF-1.4 ..."), ""},
		"empty":                {nil, "type"},
	} {
		if got := inspect(c.data); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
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
