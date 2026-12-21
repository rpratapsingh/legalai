package api

import (
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/goccy/go-yaml"
)

//go:embed samples/library.yaml
var librarySamples []byte

// LibrarySample is an invented item, checked like one a lawyer writes.
type LibrarySample struct {
	NewLibraryItem
	Body []byte
}

// LibrarySamples are for local use and tests only.
func LibrarySamples() ([]LibrarySample, error) {
	var raw any
	if err := yaml.Unmarshal(librarySamples, &raw); err != nil {
		return nil, err
	}
	plain, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var items []NewLibraryItem
	if err := json.Unmarshal(plain, &items); err != nil {
		return nil, err
	}
	out := make([]LibrarySample, len(items))
	for i, b := range items {
		body, err := checkLibrary(&b)
		if err != nil {
			return nil, errors.New("a library sample is not valid: " + b.Title)
		}
		out[i] = LibrarySample{b, body}
	}
	return out, nil
}
