// Package osearch is a small OpenSearch client for the calls we use.
package osearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	url  string
	http *http.Client
}

func New(url string) *Client {
	return &Client{strings.TrimRight(url, "/"), &http.Client{Timeout: 60 * time.Second}}
}

// Error carries the status only. The body can quote the query, which may hold a
// lawyer's question, so it must not reach the logs.
type Error struct{ Status int }

func (e Error) Error() string { return fmt.Sprintf("opensearch: HTTP %d", e.Status) }

func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	kind := "application/json"
	switch v := in.(type) {
	case nil:
	case []byte:
		body, kind = bytes.NewReader(v), "application/x-ndjson"
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", kind)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return Error{res.StatusCode}
	}
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Bulk sends prepared lines and fails if any single item failed.
func (c *Client) Bulk(ctx context.Context, lines []byte) error {
	var r struct {
		Errors bool
		Items  []map[string]struct {
			Status int
			Error  struct{ Type string }
		}
	}
	if err := c.Do(ctx, http.MethodPost, "/_bulk", lines, &r); err != nil || !r.Errors {
		return err
	}
	for _, item := range r.Items {
		for _, v := range item {
			if v.Status >= 300 {
				return fmt.Errorf("opensearch: bulk item failed: %d %s", v.Status, v.Error.Type)
			}
		}
	}
	return fmt.Errorf("opensearch: bulk failed")
}
