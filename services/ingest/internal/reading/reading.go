// Package reading takes an uploaded file to searchable passages. Each step can
// be repeated, so a crash costs one step. Temporal sees only the document's ID.
package reading

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	searchpb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/usage"
	"legalai.local/legalai/services/ingest/internal/scan"
	"legalai.local/legalai/services/ingest/internal/split"
	"legalai.local/legalai/services/ingest/internal/unlock"
)

// Part of the contract with core and docproc.
const (
	Queue        = "ingest"
	ExtractQueue = "docproc"
	WorkflowName = "ReadFile"
	ExtractName  = "ExtractText"

	badFile  = "BadFile"  // the lawyer must act; the reason is a code below
	noAccess = "NoAccess" // the person was removed; stop quietly
	notYet   = "NotYet"   // the scanner gave no answer; the file waits
	isCopy   = "IsCopy"   // the same bytes as another file of the matter; not read

	needsPassword = "password" // docproc's word for a locked file
	malware       = "malware"
)

// Problems are codes in Temporal and plain words only in our own database.
var problems = map[string]string{
	"size":            "The upload didn't finish. Upload the file again.",
	"type":            "This isn't a file we can read: a PDF, Word, Excel or PowerPoint file, a photo, an e-mail or a zip.",
	"too_many":        "This zip or e-mail holds more files than we take from one. Split it and add the parts.",
	"too_big":         "This file unpacks to more than we can read safely.",
	needsPassword:     "", // a state of its own, not a failure
	malware:           "This file was stopped because it contains malware. Nobody can open it.",
	"unscanned":       "This file is too large or too complex to check for malware, so it was not opened.",
	"damaged":         "This file is damaged and can't be opened.",
	"link_signed_out": "Your Microsoft account must be connected again. Connect it in Settings, then add the link again.",
	"link_no_access":  "Your Microsoft account can't open this file, or it is no longer there.",
	"link_too_big":    "This file is larger than 200 MB.",
	"link_changed":    "This file changed in SharePoint while it was being fetched. Add it from the link again.",
	"link_empty":      "This file is empty.",
	"unreadable":      "We couldn't read any text in this file.",
	"":                "Something went wrong while reading this file. Upload it again.",
}

type Extracted struct {
	Pages int `json:"pages"`
}

// ReadFile is the workflow.
func ReadFile(ctx workflow.Context, document string) error {
	step := func(timeout, beat time.Duration, queue string) workflow.Context {
		return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: queue, StartToCloseTimeout: timeout, HeartbeatTimeout: beat,
			RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: 8, NonRetryableErrorTypes: []string{badFile, noAccess}}})
	}
	var activities *Activities
	var err error
	// With no answer from the scanner the file waits here, for days if need be.
	// It is never let through, and the lawyer still sees it being checked.
	for wait := 2 * time.Second; ; wait = min(2*wait, time.Minute) {
		err = workflow.ExecuteActivity(step(10*time.Minute, temporalx.DeadAfter, Queue), activities.Check, document).Get(ctx, nil)
		if kind(err) != notYet {
			break
		}
		if err := workflow.Sleep(ctx, wait); err != nil {
			return err
		}
		if workflow.GetInfo(ctx).GetContinueAsNewSuggested() {
			return workflow.NewContinueAsNewError(ctx, WorkflowName, document) // a long wait fills the history
		}
	}
	// A zip or an e-mail is taken apart, and each part is read on its own. Runs
	// that began before files had kinds go on as they were.
	var opened Unpacked
	if err == nil && workflow.GetVersion(ctx, "parts", workflow.DefaultVersion, 1) == 1 {
		err = workflow.ExecuteActivity(step(30*time.Minute, temporalx.DeadAfter, Queue), activities.Unpack, document).Get(ctx, &opened)
		for _, part := range opened.Parts {
			if err != nil {
				break
			}
			err = readPart(ctx, part)
		}
		if err == nil && opened.Done {
			return nil
		}
	}
	var prefix string
	if err == nil && !opened.Body {
		err = workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), activities.Place, document).Get(ctx, &prefix)
	}
	var found Extracted
	if err == nil && !opened.Body {
		// A 10,000 page scan takes hours. The heartbeat notices a dead worker in half a minute.
		err = workflow.ExecuteActivity(step(12*time.Hour, temporalx.DeadAfter, ExtractQueue), ExtractName, prefix).Get(ctx, &found)
	}
	if err == nil && workflow.GetVersion(ctx, "describe", workflow.DefaultVersion, 1) == 1 {
		// Described while it is made searchable, so the lawyer opens it with its title.
		err = workflow.ExecuteActivity(step(6*time.Hour, temporalx.DeadAfter, Queue), activities.StoreText, document).Get(ctx, nil)
		if err == nil {
			// Describing is a help, never a condition: a failure leaves the file untitled.
			describe := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: Queue, StartToCloseTimeout: 15 * time.Minute, HeartbeatTimeout: temporalx.DeadAfter,
				RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: 3, NonRetryableErrorTypes: []string{badFile, noAccess}}})
			if kind(workflow.ExecuteActivity(describe, activities.Describe, document).Get(ctx, nil)) == noAccess {
				return nil
			}
			err = workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), activities.Finish, document).Get(ctx, nil)
		}
	} else if err == nil {
		err = workflow.ExecuteActivity(step(6*time.Hour, temporalx.DeadAfter, Queue), activities.Store, document).Get(ctx, nil)
	}
	if err == nil {
		return nil
	}
	if kind(err) == noAccess || kind(err) == isCopy {
		return nil // a copy waits for the lawyer, who sees it marked
	}
	reason := ""
	var app *temporal.ApplicationError
	if errors.As(err, &app) && app.Type() == badFile {
		reason = app.Message()
	}
	if reason == malware {
		// A step of its own, so a crash cannot delete the file and forget why. The
		// lawyer is told even if deleting keeps failing. Without access to the
		// matter there is no one to tell.
		if err := workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), activities.Remove, document).Get(ctx, nil); kind(err) == noAccess {
			return nil
		} else if err != nil {
			workflow.GetLogger(ctx).Error("an infected file could not be deleted", "file", document)
		}
	}
	return workflow.ExecuteActivity(step(temporalx.DeadAfter, 0, Queue), activities.Fail, document, reason).Get(ctx, nil)
}

// readPart starts the reading of a part as a run of its own, which goes on when
// this one ends. A part already being read is left to that run.
func readPart(ctx workflow.Context, part string) error {
	child := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
		WorkflowID:        "document-" + part,
		TaskQueue:         Queue,
		ParentClosePolicy: enumspb.PARENT_CLOSE_POLICY_ABANDON,
	})
	err := workflow.ExecuteChildWorkflow(child, WorkflowName, part).GetChildWorkflowExecution().Get(ctx, nil)
	if temporal.IsWorkflowExecutionAlreadyStartedError(err) {
		return nil
	}
	return err
}

// kind is our own name for why a step ended, if it has one.
func kind(err error) string {
	var app *temporal.ApplicationError
	if errors.As(err, &app) {
		return app.Type()
	}
	return ""
}

type Activities struct {
	Models  mpb.ModelGatewayServiceClient // describes files; none leaves them undescribed
	Core    corepb.FileJobServiceClient
	Search  searchpb.SearchServiceClient
	Files   *files.Store
	Scanner scan.Scanner
	Public  ed25519.PublicKey
}

func bad(code string) error { return temporal.NewNonRetryableApplicationError(code, badFile, nil) }

func (a *Activities) open(ctx context.Context, document string) (*corepb.OpenJobResponse, string, error) {
	job, err := a.Core.OpenJob(ctx, &corepb.OpenJobRequest{FileId: document})
	if err != nil {
		return nil, "", stop(err)
	}
	firm, e1 := uuid.Parse(job.FirmId)
	matter, e2 := uuid.Parse(job.MatterId)
	id, e3 := uuid.Parse(document)
	return job, files.Key(firm, matter, id, ""), errors.Join(e1, e2, e3)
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

// Check scans the file for malware, looks at what it really is, and only then
// makes it the document's original. Nothing else may open a file before this, and
// docproc can read nothing but an original. The name is never trusted.
func (a *Activities) Check(ctx context.Context, document string) error {
	defer temporalx.KeepAlive(ctx)()
	// A file added by a link is fetched first, and only then is its size known.
	got, err := a.Core.CollectFile(ctx, &corepb.CollectFileRequest{FileId: document})
	if err != nil && status.Code(err) != codes.Unimplemented { // an older core knows only uploads
		return stop(err)
	}
	if got.GetProblem() != "" {
		return bad("link_" + got.Problem)
	}
	job, prefix, err := a.open(ctx, document)
	if err != nil {
		return err
	}
	if err := a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "checking"}); err != nil {
		return err
	}
	if err := a.Scanner.Ready(ctx); err != nil {
		return waits(ctx, document, err)
	}
	// The file is fetched once, and those bytes are what is scanned and kept. The
	// upload link still works for some minutes, so the stored copy can change.
	from, data, err := a.fetch(ctx, prefix, job.Bytes)
	if err != nil {
		return err
	}
	found, err := a.Scanner.Scan(ctx, scan.File{Bucket: from.bucket, Key: from.key, Data: data})
	if err != nil {
		return waits(ctx, document, err)
	}
	switch found.State {
	case scan.Clean:
	case scan.Infected:
		slog.WarnContext(ctx, "malware stopped", "file", document, "malware", found.Name)
		return bad(malware)
	case scan.TooBig:
		slog.WarnContext(ctx, "a file is beyond the scanner's limits", "file", document, "limit", found.Name)
		return bad("unscanned")
	default:
		return waits(ctx, document, errors.New("the malware scanner gave no result"))
	}
	// Only the matter's own files are compared, inside core. The fingerprint is
	// of the bytes just scanned, and core keeps the first one a file gets.
	sum := sha256.Sum256(data)
	same, err := a.Core.NoteFingerprint(ctx, &corepb.NoteFingerprintRequest{FileId: document, Sha256: sum[:]})
	if err != nil {
		return stop(err)
	}
	if same.GetSameAs() != "" {
		// Kept like any checked file, so it can be saved, trashed or read after all.
		if err := a.keep(ctx, from, prefix, data); err != nil {
			return err
		}
		return temporal.NewNonRetryableApplicationError("a copy", isCopy, nil)
	}
	kind, code := inspect(data)
	if code != "" {
		return bad(code)
	}
	if err := a.keep(ctx, from, prefix, data); err != nil {
		return err
	}
	return a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "checking", Kind: kind})
}

// keep makes checked bytes the file's original and clears the unchecked copy.
func (a *Activities) keep(ctx context.Context, from place, prefix string, data []byte) error {
	original := place{a.Files.Documents, prefix + "original"}
	if from == original {
		return nil
	}
	if err := a.Files.Put(ctx, original.bucket, original.key, bytes.NewReader(data)); err != nil {
		return errors.New("could not store the file")
	}
	if err := a.Files.Delete(ctx, from.bucket, from.key); err != nil {
		return errors.New("could not clear the unchecked copy")
	}
	return nil
}

// labelled names the file a model call reads, for the record of that call.
func labelled(ctx context.Context, document string) context.Context {
	if id, err := uuid.Parse(document); err == nil {
		return usage.Work(ctx, "file", id)
	}
	return ctx
}

// waits ends this try. The workflow tries again for as long as it takes.
func waits(ctx context.Context, document string, err error) error {
	slog.WarnContext(ctx, "a file is waiting for the malware scanner", "file", document, "error", err.Error())
	return temporal.NewNonRetryableApplicationError("the malware scanner gave no answer", notYet, nil)
}

type place struct{ bucket, key string }

// fetch finds the file: an upload in quarantine, a copy that a password has just
// unlocked, or, when an earlier try stopped halfway, the original itself.
func (a *Activities) fetch(ctx context.Context, prefix string, size int64) (place, []byte, error) {
	places := []place{{a.Files.Quarantine, prefix + "original"}, {a.Files.Documents, prefix + unlock.Unchecked}, {a.Files.Documents, prefix + "original"}}
	wrongSize := false
	for i, at := range places {
		data, err := a.Files.Get(ctx, at.bucket, at.key, size)
		if err == nil && int64(len(data)) == size {
			return at, data, nil
		}
		wrongSize = wrongSize || i == 0 && (err == nil || errors.Is(err, files.ErrTooLarge))
	}
	if wrongSize {
		return place{}, nil, bad("size")
	}
	return place{}, nil, errors.New("the upload is not in storage yet")
}

// Remove deletes every copy of an infected file, the locked one it came from too.
func (a *Activities) Remove(ctx context.Context, document string) error {
	_, prefix, err := a.open(ctx, document)
	if err != nil {
		return err
	}
	for _, at := range []place{{a.Files.Quarantine, "original"}, {a.Files.Documents, unlock.Unchecked}, {a.Files.Documents, "original"}, {a.Files.Documents, "locked"}} {
		if err := a.Files.Delete(ctx, at.bucket, prefix+at.key); err != nil {
			return errors.New("could not delete an infected file")
		}
	}
	return nil
}

const maxUnpacked, maxEntries, maxRatio = 1 << 30, 10_000, 200

// inspect says what a file really is, from its bytes. The name is never trusted.
// A zip is read only as an Office file or as an archive to take apart, and its
// size is checked either way, whatever its name or its parts.
func inspect(data []byte) (kind, problem string) {
	switch {
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")), bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image", ""
	case !bytes.HasPrefix(data, []byte("PK\x03\x04")):
		// A PDF's header may sit a little way into the file, as readers allow.
		if bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
			return "pdf", ""
		}
		if email(data) {
			return "email", ""
		}
		return "", "type"
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", "damaged"
	}
	var total uint64
	office := ""
	for _, f := range z.File {
		total += f.UncompressedSize64
		switch f.Name {
		case "word/document.xml":
			office = "word"
		case "xl/workbook.xml":
			office = "excel"
		case "ppt/presentation.xml":
			office = "powerpoint"
		}
	}
	if len(z.File) > maxEntries || total > maxUnpacked || total > 1<<20 && total/uint64(len(data)) > maxRatio {
		return "", "too_big"
	}
	if office != "" {
		return office, ""
	}
	return "archive", ""
}

// email is true for a message saved from a mail program: plain text that starts
// with headers, among them who it is from and a date or a subject.
func email(data []byte) bool {
	head := data[:min(len(data), 16<<10)]
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	end := bytes.Index(head, []byte("\n\n"))
	if alt := bytes.Index(head, []byte("\r\n\r\n")); alt >= 0 && (end < 0 || alt < end) {
		end = alt
	}
	if end <= 0 {
		return false
	}
	seen := map[string]bool{}
	for _, line := range bytes.Split(head[:end], []byte("\n")) {
		name, _, ok := bytes.Cut(bytes.TrimRight(line, "\r"), []byte(":"))
		if ok && len(name) > 0 && !bytes.ContainsAny(name, " \t") {
			seen[strings.ToLower(string(name))] = true
		}
	}
	return seen["from"] && (seen["date"] || seen["subject"]) && (seen["mime-version"] || seen["to"] || seen["message-id"])
}

// Place tells docproc where the file is. docproc gets a location, no identity.
func (a *Activities) Place(ctx context.Context, document string) (string, error) {
	_, prefix, err := a.open(ctx, document)
	if err != nil {
		return "", err
	}
	return prefix, a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "reading"})
}

// Store splits the extracted text, hands it to search, and makes the file ready.
// Runs that began before files were described use it; new ones use StoreText,
// Describe and Finish.
func (a *Activities) Store(ctx context.Context, document string) error {
	if err := a.StoreText(ctx, document); err != nil {
		return err
	}
	return a.Finish(ctx, document)
}

// extracted is the text docproc wrote, in contracts/document-format.
type extracted struct {
	Pages []struct {
		Number  int    `json:"number"`
		Text    string `json:"text"`
		Figures string `json:"figures"`
	} `json:"pages"`
	Warnings []string `json:"warnings"`
	Doubts   []struct {
		Page   int32  `json:"page"`
		ReadAs string `json:"read_as"`
		Second string `json:"second"`
	} `json:"doubts"`
}

func (a *Activities) text(ctx context.Context, document string) (*corepb.OpenJobResponse, *extracted, error) {
	job, prefix, err := a.open(ctx, document)
	if err != nil {
		return nil, nil, err
	}
	raw, err := a.Files.Get(ctx, a.Files.Documents, prefix+"text.json", 1<<30)
	if err != nil {
		return nil, nil, errors.New("the extracted text is missing")
	}
	doc := &extracted{}
	if err := json.Unmarshal(raw, doc); err != nil {
		return nil, nil, errors.New("the extracted text is not readable")
	}
	return job, doc, nil
}

// StoreText splits the extracted text and hands it to search in small batches.
func (a *Activities) StoreText(ctx context.Context, document string) error {
	defer temporalx.KeepAlive(ctx)()
	_, doc, err := a.text(ctx, document)
	if err != nil {
		return err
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
	if err := a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "indexing", Pages: int32(len(doc.Pages))}); err != nil {
		return err
	}
	const batch = 64
	for from := 0; from < len(all); from += batch {
		// A new identity each time: it lasts a minute, and access may have ended.
		job, _, err := a.open(ctx, document)
		if err != nil {
			return err
		}
		who, err := authz.Verify(a.Public, job.Scope)
		if err != nil {
			return errors.New("the identity was not accepted")
		}
		if _, err := a.Search.PutPassages(authz.Pass(labelled(ctx, document), who), &searchpb.PutPassagesRequest{MatterId: job.MatterId, FileId: document, FileName: job.Name, Passages: all[from:min(from+batch, len(all))]}); err != nil {
			return stop(err)
		}
	}
	return nil
}

// Finish makes the file ready, with whether its figures were read the same twice
// and which lines were not. They are read again from the stored text, so the
// file's words never pass through the workflow.
func (a *Activities) Finish(ctx context.Context, document string) error {
	_, doc, err := a.text(ctx, document)
	if err != nil {
		return err
	}
	figures := ""
	for _, p := range doc.Pages {
		// One page read differently the second time makes the whole file partly checked.
		if p.Figures == "partly" || p.Figures == "checked" && figures == "" {
			figures = p.Figures
		}
	}
	var doubts []*corepb.Doubt
	for _, d := range doc.Doubts {
		doubts = append(doubts, &corepb.Doubt{Page: d.Page, ReadAs: d.ReadAs, Second: d.Second})
	}
	warnings := doc.Warnings
	if len(warnings) > 200 {
		warnings = append(warnings[:200], fmt.Sprintf("and %d more pages", len(doc.Warnings)-200))
	}
	return a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "ready", Pages: int32(len(doc.Pages)), Warnings: append([]string{}, warnings...), Figures: figures, Doubts: doubts})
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
	err := a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: state, Problem: text})
	var app *temporal.ApplicationError
	if errors.As(err, &app) && app.Type() == noAccess {
		return nil
	}
	return err
}
