// Package scan looks for malware in a file before anything opens it.
package scan

import (
	"context"
	"errors"
	"fmt"
)

// Max is the largest file we ever scan: an unlocked PDF may be twice the size of
// the largest upload. The scanner's own limits must be at least this, see
// infra/local/scanner/clamd.conf.
const Max = 400 << 20

// State is what the scanner found. The zero value means nothing was found out,
// so a forgotten answer can never pass for a clean file.
type State int

const (
	Unknown State = iota
	Clean
	Infected
	TooBig // larger, or packed deeper, than the scanner can look through
)

type Result struct {
	State State
	// Name is the scanner's own name for the malware. It never comes from the file.
	Name string
}

// File is one file to scan. ClamAV reads Data. A scanner that looks at storage
// itself, such as AWS GuardDuty, uses Bucket and Key, and must make sure its
// answer is about the same bytes as Data, because those are what is kept.
type File struct {
	Bucket, Key string
	Data        []byte
}

// Scanner is the whole contract with a malware scanner. An error always means
// "not known yet, ask again", never "clean".
type Scanner interface {
	// Ready is a quick question, asked before a large file is fetched.
	Ready(ctx context.Context) error
	Scan(ctx context.Context, f File) (Result, error)
}

// Off lets every file through. It is for a developer's computer only.
type Off struct{}

func (Off) Ready(context.Context) error                { return nil }
func (Off) Scan(context.Context, File) (Result, error) { return Result{State: Clean}, nil }

// Choose reads the two settings. Scanning is on unless it is switched off in so
// many words, so a missing or misspelt setting never lets files through.
func Choose(scanning, addr string) (Scanner, error) {
	switch scanning {
	case "off":
		return Off{}, nil
	case "", "on":
		if addr == "" {
			return nil, errors.New("SCANNER_ADDR is missing: set it to the malware scanner's host and port")
		}
		return NewClamAV(addr), nil
	}
	return nil, fmt.Errorf("SCANNING must be on or off, not %q", scanning)
}
