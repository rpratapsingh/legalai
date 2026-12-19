package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"legalai.local/legalai/services/modelgw/internal/routes"
)

// Ollama runs small models on a developer's computer.
type Ollama struct {
	URL  string
	HTTP *http.Client
}

func (o Ollama) post(ctx context.Context, path string, in any) (*http.Response, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.URL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := o.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: cannot reach ollama", ErrBusy)
	}
	if res.StatusCode != http.StatusOK {
		// The body may repeat the prompt, so only the status is kept.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		res.Body.Close()
		if res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500 {
			return nil, fmt.Errorf("%w: ollama HTTP %d", ErrBusy, res.StatusCode)
		}
		return nil, fmt.Errorf("provider: ollama HTTP %d", res.StatusCode)
	}
	return res, nil
}

func (o Ollama) Generate(ctx context.Context, r routes.Route, p Prompt, emit func(string) error) (Usage, error) {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	msgs := []message{{"system", p.System}}
	for _, m := range p.Messages {
		msgs = append(msgs, message{m.Role, m.Text})
	}
	in := map[string]any{"model": r.Model, "messages": msgs, "stream": true, "think": false, "keep_alive": "10m",
		"options": map[string]any{"num_predict": r.MaxOutputTokens, "num_ctx": 8192, "temperature": 0}}
	if p.Schema != nil {
		in["format"] = p.Schema
	}
	res, err := o.post(ctx, "/api/chat", in)
	if err != nil {
		return Usage{}, err
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var e struct {
			Message    message `json:"message"`
			Done       bool    `json:"done"`
			DoneReason string  `json:"done_reason"`
			Error      string  `json:"error"`
			In         int64   `json:"prompt_eval_count"`
			Out        int64   `json:"eval_count"`
		}
		if err := json.Unmarshal(lines.Bytes(), &e); err != nil {
			return Usage{}, errors.New("provider: ollama sent an unreadable line")
		}
		if e.Error != "" {
			return Usage{}, fmt.Errorf("%w: ollama stopped", ErrBusy)
		}
		if e.Message.Content != "" {
			if err := emit(e.Message.Content); err != nil {
				return Usage{}, err
			}
		}
		if e.Done {
			return Usage{Input: e.In, Output: e.Out, CutShort: e.DoneReason == "length"}, nil
		}
	}
	if ctx.Err() != nil {
		return Usage{}, ctx.Err()
	}
	return Usage{}, fmt.Errorf("%w: the answer ended early", ErrBusy)
}

func (o Ollama) Embed(ctx context.Context, r routes.Route, texts []string) ([][]float32, error) {
	res, err := o.post(ctx, "/api/embed", map[string]any{"model": r.Model, "input": texts, "keep_alive": "10m"})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	return out.Embeddings, json.NewDecoder(res.Body).Decode(&out)
}
