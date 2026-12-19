// Package provider talks to the places models run.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// ErrBusy means trying again, or elsewhere, may work.
var ErrBusy = errors.New("provider: busy or unavailable")

type Message struct{ Role, Text string }

type Prompt struct {
	System   string
	Messages []Message
	Schema   json.RawMessage
}

type Usage struct {
	Input, Output, Cached int64
	CutShort              bool
}

type Provider interface {
	Generate(ctx context.Context, r routes.Route, p Prompt, emit func(string) error) (Usage, error)
	Embed(ctx context.Context, r routes.Route, texts []string) ([][]float32, error)
}

// Fake gives fixed answers for tests. It repeats what it was asked.
type Fake struct{}

func (Fake) Generate(_ context.Context, _ routes.Route, p Prompt, emit func(string) error) (Usage, error) {
	last := p.Messages[len(p.Messages)-1].Text
	if p.Schema != nil {
		return Usage{Input: 1, Output: 1}, emit("{}")
	}
	words := strings.Fields("fake answer to: " + last)
	for i, w := range words {
		if i > 0 {
			w = " " + w
		}
		if err := emit(w); err != nil {
			return Usage{}, err
		}
	}
	return Usage{Input: int64(len(p.System) / 4), Output: int64(len(words))}, nil
}

func (Fake) Embed(_ context.Context, r routes.Route, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = make([]float32, r.Dimensions)
		for _, w := range strings.Fields(strings.ToLower(t)) {
			h := uint32(2166136261)
			for _, b := range []byte(w) {
				h = (h ^ uint32(b)) * 16777619
			}
			out[i][h%uint32(r.Dimensions)]++
		}
	}
	return out, nil
}
