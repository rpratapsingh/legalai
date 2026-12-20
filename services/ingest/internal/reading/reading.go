// Package reading takes an uploaded file to searchable passages. Each step can
// be repeated, so a crash costs one step. Temporal sees only the document's ID.
package reading

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/services/ingest/internal/split"
)

// Part of the contract with core and docproc.
const (
	Queue        = "ingest"
	ExtractQueue = "docproc"
	WorkflowName = "ReadDocument"
	ExtractName  = "ExtractText"

	badFile  = "BadFile"  // the lawyer must act; the reason is a code below
	noAccess = "NoAccess" // the person was removed; stop quietly

	needsPassword = "password" // docproc's word for a locked file
)

// Problems are codes in Temporal and plain words only in our own database.
var problems = map[string]string{
	"size":        "The upload didn't finish. Upload the file again.",
	"type":        "This isn't a real PDF or Word file.",
	"too_big":     "This file unpacks to more than we can read safely.",
	needsPassword: "", // a state of its own, not a failure
	"damaged":     "This file is damaged and can't be opened.",
	"unreadable":  "We couldn't read any text in this file.",
	"":            "Something went wrong while reading this file. Upload it again.",
}

type Extracted struct {
	Pages int `json:"pages"`
}

// ReadDocument is the workflow.
func ReadDocument(ctx workflow.Context, document string) error {
	step := func(timeout, beat time.Duration, queue string) workflow.Context {
		return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: queue, StartToCloseTimeout: timeout, HeartbeatTimeout: beat,
			RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: 8, NonRetryableErrorTypes: []string{badFile, noAccess}}})
	}
	var a *Activities
	err := workflow.ExecuteActivity(step(5*time.Minute, temporalx.DeadAfter, Queue), a.Check, document).Get(ctx, nil)
	var prefix string
	if err == nil {
		err = workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), a.Place, document).Get(ctx, &prefix)
	}
	var found Extracted
	if err == nil {
		// A 10,000 page scan takes hours. The heartbeat notices a dead worker in half a minute.
		err = workflow.ExecuteActivity(step(12*time.Hour, temporalx.DeadAfter, ExtractQueue), ExtractName, prefix).Get(ctx, &found)
	}
	if err == nil {
		err = workflow.ExecuteActivity(step(6*time.Hour, temporalx.DeadAfter, Queue), a.Store, document).Get(ctx, nil)
	}
	if err == nil {
		return nil
	}
	var app *temporal.ApplicationError
	if errors.As(err, &app) && app.Type() == noAccess {
		return nil
	}
	reason := ""
	if app != nil && app.Type() == badFile {
		reason = app.Message()
	}
	return workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), a.Fail, document, reason).Get(ctx, nil)
}

type Activities struct {
	Core   corepb.DocumentJobServiceClient
	Search searchpb.SearchServiceClient
	Files  *files.Store
	Public ed25519.PublicKey
}

func bad(code string) error { return temporal.NewNonRetryableApplicationError(code, badFile, nil) }

func (a *Activities) open(ctx context.Context, document string) (*corepb.OpenJobResponse, string, error) {
	job, err := a.Core.OpenJob(ctx, &corepb.OpenJobRequest{DocumentId: document})
	if err != nil {
		return nil, "", stop(err)
	}
	firm, e1 := uuid.Parse(job.FirmId)
	project, e2 := uuid.Parse(job.ProjectId)
	id, e3 := uuid.Parse(document)
	return job, files.Key(firm, project, id, ""), errors.Join(e1, e2, e3)
}

func stop(err error) error {
	if status.Code(err) == codes.NotFound {
		return temporal.NewNonRetryableApplicationError("stopped", noAccess, nil)
	}
	return fmt.Errorf("a service is unavailable: %s", status.Code(err))
}

func (a *Activities) report(ctx context.Context, in *corepb.ReportProgressRequest) error {
	if _, err := a.Core.ReportProgress(ctx, in); err != nil {
		return stop(err)
	}
	return nil
}

// Check looks at the file before anything opens it, then moves it out of
// quarantine. The name is never trusted.
func (a *Activities) Check(ctx context.Context, document string) error {
	defer temporalx.KeepAlive(ctx)()
	job, prefix, err := a.open(ctx, document)
	if err != nil {
		return err
	}
	if err := a.report(ctx, &corepb.ReportProgressRequest{DocumentId: document, Status: "checking"}); err != nil {
		return err
	}
	data, err := a.Files.Get(ctx, a.Files.Quarantine, prefix+"original", job.Bytes)
	if errors.Is(err, files.ErrTooLarge) || err == nil && int64(len(data)) != job.Bytes {
		return bad("size")
	}
	if err != nil {
		// A repeat after the move finds it already in place. So does the run after
		// an unlock, whose copy never went through quarantine.
		if moved, again := a.Files.Get(ctx, a.Files.Documents, prefix+"original", job.Bytes); again == nil && int64(len(moved)) == job.Bytes {
			return nil
		}
		return errors.New("the upload is not in storage yet")
	}
	if code := inspect(data); code != "" {
		return bad(code)
	}
	if err := a.Files.Put(ctx, a.Files.Documents, prefix+"original", bytes.NewReader(data)); err != nil {
		return errors.New("could not store the file")
	}
	return a.Files.Delete(ctx, a.Files.Quarantine, prefix+"original")
}

const maxUnpacked, maxEntries, maxRatio = 1 << 30, 10_000, 200

func inspect(data []byte) (problem string) {
	if i := bytes.Index(data[:min(len(data), 1024)], []byte("%PDF-")); i >= 0 {
		return ""
	}
	if !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		return "type"
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "damaged"
	}
	var total uint64
	word := false
	for _, f := range z.File {
		total += f.UncompressedSize64
		word = word || f.Name == "word/document.xml"
	}
	if len(z.File) > maxEntries || total > maxUnpacked || total > 1<<20 && total/uint64(len(data)) > maxRatio {
		return "too_big"
	}
	if !word {
		return "type"
	}
	return ""
}

// Place tells docproc where the file is. docproc gets a location, no identity.
func (a *Activities) Place(ctx context.Context, document string) (string, error) {
	_, prefix, err := a.open(ctx, document)
	if err != nil {
		return "", err
	}
	return prefix, a.report(ctx, &corepb.ReportProgressRequest{DocumentId: document, Status: "reading"})
}

// Store splits the extracted text and hands it to search in small batches.
func (a *Activities) Store(ctx context.Context, document string) error {
	defer temporalx.KeepAlive(ctx)()
	job, prefix, err := a.open(ctx, document)
	if err != nil {
		return err
	}
	raw, err := a.Files.Get(ctx, a.Files.Documents, prefix+"text.json", 1<<30)
	if err != nil {
		return errors.New("the extracted text is missing")
	}
	var doc struct {
		Pages []struct {
			Number int    `json:"number"`
			Text   string `json:"text"`
		} `json:"pages"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return errors.New("the extracted text is not readable")
	}
	var all []*searchpb.NewPassage
	for _, p := range doc.Pages {
		for _, s := range split.Page(p.Number, p.Text) {
			all = append(all, &searchpb.NewPassage{Ordinal: int32(len(all)), Page: int32(s.Page), Text: s.Text})
		}
	}
	if len(all) == 0 {
		return bad("unreadable")
	}
	if err := a.report(ctx, &corepb.ReportProgressRequest{DocumentId: document, Status: "indexing", Pages: int32(len(doc.Pages))}); err != nil {
		return err
	}
	const batch = 64
	for from := 0; from < len(all); from += batch {
		// A new identity each time: it lasts a minute, and access may have ended.
		if job, _, err = a.open(ctx, document); err != nil {
			return err
		}
		who, err := authz.Verify(a.Public, job.Scope)
		if err != nil {
			return errors.New("the identity was not accepted")
		}
		if _, err := a.Search.PutPassages(authz.Pass(ctx, who), &searchpb.PutPassagesRequest{ProjectId: job.ProjectId, DocumentId: document, DocumentName: job.Name, Passages: all[from:min(from+batch, len(all))]}); err != nil {
			return stop(err)
		}
	}
	warnings := doc.Warnings
	if len(warnings) > 200 {
		warnings = append(warnings[:200], fmt.Sprintf("and %d more pages", len(doc.Warnings)-200))
	}
	return a.report(ctx, &corepb.ReportProgressRequest{DocumentId: document, Status: "ready", Pages: int32(len(doc.Pages)), Warnings: append([]string{}, warnings...)})
}

func (a *Activities) Fail(ctx context.Context, document, reason string) error {
	text, ok := problems[strings.TrimSpace(reason)]
	if !ok {
		text = problems[""]
	}
	state := "failed"
	if strings.TrimSpace(reason) == needsPassword {
		state = "needs_password" // core asks the lawyer, and unlocking starts a new run
	}
	err := a.report(ctx, &corepb.ReportProgressRequest{DocumentId: document, Status: state, Problem: text})
	var app *temporal.ApplicationError
	if errors.As(err, &app) && app.Type() == noAccess {
		return nil
	}
	return err
}
