package reading

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/services/ingest/internal/child"
	"legalai.local/legalai/services/ingest/internal/parts"
)

// Unpacked is what Unpack found. Done means the file itself is finished, as a
// zip is once its parts are added. Body means an e-mail's own text is stored as
// the file's text, so it is made searchable without docproc.
type Unpacked struct {
	Parts []string `json:"parts"`
	Done  bool     `json:"done"`
	Body  bool     `json:"body"`
}

// textFormat is the version of contracts/document-format that docproc writes.
const textFormat = 1

// Unpack takes a zip or an e-mail apart in a child process. Each part becomes a
// file of the same matter, in quarantine, to be checked and read like an upload.
// The parts get the same IDs on every try, so a crash halfway adds nothing twice.
func (a *Activities) Unpack(ctx context.Context, document string) (Unpacked, error) {
	defer temporalx.KeepAlive(ctx)()
	job, prefix, err := a.open(ctx, document)
	if err != nil {
		return Unpacked{}, err
	}
	var as byte
	switch job.Kind {
	case "archive":
		as = parts.Zip
	case "email":
		as = parts.Email
	default:
		return Unpacked{}, nil
	}
	data, err := a.Files.Get(ctx, a.Files.Documents, prefix+"original", job.Bytes)
	if err != nil {
		return Unpacked{}, errors.New("the checked file is missing")
	}
	done, err := child.Turn(ctx)
	if err != nil {
		return Unpacked{}, err
	}
	out, code, err := child.Run(ctx, parts.ChildArg, bytes.NewReader(append([]byte{as}, data...)), parts.MostAll+64<<20)
	done()
	switch {
	case err != nil:
		return Unpacked{}, fmt.Errorf("the file could not be taken apart: %w", err)
	case code == parts.TooMany:
		return Unpacked{}, bad("too_many")
	case code != parts.Done:
		return Unpacked{}, bad("damaged")
	}
	found, err := parts.Read(out)
	if err != nil {
		return Unpacked{}, bad("damaged")
	}
	parent, _ := uuid.Parse(document)
	firm, _ := uuid.Parse(job.FirmId)
	matter, _ := uuid.Parse(job.MatterId)
	var got Unpacked
	n := 0
	for _, p := range found {
		if p.Body {
			if err := a.storeBody(ctx, document, prefix, p.Data); err != nil {
				return Unpacked{}, err
			}
			got.Body = true
			continue
		}
		n++
		id := uuid.NewSHA1(parent, fmt.Appendf(nil, "part/%d", n))
		added, err := a.Core.AddPart(ctx, &corepb.AddPartRequest{FileId: document, PartId: id.String(), Name: p.Name, Path: p.Path, Bytes: int64(len(p.Data))})
		if err != nil {
			return Unpacked{}, stop(err)
		}
		if !added.Added {
			continue // too deep a zip inside a zip, or too many parts
		}
		if err := a.Files.Put(ctx, a.Files.Quarantine, files.Key(firm, matter, id, "original"), bytes.NewReader(p.Data)); err != nil {
			return Unpacked{}, errors.New("could not store a part")
		}
		got.Parts = append(got.Parts, id.String())
	}
	if job.Kind == "archive" {
		got.Done = true
		return got, a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "unpacked"})
	}
	return got, nil
}

// storeBody keeps an e-mail's own text in the same form docproc writes for a file.
func (a *Activities) storeBody(ctx context.Context, document, prefix string, text []byte) error {
	method, warnings := "text_layer", []string{}
	if len(bytes.TrimSpace(text)) == 0 {
		method, warnings = "unreadable", []string{"page 1: the e-mail has no text"}
	}
	sum := sha256.Sum256(text)
	doc, err := json.Marshal(map[string]any{
		"format_version": textFormat,
		"source_sha256":  hex.EncodeToString(sum[:]),
		"pages":          []map[string]any{{"number": 1, "method": method, "text": string(text), "figures": ""}},
		"warnings":       warnings,
		"doubts":         []any{},
	})
	if err != nil {
		return err
	}
	if err := a.Files.Put(ctx, a.Files.Documents, prefix+"text.json", bytes.NewReader(doc)); err != nil {
		return errors.New("could not store the e-mail's text")
	}
	return a.report(ctx, &corepb.ReportProgressRequest{FileId: document, Status: "reading"})
}
